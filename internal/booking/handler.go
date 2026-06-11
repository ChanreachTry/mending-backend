package booking

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/auth"
)

type Handler struct {
	svc    Service
	logger *zap.Logger
}

func NewHandler(svc Service, logger *zap.Logger) *Handler {
	return &Handler{svc: svc, logger: logger}
}

// ---- Customer handlers ----

// getAvailableSlots handles GET /shops/:shopId/available-slots?date=YYYY-MM-DD&duration=N
func (h *Handler) getAvailableSlots(c *gin.Context) {
	shopID, err := uuid.Parse(c.Param("shopId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid shop id"})
		return
	}

	dateStr := c.Query("date")
	if dateStr == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "date is required (YYYY-MM-DD)"})
		return
	}
	date, err := time.Parse("2006-01-02", dateStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "date must be in YYYY-MM-DD format"})
		return
	}

	durationStr := c.Query("duration")
	if durationStr == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "duration is required (minutes)"})
		return
	}
	duration, err := strconv.Atoi(durationStr)
	if err != nil || duration < 1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "duration must be a positive integer (minutes)"})
		return
	}

	slots, err := h.svc.GetAvailableSlots(c.Request.Context(), shopID, date, duration)
	if err != nil {
		h.logger.Error("get available slots failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get available slots"})
		return
	}

	result := make([]AvailableSlot, 0, len(slots))
	for _, t := range slots {
		result = append(result, AvailableSlot{
			Time:     t.UTC().Format("15:04"),
			DateTime: t.UTC().Format(time.RFC3339),
		})
	}
	c.JSON(http.StatusOK, gin.H{"date": dateStr, "slots": result})
}

// createBooking handles POST /bookings
func (h *Handler) createBooking(c *gin.Context) {
	claims := mustClaims(c)

	var body struct {
		ShopID        string         `json:"shop_id"`
		Type          string         `json:"type"`
		ScheduledTime string         `json:"scheduled_time"` // RFC3339
		Services      []ServiceInput `json:"services"`
		AddressLine   string         `json:"address_line"`
		Latitude      float64        `json:"latitude"`
		Longitude     float64        `json:"longitude"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	shopID, err := uuid.Parse(body.ShopID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid shop_id"})
		return
	}
	if body.Type != string(TypeInStore) && body.Type != string(TypeOnSite) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "type must be 'in_store' or 'on_site'"})
		return
	}
	scheduledTime, err := time.Parse(time.RFC3339, body.ScheduledTime)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "scheduled_time must be RFC3339"})
		return
	}
	if scheduledTime.Before(time.Now().Add(time.Hour)) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "scheduled_time must be at least 1 hour in the future"})
		return
	}
	if len(body.Services) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "at least one service is required"})
		return
	}
	for i, si := range body.Services {
		if si.ServiceID == uuid.Nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "service_id is required for each service"})
			return
		}
		if si.Quantity < 1 {
			body.Services[i].Quantity = 1
		}
	}

	input := CreateBookingInput{
		CustomerID:    claims.UserID,
		ShopID:        shopID,
		Type:          BookingType(body.Type),
		ScheduledTime: scheduledTime,
		Services:      body.Services,
		AddressLine:   body.AddressLine,
		Latitude:      body.Latitude,
		Longitude:     body.Longitude,
	}

	detail, err := h.svc.CreateBooking(c.Request.Context(), input)
	if err != nil {
		switch {
		case errors.Is(err, ErrNoServicesProvided):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		case errors.Is(err, ErrServiceNotFound):
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": err.Error()})
		case errors.Is(err, ErrOnSiteRequiresAddress):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		case errors.Is(err, ErrSlotUnavailable):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		default:
			h.logger.Error("create booking failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create booking"})
		}
		return
	}

	c.JSON(http.StatusCreated, gin.H{"booking": detail})
}

// listMyBookings handles GET /bookings
func (h *Handler) listMyBookings(c *gin.Context) {
	claims := mustClaims(c)

	f := BookingFilter{
		Status:   c.Query("status"),
		Page:     queryInt(c, "page", 1),
		PageSize: queryInt(c, "page_size", 20),
	}

	items, total, err := h.svc.ListMyBookings(c.Request.Context(), claims.UserID, f)
	if err != nil {
		h.logger.Error("list my bookings failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list bookings"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"bookings":  items,
		"total":     total,
		"page":      f.Page,
		"page_size": f.PageSize,
	})
}

// getMyBooking handles GET /bookings/:id
func (h *Handler) getMyBooking(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking id"})
		return
	}

	detail, err := h.svc.GetMyBooking(c.Request.Context(), claims.UserID, bookingID)
	if err != nil {
		if errors.Is(err, ErrBookingNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "booking not found"})
			return
		}
		h.logger.Error("get my booking failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get booking"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"booking": detail})
}

// cancelMyBooking handles POST /bookings/:id/cancel
func (h *Handler) cancelMyBooking(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking id"})
		return
	}

	var body struct {
		Reason string `json:"reason"`
	}
	_ = c.ShouldBindJSON(&body)

	if err := h.svc.CancelMyBooking(c.Request.Context(), claims.UserID, bookingID, body.Reason); err != nil {
		switch {
		case errors.Is(err, ErrBookingNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "booking not found"})
		case errors.Is(err, ErrForbidden):
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		case errors.Is(err, ErrInvalidBookingStatus):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		default:
			h.logger.Error("cancel booking failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to cancel booking"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "booking cancelled"})
}

// rescheduleDirectly handles PATCH /bookings/:id/scheduled-time (pending bookings only)
func (h *Handler) rescheduleDirectly(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking id"})
		return
	}

	var body struct {
		ScheduledTime string `json:"scheduled_time"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	newTime, err := time.Parse(time.RFC3339, body.ScheduledTime)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "scheduled_time must be RFC3339"})
		return
	}
	if newTime.Before(time.Now().Add(time.Hour)) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "scheduled_time must be at least 1 hour in the future"})
		return
	}

	if err := h.svc.RescheduleDirectly(c.Request.Context(), claims.UserID, bookingID, newTime); err != nil {
		switch {
		case errors.Is(err, ErrBookingNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "booking not found"})
		case errors.Is(err, ErrForbidden):
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		case errors.Is(err, ErrRescheduleNotAllowed):
			c.JSON(http.StatusConflict, gin.H{"error": "only pending bookings can be directly rescheduled"})
		case errors.Is(err, ErrSlotUnavailable):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		default:
			h.logger.Error("reschedule directly failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to reschedule booking"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "booking rescheduled"})
}

