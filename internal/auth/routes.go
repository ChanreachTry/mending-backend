package auth

import (
	"fmt"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/auth/provider"
	"github.com/ChanreachTry/mending-backend/internal/config"
	"github.com/ChanreachTry/mending-backend/internal/storage"
)

type RouteLimiters struct {
	AdminLogin      gin.HandlerFunc
	OAuthRedeem     gin.HandlerFunc
	OAuthInit       gin.HandlerFunc
	Refresh         gin.HandlerFunc
	TechnicianLogin gin.HandlerFunc
}

func RegisterRoutes(
	rg *gin.RouterGroup,
	pool *pgxpool.Pool,
	cfg *config.Config,
	store storage.Storage,
	logger *zap.Logger,
	requireAuth,
	requireCustomerRole gin.HandlerFunc,
	limiters RouteLimiters,
	shopState ShopStateGetter,
) (Service, error) {
	registry := provider.NewRegistry()
	if err := registry.Register("google", provider.NewGoogle(&cfg.OAuth.Google)); err != nil {
		return nil, fmt.Errorf("register google provider: %w", err)
	}

	svc := NewService(NewRepository(pool), registry, &cfg.Auth, store, logger)
	h := NewHandler(svc, cfg, store, logger, shopState)

	rg.GET("/customer/google", limiters.OAuthInit, h.loginAsCustomer)
	rg.GET("/shop-owner/google", limiters.OAuthInit, h.loginAsShopOwner)
	rg.GET("/oauth/callback", h.oauthCallback)
	rg.POST("/oauth/redeem", limiters.OAuthRedeem, h.redeemCode)
	rg.POST("/admin/login", limiters.AdminLogin, h.adminLogin)
	rg.POST("/technician/login", limiters.TechnicianLogin, h.technicianLogin)
	rg.POST("/refresh", limiters.Refresh, h.refresh)
	// Not behind requireAuth: logout must still work with an access token
	// that requireAuth would otherwise reject (expired, or already
	// invalidated by a password change/LogoutAll) — the handler identifies
	// the session from the refresh_token cookie itself, not from claims, so
	// gating it on a still-valid access token only breaks the exact case
	// this exists for: forcing an already-revoked session to actually clear
	// its cookies instead of silently failing to log out.
	rg.POST("/logout", h.logout)

	protected := rg.Group("", requireAuth)
	protected.POST("/logout-all", h.logoutAll)
	protected.GET("/me", h.me)
	protected.POST("/onboarding", requireCustomerRole, h.customerOnboarding)

	return svc, nil
}
