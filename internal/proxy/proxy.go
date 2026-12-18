package proxy

import (
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	brconfig "github.com/basktre/api-gateway/pkg/config"
	brerr "github.com/basktre/api-gateway/pkg/errors"
	"github.com/basktre/api-gateway/pkg/requestid"
	"github.com/gin-gonic/gin"
)

const (
	gatewaySecretEnv    = "GATEWAY_INTERNAL_SECRET"
	gatewaySecretConfig = "server.security.gateway_internal_secret"
	gatewaySecretHeader = "X-Basktre-Gateway-Secret"

	defaultMaxIdleConns        = 200
	defaultMaxIdleConnsPerHost = 100
	defaultIdleConnTimeoutSec  = 90
)

type Forwarder struct {
	client *http.Client
}

func NewForwarder() *Forwarder {
	return &Forwarder{client: &http.Client{Transport: newDownstreamTransport()}}
}

func newDownstreamTransport() *http.Transport {
	maxIdle := brconfig.GetPositiveIntDefault("downstream.max_idle_conns", defaultMaxIdleConns)
	maxIdlePerHost := brconfig.GetPositiveIntDefault("downstream.max_idle_conns_per_host", defaultMaxIdleConnsPerHost)
	if maxIdle < maxIdlePerHost {
		maxIdle = maxIdlePerHost
	}
	idleTimeoutSec := brconfig.GetPositiveIntDefault("downstream.idle_conn_timeout_seconds", defaultIdleConnTimeoutSec)

	var transport *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		transport = base.Clone()
	} else {
		transport = &http.Transport{}
	}
	transport.MaxIdleConns = maxIdle
	transport.MaxIdleConnsPerHost = maxIdlePerHost
	transport.IdleConnTimeout = time.Duration(idleTimeoutSec) * time.Second
	return transport
}

func (f *Forwarder) Handler() gin.HandlerFunc {
	return f.handler(false)
}

// GatewayAuthHandler forwards only identities verified by GoogleAuthMiddleware
// and authenticates the gateway itself to the router.
func (f *Forwarder) GatewayAuthHandler() gin.HandlerFunc {
	return f.handler(true)
}

// CompatibilityHandler forwards OpenAI / Anthropic SDK requests to the router's
// compatibility layer. The downstream router reads the API key from either the
// native "api-key" header or the standard "Authorization: Bearer <key>" header,
// so Authorization must NOT be stripped here.
func (f *Forwarder) CompatibilityHandler() gin.HandlerFunc {
	return func(c *gin.Context) {
		baseURL := downstreamBaseURL()
		if baseURL == "" {
			brerr.RespondError(c, brerr.New(brerr.ErrInternalServer, "missing DOWNSTREAM_BASE_URL"))
			return
		}

		targetURL := baseURL + c.Request.URL.Path
		if raw := c.Request.URL.RawQuery; raw != "" {
			targetURL += "?" + raw
		}

		body := &trackedBody{ReadCloser: c.Request.Body}
		req, err := http.NewRequestWithContext(c.Request.Context(), c.Request.Method, targetURL, body.forward())
		if err != nil {
			brerr.RespondError(c, brerr.Wrap(brerr.ErrInternalServer, "failed to build downstream request", err))
			return
		}

		req.Header = c.Request.Header.Clone()
		// Strip spoofable internal headers but preserve Authorization so the
		// router's compatibility layer can extract the Bearer API key.
		stripUntrustedCompatibilityHeaders(req.Header)
		req.Header.Set(gatewayInstanceHeader, instanceID)
		req.Header.Set(requestid.HeaderXRequestID, requestid.GetRequestID(c.Request.Context()))

		resp, err := f.client.Do(req)
		if err != nil {
			respondForwardError(c, body, err)
			return
		}
		defer resp.Body.Close()

		writeDownstreamResponse(c, resp)
	}
}

// stripUntrustedCompatibilityHeaders removes headers that clients must not
// control on the compatibility (/v1) routes. Unlike the native routes,
// Authorization is kept so the router's Bearer-token extraction works.
func stripUntrustedCompatibilityHeaders(headers http.Header) {
	for _, header := range []string{
		gatewaySecretHeader,
		"X-User-Email",
		"X-User-Sub",
		"X-User-Name",
	} {
		headers.Del(header)
	}
}

