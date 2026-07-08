package middleware

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/ChanreachTry/mending-backend/internal/auth"
	"github.com/ChanreachTry/mending-backend/internal/config"
)

// PasswordChangeChecker resolves facts about a user's account that can make
// an otherwise still-valid, unexpired access token stale: their local
// password changing, or (for technicians) the account being deactivated by
// the shop owner. Implemented by auth.Repository; hasLocalPassword is false
// for OAuth-only accounts (customer/shop owner), which have nothing to
// invalidate against.
type PasswordChangeChecker interface {
	GetPasswordChangedAt(ctx context.Context, userID uuid.UUID) (changedAt time.Time, hasLocalPassword bool, err error)
	// IsTechnicianActive reports whether a technician account is still
	// active. Only meaningful when the token's role is "technician"; other
	// roles have no technicians row and this is never called for them.
	IsTechnicianActive(ctx context.Context, userID uuid.UUID) (bool, error)
}

const passwordChangeCacheTTL = 60 * time.Second

type passwordChangeCacheEntry struct {
	changedAt        time.Time
	hasLocalPassword bool
	isActive         bool
	cachedAt         time.Time
}

// passwordChangeCache avoids a DB round trip on every authenticated request:
// GetPasswordChangedAt is only re-queried once per user per TTL window, so a
// password change is enforced within at most passwordChangeCacheTTL rather
// than instantly — a deliberate latency/cost tradeoff, not a correctness gap.
type passwordChangeCache struct {
	mu      sync.Mutex
	entries map[uuid.UUID]passwordChangeCacheEntry
}

func newPasswordChangeCache() *passwordChangeCache {
	c := &passwordChangeCache{entries: make(map[uuid.UUID]passwordChangeCacheEntry)}
	go c.cleanup()
	return c
}

func (c *passwordChangeCache) get(
	ctx context.Context,
	checker PasswordChangeChecker,
	userID uuid.UUID,
	role string,
) (time.Time, bool, bool, error) {
	c.mu.Lock()
	entry, ok := c.entries[userID]
	c.mu.Unlock()
	if ok && time.Since(entry.cachedAt) < passwordChangeCacheTTL {
		return entry.changedAt, entry.hasLocalPassword, entry.isActive, nil
	}

	changedAt, hasLocalPassword, err := checker.GetPasswordChangedAt(ctx, userID)
	if err != nil {
		return time.Time{}, false, false, err
	}

	isActive := true
	if role == "technician" {
		isActive, err = checker.IsTechnicianActive(ctx, userID)
		if err != nil {
			return time.Time{}, false, false, err
		}
	}

	c.mu.Lock()
	c.entries[userID] = passwordChangeCacheEntry{
		changedAt:        changedAt,
		hasLocalPassword: hasLocalPassword,
		isActive:         isActive,
		cachedAt:         time.Now(),
	}
	c.mu.Unlock()
	return changedAt, hasLocalPassword, isActive, nil
}

func (c *passwordChangeCache) cleanup() {
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		c.mu.Lock()
		for userID, entry := range c.entries {
			if time.Since(entry.cachedAt) > 30*time.Minute {
				delete(c.entries, userID)
			}
		}
		c.mu.Unlock()
	}
}

func RequireAuth(cfg *config.AuthConfig, passwordChecker PasswordChangeChecker) gin.HandlerFunc {
	cache := newPasswordChangeCache()

	return func(c *gin.Context) {
		token, err := c.Cookie("access_token")
		if err != nil || token == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "missing or invalid token"})
			return
		}

		claims, err := auth.ParseAccessToken(token, cfg.JWTSecret)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "invalid or expired token"})
			return
		}

		// Fail open on lookup errors (e.g. transient DB issue) — this check
		// is a defense-in-depth layer on top of normal JWT validation, not
		// the primary auth gate, so an infra hiccup here shouldn't lock
		// every authenticated user out of the app.
		changedAt, hasLocalPassword, isActive, err := cache.get(c.Request.Context(), passwordChecker, claims.UserID, claims.Role)
		if err == nil {
			if hasLocalPassword && claims.IssuedAt != nil && claims.IssuedAt.Time.Before(changedAt) {
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "session revoked, please sign in again"})
				return
			}
			if !isActive {
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "account deactivated"})
				return
			}
		}

		c.Set("claims", claims)
		c.Next()
	}
}

func RequireRole(roles ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		v, exists := c.Get("claims")
		if !exists {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "missing claims"})
			return
		}
		claims := v.(*auth.Claims)
		for _, required := range roles {
			if claims.Role == required {
				c.Next()
				return
			}
		}
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "insufficient permissions"})
	}
}
