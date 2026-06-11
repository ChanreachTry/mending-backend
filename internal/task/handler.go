package task

import (
	"errors"
	"net/http"
	"strconv"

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

// listTasks handles GET /tasks
func (h *Handler) listTasks(c *gin.Context) {
	claims := mustClaims(c)

	f := TaskFilter{
		Status:   c.Query("status"),
		Page:     queryInt(c, "page", 1),
		PageSize: queryInt(c, "page_size", 20),
	}

	items, total, err := h.svc.ListMyTasks(c.Request.Context(), claims.UserID, f)
	if err != nil {
		h.handleCommonErr(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"tasks":     items,
		"total":     total,
		"page":      f.Page,
		"page_size": f.PageSize,
	})
}

// getTask handles GET /tasks/:id
func (h *Handler) getTask(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid task id"})
		return
	}

	detail, err := h.svc.GetMyTask(c.Request.Context(), claims.UserID, bookingID)
	if err != nil {
		h.handleCommonErr(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{"task": detail})
}

// updateTaskStatus handles PATCH /tasks/:id/status
func (h *Handler) updateTaskStatus(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid task id"})
		return
	}

	var body UpdateStatusInput
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Validate status value is one of the technician-driveable states.
	allowed := map[string]bool{
		"on_the_way": true,
		"arrived":    true,
		"checking":   true,
		"repairing":  true,
		"completed":  true,
	}
	if !allowed[body.Status] {
		c.JSON(http.StatusBadRequest, gin.H{"error": "status must be one of: on_the_way, arrived, checking, repairing, completed"})
		return
	}

	if err := h.svc.UpdateTaskStatus(c.Request.Context(), claims.UserID, bookingID, body.Status, body.Note); err != nil {
		switch {
		case errors.Is(err, ErrTaskNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		case errors.Is(err, ErrTechnicianNotActive):
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		case errors.Is(err, ErrInvalidTransition):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		case errors.Is(err, ErrReportSummaryRequired):
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": err.Error()})
		default:
			h.logger.Error("update task status failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update task status"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "status updated to " + body.Status})
}

// getRepairReport handles GET /tasks/:id/report
func (h *Handler) getRepairReport(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid task id"})
		return
	}

	rr, err := h.svc.GetRepairReport(c.Request.Context(), claims.UserID, bookingID)
	if err != nil {
		switch {
		case errors.Is(err, ErrTaskNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "task not found"})
		case errors.Is(err, ErrReportNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "repair report not found — work must be in checking status first"})
		default:
			h.handleCommonErr(c, err)
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"report": rr})
}

// updateRepairSummary handles PATCH /tasks/:id/report
func (h *Handler) updateRepairSummary(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid task id"})
		return
	}

	var body UpdateReportInput
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	rr, err := h.svc.UpdateRepairSummary(c.Request.Context(), claims.UserID, bookingID, body.Summary)
	if err != nil {
		switch {
		case errors.Is(err, ErrTaskNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "task not found"})
		case errors.Is(err, ErrReportNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "repair report not found"})
		default:
			h.handleCommonErr(c, err)
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"report": rr})
}

// addReportImage handles POST /tasks/:id/report/images
func (h *Handler) addReportImage(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid task id"})
		return
	}

	var body struct {
		BookingServiceID string `json:"booking_service_id" binding:"required"`
		ImageURL         string `json:"image_url" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	serviceID, err := uuid.Parse(body.BookingServiceID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking_service_id"})
		return
	}

	img, err := h.svc.AddReportImage(c.Request.Context(), claims.UserID, bookingID, serviceID, body.ImageURL)
	if err != nil {
		switch {
		case errors.Is(err, ErrTaskNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "task not found"})
		case errors.Is(err, ErrServiceNotInBooking):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		case errors.Is(err, ErrReportNotFound):
			c.JSON(http.StatusConflict, gin.H{"error": "repair report not found — start checking first"})
		case errors.Is(err, ErrImageLimitReached):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		default:
			h.handleCommonErr(c, err)
		}
		return
	}

	c.JSON(http.StatusCreated, gin.H{"image": img})
}

// ---- helpers ----

func (h *Handler) handleCommonErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrTechnicianNotActive):
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
	case errors.Is(err, ErrTaskNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	default:
		h.logger.Error("task operation failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "operation failed"})
	}
}

func mustClaims(c *gin.Context) *auth.Claims {
	v, ok := c.Get("claims")
	if !ok {
		panic("BUG: mustClaims called without requireAuth middleware")
	}
	return v.(*auth.Claims)
}

func queryInt(c *gin.Context, key string, defaultVal int) int {
	v, err := strconv.Atoi(c.DefaultQuery(key, strconv.Itoa(defaultVal)))
	if err != nil || v < 1 {
		return defaultVal
	}
	return v
}