// createRescheduleRequest handles POST /bookings/:id/reschedule-request (customer)
func (h *Handler) createRescheduleRequest(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking id"})
		return
	}

	var body struct {
		ProposedTime string `json:"proposed_time"`
		Reason       string `json:"reason"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	proposedTime, err := time.Parse(time.RFC3339, body.ProposedTime)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "proposed_time must be RFC3339"})
		return
	}
	if proposedTime.Before(time.Now().Add(4 * time.Hour)) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "proposed_time must be at least 4 hours in the future"})
		return
	}

	info, err := h.svc.CreateCustomerRescheduleRequest(c.Request.Context(), claims.UserID, bookingID, proposedTime, body.Reason)
	if err != nil {
		h.handleRescheduleErr(c, err)
		return
	}

	c.JSON(http.StatusCreated, gin.H{"reschedule_request": info})
}

// respondRescheduleRequest handles POST /reschedule-requests/:id/respond (both roles)
func (h *Handler) respondRescheduleRequest(c *gin.Context) {
	claims := mustClaims(c)

	requestID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid reschedule request id"})
		return
	}

	var body struct {
		Action          string `json:"action"` // "approve" | "reject"
		RejectionReason string `json:"rejection_reason"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if body.Action != "approve" && body.Action != "reject" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "action must be 'approve' or 'reject'"})
		return
	}

	approve := body.Action == "approve"
	if err := h.svc.RespondRescheduleRequest(c.Request.Context(), claims.UserID, requestID, approve, body.RejectionReason); err != nil {
		switch {
		case errors.Is(err, ErrRescheduleRequestNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		case errors.Is(err, ErrNotRescheduleResponder):
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		case errors.Is(err, ErrRescheduleAlreadyResponded):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		default:
			h.logger.Error("respond reschedule failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to respond to reschedule request"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "reschedule request " + body.Action + "d"})
}

// ---- Shop owner handlers ----

// listShopBookings handles GET /shop/bookings
func (h *Handler) listShopBookings(c *gin.Context) {
	claims := mustClaims(c)

	f := BookingFilter{
		Status:   c.Query("status"),
		Page:     queryInt(c, "page", 1),
		PageSize: queryInt(c, "page_size", 20),
	}

	items, total, err := h.svc.ListShopBookings(c.Request.Context(), claims.UserID, f)
	if err != nil {
		switch {
		case errors.Is(err, ErrShopNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "no shop found"})
		case errors.Is(err, ErrShopNotApproved):
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		default:
			h.logger.Error("list shop bookings failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list bookings"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"bookings":  items,
		"total":     total,
		"page":      f.Page,
		"page_size": f.PageSize,
	})
}

// getShopBooking handles GET /shop/bookings/:id
func (h *Handler) getShopBooking(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking id"})
		return
	}

	detail, err := h.svc.GetShopBooking(c.Request.Context(), claims.UserID, bookingID)
	if err != nil {
		switch {
		case errors.Is(err, ErrShopNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "no shop found"})
		case errors.Is(err, ErrShopNotApproved):
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		case errors.Is(err, ErrBookingNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "booking not found"})
		default:
			h.logger.Error("get shop booking failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get booking"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"booking": detail})
}

