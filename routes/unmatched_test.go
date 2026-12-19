package routes

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/basktre/api-gateway/pkg/requestid"
	"github.com/gin-gonic/gin"
)

// Unknown paths and wrong methods answer in the error shape of their API.
func TestUnmatchedRequestsReturnJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	if err := Initialize(engine); err != nil {
		t.Fatal(err)
	}

	const openAI, anthropic, native = "openai", "anthropic", "native"
	for _, tc := range []struct {
		method, path string
		status       int
		allow, shape string
	}{
		{http.MethodGet, "/v1/unknown", 404, "", openAI},
		{http.MethodPost, "/v1/embeddings", 404, "", openAI},
		{http.MethodPatch, "/v1/unknown", 404, "", openAI},
		{http.MethodPost, "/v1/messages/unknown", 404, "", anthropic},
		{http.MethodGet, "/unknown", 404, "", native},
		{http.MethodGet, "/v10/models", 404, "", native},
		{http.MethodGet, "/api/v1/unknown", 404, "", native},
		{http.MethodGet, "/v1/chat/completions", 405, "POST", openAI},
		{http.MethodPatch, "/v1/chat/completions", 405, "POST", openAI},
		{http.MethodOptions, "/v1/chat/completions", 405, "POST", openAI},
		{http.MethodPost, "/v1/models", 405, "GET", openAI},
		{http.MethodGet, "/v1/messages", 405, "POST", anthropic},
		{http.MethodPut, "/api/v1/models/stream", 405, "POST", native},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			req.Header.Set(requestid.HeaderXRequestID, "req-1")
			resp := httptest.NewRecorder()
			engine.ServeHTTP(resp, req)

			if resp.Code != tc.status || resp.Header().Get("Allow") != tc.allow {
				t.Fatalf("status %d, Allow %q, want %d, %q", resp.Code, resp.Header().Get("Allow"), tc.status, tc.allow)
			}
			if got := resp.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
				t.Fatalf("Content-Type = %q", got)
			}
			if got := resp.Header().Get(requestid.HeaderXRequestID); got != "req-1" {
				t.Fatalf("X-Request-ID = %q", got)
			}
			var body struct {
				Type    string `json:"type"`
				Success *bool  `json:"success"`
				Error   struct {
					Type    string `json:"type"`
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
				RequestID string `json:"request_id"`
			}
			if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
				t.Fatalf("body %q: %v", resp.Body, err)
			}
			wantCode, wantType := "NOT_FOUND", "not_found_error"
			if tc.status == 405 {
				wantCode, wantType = "METHOD_NOT_ALLOWED", "invalid_request_error"
			}
			ok := body.Error.Message != ""
			switch tc.shape {
			case openAI:
				ok = ok && body.Type == "" && body.Success == nil && body.Error.Type == wantType && body.Error.Code == wantCode
			case anthropic:
				ok = ok && body.Type == "error" && body.Error.Type == wantType && body.RequestID == "req-1" &&
					resp.Header().Get("request-id") == "req-1"
			case native:
				ok = ok && body.Success != nil && !*body.Success && body.Error.Code == wantCode && body.RequestID == "req-1"
			}
			if !ok {
				t.Fatalf("not the %s shape: %s", tc.shape, resp.Body)
			}
		})
	}
}
