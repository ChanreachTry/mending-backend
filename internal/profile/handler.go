package profile

import (
	"errors"
	"net/http"

	"github.com/gabriel-vasile/mimetype"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/auth"
	"github.com/ChanreachTry/mending-backend/internal/storage"
)

var allowedImageTypes = map[string]bool{
	"image/jpeg": true,
	"image/png":  true,
	"image/webp": true,
}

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
	userID := mustUserID(c)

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
	phoneNumber := c.PostForm("phone_number")
	if phoneNumber == "" {
		phoneNumber = current.PhoneNumber
	}
	profileImageURL := current.ProfileImageURL

	file, header, err := c.Request.FormFile("profile_image")
	if err == nil {
		defer file.Close()

		if header.Size > 5<<20 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "profile image too large, max 5MB"})
			return
		}
		mime, err := mimetype.DetectReader(file)
		if err != nil || !allowedImageTypes[mime.String()] {
			c.JSON(http.StatusBadRequest, gin.H{"error": "only jpeg, png, and webp images are allowed"})
			return
		}
		if _, err := file.Seek(0, 0); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to process image"})
			return
		}
		uploaded, err := h.store.Upload(c.Request.Context(), "profiles", header.Filename, file, header.Size, mime.String())
		if err != nil {
			h.logger.Error("upload profile image", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to upload profile image"})
			return
		}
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
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to send verification email"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "verification email sent to " + body.NewEmail})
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
	userID := mustUserID(c)

	var body struct {
		CurrentPassword string `json:"current_password" binding:"required"`
		NewPassword     string `json:"new_password" binding:"required,min=8"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	err := h.svc.ChangePassword(c.Request.Context(), ChangePasswordInput{
		UserID:          userID,
		CurrentPassword: body.CurrentPassword,
		NewPassword:     body.NewPassword,
	})
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidPassword):
			c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		case errors.Is(err, ErrNoLocalAccount):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		default:
			h.logger.Error("change password", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to change password"})
		}
		return
	}

	c.Status(http.StatusNoContent)
}

// ---------- address handlers ----------

func (h *Handler) createAddress(c *gin.Context) {
	userID := mustUserID(c)

	var body struct {
		Label       string  `json:"label"        binding:"required"`
		AddressLine string  `json:"address_line" binding:"required"`
		Longitude   float64 `json:"longitude"    binding:"required"`
		Latitude    float64 `json:"latitude"     binding:"required"`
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

func mustUserID(c *gin.Context) uuid.UUID {
	v, ok := c.Get("claims")
	if !ok {
		panic("BUG: mustUserID called without requireAuth middleware")
	}
	return v.(*auth.Claims).UserID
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
