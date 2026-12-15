package middlewares

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/basktre/api-gateway/pkg/logger"
	"github.com/gin-gonic/gin"
)

type responseWriter struct {
	gin.ResponseWriter
	body     *bytes.Buffer
	skipBody bool
}

func (w *responseWriter) Write(b []byte) (int, error) {
	if !w.skipBody {
		if isEventStreamContentType(w.Header().Get("Content-Type")) {
			w.skipBody = true
			w.body.Reset()
		} else {
			w.body.Write(b)
		}
	}
	return w.ResponseWriter.Write(b)
}

func isStreamingPath(path string) bool {
	return strings.HasSuffix(path, "/models/stream") ||
		strings.HasSuffix(path, "/v1/chat/completions") ||
		strings.HasSuffix(path, "/v1/messages") ||
		strings.HasSuffix(path, "/v1/responses")
}

// IsSensitiveRoute reports routes whose request and response payloads must
// never be logged, even with log.payloads on: api-key and BYOK routes carry
// keys, auth carries identities, billing carries phone numbers, GSTINs and
// checkout session ids, and webhooks carry payment provider payloads. The body
// is not read or buffered at all there, so it reaches the router untouched.
// It takes the matched route (c.FullPath()), not the raw path, so encoding,
// case or a trailing slash cannot get around it. No matched route (a 404)
// counts as sensitive, because a mistyped URL can still carry a key.
func IsSensitiveRoute(route string) bool {
	if route == "" {
		return true
	}
	for _, part := range []string{"/internal", "/auth", "/api-key", "api_key", "/byok", "/billing", "/webhooks"} {
		if strings.Contains(route, part) {
			return true
		}
	}
	return false
}

// logInfof is a variable so tests can capture what the logger writes.
var logInfof = logger.InfofWithContext

func isEventStreamContentType(contentType string) bool {
	return strings.Contains(strings.ToLower(contentType), "text/event-stream")
}

// RequestLoggerMiddleware logs the method, path, status, latency and sizes of
// every request. The query string is left out because it can hold keys. Bodies
// hold prompts and personal data, so they are logged only when logPayloads
// (log.payloads) is set, which is meant for local debugging. Otherwise they are
// neither read nor buffered here.
func RequestLoggerMiddleware(logPayloads bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		ctx := c.Request.Context()

		withPayloads := logPayloads && !IsSensitiveRoute(c.FullPath())

		var requestBody []byte
		if withPayloads && c.Request.Body != nil && c.Request.Body != http.NoBody {
			original := c.Request.Body
			var err error
			requestBody, err = io.ReadAll(original)
			if err != nil {
				// Keep the failed reader behind what was read, so the forwarder
				// sees the same error (such as a body over the limit) and never
				// forwards a cut-off body as if it were whole.
				c.Request.Body = struct {
					io.Reader
					io.Closer
				}{io.MultiReader(bytes.NewReader(requestBody), original), original}
			} else {
				c.Request.Body = io.NopCloser(bytes.NewReader(requestBody))
			}
		}

		logInfof(ctx, "[API Incoming] %s %s | Request: %d bytes", c.Request.Method, c.Request.URL.Path, c.Request.ContentLength) // -1: chunked, size unknown
		if len(requestBody) > 0 {
			logInfof(ctx, "[API Request Payload] %s", string(requestBody))
		}

		var w *responseWriter
		if withPayloads && !isStreamingPath(c.Request.URL.Path) {
			w = &responseWriter{body: bytes.NewBufferString(""), ResponseWriter: c.Writer}
			c.Writer = w
		}

		c.Next()

		latency := time.Since(start)
		logInfof(ctx, "[API Completed] Status: %d | Latency: %v | Response: %d bytes", c.Writer.Status(), latency, max(c.Writer.Size(), 0))
		if w != nil && !w.skipBody && !isEventStreamContentType(c.Writer.Header().Get("Content-Type")) && w.body.Len() > 0 {
			logInfof(ctx, "[API Response Payload] %s", w.body.String())
		}
	}
}
