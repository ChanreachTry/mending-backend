package technician

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/config"
	"github.com/ChanreachTry/mending-backend/internal/db"
	"github.com/ChanreachTry/mending-backend/internal/email"
	"github.com/ChanreachTry/mending-backend/internal/middleware"
)

func RegisterRoutes(
	rg *gin.RouterGroup,
	database *db.DB,
	cfg *config.Config,
	mailer *email.Mailer,
	logger *zap.Logger,
	requireAuth gin.HandlerFunc,
) {
	repo := NewRepository(database.Pool())
	svc := NewService(repo, mailer, &cfg.Auth, &cfg.Server, logger)
	h := NewHandler(svc, logger)

	techs := rg.Group("/technicians", requireAuth, middleware.RequireRole("shop_owner"))
	techs.POST("", h.createTechnician)
	techs.GET("", h.listTechnicians)
	techs.GET("/:id", h.getTechnician)
	techs.PATCH("/:id", h.updateTechnician)
	techs.DELETE("/:id", h.deleteTechnician)
}
