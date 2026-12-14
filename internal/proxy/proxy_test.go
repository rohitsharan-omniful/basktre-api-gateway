package proxy

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestAttachGatewayAuthentication(t *testing.T) {
	t.Setenv(gatewaySecretEnv, "shared-secret")
	request, err := http.NewRequest(http.MethodGet, "http://router.test", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set(gatewaySecretHeader, "client-controlled-value")

	if err := attachGatewayAuthentication(request); err != nil {
		t.Fatalf("attachGatewayAuthentication returned error: %v", err)
	}
	if got := request.Header.Get(gatewaySecretHeader); got != "shared-secret" {
		t.Fatalf("gateway secret = %q, want shared-secret", got)
	}
}

func TestGoogleLoginHandlerForwardsOnlyVerifiedIdentity(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv(gatewaySecretEnv, "shared-secret")

	downstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get(gatewaySecretHeader); got != "shared-secret" {
			t.Errorf("gateway secret = %q, want shared-secret", got)
		}
		if got := r.Header.Get("X-User-Email"); got != "verified@example.com" {
			t.Errorf("forwarded email = %q, want verified@example.com", got)
		}
		if got := r.Header.Get("X-User-Sub"); got != "verified-google-subject" {
			t.Errorf("forwarded subject = %q, want verified-google-subject", got)
		}
		if got := r.Header.Get("Authorization"); got != "" {
			t.Errorf("authorization header leaked downstream: %q", got)
		}
		w.Header().Set("Access-Control-Allow-Origin", "https://downstream.invalid")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer downstream.Close()
	t.Setenv("DOWNSTREAM_BASE_URL", downstream.URL)

	engine := gin.New()
	forwarder := NewForwarder()
	engine.POST("/api/v1/auth/google-login", func(c *gin.Context) {
		c.Set("forward_user_email", "verified@example.com")
		c.Set("forward_user_sub", "verified-google-subject")
		c.Set("forward_user_name", "Verified User")
		c.Next()
	}, forwarder.GatewayAuthHandler())

	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/google-login", nil)
	request.Header.Set("Authorization", "Bearer google-id-token")
	request.Header.Set(gatewaySecretHeader, "client-spoofed-secret")
	request.Header.Set("X-User-Email", "attacker@example.com")
	request.Header.Set("X-User-Sub", "attacker-subject")
	response := httptest.NewRecorder()
	engine.ServeHTTP(response, request)

	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d; body=%s", response.Code, http.StatusNoContent, response.Body.String())
	}
	if got := response.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("downstream CORS header leaked through gateway: %q", got)
	}
}

