package booking

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"

	"github.com/ChanreachTry/mending-backend/internal/auth"
	"github.com/ChanreachTry/mending-backend/internal/storage"
	"github.com/ChanreachTry/mending-backend/internal/validation"
)

type Handler struct {
	svc      Service
	store    storage.Storage
	logger   *zap.Logger
	progress *progressHub
}

type bookingImageUploadError struct {
	status  int
	message string
	cause   error
}

func (e *bookingImageUploadError) Error() string {
	return e.message
}

func (e *bookingImageUploadError) Unwrap() error {
	return e.cause
}

func NewHandler(svc Service, store storage.Storage, logger *zap.Logger) *Handler {
	return &Handler{svc: svc, store: store, logger: logger, progress: newProgressHub()}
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

	// excludeBookingID lets a reschedule flow query slots without the
	// booking's own current technician assignment counting as a conflict.
	var excludeBookingID uuid.UUID
	if raw := c.Query("exclude_booking_id"); raw != "" {
		excludeBookingID, err = uuid.Parse(raw)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid exclude_booking_id"})
			return
		}
	}

	// minLeadMinutes lets a caller request a stricter lead time than the
	// 15-minute default used for fresh bookings. Reschedule flows currently
	// use that same 15-minute default too, but this stays overridable in
	// case a reschedule path ever needs a stricter minimum again — so the
	// slot list shown never offers a time the submit step would reject.
	minLeadMinutes := 0
	if raw := c.Query("min_lead_minutes"); raw != "" {
		minLeadMinutes, err = strconv.Atoi(raw)
		if err != nil || minLeadMinutes < 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "min_lead_minutes must be a non-negative integer"})
			return
		}
	}

	slotIntervalMins := 5
	if raw := c.Query("slot_interval"); raw != "" {
		slotIntervalMins, err = strconv.Atoi(raw)
		if err != nil || slotIntervalMins < 1 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "slot_interval must be a positive integer"})
			return
		}
	}

	// localNowMinutes is the client's current local time as minutes from midnight
	// (e.g. 18:30 → 1110). Used to filter past slots correctly when the shop's
	// operating hours are stored as local-time offsets rather than UTC. -1 means
	// not provided; fallback to server UTC time (legacy behaviour).
	localNowMinutes := -1
	if raw := c.Query("local_time"); raw != "" {
		var h, m int
		if n, _ := fmt.Sscanf(raw, "%d:%d", &h, &m); n != 2 || h < 0 || h > 23 || m < 0 || m > 59 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "local_time must be HH:MM (00:00–23:59)"})
			return
		}
		localNowMinutes = h*60 + m
	}

	slots, err := h.svc.GetAvailableSlots(c.Request.Context(), shopID, date, duration, excludeBookingID, minLeadMinutes, localNowMinutes, slotIntervalMins)
	if err != nil {
		h.logger.Error("get available slots failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get available slots"})
		return
	}

	result := make([]AvailableSlot, 0, len(slots))
	for _, t := range slots {
		result = append(result, AvailableSlot{
			// Time is the shop-local wall-clock label shown in the picker;
			// DateTime is the true instant sent back on booking creation —
			// these must use different zones on the same underlying t.
			Time:     t.In(shopLocalTime).Format("15:04"),
			DateTime: t.UTC().Format(time.RFC3339),
		})
	}
	c.JSON(http.StatusOK, gin.H{"date": dateStr, "slots": result})
}

// getUploadProgress handles GET /bookings/upload-progress/:uploadId, an SSE
// stream of the image-upload percent for a not-yet-finished createBooking
// call the same customer initiated with that upload ID. It's a companion to
// createBooking, not a persisted/general-purpose stream like the
// notification hub — it only reports the object-storage upload leg, which
// isn't otherwise observable once the multipart request body has finished
// reaching the server.
func (h *Handler) getUploadProgress(c *gin.Context) {
	uploadID := c.Param("uploadId")
	if uploadID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid upload id"})
		return
	}

	rc := http.NewResponseController(c.Writer)
	if err := rc.SetWriteDeadline(time.Time{}); err != nil {
		h.logger.Warn("failed to clear write deadline for upload progress SSE", zap.Error(err))
	}

	ch, lastPercent, unsubscribe := h.progress.Subscribe(uploadID)
	defer unsubscribe()

	c.Header("Cache-Control", "no-cache")
	c.Header("Content-Type", "text/event-stream")
	c.Header("X-Accel-Buffering", "no") // disable nginx buffering

	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	first := true
	c.Stream(func(w io.Writer) bool {
		if first {
			first = false
			c.SSEvent("progress", gin.H{"percent": lastPercent})
			return true
		}
		select {
		case percent, ok := <-ch:
			if !ok {
				return false
			}
			c.SSEvent("progress", gin.H{"percent": percent})
			return percent < 100
		case <-ticker.C:
			c.SSEvent("heartbeat", gin.H{})
			return true
		case <-c.Request.Context().Done():
			return false
		}
	})
}

