package review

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

// listShopReviews handles GET /shops/:shopId/reviews
func (h *Handler) listShopReviews(c *gin.Context) {
	shopID, err := uuid.Parse(c.Param("shopId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid shop id"})
		return
	}

	f := ReviewFilter{
		Page:     queryInt(c, "page", 1),
		PageSize: queryInt(c, "page_size", 10),
	}

	reviews, total, err := h.svc.ListShopReviews(c.Request.Context(), shopID, f)
	if err != nil {
		h.handleErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"reviews":   reviews,
		"total":     total,
		"page":      f.Page,
		"page_size": f.PageSize,
	})
}

// getReview handles GET /bookings/:id/review
func (h *Handler) getReview(c *gin.Context) {
	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking id"})
		return
	}

	rv, err := h.svc.GetByBookingID(c.Request.Context(), bookingID)
	if err != nil {
		h.handleErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"review": rv})
}

// createReview handles POST /bookings/:id/review
func (h *Handler) createReview(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking id"})
		return
	}

	var body CreateReviewInput
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	rv, err := h.svc.CreateReview(c.Request.Context(), claims.UserID, bookingID, body.Rating, body.Comment)
	if err != nil {
		h.handleErr(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"review": rv})
}

// updateReview handles PATCH /bookings/:id/review
func (h *Handler) updateReview(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking id"})
		return
	}

	var body EditReviewInput
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	rv, err := h.svc.UpdateReview(c.Request.Context(), claims.UserID, bookingID, body.Rating, body.Comment)
	if err != nil {
		h.handleErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"review": rv})
}

// deleteReview handles DELETE /bookings/:id/review
func (h *Handler) deleteReview(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking id"})
		return
	}

	if err := h.svc.DeleteReview(c.Request.Context(), claims.UserID, bookingID); err != nil {
		h.handleErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "review deleted"})
}

// addImage handles POST /bookings/:id/review/images
func (h *Handler) addImage(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking id"})
		return
	}

	var body AddImageInput
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	img, err := h.svc.AddImage(c.Request.Context(), claims.UserID, bookingID, body.ImageURL, body.SortOrder)
	if err != nil {
		h.handleErr(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"image": img})
}

// deleteImage handles DELETE /bookings/:id/review/images/:image_id
func (h *Handler) deleteImage(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking id"})
		return
	}
	imageID, err := uuid.Parse(c.Param("image_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid image id"})
		return
	}

	if err := h.svc.DeleteImage(c.Request.Context(), claims.UserID, bookingID, imageID); err != nil {
		h.handleErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "image deleted"})
}

// createReply handles POST /bookings/:id/review/reply
func (h *Handler) createReply(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking id"})
		return
	}

	var body CreateReplyInput
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	rp, err := h.svc.CreateReply(c.Request.Context(), claims.UserID, bookingID, body.Comment)
	if err != nil {
		h.handleErr(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"reply": rp})
}

// updateReply handles PATCH /bookings/:id/review/reply
func (h *Handler) updateReply(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking id"})
		return
	}

	var body EditReplyInput
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	rp, err := h.svc.UpdateReply(c.Request.Context(), claims.UserID, bookingID, body.Comment)
	if err != nil {
		h.handleErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"reply": rp})
}

// deleteReply handles DELETE /bookings/:id/review/reply
func (h *Handler) deleteReply(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking id"})
		return
	}

	if err := h.svc.DeleteReply(c.Request.Context(), claims.UserID, bookingID); err != nil {
		h.handleErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "reply deleted"})
}

// ---- helpers ----

func (h *Handler) handleErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrReviewNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errors.Is(err, ErrImageNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errors.Is(err, ErrReplyNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errors.Is(err, ErrBookingNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errors.Is(err, ErrForbidden):
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
	case errors.Is(err, ErrReviewExists):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case errors.Is(err, ErrReplyExists):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case errors.Is(err, ErrNotReviewable):
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": err.Error()})
	default:
		h.logger.Error("review operation failed", zap.Error(err))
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
