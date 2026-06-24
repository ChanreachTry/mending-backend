package upload

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/storage"
	"github.com/ChanreachTry/mending-backend/internal/validation"
)

var folderByType = map[string]string{
	"profile":      "profiles",
	"shop-profile": "shops/profiles",
	"shop-cover":   "shops/covers",
	"review":       "reviews",
	"report-image": "reports",
}

type Handler struct {
	store  storage.Storage
	logger *zap.Logger
}

func NewHandler(store storage.Storage, logger *zap.Logger) *Handler {
	return &Handler{store: store, logger: logger}
}

func (h *Handler) UploadImage(c *gin.Context) {
	uploadType := c.Query("type")
	folder, ok := folderByType[uploadType]
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "type is required: profile, shop-profile, shop-cover, review"})
		return
	}

	file, header, err := c.Request.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "file is required"})
		return
	}
	defer file.Close()

	mimeType, err := validation.ValidateImage(file, header.Size)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if _, err := file.Seek(0, 0); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to process file"})
		return
	}

	url, err := h.store.Upload(c.Request.Context(), folder, header.Filename, file, header.Size, mimeType)
	if err != nil {
		h.logger.Error("storage upload failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "upload failed"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"url": url})
}
