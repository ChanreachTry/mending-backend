package profile

import "errors"

var (
	ErrUsernameTaken        = errors.New("username already taken")
	ErrEmailInUse           = errors.New("email already in use by another account")
	ErrSameEmail            = errors.New("new email is the same as the current email")
	ErrInvalidPassword      = errors.New("current password is incorrect")
	ErrNoLocalAccount       = errors.New("password change is only available for local (non-OAuth) accounts")
	ErrAddressNotFound      = errors.New("address not found")
	ErrInvalidToken         = errors.New("invalid or expired verification token")
	ErrNoEmailOnFile        = errors.New("no email address set for this account")
	ErrEmailAlreadyVerified = errors.New("email is already verified")
)
