package auth

import "errors"

var (
	ErrSessionNotFound        = errors.New("session not found")
	ErrSessionExpired         = errors.New("session expired")
	ErrEmailConflict          = errors.New("email already registered with a different account")
	ErrUsernameTaken          = errors.New("username already taken")
	ErrInvalidRole            = errors.New("invalid oauth role")
	ErrInvalidCredentials     = errors.New("invalid email or password")
	ErrProfileAlreadyComplete = errors.New("profile is already complete")
)