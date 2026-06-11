package upload

import (
	"net/http"

	"github.com/gabriel-vasile/mimetype"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/storage"
)

const maxImageSize = 5 << 20 // 5MB

var allowedImageTypes = map[string]bool{
	"image/jpeg": true,
	"image/png":  true,
	"image/webp": true,
}

var folderByType = map[string]string{
	"profile":      "profiles",
	"shop-profile": "shops/profiles",
	"shop-cover":   "shops/covers",
	"review":       "reviews",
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

	if header.Size > maxImageSize {
		c.JSON(http.StatusBadRequest, gin.H{"error": "file too large, max 5MB"})
		return
	}

	mime, err := mimetype.DetectReader(file)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "cannot detect file type"})
		return
	}
	if !allowedImageTypes[mime.String()] {
		c.JSON(http.StatusBadRequest, gin.H{"error": "only jpeg, png, and webp images are allowed"})
		return
	}

	if _, err := file.Seek(0, 0); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to process file"})
		return
	}

	url, err := h.store.Upload(c.Request.Context(), folder, header.Filename, file, header.Size, mime.String())
	if err != nil {
		h.logger.Error("storage upload failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "upload failed"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"url": url})
}
