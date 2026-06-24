package validation

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// baseBookingImageAllowance is the number of issue photos allowed regardless
// of services selected; the cap then grows by 1 photo per unit of service
// quantity requested (see CalcMaxBookingImages).
const baseBookingImageAllowance = 2

// maxBookingDescriptionLen matches the frontend's "Describe the Issue" maxLength.
const maxBookingDescriptionLen = 1200

// minBookingReasonLen/maxBookingReasonLen bound free-text reason fields
// (booking rejection/cancellation, reschedule request/response reasons).
const (
	minBookingReasonLen = 5
	maxBookingReasonLen = 500
)

// minNoteLen/maxNoteLen bound technician note messages added to a booking.
const (
	minNoteLen = 1
	maxNoteLen = 500
)

// ServiceInput mirrors one service line in a booking request.
type ServiceInput struct {
	ServiceID uuid.UUID `json:"service_id"`
	Quantity  int       `json:"quantity"`
}

func ValidateBookingType(bookingType string) (string, error) {
	bookingType = strings.TrimSpace(bookingType)
	if bookingType != "in_store" && bookingType != "on_site" {
		return "", &ValidationError{Message: "type must be 'in_store' or 'on_site'"}
	}
	return bookingType, nil
}

// ValidateFutureTime ensures t is at least minLeadTime ahead of now.
// leadTimeLabel is the human-readable form used in the error message
// (e.g. "1 hour"), since the required lead time differs by action
// (booking creation vs. a reschedule request).
func ValidateFutureTime(t time.Time, fieldName string, minLeadTime time.Duration, leadTimeLabel string) error {
	if t.Before(time.Now().Add(minLeadTime)) {
		return &ValidationError{Message: fmt.Sprintf("%s must be at least %s in the future", fieldName, leadTimeLabel)}
	}
	return nil
}

// ValidateBookingServices checks the service line list is non-empty and that
// every line has a service ID, defaulting any quantity < 1 to 1. Returns the
// normalized slice.
func ValidateBookingServices(services []ServiceInput) ([]ServiceInput, error) {
	if len(services) == 0 {
		return nil, &ValidationError{Message: "at least one service is required"}
	}
	for i, si := range services {
		if si.ServiceID == uuid.Nil {
			return nil, &ValidationError{Message: "service_id is required for each service"}
		}
		if si.Quantity < 1 {
			services[i].Quantity = 1
		}
	}
	return services, nil
}

// ValidateOnSiteAddress ensures on-site bookings include a properly-sized
// address line and coordinates; in-store bookings don't need either. Returns
// the normalized (trimmed) address line.
func ValidateOnSiteAddress(bookingType, addressLine string, latitude, longitude float64) (string, error) {
	if bookingType != "on_site" {
		return "", nil
	}
	if latitude == 0 && longitude == 0 {
		return "", &ValidationError{Message: "on-site bookings require a location"}
	}
	normalized, err := ValidateAddressLine(addressLine)
	if err != nil {
		return "", err
	}
	return normalized, nil
}

// TotalServiceQuantity sums quantities across service lines, treating any
// quantity < 1 as 1 (matching ValidateBookingServices' normalization). Used
// to compute the per-booking image cap before service-level validation runs.
func TotalServiceQuantity(services []ServiceInput) int {
	total := 0
	for _, si := range services {
		q := si.Quantity
		if q < 1 {
			q = 1
		}
		total += q
	}
	return total
}

// CalcMaxBookingImages returns the issue-photo cap for a booking: a base
// allowance plus 1 photo per unit of service quantity requested.
func CalcMaxBookingImages(totalQuantity int) int {
	return baseBookingImageAllowance + totalQuantity
}

// ValidateBookingImageCount caps how many issue photos may be attached to one
// booking, scaled to the services requested.
func ValidateBookingImageCount(count, totalQuantity int) error {
	max := CalcMaxBookingImages(totalQuantity)
	if count > max {
		return &ValidationError{Message: fmt.Sprintf("too many images, max %d for the selected services", max)}
	}
	return nil
}

// ValidateBookingDescription is optional; an empty description is allowed.
func ValidateBookingDescription(description string) (string, error) {
	description = strings.TrimSpace(description)
	if description == "" {
		return "", nil
	}
	if len(description) > maxBookingDescriptionLen {
		return "", &ValidationError{Message: fmt.Sprintf("description must be at most %d characters", maxBookingDescriptionLen)}
	}
	return description, nil
}

// ValidateBookingReason validates a required free-text reason field (e.g. a
// booking rejection reason), trimming surrounding whitespace.
func ValidateBookingReason(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return "", &ValidationError{Message: "reason is required"}
	}
	if len(reason) < minBookingReasonLen || len(reason) > maxBookingReasonLen {
		return "", &ValidationError{Message: fmt.Sprintf("reason must be between %d and %d characters", minBookingReasonLen, maxBookingReasonLen)}
	}
	return reason, nil
}

// ValidateBookingNote validates a technician note message: required, trimmed,
// and bounded between minNoteLen and maxNoteLen characters.
func ValidateBookingNote(note string) (string, error) {
	note = strings.TrimSpace(note)
	if note == "" {
		return "", &ValidationError{Message: "message cannot be empty"}
	}
	if len(note) < minNoteLen {
		return "", &ValidationError{Message: fmt.Sprintf("message must be at least %d character", minNoteLen)}
	}
	if len(note) > maxNoteLen {
		return "", &ValidationError{Message: fmt.Sprintf("message is too long, maximum %d characters allowed", maxNoteLen)}
	}
	return note, nil
}

// ValidateOptionalBookingReason validates a free-text reason field that may
// be left empty (e.g. an optional cancellation or reschedule reason),
// enforcing the minimum/maximum length only when non-empty.
func ValidateOptionalBookingReason(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return "", nil
	}
	if len(reason) < minBookingReasonLen || len(reason) > maxBookingReasonLen {
		return "", &ValidationError{Message: fmt.Sprintf("reason must be between %d and %d characters", minBookingReasonLen, maxBookingReasonLen)}
	}
	return reason, nil
}
