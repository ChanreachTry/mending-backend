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

func (s *rateLimiterStore) allow(ip string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	entry, ok := s.visitors[ip]
	if !ok {
		entry = &visitorEntry{limiter: rate.NewLimiter(s.limit, s.burst)}
		s.visitors[ip] = entry
	}
	entry.lastSeen = time.Now()
	return entry.limiter.Allow()
}

func (s *rateLimiterStore) cleanup() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		s.mu.Lock()
		for ip, entry := range s.visitors {
			if time.Since(entry.lastSeen) > 10*time.Minute {
				delete(s.visitors, ip)
			}
		}
		s.mu.Unlock()
	}
}

func RateLimit(requestsPerMinute int) gin.HandlerFunc {
	store := newRateLimiterStore(
		rate.Every(time.Minute/time.Duration(requestsPerMinute)),
		requestsPerMinute,
	)
	return func(c *gin.Context) {
		if !store.allow(c.ClientIP()) {
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "too many requests, please try again later"})
			return
		}
		c.Next()
	}
}
