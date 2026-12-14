package routes

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/basktre/api-gateway/internal/proxy"
	"github.com/gin-gonic/gin"
)

func TestGoogleProtectedRoutesRequireBearerToken(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	PublicRoutes(engine)

	protectedRoutes := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v1/auth/google-login"},
		{http.MethodGet, "/api/v1/models/by-providers"},
		{http.MethodPost, "/api/v1/workspace"},
		{http.MethodGet, "/api/v1/workspace/user/1"},
		{http.MethodPut, "/api/v1/workspace/1"},
		{http.MethodDelete, "/api/v1/workspace/1"},
		{http.MethodPost, "/api/v1/workspace/1/api-key"},
		{http.MethodGet, "/api/v1/workspace/1/api-key"},
		{http.MethodPut, "/api/v1/workspace/1/api-key/2"},
		{http.MethodDelete, "/api/v1/workspace/1/api-key/2"},
		{http.MethodPut, "/api/v1/workspace/1/byok/credentials/openai"},
		{http.MethodGet, "/api/v1/workspace/1/byok/credentials"},
		{http.MethodDelete, "/api/v1/workspace/1/byok/credentials/openai"},
		{http.MethodPost, "/api/v1/workspace/1/byok/credentials/openai"},
		{http.MethodPut, "/api/v1/workspace/1/byok/credentials/openai/order"},
		{http.MethodDelete, "/api/v1/workspace/1/byok/credentials/openai/7"},
		{http.MethodGet, "/api/v1/workspace/1/models"},
		{http.MethodGet, "/api/v1/workspace/1/navigation"},
		{http.MethodGet, "/api/v1/workspace/1/fallbacks"},
		{http.MethodPut, "/api/v1/workspace/1/fallbacks/gpt-5"},
		{http.MethodDelete, "/api/v1/workspace/1/fallbacks/gpt-5"},
		{http.MethodGet, "/api/v1/wallet/1"},
		{http.MethodGet, "/api/v1/billing/1/fx-rate"},
		{http.MethodGet, "/api/v1/billing/1/topups/quote?amount_inr=1000"},
		{http.MethodPost, "/api/v1/billing/1/topups"},
		{http.MethodGet, "/api/v1/billing/1/topups/order_123"},
		{http.MethodGet, "/api/v1/dashboard/workspace/1/usage"},
		{http.MethodGet, "/api/v1/dashboard/workspace/1/usage/daily"},
		{http.MethodGet, "/api/v1/dashboard/workspace/1/usage/by-key"},
		{http.MethodGet, "/api/v1/dashboard/workspace/1/transactions"},
	}

	for _, rt := range protectedRoutes {
		t.Run(rt.method+" "+rt.path, func(t *testing.T) {
			req := httptest.NewRequest(rt.method, rt.path, nil)
			resp := httptest.NewRecorder()
			engine.ServeHTTP(resp, req)
			if resp.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want %d; body=%s", resp.Code, http.StatusUnauthorized, resp.Body.String())
			}
		})
	}
}

func TestAPIKeyProtectedRoutesRequireAPIKeyHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	PublicRoutes(engine)

	protectedRoutes := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v1/models/call"},
		{http.MethodPost, "/api/v1/models/stream"},
		{http.MethodGet, "/api/v1/models"},
		{http.MethodGet, "/api/v1/models/list"},
		{http.MethodPost, "/api/v1/models/tokens/estimate"},
		{http.MethodGet, "/api/v1/models/catalog"},
	}

	for _, rt := range protectedRoutes {
		t.Run(rt.method+" "+rt.path, func(t *testing.T) {
			req := httptest.NewRequest(rt.method, rt.path, nil)
			resp := httptest.NewRecorder()
			engine.ServeHTTP(resp, req)
			if resp.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want %d; body=%s", resp.Code, http.StatusUnauthorized, resp.Body.String())
			}
		})
	}
}

func TestModelsListRequiresAPIKeyAndRejectsBearerOnlyAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)
	downstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/models/list" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if got := r.Header.Get("api-key"); got != "bt-test-key" {
			t.Errorf("api-key = %q, want bt-test-key", got)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer downstream.Close()
	t.Setenv("DOWNSTREAM_BASE_URL", downstream.URL)

	engine := gin.New()
	PublicRoutes(engine)

	bearerReq := httptest.NewRequest(http.MethodGet, "/api/v1/models/list", nil)
	bearerReq.Header.Set("Authorization", "Bearer some-google-token")
	bearerResp := httptest.NewRecorder()
	engine.ServeHTTP(bearerResp, bearerReq)
	if bearerResp.Code != http.StatusUnauthorized {
		t.Fatalf("bearer-only status = %d, want %d; body=%s", bearerResp.Code, http.StatusUnauthorized, bearerResp.Body.String())
	}

	apiKeyReq := httptest.NewRequest(http.MethodGet, "/api/v1/models/list", nil)
	apiKeyReq.Header.Set("api-key", "bt-test-key")
	apiKeyResp := httptest.NewRecorder()
	engine.ServeHTTP(apiKeyResp, apiKeyReq)
	if apiKeyResp.Code != http.StatusOK {
		t.Fatalf("api-key status = %d, want %d; body=%s", apiKeyResp.Code, http.StatusOK, apiKeyResp.Body.String())
	}
}

func TestInternalRoutesAreNotExposed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	if err := Initialize(engine); err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	internalRoutes := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/internal/api/v1/providers"},
		{http.MethodPost, "/internal/api/v1/providers/register_api_key"},
		{http.MethodPost, "/internal/api/v1/gateway-restart"},
	}

	for _, rt := range internalRoutes {
		t.Run(rt.method+" "+rt.path, func(t *testing.T) {
			req := httptest.NewRequest(rt.method, rt.path, nil)
			resp := httptest.NewRecorder()
			engine.ServeHTTP(resp, req)
			if resp.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want %d; body=%s", resp.Code, http.StatusNotFound, resp.Body.String())
			}
		})
	}
}

