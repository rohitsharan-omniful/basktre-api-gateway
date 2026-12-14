package middlewares

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func rateLimitTestEngine(t *testing.T, cfg rateLimitConfig) (*gin.Engine, context.CancelFunc) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	mw, _ := newRateLimitHandler(ctx, cfg)
	engine := gin.New()
	engine.Use(RequestIDMiddleware())
	engine.Use(mw)
	engine.GET("/ping", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	return engine, cancel
}

func sendRateLimitReq(engine *gin.Engine, remoteAddr, realIP string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	req.RemoteAddr = remoteAddr
	if realIP != "" {
		req.Header.Set("X-Real-IP", realIP)
	}
	resp := httptest.NewRecorder()
	engine.ServeHTTP(resp, req)
	return resp
}

func TestRateLimitTwoClientsBehindProxyGetSeparateLimits(t *testing.T) {
	engine, _ := rateLimitTestEngine(t, rateLimitConfig{
		qps:            0.1,
		burst:          2,
		ttl:            5 * time.Second,
		trustedProxies: []string{"127.0.0.1", "::1"},
		clientIPHeader: "X-Real-IP",
	})

	// Client A uses its burst of 2 via nginx (127.0.0.1).
	for i := 0; i < 2; i++ {
		resp := sendRateLimitReq(engine, "127.0.0.1:50001", "198.51.100.10")
		if resp.Code != http.StatusOK {
			t.Fatalf("client A request %d: status = %d, want 200", i+1, resp.Code)
		}
	}

	// Client A's 3rd request is rate limited.
	respA := sendRateLimitReq(engine, "127.0.0.1:50002", "198.51.100.10")
	if respA.Code != http.StatusTooManyRequests {
		t.Fatalf("client A request 3: status = %d, want 429", respA.Code)
	}

	// Client B behind the same proxy still has its full burst.
	for i := 0; i < 2; i++ {
		respB := sendRateLimitReq(engine, "127.0.0.1:50003", "198.51.100.20")
		if respB.Code != http.StatusOK {
			t.Fatalf("client B request %d: status = %d, want 200", i+1, respB.Code)
		}
	}

	// Direct untrusted peer cannot spoof Client B's or a fresh IP via X-Real-IP.
	respDirect1 := sendRateLimitReq(engine, "203.0.113.77:443", "198.51.100.99")
	respDirect2 := sendRateLimitReq(engine, "203.0.113.77:443", "198.51.100.100")
	respDirect3 := sendRateLimitReq(engine, "203.0.113.77:443", "198.51.100.101")
	if respDirect1.Code != http.StatusOK || respDirect2.Code != http.StatusOK || respDirect3.Code != http.StatusTooManyRequests {
		t.Fatalf("spoofed header bypass check: statuses = %d, %d, %d; want 200, 200, 429",
			respDirect1.Code, respDirect2.Code, respDirect3.Code)
	}
}

func TestRateLimitExceededResponseFormat(t *testing.T) {
	engine, _ := rateLimitTestEngine(t, rateLimitConfig{
		qps:            1,
		burst:          1,
		ttl:            5 * time.Second,
		trustedProxies: []string{"127.0.0.1"},
		clientIPHeader: "X-Real-IP",
	})

	first := sendRateLimitReq(engine, "127.0.0.1:50000", "198.51.100.5")
	if first.Code != http.StatusOK {
		t.Fatalf("first status = %d, want 200", first.Code)
	}

	second := sendRateLimitReq(engine, "127.0.0.1:50000", "198.51.100.5")
	if second.Code != http.StatusTooManyRequests {
		t.Fatalf("second status = %d, want 429", second.Code)
	}
	if retryAfter := second.Header().Get("Retry-After"); retryAfter == "" {
		t.Fatal("missing Retry-After header on 429 response")
	} else if retryAfter != "1" {
		t.Fatalf("Retry-After = %q, want %q", retryAfter, "1")
	}

	var payload struct {
		Success bool `json:"success"`
		Error   struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		RequestID string `json:"request_id"`
	}
	if err := json.Unmarshal(second.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal 429 body %q: %v", second.Body.String(), err)
	}
	if payload.Success {
		t.Fatal("expected success=false")
	}
	if payload.Error.Code != "RATE_LIMIT_EXCEEDED" {
		t.Fatalf("error.code = %q, want RATE_LIMIT_EXCEEDED", payload.Error.Code)
	}
	if payload.Error.Message != "Too many requests from this IP address." {
		t.Fatalf("error.message = %q, want %q", payload.Error.Message, "Too many requests from this IP address.")
	}
	if payload.RequestID == "" {
		t.Fatal("expected non-empty request_id in 429 response")
	}
}

