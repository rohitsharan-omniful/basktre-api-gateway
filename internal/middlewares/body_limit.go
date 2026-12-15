package middlewares

import (
	"net/http"

	brerr "github.com/basktre/api-gateway/pkg/errors"
	"github.com/gin-gonic/gin"
)

// DefaultMaxBodyBytes is the request body limit when server.max_body_bytes
// is not set. It matches the router's default (16 MiB).
const DefaultMaxBodyBytes = 16 * 1024 * 1024

// BodyLimitMiddleware caps request bodies on every route. A declared
// Content-Length over the limit gets 413 at once. Any other body is capped as
// it is read: past the limit, reads fail with *http.MaxBytesError, which the
// forwarder also turns into 413. It must run before anything that reads the
// body. The bytes themselves are never changed.
func BodyLimitMiddleware(maxBytes int64) gin.HandlerFunc {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBodyBytes
	}
	return func(c *gin.Context) {
		if c.Request.ContentLength > maxBytes {
			// Logged here because the request logger has not run yet.
			logInfof(c.Request.Context(), "[API Rejected] %s %s | Status: 413 | Request: %d bytes, limit %d",
				c.Request.Method, c.Request.URL.Path, c.Request.ContentLength, maxBytes)
			brerr.RespondError(c, brerr.RequestTooLarge())
			c.Abort()
			return
		}
		// http.NoBody stays as it is, so a request without a body is still
		// forwarded without one.
		if c.Request.Body != nil && c.Request.Body != http.NoBody {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
		}
		c.Next()
	}
}
