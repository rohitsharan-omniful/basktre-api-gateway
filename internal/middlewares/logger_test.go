package middlewares

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestRequestLoggerMiddlewareSkipsBufferingOnStreamingPaths(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, path := range []string{
		"/api/v1/models/stream",
		"/v1/chat/completions",
		"/v1/messages",
		"/v1/responses",
	} {
		t.Run(path, func(t *testing.T) {
			engine := gin.New()
			engine.Use(RequestLoggerMiddleware(true))

			var wrapped bool
			var implementsFlusher bool
			engine.POST(path, func(c *gin.Context) {
				_, wrapped = c.Writer.(*responseWriter)
				_, implementsFlusher = c.Writer.(http.Flusher)
				c.Header("Content-Type", "text/event-stream")
				c.Status(http.StatusOK)
				_, _ = c.Writer.Write([]byte("data: hello\n\n"))
			})

			req := httptest.NewRequest(http.MethodPost, path, nil)
			resp := httptest.NewRecorder()
			engine.ServeHTTP(resp, req)

			if wrapped {
				t.Fatalf("expected streaming path %s not to wrap c.Writer in responseWriter", path)
			}
			if !implementsFlusher {
				t.Fatalf("expected c.Writer on %s to implement http.Flusher", path)
			}
			if got := resp.Body.String(); got != "data: hello\n\n" {
				t.Fatalf("response body = %q, want %q", got, "data: hello\n\n")
			}
		})
	}
}