func (f *Forwarder) handler(authenticateGateway bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		baseURL := downstreamBaseURL()
		if baseURL == "" {
			brerr.RespondError(c, brerr.New(brerr.ErrInternalServer, "missing DOWNSTREAM_BASE_URL"))
			return
		}

		targetURL := baseURL + c.Request.URL.Path
		if raw := c.Request.URL.RawQuery; raw != "" {
			targetURL += "?" + raw
		}

		body := &trackedBody{ReadCloser: c.Request.Body}
		req, err := http.NewRequestWithContext(c.Request.Context(), c.Request.Method, targetURL, body.forward())
		if err != nil {
			brerr.RespondError(c, brerr.Wrap(brerr.ErrInternalServer, "failed to build downstream request", err))
			return
		}

		req.Header = c.Request.Header.Clone()
		stripUntrustedGatewayHeaders(req.Header)
		if authenticateGateway {
			if err := attachGatewayAuthentication(req); err != nil {
				brerr.RespondError(c, brerr.Wrap(brerr.ErrInternalServer, "gateway authentication is not configured", err))
				return
			}
		}
		req.Header.Set(gatewayInstanceHeader, instanceID)
		req.Header.Set(requestid.HeaderXRequestID, requestid.GetRequestID(c.Request.Context()))

		setVerifiedHeader(c, req.Header, "forward_user_email", "X-User-Email")
		setVerifiedHeader(c, req.Header, "forward_user_sub", "X-User-Sub")
		setVerifiedHeader(c, req.Header, "forward_user_name", "X-User-Name")

		resp, err := f.client.Do(req)
		if err != nil {
			respondForwardError(c, body, err)
			return
		}
		defer resp.Body.Close()

		writeDownstreamResponse(c, resp)
	}
}

// downstreamBaseURL is the router's address without a trailing slash, or "".
func downstreamBaseURL() string {
	baseURL := strings.TrimSuffix(brconfig.GetString("DOWNSTREAM_BASE_URL"), "/")
	if baseURL == "" {
		baseURL = strings.TrimSuffix(brconfig.GetString("downstream.baseURL"), "/")
	}
	return baseURL
}

// trackedBody remembers that the client's body went over the size limit. The
// transport does not promise to return the body's own read error.
type trackedBody struct {
	io.ReadCloser
	tooLarge atomic.Bool
}

// forward returns the body to send. No body stays no body, which the
// transport must be able to recognise.
func (b *trackedBody) forward() io.Reader {
	if b.ReadCloser == nil || b.ReadCloser == http.NoBody {
		return http.NoBody
	}
	return b
}

func (b *trackedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		b.tooLarge.Store(true)
	}
	return n, err
}

// respondForwardError answers 413 when forwarding failed because the client's
// body is over the limit, and 502 otherwise.
func respondForwardError(c *gin.Context, body *trackedBody, err error) {
	if body.tooLarge.Load() {
		brerr.RespondError(c, brerr.RequestTooLarge())
		return
	}
	brerr.RespondError(c, brerr.Wrap(brerr.ErrExternalAPI, "downstream request failed", err))
}

func writeDownstreamResponse(c *gin.Context, resp *http.Response) {
	for k, values := range resp.Header {
		if isDownstreamCORSHeader(k) || isGatewayResponseHeader(k) {
			continue
		}
		for _, v := range values {
			c.Writer.Header().Add(k, v)
		}
	}
	c.Status(resp.StatusCode)
	if isEventStream(resp.Header.Get("Content-Type")) {
		copyStreamingResponse(c.Writer, resp.Body)
		return
	}
	_, _ = io.Copy(c.Writer, resp.Body)
}

func isEventStream(contentType string) bool {
	return strings.Contains(strings.ToLower(contentType), "text/event-stream")
}

func copyStreamingResponse(w http.ResponseWriter, body io.Reader) {
	flusher, canFlush := w.(http.Flusher)
	buf := make([]byte, 32*1024)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				return
			}
			if canFlush {
				flusher.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}

func stripUntrustedGatewayHeaders(headers http.Header) {
	for _, header := range []string{
		"Authorization",
		gatewaySecretHeader,
		"X-User-Email",
		"X-User-Sub",
		"X-User-Name",
	} {
		headers.Del(header)
	}
}

func setVerifiedHeader(c *gin.Context, headers http.Header, contextKey, headerName string) {
	if v, ok := c.Get(contextKey); ok {
		if s, ok := v.(string); ok {
			headers.Set(headerName, s)
		}
	}
}

func isDownstreamCORSHeader(name string) bool {
	return strings.HasPrefix(strings.ToLower(name), "access-control-")
}

// isGatewayResponseHeader reports headers the gateway sets on every response
// itself. A copy from the router would reach the client twice. The router uses
// the request id it was sent, so the gateway's value is the one it logged.
func isGatewayResponseHeader(name string) bool {
	return strings.EqualFold(name, requestid.HeaderXRequestID) ||
		strings.EqualFold(name, "X-Content-Type-Options")
}

func attachGatewayAuthentication(req *http.Request) error {
	secret := configuredGatewaySecret()
	if secret == "" {
		return errors.New("gateway internal secret is empty")
	}
	req.Header.Set(gatewaySecretHeader, secret)
	return nil
}

func configuredGatewaySecret() string {
	return selectGatewaySecret(os.Getenv(gatewaySecretEnv), brconfig.GetString(gatewaySecretConfig))
}

func selectGatewaySecret(environmentValue, configValue string) string {
	if secret := strings.TrimSpace(environmentValue); secret != "" {
		return secret
	}
	return strings.TrimSpace(configValue)
}
