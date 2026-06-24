package shop

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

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

func (h *Handler) registerShop(c *gin.Context) {
	claims := mustClaims(c)

	if err := c.Request.ParseMultipartForm(32 << 20); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	ownerRaw := c.PostForm("owner")
	shopRaw := c.PostForm("shop")
	if ownerRaw == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "owner is required"})
		return
	}
	if shopRaw == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "shop is required"})
		return
	}

	var owner struct {
		FullName    string `json:"full_name"`
		PhoneNumber string `json:"phone_number"`
	}
	if err := json.Unmarshal([]byte(ownerRaw), &owner); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "owner: " + err.Error()})
		return
	}

	var shop struct {
		Name           string               `json:"name"`
		Description    string               `json:"description"`
		AddressLine    string               `json:"address_line"`
		Latitude       float64              `json:"latitude"`
		Longitude      float64              `json:"longitude"`
		ServiceMode    string               `json:"service_mode"`
		CategoryIDs    []string             `json:"category_ids"`
		Contacts       []ContactInput       `json:"contacts"`
		OperatingHours []OperatingHourInput `json:"operating_hours"`
	}
	if err := json.Unmarshal([]byte(shopRaw), &shop); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "shop: " + err.Error()})
		return
	}

	ownerProfileImageURL, code, msg := h.uploadImage(c, "profile_image", "profiles")
	if code != 0 {
		c.JSON(code, gin.H{"error": msg})
		return
	}

	shopProfileImageURL, code, msg := h.uploadImage(c, "shop_profile_image", "shops/profiles")
	if code != 0 {
		c.JSON(code, gin.H{"error": msg})
		return
	}

	shopCoverImageURL, code, msg := h.uploadImage(c, "shop_cover_image", "shops/covers")
	if code != 0 {
		c.JSON(code, gin.H{"error": msg})
		return
	}

	input := RegisterShopInput{
		UserID:              claims.UserID,
		FullName:            owner.FullName,
		PhoneNumber:         owner.PhoneNumber,
		ProfileImageURL:     ownerProfileImageURL,
		ShopName:            shop.Name,
		Description:         shop.Description,
		ShopProfileImageURL: shopProfileImageURL,
		CoverImageURL:       shopCoverImageURL,
		AddressLine:         shop.AddressLine,
		Latitude:            shop.Latitude,
		Longitude:           shop.Longitude,
		ServiceMode:         shop.ServiceMode,
		CategoryIDs:         shop.CategoryIDs,
		Contacts:            shop.Contacts,
		OperatingHours:      shop.OperatingHours,
	}

	result, err := h.svc.RegisterShop(c.Request.Context(), input)
	if err != nil {
		h.deleteUploadedImages(c.Request.Context(), ownerProfileImageURL, shopProfileImageURL, shopCoverImageURL)

		var ve *validation.ValidationError
		switch {
		case errors.Is(err, ErrShopRegistrationAlreadySubmitted):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		case errors.Is(err, ErrCategoryNotFound):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		case errors.As(err, &ve):
			c.JSON(http.StatusBadRequest, gin.H{"error": ve.Message})
		default:
			h.logger.Error("shop registration failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "registration failed"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"access_token":  result.AccessToken,
		"refresh_token": result.RefreshToken,
		"user":          userResponse(result.User),
	})
}

