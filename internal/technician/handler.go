package technician

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/auth"
)

type Handler struct {
	svc    Service
	logger *zap.Logger
}

func NewHandler(svc Service, logger *zap.Logger) *Handler {
	return &Handler{svc: svc, logger: logger}
}

// createTechnician handles POST /shop/technicians.
func (h *Handler) createTechnician(c *gin.Context) {
	claims := mustClaims(c)

	var body struct {
		FullName        string `json:"full_name"`
		Username        string `json:"username"`
		Email           string `json:"email"`
		Password        string `json:"password"`
		PhoneNumber     string `json:"phone_number"`
		ProfileImageURL string `json:"profile_image_url"`
		Schedule        []struct {
			DayOfWeek int16  `json:"day_of_week"`
			IsOff     bool   `json:"is_off"`
			StartTime string `json:"start_time"`
			EndTime   string `json:"end_time"`
		} `json:"schedule"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if body.FullName == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "full_name is required"})
		return
	}
	if body.Username == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "username is required"})
		return
	}
	if body.PhoneNumber == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "phone_number is required"})
		return
	}
	if body.ProfileImageURL == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "profile_image_url is required"})
		return
	}
	if len(body.Password) < 8 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "password must be at least 8 characters"})
		return
	}

	seen := make(map[int16]bool)
	schedule := make([]ScheduleInput, 0, len(body.Schedule))
	for _, s := range body.Schedule {
		if seen[s.DayOfWeek] {
			c.JSON(http.StatusBadRequest, gin.H{"error": "duplicate day_of_week in schedule"})
			return
		}
		seen[s.DayOfWeek] = true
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
		ProfileImageURL: body.ProfileImageURL,
		Schedule:        schedule,
	}

	info, err := h.svc.CreateTechnician(c.Request.Context(), claims.UserID, input)
	if err != nil {
		switch {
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

// listTechnicians handles GET /shop/technicians.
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

// getTechnician handles GET /shop/technicians/:id.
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

// updateTechnician handles PATCH /shop/technicians/:id.
func (h *Handler) updateTechnician(c *gin.Context) {
	claims := mustClaims(c)

	techID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid technician id"})
		return
	}

	var body struct {
		FullName        *string `json:"full_name"`
		Username        *string `json:"username"`
		Email           *string `json:"email"`
		PhoneNumber     *string `json:"phone_number"`
		ProfileImageURL *string `json:"profile_image_url"`
		Password        *string `json:"password"`
		Schedule        *[]struct {
			DayOfWeek int16  `json:"day_of_week"`
			IsOff     bool   `json:"is_off"`
			StartTime string `json:"start_time"`
			EndTime   string `json:"end_time"`
		} `json:"schedule"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if body.Password != nil && len(*body.Password) < 8 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "password must be at least 8 characters"})
		return
	}

	var schedule *[]ScheduleInput
	if body.Schedule != nil {
		seen := make(map[int16]bool)
		entries := make([]ScheduleInput, 0, len(*body.Schedule))
		for _, s := range *body.Schedule {
			if seen[s.DayOfWeek] {
				c.JSON(http.StatusBadRequest, gin.H{"error": "duplicate day_of_week in schedule"})
				return
			}
			seen[s.DayOfWeek] = true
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
		FullName:        body.FullName,
		Username:        body.Username,
		Email:           body.Email,
		PhoneNumber:     body.PhoneNumber,
		ProfileImageURL: body.ProfileImageURL,
		Password:        body.Password,
		Schedule:        schedule,
	}

	var ve *ValidationError
	if err := h.svc.UpdateTechnician(c.Request.Context(), claims.UserID, techID, input); err != nil {
		switch {
		case errors.As(err, &ve):
			c.JSON(http.StatusBadRequest, gin.H{"error": ve.Error()})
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

// deleteTechnician handles DELETE /shop/technicians/:id.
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

func mustClaims(c *gin.Context) *auth.Claims {
	v, ok := c.Get("claims")
	if !ok {
		panic("BUG: mustClaims called without requireAuth middleware")
	}
	return v.(*auth.Claims)
}
