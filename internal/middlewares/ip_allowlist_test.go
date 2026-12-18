package middlewares

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func allowlistEngine(t *testing.T, allowed []string) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	list, err := NewIPAllowlist("test", allowed, []string{"127.0.0.1", "::1"}, "X-Real-IP")
	if err != nil {
		t.Fatal(err)
	}
	engine := gin.New()
	engine.POST("/hook", list.Middleware(), func(c *gin.Context) { c.Status(http.StatusOK) })
	return engine
}

func TestIPAllowlist(t *testing.T) {
	engine := allowlistEngine(t, []string{"52.66.101.190", "10.1.0.0/16"})
	cases := []struct {
		name       string
		remoteAddr string
		headers    map[string]string
		want       int
	}{
		{"allowed IP through nginx", "127.0.0.1:50000", map[string]string{"X-Real-IP": "52.66.101.190"}, http.StatusOK},
		{"allowed CIDR through nginx", "127.0.0.1:50000", map[string]string{"X-Real-IP": "10.1.2.3"}, http.StatusOK},
		{"IPv6 loopback proxy", "[::1]:50000", map[string]string{"X-Real-IP": "52.66.101.190"}, http.StatusOK},
		{"other IP through nginx", "127.0.0.1:50000", map[string]string{"X-Real-IP": "203.0.113.9"}, http.StatusForbidden},
		{"nginx did not set the header", "127.0.0.1:50000", nil, http.StatusForbidden},
		{"garbage header", "127.0.0.1:50000", map[string]string{"X-Real-IP": "not-an-ip"}, http.StatusForbidden},
		// A direct caller cannot claim an allowed IP with a header.
		{"spoofed header from untrusted peer", "203.0.113.9:443", map[string]string{"X-Real-IP": "52.66.101.190", "X-Forwarded-For": "52.66.101.190"}, http.StatusForbidden},
		{"allowed IP direct", "52.66.101.190:443", nil, http.StatusOK},
		{"IPv4-mapped IPv6 peer", "[::ffff:52.66.101.190]:443", nil, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/hook", nil)
			req.RemoteAddr = tc.remoteAddr
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			resp := httptest.NewRecorder()
			engine.ServeHTTP(resp, req)
			if resp.Code != tc.want {
				t.Fatalf("status = %d, want %d", resp.Code, tc.want)
			}
		})
	}
}

// With X-Forwarded-For, only the entry the proxy appended (the last) counts:
// a caller-supplied entry in front of it is ignored.
func TestIPAllowlistUsesLastForwardedFor(t *testing.T) {
	list, err := NewIPAllowlist("test", []string{"52.66.101.190"}, []string{"127.0.0.1"}, "X-Forwarded-For")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/hook", nil)
	req.RemoteAddr = "127.0.0.1:1"
	req.Header.Set("X-Forwarded-For", "52.66.101.190, 203.0.113.9")
	if ip, ok := list.ClientIP(req); !ok || ip.String() != "203.0.113.9" {
		t.Fatalf("ip = %v %v", ip, ok)
	}
}

func TestNewIPAllowlistRejectsBadConfig(t *testing.T) {
	for name, allowed := range map[string][]string{
		"empty":    nil,
		"blank":    {" "},
		"bad IP":   {"52.66.101"},
		"bad CIDR": {"10.0.0.0/40"},
	} {
		if _, err := NewIPAllowlist("test", allowed, nil, "X-Real-IP"); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}
