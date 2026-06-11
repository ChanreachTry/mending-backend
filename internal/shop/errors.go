package shop

import "errors"

type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

var (
	ErrProfileAlreadyComplete           = errors.New("profile is already complete")
	ErrShopRegistrationAlreadySubmitted = errors.New("shop registration already submitted; check your registration status")
	ErrShopAlreadyRegistered            = errors.New("shop already registered and approved")
	ErrShopNotFound                     = errors.New("shop not found")
	ErrShopNotApproved                  = errors.New("shop is not approved")
	ErrRegistrationPending              = errors.New("registration already pending review")
	ErrRegistrationNotFound             = errors.New("registration not found")
	ErrServiceNotFound                  = errors.New("service not found")
	ErrCategoryNotFound                 = errors.New("one or more category_ids do not exist")
)