func (h *Handler) retryRegistration(c *gin.Context) {
	claims := mustClaims(c)

	if err := c.Request.ParseMultipartForm(32 << 20); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	ownerRaw := c.PostForm("owner")
	shopRaw := c.PostForm("shop")
	if ownerRaw == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "owner is required"})
		return
	}
	if shopRaw == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "shop is required"})
		return
	}

	var owner struct {
		FullName    string `json:"full_name"`
		PhoneNumber string `json:"phone_number"`
	}
	if err := json.Unmarshal([]byte(ownerRaw), &owner); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "owner: " + err.Error()})
		return
	}

	var shop struct {
		Name           string               `json:"name"`
		Description    string               `json:"description"`
		AddressLine    string               `json:"address_line"`
		Latitude       float64              `json:"latitude"`
		Longitude      float64              `json:"longitude"`
		ServiceMode    string               `json:"service_mode"`
		CategoryIDs    []string             `json:"category_ids"`
		Contacts       []ContactInput       `json:"contacts"`
		OperatingHours []OperatingHourInput `json:"operating_hours"`
	}
	if err := json.Unmarshal([]byte(shopRaw), &shop); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "shop: " + err.Error()})
		return
	}

	ownerProfileImageURL, code, msg := h.uploadImage(c, "profile_image", "profiles")
	if code != 0 {
		c.JSON(code, gin.H{"error": msg})
		return
	}

	shopProfileImageURL, code, msg := h.uploadImage(c, "shop_profile_image", "shops/profiles")
	if code != 0 {
		c.JSON(code, gin.H{"error": msg})
		return
	}

	shopCoverImageURL, code, msg := h.uploadImage(c, "shop_cover_image", "shops/covers")
	if code != 0 {
		c.JSON(code, gin.H{"error": msg})
		return
	}

	input := RegisterShopInput{
		UserID:              claims.UserID,
		FullName:            owner.FullName,
		PhoneNumber:         owner.PhoneNumber,
		ProfileImageURL:     ownerProfileImageURL,
		ShopName:            shop.Name,
		Description:         shop.Description,
		ShopProfileImageURL: shopProfileImageURL,
		CoverImageURL:       shopCoverImageURL,
		AddressLine:         shop.AddressLine,
		Latitude:            shop.Latitude,
		Longitude:           shop.Longitude,
		ServiceMode:         shop.ServiceMode,
		CategoryIDs:         shop.CategoryIDs,
		Contacts:            shop.Contacts,
		OperatingHours:      shop.OperatingHours,
	}

	result, err := h.svc.RetryRegistration(c.Request.Context(), input)
	if err != nil {
		h.deleteUploadedImages(c.Request.Context(), ownerProfileImageURL, shopProfileImageURL, shopCoverImageURL)

		var ve *validation.ValidationError
		switch {
		case errors.Is(err, ErrShopNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		case errors.Is(err, ErrShopAlreadyRegistered):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		case errors.Is(err, ErrRegistrationPending):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		case errors.As(err, &ve):
			c.JSON(http.StatusBadRequest, gin.H{"error": ve.Message})
		default:
			h.logger.Error("retry registration failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to retry registration"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message":         "registration resubmitted for review",
		"registration_id": result.RegistrationID,
	})
}

func (h *Handler) getShopSummary(c *gin.Context) {
	claims := mustClaims(c)

	shop, err := h.svc.GetShopSummary(c.Request.Context(), claims.UserID)
	if err != nil {
		if errors.Is(err, ErrShopNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "no shop found"})
			return
		}
		h.logger.Error("get my shop failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get shop"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"shop": shop})
}

func (h *Handler) getRegistration(c *gin.Context) {
	claims := mustClaims(c)

	reg, err := h.svc.GetRegistrationStatus(c.Request.Context(), claims.UserID)
	if err != nil {
		if errors.Is(err, ErrRegistrationNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "no registration found"})
			return
		}
		h.logger.Error("get my registration failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get registration"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"registration": reg})
}

func (h *Handler) getShopProfile(c *gin.Context) {
	claims := mustClaims(c)

	profile, err := h.svc.GetShopProfile(c.Request.Context(), claims.UserID)
	if err != nil {
		if errors.Is(err, ErrShopNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "no shop found"})
			return
		}
		h.logger.Error("get shop profile failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get shop profile"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"shop": profile})
}

func (h *Handler) updateShopProfile(c *gin.Context) {
	claims := mustClaims(c)

	if err := c.Request.ParseMultipartForm(32 << 20); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var shop struct {
		Name           string                `json:"name"`
		Description    string                `json:"description"`
		AddressLine    string                `json:"address_line"`
		Latitude       float64               `json:"latitude"`
		Longitude      float64               `json:"longitude"`
		ServiceMode    string                `json:"service_mode"`
		CategoryIDs    *[]string             `json:"category_ids"`
		Contacts       *[]ContactInput       `json:"contacts"`
		OperatingHours *[]OperatingHourInput `json:"operating_hours"`
	}
	if raw := c.PostForm("shop"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &shop); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "shop: " + err.Error()})
			return
		}
	}

	input := UpdateShopProfileInput{
		UserID:         claims.UserID,
		Name:           shop.Name,
		Description:    shop.Description,
		AddressLine:    shop.AddressLine,
		Latitude:       shop.Latitude,
		Longitude:      shop.Longitude,
		ServiceMode:    shop.ServiceMode,
		CategoryIDs:    shop.CategoryIDs,
		Contacts:       shop.Contacts,
		OperatingHours: shop.OperatingHours,
	}

	profileImageURL, code, msg := h.uploadImage(c, "shop_profile_image", "shops/profiles")
	if code != 0 {
		c.JSON(code, gin.H{"error": msg})
		return
	}
	input.ProfileImageURL = profileImageURL

	coverImageURL, code, msg := h.uploadImage(c, "shop_cover_image", "shops/covers")
	if code != 0 {
		h.deleteUploadedImages(c.Request.Context(), profileImageURL)
		c.JSON(code, gin.H{"error": msg})
		return
	}
	input.CoverImageURL = coverImageURL

	if err := h.svc.UpdateShopProfile(c.Request.Context(), input); err != nil {
		h.deleteUploadedImages(c.Request.Context(), profileImageURL, coverImageURL)

		var ve *validation.ValidationError
		switch {
		case errors.Is(err, ErrShopNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "no shop found"})
		case errors.Is(err, ErrCategoryNotFound):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		case errors.As(err, &ve):
			c.JSON(http.StatusBadRequest, gin.H{"error": ve.Message})
		default:
			h.logger.Error("update shop profile failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update shop profile"})
		}
		return
	}

	profile, err := h.svc.GetShopProfile(c.Request.Context(), claims.UserID)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"message": "shop profile updated"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"shop": profile})
}

