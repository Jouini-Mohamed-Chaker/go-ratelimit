package ratelimit

import (
	"net/http"
	"sync"
	"time"
)

// Limiter implements a token bucket rate limiter
type Limiter struct {
	tokens     float64
	maxTokens  float64
	refillRate float64
	lastRefill time.Time
	mu         sync.Mutex

	// OnLimitReached is called when a request is blocked
	// If nil defaults to returning 429 status
	OnLimitReached func(w http.ResponseWriter, r *http.Request)
}

// New creates a new rate limiter with the specified limit and time window
// limit: maximum number of requests allowed
// window: time duration for the rate limit window
func New(limit int, window time.Duration) *Limiter {
	return &Limiter{
		tokens:     float64(limit),
		maxTokens:  float64(limit),
		refillRate: float64(limit) / window.Seconds(),
		lastRefill: time.Now(),
	}
}

// Allow checks if a request should be allowed
// Returns true if the request is within the rate limits and false otherwise
func (l *Limiter) Allow() bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	elapsed := now.Sub(l.lastRefill).Seconds()

	// Add tokens based on elapsed
	tokensToAdd := elapsed * l.refillRate
	l.tokens = min(l.maxTokens, l.tokens+tokensToAdd)
	l.lastRefill = now

	// check if we have tokens available
	if l.tokens >= 1.0 {
		l.tokens--
		return true
	}

	return false
}

// Wrap return the HTTP middleware that applies rate limiting
func (l *Limiter) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !l.Allow() {
			if l.OnLimitReached != nil {
				l.OnLimitReached(w, r)
			} else {
				http.Error(w, "Too many requests", http.StatusTooManyRequests)
			}
			return
		}
		next.ServeHTTP(w, r)
	})
}

// min returns the minimum of two float64 values
func min(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}
