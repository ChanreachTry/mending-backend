package profile

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/config"
	"github.com/ChanreachTry/mending-backend/internal/db/sqlc"
	"github.com/ChanreachTry/mending-backend/internal/email"
	"github.com/ChanreachTry/mending-backend/internal/middleware"
	"github.com/ChanreachTry/mending-backend/internal/storage"
)

func RegisterRoutes(
	rg *gin.RouterGroup,
	queries *sqlc.Queries,
	cfg *config.Config,
	mailer *email.Mailer,
	store storage.Storage,
	logger *zap.Logger,
	requireAuth gin.HandlerFunc,
) {
	repo := NewRepository(queries)
	svc := NewService(repo, mailer, &cfg.Auth, &cfg.Server, logger)
	h := NewHandler(svc, store, logger)

	// Public: email verification link lands here (token carries identity)
	rg.GET("/verify-email", h.verifyEmail)

	// All profile endpoints require auth. Admin is excluded by only allowing
	// the three non-admin roles.
	nonAdmin := middleware.RequireRole("customer", "shop_owner", "technician")

	protected := rg.Group("", requireAuth, nonAdmin)
	protected.GET("", h.getProfile)
	protected.PATCH("", h.updateProfile)
	protected.POST("/change-email", h.requestEmailChange)

	// Technician only: password change
	protected.PUT("/password", middleware.RequireRole("technician"), h.changePassword)

	// Customer only: saved places (addresses)
	addresses := protected.Group("/addresses", middleware.RequireRole("customer"))
	addresses.POST("", h.createAddress)
	addresses.GET("", h.listAddresses)
	addresses.GET("/:id", h.getAddress)
	addresses.PATCH("/:id", h.updateAddress)
	addresses.PATCH("/:id/default", h.setDefaultAddress)
	addresses.DELETE("/:id", h.deleteAddress)
}