func TestAttachGatewayAuthenticationRequiresConfiguration(t *testing.T) {
	t.Setenv(gatewaySecretEnv, "")
	request, err := http.NewRequest(http.MethodGet, "http://router.test", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := attachGatewayAuthentication(request); err == nil {
		t.Fatal("expected missing gateway secret error")
	}
}

func TestSelectGatewaySecret(t *testing.T) {
	if got := selectGatewaySecret("environment-secret", "yaml-secret"); got != "environment-secret" {
		t.Fatalf("environment secret did not take precedence: %q", got)
	}
	if got := selectGatewaySecret("", " yaml-secret "); got != "yaml-secret" {
		t.Fatalf("YAML secret was not selected: %q", got)
	}
}

func TestGatewayAuthHandlerAndHeaderStripping(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv(gatewaySecretEnv, "shared-secret")

	downstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/dashboard/workspace/42/usage":
			if got := r.Header.Get(gatewaySecretHeader); got != "shared-secret" {
				t.Errorf("gateway secret = %q, want shared-secret", got)
			}
			if got := r.Header.Get("X-User-Sub"); got != "verified-sub" {
				t.Errorf("forwarded sub = %q, want verified-sub", got)
			}
			if got := r.Header.Get("X-User-Email"); got != "verified@example.com" {
				t.Errorf("forwarded email = %q, want verified@example.com", got)
			}
			if got := r.Header.Get("X-User-Name"); got != "" {
				t.Errorf("spoofed name leaked downstream: %q", got)
			}
		case "/api/v1/providers":
			if got := r.Header.Get(gatewaySecretHeader); got != "" {
				t.Errorf("spoofed gateway secret leaked on unauthenticated route: %q", got)
			}
			if got := r.Header.Get("X-User-Sub"); got != "" {
				t.Errorf("spoofed user sub leaked on unauthenticated route: %q", got)
			}
			if got := r.Header.Get("X-User-Email"); got != "" {
				t.Errorf("spoofed user email leaked on unauthenticated route: %q", got)
			}
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer downstream.Close()
	t.Setenv("DOWNSTREAM_BASE_URL", downstream.URL)

	engine := gin.New()
	forwarder := NewForwarder()
	engine.GET("/api/v1/dashboard/workspace/:id/usage", func(c *gin.Context) {
		c.Set("forward_user_email", "verified@example.com")
		c.Set("forward_user_sub", "verified-sub")
		c.Next()
	}, forwarder.GatewayAuthHandler())
	engine.GET("/api/v1/providers", forwarder.Handler())

	authReq := httptest.NewRequest(http.MethodGet, "/api/v1/dashboard/workspace/42/usage", nil)
	authReq.Header.Set("Authorization", "Bearer google-id-token")
	authReq.Header.Set(gatewaySecretHeader, "spoofed-secret")
	authReq.Header.Set("X-User-Sub", "spoofed-sub")
	authReq.Header.Set("X-User-Email", "spoofed@example.com")
	authReq.Header.Set("X-User-Name", "Spoofed Name")
	authResp := httptest.NewRecorder()
	engine.ServeHTTP(authResp, authReq)
	if authResp.Code != http.StatusNoContent {
		t.Fatalf("authenticated route status = %d, want %d", authResp.Code, http.StatusNoContent)
	}

	publicReq := httptest.NewRequest(http.MethodGet, "/api/v1/providers", nil)
	publicReq.Header.Set(gatewaySecretHeader, "spoofed-secret")
	publicReq.Header.Set("X-User-Sub", "spoofed-sub")
	publicReq.Header.Set("X-User-Email", "spoofed@example.com")
	publicResp := httptest.NewRecorder()
	engine.ServeHTTP(publicResp, publicReq)
	if publicResp.Code != http.StatusNoContent {
		t.Fatalf("public route status = %d, want %d", publicResp.Code, http.StatusNoContent)
	}
}

func TestProxyFlushesSSEChunksForHandlerAndCompatibilityHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, tc := range []struct {
		name  string
		path  string
		setup func(*gin.Engine, *Forwarder)
	}{
		{
			name: "Handler",
			path: "/api/v1/models/stream",
			setup: func(engine *gin.Engine, fwd *Forwarder) {
				engine.POST("/api/v1/models/stream", fwd.Handler())
			},
		},
		{
			name: "CompatibilityHandler",
			path: "/v1/chat/completions",
			setup: func(engine *gin.Engine, fwd *Forwarder) {
				engine.POST("/v1/chat/completions", fwd.CompatibilityHandler())
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chunk1Ack := make(chan struct{})
			downstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				flusher, ok := w.(http.Flusher)
				if !ok {
					t.Fatal("downstream ResponseWriter does not implement http.Flusher")
				}
				w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("data: first\n\n"))
				flusher.Flush()

				select {
				case <-chunk1Ack:
				case <-time.After(3 * time.Second):
					t.Error("timed out waiting for client to receive first SSE chunk before second chunk")
					return
				}

				_, _ = w.Write([]byte("data: second\n\n"))
				flusher.Flush()
			}))
			defer downstream.Close()
			t.Setenv("DOWNSTREAM_BASE_URL", downstream.URL)

			engine := gin.New()
			tc.setup(engine, NewForwarder())
			gateway := httptest.NewServer(engine)
			defer gateway.Close()

			resp, err := http.Post(gateway.URL+tc.path, "application/json", strings.NewReader(`{}`))
			if err != nil {
				t.Fatalf("POST %s failed: %v", tc.path, err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
			}
			if got := resp.Header.Get("Content-Type"); !strings.Contains(got, "text/event-stream") {
				t.Fatalf("Content-Type = %q, want text/event-stream", got)
			}

			reader := bufio.NewReader(resp.Body)
			line1, err := reader.ReadString('\n')
			if err != nil {
				t.Fatalf("failed reading first SSE line: %v", err)
			}
			if line1 != "data: first\n" {
				t.Fatalf("first line = %q, want %q", line1, "data: first\n")
			}
			if _, err := reader.ReadString('\n'); err != nil {
				t.Fatalf("failed reading blank separator after first event: %v", err)
			}
			close(chunk1Ack)

			line2, err := reader.ReadString('\n')
			if err != nil {
				t.Fatalf("failed reading second SSE line: %v", err)
			}
			if line2 != "data: second\n" {
				t.Fatalf("second line = %q, want %q", line2, "data: second\n")
			}
		})
	}
}

func TestNewForwarderRaisesIdleConnections(t *testing.T) {
	fwd := NewForwarder()
	tr, ok := fwd.client.Transport.(*http.Transport)
	if !ok || tr == nil {
		t.Fatalf("expected *http.Transport on forwarder client, got %T", fwd.client.Transport)
	}
	if tr.MaxIdleConnsPerHost <= http.DefaultMaxIdleConnsPerHost {
		t.Fatalf("MaxIdleConnsPerHost = %d, want > default (%d)", tr.MaxIdleConnsPerHost, http.DefaultMaxIdleConnsPerHost)
	}
	if tr.MaxIdleConns < tr.MaxIdleConnsPerHost {
		t.Fatalf("MaxIdleConns = %d < MaxIdleConnsPerHost = %d", tr.MaxIdleConns, tr.MaxIdleConnsPerHost)
	}
	if tr.IdleConnTimeout <= 0 {
		t.Fatalf("IdleConnTimeout = %v, want > 0", tr.IdleConnTimeout)
	}
}
