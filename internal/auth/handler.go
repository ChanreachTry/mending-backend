package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/config"
	"github.com/ChanreachTry/mending-backend/internal/storage"
	"github.com/ChanreachTry/mending-backend/internal/validation"
)

const (
	oauthStateCookie          = "oauth_state"
	oauthRoleCookie           = "oauth_role"
	oauthCookiePath           = "/api/v1/auth"
	oauthCookieTTL            = 600
	pendingCodeTTL            = 1 * time.Minute
	accessTokenCookie         = "access_token"
	refreshTokenCookie        = "refresh_token"
	tokenCookiePath           = "/"
	statusClientClosedRequest = 499
)

type OwnerShopState struct {
	HasShop    bool
	ShopStatus string
}

type ShopStateGetter interface {
	GetOwnerShopState(ctx context.Context, ownerID uuid.UUID) (OwnerShopState, error)
}

type pendingAuth struct {
	accessToken       string
	refreshToken      string
	isProfileComplete bool
	hasShop           bool
	role              string
	expiresAt         time.Time
}

type Handler struct {
	svc          Service
	cfg          *config.Config
	store        storage.Storage
	logger       *zap.Logger
	pendingCodes sync.Map
	shopState    ShopStateGetter
}

func NewHandler(svc Service, cfg *config.Config, store storage.Storage, logger *zap.Logger, shopState ShopStateGetter) *Handler {
	h := &Handler{
		svc:       svc,
		cfg:       cfg,
		store:     store,
		logger:    logger,
		shopState: shopState,
	}
	go h.cleanupPendingCodes()
	return h
}

func (h *Handler) loginAsCustomer(c *gin.Context) {
	h.startGoogleOAuth(c, "customer")
}

func (h *Handler) loginAsShopOwner(c *gin.Context) {
	h.startGoogleOAuth(c, "shop_owner")
}

func (h *Handler) startGoogleOAuth(c *gin.Context, role string) {
	state, err := generateState()
	if err != nil {
		h.logger.Error("generate oauth state failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to generate state"})
		return
	}

	authURL, err := h.svc.GoogleAuthURL(state)
	if err != nil {
		h.logger.Error("get google auth url failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get google auth url"})
		return
	}

	h.setOAuthCookies(c, oauthStateCookie, state)
	h.setOAuthCookies(c, oauthRoleCookie, role)

	c.Redirect(http.StatusTemporaryRedirect, authURL)
}

func (h *Handler) oauthCallback(c *gin.Context) {
	cookieState, err := c.Cookie(oauthStateCookie)
	if err != nil || cookieState == "" || cookieState != c.Query("state") {
		h.redirectError(c, "invalid oauth state")
		return
	}

	role, err := c.Cookie(oauthRoleCookie)
	if err != nil || role == "" {
		h.redirectError(c, "missing role cookie")
		return
	}

	h.clearOAuthCookies(c, oauthStateCookie)
	h.clearOAuthCookies(c, oauthRoleCookie)

	googleCode := c.Query("code")
	if googleCode == "" {
		h.redirectError(c, "missing authorization code")
		return
	}

	result, err := h.svc.LoginWithGoogle(c.Request.Context(), googleCode, role)
	if err != nil {
		if errors.Is(err, ErrEmailConflict) {
			h.redirectError(c, "google sign-in is not available for this email. try a different Google account", role)
			return
		}
		h.redirectError(c, "login failed", role)
		return
	}

	authCode := h.storePendingCode(result)
	dest := fmt.Sprintf("%s/auth/callback?code=%s", h.cfg.Server.FrontendURL, authCode)
	c.Redirect(http.StatusTemporaryRedirect, dest)
}

func (h *Handler) redeemCode(c *gin.Context) {
	var body struct {
		Code string `json:"code" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	val, ok := h.pendingCodes.LoadAndDelete(body.Code)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid or expired code"})
		return
	}

	p := val.(pendingAuth)
	if time.Now().After(p.expiresAt) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid or expired code"})
		return
	}

	h.setTokenCookies(c, p.accessToken, p.refreshToken)
	c.JSON(http.StatusOK, gin.H{
		"is_profile_complete": p.isProfileComplete,
		"has_shop":            p.hasShop,
		"role":                p.role,
	})
}

func (h *Handler) adminLogin(c *gin.Context) {
	h.loginWithRole(c, "admin")
}

func (h *Handler) technicianLogin(c *gin.Context) {
	h.loginWithRole(c, "technician")
}

func (h *Handler) loginWithRole(c *gin.Context, roleName string) {
	var body struct {
		Username string `json:"username" binding:"required"`
		Password string `json:"password" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	result, err := h.svc.LoginWithPassword(c.Request.Context(), body.Username, body.Password, roleName)
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidCredentials):
			c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid username or password"})
		default:
			h.logger.Error(roleName+" login failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "login failed"})
		}
		return
	}

	h.setTokenCookies(c, result.AccessToken, result.RefreshToken)
	c.JSON(http.StatusOK, gin.H{
		"user": userResponse(result.User),
		"role": result.Role,
	})
}