// createBooking handles POST /bookings (multipart/form-data: a "booking" JSON
// field for structured fields, plus zero or more "images" files for issue photos).
func (h *Handler) createBooking(c *gin.Context) {
	claims := mustClaims(c)

	if err := c.Request.ParseMultipartForm(32 << 20); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// uploadID is optional and client-generated — when present, it lets the
	// browser watch this call's image-upload progress via a separate SSE
	// connection to getUploadProgress. Finish() clears the retained percent
	// once this request is done, however it ends.
	if uploadID := c.PostForm("upload_id"); uploadID != "" {
		defer h.progress.Finish(uploadID)
	}

	var body struct {
		ShopID        string         `json:"shop_id"`
		Type          string         `json:"type"`
		ScheduledTime string         `json:"scheduled_time"` // RFC3339
		Services      []ServiceInput `json:"services"`
		AddressLine   string         `json:"address_line"`
		Latitude      float64        `json:"latitude"`
		Longitude     float64        `json:"longitude"`
		PhoneNumber   string         `json:"phone_number"`
		CustomerNote  string         `json:"customer_note"`
	}
	if raw := c.PostForm("booking"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &body); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "booking: " + err.Error()})
			return
		}
	} else {
		c.JSON(http.StatusBadRequest, gin.H{"error": "booking is required"})
		return
	}

	shopID, err := uuid.Parse(body.ShopID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid shop_id"})
		return
	}
	scheduledTime, err := time.Parse(time.RFC3339, body.ScheduledTime)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "scheduled_time must be RFC3339"})
		return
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
		PhoneNumber:   body.PhoneNumber,
		CustomerNote:  body.CustomerNote,
	}

	input, err = h.svc.PrecheckCreateBooking(c.Request.Context(), input)
	if err != nil {
		h.handleCreateBookingErr(c, err)
		return
	}

	imageURLs, status, errMsg := h.uploadBookingImages(c, c.PostForm("upload_id"), validation.TotalServiceQuantity(input.Services))
	if errMsg != "" {
		c.JSON(status, gin.H{"error": errMsg})
		return
	}
	input.ImageURLs = imageURLs

	detail, err := h.svc.CreateBooking(c.Request.Context(), input)
	if err != nil {
		h.deleteUploadedImages(c.Request.Context(), imageURLs...)
		h.handleCreateBookingErr(c, err)
		return
	}

	c.JSON(http.StatusCreated, gin.H{"booking": detail})
}

