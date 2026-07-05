package middleware

import (
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/time/rate"
)

type visitorEntry struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

type rateLimiterStore struct {
	mu       sync.Mutex
	visitors map[string]*visitorEntry
	limit    rate.Limit
	burst    int
}

func newRateLimiterStore(limit rate.Limit, burst int) *rateLimiterStore {
	s := &rateLimiterStore{
		visitors: make(map[string]*visitorEntry),
		limit:    limit,
		burst:    burst,
	}
	go s.cleanup()
	return s
}

func (s *rateLimiterStore) allow(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	entry, ok := s.visitors[key]
	if !ok {
		entry = &visitorEntry{limiter: rate.NewLimiter(s.limit, s.burst)}
		s.visitors[key] = entry
	}
	entry.lastSeen = time.Now()
	return entry.limiter.Allow()
}

func (s *rateLimiterStore) cleanup() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		s.mu.Lock()
		for key, entry := range s.visitors {
			if time.Since(entry.lastSeen) > 10*time.Minute {
				delete(s.visitors, key)
			}
		}
		s.mu.Unlock()
	}
}

// RateLimit throttles requests per client IP. Use this for pre-auth routes
// (login, OAuth, refresh) where there's no authenticated identity yet.
func RateLimit(requestsPerMinute int) gin.HandlerFunc {
	return RateLimitByKey(requestsPerMinute, func(c *gin.Context) string {
		return c.ClientIP()
	})
}

// RateLimitByKey throttles requests per key, as returned by keyFunc. Use this
// on authenticated routes to key by account (e.g. user ID) instead of IP, so
// customers sharing a network (NAT, office Wi-Fi) don't share one bucket.
func RateLimitByKey(requestsPerMinute int, keyFunc func(*gin.Context) string) gin.HandlerFunc {
	store := newRateLimiterStore(
		rate.Every(time.Minute/time.Duration(requestsPerMinute)),
		requestsPerMinute,
	)
	return func(c *gin.Context) {
		if !store.allow(keyFunc(c)) {
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "too many requests, please try again later"})
			return
		}
		c.Next()
	}
}
