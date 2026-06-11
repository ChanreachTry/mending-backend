package admin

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

// listRegistrations handles GET /admin/shop-registrations
// Query params: status (pending|approved|rejected), limit, offset
func (h *Handler) listRegistrations(c *gin.Context) {
	status := c.Query("status")
	switch status {
	case "", "pending", "approved", "rejected":
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "status must be pending, approved, or rejected"})
		return
	}

	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))
	if limit < 1 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}

	items, total, err := h.svc.ListRegistrations(c.Request.Context(), status, limit, offset)
	if err != nil {
		h.logger.Error("list registrations failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list registrations"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"registrations": items,
		"total":         total,
		"limit":         limit,
		"offset":        offset,
	})
}

// getRegistrationDetail handles GET /admin/shop-registrations/:id
func (h *Handler) getRegistrationDetail(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid registration id"})
		return
	}

	detail, err := h.svc.GetRegistrationDetail(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, ErrRegistrationNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "registration not found"})
			return
		}
		h.logger.Error("get registration detail failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get registration"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"registration": detail})
}

// approveRegistration handles POST /admin/shop-registrations/:id/approve
func (h *Handler) approveRegistration(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid registration id"})
		return
	}

	var body struct {
		Reason string `json:"reason"`
	}
	_ = c.ShouldBindJSON(&body) // reason is optional for approval

	claims := mustClaims(c)

	if err := h.svc.ApproveRegistration(c.Request.Context(), ReviewInput{
		RegistrationID: id,
		ReviewerID:     claims.UserID,
		Reason:         body.Reason,
	}); err != nil {
		switch {
		case errors.Is(err, ErrRegistrationNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "registration not found"})
		case errors.Is(err, ErrRegistrationNotPending):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		default:
			h.logger.Error("approve registration failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to approve registration"})
		}
		return
	}

	c.Status(http.StatusNoContent)
}

// rejectRegistration handles POST /admin/shop-registrations/:id/reject
func (h *Handler) rejectRegistration(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid registration id"})
		return
	}

	var body struct {
		Reason string `json:"reason" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "reason is required"})
		return
	}

	claims := mustClaims(c)

	if err := h.svc.RejectRegistration(c.Request.Context(), ReviewInput{
		RegistrationID: id,
		ReviewerID:     claims.UserID,
		Reason:         body.Reason,
	}); err != nil {
		switch {
		case errors.Is(err, ErrRegistrationNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "registration not found"})
		case errors.Is(err, ErrRegistrationNotPending):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		default:
			h.logger.Error("reject registration failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to reject registration"})
		}
		return
	}

	c.Status(http.StatusNoContent)
}

func mustClaims(c *gin.Context) *auth.Claims {
	v, ok := c.Get("claims")
	if !ok {
		panic("BUG: mustClaims called without requireAuth middleware")
	}
	return v.(*auth.Claims)
}
