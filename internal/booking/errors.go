package booking

import "errors"

var (
	ErrShopNotFound               = errors.New("shop not found")
	ErrShopNotApproved            = errors.New("shop is not approved")
	ErrBookingNotFound            = errors.New("booking not found")
	ErrTechnicianNotFound         = errors.New("technician not found")
	ErrSlotUnavailable            = errors.New("selected time slot is not available")
	ErrInvalidBookingStatus       = errors.New("this action is not allowed in the current booking status")
	ErrForbidden                  = errors.New("not authorized to perform this action")
	ErrShopClosed                 = errors.New("shop is closed on the requested date")
	ErrServiceNotFound            = errors.New("one or more services not found in this shop")
	ErrPendingRescheduleExists    = errors.New("a reschedule request is already pending for this booking")
	ErrRescheduleNotAllowed       = errors.New("rescheduling is not allowed in the current booking status")
	ErrRescheduleRequestNotFound  = errors.New("reschedule request not found")
	ErrNotRescheduleResponder     = errors.New("you are not authorized to respond to this reschedule request")
	ErrRescheduleAlreadyResponded = errors.New("this reschedule request has already been responded to")
	ErrCannotBookOwnShop          = errors.New("you cannot book your own shop")
	ErrShopHasNoTechnicians       = errors.New("this shop has no active technicians available")
	ErrDuplicateBookingRequest    = errors.New("a matching booking request was already submitted, please try again later with a different time slot")
	ErrTooManyPendingBookings     = errors.New("you already have too many pending bookings at this shop")
	ErrNoTechniciansSelected      = errors.New("select at least one technician")
	ErrTechnicianNotActive        = errors.New("your technician account is not active")
	ErrInvoiceNotFinalized        = errors.New("the shop must finalize the invoice before this step")
	ErrRepairReportNotFound       = errors.New("repair report not found")
)
