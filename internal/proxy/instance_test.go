package proxy

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestForwardedRequestsCarryGatewayInstance(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv(gatewaySecretEnv, "shared-secret")

	var got []string
	downstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Values("X-Basktre-Gateway-Instance")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer downstream.Close()
	t.Setenv("DOWNSTREAM_BASE_URL", downstream.URL)

	engine := gin.New()
	forwarder := NewForwarder()
	engine.POST("/native", forwarder.Handler())
	engine.POST("/gateway-auth", forwarder.GatewayAuthHandler())
	engine.POST("/compatibility", forwarder.CompatibilityHandler())

	var first string
	for _, path := range []string{"/native", "/gateway-auth", "/compatibility"} {
		t.Run(path, func(t *testing.T) {
			got = nil
			req := httptest.NewRequest(http.MethodPost, path, nil)
			req.Header.Add("X-Basktre-Gateway-Instance", "client-value")
			req.Header.Add("x-basktre-gateway-instance", "another-client-value")
			resp := httptest.NewRecorder()
			engine.ServeHTTP(resp, req)

			if resp.Code != http.StatusNoContent {
				t.Fatalf("status = %d, want %d", resp.Code, http.StatusNoContent)
			}
			if len(got) != 1 || got[0] == "" || got[0] == "client-value" || got[0] == "another-client-value" {
				t.Fatalf("instance header = %q, want one value set by the gateway", got)
			}
			if first == "" {
				first = got[0]
			}
			if got[0] != first {
				t.Fatalf("instance header = %q, want the same value %q on every route", got[0], first)
			}
		})
	}
}