func TestRequestLoggerMiddlewareSkipsBufferingForEventStreamContentType(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(RequestLoggerMiddleware(true))

	var capturedWriter *responseWriter
	engine.GET("/api/v1/events", func(c *gin.Context) {
		var ok bool
		capturedWriter, ok = c.Writer.(*responseWriter)
		if !ok {
			t.Fatal("expected non-streaming path to use responseWriter")
		}
		c.Header("Content-Type", "text/event-stream; charset=utf-8")
		c.Status(http.StatusOK)
		_, _ = c.Writer.Write([]byte("data: chunk1\n\n"))
		_, _ = c.Writer.Write([]byte("data: chunk2\n\n"))
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/events", nil)
	resp := httptest.NewRecorder()
	engine.ServeHTTP(resp, req)

	if capturedWriter == nil {
		t.Fatal("expected capturedWriter to be non-nil")
	}
	if !capturedWriter.skipBody {
		t.Fatal("expected skipBody to be true for text/event-stream response")
	}
	if capturedWriter.body.Len() != 0 {
		t.Fatalf("expected buffered response body to be empty, got %q", capturedWriter.body.String())
	}
	if got := resp.Body.String(); got != "data: chunk1\n\ndata: chunk2\n\n" {
		t.Fatalf("response body = %q, want %q", got, "data: chunk1\n\ndata: chunk2\n\n")
	}
}

func TestRequestLoggerMiddlewareBuffersNormalJSONResponses(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(RequestLoggerMiddleware(true))

	var capturedWriter *responseWriter
	engine.GET("/api/v1/providers", func(c *gin.Context) {
		capturedWriter, _ = c.Writer.(*responseWriter)
		c.Data(http.StatusOK, "application/json", []byte(`{"ok":true}`))
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/providers", nil)
	resp := httptest.NewRecorder()
	engine.ServeHTTP(resp, req)

	if capturedWriter == nil {
		t.Fatal("expected capturedWriter to be non-nil")
	}
	if capturedWriter.skipBody {
		t.Fatal("expected skipBody to be false for application/json response")
	}
	if got := capturedWriter.body.String(); got != `{"ok":true}` {
		t.Fatalf("buffered body = %q, want %q", got, `{"ok":true}`)
	}
}

func captureLoggerLines(t *testing.T) *[]string {
	t.Helper()
	var lines []string
	original := logInfof
	logInfof = func(_ context.Context, format string, args ...interface{}) {
		lines = append(lines, fmt.Sprintf(format, args...))
	}
	t.Cleanup(func() { logInfof = original })
	return &lines
}

func TestRequestLoggerMiddlewareSkipsPayloadsOnSensitivePaths(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const requestBody = `{"customer_phone":"9999999999","gstin":"29ABCDE1234F1Z5","order_amount":170.00}`
	const responseBody = `{"payment_session_id":"session_secret_abc"}`

	for _, path := range []string{
		"/api/v1/billing/1/topups",
		"/api/v1/webhooks/cashfree",
		"/api/v1/workspace/1/byok/credentials/openai",
	} {
		t.Run(path, func(t *testing.T) {
			lines := captureLoggerLines(t)
			engine := gin.New()
			engine.Use(RequestLoggerMiddleware(true))

			var received string
			var wrapped bool
			engine.POST(path, func(c *gin.Context) {
				_, wrapped = c.Writer.(*responseWriter)
				b, _ := io.ReadAll(c.Request.Body)
				received = string(b)
				c.Data(http.StatusOK, "application/json", []byte(responseBody))
			})

			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(requestBody))
			resp := httptest.NewRecorder()
			engine.ServeHTTP(resp, req)

			if received != requestBody {
				t.Fatalf("handler body = %q, want exactly %q", received, requestBody)
			}
			if wrapped {
				t.Fatal("expected sensitive path not to buffer the response")
			}
			if got := resp.Body.String(); got != responseBody {
				t.Fatalf("response body = %q, want %q", got, responseBody)
			}

			var sawIncoming, sawCompleted bool
			for _, line := range *lines {
				if strings.Contains(line, "Payload") || strings.Contains(line, "9999999999") || strings.Contains(line, "session_secret_abc") {
					t.Fatalf("payload logged on sensitive path: %q", line)
				}
				sawIncoming = sawIncoming || strings.HasPrefix(line, "[API Incoming]")
				sawCompleted = sawCompleted || strings.HasPrefix(line, "[API Completed]")
			}
			if !sawIncoming || !sawCompleted {
				t.Fatalf("expected incoming and completed lines, got %q", *lines)
			}
		})
	}
}

func TestRequestLoggerMiddlewareLogsPayloadsAndRestoresBodyElsewhere(t *testing.T) {
	gin.SetMode(gin.TestMode)
	lines := captureLoggerLines(t)

	const requestBody = `{"email":"a@example.com",  "amount": 170.00}` + "\n"
	engine := gin.New()
	engine.Use(RequestLoggerMiddleware(true))
	var received string
	engine.POST("/api/v1/waitlist", func(c *gin.Context) {
		b, _ := io.ReadAll(c.Request.Body)
		received = string(b)
		c.Data(http.StatusOK, "application/json", []byte(`{"ok":true}`))
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/waitlist", strings.NewReader(requestBody))
	engine.ServeHTTP(httptest.NewRecorder(), req)

	if received != requestBody {
		t.Fatalf("handler body = %q, want exactly %q", received, requestBody)
	}
	joined := strings.Join(*lines, "\n")
	if !strings.Contains(joined, "[API Request Payload] "+requestBody) || !strings.Contains(joined, `[API Response Payload] {"ok":true}`) {
		t.Fatalf("expected request and response payload lines, got %q", *lines)
	}
}

// Requests that miss a credential route by case, encoding or a trailing slash
// still carry the key, so they must not be logged either.
func TestRequestLoggerMiddlewareNeverLogsCredentials(t *testing.T) {
	gin.SetMode(gin.TestMode)
	lines := captureLoggerLines(t)
	engine := gin.New()
	engine.Use(RequestLoggerMiddleware(true))
	echo := func(c *gin.Context) {
		b, _ := io.ReadAll(c.Request.Body)
		c.Data(http.StatusOK, "application/json", b)
	}
	engine.POST("/api/v1/workspace/:id/api-key", echo)
	engine.POST("/api/v1/workspace/:id/byok/credentials", echo)

	for _, path := range []string{
		"/api/v1/workspace/1/api-key",
		"/api/v1/workspace/1/api-key/",
		"/api/v1/workspace/1/%61pi-key",
		"/api/v1/workspace/1/API-KEY",
		"/api/v1/workspace/1/api%252Dkey",
		"/api/v1/workspace/1/byok/credentials",
		"/api/v1/workspace/1//byok/credentials",
		"/internal/api/v1/providers/register_api_key",
		"/api/v1/workspace/1/api-key?api_key=sk-secret",
	} {
		*lines = nil
		engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"api_key":"sk-secret"}`)))
		if joined := strings.Join(*lines, "\n"); strings.Contains(joined, "sk-secret") {
			t.Errorf("%s: key logged: %q", path, joined)
		}
	}
}

// Off is the default: nothing from a body reaches the logs, and the body is
// not read or buffered before the handler.
func TestRequestLoggerMiddlewareOmitsPayloadsByDefault(t *testing.T) {
	gin.SetMode(gin.TestMode)
	lines := captureLoggerLines(t)
	body := strings.NewReader("secret prompt")
	engine := gin.New()
	engine.Use(RequestLoggerMiddleware(false))
	engine.POST("/api/v1/models/call", func(c *gin.Context) {
		if _, wrapped := c.Writer.(*responseWriter); wrapped || body.Len() != 13 {
			t.Errorf("wrapped=%v unread=%d, want the body and writer untouched", wrapped, body.Len())
		}
		c.String(http.StatusOK, "secret answer")
	})
	engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/v1/models/call", body))

	joined := strings.Join(*lines, "\n")
	if strings.Contains(joined, "secret") || !strings.Contains(joined, "Request: 13 bytes") || !strings.Contains(joined, "Response: 13 bytes") {
		t.Fatalf("lines = %q", *lines)
	}
}
