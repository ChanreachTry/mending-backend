package booking

// customerRescheduleAllowed reports whether a customer may submit a formal
// reschedule request for a booking in the given status/type (requires the
// shop's approval). Pending bookings are excluded here — those use the
// instant RescheduleDirectly path instead, which needs no approval. Once
// the technician begins repairing, the customer can no longer reschedule;
// for on-site bookings the cutoff is earlier, once the technician is on
// the way, since the visit itself is already being executed by then.
func customerRescheduleAllowed(status BookingStatus, bookingType BookingType) bool {
	switch status {
	case StatusConfirmed, StatusAssigned:
		return true
	case StatusArrived, StatusChecking:
		// In-store only: the device is at the shop and being looked at, but
		// repair work hasn't started, so a reschedule is still meaningful.
		// On-site bookings cut off earlier (see default case below) since
		// "arrived" there means the technician is already on location.
		return bookingType == TypeInStore
	default:
		return false
	}
}

// customerCancelAllowed reports whether a customer may cancel outright
// (no approval needed from the shop). Pending bookings can always be
// withdrawn. Once checking/diagnosis begins, an in-store cancel no longer
// makes sense — the shop already has the device — so its cutoff is a step
// earlier than the reschedule cutoff above; on-site shares the same
// before-on-the-way cutoff as reschedule.
func customerCancelAllowed(status BookingStatus, bookingType BookingType) bool {
	switch status {
	case StatusPending, StatusConfirmed, StatusAssigned:
		return true
	case StatusArrived:
		return bookingType == TypeInStore
	default:
		return false
	}
}

// ownerRescheduleAllowed reports whether a shop owner may propose a
// reschedule. Owners may do so any time up to and including "checking" —
// even while the booking is still pending, as an alternative to outright
// rejecting it — but not once repair work ("repairing") has begun.
func ownerRescheduleAllowed(status BookingStatus) bool {
	switch status {
	case StatusPending, StatusConfirmed, StatusAssigned, StatusOnTheWay, StatusArrived, StatusChecking:
		return true
	default:
		return false
	}
}

// ownerCancelAllowed reports whether a shop owner may cancel outright.
// Unlike ownerRescheduleAllowed, pending is excluded here — a pending
// booking is declined via Reject, not Cancel. Otherwise mirrors the
// reschedule cutoff: allowed up to and including "checking", not once
// repair work has begun.
func ownerCancelAllowed(status BookingStatus) bool {
	switch status {
	case StatusConfirmed, StatusAssigned, StatusOnTheWay, StatusArrived, StatusChecking:
		return true
	default:
		return false
	}
}
