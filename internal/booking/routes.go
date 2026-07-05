package booking

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/config"
	"github.com/ChanreachTry/mending-backend/internal/db"
	"github.com/ChanreachTry/mending-backend/internal/email"
	"github.com/ChanreachTry/mending-backend/internal/middleware"
	"github.com/ChanreachTry/mending-backend/internal/notification"
	"github.com/ChanreachTry/mending-backend/internal/storage"
)

func RegisterRoutes(
	api *gin.RouterGroup,
	shopGrp *gin.RouterGroup,
	database *db.DB,
	hub *notification.Hub,
	mailer *email.Mailer,
	srv *config.ServerConfig,
	store storage.Storage,
	logger *zap.Logger,
	requireAuth gin.HandlerFunc,
) {
	repo := NewRepository(database.Pool())
	svc := NewService(repo, hub, mailer, srv, logger)
	h := NewHandler(svc, store, logger)

	api.GET("/shops/:shopId/available-slots",
		requireAuth,
		middleware.RequireRole("customer", "shop_owner"),
		h.getAvailableSlots,
	)

	// Two layers on booking creation: a tighter per-account limit is the
	// primary guard (precise — doesn't punish other customers sharing a
	// network), backed by a looser per-IP limit that catches an attacker
	// spinning up multiple accounts from one source, which a per-account
	// limit alone can't see since each new account gets its own bucket.
	createBookingAccountLimiter := middleware.RateLimitByKey(10, func(c *gin.Context) string {
		return mustClaims(c).UserID.String()
	})
	createBookingIPLimiter := middleware.RateLimit(30)

	customer := api.Group("/bookings", requireAuth, middleware.RequireRole("customer"))
	{
		customer.POST("", createBookingIPLimiter, createBookingAccountLimiter, h.createBooking)
		customer.GET("/upload-progress/:uploadId", h.getUploadProgress)
		customer.GET("", h.listMyBookings)
		customer.GET("/:id", h.getMyBooking)
		customer.GET("/:id/report", h.getMyBookingRepairReport)
		customer.POST("/:id/cancel", h.cancelMyBooking)
		customer.PATCH("/:id/scheduled-time", h.rescheduleDirectly)
		customer.POST("/:id/reschedule-request", h.createRescheduleRequest)
	}

	api.POST("/reschedule-requests/:id/respond",
		requireAuth,
		middleware.RequireRole("customer", "shop_owner"),
		h.respondRescheduleRequest,
	)

	techGrp := api.Group("/technician", requireAuth, middleware.RequireRole("technician"))
	{
		techGrp.GET("/shop", h.getTechnicianShop)
		techGrp.GET("/tasks", h.listTechnicianTasks)
		techGrp.GET("/tasks/:id", h.getTechnicianTask)
		techGrp.POST("/tasks/:id/status", h.advanceTechnicianTaskStatus)
	}

	ownerBookings := shopGrp.Group("/bookings", requireAuth, middleware.RequireRole("shop_owner"))
	{
		ownerBookings.GET("", h.listShopBookings)
		ownerBookings.GET("/:id", h.getShopBooking)
		ownerBookings.GET("/:id/report", h.getShopBookingRepairReport)
		ownerBookings.POST("/:id/confirm", h.confirmBooking)
		ownerBookings.POST("/:id/reject", h.rejectBooking)
		ownerBookings.POST("/:id/cancel", h.cancelShopBooking)
		ownerBookings.POST("/:id/assign", h.assignTechnician)
		ownerBookings.POST("/:id/reschedule-request", h.createOwnerRescheduleRequest)
	}
}
