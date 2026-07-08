package validation

import (
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
)

const (
	minShopNameLen           = 2
	maxShopNameLen           = 100
	minShopDescriptionLen    = 20
	maxShopDescriptionLen    = 500
	maxContactLabelLen       = 50
	maxPhoneContacts         = 3
	maxLinkContacts          = 3
	minServiceNameLen        = 2
	maxServiceNameLen        = 100
	maxServiceDescriptionLen = 500
)

type ContactInput struct {
	Type      string `json:"type"`
	Label     string `json:"label"`
	Value     string `json:"value"`
	SortOrder int32  `json:"sort_order"`
}

type OperatingHourInput struct {
	DayOfWeek int16  `json:"day_of_week"`
	IsClosed  bool   `json:"is_closed"`
	OpenTime  string `json:"open_time"`
	CloseTime string `json:"close_time"`
}

func ValidateShopName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", &ValidationError{Message: "shop name is required"}
	}
	if len(name) < minShopNameLen || len(name) > maxShopNameLen {
		return "", &ValidationError{Message: fmt.Sprintf("shop name must be between %d and %d characters", minShopNameLen, maxShopNameLen)}
	}
	for _, r := range name {
		if !isAllowedNameRune(r) {
			return "", &ValidationError{Message: "shop name may only contain English letters, Khmer letters, and spaces"}
		}
	}
	return name, nil
}

func ValidateShopDescription(description string) (string, error) {
	description = strings.TrimSpace(description)
	if description == "" {
		return "", &ValidationError{Message: "shop description is required"}
	}
	if len(description) < minShopDescriptionLen || len(description) > maxShopDescriptionLen {
		return "", &ValidationError{Message: fmt.Sprintf("shop description must be between %d and %d characters", minShopDescriptionLen, maxShopDescriptionLen)}
	}
	return description, nil
}

func ValidateServiceMode(mode string, allowBoth bool) (string, error) {
	mode = strings.TrimSpace(mode)
	if mode == "" {
		return "", &ValidationError{Message: "service mode is required"}
	}
	valid := mode == "in_store" || mode == "on_site" || (allowBoth && mode == "both")
	if !valid {
		allowed := "in_store or on_site"
		if allowBoth {
			allowed = "in_store, on_site, or both"
		}
		return "", &ValidationError{Message: "service mode must be " + allowed}
	}
	return mode, nil
}

func ValidateDayOfWeek(day int16) error {
	if day < 0 || day > 6 {
		return &ValidationError{Message: fmt.Sprintf("day of week must be 0 (Sunday) through 6 (Saturday), got %d", day)}
	}
	return nil
}

func ValidateTimeRange(openTime, closeTime string) error {
	return ValidateTimeRangeLabeled(openTime, closeTime, "open time", "close time")
}

func ValidateTimeRangeLabeled(start, end, startLabel, endLabel string) error {
	startT, err := time.Parse("15:04", start)
	if err != nil {
		return &ValidationError{Message: fmt.Sprintf("%s must be in HH:MM format", startLabel)}
	}
	endT, err := time.Parse("15:04", end)
	if err != nil {
		return &ValidationError{Message: fmt.Sprintf("%s must be in HH:MM format", endLabel)}
	}
	if !startT.Before(endT) {
		return &ValidationError{Message: fmt.Sprintf("%s must be before %s", startLabel, endLabel)}
	}
	return nil
}

func ValidateContactLabel(label string) (string, error) {
	label = strings.TrimSpace(label)
	if len(label) > maxContactLabelLen {
		return "", &ValidationError{Message: fmt.Sprintf("label must be at most %d characters", maxContactLabelLen)}
	}
	return label, nil
}

func ValidateContactValue(contactType, value string) (string, error) {
	value = strings.TrimSpace(value)
	switch contactType {
	case "phone":
		normalized, err := NormalizeCambodiaPhone(value)
		if err != nil {
			return "", err
		}
		return normalized, nil
	case "email":
		return ValidateEmail(value)
	case "link":
		if value == "" || len(value) > 2048 {
			return "", &ValidationError{Message: "link must be between 1 and 2048 characters"}
		}
		if err := validateASCIIOnly(value); err != nil {
			return "", err
		}
		parsed, err := url.ParseRequestURI(value)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return "", &ValidationError{Message: "link must be a valid http(s) URL"}
		}
		return value, nil
	default:
		return "", &ValidationError{Message: fmt.Sprintf("invalid contact type %q: must be phone, email, or link", contactType)}
	}
}

// validateASCIIOnly rejects Khmer or other non-ASCII characters in an email
// or link value — only English letters, digits, and symbols are allowed.
func validateASCIIOnly(value string) error {
	for _, r := range value {
		if r > unicode.MaxASCII {
			return &ValidationError{Message: "email or link may only contain English letters, numbers, and symbols"}
		}
	}
	return nil
}

