package auth

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/gabriel-vasile/mimetype"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/config"
	"github.com/ChanreachTry/mending-backend/internal/storage"
	"github.com/ChanreachTry/mending-backend/internal/validation"
)

var allowedProfileImageTypes = map[string]bool{
	"image/jpeg": true,
	"image/png":  true,
	"image/webp": true,
}

const (
	oauthStateCookie = "oauth_state"
	oauthRoleCookie  = "oauth_role"
	oauthCookiePath  = "/api/v1/auth"
	oauthCookieTTL   = 600
	pendingCodeTTL   = 30 * time.Second
)

type pendingAuth struct {
	accessToken  string
	refreshToken string
	expiresAt    time.Time
}

type Handler struct {
	svc          Service
	cfg          *config.Config
	store        storage.Storage
	logger       *zap.Logger
	pendingCodes sync.Map
}

func NewHandler(svc Service, cfg *config.Config, store storage.Storage, logger *zap.Logger) *Handler {
	h := &Handler{
		svc:    svc,
		cfg:    cfg,
		store:  store,
		logger: logger,
	}
	go h.cleanupPendingCodes()
	return h
}

func (h *Handler) loginAsCustomer(c *gin.Context) {
	h.startOAuth(c, "customer")
}

func (h *Handler) loginAsShopOwner(c *gin.Context) {
	h.startOAuth(c, "shop_owner")
}

func (h *Handler) startOAuth(c *gin.Context, role string) {
	state, err := generateState()
	if err != nil {
		h.logger.Error("generate oauth state failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to generate state"})
		return
	}

	authURL, err := h.svc.BuildGoogleAuthURL(state)
	if err != nil {
		h.logger.Error("build google auth url failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to build auth URL"})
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

	result, err := h.svc.AuthenticateWithGoogle(c.Request.Context(), googleCode, role)
	if err != nil {
		if errors.Is(err, ErrEmailConflict) {
			h.redirectError(c, "this email is already linked to another account; try signing in with your username and password instead, or use a different Google account")
			return
		}
		h.redirectError(c, "authentication failed")
		return
	}

	authCode := h.storePendingCode(result.AccessToken, result.RefreshToken)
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

	c.JSON(http.StatusOK, gin.H{
		"access_token":  p.accessToken,
		"refresh_token": p.refreshToken,
	})
}

func (h *Handler) adminLogin(c *gin.Context) {
	h.loginWithRole(c, "admin", func(roles []string) bool {
		return len(roles) == 1 && roles[0] == "admin"
	})
}

func (h *Handler) technicianLogin(c *gin.Context) {
	h.loginWithRole(c, "technician", func(roles []string) bool {
		return slices.Contains(roles, "technician")
	})
}