// listMyBookings handles GET /bookings
func (h *Handler) listMyBookings(c *gin.Context) {
	claims := mustClaims(c)

	f := BookingFilter{
		Status:   c.Query("status"),
		Search:   c.Query("search"),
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

// getMyBookingRepairReport handles GET /bookings/:id/report
func (h *Handler) getMyBookingRepairReport(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking id"})
		return
	}

	rr, err := h.svc.GetMyBookingRepairReport(c.Request.Context(), claims.UserID, bookingID)
	if err != nil {
		switch {
		case errors.Is(err, ErrBookingNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "booking not found"})
		case errors.Is(err, ErrRepairReportNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "repair report not found"})
		default:
			h.logger.Error("get repair report failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get repair report"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"report": rr})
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
		var ve *validation.ValidationError
		switch {
		case errors.Is(err, ErrBookingNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "booking not found"})
		case errors.Is(err, ErrForbidden):
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		case errors.Is(err, ErrInvalidBookingStatus):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		case errors.As(err, &ve):
			c.JSON(http.StatusBadRequest, gin.H{"error": ve.Message})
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

	if err := h.svc.RescheduleDirectly(c.Request.Context(), claims.UserID, bookingID, newTime); err != nil {
		var ve *validation.ValidationError
		switch {
		case errors.Is(err, ErrBookingNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "booking not found"})
		case errors.Is(err, ErrForbidden):
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		case errors.Is(err, ErrRescheduleNotAllowed):
			c.JSON(http.StatusConflict, gin.H{"error": "only pending bookings can be directly rescheduled"})
		case errors.Is(err, ErrPendingRescheduleExists):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		case errors.Is(err, ErrDuplicateBookingRequest):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "duplicate_booking_request"})
		case errors.Is(err, ErrSlotUnavailable):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		case errors.As(err, &ve):
			c.JSON(http.StatusBadRequest, gin.H{"error": ve.Message})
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
		var ve *validation.ValidationError
		switch {
		case errors.Is(err, ErrRescheduleRequestNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		case errors.Is(err, ErrNotRescheduleResponder):
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		case errors.Is(err, ErrRescheduleAlreadyResponded):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		case errors.As(err, &ve):
			c.JSON(http.StatusBadRequest, gin.H{"error": ve.Message})
		default:
			h.logger.Error("respond reschedule failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to respond to reschedule request"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "reschedule request " + body.Action + "d"})
}

// ---- Technician handlers ----

// getTechnicianShop handles GET /technician/shop
func (h *Handler) getTechnicianShop(c *gin.Context) {
	claims := mustClaims(c)

	serviceMode, err := h.svc.GetTechnicianShopServiceMode(c.Request.Context(), claims.UserID)
	if err != nil {
		if errors.Is(err, ErrTechnicianNotActive) {
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
			return
		}
		h.logger.Error("get technician shop failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get shop"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"service_mode": serviceMode})
}

// listTechnicianTasks handles GET /technician/tasks
func (h *Handler) listTechnicianTasks(c *gin.Context) {
	claims := mustClaims(c)

	tasks, err := h.svc.ListTechnicianTasks(c.Request.Context(), claims.UserID)
	if err != nil {
		if errors.Is(err, ErrTechnicianNotActive) {
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
			return
		}
		h.logger.Error("list technician tasks failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list tasks"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"tasks": tasks})
}

// getTechnicianTask handles GET /technician/tasks/:id
func (h *Handler) getTechnicianTask(c *gin.Context) {
	claims := mustClaims(c)
	taskID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid task id"})
		return
	}
	task, err := h.svc.GetTechnicianTask(c.Request.Context(), taskID, claims.UserID)
	if errors.Is(err, ErrBookingNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "task not found"})
		return
	}
	if errors.Is(err, ErrTechnicianNotActive) {
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		return
	}
	if err != nil {
		h.logger.Error("get technician task failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get task"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"task": task})
}

