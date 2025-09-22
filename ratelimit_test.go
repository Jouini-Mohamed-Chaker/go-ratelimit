package ratelimit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNew(t *testing.T) {
	limiter := New(10, time.Minute)
	
	if limiter.maxTokens != 10 {
		t.Errorf("Expected maxTokens to be 10, got %f", limiter.maxTokens)
	}
	
	if limiter.refillRate != 10.0/60.0 {
		t.Errorf("Expected refillRate to be %f, got %f", 10.0/60.0, limiter.refillRate)
	}
	
	if limiter.tokens != 10 {
		t.Errorf("Expected initial tokens to be 10, got %f", limiter.tokens)
	}
}

func TestNewWithConfig(t *testing.T) {
	config := Config{
		Limit:      5,
		Window:     30 * time.Second,
		BurstSize:  2,
		SkipPaths:  []string{"/health", "/ping"},
		TrustedIPs: []string{"127.0.0.1", "192.168.1.1"},
	}
	
	limiter := NewWithConfig(config)
	
	if limiter.maxTokens != 7 { // 5 + 2 burst
		t.Errorf("Expected maxTokens to be 7, got %f", limiter.maxTokens)
	}
	
	if limiter.tokens != 7 {
		t.Errorf("Expected initial tokens to be 7, got %f", limiter.tokens)
	}
	
	if !limiter.skipPaths["/health"] {
		t.Error("Expected /health to be in skipPaths")
	}
	
	if !limiter.trustedIPs["127.0.0.1"] {
		t.Error("Expected 127.0.0.1 to be in trustedIPs")
	}
}

func TestNewWithConfigDefaults(t *testing.T) {
	// Test with invalid values to ensure defaults are applied
	config := Config{
		Limit:  -1,
		Window: -1 * time.Second,
	}
	
	limiter := NewWithConfig(config)
	
	if limiter.maxTokens != 100 {
		t.Errorf("Expected default limit of 100, got %f", limiter.maxTokens)
	}
	
	if limiter.refillRate != 100.0/60.0 {
		t.Errorf("Expected default window of 1 minute, got refill rate %f", limiter.refillRate)
	}
}

func TestAllow(t *testing.T) {
	limiter := New(2, time.Minute)
	
	// Should allow first request
	if !limiter.Allow() {
		t.Error("Expected first request to be allowed")
	}
	
	// Should allow second request
	if !limiter.Allow() {
		t.Error("Expected second request to be allowed")
	}
	
	// Should block third request
	if limiter.Allow() {
		t.Error("Expected third request to be blocked")
	}
}

func TestAllowN(t *testing.T) {
	limiter := New(5, time.Minute)
	
	// Should allow 3 requests at once
	if !limiter.AllowN(3) {
		t.Error("Expected 3 requests to be allowed")
	}
	
	// Should allow 2 more requests
	if !limiter.AllowN(2) {
		t.Error("Expected 2 more requests to be allowed")
	}
	
	// Should block 1 more request
	if limiter.AllowN(1) {
		t.Error("Expected 1 more request to be blocked")
	}
}

func TestTokenRefill(t *testing.T) {
	limiter := New(2, 100*time.Millisecond) // 2 tokens per 100ms
	
	// Consume all tokens
	limiter.Allow()
	limiter.Allow()
	
	// Should be blocked
	if limiter.Allow() {
		t.Error("Expected request to be blocked")
	}
	
	// Wait for refill
	time.Sleep(60 * time.Millisecond) // Should refill ~1.2 tokens
	
	// Should now be allowed
	if !limiter.Allow() {
		t.Error("Expected request to be allowed after refill")
	}
}

func TestRemainingTokens(t *testing.T) {
	limiter := New(5, time.Minute)
	
	remaining := limiter.RemainingTokens()
	if remaining != 5 {
		t.Errorf("Expected 5 remaining tokens, got %f", remaining)
	}
	
	limiter.Allow()
	remaining = limiter.RemainingTokens()
	if remaining != 4 {
		t.Errorf("Expected 4 remaining tokens, got %f", remaining)
	}
}

func TestWait(t *testing.T) {
	limiter := New(1, 50*time.Millisecond)
	
	// Consume the token
	limiter.Allow()
	
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	
	start := time.Now()
	err := limiter.Wait(ctx)
	duration := time.Since(start)
	
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
	
	if duration < 40*time.Millisecond {
		t.Errorf("Expected to wait at least 40ms, waited %v", duration)
	}
}

