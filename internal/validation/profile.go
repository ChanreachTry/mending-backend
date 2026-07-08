package validation

import (
	"fmt"
	"net/mail"
	"regexp"
	"strings"
	"unicode"
)

const (
	minFullNameLen = 2
	maxFullNameLen = 100

	minUsernameLen = 3
	maxUsernameLen = 50

	maxEmailLen = 254

	minPasswordLen = 8
	maxPasswordLen = 72 // bcrypt rejects input longer than 72 bytes
)

var usernamePattern = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]*$`)

// khmerExcludedSymbols are Khmer-script punctuation/symbols that aren't part
// of a name: ។ (khan/full stop), ៗ (lek too/repetition mark), ៛ (riel
// currency sign), ៕ (bariyoosan), ៖ (camnuc pii kuuh), ៙ (phnaek muan),
// ៚ (koomuut).
var khmerExcludedSymbols = map[rune]bool{
	'។': true, 'ៗ': true, '៛': true, '៕': true, '៖': true, '៙': true, '៚': true,
}

// isAllowedNameRune reports whether r may appear in a person or shop name:
// English letters, Khmer-script characters, and spaces. Excluding
// unicode.IsNumber (not requiring unicode.IsLetter) is deliberate: real
// Khmer words rely on combining vowel/diacritic marks (category Mark, not
// Letter) alongside base consonants, so requiring "letter" would wrongly
// reject valid Khmer text. Digits (e.g. ០-៩) and a few non-name
// punctuation/symbols are excluded explicitly instead.
func isAllowedNameRune(r rune) bool {
	isEnglishLetter := (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z')
	isKhmerNameChar := unicode.Is(unicode.Khmer, r) && !unicode.IsNumber(r) && !khmerExcludedSymbols[r]
	return r == ' ' || isEnglishLetter || isKhmerNameChar
}

func ValidateFullName(fullName string) (string, error) {
	fullName = strings.TrimSpace(fullName)
	if fullName == "" {
		return "", &ValidationError{Message: "full name is required"}
	}
	if len(fullName) < minFullNameLen || len(fullName) > maxFullNameLen {
		return "", &ValidationError{Message: fmt.Sprintf("full name must be between %d and %d characters", minFullNameLen, maxFullNameLen)}
	}
	for _, r := range fullName {
		if !isAllowedNameRune(r) {
			return "", &ValidationError{Message: "full name may only contain English letters, Khmer letters, and spaces"}
		}
	}
	return fullName, nil
}

func ValidatePhoneNumber(phoneNumber string) (string, error) {
	phoneNumber = strings.TrimSpace(phoneNumber)
	if phoneNumber == "" {
		return "", &ValidationError{Message: "phone number is required"}
	}
	normalized, err := NormalizeCambodiaPhone(phoneNumber)
	if err != nil {
		return "", err
	}
	return normalized, nil
}

func ValidateUsername(username string) (string, error) {
	username = strings.TrimSpace(username)
	if username == "" {
		return "", &ValidationError{Message: "username is required"}
	}
	if len(username) < minUsernameLen || len(username) > maxUsernameLen {
		return "", &ValidationError{Message: fmt.Sprintf("username must be between %d and %d characters", minUsernameLen, maxUsernameLen)}
	}
	if !usernamePattern.MatchString(username) {
		return "", &ValidationError{Message: "username must start with a letter and contain only English letters, numbers, and underscores"}
	}
	return username, nil
}

func ValidateEmail(email string) (string, error) {
	email = strings.TrimSpace(email)
	if email == "" || len(email) > maxEmailLen {
		return "", &ValidationError{Message: fmt.Sprintf("email must be between 1 and %d characters", maxEmailLen)}
	}
	for _, r := range email {
		if r > unicode.MaxASCII {
			return "", &ValidationError{Message: "email may only contain English letters, numbers, and symbols"}
		}
	}
	if _, err := mail.ParseAddress(email); err != nil {
		return "", &ValidationError{Message: "invalid email address"}
	}
	return email, nil
}

func ValidatePassword(password string) error {
	if len(password) < minPasswordLen || len(password) > maxPasswordLen {
		return &ValidationError{Message: fmt.Sprintf("password must be between %d and %d characters", minPasswordLen, maxPasswordLen)}
	}

	var hasUpper, hasLower, hasDigit, hasSymbol bool
	for _, r := range password {
		switch {
		case r > unicode.MaxASCII || unicode.IsSpace(r):
			return &ValidationError{Message: "password must contain only English letters, numbers, and symbols, with no spaces"}
		case unicode.IsUpper(r):
			hasUpper = true
		case unicode.IsLower(r):
			hasLower = true
		case unicode.IsDigit(r):
			hasDigit = true
		case unicode.IsPunct(r) || unicode.IsSymbol(r):
			hasSymbol = true
		default:
			return &ValidationError{Message: "password must contain only English letters, numbers, and symbols, with no spaces"}
		}
	}
	if !hasUpper || !hasLower || !hasDigit || !hasSymbol {
		return &ValidationError{Message: "password must include at least one uppercase letter, one lowercase letter, one number, and one symbol"}
	}
	return nil
}