// advanceTechnicianTaskStatus handles POST /technician/tasks/:id/status
func (h *Handler) advanceTechnicianTaskStatus(c *gin.Context) {
	claims := mustClaims(c)
	taskID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid task id"})
		return
	}
	var body struct {
		Status string `json:"status" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "status is required"})
		return
	}
	allowedStatuses := map[string]bool{
		"on_the_way": true, "arrived": true, "checking": true,
		"repairing": true, "completed": true,
	}
	if !allowedStatuses[body.Status] {
		c.JSON(http.StatusBadRequest, gin.H{"error": "status must be one of: on_the_way, arrived, checking, repairing, completed"})
		return
	}
	err = h.svc.AdvanceTechnicianTaskStatus(c.Request.Context(), taskID, claims.UserID, BookingStatus(body.Status))
	if errors.Is(err, ErrBookingNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "task not found"})
		return
	}
	if errors.Is(err, ErrTechnicianNotActive) {
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		return
	}
	if errors.Is(err, ErrInvalidBookingStatus) {
		c.JSON(http.StatusConflict, gin.H{"error": "invalid status transition"})
		return
	}
	if errors.Is(err, ErrInvoiceNotFinalized) {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": err.Error()})
		return
	}
	if err != nil {
		h.logger.Error("advance technician task status failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update status"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": body.Status})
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

// getShopBookingRepairReport handles GET /shop/bookings/:id/report
func (h *Handler) getShopBookingRepairReport(c *gin.Context) {
	claims := mustClaims(c)

	bookingID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid booking id"})
		return
	}

	rr, err := h.svc.GetShopBookingRepairReport(c.Request.Context(), claims.UserID, bookingID)
	if err != nil {
		switch {
		case errors.Is(err, ErrShopNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "no shop found"})
		case errors.Is(err, ErrShopNotApproved):
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		case errors.Is(err, ErrBookingNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "booking not found"})
		case errors.Is(err, ErrRepairReportNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "repair report not found"})
		default:
			h.logger.Error("get shop repair report failed", zap.Error(err))
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get repair report"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"report": rr})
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
		TechnicianIDs []string `json:"technician_ids"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	technicianIDs := make([]uuid.UUID, 0, len(body.TechnicianIDs))
	for _, raw := range body.TechnicianIDs {
		id, err := uuid.Parse(raw)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid technician_ids"})
			return
		}
		technicianIDs = append(technicianIDs, id)
	}

	detail, err := h.svc.AssignTechnician(c.Request.Context(), claims.UserID, bookingID, technicianIDs)
	if err != nil {
		switch {
		case errors.Is(err, ErrNoTechniciansSelected):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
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

	info, err := h.svc.CreateOwnerRescheduleRequest(c.Request.Context(), claims.UserID, bookingID, proposedTime, body.Reason)
	if err != nil {
		h.handleRescheduleErr(c, err)
		return
	}

	c.JSON(http.StatusCreated, gin.H{"reschedule_request": info})
}

// ---- shared error helpers ----

func (h *Handler) handleOwnerBookingErr(c *gin.Context, err error) {
	var ve *validation.ValidationError
	switch {
	case errors.Is(err, ErrShopNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "no shop found"})
	case errors.Is(err, ErrShopNotApproved):
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
	case errors.Is(err, ErrBookingNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "booking not found"})
	case errors.Is(err, ErrInvalidBookingStatus):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case errors.As(err, &ve):
		c.JSON(http.StatusBadRequest, gin.H{"error": ve.Message})
	default:
		h.logger.Error("owner booking action failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "operation failed"})
	}
}

func (h *Handler) handleCreateBookingErr(c *gin.Context, err error) {
	var ve *validation.ValidationError
	switch {
	case errors.Is(err, ErrServiceNotFound):
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": err.Error()})
	case errors.Is(err, ErrDuplicateBookingRequest):
		// Unlike the other conflicts below, this one means an earlier attempt
		// (e.g. a client retry after a dropped response) may have actually
		// gone through — the frontend needs a stable code, not just the
		// shared 409 status, to tell this apart from the definitive
		// rejections and know retrying blindly could double-book.
		c.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "duplicate_booking_request"})
	case errors.Is(err, ErrSlotUnavailable), errors.Is(err, ErrShopHasNoTechnicians),
		errors.Is(err, ErrTooManyPendingBookings):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case errors.Is(err, ErrShopNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "shop not found"})
	case errors.Is(err, ErrShopNotApproved), errors.Is(err, ErrCannotBookOwnShop):
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
	case errors.As(err, &ve):
		c.JSON(http.StatusBadRequest, gin.H{"error": ve.Message})
	default:
		h.logger.Error("create booking failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create booking"})
	}
}

func (h *Handler) handleRescheduleErr(c *gin.Context, err error) {
	var ve *validation.ValidationError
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
	case errors.Is(err, ErrSlotUnavailable):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case errors.As(err, &ve):
		c.JSON(http.StatusBadRequest, gin.H{"error": ve.Message})
	default:
		h.logger.Error("reschedule request failed", zap.Error(err))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create reschedule request"})
	}
}

// ---- utilities ----

// newUploadProgressReporter returns a callback to invoke once per completed
// image upload; it publishes the running percent to h.progress for uploadID.
// It's a no-op if uploadID wasn't provided (progress reporting is opt-in) or
// there's nothing to report progress on.
func (h *Handler) newUploadProgressReporter(uploadID string, total int) func() {
	if uploadID == "" || total == 0 {
		return func() {}
	}

	var completed atomic.Int32
	return func() {
		done := completed.Add(1)
		h.progress.Publish(uploadID, int(done)*100/total)
	}
}

