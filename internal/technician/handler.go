package technician

import (
	"context"
	"encoding/json"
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

func (h *Handler) createTechnician(c *gin.Context) {
	claims := mustClaims(c)

	if err := c.Request.ParseMultipartForm(10 << 20); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var body struct {
		FullName    string `json:"full_name"`
		Username    string `json:"username"`
		Email       string `json:"email"`
		Password    string `json:"password"`
		PhoneNumber string `json:"phone_number"`
		Schedule    []struct {
			DayOfWeek int16  `json:"day_of_week"`
			IsOff     bool   `json:"is_off"`
			StartTime string `json:"start_time"`
			EndTime   string `json:"end_time"`
		} `json:"schedule"`
	}
	if raw := c.PostForm("technician"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &body); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "technician: " + err.Error()})
			return
		}
	}

	profileImageURL, code, msg := h.uploadImage(c, "profile_image", "profiles")
	if code != 0 {
		c.JSON(code, gin.H{"error": msg})
		return
	}

	schedule := make([]ScheduleInput, 0, len(body.Schedule))
	for _, s := range body.Schedule {
		schedule = append(schedule, ScheduleInput{
			DayOfWeek: s.DayOfWeek,
			IsOff:     s.IsOff,
			StartTime: s.StartTime,
			EndTime:   s.EndTime,
		})
	}

	input := CreateTechnicianInput{
		FullName:        body.FullName,
		Username:        body.Username,
		Email:           body.Email,
		Password:        body.Password,
		PhoneNumber:     body.PhoneNumber,
		ProfileImageURL: profileImageURL,
		Schedule:        schedule,
	}

	info, err := h.svc.CreateTechnician(c.Request.Context(), claims.UserID, input)
	if err != nil {
		h.deleteUploadedImages(c.Request.Context(), profileImageURL)

		var ve *validation.ValidationError
		switch {
		case errors.As(err, &ve):
			c.JSON(http.StatusBadRequest, gin.H{"error": ve.Message})
		case errors.Is(err, ErrShopNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "no shop found"})
		case errors.Is(err, ErrShopNotApproved):
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		case errors.Is(err, ErrUsernameTaken):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		case errors.Is(err, ErrEmailTaken):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		default:
			h.logger.Error("create technician failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create technician"})
		}
		return
	}

	c.JSON(http.StatusCreated, gin.H{"technician": info})
}

func (h *Handler) listTechnicians(c *gin.Context) {
	claims := mustClaims(c)

	items, err := h.svc.ListTechnicians(c.Request.Context(), claims.UserID)
	if err != nil {
		switch {
		case errors.Is(err, ErrShopNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "no shop found"})
		case errors.Is(err, ErrShopNotApproved):
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		default:
			h.logger.Error("list technicians failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list technicians"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"technicians": items})
}

func (h *Handler) getTechnician(c *gin.Context) {
	claims := mustClaims(c)

	techID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid technician id"})
		return
	}

	info, err := h.svc.GetTechnician(c.Request.Context(), claims.UserID, techID)
	if err != nil {
		switch {
		case errors.Is(err, ErrShopNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "no shop found"})
		case errors.Is(err, ErrShopNotApproved):
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		case errors.Is(err, ErrTechnicianNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "technician not found"})
		default:
			h.logger.Error("get technician failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get technician"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"technician": info})
}

func (h *Handler) updateTechnician(c *gin.Context) {
	claims := mustClaims(c)

	techID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid technician id"})
		return
	}

	if err := c.Request.ParseMultipartForm(10 << 20); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var body struct {
		FullName    *string `json:"full_name"`
		Username    *string `json:"username"`
		Email       *string `json:"email"`
		PhoneNumber *string `json:"phone_number"`
		Password    *string `json:"password"`
		Schedule    *[]struct {
			DayOfWeek int16  `json:"day_of_week"`
			IsOff     bool   `json:"is_off"`
			StartTime string `json:"start_time"`
			EndTime   string `json:"end_time"`
		} `json:"schedule"`
	}
	if raw := c.PostForm("technician"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &body); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "technician: " + err.Error()})
			return
		}
	}

	profileImageURL, code, msg := h.uploadImage(c, "profile_image", "profiles")
	if code != 0 {
		c.JSON(code, gin.H{"error": msg})
		return
	}

	var schedule *[]ScheduleInput
	if body.Schedule != nil {
		entries := make([]ScheduleInput, 0, len(*body.Schedule))
		for _, s := range *body.Schedule {
			entries = append(entries, ScheduleInput{
				DayOfWeek: s.DayOfWeek,
				IsOff:     s.IsOff,
				StartTime: s.StartTime,
				EndTime:   s.EndTime,
			})
		}
		schedule = &entries
	}

	input := PatchTechnicianInput{
		FullName:    body.FullName,
		Username:    body.Username,
		Email:       body.Email,
		PhoneNumber: body.PhoneNumber,
		Password:    body.Password,
		Schedule:    schedule,
	}
	if profileImageURL != "" {
		input.ProfileImageURL = &profileImageURL
	}

	var ve *validation.ValidationError
	if err := h.svc.UpdateTechnician(c.Request.Context(), claims.UserID, techID, input); err != nil {
		h.deleteUploadedImages(c.Request.Context(), profileImageURL)

		switch {
		case errors.As(err, &ve):
			c.JSON(http.StatusBadRequest, gin.H{"error": ve.Message})
		case errors.Is(err, ErrShopNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "no shop found"})
		case errors.Is(err, ErrShopNotApproved):
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		case errors.Is(err, ErrTechnicianNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "technician not found"})
		case errors.Is(err, ErrUsernameTaken):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		case errors.Is(err, ErrEmailTaken):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		default:
			h.logger.Error("update technician failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update technician"})
		}
		return
	}

	info, err := h.svc.GetTechnician(c.Request.Context(), claims.UserID, techID)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"message": "technician updated"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"technician": info})
}

func (h *Handler) resendTechnicianEmailVerification(c *gin.Context) {
	claims := mustClaims(c)

	techID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid technician id"})
		return
	}

	if err := h.svc.ResendEmailVerification(c.Request.Context(), claims.UserID, techID); err != nil {
		switch {
		case errors.Is(err, ErrShopNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "no shop found"})
		case errors.Is(err, ErrShopNotApproved):
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		case errors.Is(err, ErrTechnicianNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "technician not found"})
		case errors.Is(err, ErrNoEmailOnFile):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		case errors.Is(err, ErrEmailAlreadyVerified):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		default:
			h.logger.Error("resend technician email verification failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to send verification email"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "verification email sent"})
}

func (h *Handler) deleteTechnician(c *gin.Context) {
	claims := mustClaims(c)

	techID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid technician id"})
		return
	}

	if err := h.svc.DeleteTechnician(c.Request.Context(), claims.UserID, techID); err != nil {
		switch {
		case errors.Is(err, ErrShopNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "no shop found"})
		case errors.Is(err, ErrShopNotApproved):
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		case errors.Is(err, ErrTechnicianNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "technician not found"})
		default:
			h.logger.Error("delete technician failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete technician"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "technician removed"})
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

func mustClaims(c *gin.Context) *auth.Claims {
	v, ok := c.Get("claims")
	if !ok {
		panic("BUG: mustClaims called without requireAuth middleware")
	}
	return v.(*auth.Claims)
}
