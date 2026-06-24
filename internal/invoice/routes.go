package invoice

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/config"
	"github.com/ChanreachTry/mending-backend/internal/db"
	"github.com/ChanreachTry/mending-backend/internal/email"
	"github.com/ChanreachTry/mending-backend/internal/middleware"
	"github.com/ChanreachTry/mending-backend/internal/notification"
)

// RegisterRoutes mounts all invoice routes under /api/v1/bookings/:id/invoice.
func RegisterRoutes(
	api *gin.RouterGroup,
	database *db.DB,
	hub *notification.Hub,
	mailer *email.Mailer,
	srv *config.ServerConfig,
	logger *zap.Logger,
	requireAuth gin.HandlerFunc,
) {
	repo := NewRepository(database.Pool())
	svc := NewService(repo, hub, mailer, srv, logger)
	h := NewHandler(svc, logger)

	// View — any authenticated role related to the booking.
	api.GET("/bookings/:id/invoice",
		requireAuth,
		middleware.RequireRole("customer", "shop_owner", "technician"),
		h.getInvoice,
	)

	// Replace items — shop_owner (full draft incl. price/discount) or
	// technician (items only, no price control; handler branches by role).
	// The invoice editor always submits its full draft item list rather than
	// diffing individual line changes.
	api.PUT("/bookings/:id/invoice/items",
		requireAuth,
		middleware.RequireRole("shop_owner", "technician"),
		h.replaceItems,
	)

	// Finalize — shop_owner only.
	ownerOnly := api.Group("/bookings/:id/invoice",
		requireAuth,
		middleware.RequireRole("shop_owner"),
	)
	ownerOnly.POST("/finalize", h.finalizeInvoice)
}
