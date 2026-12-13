package middlewares

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"

	"github.com/basktre/api-gateway/pkg/config"
	"github.com/basktre/api-gateway/pkg/logger"
	"github.com/gin-gonic/gin"
)

const cashfreeWebhookKey = "server.security.webhooks.cashfree"

// IPAllowlist decides which callers may reach a route by their IP.
//
// The gateway sits behind nginx on the same VM, so the TCP peer is nginx
// (loopback). Only when the peer is a trusted proxy is the client IP read from
// ClientIPHeader, which nginx must overwrite (proxy_set_header X-Real-IP
// $remote_addr): a header from any other peer is ignored, so a caller cannot
// spoof its address.
type IPAllowlist struct {
	Name           string
	Allowed        []netip.Prefix
	TrustedProxies []netip.Prefix
	ClientIPHeader string
}

// CashfreeWebhookIPAllowlistMiddleware admits only Cashfree's webhook IPs,
// from server.security.webhooks.cashfree. CASHFREE_WEBHOOK_ALLOWED_IPS
// (comma-separated) replaces allowed_ips. When ip_allowlist_enabled is false
// or missing, every caller passes: the router's signature check still applies.
func CashfreeWebhookIPAllowlistMiddleware() gin.HandlerFunc {
	if !config.GetBool(cashfreeWebhookKey + ".ip_allowlist_enabled") {
		logger.Warnf("[webhooks] Cashfree webhook IP allowlist is off; only the router's signature check applies")
		return func(c *gin.Context) { c.Next() }
	}
	allowed := config.GetStringSlice(cashfreeWebhookKey + ".allowed_ips")
	if env := strings.TrimSpace(os.Getenv("CASHFREE_WEBHOOK_ALLOWED_IPS")); env != "" {
		allowed = strings.Split(env, ",")
	}
	trusted := config.GetStringSlice(cashfreeWebhookKey + ".trusted_proxies")
	if trusted == nil {
		trusted = []string{"127.0.0.1", "::1"}
	}
	list, err := NewIPAllowlist("cashfree webhook", allowed, trusted,
		config.GetStringDefault(cashfreeWebhookKey+".client_ip_header", "X-Real-IP"))
	if err != nil {
		// Fail closed: a broken list must not open the route. Cashfree
		// retries, so fixing the config recovers the webhooks.
		logger.Error(fmt.Sprintf("[webhooks] Cashfree webhook IP allowlist is invalid; rejecting every webhook: %v", err))
		return func(c *gin.Context) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "source IP is not allowed"})
		}
	}
	logger.Infof("[webhooks] Cashfree webhook IP allowlist on: %d entries", len(list.Allowed))
	return list.Middleware()
}

// NewIPAllowlist parses IPs and CIDRs. An empty allowed list is an error.
func NewIPAllowlist(name string, allowed, trustedProxies []string, clientIPHeader string) (*IPAllowlist, error) {
	a, err := parsePrefixes(allowed)
	if err != nil {
		return nil, fmt.Errorf("allowed_ips: %w", err)
	}
	if len(a) == 0 {
		return nil, fmt.Errorf("allowed_ips is empty")
	}
	t, err := parsePrefixes(trustedProxies)
	if err != nil {
		return nil, fmt.Errorf("trusted_proxies: %w", err)
	}
	return &IPAllowlist{Name: name, Allowed: a, TrustedProxies: t, ClientIPHeader: strings.TrimSpace(clientIPHeader)}, nil
}

// Middleware rejects a caller whose IP is not allowed with 403.
func (l *IPAllowlist) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		ip, ok := l.ClientIP(c.Request)
		if !ok || !contains(l.Allowed, ip) {
			logger.Warnf("[webhooks] %s rejected: source IP %q (peer %s) is not allowed", l.Name, ip, c.Request.RemoteAddr)
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "source IP is not allowed"})
			return
		}
		c.Next()
	}
}

// ClientIP returns the caller's address: the TCP peer, or, when the peer is a
// trusted proxy, the address in ClientIPHeader. For a list header such as
// X-Forwarded-For the last entry is used, the one the proxy itself appended.
func (l *IPAllowlist) ClientIP(r *http.Request) (netip.Addr, bool) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	peer = peer.Unmap()
	if !contains(l.TrustedProxies, peer) {
		return peer, true
	}
	if l.ClientIPHeader == "" {
		return peer, true
	}
	value := r.Header.Get(l.ClientIPHeader)
	if i := strings.LastIndex(value, ","); i >= 0 {
		value = value[i+1:]
	}
	ip, err := netip.ParseAddr(strings.TrimSpace(value))
	if err != nil {
		// The proxy did not set the header: nothing to trust.
		return netip.Addr{}, false
	}
	return ip.Unmap(), true
}

func parsePrefixes(entries []string) ([]netip.Prefix, error) {
	out := make([]netip.Prefix, 0, len(entries))
	for _, raw := range entries {
		entry := strings.TrimSpace(raw)
		if entry == "" {
			continue
		}
		if strings.Contains(entry, "/") {
			p, err := netip.ParsePrefix(entry)
			if err != nil {
				return nil, fmt.Errorf("invalid CIDR %q", entry)
			}
			out = append(out, p.Masked())
			continue
		}
		ip, err := netip.ParseAddr(entry)
		if err != nil {
			return nil, fmt.Errorf("invalid IP %q", entry)
		}
		ip = ip.Unmap()
		out = append(out, netip.PrefixFrom(ip, ip.BitLen()))
	}
	return out, nil
}

func contains(prefixes []netip.Prefix, ip netip.Addr) bool {
	for _, p := range prefixes {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}
