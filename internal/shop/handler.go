package shop

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/gabriel-vasile/mimetype"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/auth"
	"github.com/ChanreachTry/mending-backend/internal/storage"
	"github.com/ChanreachTry/mending-backend/internal/validation"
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
		Latitude       *float64             `json:"latitude"`
		Longitude      *float64             `json:"longitude"`
		ServiceMode    string               `json:"service_mode"`
		CategoryIDs    []string             `json:"category_ids"`
		Contacts       []ContactInput       `json:"contacts"`
		OperatingHours []OperatingHourInput `json:"operating_hours"`
	}
	if err := json.Unmarshal([]byte(shopRaw), &shop); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "shop: " + err.Error()})
		return
	}

	switch {
	case owner.PhoneNumber == "":
		c.JSON(http.StatusBadRequest, gin.H{"error": "owner.phone_number is required"})
		return
	case shop.Name == "":
		c.JSON(http.StatusBadRequest, gin.H{"error": "shop.name is required"})
		return
	case shop.AddressLine == "" || shop.Latitude == nil || shop.Longitude == nil:
		c.JSON(http.StatusBadRequest, gin.H{"error": "shop.address_line, latitude, and longitude are required"})
		return
	case shop.ServiceMode == "":
		c.JSON(http.StatusBadRequest, gin.H{"error": "shop.service_mode is required"})
		return
	case len(shop.Contacts) == 0:
		c.JSON(http.StatusBadRequest, gin.H{"error": "shop.contacts is required (at least 1)"})
		return
	case len(shop.OperatingHours) == 0:
		c.JSON(http.StatusBadRequest, gin.H{"error": "shop.operating_hours must cover all 7 days"})
		return
	case len(shop.CategoryIDs) == 0:
		c.JSON(http.StatusBadRequest, gin.H{"error": "shop.category_ids is required (at least 1)"})
		return
	}

	if _, _, err := c.Request.FormFile("shop_profile_image"); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "shop_profile_image is required"})
		return
	}
	if _, _, err := c.Request.FormFile("shop_cover_image"); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "shop_cover_image is required"})
		return
	}

	normalizedPhone, err := validation.NormalizeCambodiaPhone(owner.PhoneNumber)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if err := validation.ValidateCambodiaCoordinates(*shop.Latitude, *shop.Longitude); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if err := validateOperatingHours(shop.OperatingHours); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	categoryIDs := make([]uuid.UUID, 0, len(shop.CategoryIDs))
	for _, s := range shop.CategoryIDs {
		id, err := uuid.Parse(s)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid category_id: " + s})
			return
		}
		categoryIDs = append(categoryIDs, id)
	}

	ownerProfileImageURL, code, msg := h.uploadOptionalImage(c, "profile_image", "profiles")
	if code != 0 {
		c.JSON(code, gin.H{"error": msg})
		return
	}

	shopProfileImageURL, code, msg := h.uploadOptionalImage(c, "shop_profile_image", "shops")
	if code != 0 {
		c.JSON(code, gin.H{"error": msg})
		return
	}

	shopCoverImageURL, code, msg := h.uploadOptionalImage(c, "shop_cover_image", "shops")
	if code != 0 {
		c.JSON(code, gin.H{"error": msg})
		return
	}

	input := RegisterShopInput{
		UserID:              claims.UserID,
		FullName:            owner.FullName,
		PhoneNumber:         normalizedPhone,
		ProfileImageURL:     ownerProfileImageURL,
		ShopName:            shop.Name,
		Description:         shop.Description,
		ShopProfileImageURL: shopProfileImageURL,
		CoverImageURL:       shopCoverImageURL,
		AddressLine:         shop.AddressLine,
		Latitude:            *shop.Latitude,
		Longitude:           *shop.Longitude,
		ServiceMode:         shop.ServiceMode,
		CategoryIDs:         categoryIDs,
		Contacts:            shop.Contacts,
		OperatingHours:      shop.OperatingHours,
	}

	result, err := h.svc.RegisterShop(c.Request.Context(), input)
	if err != nil {
		switch {
		case errors.Is(err, ErrShopRegistrationAlreadySubmitted):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		case errors.Is(err, ErrCategoryNotFound):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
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

func validateOperatingHours(hours []OperatingHourInput) error {
	if len(hours) != 7 {
		return fmt.Errorf("operating_hours must cover all 7 days")
	}
	seen := make(map[int16]bool, 7)
	for _, oh := range hours {
		if oh.DayOfWeek < 0 || oh.DayOfWeek > 6 {
			return fmt.Errorf("operating_hours: day_of_week must be 0 (Sunday) through 6 (Saturday), got %d", oh.DayOfWeek)
		}
		if seen[oh.DayOfWeek] {
			return fmt.Errorf("operating_hours: day_of_week %d is duplicated", oh.DayOfWeek)
		}
		seen[oh.DayOfWeek] = true

		if oh.IsClosed {
			continue
		}
		openTime, err := parseTime(oh.OpenTime)
		if err != nil || !openTime.Valid {
			return fmt.Errorf("operating_hours: day %d has an invalid open_time (expected HH:MM)", oh.DayOfWeek)
		}
		closeTime, err := parseTime(oh.CloseTime)
		if err != nil || !closeTime.Valid {
			return fmt.Errorf("operating_hours: day %d has an invalid close_time (expected HH:MM)", oh.DayOfWeek)
		}
		if openTime.Microseconds >= closeTime.Microseconds {
			return fmt.Errorf("operating_hours: day %d open_time must be before close_time", oh.DayOfWeek)
		}
	}
	return nil
}

func (h *Handler) retryRegistration(c *gin.Context) {
	claims := mustClaims(c)

	if err := c.Request.ParseMultipartForm(32 << 20); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	input, code, msg := h.parseUpdateShopInput(c, claims.UserID)
	if code != 0 {
		c.JSON(code, gin.H{"error": msg})
		return
	}

	result, err := h.svc.RetryRegistration(c.Request.Context(), input)
	if err != nil {
		switch {
		case errors.Is(err, ErrShopNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		case errors.Is(err, ErrShopAlreadyRegistered):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		case errors.Is(err, ErrRegistrationPending):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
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

func (h *Handler) parseUpdateShopInput(c *gin.Context, userID uuid.UUID) (UpdateShopInput, int, string) {
	input := UpdateShopInput{
		UserID:      userID,
		Name:        c.PostForm("name"),
		Description: c.PostForm("description"),
		ServiceMode: c.PostForm("service_mode"),
		AddressLine: c.PostForm("address_line"),
	}

	if input.AddressLine != "" {
		lat, err := strconv.ParseFloat(c.PostForm("latitude"), 64)
		if err != nil {
			return UpdateShopInput{}, http.StatusBadRequest, "latitude must be a valid number"
		}
		lng, err := strconv.ParseFloat(c.PostForm("longitude"), 64)
		if err != nil {
			return UpdateShopInput{}, http.StatusBadRequest, "longitude must be a valid number"
		}
		if err := validation.ValidateCambodiaCoordinates(lat, lng); err != nil {
			return UpdateShopInput{}, http.StatusBadRequest, err.Error()
		}
		input.Latitude = lat
		input.Longitude = lng
	}

	profileImageURL, code, msg := h.uploadOptionalImage(c, "shop_profile_image", "shops")
	if code != 0 {
		return UpdateShopInput{}, code, msg
	}
	input.ProfileImageURL = profileImageURL

	coverImageURL, code, msg := h.uploadOptionalImage(c, "shop_cover_image", "shops")
	if code != 0 {
		return UpdateShopInput{}, code, msg
	}
	input.CoverImageURL = coverImageURL

	if raw, ok := c.GetPostForm("contacts"); ok {
		var parsed []ContactInput
		if raw != "" {
			if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
				return UpdateShopInput{}, http.StatusBadRequest, "contacts: invalid JSON"
			}
		}
		input.Contacts = &parsed
	}

	if raw, ok := c.GetPostForm("operating_hours"); ok {
		var parsed []OperatingHourInput
		if raw != "" {
			if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
				return UpdateShopInput{}, http.StatusBadRequest, "operating_hours: invalid JSON"
			}
			if err := validateOperatingHours(parsed); err != nil {
				return UpdateShopInput{}, http.StatusBadRequest, err.Error()
			}
		}
		input.OperatingHours = &parsed
	}

	if raw, ok := c.GetPostForm("category_ids"); ok {
		var rawIDs []string
		if raw != "" {
			if err := json.Unmarshal([]byte(raw), &rawIDs); err != nil {
				return UpdateShopInput{}, http.StatusBadRequest, "category_ids: invalid JSON"
			}
		}
		ids := make([]uuid.UUID, 0, len(rawIDs))
		for _, s := range rawIDs {
			id, err := uuid.Parse(s)
			if err != nil {
				return UpdateShopInput{}, http.StatusBadRequest, "invalid category_id: " + s
			}
			ids = append(ids, id)
		}
		input.CategoryIDs = &ids
	}

	return input, 0, ""
}

func (h *Handler) updateShopProfile(c *gin.Context) {
	claims := mustClaims(c)

	if err := c.Request.ParseMultipartForm(32 << 20); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	input, code, msg := h.parseUpdateShopInput(c, claims.UserID)
	if code != 0 {
		c.JSON(code, gin.H{"error": msg})
		return
	}

	if err := h.svc.UpdateShopProfile(c.Request.Context(), input); err != nil {
		switch {
		case errors.Is(err, ErrShopNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "no shop found"})
		case errors.Is(err, ErrCategoryNotFound):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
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
	shops, err := h.svc.DiscoverShops(c.Request.Context())
	if err != nil {
		h.logger.Error("discover shops failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to discover shops"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"shops": shops})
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

func (h *Handler) uploadOptionalImage(c *gin.Context, field, folder string) (string, int, string) {
	file, header, err := c.Request.FormFile(field)
	if err != nil {
		return "", 0, ""
	}
	defer file.Close() //nolint:errcheck

	if header.Size > 5<<20 {
		return "", http.StatusBadRequest, field + ": max 5MB"
	}

	mime, err := mimetype.DetectReader(file)
	if err != nil || !allowedImageTypes[mime.String()] {
		return "", http.StatusBadRequest, field + ": only jpeg, png, webp allowed"
	}

	if _, err := file.Seek(0, 0); err != nil {
		h.logger.Error("file seek failed", zap.String("field", field), zap.Error(err))
		return "", http.StatusInternalServerError, "failed to process " + field
	}

	url, err := h.store.Upload(c.Request.Context(), folder, header.Filename, file, header.Size, mime.String())
	if err != nil {
		h.logger.Error("image upload failed", zap.String("field", field), zap.Error(err))
		return "", http.StatusInternalServerError, "failed to upload " + field
	}
	return url, 0, ""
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

	if body.Name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name is required"})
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
	switch body.PricingMode {
	case "fixed", "range":
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "pricing_mode must be fixed or range"})
		return
	}
	if body.MinPrice < 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "min_price must be >= 0"})
		return
	}
	if body.PricingMode == "fixed" && body.MaxPrice != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "max_price must not be set for fixed pricing"})
		return
	}
	if body.PricingMode == "range" && body.MaxPrice == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "max_price is required for range pricing"})
		return
	}
	if body.PricingMode == "range" && *body.MaxPrice <= body.MinPrice {
		c.JSON(http.StatusBadRequest, gin.H{"error": "max_price must be greater than min_price"})
		return
	}
	switch body.ServiceType {
	case "standard", "diagnostic":
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "service_type must be standard or diagnostic"})
		return
	}
	switch body.ServiceMode {
	case "in_store", "on_site":
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "service_mode must be in_store or on_site"})
		return
	}
	if body.EstimatedDuration <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "estimated_duration must be > 0"})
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
		var ve *ValidationError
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

	if body.Name != nil && *body.Name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name must not be empty"})
		return
	}
	if body.PricingMode != nil {
		switch *body.PricingMode {
		case "fixed", "range":
		default:
			c.JSON(http.StatusBadRequest, gin.H{"error": "pricing_mode must be fixed or range"})
			return
		}
		if *body.PricingMode == "range" && body.MaxPrice == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "max_price is required when changing to range pricing"})
			return
		}
	}
	if body.MinPrice != nil && *body.MinPrice < 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "min_price must be >= 0"})
		return
	}
	if body.ServiceType != nil {
		switch *body.ServiceType {
		case "standard", "diagnostic":
		default:
			c.JSON(http.StatusBadRequest, gin.H{"error": "service_type must be standard or diagnostic"})
			return
		}
	}
	if body.ServiceMode != nil {
		switch *body.ServiceMode {
		case "in_store", "on_site":
		default:
			c.JSON(http.StatusBadRequest, gin.H{"error": "service_mode must be in_store or on_site"})
			return
		}
	}
	if body.EstimatedDuration != nil && *body.EstimatedDuration <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "estimated_duration must be > 0"})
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
		var ve *ValidationError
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
