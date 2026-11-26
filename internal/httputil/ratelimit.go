package httputil

import (
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

type rateBucket struct {
	tokens   float64
	lastSeen time.Time
}

const maxRateLimitBuckets = 10000

// RateLimiter provides lightweight per-IP token bucket limiting without external dependencies.
type RateLimiter struct {
	mu          sync.Mutex
	buckets     map[string]*rateBucket
	refillPerNs float64
	burst       float64
	lastSweep   time.Time
}

func NewRateLimiter(perMinute, burst int) *RateLimiter {
	if perMinute <= 0 {
		perMinute = 30
	}
	if burst <= 0 {
		burst = perMinute
	}
	return &RateLimiter{
		buckets:     make(map[string]*rateBucket),
		refillPerNs: float64(perMinute) / float64(time.Minute),
		burst:       float64(burst),
		lastSweep:   time.Now(),
	}
}

func (rl *RateLimiter) Allow(key string) bool {
	now := time.Now()
	rl.mu.Lock()
	defer rl.mu.Unlock()

	if now.Sub(rl.lastSweep) > 5*time.Minute {
		for k, b := range rl.buckets {
			if now.Sub(b.lastSeen) > 10*time.Minute {
				delete(rl.buckets, k)
			}
		}
		rl.lastSweep = now
	}

	b, ok := rl.buckets[key]
	if !ok {
		if len(rl.buckets) >= maxRateLimitBuckets {
			for k, old := range rl.buckets {
				if now.Sub(old.lastSeen) > time.Minute {
					delete(rl.buckets, k)
				}
			}
			if len(rl.buckets) >= maxRateLimitBuckets {
				rl.buckets = make(map[string]*rateBucket)
			}
		}
		rl.buckets[key] = &rateBucket{tokens: rl.burst - 1, lastSeen: now}
		return true
	}

	elapsed := now.Sub(b.lastSeen)
	if elapsed > 0 {
		b.tokens += float64(elapsed) * rl.refillPerNs
		if b.tokens > rl.burst {
			b.tokens = rl.burst
		}
	}
	b.lastSeen = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

func (rl *RateLimiter) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !rl.Allow(c.ClientIP()) {
			Error(c, http.StatusTooManyRequests, "rate_limited", "too many requests, please try again shortly", nil)
			return
		}
		c.Next()
	}
}