func (h *Handler) customerOnboarding(c *gin.Context) {
	claims := mustClaims(c)

	if err := c.Request.ParseMultipartForm(10 << 20); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var profileImageURL string
	file, header, err := c.Request.FormFile("profile_image")
	if err == nil {
		defer file.Close() //nolint:errcheck

		mimeType, err := validation.ValidateImage(file, header.Size)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		if _, err := file.Seek(0, 0); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to process image"})
			return
		}

		profileImageURL, err = h.store.Upload(c.Request.Context(), "profiles", header.Filename, file, header.Size, mimeType)
		if err != nil {
			h.logger.Error("failed to upload profile image", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to upload profile image"})
			return
		}
	}

	input := CompleteProfileInput{
		UserID:           claims.UserID,
		FullName:         c.PostForm("full_name"),
		PhoneNumber:      c.PostForm("phone_number"),
		ProfileImageURL:  profileImageURL,
		ActiveRole:       claims.Role,
		AddressLabel:     c.PostForm("address_label"),
		AddressLine:      c.PostForm("address_line"),
		AddressLatitude:  c.PostForm("address_latitude"),
		AddressLongitude: c.PostForm("address_longitude"),
	}

	result, err := h.svc.CompleteProfile(c.Request.Context(), input)
	if err != nil {
		if profileImageURL != "" {
			if delErr := h.store.DeleteByURL(c.Request.Context(), profileImageURL); delErr != nil {
				h.logger.Warn("failed to delete orphaned profile image", zap.String("url", profileImageURL), zap.Error(delErr))
			}
		}

		var ve *validation.ValidationError
		switch {
		case errors.Is(err, ErrProfileAlreadyComplete):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		case errors.As(err, &ve):
			c.JSON(http.StatusBadRequest, gin.H{"error": ve.Message})
		default:
			h.logger.Error("complete profile failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to complete profile"})
		}
		return
	}

	h.updateAccessCookie(c, result.AccessToken)
	c.JSON(http.StatusOK, gin.H{
		"user": userResponse(result.User),
	})
}

func (h *Handler) refresh(c *gin.Context) {
	refreshToken, err := c.Cookie(refreshTokenCookie)
	if err != nil || refreshToken == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "missing refresh token"})
		return
	}

	result, err := h.svc.RefreshAccessToken(c.Request.Context(), refreshToken)
	if err != nil {
		switch {
		case errors.Is(err, context.Canceled):
			c.Status(statusClientClosedRequest)
		case errors.Is(err, ErrSessionNotFound):
			c.JSON(http.StatusUnauthorized, gin.H{"error": "session not found"})
		case errors.Is(err, ErrSessionExpired):
			c.JSON(http.StatusUnauthorized, gin.H{"error": "session expired"})
		default:
			h.logger.Error("refresh access token failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to refresh token"})
		}
		return
	}

	h.updateAccessCookie(c, result.AccessToken)
	if result.RefreshToken != "" {
		http.SetCookie(c.Writer, &http.Cookie{
			Name:     refreshTokenCookie,
			Value:    result.RefreshToken,
			MaxAge:   int(h.cfg.Auth.RefreshTokenTTL.Seconds()),
			Path:     tokenCookiePath,
			Secure:   h.isSecure(c),
			HttpOnly: true,
			Domain:   h.cookieDomain(),
			SameSite: http.SameSiteLaxMode,
		})
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) logout(c *gin.Context) {
	refreshToken, err := c.Cookie(refreshTokenCookie)
	if err != nil || refreshToken == "" {
		h.clearTokenCookies(c)
		c.Status(http.StatusNoContent)
		return
	}

	if err := h.svc.Logout(c.Request.Context(), refreshToken); err != nil {
		h.logger.Error("logout failed", zap.Error(err))
	}

	h.clearTokenCookies(c)
	c.Status(http.StatusNoContent)
}

func (h *Handler) logoutAll(c *gin.Context) {
	userID := mustUserID(c)

	if err := h.svc.LogoutAll(c.Request.Context(), userID); err != nil {
		h.logger.Error("logout all failed", zap.Error(err), zap.String("user_id", userID.String()))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "logout failed"})
		return
	}

	c.Status(http.StatusNoContent)
}

func (h *Handler) me(c *gin.Context) {
	claims := mustClaims(c)

	user, err := h.svc.GetUser(c.Request.Context(), claims.UserID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "user not found"})
			return
		}
		h.logger.Error("get user failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to fetch user"})
		return
	}

	resp := userResponse(user)
	resp["role"] = claims.Role
	if claims.Role == "shop_owner" && h.shopState != nil {
		state, shopErr := h.shopState.GetOwnerShopState(c.Request.Context(), claims.UserID)
		if shopErr != nil {
			h.logger.Error("get owner shop state failed", zap.Error(shopErr))
		} else if state.HasShop {
			resp["shop_status"] = state.ShopStatus
		} else {
			resp["shop_status"] = nil
		}
	}
	c.JSON(http.StatusOK, resp)
}

