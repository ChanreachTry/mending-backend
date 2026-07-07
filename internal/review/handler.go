package review

import (
	"context"
	"errors"
	"net/http"
	"strconv"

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

// createReview handles POST /bookings/:id/review (multipart: rating,
// comment, and up to 3 "images" files — submitted together rather than
// uploaded one-by-one through the generic /api/v1/upload endpoint).
func (h *Handler) createReview(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking id"})
		return
	}

	rating, comment, isAnonymous, ok := h.parseReviewForm(c)
	if !ok {
		return
	}

	if err := c.Request.ParseMultipartForm(32 << 20); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	imageURLs, status, errMsg := h.uploadReviewImages(c, "images")
	if errMsg != "" {
		c.JSON(status, gin.H{"error": errMsg})
		return
	}

	rv, err := h.svc.CreateReview(c.Request.Context(), claims.UserID, bookingID, rating, comment, isAnonymous, imageURLs)
	if err != nil {
		h.deleteUploadedImages(c.Request.Context(), imageURLs...)
		h.handleErr(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"review": rv})
}

// updateReview handles PATCH /bookings/:id/review (multipart: rating,
// comment, repeated "remove_image_ids" of existing images to drop, and up
// to 3 new "images" files to add — all in the same request).
func (h *Handler) updateReview(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking id"})
		return
	}

	rating, comment, isAnonymous, ok := h.parseReviewForm(c)
	if !ok {
		return
	}

	removeImageIDs := make([]uuid.UUID, 0, len(c.PostFormArray("remove_image_ids")))
	for _, raw := range c.PostFormArray("remove_image_ids") {
		id, err := uuid.Parse(raw)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid remove_image_ids"})
			return
		}
		removeImageIDs = append(removeImageIDs, id)
	}

	if err := c.Request.ParseMultipartForm(32 << 20); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	newImageURLs, status, errMsg := h.uploadReviewImages(c, "images")
	if errMsg != "" {
		c.JSON(status, gin.H{"error": errMsg})
		return
	}

	rv, err := h.svc.UpdateReview(c.Request.Context(), claims.UserID, bookingID, rating, comment, isAnonymous, removeImageIDs, newImageURLs)
	if err != nil {
		h.deleteUploadedImages(c.Request.Context(), newImageURLs...)
		h.handleErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"review": rv})
}

// parseReviewForm reads rating/comment/is_anonymous from a multipart form
// shared by createReview and updateReview, writing a 400 response and
// returning ok=false on bad input.
func (h *Handler) parseReviewForm(c *gin.Context) (rating int, comment *string, isAnonymous bool, ok bool) {
	rating, err := strconv.Atoi(c.PostForm("rating"))
	if err != nil || rating < 1 || rating > 5 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "rating must be an integer between 1 and 5"})
		return 0, nil, false, false
	}
	normalized, err := validation.ValidateReviewComment(c.PostForm("comment"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return 0, nil, false, false
	}
	if normalized != "" {
		comment = &normalized
	}
	isAnonymous = c.PostForm("is_anonymous") == "true"
	return rating, comment, isAnonymous, true
}

// uploadReviewImages uploads every file under the given multipart field
// name, validating type/size and rolling back (deleting) anything already
// uploaded in this request if a later file fails.
func (h *Handler) uploadReviewImages(c *gin.Context, fieldName string) (urls []string, status int, errMsg string) {
	form := c.Request.MultipartForm
	if form == nil {
		return nil, 0, ""
	}
	files := form.File[fieldName]
	if len(files) == 0 {
		return nil, 0, ""
	}
	if len(files) > maxReviewImages {
		return nil, http.StatusBadRequest, "a review can have at most 3 images"
	}

	uploaded := make([]string, 0, len(files))
	for _, header := range files {
		file, err := header.Open()
		if err != nil {
			h.deleteUploadedImages(c.Request.Context(), uploaded...)
			return nil, http.StatusBadRequest, "failed to read image"
		}

		mimeType, err := validation.ValidateImage(file, header.Size)
		if err != nil {
			file.Close() //nolint:errcheck
			h.deleteUploadedImages(c.Request.Context(), uploaded...)
			return nil, http.StatusBadRequest, err.Error()
		}
		if _, err := file.Seek(0, 0); err != nil {
			file.Close() //nolint:errcheck
			h.deleteUploadedImages(c.Request.Context(), uploaded...)
			return nil, http.StatusInternalServerError, "failed to process image"
		}

		url, err := h.store.Upload(c.Request.Context(), "reviews", header.Filename, file, header.Size, mimeType)
		file.Close() //nolint:errcheck
		if err != nil {
			h.logger.Error("review image upload failed", zap.Error(err))
			h.deleteUploadedImages(c.Request.Context(), uploaded...)
			return nil, http.StatusInternalServerError, "failed to upload image"
		}
		uploaded = append(uploaded, url)
	}
	return uploaded, 0, ""
}

func (h *Handler) deleteUploadedImages(ctx context.Context, urls ...string) {
	for _, url := range urls {
		if url == "" {
			continue
		}
		if err := h.store.DeleteByURL(ctx, url); err != nil {
			h.logger.Warn("failed to clean up uploaded review image", zap.String("url", url), zap.Error(err))
		}
	}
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
	case errors.Is(err, ErrTooManyImages):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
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
