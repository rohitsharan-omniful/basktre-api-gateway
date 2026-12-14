package errors

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/basktre/api-gateway/pkg/requestid"
	"github.com/gin-gonic/gin"
)

func TestRespondErrorProtocolShapes(t *testing.T) {
	gin.SetMode(gin.TestMode)

	call := func(method, path string, appErr AppError) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		req := httptest.NewRequest(method, path, nil)
		req = req.WithContext(requestid.SetRequestID(req.Context(), "req-123"))
		c.Request = req
		RespondError(c, appErr)
		return w
	}

	for _, tc := range []struct {
		name   string
		method string
		path   string
	}{
		{"openai chat completions", http.MethodPost, "/v1/chat/completions"},
		{"openai models", http.MethodGet, "/v1/models"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := call(tc.method, tc.path, RateLimitExceeded())
			if resp.Code != http.StatusTooManyRequests {
				t.Fatalf("status = %d, want 429", resp.Code)
			}
			var body struct {
				Error struct {
					Type    string `json:"type"`
					Message string `json:"message"`
					Param   any    `json:"param"`
					Code    string `json:"code"`
				} `json:"error"`
			}
			if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
				t.Fatalf("unmarshal %q: %v", resp.Body.String(), err)
			}
			if body.Error.Type != "rate_limit_error" {
				t.Errorf("error.type = %q, want rate_limit_error", body.Error.Type)
			}
			if body.Error.Code != "RATE_LIMIT_EXCEEDED" {
				t.Errorf("error.code = %q, want RATE_LIMIT_EXCEEDED", body.Error.Code)
			}
			if body.Error.Message != "Too many requests from this IP address." {
				t.Errorf("error.message = %q", body.Error.Message)
			}
			if body.Error.Param != nil {
				t.Errorf("error.param = %v, want nil", body.Error.Param)
			}
		})
	}

	t.Run("anthropic messages", func(t *testing.T) {
		resp := call(http.MethodPost, "/v1/messages", RateLimitExceeded())
		if resp.Code != http.StatusTooManyRequests {
			t.Fatalf("status = %d, want 429", resp.Code)
		}
		var body struct {
			Type  string `json:"type"`
			Error struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"error"`
			RequestID string `json:"request_id"`
		}
		if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal %q: %v", resp.Body.String(), err)
		}
		if body.Type != "error" {
			t.Errorf("type = %q, want error", body.Type)
		}
		if body.Error.Type != "rate_limit_error" {
			t.Errorf("error.type = %q, want rate_limit_error", body.Error.Type)
		}
		if body.Error.Message != "Too many requests from this IP address." {
			t.Errorf("error.message = %q", body.Error.Message)
		}
		if body.RequestID != "req-123" {
			t.Errorf("request_id = %q, want req-123", body.RequestID)
		}
	})

	t.Run("native route", func(t *testing.T) {
		resp := call(http.MethodPost, "/api/v1/models/call", RateLimitExceeded())
		if resp.Code != http.StatusTooManyRequests {
			t.Fatalf("status = %d, want 429", resp.Code)
		}
		var body struct {
			Success bool `json:"success"`
			Error   struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
			RequestID string `json:"request_id"`
		}
		if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal %q: %v", resp.Body.String(), err)
		}
		if body.Success {
			t.Error("expected success=false")
		}
		if body.Error.Code != "RATE_LIMIT_EXCEEDED" || body.Error.Message != "Too many requests from this IP address." {
			t.Errorf("unexpected error body: %+v", body.Error)
		}
		if body.RequestID != "req-123" {
			t.Errorf("request_id = %q, want req-123", body.RequestID)
		}
	})
}
