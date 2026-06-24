package task

import (
	"context"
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

// updateRepairSummary handles PATCH /tasks/:id/report (multipart: optional
// "summary" text field plus optional per-service image files named
// "images[<booking_service_id>]" — submitted together as one report rather
// than uploading each completion image through a separate request).
func (h *Handler) updateRepairSummary(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid task id"})
		return
	}

	if err := c.Request.ParseMultipartForm(32 << 20); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	summary := c.PostForm("summary")

	imageURLsByService, status, errMsg := h.uploadReportImages(c)
	if errMsg != "" {
		c.JSON(status, gin.H{"error": errMsg})
		return
	}
	if summary == "" && len(imageURLsByService) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "summary or at least one image is required"})
		return
	}

	if err := h.svc.SubmitRepairReport(c.Request.Context(), claims.UserID, bookingID, summary, imageURLsByService); err != nil {
		h.deleteUploadedReportImages(c.Request.Context(), imageURLsByService)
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

	rr, err := h.svc.GetRepairReport(c.Request.Context(), claims.UserID, bookingID)
	if err != nil {
		h.logger.Error("failed to fetch report after submit", zap.Error(err))
		c.JSON(http.StatusOK, gin.H{"message": "report saved"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"report": rr})
}

// uploadReportImages reads every multipart file field shaped
// "images[<booking_service_id>]" and uploads it to storage, grouped by
// service. Anything already uploaded in this request is deleted again if a
// later file fails validation/upload.
func (h *Handler) uploadReportImages(c *gin.Context) (map[uuid.UUID][]string, int, string) {
	form := c.Request.MultipartForm
	if form == nil {
		return nil, 0, ""
	}

	result := map[uuid.UUID][]string{}
	var uploaded []string
	for key, files := range form.File {
		if !strings.HasPrefix(key, "images[") || !strings.HasSuffix(key, "]") {
			continue
		}
		serviceID, err := uuid.Parse(strings.TrimSuffix(strings.TrimPrefix(key, "images["), "]"))
		if err != nil {
			continue
		}

		urls := make([]string, 0, len(files))
		for _, header := range files {
			file, err := header.Open()
			if err != nil {
				h.deleteUploadedURLs(c.Request.Context(), uploaded...)
				return nil, http.StatusBadRequest, "failed to read image"
			}

			mimeType, verr := validation.ValidateImage(file, header.Size)
			if verr != nil {
				file.Close() //nolint:errcheck
				h.deleteUploadedURLs(c.Request.Context(), uploaded...)
				return nil, http.StatusBadRequest, verr.Error()
			}
			if _, err := file.Seek(0, 0); err != nil {
				file.Close() //nolint:errcheck
				h.deleteUploadedURLs(c.Request.Context(), uploaded...)
				return nil, http.StatusInternalServerError, "failed to process image"
			}

			url, uerr := h.store.Upload(c.Request.Context(), "reports", header.Filename, file, header.Size, mimeType)
			file.Close() //nolint:errcheck
			if uerr != nil {
				h.logger.Error("report image upload failed", zap.Error(uerr))
				h.deleteUploadedURLs(c.Request.Context(), uploaded...)
				return nil, http.StatusInternalServerError, "failed to upload image"
			}
			urls = append(urls, url)
			uploaded = append(uploaded, url)
		}
		result[serviceID] = urls
	}
	return result, 0, ""
}

func (h *Handler) deleteUploadedURLs(ctx context.Context, urls ...string) {
	for _, url := range urls {
		if url == "" {
			continue
		}
		if err := h.store.DeleteByURL(ctx, url); err != nil {
			h.logger.Warn("failed to clean up uploaded report image", zap.String("url", url), zap.Error(err))
		}
	}
}

func (h *Handler) deleteUploadedReportImages(ctx context.Context, byService map[uuid.UUID][]string) {
	for _, urls := range byService {
		h.deleteUploadedURLs(ctx, urls...)
	}
}

// addNote handles POST /tasks/:id/notes
func (h *Handler) addNote(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid task id"})
		return
	}

	var body AddNoteInput
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "message is required"})
		return
	}

	note, verr := validation.ValidateBookingNote(body.Note)
	if verr != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": verr.Error()})
		return
	}

	sl, err := h.svc.AddNote(c.Request.Context(), claims.UserID, bookingID, note)
	if err != nil {
		h.handleCommonErr(c, err)
		return
	}

	c.JSON(http.StatusCreated, gin.H{"log": sl})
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
