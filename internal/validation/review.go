package validation

import (
	"fmt"
	"strings"
)

// maxReviewCommentLen matches the frontend review modal's textarea maxLength.
const maxReviewCommentLen = 1000

// ValidateReviewComment is optional; an empty comment is allowed.
func ValidateReviewComment(comment string) (string, error) {
	comment = strings.TrimSpace(comment)
	if comment == "" {
		return "", nil
	}
	if len(comment) > maxReviewCommentLen {
		return "", &ValidationError{Message: fmt.Sprintf("comment must be at most %d characters", maxReviewCommentLen)}
	}
	return comment, nil
}
