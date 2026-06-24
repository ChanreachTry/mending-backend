package review

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/db"
	"github.com/ChanreachTry/mending-backend/internal/middleware"
	"github.com/ChanreachTry/mending-backend/internal/notification"
	"github.com/ChanreachTry/mending-backend/internal/storage"
)

// RegisterRoutes mounts all review-related routes.
func RegisterRoutes(
	api *gin.RouterGroup,
	database *db.DB,
	store storage.Storage,
	hub *notification.Hub,
	logger *zap.Logger,
	requireAuth gin.HandlerFunc,
) {
	repo := NewRepository(database.Pool())
	svc := NewService(repo, store, hub, logger)
	h := NewHandler(svc, store, logger)

	// Public — anyone can browse shop reviews.
	api.GET("/shops/:shopId/reviews", h.listShopReviews)

	// Shared read — any authenticated role can see a booking's review.
	api.GET("/bookings/:id/review",
		requireAuth,
		middleware.RequireRole("customer", "shop_owner", "technician"),
		h.getReview,
	)

	// Customer — create / edit / delete their own review and its images.
	customer := api.Group("/bookings/:id/review",
		requireAuth,
		middleware.RequireRole("customer"),
	)
	customer.POST("", h.createReview)
	customer.PATCH("", h.updateReview)
	customer.DELETE("", h.deleteReview)

	// Owner — reply to a review on their shop.
	owner := api.Group("/bookings/:id/review/reply",
		requireAuth,
		middleware.RequireRole("shop_owner"),
	)
	owner.POST("", h.createReply)
	owner.PATCH("", h.updateReply)
	owner.DELETE("", h.deleteReply)
}
