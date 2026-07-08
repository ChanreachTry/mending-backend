package technician

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/auth"
	"github.com/ChanreachTry/mending-backend/internal/config"
	"github.com/ChanreachTry/mending-backend/internal/db"
	"github.com/ChanreachTry/mending-backend/internal/email"
	"github.com/ChanreachTry/mending-backend/internal/middleware"
	"github.com/ChanreachTry/mending-backend/internal/notification"
	"github.com/ChanreachTry/mending-backend/internal/storage"
)

func RegisterRoutes(
	rg *gin.RouterGroup,
	database *db.DB,
	cfg *config.Config,
	authSvc auth.Service,
	mailer *email.Mailer,
	store storage.Storage,
	hub *notification.Hub,
	logger *zap.Logger,
	requireAuth gin.HandlerFunc,
) {
	repo := NewRepository(database.Pool())
	svc := NewService(repo, authSvc, mailer, &cfg.Auth, &cfg.Server, store, hub, logger)
	h := NewHandler(svc, store, logger)

	techs := rg.Group("/technicians", requireAuth, middleware.RequireRole("shop_owner"))
	techs.POST("", h.createTechnician)
	techs.GET("", h.listTechnicians)
	techs.GET("/:id", h.getTechnician)
	techs.PATCH("/:id", h.updateTechnician)
	techs.POST("/:id/resend-verification-email", h.resendTechnicianEmailVerification)
	techs.DELETE("/:id", h.deleteTechnician)
}