func (h *Handler) loginWithRole(c *gin.Context, roleName string, check func([]string) bool) {
	var body struct {
		Username string `json:"username" binding:"required"`
		Password string `json:"password" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	result, err := h.svc.LoginWithPassword(c.Request.Context(), body.Username, body.Password)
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

	if !check(result.Roles) {
		c.JSON(http.StatusForbidden, gin.H{"error": "access denied"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"access_token":  result.AccessToken,
		"refresh_token": result.RefreshToken,
		"user":          userResponse(result.User),
	})
}

func (h *Handler) customerOnboarding(c *gin.Context) {
	claims := mustClaims(c)

	if claims.IsProfileComplete {
		c.JSON(http.StatusConflict, gin.H{"error": ErrProfileAlreadyComplete.Error()})
		return
	}

	complete, err := h.svc.IsProfileComplete(c.Request.Context(), claims.UserID)
	if err != nil {
		h.logger.Error("check profile complete failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to complete profile"})
		return
	}
	if complete {
		c.JSON(http.StatusConflict, gin.H{"error": ErrProfileAlreadyComplete.Error()})
		return
	}

	if err := c.Request.ParseMultipartForm(10 << 20); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	phoneNumber := c.PostForm("phone_number")
	addressLabel := c.PostForm("address_label")
	addressLine := c.PostForm("address_line")
	addressLatitude := c.PostForm("address_latitude")
	addressLongitude := c.PostForm("address_longitude")

	if phoneNumber == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "phone_number is required"})
		return
	}
	if addressLabel == "" || addressLine == "" || addressLatitude == "" || addressLongitude == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "address (address_label, address_line, address_latitude, address_longitude) is required"})
		return
	}

	normalizedPhone, err := validation.NormalizeCambodiaPhone(phoneNumber)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	phoneNumber = normalizedPhone

	lat, err := strconv.ParseFloat(addressLatitude, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "address_latitude must be a valid number"})
		return
	}
	lng, err := strconv.ParseFloat(addressLongitude, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "address_longitude must be a valid number"})
		return
	}
	if err := validation.ValidateCambodiaCoordinates(lat, lng); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var profileImageURL string
	file, header, err := c.Request.FormFile("profile_image")
	if err == nil {
		defer file.Close() //nolint:errcheck

		if header.Size > 5<<20 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "profile image too large, max 5MB"})
			return
		}

		mime, err := mimetype.DetectReader(file)
		if err != nil || !allowedProfileImageTypes[mime.String()] {
			c.JSON(http.StatusBadRequest, gin.H{"error": "only jpeg, png, and webp images are allowed"})
			return
		}

		if _, err := file.Seek(0, 0); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to process image"})
			return
		}

		profileImageURL, err = h.store.Upload(c.Request.Context(), "profiles", header.Filename, file, header.Size, mime.String())
		if err != nil {
			h.logger.Error("failed to upload profile image", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to upload profile image"})
			return
		}
	}

	input := CompleteProfileInput{
		UserID:          claims.UserID,
		FullName:        c.PostForm("full_name"),
		PhoneNumber:     phoneNumber,
		ProfileImageURL: profileImageURL,
		Address: AddressInput{
			Label:       addressLabel,
			AddressLine: addressLine,
			Latitude:    lat,
			Longitude:   lng,
		},
	}

	result, err := h.svc.CompleteProfile(c.Request.Context(), input)
	if err != nil {
		switch {
		case errors.Is(err, ErrProfileAlreadyComplete):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		default:
			h.logger.Error("complete profile failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to complete profile"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"access_token": result.AccessToken,
		"user":         userResponse(result.User),
	})
}

func (h *Handler) refresh(c *gin.Context) {
	var body struct {
		RefreshToken string `json:"refresh_token" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	result, err := h.svc.RefreshAccessToken(c.Request.Context(), body.RefreshToken)
	if err != nil {
		switch {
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

	resp := gin.H{"access_token": result.AccessToken}
	if result.RefreshToken != "" {
		resp["refresh_token"] = result.RefreshToken
	}
	c.JSON(http.StatusOK, resp)
}

func (h *Handler) logout(c *gin.Context) {
	var body struct {
		RefreshToken string `json:"refresh_token" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if err := h.svc.Logout(c.Request.Context(), body.RefreshToken); err != nil {
		h.logger.Error("logout failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "logout failed"})
		return
	}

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
	c.JSON(http.StatusOK, gin.H{
		"user_id":             claims.UserID,
		"email":               claims.Email,
		"roles":               claims.Roles,
		"is_profile_complete": claims.IsProfileComplete,
	})
}

func (h *Handler) storePendingCode(access, refresh string) string {
	code := uuid.NewString()
	h.pendingCodes.Store(code, pendingAuth{
		accessToken:  access,
		refreshToken: refresh,
		expiresAt:    time.Now().Add(pendingCodeTTL),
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

func (h *Handler) isSecure() bool {
	return h.cfg.Server.Env == "production"
}

func (h *Handler) setOAuthCookies(c *gin.Context, name, value string) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     name,
		Value:    value,
		MaxAge:   oauthCookieTTL,
		Path:     oauthCookiePath,
		Secure:   h.isSecure(),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

func (h *Handler) clearOAuthCookies(c *gin.Context, name string) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     name,
		Value:    "",
		MaxAge:   -1,
		Path:     oauthCookiePath,
		Secure:   h.isSecure(),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

func (h *Handler) redirectError(c *gin.Context, message string) {
	dest := fmt.Sprintf("%s/auth/error?message=%s",
		h.cfg.Server.FrontendURL,
		url.QueryEscape(message),
	)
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
