package app

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/admin"
	"github.com/ChanreachTry/mending-backend/internal/auth"
	"github.com/ChanreachTry/mending-backend/internal/booking"
	"github.com/ChanreachTry/mending-backend/internal/config"
	"github.com/ChanreachTry/mending-backend/internal/db"
	"github.com/ChanreachTry/mending-backend/internal/email"
	"github.com/ChanreachTry/mending-backend/internal/invoice"
	"github.com/ChanreachTry/mending-backend/internal/middleware"
	"github.com/ChanreachTry/mending-backend/internal/notification"
	"github.com/ChanreachTry/mending-backend/internal/profile"
	"github.com/ChanreachTry/mending-backend/internal/review"
	"github.com/ChanreachTry/mending-backend/internal/shop"
	"github.com/ChanreachTry/mending-backend/internal/storage"
	"github.com/ChanreachTry/mending-backend/internal/task"
	"github.com/ChanreachTry/mending-backend/internal/technician"
	"github.com/ChanreachTry/mending-backend/internal/upload"
)

type shopStateAdapter struct{ repo shop.Repository }

func (a shopStateAdapter) GetOwnerShopState(ctx context.Context, ownerID uuid.UUID) (auth.OwnerShopState, error) {
	state, err := a.repo.GetOwnerShopState(ctx, ownerID)
	if err != nil {
		return auth.OwnerShopState{}, err
	}
	return auth.OwnerShopState{HasShop: state.HasShop, ShopStatus: state.ShopStatus}, nil
}

type Router struct {
	engine      *gin.Engine
	logger      *zap.Logger
	shutdownCtx context.Context
}

func NewRouter(cfg *config.Config, database *db.DB, logger *zap.Logger, shutdownCtx context.Context) (*Router, error) {
	switch cfg.Server.Env {
	case "production":
		gin.SetMode(gin.ReleaseMode)
	case "test":
		gin.SetMode(gin.TestMode)
	default:
		gin.SetMode(gin.DebugMode)
	}

	engine := gin.New()
	engine.Use(middleware.Recovery(logger))
	engine.Use(middleware.RequestLogger(logger))
	engine.Use(middleware.CORS(&cfg.Server))

	r := &Router{engine: engine, logger: logger, shutdownCtx: shutdownCtx}
	if err := r.registerRoutes(cfg, database); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *Router) registerRoutes(cfg *config.Config, database *db.DB) error {
	r.engine.GET("/health", func(c *gin.Context) {
		if err := database.Ping(c.Request.Context()); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "database connection failed"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	store, err := storage.New(&cfg.Storage)
	if err != nil {
		return fmt.Errorf("create storage client: %w", err)
	}

	mailer := email.New(&cfg.Email)
	hub := notification.NewHub()

	queries := database.Queries()
	go r.runSessionCleanup(queries)
	authRepoForMiddleware := auth.NewRepository(database.Pool())
	requireAuth := middleware.RequireAuth(&cfg.Auth, authRepoForMiddleware)
	requireCustomerRole := middleware.RequireRole("customer")
	limiters := auth.RouteLimiters{
		AdminLogin:      middleware.RateLimit(5),
		OAuthRedeem:     middleware.RateLimit(10),
		OAuthInit:       middleware.RateLimit(20),
		Refresh:         middleware.RateLimit(30),
		TechnicianLogin: middleware.RateLimit(10),
	}
	api := r.engine.Group("/api/v1")

	shopRepo := shop.NewRepository(database.Pool())

	authSvc, err := auth.RegisterRoutes(api.Group("/auth"), database.Pool(), cfg, store, r.logger, requireAuth, requireCustomerRole, limiters, shopStateAdapter{shopRepo})
	if err != nil {
		return fmt.Errorf("register auth routes: %w", err)
	}

	shopGrp := api.Group("/shop")
	shop.RegisterRoutes(shopGrp, database, authSvc, hub, mailer, &cfg.Server, store, r.logger, requireAuth)
	technician.RegisterRoutes(shopGrp, database, cfg, authSvc, mailer, store, hub, r.logger, requireAuth)
	booking.RegisterRoutes(api, shopGrp, database, hub, mailer, &cfg.Server, store, r.logger, requireAuth)
	task.RegisterRoutes(api, database, hub, store, r.logger, requireAuth)
	invoice.RegisterRoutes(api, database, hub, mailer, &cfg.Server, r.logger, requireAuth)
	review.RegisterRoutes(api, database, store, hub, r.logger, requireAuth)
	admin.RegisterRoutes(api.Group("/admin"), database, hub, mailer, &cfg.Server, r.logger, requireAuth)
	notification.RegisterRoutes(api.Group("/notifications"), hub, queries, r.logger, requireAuth, r.shutdownCtx)
	profile.RegisterRoutes(api.Group("/profile"), queries, cfg, authSvc, mailer, store, hub, r.logger, requireAuth)

	uploadHandler := upload.NewHandler(store, r.logger)
	api.POST("/upload", requireAuth, uploadHandler.UploadImage)

	return nil
}

func (r *Router) Engine() *gin.Engine {
	return r.engine
}

func (r *Router) runSessionCleanup(queries interface {
	DeleteExpiredSessions(ctx context.Context) error
}) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for range ticker.C {
		if err := queries.DeleteExpiredSessions(context.Background()); err != nil {
			r.logger.Warn("session cleanup failed", zap.Error(err))
		}
	}
}
