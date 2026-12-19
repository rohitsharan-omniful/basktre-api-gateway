package requestid

import (
	"net/http"
	"strings"
	"testing"
)

func TestRequestIDFromHTTPKeepsOnlySafeIDs(t *testing.T) {
	for _, tc := range []struct {
		name, id string
		keep     bool
	}{
		{"generated", GenerateRequestID(), true},
		{"uuid", "0b8f7c1e-6f0d-4b52-9d0c-1f2e3d4c5b6a", true},
		{"prefix and dots", "req_011C.a-B", true},
		{"128 characters", strings.Repeat("a", 128), true},
		{"129 characters", strings.Repeat("a", 129), false},
		{"empty", "", false},
		{"space", "a b", false},
		{"newline at the end", "abc\n", false},
		{"markup", "<b>x</b>", false},
		{"not ASCII", "idé", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &http.Request{Header: http.Header{"X-Request-Id": {tc.id}}}
			got := RequestIDFromHTTP(r)
			if (got == tc.id) != tc.keep {
				t.Fatalf("RequestIDFromHTTP(%q) = %q, keep = %v", tc.id, got, tc.keep)
			}
			if !safeRequestID.MatchString(got) {
				t.Fatalf("unsafe id %q", got)
			}
		})
	}
}
