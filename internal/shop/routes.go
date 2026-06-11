package shop

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/auth"
	"github.com/ChanreachTry/mending-backend/internal/db"
	"github.com/ChanreachTry/mending-backend/internal/email"
	"github.com/ChanreachTry/mending-backend/internal/middleware"
	"github.com/ChanreachTry/mending-backend/internal/notification"
	"github.com/ChanreachTry/mending-backend/internal/storage"
)

func RegisterRoutes(
	rg *gin.RouterGroup,
	database *db.DB,
	authSvc auth.Service,
	hub *notification.Hub,
	mailer *email.Mailer,
	store storage.Storage,
	logger *zap.Logger,
	requireAuth gin.HandlerFunc,
) {
	repo := NewRepository(database.Pool())
	svc := NewService(repo, authSvc, hub, mailer, logger)
	h := NewHandler(svc, store, logger)

	rg.GET("/categories", h.listCategories)

	customer := rg.Group("", requireAuth, middleware.RequireRole("customer"))
	customer.GET("/discover", h.discoverShops)
	customer.GET("/:id", h.getShopDetails)

	protected := rg.Group("", requireAuth, middleware.RequireRole("shop_owner"))
	protected.GET("/me", h.getShopSummary)
	protected.GET("/me/registration", h.getRegistration)
	protected.GET("/me/profile", h.getShopProfile)
	protected.PATCH("/me/profile", h.updateShopProfile)
	protected.POST("/onboarding", h.registerShop)
	protected.POST("/registration", h.retryRegistration)

	services := protected.Group("/services")
	services.POST("", h.createService)
	services.GET("", h.listServices)
	services.PATCH("/:id", h.updateService)
	services.DELETE("/:id", h.deleteService)
}