func TestWaitTimeout(t *testing.T) {
	limiter := New(1, time.Second) // Very slow refill
	
	// Consume the token
	limiter.Allow()
	
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	
	err := limiter.Wait(ctx)
	if err != context.DeadlineExceeded {
		t.Errorf("Expected context deadline exceeded, got %v", err)
	}
}

func TestReset(t *testing.T) {
	limiter := New(3, time.Minute)
	
	// Consume tokens
	limiter.Allow()
	limiter.Allow()
	
	remaining := limiter.RemainingTokens()
	if remaining < 0.99 || remaining > 1.01 {
		t.Errorf("Expected ~1 remaining token before reset, got %f", remaining)
	}
	
	limiter.Reset()
	
	remaining = limiter.RemainingTokens()
	if remaining < 2.99 || remaining > 3.01 {
		t.Errorf("Expected ~3 remaining tokens after reset, got %f", remaining)
	}
}

func TestGetClientIP(t *testing.T) {
	tests := []struct {
		name       string
		headers    map[string]string
		remoteAddr string
		expected   string
	}{
		{
			name:       "X-Forwarded-For single IP",
			headers:    map[string]string{"X-Forwarded-For": "192.168.1.1"},
			remoteAddr: "10.0.0.1:12345",
			expected:   "192.168.1.1",
		},
		{
			name:       "X-Forwarded-For multiple IPs",
			headers:    map[string]string{"X-Forwarded-For": "192.168.1.1, 10.0.0.1, 172.16.0.1"},
			remoteAddr: "10.0.0.1:12345",
			expected:   "192.168.1.1",
		},
		{
			name:       "X-Real-IP",
			headers:    map[string]string{"X-Real-IP": "203.0.113.1"},
			remoteAddr: "10.0.0.1:12345",
			expected:   "203.0.113.1",
		},
		{
			name:       "RemoteAddr fallback",
			headers:    map[string]string{},
			remoteAddr: "198.51.100.1:54321",
			expected:   "198.51.100.1",
		},
		{
			name:       "RemoteAddr without port",
			headers:    map[string]string{},
			remoteAddr: "198.51.100.1",
			expected:   "198.51.100.1",
		},
	}
	
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/", nil)
			for k, v := range tt.headers {
				req.Header.Set(k, v)
			}
			req.RemoteAddr = tt.remoteAddr
			
			ip := getClientIP(req)
			if ip != tt.expected {
				t.Errorf("Expected IP %s, got %s", tt.expected, ip)
			}
		})
	}
}

func TestShouldSkip(t *testing.T) {
	config := Config{
		Limit:      5,
		Window:     time.Minute,
		SkipPaths:  []string{"/health", "/metrics"},
		TrustedIPs: []string{"127.0.0.1", "192.168.1.100"},
	}
	
	limiter := NewWithConfig(config)
	
	// Test skip paths
	req := httptest.NewRequest("GET", "/health", nil)
	if !limiter.shouldSkip(req) {
		t.Error("Expected /health to be skipped")
	}
	
	req = httptest.NewRequest("GET", "/api/users", nil)
	if limiter.shouldSkip(req) {
		t.Error("Expected /api/users to not be skipped")
	}
	
	// Test trusted IPs
	req = httptest.NewRequest("GET", "/api/data", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	if !limiter.shouldSkip(req) {
		t.Error("Expected request from 127.0.0.1 to be skipped")
	}
	
	req.RemoteAddr = "203.0.113.1:12345"
	if limiter.shouldSkip(req) {
		t.Error("Expected request from 203.0.113.1 to not be skipped")
	}
}

func TestWrapMiddleware(t *testing.T) {
	limiter := New(2, time.Minute)
	
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("OK"))
	})
	
	middleware := limiter.Wrap(handler)
	
	// First request should succeed
	req := httptest.NewRequest("GET", "/api/test", nil)
	w := httptest.NewRecorder()
	middleware.ServeHTTP(w, req)
	
	if w.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", w.Code)
	}
	
	if w.Header().Get("X-RateLimit-Remaining") == "" {
		t.Error("Expected X-RateLimit-Remaining header")
	}
	
	if w.Header().Get("X-RateLimit-Limit") != "2" {
		t.Errorf("Expected X-RateLimit-Limit to be 2, got %s", w.Header().Get("X-RateLimit-Limit"))
	}
	
	// Second request should succeed
	req = httptest.NewRequest("GET", "/api/test", nil)
	w = httptest.NewRecorder()
	middleware.ServeHTTP(w, req)
	
	if w.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", w.Code)
	}
	
	// Third request should be rate limited
	req = httptest.NewRequest("GET", "/api/test", nil)
	w = httptest.NewRecorder()
	middleware.ServeHTTP(w, req)
	
	if w.Code != http.StatusTooManyRequests {
		t.Errorf("Expected status 429, got %d", w.Code)
	}
	
	if w.Header().Get("Retry-After") != "60" {
		t.Errorf("Expected Retry-After to be 60, got %s", w.Header().Get("Retry-After"))
	}
	
	if w.Header().Get("X-RateLimit-Remaining") != "0" {
		t.Errorf("Expected X-RateLimit-Remaining to be 0, got %s", w.Header().Get("X-RateLimit-Remaining"))
	}
}