// confirmBooking handles POST /shop/bookings/:id/confirm
func (h *Handler) confirmBooking(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking id"})
		return
	}

	if err := h.svc.ConfirmBooking(c.Request.Context(), claims.UserID, bookingID); err != nil {
		h.handleOwnerBookingErr(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "booking confirmed"})
}

// rejectBooking handles POST /shop/bookings/:id/reject
func (h *Handler) rejectBooking(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking id"})
		return
	}

	var body struct {
		Reason string `json:"reason" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "reason is required"})
		return
	}

	if err := h.svc.RejectBooking(c.Request.Context(), claims.UserID, bookingID, body.Reason); err != nil {
		h.handleOwnerBookingErr(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "booking rejected"})
}

// cancelShopBooking handles POST /shop/bookings/:id/cancel
func (h *Handler) cancelShopBooking(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking id"})
		return
	}

	var body struct {
		Reason string `json:"reason" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "reason is required"})
		return
	}

	if err := h.svc.CancelShopBooking(c.Request.Context(), claims.UserID, bookingID, body.Reason); err != nil {
		h.handleOwnerBookingErr(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "booking cancelled"})
}

// assignTechnician handles POST /shop/bookings/:id/assign
func (h *Handler) assignTechnician(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking id"})
		return
	}

	var body struct {
		TechnicianID string `json:"technician_id"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	techID, err := uuid.Parse(body.TechnicianID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid technician_id"})
		return
	}

	detail, err := h.svc.AssignTechnician(c.Request.Context(), claims.UserID, bookingID, techID)
	if err != nil {
		switch {
		case errors.Is(err, ErrShopNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "no shop found"})
		case errors.Is(err, ErrShopNotApproved):
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		case errors.Is(err, ErrBookingNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "booking not found"})
		case errors.Is(err, ErrTechnicianNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "technician not found or inactive"})
		case errors.Is(err, ErrInvalidBookingStatus):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		case errors.Is(err, ErrSlotUnavailable):
			c.JSON(http.StatusConflict, gin.H{"error": "technician is not available at the booking time"})
		default:
			h.logger.Error("assign technician failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to assign technician"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"booking": detail})
}

// createOwnerRescheduleRequest handles POST /shop/bookings/:id/reschedule-request
func (h *Handler) createOwnerRescheduleRequest(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking id"})
		return
	}

	var body struct {
		ProposedTime string `json:"proposed_time"`
		Reason       string `json:"reason"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	proposedTime, err := time.Parse(time.RFC3339, body.ProposedTime)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "proposed_time must be RFC3339"})
		return
	}
	if proposedTime.Before(time.Now().Add(4 * time.Hour)) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "proposed_time must be at least 4 hours in the future"})
		return
	}

	info, err := h.svc.CreateOwnerRescheduleRequest(c.Request.Context(), claims.UserID, bookingID, proposedTime, body.Reason)
	if err != nil {
		h.handleRescheduleErr(c, err)
		return
	}

	c.JSON(http.StatusCreated, gin.H{"reschedule_request": info})
}

// ---- shared error helpers ----

func (h *Handler) handleOwnerBookingErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrShopNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "no shop found"})
	case errors.Is(err, ErrShopNotApproved):
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
	case errors.Is(err, ErrBookingNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "booking not found"})
	case errors.Is(err, ErrInvalidBookingStatus):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	default:
		h.logger.Error("owner booking action failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "operation failed"})
	}
}

func (h *Handler) handleRescheduleErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrBookingNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "booking not found"})
	case errors.Is(err, ErrShopNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "no shop found"})
	case errors.Is(err, ErrShopNotApproved):
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
	case errors.Is(err, ErrForbidden):
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
	case errors.Is(err, ErrRescheduleNotAllowed):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case errors.Is(err, ErrPendingRescheduleExists):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	default:
		h.logger.Error("reschedule request failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create reschedule request"})
	}
}

// ---- utilities ----

func mustClaims(c *gin.Context) *auth.Claims {
	v, ok := c.Get("claims")
	if !ok {
		panic("BUG: mustClaims called without requireAuth middleware")
	}
	return v.(*auth.Claims)
}

func queryInt(c *gin.Context, key string, defaultVal int) int {
	v, err := strconv.Atoi(c.DefaultQuery(key, strconv.Itoa(defaultVal)))
	if err != nil || v < 1 {
		return defaultVal
	}
	return v
}
