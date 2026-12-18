package routes

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/basktre/api-gateway/internal/middlewares"
	"github.com/gin-gonic/gin"
)

// Every registered route must be either excluded from payload logging or
// listed here as safe to log with log.payloads on. A new route fails this test
// until someone decides.
func TestPayloadLoggingIsClassifiedForEveryRoute(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	if err := Initialize(engine); err != nil {
		t.Fatal(err)
	}

	loggable := map[string]bool{
		"/health":                                            true,
		"/ping":                                              true,
		"/api/v1/models":                                     true,
		"/api/v1/models/call":                                true,
		"/api/v1/models/stream":                              true,
		"/api/v1/models/list":                                true,
		"/api/v1/models/tokens/estimate":                     true,
		"/api/v1/models/catalog":                             true,
		"/api/v1/models/by-providers":                        true,
		"/api/v1/providers":                                  true,
		"/api/v1/workspace":                                  true,
		"/api/v1/workspace/:id":                              true,
		"/api/v1/workspace/user/:user_id":                    true,
		"/api/v1/workspace/:id/models":                       true,
		"/api/v1/workspace/:id/navigation":                   true,
		"/api/v1/workspace/:id/fallbacks":                    true,
		"/api/v1/wallet/:workspace_id":                       true,
		"/api/v1/waitlist":                                   true,
		"/v1/chat/completions":                               true,
		"/v1/models":                                         true,
		"/v1/models/:id":                                     true,
		"/v1/messages":                                       true,
		"/v1/messages/count_tokens":                          true,
		"/v1/responses":                                      true,
		"/api/v1/dashboard/workspace/:id/usage":              true,
		"/api/v1/dashboard/workspace/:id/usage/daily":        true,
		"/api/v1/dashboard/workspace/:id/usage/by-key":       true,
		"/api/v1/dashboard/workspace/:id/transactions":       true,
		"/api/v1/workspace/:id/fallbacks/:primary_model_tag": true,
	}
	for _, rt := range engine.Routes() {
		if got, want := middlewares.IsSensitiveRoute(rt.Path), !loggable[rt.Path]; got != want {
			t.Errorf("IsSensitiveRoute(%q) = %v, want %v", rt.Path, got, want)
		}
	}
}

// gin.Recovery dumps the request headers on an aborted connection and masks
// only Authorization.
func TestPanicDoesNotLogAPIKeys(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var out bytes.Buffer
	original := gin.DefaultErrorWriter
	gin.DefaultErrorWriter = &out
	t.Cleanup(func() { gin.DefaultErrorWriter = original })

	engine := gin.New()
	if err := Initialize(engine); err != nil {
		t.Fatal(err)
	}
	engine.GET("/panic", func(*gin.Context) { panic("boom") })
	engine.GET("/abort", func(*gin.Context) { panic(http.ErrAbortHandler) })

	for _, path := range []string{"/panic", "/abort"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("api-key", "bt-secret")
		resp := httptest.NewRecorder()
		engine.ServeHTTP(resp, req)
		if path == "/panic" && resp.Code != http.StatusInternalServerError {
			t.Errorf("status = %d, want 500", resp.Code)
		}
	}
	if strings.Contains(out.String(), "bt-secret") {
		t.Fatalf("api key logged: %s", out.String())
	}
}