func TestWrapMiddlewareSkipPaths(t *testing.T) {
	config := Config{
		Limit:     1,
		Window:    time.Minute,
		SkipPaths: []string{"/health"},
	}
	limiter := NewWithConfig(config)
	
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	
	middleware := limiter.Wrap(handler)
	
	// Consume the single token with a regular request
	req := httptest.NewRequest("GET", "/api/test", nil)
	w := httptest.NewRecorder()
	middleware.ServeHTTP(w, req)
	
	if w.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", w.Code)
	}
	
	// Health check should still work (skipped)
	req = httptest.NewRequest("GET", "/health", nil)
	w = httptest.NewRecorder()
	middleware.ServeHTTP(w, req)
	
	if w.Code != http.StatusOK {
		t.Errorf("Expected status 200 for health check, got %d", w.Code)
	}
	
	// Another regular request should be blocked
	req = httptest.NewRequest("GET", "/api/another", nil)
	w = httptest.NewRecorder()
	middleware.ServeHTTP(w, req)
	
	if w.Code != http.StatusTooManyRequests {
		t.Errorf("Expected status 429, got %d", w.Code)
	}
}

func TestCallbacks(t *testing.T) {
	limiter := New(1, time.Minute)
	
	var onAllowCalled bool
	var onLimitReachedCalled bool
	var remainingTokensFromCallback float64
	
	limiter.OnAllow = func(r *http.Request, remaining float64) {
		onAllowCalled = true
		remainingTokensFromCallback = remaining
	}
	
	limiter.OnLimitReached = func(w http.ResponseWriter, r *http.Request) {
		onLimitReachedCalled = true
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte("Custom limit message"))
	}
	
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	
	middleware := limiter.Wrap(handler)
	
	// First request should trigger OnAllow
	req := httptest.NewRequest("GET", "/test", nil)
	w := httptest.NewRecorder()
	middleware.ServeHTTP(w, req)
	
	if !onAllowCalled {
		t.Error("Expected OnAllow callback to be called")
	}
	
	if remainingTokensFromCallback != 0 {
		t.Errorf("Expected 0 remaining tokens in callback, got %f", remainingTokensFromCallback)
	}
	
	// Second request should trigger OnLimitReached
	req = httptest.NewRequest("GET", "/test", nil)
	w = httptest.NewRecorder()
	middleware.ServeHTTP(w, req)
	
	if !onLimitReachedCalled {
		t.Error("Expected OnLimitReached callback to be called")
	}
	
	if !strings.Contains(w.Body.String(), "Custom limit message") {
		t.Error("Expected custom limit message in response body")
	}
}

func TestStats(t *testing.T) {
	limiter := New(2, time.Minute)
	
	// Initial stats
	total, allowed, blocked := limiter.GetStats()
	if total != 0 || allowed != 0 || blocked != 0 {
		t.Errorf("Expected initial stats to be 0,0,0 got %d,%d,%d", total, allowed, blocked)
	}
	
	// Allow some requests
	limiter.Allow()
	limiter.Allow()
	
	total, allowed, blocked = limiter.GetStats()
	if total != 2 || allowed != 2 || blocked != 0 {
		t.Errorf("Expected stats to be 2,2,0 got %d,%d,%d", total, allowed, blocked)
	}
	
	// Block a request
	limiter.Allow()
	
	total, allowed, blocked = limiter.GetStats()
	if total != 3 || allowed != 2 || blocked != 1 {
		t.Errorf("Expected stats to be 3,2,1 got %d,%d,%d", total, allowed, blocked)
	}
}

