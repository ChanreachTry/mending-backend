package validation

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	minAddressLabelLen = 2
	maxAddressLabelLen = 50
	minAddressLineLen  = 5
	maxAddressLineLen  = 500
)

func ValidateAddressLabel(label string) (string, error) {
	label = strings.TrimSpace(label)
	if label == "" {
		return "", &ValidationError{Message: "address label is required"}
	}
	if len(label) < minAddressLabelLen || len(label) > maxAddressLabelLen {
		return "", &ValidationError{Message: fmt.Sprintf("address label must be between %d and %d characters", minAddressLabelLen, maxAddressLabelLen)}
	}
	return label, nil
}

func ValidateAddressLine(addressLine string) (string, error) {
	addressLine = strings.TrimSpace(addressLine)
	if len(addressLine) < minAddressLineLen || len(addressLine) > maxAddressLineLen {
		return "", &ValidationError{Message: fmt.Sprintf("address line must be between %d and %d characters", minAddressLineLen, maxAddressLineLen)}
	}
	return addressLine, nil
}

func ValidateStringCoordinates(rawLatitude, rawLongitude string) (float64, float64, error) {
	if rawLatitude == "" || rawLongitude == "" {
		return 0, 0, &ValidationError{Message: "address latitude and longitude are required"}
	}
	lat, err := strconv.ParseFloat(rawLatitude, 64)
	if err != nil {
		return 0, 0, &ValidationError{Message: "address latitude must be a valid number"}
	}
	lng, err := strconv.ParseFloat(rawLongitude, 64)
	if err != nil {
		return 0, 0, &ValidationError{Message: "address longitude must be a valid number"}
	}
	if err := ValidateCambodiaCoordinates(lat, lng); err != nil {
		return 0, 0, err
	}
	return lat, lng, nil
}

func ValidateFloatCoordinates(latitude, longitude float64) error {
	return ValidateCambodiaCoordinates(latitude, longitude)
}
