package profile

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/auth"
	"github.com/ChanreachTry/mending-backend/internal/storage"
	"github.com/ChanreachTry/mending-backend/internal/validation"
)

type Handler struct {
	svc    Service
	store  storage.Storage
	logger *zap.Logger
}

func NewHandler(svc Service, store storage.Storage, logger *zap.Logger) *Handler {
	return &Handler{svc: svc, store: store, logger: logger}
}

func (h *Handler) getProfile(c *gin.Context) {
	userID := mustUserID(c)
	p, err := h.svc.GetProfile(c.Request.Context(), userID)
	if err != nil {
		h.logger.Error("get profile", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get profile"})
		return
	}
	c.JSON(http.StatusOK, profileResponse(p))
}

func (h *Handler) updateProfile(c *gin.Context) {
	claims := mustClaims(c)
	userID := claims.UserID

	if err := c.Request.ParseMultipartForm(10 << 20); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	current, err := h.svc.GetProfile(c.Request.Context(), userID)
	if err != nil {
		h.logger.Error("get profile", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get profile"})
		return
	}

	fullName := c.PostForm("full_name")
	if fullName == "" {
		fullName = current.FullName
	}
	username := c.PostForm("username")
	if username == "" {
		username = current.Username
	}

	// A technician's name and username are owner-assigned identity, kept
	// consistent with how the shop lists/displays them — only the shop
	// owner can change those, via PATCH /shop/technicians/:id.
	if claims.Role == "technician" && (fullName != current.FullName || username != current.Username) {
		c.JSON(http.StatusForbidden, gin.H{"error": "full_name and username can only be changed by your shop owner"})
		return
	}

	phoneNumber := c.PostForm("phone_number")
	if phoneNumber == "" {
		phoneNumber = current.PhoneNumber
	}
	profileImageURL := current.ProfileImageURL
	var oldProfileImageURL string

	file, header, err := c.Request.FormFile("profile_image")
	if err == nil {
		defer file.Close()

		mimeType, err := validation.ValidateImage(file, header.Size)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if _, err := file.Seek(0, 0); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to process image"})
			return
		}
		uploaded, err := h.store.Upload(c.Request.Context(), "profiles", header.Filename, file, header.Size, mimeType)
		if err != nil {
			h.logger.Error("upload profile image", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to upload profile image"})
			return
		}
		oldProfileImageURL = current.ProfileImageURL
		profileImageURL = uploaded
	}

	p, err := h.svc.UpdateProfile(c.Request.Context(), UpdateProfileInput{
		UserID:          userID,
		FullName:        fullName,
		Username:        username,
		PhoneNumber:     phoneNumber,
		ProfileImageURL: profileImageURL,
	})
	if err != nil {
		if errors.Is(err, ErrUsernameTaken) {
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
			return
		}
		h.logger.Error("update profile", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update profile"})
		return
	}

	if oldProfileImageURL != "" {
		if err := h.store.DeleteByURL(c.Request.Context(), oldProfileImageURL); err != nil {
			h.logger.Warn("failed to delete replaced profile image", zap.String("url", oldProfileImageURL), zap.Error(err))
		}
	}

	c.JSON(http.StatusOK, profileResponse(p))
}

func (h *Handler) requestEmailChange(c *gin.Context) {
	userID := mustUserID(c)

	var body struct {
		NewEmail string `json:"new_email" binding:"required,email"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	err := h.svc.RequestEmailChange(c.Request.Context(), ChangeEmailInput{
		UserID:   userID,
		NewEmail: body.NewEmail,
	})
	if err != nil {
		switch {
		case errors.Is(err, ErrSameEmail):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		case errors.Is(err, ErrEmailInUse):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		default:
			h.logger.Error("request email change", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update email"})
		}
		return
	}

	p, err := h.svc.GetProfile(c.Request.Context(), userID)
	if err != nil {
		h.logger.Error("get profile", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get profile"})
		return
	}
	c.JSON(http.StatusOK, profileResponse(p))
}

func (h *Handler) removeEmail(c *gin.Context) {
	userID := mustUserID(c)

	p, err := h.svc.RemoveEmail(c.Request.Context(), userID)
	if err != nil {
		if errors.Is(err, ErrNoEmailOnFile) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		h.logger.Error("remove email", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to remove email"})
		return
	}
	c.JSON(http.StatusOK, profileResponse(p))
}

func (h *Handler) resendEmailVerification(c *gin.Context) {
	userID := mustUserID(c)

	if err := h.svc.ResendEmailVerification(c.Request.Context(), userID); err != nil {
		switch {
		case errors.Is(err, ErrNoEmailOnFile):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		case errors.Is(err, ErrEmailAlreadyVerified):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		default:
			h.logger.Error("resend email verification", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to send verification email"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "verification email sent"})
}

func (h *Handler) verifyEmail(c *gin.Context) {
	token := c.Query("token")
	if token == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "missing token"})
		return
	}

	if err := h.svc.VerifyEmail(c.Request.Context(), token); err != nil {
		if errors.Is(err, ErrInvalidToken) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid or expired verification link"})
			return
		}
		h.logger.Error("verify email", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to verify email"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "email verified successfully"})
}

func (h *Handler) changePassword(c *gin.Context) {
	claims := mustClaims(c)

	var body struct {
		CurrentPassword string `json:"current_password" binding:"required"`
		NewPassword     string `json:"new_password" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	err := h.svc.ChangePassword(c.Request.Context(), ChangePasswordInput{
		UserID:          claims.UserID,
		Role:            claims.Role,
		CurrentPassword: body.CurrentPassword,
		NewPassword:     body.NewPassword,
	})
	if err != nil {
		var ve *validation.ValidationError
		switch {
		case errors.Is(err, ErrInvalidPassword):
			c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		case errors.Is(err, ErrNoLocalAccount):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		case errors.As(err, &ve):
			c.JSON(http.StatusBadRequest, gin.H{"error": ve.Message})
		default:
			h.logger.Error("change password", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to change password"})
		}
		return
	}

	c.Status(http.StatusNoContent)
}

func (h *Handler) createAddress(c *gin.Context) {
	userID := mustUserID(c)

	var body struct {
		Label       string  `json:"label"        binding:"required"`
		AddressLine string  `json:"address_line" binding:"required"`
		Longitude   float64 `json:"longitude"    binding:"required"`
		Latitude    float64 `json:"latitude"     binding:"required"`
		IsDefault   bool    `json:"is_default"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	addr, err := h.svc.CreateAddress(c.Request.Context(), CreateAddressInput{
		UserID:      userID,
		Label:       body.Label,
		AddressLine: body.AddressLine,
		Longitude:   body.Longitude,
		Latitude:    body.Latitude,
		IsDefault:   body.IsDefault,
	})
	if err != nil {
		h.logger.Error("create address", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create address"})
		return
	}
	c.JSON(http.StatusCreated, addressResponse(addr))
}

func (h *Handler) listAddresses(c *gin.Context) {
	userID := mustUserID(c)

	addrs, err := h.svc.ListAddresses(c.Request.Context(), userID)
	if err != nil {
		h.logger.Error("list addresses", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list addresses"})
		return
	}

	resp := make([]gin.H, len(addrs))
	for i, a := range addrs {
		resp[i] = addressResponse(a)
	}
	c.JSON(http.StatusOK, gin.H{"addresses": resp})
}

func (h *Handler) getAddress(c *gin.Context) {
	userID := mustUserID(c)
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid address ID"})
		return
	}

	addr, err := h.svc.GetAddress(c.Request.Context(), id, userID)
	if err != nil {
		if errors.Is(err, ErrAddressNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "address not found"})
			return
		}
		h.logger.Error("get address", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get address"})
		return
	}
	c.JSON(http.StatusOK, addressResponse(addr))
}

func (h *Handler) updateAddress(c *gin.Context) {
	userID := mustUserID(c)
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid address ID"})
		return
	}

	// Fetch current to allow partial updates
	current, err := h.svc.GetAddress(c.Request.Context(), id, userID)
	if err != nil {
		if errors.Is(err, ErrAddressNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "address not found"})
			return
		}
		h.logger.Error("get address", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get address"})
		return
	}

	var body struct {
		Label       string  `json:"label"`
		AddressLine string  `json:"address_line"`
		Longitude   float64 `json:"longitude"`
		Latitude    float64 `json:"latitude"`
		IsDefault   *bool   `json:"is_default"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if body.Label == "" {
		body.Label = current.Label
	}
	if body.AddressLine == "" {
		body.AddressLine = current.AddressLine
	}
	if body.Longitude == 0 {
		body.Longitude = current.Longitude
	}
	if body.Latitude == 0 {
		body.Latitude = current.Latitude
	}

	addr, err := h.svc.UpdateAddress(c.Request.Context(), UpdateAddressInput{
		ID:          id,
		UserID:      userID,
		Label:       body.Label,
		AddressLine: body.AddressLine,
		Longitude:   body.Longitude,
		Latitude:    body.Latitude,
		IsDefault:   body.IsDefault,
	})
	if err != nil {
		if errors.Is(err, ErrAddressNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "address not found"})
			return
		}
		h.logger.Error("update address", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update address"})
		return
	}
	c.JSON(http.StatusOK, addressResponse(addr))
}

func (h *Handler) setDefaultAddress(c *gin.Context) {
	userID := mustUserID(c)
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid address ID"})
		return
	}

	if err := h.svc.SetDefaultAddress(c.Request.Context(), id, userID); err != nil {
		if errors.Is(err, ErrAddressNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "address not found"})
			return
		}
		h.logger.Error("set default address", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to set default address"})
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) deleteAddress(c *gin.Context) {
	userID := mustUserID(c)
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid address ID"})
		return
	}

	if err := h.svc.DeleteAddress(c.Request.Context(), id, userID); err != nil {
		if errors.Is(err, ErrAddressNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "address not found"})
			return
		}
		h.logger.Error("delete address", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete address"})
		return
	}
	c.Status(http.StatusNoContent)
}

// ---------- helpers ----------

func mustClaims(c *gin.Context) *auth.Claims {
	v, ok := c.Get("claims")
	if !ok {
		panic("BUG: mustClaims called without requireAuth middleware")
	}
	return v.(*auth.Claims)
}

func mustUserID(c *gin.Context) uuid.UUID {
	return mustClaims(c).UserID
}

func profileResponse(p *Profile) gin.H {
	return gin.H{
		"id":                  p.ID,
		"full_name":           p.FullName,
		"username":            p.Username,
		"email":               p.Email,
		"phone_number":        p.PhoneNumber,
		"profile_image_url":   p.ProfileImageURL,
		"is_email_verified":   p.IsEmailVerified,
		"is_profile_complete": p.IsProfileComplete,
		"created_at":          p.CreatedAt,
		"updated_at":          p.UpdatedAt,
	}
}

func addressResponse(a *Address) gin.H {
	return gin.H{
		"id":           a.ID,
		"label":        a.Label,
		"address_line": a.AddressLine,
		"longitude":    a.Longitude,
		"latitude":     a.Latitude,
		"is_default":   a.IsDefault,
		"created_at":   a.CreatedAt,
		"updated_at":   a.UpdatedAt,
	}
}