func TestSetSkipPaths(t *testing.T) {
	limiter := New(5, time.Minute)
	
	limiter.SetSkipPaths([]string{"/api/health", "/ping"})
	
	req := httptest.NewRequest("GET", "/api/health", nil)
	if !limiter.shouldSkip(req) {
		t.Error("Expected /api/health to be skipped after SetSkipPaths")
	}
	
	req = httptest.NewRequest("GET", "/ping", nil)
	if !limiter.shouldSkip(req) {
		t.Error("Expected /ping to be skipped after SetSkipPaths")
	}
	
	req = httptest.NewRequest("GET", "/api/users", nil)
	if limiter.shouldSkip(req) {
		t.Error("Expected /api/users to not be skipped")
	}
}

func TestSetTrustedIPs(t *testing.T) {
	limiter := New(5, time.Minute)
	
	limiter.SetTrustedIPs([]string{"10.0.0.1", "192.168.1.100"})
	
	req := httptest.NewRequest("GET", "/api/test", nil)
	req.RemoteAddr = "10.0.0.1:12345"
	if !limiter.shouldSkip(req) {
		t.Error("Expected 10.0.0.1 to be skipped after SetTrustedIPs")
	}
	
	req.RemoteAddr = "203.0.113.1:12345"
	if limiter.shouldSkip(req) {
		t.Error("Expected 203.0.113.1 to not be skipped")
	}
}

func TestWrapFunc(t *testing.T) {
	limiter := New(1, time.Minute)
	
	handlerFunc := func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("OK"))
	}
	
	wrappedFunc := limiter.WrapFunc(handlerFunc)
	
	// First request should succeed
	req := httptest.NewRequest("GET", "/test", nil)
	w := httptest.NewRecorder()
	wrappedFunc(w, req)
	
	if w.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", w.Code)
	}
	
	// Second request should be rate limited
	req = httptest.NewRequest("GET", "/test", nil)
	w = httptest.NewRecorder()
	wrappedFunc(w, req)
	
	if w.Code != http.StatusTooManyRequests {
		t.Errorf("Expected status 429, got %d", w.Code)
	}
}

func TestConcurrency(t *testing.T) {
	limiter := New(100, time.Second)
	
	const numGoroutines = 50
	const requestsPerGoroutine = 10
	
	results := make(chan bool, numGoroutines*requestsPerGoroutine)
	
	for i := 0; i < numGoroutines; i++ {
		go func() {
			for j := 0; j < requestsPerGoroutine; j++ {
				results <- limiter.Allow()
			}
		}()
	}
	
	allowed := 0
	blocked := 0
	
	for i := 0; i < numGoroutines*requestsPerGoroutine; i++ {
		if <-results {
			allowed++
		} else {
			blocked++
		}
	}
	
	if allowed != 100 {
		t.Errorf("Expected 100 allowed requests, got %d", allowed)
	}
	
	if blocked != 400 {
		t.Errorf("Expected 400 blocked requests, got %d", blocked)
	}
	
	// Check stats are consistent
	total, statsAllowed, statsBlocked := limiter.GetStats()
	if total != 500 || statsAllowed != int64(allowed) || statsBlocked != int64(blocked) {
		t.Errorf("Stats inconsistent: expected 500,%d,%d got %d,%d,%d", 
			allowed, blocked, total, statsAllowed, statsBlocked)
	}
}

// Benchmark tests
func BenchmarkAllow(b *testing.B) {
	limiter := New(1000000, time.Second)
	
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		limiter.Allow()
	}
}

func BenchmarkWrapMiddleware(b *testing.B) {
	limiter := New(1000000, time.Second)
	
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	
	middleware := limiter.Wrap(handler)
	
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest("GET", "/test", nil)
		w := httptest.NewRecorder()
		middleware.ServeHTTP(w, req)
	}
}