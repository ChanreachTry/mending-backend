package invoice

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

// getInvoice handles GET /bookings/:id/invoice
func (h *Handler) getInvoice(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking id"})
		return
	}

	inv, err := h.svc.GetInvoice(c.Request.Context(), claims.UserID, bookingID)
	if err != nil {
		h.handleErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"invoice": inv})
}

// replaceItems handles PUT /bookings/:id/invoice/items. Shop owners submit
// the full draft (items + prices + discount); technicians submit items only
// (no price, no discount) and the service preserves/sets prices server-side.
func (h *Handler) replaceItems(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking id"})
		return
	}

	if claims.Role == "technician" {
		var body TechnicianReplaceItemsInput
		if err := c.ShouldBindJSON(&body); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		inv, err := h.svc.ReplaceItemsAsTechnician(c.Request.Context(), claims.UserID, bookingID, body.Items)
		if err != nil {
			h.handleErr(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"invoice": inv})
		return
	}

	var body ReplaceItemsInput
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	inv, err := h.svc.ReplaceItems(c.Request.Context(), claims.UserID, bookingID, body.Items, body.Discount)
	if err != nil {
		h.handleErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"invoice": inv})
}

// finalizeInvoice handles POST /bookings/:id/invoice/finalize
func (h *Handler) finalizeInvoice(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking id"})
		return
	}

	inv, err := h.svc.FinalizeInvoice(c.Request.Context(), claims.UserID, bookingID)
	if err != nil {
		h.handleErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"invoice": inv})
}

// ---- helpers ----

func (h *Handler) handleErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrInvoiceNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errors.Is(err, ErrForbidden):
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
	case errors.Is(err, ErrFinalized):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case errors.Is(err, ErrNotCompleted):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case errors.Is(err, ErrNotEditableByTechnician):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case errors.Is(err, ErrCannotRemoveOriginalService):
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
	case errors.Is(err, ErrUnpricedItems):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	default:
		h.logger.Error("invoice operation failed", zap.Error(err))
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
