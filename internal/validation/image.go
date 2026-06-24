package validation

import (
	"io"
	"strings"

	"github.com/gabriel-vasile/mimetype"
)

const maxImageSize = 5 << 20 // 5MB

var allowedImageTypes = map[string]bool{
	"image/jpeg": true,
	"image/png":  true,
	"image/webp": true,
}

func ValidateImage(r io.Reader, size int64) (string, error) {
	if size > maxImageSize {
		return "", &ValidationError{Message: "file too large, max 5MB"}
	}
	mime, err := mimetype.DetectReader(r)
	if err != nil || !allowedImageTypes[mime.String()] {
		return "", &ValidationError{Message: "only jpeg, png, and webp images are allowed"}
	}
	return mime.String(), nil
}

func ValidateImageURL(url string) (string, error) {
	url = strings.TrimSpace(url)
	if url == "" {
		return "", &ValidationError{Message: "image URL is required"}
	}
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return "", &ValidationError{Message: "image URL must start with http:// or https://"}
	}
	return url, nil
}