func (h *Handler) storePendingCode(result *CallbackResult) string {
	code := uuid.NewString()
	h.pendingCodes.Store(code, pendingAuth{
		accessToken:       result.AccessToken,
		refreshToken:      result.RefreshToken,
		isProfileComplete: result.User.IsProfileComplete,
		hasShop:           result.HasShop,
		role:              result.Role,
		expiresAt:         time.Now().Add(pendingCodeTTL),
	})
	return code
}

func (h *Handler) cleanupPendingCodes() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()

	for range ticker.C {
		now := time.Now()
		h.pendingCodes.Range(func(key, value any) bool {
			if now.After(value.(pendingAuth).expiresAt) {
				h.pendingCodes.Delete(key)
			}
			return true
		})
	}
}

func (h *Handler) isSecure(c *gin.Context) bool {
	return c.GetHeader("X-Forwarded-Proto") == "https" || h.cfg.Server.Env == "production"
}

func (h *Handler) cookieDomain() string {
	return h.cfg.Server.CookieDomain
}

func (h *Handler) setTokenCookies(c *gin.Context, accessToken, refreshToken string) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     accessTokenCookie,
		Value:    accessToken,
		MaxAge:   int(h.cfg.Auth.AccessTokenTTL.Seconds()),
		Path:     tokenCookiePath,
		Secure:   h.isSecure(c),
		HttpOnly: true,
		Domain:   h.cookieDomain(),
		SameSite: http.SameSiteLaxMode,
	})
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     refreshTokenCookie,
		Value:    refreshToken,
		MaxAge:   int(h.cfg.Auth.RefreshTokenTTL.Seconds()),
		Path:     tokenCookiePath,
		Secure:   h.isSecure(c),
		HttpOnly: true,
		Domain:   h.cookieDomain(),
		SameSite: http.SameSiteLaxMode,
	})
}

func (h *Handler) updateAccessCookie(c *gin.Context, accessToken string) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     accessTokenCookie,
		Value:    accessToken,
		MaxAge:   int(h.cfg.Auth.AccessTokenTTL.Seconds()),
		Path:     tokenCookiePath,
		Secure:   h.isSecure(c),
		HttpOnly: true,
		Domain:   h.cookieDomain(),
		SameSite: http.SameSiteLaxMode,
	})
}

func (h *Handler) clearTokenCookies(c *gin.Context) {
	for _, name := range []string{accessTokenCookie, refreshTokenCookie} {
		http.SetCookie(c.Writer, &http.Cookie{
			Name:     name,
			Value:    "",
			MaxAge:   -1,
			Path:     tokenCookiePath,
			Secure:   h.isSecure(c),
			HttpOnly: true,
			Domain:   h.cookieDomain(),
			SameSite: http.SameSiteLaxMode,
		})
	}
}

func (h *Handler) setOAuthCookies(c *gin.Context, name, value string) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     name,
		Value:    value,
		MaxAge:   oauthCookieTTL,
		Path:     oauthCookiePath,
		Secure:   h.isSecure(c),
		HttpOnly: true,
		Domain:   h.cookieDomain(),
		SameSite: http.SameSiteLaxMode,
	})
}

func (h *Handler) clearOAuthCookies(c *gin.Context, name string) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     name,
		Value:    "",
		MaxAge:   -1,
		Path:     oauthCookiePath,
		Secure:   h.isSecure(c),
		HttpOnly: true,
		Domain:   h.cookieDomain(),
		SameSite: http.SameSiteLaxMode,
	})
}

func (h *Handler) redirectError(c *gin.Context, message string, role ...string) {
	dest := fmt.Sprintf("%s/auth?error=%s", h.cfg.Server.FrontendURL, url.QueryEscape(message))
	if len(role) > 0 && role[0] != "" {
		dest += "&role=" + url.QueryEscape(role[0])
	}
	c.Redirect(http.StatusTemporaryRedirect, dest)
}

func generateState() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.URLEncoding.EncodeToString(b), nil
}

func mustUserID(c *gin.Context) uuid.UUID {
	return mustClaims(c).UserID
}

func mustClaims(c *gin.Context) *Claims {
	v, ok := c.Get("claims")
	if !ok {
		panic("BUG: mustClaims called without requireAuth middleware")
	}
	return v.(*Claims)
}

func userResponse(u *User) gin.H {
	if u == nil {
		return nil
	}
	return gin.H{
		"id":                  u.ID,
		"full_name":           u.FullName,
		"username":            u.Username,
		"email":               u.Email,
		"phone_number":        u.PhoneNumber,
		"profile_image_url":   u.ProfileImageURL,
		"is_email_verified":   u.IsEmailVerified,
		"is_profile_complete": u.IsProfileComplete,
		"created_at":          u.CreatedAt,
	}
}
