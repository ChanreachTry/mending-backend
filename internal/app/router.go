package app

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/config"
	"github.com/ChanreachTry/mending-backend/internal/db"
	"github.com/ChanreachTry/mending-backend/internal/middleware"
)

type Router struct {
	engine *gin.Engine
}

func NewRouter(cfg *config.Config, database *db.DB, logger *zap.Logger) *Router {
	switch cfg.Server.Env {
	case "production":
		gin.SetMode(gin.ReleaseMode)
	case "test":
		gin.SetMode(gin.TestMode)
	default:
		gin.SetMode(gin.DebugMode)
	}

	engine := gin.New()

	r := &Router{engine: engine}
	r.engine.Use(middleware.Recovery(logger))
	r.engine.Use(middleware.RequestLogger(logger))

	return r
}

func (r *Router) Engine() *gin.Engine {
	return r.engine
}
