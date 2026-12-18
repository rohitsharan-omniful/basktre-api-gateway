package requestid

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"regexp"
)

type contextKey string

const requestIDKey contextKey = "request_id"
const HeaderXRequestID = "X-Request-ID"

// safeRequestID is what a client may choose: the id is logged, forwarded and
// sent back, so it must not carry spaces, control characters or long text.
var safeRequestID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

func GenerateRequestID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "fallback-request-id"
	}
	return hex.EncodeToString(b)
}

func SetRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey, id)
}

func GetRequestID(ctx context.Context) string {
	if id, ok := ctx.Value(requestIDKey).(string); ok {
		return id
	}
	return ""
}

// RequestIDFromHTTP returns the client's X-Request-ID if it is safe, or a new id.
func RequestIDFromHTTP(r *http.Request) string {
	if id := r.Header.Get(HeaderXRequestID); safeRequestID.MatchString(id) {
		return id
	}
	return GenerateRequestID()
}
