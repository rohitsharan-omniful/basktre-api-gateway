package routes

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/basktre/api-gateway/pkg/requestid"
	"github.com/gin-gonic/gin"
)

// The router echoes the request id, and the client must still see one value:
// the one the router got.
func TestClientGetsOneRequestID(t *testing.T) {
	var atRouter string
	url := limitedGateway(t, "false", func(w http.ResponseWriter, r *http.Request) {
		atRouter = r.Header.Get(requestid.HeaderXRequestID)
		w.Header().Set(requestid.HeaderXRequestID, atRouter)
		w.Header().Set("request-id", atRouter)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {}\n\n")
	})
	for _, path := range []string{"/v1/messages", "/v1/chat/completions", "/api/v1/models/stream"} {
		for _, sent := range []string{"", "client-1", "not safe"} {
			req, err := http.NewRequest(http.MethodPost, url+path, strings.NewReader(`{}`))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("api-key", "bt-test")
			if sent != "" {
				req.Header.Set(requestid.HeaderXRequestID, sent)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil || string(body) != "data: {}\n\n" {
				t.Fatalf("%s: body %q, err %v", path, body, err)
			}
			if atRouter == "" || (sent == "client-1") != (atRouter == sent) {
				t.Errorf("%s: sent %q, router got %q", path, sent, atRouter)
			}
			for header, want := range map[string]string{
				requestid.HeaderXRequestID: atRouter,
				"request-id":               atRouter,
				"X-Content-Type-Options":   "nosniff",
			} {
				if got := resp.Header.Values(header); len(got) != 1 || got[0] != want {
					t.Errorf("%s: %s = %q, want only %q", path, header, got, want)
				}
			}
		}
	}
}

// Preflights match no route, so they pass through the 405 path.
func TestPreflightStillWorksThroughTheFullChain(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("CORS_ALLOWED_ORIGINS", "https://app.example.com")
	engine := gin.New()
	if err := Initialize(engine); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodOptions, "/v1/chat/completions", nil)
	req.Header.Set("Origin", "https://app.example.com")
	req.Header.Set("Access-Control-Request-Method", http.MethodPost)
	resp := httptest.NewRecorder()
	engine.ServeHTTP(resp, req)
	if resp.Code != http.StatusNoContent || resp.Body.Len() != 0 ||
		resp.Header().Get("Access-Control-Allow-Origin") != "https://app.example.com" ||
		resp.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("status %d, headers %v, body %q", resp.Code, resp.Header(), resp.Body)
	}
}
