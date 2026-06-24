package validation

import (
	"regexp"
	"strings"
)

var (
	ErrInvalidPhoneNumber    = &ValidationError{Message: "phone number must be a valid Cambodian number, starting with +855 or 0, followed by 8 or 9 digits"}
	ErrCoordinatesOutOfRange = &ValidationError{Message: "location must be within Cambodia"}
)

var cambodiaPhonePattern = regexp.MustCompile(`^(?:\+855|0)([1-9]\d{7,8})$`)
var phoneSeparators = strings.NewReplacer(" ", "", "-", "", "(", "", ")", "")

func NormalizeCambodiaPhone(raw string) (string, error) {
	cleaned := phoneSeparators.Replace(strings.TrimSpace(raw))

	m := cambodiaPhonePattern.FindStringSubmatch(cleaned)
	if m == nil {
		return "", ErrInvalidPhoneNumber
	}
	return "+855" + m[1], nil
}

const (
	cambodiaMinLat = 10.0
	cambodiaMaxLat = 15.0
	cambodiaMinLng = 102.0
	cambodiaMaxLng = 108.0
)

func ValidateCambodiaCoordinates(lat, lng float64) error {
	if lat < cambodiaMinLat || lat > cambodiaMaxLat || lng < cambodiaMinLng || lng > cambodiaMaxLng {
		return ErrCoordinatesOutOfRange
	}
	return nil
}