func ValidateContacts(contacts []ContactInput) error {
	if len(contacts) == 0 {
		return &ValidationError{Message: "at least one contact is required"}
	}
	phoneCount := 0
	linkCount := 0
	for i := range contacts {
		switch contacts[i].Type {
		case "phone":
			phoneCount++
		case "email", "link":
			linkCount++
		}
	}
	if phoneCount > maxPhoneContacts {
		return &ValidationError{Message: fmt.Sprintf("at most %d phone contacts are allowed", maxPhoneContacts)}
	}
	if linkCount > maxLinkContacts {
		return &ValidationError{Message: fmt.Sprintf("at most %d email or link contacts are allowed", maxLinkContacts)}
	}
	seenPhones := make(map[string]bool, phoneCount)
	seenLinks := make(map[string]bool, linkCount)
	for i := range contacts {
		label, err := ValidateContactLabel(contacts[i].Label)
		if err != nil {
			return &ValidationError{Message: err.Error()}
		}
		value, err := ValidateContactValue(contacts[i].Type, contacts[i].Value)
		if err != nil {
			return &ValidationError{Message: err.Error()}
		}
		contacts[i].Label = label
		contacts[i].Value = value

		switch contacts[i].Type {
		case "phone":
			if seenPhones[value] {
				return &ValidationError{Message: "phone numbers must be unique"}
			}
			seenPhones[value] = true
		case "email", "link":
			key := strings.ToLower(value)
			if seenLinks[key] {
				return &ValidationError{Message: "emails and links must be unique"}
			}
			seenLinks[key] = true
		}
	}
	return nil
}

func ValidateCategoryIDs(raw []string) ([]uuid.UUID, error) {
	if len(raw) == 0 {
		return nil, &ValidationError{Message: "at least one category id is required"}
	}
	ids := make([]uuid.UUID, 0, len(raw))
	for _, s := range raw {
		id, err := uuid.Parse(s)
		if err != nil {
			return nil, &ValidationError{Message: "invalid category id: " + s}
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func ValidateOperatingHours(hours []OperatingHourInput) error {
	if len(hours) != 7 {
		return &ValidationError{Message: "operating hours must cover all 7 days"}
	}
	seen := make(map[int16]bool, 7)
	for _, oh := range hours {
		if err := ValidateDayOfWeek(oh.DayOfWeek); err != nil {
			return err
		}
		if seen[oh.DayOfWeek] {
			return &ValidationError{Message: fmt.Sprintf("day of week %d is duplicated", oh.DayOfWeek)}
		}
		seen[oh.DayOfWeek] = true

		if oh.IsClosed {
			continue
		}
		if err := ValidateTimeRange(oh.OpenTime, oh.CloseTime); err != nil {
			return &ValidationError{Message: fmt.Sprintf("day %d: %s", oh.DayOfWeek, err.Error())}
		}
	}
	return nil
}

func ValidateServiceName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", &ValidationError{Message: "service name is required"}
	}
	if len(name) < minServiceNameLen || len(name) > maxServiceNameLen {
		return "", &ValidationError{Message: fmt.Sprintf("service name must be between %d and %d characters", minServiceNameLen, maxServiceNameLen)}
	}
	return name, nil
}

// ValidateServiceDescription is optional; an empty description is allowed.
func ValidateServiceDescription(description string) (string, error) {
	description = strings.TrimSpace(description)
	if description == "" {
		return "", nil
	}
	if len(description) > maxServiceDescriptionLen {
		return "", &ValidationError{Message: fmt.Sprintf("service description must be at most %d characters", maxServiceDescriptionLen)}
	}
	return description, nil
}

func ValidatePricing(mode string, minPrice float64, maxPrice *float64) (string, error) {
	switch mode {
	case "fixed", "range":
	default:
		return "", &ValidationError{Message: "pricing mode must be fixed or range"}
	}
	if minPrice < 0 {
		return "", &ValidationError{Message: "min price must be >= 0"}
	}
	if mode == "fixed" && maxPrice != nil {
		return "", &ValidationError{Message: "max price must not be set for fixed pricing"}
	}
	if mode == "range" && maxPrice == nil {
		return "", &ValidationError{Message: "max price is required for range pricing"}
	}
	if mode == "range" && *maxPrice <= minPrice {
		return "", &ValidationError{Message: "max price must be greater than min price"}
	}
	return mode, nil
}

func ValidateServiceType(serviceType string) (string, error) {
	switch serviceType {
	case "repair", "diagnostic":
		return serviceType, nil
	default:
		return "", &ValidationError{Message: "service type must be repair or diagnostic"}
	}
}

func ValidateEstimatedDuration(duration int32) (int32, error) {
	if duration <= 0 {
		return 0, &ValidationError{Message: "estimated duration must be > 0"}
	}
	return duration, nil
}