func (h *Handler) listCategories(c *gin.Context) {
	cats, err := h.svc.ListCategories(c.Request.Context())
	if err != nil {
		h.logger.Error("list categories failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list categories"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"categories": cats})
}

func (h *Handler) discoverShops(c *gin.Context) {
	claims := mustClaims(c)

	input := DiscoverShopsInput{
		Search:    c.Query("q"),
		SortBy:    c.Query("sort"),
		MinRating: queryFloat(c, "rating"),
		PriceMin:  queryFloat(c, "price_min"),
		PriceMax:  queryFloat(c, "price_max"),
		Lat:       queryFloat(c, "lat"),
		Lng:       queryFloat(c, "lng"),
		Page:      queryInt(c, "page"),
		Limit:     queryInt(c, "limit"),
	}
	input.MaxDistanceKm = queryFloat(c, "distance")
	if raw := c.Query("categories"); raw != "" {
		input.Categories = strings.Split(raw, ",")
	}

	result, err := h.svc.DiscoverShops(c.Request.Context(), claims.UserID, input)
	if err != nil {
		var ve *validation.ValidationError
		if errors.As(err, &ve) {
			c.JSON(http.StatusBadRequest, gin.H{"error": ve.Message})
			return
		}
		h.logger.Error("discover shops failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to discover shops"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"shops":       result.Shops,
		"total":       result.Total,
		"page":        result.Page,
		"limit":       result.Limit,
		"total_pages": result.TotalPages,
	})
}

func queryFloat(c *gin.Context, key string) *float64 {
	raw := c.Query(key)
	if raw == "" {
		return nil
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return nil
	}
	return &v
}

func queryInt(c *gin.Context, key string) int {
	raw := c.Query(key)
	if raw == "" {
		return 0
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0
	}
	return v
}

func (h *Handler) getShopDetails(c *gin.Context) {
	shopID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid shop id"})
		return
	}
	details, err := h.svc.GetShopDetails(c.Request.Context(), shopID)
	if err != nil {
		if errors.Is(err, ErrShopNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "shop not found"})
			return
		}
		h.logger.Error("get shop details failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get shop details"})
		return
	}
	c.JSON(http.StatusOK, details)
}

func (h *Handler) uploadImage(c *gin.Context, field, folder string) (string, int, string) {
	file, header, err := c.Request.FormFile(field)
	if err != nil {
		return "", 0, ""
	}
	defer file.Close() //nolint:errcheck

	mimeType, err := validation.ValidateImage(file, header.Size)
	if err != nil {
		return "", http.StatusBadRequest, field + ": " + err.Error()
	}

	if _, err := file.Seek(0, 0); err != nil {
		h.logger.Error("file seek failed", zap.String("field", field), zap.Error(err))
		return "", http.StatusInternalServerError, "failed to process " + field
	}

	url, err := h.store.Upload(c.Request.Context(), folder, header.Filename, file, header.Size, mimeType)
	if err != nil {
		h.logger.Error("image upload failed", zap.String("field", field), zap.Error(err))
		return "", http.StatusInternalServerError, "failed to upload " + field
	}
	return url, 0, ""
}

func (h *Handler) deleteUploadedImages(ctx context.Context, urls ...string) {
	for _, url := range urls {
		if url == "" {
			continue
		}
		if err := h.store.DeleteByURL(ctx, url); err != nil {
			h.logger.Warn("failed to delete orphaned image", zap.String("url", url), zap.Error(err))
		}
	}
}

