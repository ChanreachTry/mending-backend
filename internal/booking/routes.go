package booking

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/db"
	"github.com/ChanreachTry/mending-backend/internal/middleware"
	"github.com/ChanreachTry/mending-backend/internal/notification"
)

// RegisterRoutes mounts all booking-related routes.
//
//   api      — the /api/v1 group
//   shopGrp  — the /api/v1/shop group (shared with shop/technician packages)
func RegisterRoutes(
	api *gin.RouterGroup,
	shopGrp *gin.RouterGroup,
	database *db.DB,
	hub *notification.Hub,
	logger *zap.Logger,
	requireAuth gin.HandlerFunc,
) {
	repo := NewRepository(database.Pool())
	svc := NewService(repo, hub, logger)
	h := NewHandler(svc, logger)

	// Slot availability — accessible to authenticated customers and owners browsing shops.
	api.GET("/shops/:shopId/available-slots",
		requireAuth,
		middleware.RequireRole("customer", "shop_owner"),
		h.getAvailableSlots,
	)

	// Customer booking routes.
	customer := api.Group("/bookings", requireAuth, middleware.RequireRole("customer"))
	{
		customer.POST("", h.createBooking)
		customer.GET("", h.listMyBookings)
		customer.GET("/:id", h.getMyBooking)
		customer.POST("/:id/cancel", h.cancelMyBooking)
		customer.PATCH("/:id/scheduled-time", h.rescheduleDirectly)
		customer.POST("/:id/reschedule-request", h.createRescheduleRequest)
	}

	// Reschedule-request respond — both customer and shop_owner can be the responder.
	api.POST("/reschedule-requests/:id/respond",
		requireAuth,
		middleware.RequireRole("customer", "shop_owner"),
		h.respondRescheduleRequest,
	)

	// Shop owner booking routes.
	ownerBookings := shopGrp.Group("/bookings", requireAuth, middleware.RequireRole("shop_owner"))
	{
		ownerBookings.GET("", h.listShopBookings)
		ownerBookings.GET("/:id", h.getShopBooking)
		ownerBookings.POST("/:id/confirm", h.confirmBooking)
		ownerBookings.POST("/:id/reject", h.rejectBooking)
		ownerBookings.POST("/:id/cancel", h.cancelShopBooking)
		ownerBookings.POST("/:id/assign", h.assignTechnician)
		ownerBookings.POST("/:id/reschedule-request", h.createOwnerRescheduleRequest)
	}
}
