package invoice

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/db"
	"github.com/ChanreachTry/mending-backend/internal/middleware"
)

// RegisterRoutes mounts all invoice routes under /api/v1/bookings/:id/invoice.
func RegisterRoutes(
	api *gin.RouterGroup,
	database *db.DB,
	logger *zap.Logger,
	requireAuth gin.HandlerFunc,
) {
	repo := NewRepository(database.Pool())
	svc := NewService(repo, logger)
	h := NewHandler(svc, logger)

	// View — any authenticated role related to the booking.
	api.GET("/bookings/:id/invoice",
		requireAuth,
		middleware.RequireRole("customer", "shop_owner", "technician"),
		h.getInvoice,
	)

	// Add / edit / cancel items — shop_owner or assigned technician.
	items := api.Group("/bookings/:id/invoice/items",
		requireAuth,
		middleware.RequireRole("shop_owner", "technician"),
	)
	items.POST("", h.addItem)
	items.PATCH("/:item_id", h.editItem)
	items.DELETE("/:item_id", h.cancelItem)

	// Discount and finalize — shop_owner only.
	ownerOnly := api.Group("/bookings/:id/invoice",
		requireAuth,
		middleware.RequireRole("shop_owner"),
	)
	ownerOnly.PATCH("/discount", h.updateDiscount)
	ownerOnly.POST("/finalize", h.finalizeInvoice)
}
