package profile

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/auth"
	"github.com/ChanreachTry/mending-backend/internal/config"
	"github.com/ChanreachTry/mending-backend/internal/db/sqlc"
	"github.com/ChanreachTry/mending-backend/internal/email"
	"github.com/ChanreachTry/mending-backend/internal/middleware"
	"github.com/ChanreachTry/mending-backend/internal/notification"
	"github.com/ChanreachTry/mending-backend/internal/storage"
)

func RegisterRoutes(
	rg *gin.RouterGroup,
	queries *sqlc.Queries,
	cfg *config.Config,
	authSvc auth.Service,
	mailer *email.Mailer,
	store storage.Storage,
	hub *notification.Hub,
	logger *zap.Logger,
	requireAuth gin.HandlerFunc,
) {
	repo := NewRepository(queries)
	svc := NewService(repo, authSvc, mailer, &cfg.Auth, &cfg.Server, hub, logger)
	h := NewHandler(svc, store, logger)

	rg.GET("/verify-email", h.verifyEmail)

	nonAdmin := middleware.RequireRole("customer", "shop_owner", "technician")

	protected := rg.Group("", requireAuth, nonAdmin)
	protected.GET("", h.getProfile)
	protected.PATCH("", h.updateProfile)
	protected.POST("/change-email", h.requestEmailChange)
	protected.DELETE("/email", middleware.RequireRole("technician"), h.removeEmail)
	protected.POST("/resend-verification-email", h.resendEmailVerification)

	protected.PUT("/password", middleware.RequireRole("technician"), h.changePassword)

	addresses := protected.Group("/addresses", middleware.RequireRole("customer"))
	addresses.POST("", h.createAddress)
	addresses.GET("", h.listAddresses)
	addresses.GET("/:id", h.getAddress)
	addresses.PATCH("/:id", h.updateAddress)
	addresses.PATCH("/:id/default", h.setDefaultAddress)
	addresses.DELETE("/:id", h.deleteAddress)
}