func TestRateLimitMissingRealIPWarnsAndFallsBack(t *testing.T) {
	var mu sync.Mutex
	var warnings []string
	origWarnf := rateLimitWarnf
	rateLimitWarnf = func(format string, args ...interface{}) {
		mu.Lock()
		defer mu.Unlock()
		warnings = append(warnings, fmt.Sprintf(format, args...))
	}
	t.Cleanup(func() { rateLimitWarnf = origWarnf })

	engine, _ := rateLimitTestEngine(t, rateLimitConfig{
		qps:            0.1,
		burst:          1,
		ttl:            5 * time.Second,
		trustedProxies: []string{"127.0.0.1", "::1"},
		clientIPHeader: "X-Real-IP",
	})

	// Trusted proxy without X-Real-IP: logs warning and falls back to existing limiter behavior.
	resp1 := sendRateLimitReq(engine, "127.0.0.1:50000", "")
	if resp1.Code != http.StatusOK {
		t.Fatalf("fallback request 1: status = %d, want 200", resp1.Code)
	}
	resp2 := sendRateLimitReq(engine, "127.0.0.1:50000", "")
	if resp2.Code != http.StatusTooManyRequests {
		t.Fatalf("fallback request 2: status = %d, want 429", resp2.Code)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(warnings) == 0 {
		t.Fatal("expected warning log when X-Real-IP is missing from trusted proxy")
	}
	if !strings.Contains(warnings[0], "X-Real-IP") {
		t.Fatalf("warning = %q, expected mention of X-Real-IP", warnings[0])
	}
}

func TestRateLimitEntryExpiration(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	const ttl = 60 * time.Millisecond
	mw, lmt := newRateLimitHandler(ctx, rateLimitConfig{
		qps:            0.1, // 10 seconds per token refill: only TTL expiry can restore allowance quickly
		burst:          1,
		ttl:            ttl,
		trustedProxies: []string{"127.0.0.1"},
		clientIPHeader: "X-Real-IP",
	})
	if got := lmt.GetTokenBucketExpirationTTL(); got != ttl {
		t.Fatalf("TokenBucketExpirationTTL = %v, want %v", got, ttl)
	}

	engine := gin.New()
	engine.Use(mw)
	engine.GET("/ping", func(c *gin.Context) { c.Status(http.StatusOK) })

	if resp := sendRateLimitReq(engine, "127.0.0.1:50000", "198.51.100.42"); resp.Code != http.StatusOK {
		t.Fatalf("initial request status = %d, want 200", resp.Code)
	}
	if resp := sendRateLimitReq(engine, "127.0.0.1:50000", "198.51.100.42"); resp.Code != http.StatusTooManyRequests {
		t.Fatalf("second request before expiry status = %d, want 429", resp.Code)
	}

	// Wait past TTL + cleanup tick (ttl/2 = 30ms) so the expired bucket is removed.
	time.Sleep(150 * time.Millisecond)

	if resp := sendRateLimitReq(engine, "127.0.0.1:50000", "198.51.100.42"); resp.Code != http.StatusOK {
		t.Fatalf("request after TTL expiry status = %d, want 200", resp.Code)
	}
}
