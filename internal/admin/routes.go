package admin

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/config"
	"github.com/ChanreachTry/mending-backend/internal/db"
	"github.com/ChanreachTry/mending-backend/internal/email"
	"github.com/ChanreachTry/mending-backend/internal/middleware"
	"github.com/ChanreachTry/mending-backend/internal/notification"
)

func RegisterRoutes(
	rg *gin.RouterGroup,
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

	requireAdmin := middleware.RequireRole("admin")

	registrations := rg.Group("/shop-registrations", requireAuth, requireAdmin)
	registrations.GET("", h.listRegistrations)
	registrations.GET("/:id", h.getRegistrationDetail)
	registrations.POST("/:id/approve", h.approveRegistration)
	registrations.POST("/:id/reject", h.rejectRegistration)
}
