package ratelimit

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Holds configruation for the rate limiter
type Config struct {
	Limit      int
	Window     time.Duration
	BurstSize  int
	SkipPaths  []string
	TrustedIPs []string
}

// Limiter implements a token bucket rate limiter
type Limiter struct {
	tokens      float64
	maxTokens   float64
	burstTokens float64
	refillRate  float64
	lastRefill  time.Time
	mu          sync.RWMutex
	skipPaths   map[string]bool
	trustedIPs  map[string]bool
	stats       Stats

	// Callbacks
	OnLimitReached func(w http.ResponseWriter, r *http.Request)
	OnAllow        func(r *http.Request, remainingTokens float64)
}

type Stats struct {
	TotalRequests   int64
	AllowedRequests int64
	BlockedRequests int64
	mu              sync.RWMutex
}

func (s *Stats) GetStats() (total, allowed, blocked int64) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.TotalRequests, s.AllowedRequests, s.BlockedRequests
}

func New(limit int, window time.Duration) *Limiter {
	return NewWithConfig(Config{
		Limit:  limit,
		Window: window,
	})
}

func NewWithConfig(config Config) *Limiter {
	if config.Limit <= 0 {
		config.Limit = 100 // default
	}

	if config.Window <= 0 {
		config.Window = time.Minute // default
	}

	limiter := &Limiter{
		tokens:     float64(config.Limit),
		maxTokens:  float64(config.Limit),
		refillRate: float64(config.Limit) / config.Window.Seconds(),
		lastRefill: time.Now(),
		skipPaths:  make(map[string]bool),
		trustedIPs: make(map[string]bool),
	}

	// Set burst tokens if specified
	if config.BurstSize > 0 {
		limiter.burstTokens = float64(config.BurstSize)
		limiter.tokens += limiter.burstTokens
		limiter.maxTokens += limiter.burstTokens
	}

	// Populate skip paths
	for _, path := range config.SkipPaths {
		limiter.skipPaths[path] = true
	}

	// Populate trusted IPs
	for _, ip := range config.TrustedIPs {
		limiter.trustedIPs[ip] = true
	}

	return limiter
}

// Allow checks if a request should be allowed
func (l *Limiter) Allow() bool {
	return l.AllowN(1)
}

// AllowN checks if N requests should be allowed
func (l *Limiter) AllowN(n int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.stats.TotalRequests += int64(n)

	now := time.Now()
	elapsed := now.Sub(l.lastRefill).Seconds()

	// Refill tokens
	tokensToAdd := elapsed * l.refillRate
	l.tokens = min(l.maxTokens, l.tokens+tokensToAdd)
	l.lastRefill = now

	// Check if we have enough tokens
	if l.tokens >= float64(n) {
		l.tokens -= float64(n)
		l.stats.AllowedRequests += int64(n)
		return true
	}

	l.stats.BlockedRequests += int64(n)
	return false
}

// RemainingTokens returns the current number of available tokens
func (l *Limiter) RemainingTokens() float64 {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.tokens
}

// Wait blocks until the request can be allowed or context is cancelled
func (l *Limiter) Wait(ctx context.Context) error {
	for {
		if l.Allow() {
			return nil
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Millisecond * 10):
			// Small delay before retry
		}
	}
}

// Reset resets the limiter to its initial state
func (l *Limiter) Reset() {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.tokens = l.maxTokens
	l.lastRefill = time.Now()
}

// shouldSkip checks if the request should skip rate limiting
func (l *Limiter) shouldSkip(r *http.Request) bool {
	// Check skip paths
	if l.skipPaths[r.URL.Path] {
		return true
	}

	// Check trusted IPs
	clientIP := getClientIP(r)

	return l.trustedIPs[clientIP]
}

// getClientIP extracts the real client IP from the request
func getClientIP(r *http.Request) string {
	// Check X-Forwarded-For header
	xForwardedFor := r.Header.Get("X-Forwarded-For")
	if xForwardedFor != "" {
		ips := strings.Split(xForwardedFor, ",")
		if len(ips) > 0 {
			return strings.TrimSpace(ips[0])
		}
	}

	// Check X-Real-IP header
	xRealIP := r.Header.Get("X-Real-IP")
	if xRealIP != "" {
		return xRealIP
	}

	// Fall back to RemoteAddr
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return ip
}

// Wrap returns HTTP middleware that applies rate limiting
func (l *Limiter) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if l.shouldSkip(r) {
			next.ServeHTTP(w, r)
			return
		}

		if !l.Allow() {
			if l.OnLimitReached != nil {
				l.OnLimitReached(w, r)
			} else {
				l.defaultLimitReached(w, r)
			}
			return
		}

		// Add rate limit headers
		remaining := l.RemainingTokens()
		w.Header().Set("X-RateLimit-Remaining", fmt.Sprintf("%.0f", remaining))
		w.Header().Set("X-RateLimit-Limit", fmt.Sprintf("%.0f", l.maxTokens))

		// Call success callback if set
		if l.OnAllow != nil {
			l.OnAllow(r, remaining)
		}

		next.ServeHTTP(w, r)
	})
}

// defaultLimitReached is the default handler for rate limit exceeded
func (l *Limiter) defaultLimitReached(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Retry-After", "60")
	w.Header().Set("X-RateLimit-Remaining", "0")
	w.Header().Set("X-RateLimit-Limit", fmt.Sprintf("%.0f", l.maxTokens))
	http.Error(w, "Rate limit exceeded. Too many requests.", http.StatusTooManyRequests)
}

// GetStats returns current limiter statistics
func (l *Limiter) GetStats() (total, allowed, blocked int64) {
	return l.stats.GetStats()
}

// WrapFunc returns HTTP middleware as a function
func (l *Limiter) WrapFunc(next http.HandlerFunc) http.HandlerFunc {
	return l.Wrap(next).ServeHTTP
}

// SetSkipPaths updates the paths that should skip rate limiting
func (l *Limiter) SetSkipPaths(paths []string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.skipPaths = make(map[string]bool)
	for _, path := range paths {
		l.skipPaths[path] = true
	}
}

// SetTrustedIPs updates the IP addresses that should skip rate limiting
func (l *Limiter) SetTrustedIPs(ips []string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.trustedIPs = make(map[string]bool)
	for _, ip := range ips {
		l.trustedIPs[ip] = true
	}
}

// min returns the minimum of two float64 values
func min(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}