func (h *Handler) createService(c *gin.Context) {
	claims := mustClaims(c)

	var body struct {
		CategoryID        string   `json:"category_id"`
		Name              string   `json:"name"`
		Description       string   `json:"description"`
		PricingMode       string   `json:"pricing_mode"`
		MinPrice          float64  `json:"min_price"`
		MaxPrice          *float64 `json:"max_price"`
		ServiceType       string   `json:"service_type"`
		ServiceMode       string   `json:"service_mode"`
		EstimatedDuration int32    `json:"estimated_duration"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if body.CategoryID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "category_id is required"})
		return
	}
	catID, err := uuid.Parse(body.CategoryID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid category_id"})
		return
	}

	input := CreateServiceInput{
		CategoryID:        catID,
		Name:              body.Name,
		Description:       body.Description,
		PricingMode:       body.PricingMode,
		MinPrice:          body.MinPrice,
		MaxPrice:          body.MaxPrice,
		ServiceType:       body.ServiceType,
		ServiceMode:       body.ServiceMode,
		EstimatedDuration: body.EstimatedDuration,
	}

	item, err := h.svc.CreateService(c.Request.Context(), claims.UserID, input)
	if err != nil {
		var ve *validation.ValidationError
		switch {
		case errors.Is(err, ErrShopNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "no shop found"})
		case errors.Is(err, ErrShopNotApproved):
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		case errors.As(err, &ve):
			c.JSON(http.StatusBadRequest, gin.H{"error": ve.Message})
		default:
			h.logger.Error("create service failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create service"})
		}
		return
	}

	c.JSON(http.StatusCreated, gin.H{"service": item})
}

func (h *Handler) listServices(c *gin.Context) {
	claims := mustClaims(c)

	items, err := h.svc.ListServices(c.Request.Context(), claims.UserID)
	if err != nil {
		switch {
		case errors.Is(err, ErrShopNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "no shop found"})
		case errors.Is(err, ErrShopNotApproved):
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		default:
			h.logger.Error("list services failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list services"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"services": items})
}

// listServicesForTechnicianBooking handles
// GET /shop/bookings/:id/services — lets a technician assigned to a booking
// browse that booking's shop's service catalog (e.g. for the invoice editor).
func (h *Handler) listServicesForTechnicianBooking(c *gin.Context) {
	claims := mustClaims(c)
	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking id"})
		return
	}

	items, err := h.svc.ListServicesForTechnicianBooking(c.Request.Context(), claims.UserID, bookingID)
	if err != nil {
		switch {
		case errors.Is(err, ErrShopNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "booking not found"})
		default:
			h.logger.Error("list services for technician booking failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list services"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"services": items})
}

func (h *Handler) updateService(c *gin.Context) {
	claims := mustClaims(c)

	serviceID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid service id"})
		return
	}

	var body struct {
		CategoryID        *string  `json:"category_id"`
		Name              *string  `json:"name"`
		Description       *string  `json:"description"`
		PricingMode       *string  `json:"pricing_mode"`
		MinPrice          *float64 `json:"min_price"`
		MaxPrice          *float64 `json:"max_price"`
		ServiceType       *string  `json:"service_type"`
		ServiceMode       *string  `json:"service_mode"`
		EstimatedDuration *int32   `json:"estimated_duration"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	patch := PatchServiceInput{
		Name:              body.Name,
		Description:       body.Description,
		PricingMode:       body.PricingMode,
		MinPrice:          body.MinPrice,
		MaxPrice:          body.MaxPrice,
		ServiceType:       body.ServiceType,
		ServiceMode:       body.ServiceMode,
		EstimatedDuration: body.EstimatedDuration,
	}
	if body.CategoryID != nil {
		id, err := uuid.Parse(*body.CategoryID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid category_id"})
			return
		}
		patch.CategoryID = &id
	}

	if err := h.svc.UpdateService(c.Request.Context(), claims.UserID, serviceID, patch); err != nil {
		var ve *validation.ValidationError
		switch {
		case errors.Is(err, ErrShopNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "no shop found"})
		case errors.Is(err, ErrShopNotApproved):
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		case errors.Is(err, ErrServiceNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "service not found"})
		case errors.As(err, &ve):
			c.JSON(http.StatusBadRequest, gin.H{"error": ve.Message})
		default:
			h.logger.Error("update service failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update service"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "service updated"})
}

func (h *Handler) deleteService(c *gin.Context) {
	claims := mustClaims(c)

	serviceID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid service id"})
		return
	}

	if err := h.svc.DeleteService(c.Request.Context(), claims.UserID, serviceID); err != nil {
		switch {
		case errors.Is(err, ErrShopNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "no shop found"})
		case errors.Is(err, ErrShopNotApproved):
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		case errors.Is(err, ErrServiceNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "service not found"})
		default:
			h.logger.Error("delete service failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete service"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "service deleted"})
}

func mustClaims(c *gin.Context) *auth.Claims {
	v, ok := c.Get("claims")
	if !ok {
		panic("BUG: mustClaims called without requireAuth middleware")
	}
	return v.(*auth.Claims)
}

func userResponse(u *auth.User) gin.H {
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