func TestCashfreeWebhookForwardsRawBodyAndHeadersWithoutGoogleAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("GATEWAY_INTERNAL_SECRET", "shared-secret")

	// Odd spacing, "170.00" and a trailing newline make any JSON re-encoding visible.
	const body = `{"data": {"order": {"order_id": "bt_ord_1", "order_amount": 170.00}},  "type":"PAYMENT_SUCCESS_WEBHOOK"}` + "\n"
	webhookHeaders := map[string]string{
		"x-webhook-signature": "c2lnbmF0dXJlPT0=",
		"x-webhook-timestamp": "1765180800000",
		"x-webhook-version":   "2025-01-01",
		"x-idempotency-key":   "idem-abc-123",
	}

	var called bool
	downstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/webhooks/cashfree" {
			t.Errorf("upstream got %s %s, want POST /api/v1/webhooks/cashfree", r.Method, r.URL.Path)
		}
		got, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read upstream body: %v", err)
		}
		if string(got) != body {
			t.Errorf("upstream body = %q, want exactly %q", got, body)
		}
		for name, want := range webhookHeaders {
			if v := r.Header.Get(name); v != want {
				t.Errorf("upstream header %s = %q, want %q", name, v, want)
			}
		}
		for _, name := range []string{"X-Basktre-Gateway-Secret", "X-User-Sub", "X-User-Email"} {
			if v := r.Header.Get(name); v != "" {
				t.Errorf("identity header %s must not reach the webhook upstream, got %q", name, v)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid signature"}`))
	}))
	defer downstream.Close()
	t.Setenv("DOWNSTREAM_BASE_URL", downstream.URL)

	// Full Initialize so every global middleware (CORS, method restriction,
	// rate limit, request logger, error reporter) is in the path.
	engine := gin.New()
	if err := Initialize(engine); err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/cashfree", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for name, value := range webhookHeaders {
		req.Header.Set(name, value)
	}
	// Spoofed identity must be stripped on this unauthenticated route.
	req.Header.Set("X-Basktre-Gateway-Secret", "spoofed")
	req.Header.Set("X-User-Sub", "spoofed-sub")
	resp := httptest.NewRecorder()
	engine.ServeHTTP(resp, req)

	if !called {
		t.Fatalf("upstream was not called; status=%d body=%s", resp.Code, resp.Body.String())
	}
	if resp.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want upstream status %d", resp.Code, http.StatusUnauthorized)
	}
	if got := resp.Body.String(); got != `{"error":"invalid signature"}` {
		t.Fatalf("body = %q, want upstream body unchanged", got)
	}
}

func TestBillingQuoteForwardsQueryString(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("GATEWAY_INTERNAL_SECRET", "shared-secret")

	downstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/billing/7/topups/quote" || r.URL.RawQuery != "amount_inr=1000" {
			t.Errorf("upstream got %s?%s, want /api/v1/billing/7/topups/quote?amount_inr=1000", r.URL.Path, r.URL.RawQuery)
		}
		if got := r.Header.Get("X-User-Sub"); got != "verified-sub" {
			t.Errorf("X-User-Sub = %q, want verified-sub", got)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer downstream.Close()
	t.Setenv("DOWNSTREAM_BASE_URL", downstream.URL)

	// Stand in for GoogleAuthMiddleware (which needs a real Google token) with
	// the same context keys, then use the same forwarder the route uses.
	engine := gin.New()
	fwd := proxy.NewForwarder()
	engine.GET("/api/v1/billing/:workspace_id/topups/quote", func(c *gin.Context) {
		c.Set("forward_user_sub", "verified-sub")
		c.Next()
	}, fwd.GatewayAuthHandler())

	req := httptest.NewRequest(http.MethodGet, "/api/v1/billing/7/topups/quote?amount_inr=1000", nil)
	resp := httptest.NewRecorder()
	engine.ServeHTTP(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", resp.Code, http.StatusOK, resp.Body.String())
	}
}

// With the allowlist on, only Cashfree's IPs (as nginx reports them) reach
// the router; anyone else gets 403 at the gateway.
func TestCashfreeWebhookIPAllowlist(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("SERVER_SECURITY_WEBHOOKS_CASHFREE_IP_ALLOWLIST_ENABLED", "true")
	t.Setenv("CASHFREE_WEBHOOK_ALLOWED_IPS", "52.66.101.190,3.109.102.144")

	calls := 0
	downstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusOK)
	}))
	defer downstream.Close()
	t.Setenv("DOWNSTREAM_BASE_URL", downstream.URL)

	engine := gin.New()
	PublicRoutes(engine)

	send := func(remoteAddr, realIP string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/cashfree", strings.NewReader(`{}`))
		req.RemoteAddr = remoteAddr
		if realIP != "" {
			req.Header.Set("X-Real-IP", realIP)
		}
		resp := httptest.NewRecorder()
		engine.ServeHTTP(resp, req)
		return resp.Code
	}
	if code := send("127.0.0.1:40000", "3.109.102.144"); code != http.StatusOK || calls != 1 {
		t.Fatalf("Cashfree IP via nginx: status %d, calls %d", code, calls)
	}
	if code := send("127.0.0.1:40000", "203.0.113.9"); code != http.StatusForbidden || calls != 1 {
		t.Fatalf("other IP via nginx: status %d, calls %d", code, calls)
	}
	if code := send("203.0.113.9:40000", "52.66.101.190"); code != http.StatusForbidden || calls != 1 {
		t.Fatalf("spoofed X-Real-IP from a direct caller: status %d, calls %d", code, calls)
	}
}