// uploadBookingImages validates and uploads every file in the "images"
// multipart field, returning their storage URLs. On any validation or
// upload failure it cleans up whatever was already uploaded in this call
// before returning, so a rejected request never leaves orphaned files.
func (h *Handler) uploadBookingImages(c *gin.Context, uploadID string, totalServiceQuantity int) (urls []string, status int, errMsg string) {
	form := c.Request.MultipartForm
	if form == nil {
		return nil, 0, ""
	}
	files := form.File["images"]
	if len(files) == 0 {
		return nil, 0, ""
	}
	if err := validation.ValidateBookingImageCount(len(files), totalServiceQuantity); err != nil {
		return nil, http.StatusBadRequest, err.Error()
	}

	onProgress := h.newUploadProgressReporter(uploadID, len(files))

	urls, err := h.uploadBookingImagesConcurrent(c.Request.Context(), files, onProgress)
	if err == nil {
		return urls, 0, ""
	}

	var uploadErr *bookingImageUploadError
	if errors.As(err, &uploadErr) {
		if uploadErr.status == http.StatusInternalServerError {
			h.logger.Warn("parallel booking image upload failed; retrying sequentially", zap.Error(err))
			urls, retryErr := h.uploadBookingImagesSequential(c.Request.Context(), files, onProgress)
			if retryErr == nil {
				return urls, 0, ""
			}
			err = retryErr
			errors.As(err, &uploadErr)
		}
		if uploadErr != nil {
			return nil, uploadErr.status, uploadErr.message
		}
	}

	return nil, http.StatusInternalServerError, "failed to upload image"
}

func (h *Handler) uploadBookingImagesConcurrent(ctx context.Context, files []*multipart.FileHeader, onProgress func()) ([]string, error) {
	urls := make([]string, len(files))
	g, uploadCtx := errgroup.WithContext(ctx)
	g.SetLimit(3)

	for i, header := range files {
		i, header := i, header
		g.Go(func() error {
			url, err := h.uploadSingleBookingImage(uploadCtx, header)
			if err != nil {
				return err
			}
			urls[i] = url
			onProgress()
			return nil
		})
	}

	if err := g.Wait(); err != nil {
		h.deleteUploadedImages(ctx, urls...)
		return nil, err
	}

	return urls, nil
}

func (h *Handler) uploadBookingImagesSequential(ctx context.Context, files []*multipart.FileHeader, onProgress func()) ([]string, error) {
	urls := make([]string, 0, len(files))
	for _, header := range files {
		url, err := h.uploadSingleBookingImage(ctx, header)
		if err != nil {
			h.deleteUploadedImages(ctx, urls...)
			return nil, err
		}
		urls = append(urls, url)
		onProgress()
	}
	return urls, nil
}

func (h *Handler) uploadSingleBookingImage(ctx context.Context, header *multipart.FileHeader) (string, error) {
	file, err := header.Open()
	if err != nil {
		return "", &bookingImageUploadError{
			status:  http.StatusBadRequest,
			message: "failed to read image",
			cause:   err,
		}
	}
	defer file.Close() //nolint:errcheck

	mimeType, err := validation.ValidateImage(file, header.Size)
	if err != nil {
		return "", &bookingImageUploadError{
			status:  http.StatusBadRequest,
			message: err.Error(),
			cause:   err,
		}
	}
	if _, err := file.Seek(0, 0); err != nil {
		return "", &bookingImageUploadError{
			status:  http.StatusInternalServerError,
			message: "failed to process image",
			cause:   err,
		}
	}

	url, err := h.store.Upload(ctx, "bookings", header.Filename, file, header.Size, mimeType)
	if err != nil {
		h.logger.Error("booking image upload failed", zap.Error(err))
		return "", &bookingImageUploadError{
			status:  http.StatusInternalServerError,
			message: "failed to upload image",
			cause:   err,
		}
	}
	return url, nil
}

func (h *Handler) deleteUploadedImages(ctx context.Context, urls ...string) {
	for _, url := range urls {
		if url == "" {
			continue
		}
		if err := h.store.DeleteByURL(ctx, url); err != nil {
			h.logger.Warn("failed to delete orphaned image", zap.String("url", url), zap.Error(err))
		}
	}
}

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
