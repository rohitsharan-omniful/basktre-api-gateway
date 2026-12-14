package routes

import (
	"bufio"
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/basktre/api-gateway/internal/middlewares"
	"github.com/gin-gonic/gin"
)

// limitedGateway runs the real middleware chain with the default 16 MiB limit.
func limitedGateway(t *testing.T, payloads string, downstream http.HandlerFunc) string {
	t.Helper()
	gin.SetMode(gin.TestMode)
	t.Setenv("LOG_PAYLOADS", payloads)
	router := httptest.NewServer(downstream)
	t.Cleanup(router.Close)
	t.Setenv("DOWNSTREAM_BASE_URL", router.URL)
	engine := gin.New()
	if err := Initialize(engine); err != nil {
		t.Fatal(err)
	}
	gateway := httptest.NewServer(engine)
	t.Cleanup(gateway.Close)
	return gateway.URL
}

func send(t *testing.T, url string, body io.Reader) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("api-key", "bt-test")
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

// onlyReader hides the length, so the client sends a chunked body.
type onlyReader struct{ io.Reader }

func TestBodyLimit(t *testing.T) {
	const limit = middlewares.DefaultMaxBodyBytes
	for _, payloads := range []string{"false", "true"} {
		for _, path := range []string{"/api/v1/models/stream", "/api/v1/waitlist", "/v1/chat/completions", "/v1/messages"} {
			for _, chunked := range []bool{false, true} {
				for _, size := range []int{limit, limit + 1, 2 * limit} {
					name := path + " payloads=" + payloads
					want := bytes.Repeat([]byte{'a', '\n', 0xff, ' '}, size/4+1)[:size]
					var got []byte
					var readErr error
					done := make(chan struct{}, 1)
					url := limitedGateway(t, payloads, func(w http.ResponseWriter, r *http.Request) {
						got, readErr = io.ReadAll(r.Body)
						done <- struct{}{}
					})
					var body io.Reader = bytes.NewReader(want)
					if chunked {
						body = onlyReader{body}
					}
					resp := send(t, url+path, body)
					if size <= limit {
						<-done
						if resp.StatusCode != http.StatusOK || readErr != nil || !bytes.Equal(got, want) {
							t.Fatalf("%s chunked=%v: status %d, %d bytes forwarded, err %v", name, chunked, resp.StatusCode, len(got), readErr)
						}
						continue
					}
					text, _ := io.ReadAll(resp.Body)
					wantToken := `"REQUEST_TOO_LARGE"`
					if path == "/v1/messages" {
						wantToken = `"request_too_large"`
					}
					if resp.StatusCode != http.StatusRequestEntityTooLarge || !strings.Contains(string(text), wantToken) {
						t.Fatalf("%s chunked=%v size=%d: status %d body %s", name, chunked, size, resp.StatusCode, text)
					}
				}
			}
		}
	}
}

func TestRequestWithoutBodyIsForwardedWithoutOne(t *testing.T) {
	type seen struct {
		length   int64
		encoding []string
	}
	got := make(chan seen, 1)
	url := limitedGateway(t, "false", func(w http.ResponseWriter, r *http.Request) {
		got <- seen{r.ContentLength, r.TransferEncoding}
	})
	resp, err := http.Get(url + "/api/v1/providers")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if s := <-got; s.length != 0 || len(s.encoding) != 0 {
		t.Fatalf("router saw length %d, encoding %v", s.length, s.encoding)
	}
}

// SSE must reach the client event by event through the whole chain.
func TestStreamingFlushesThroughTheFullChain(t *testing.T) {
	for _, path := range []string{"/v1/chat/completions", "/v1/responses"} {
		for _, payloads := range []string{"false", "true"} {
			release := make(chan struct{})
			url := limitedGateway(t, payloads, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: first\n\n")
				w.(http.Flusher).Flush()
				select {
				case <-release:
				case <-time.After(5 * time.Second):
					t.Error("the first event was held back")
				}
				_, _ = io.WriteString(w, "data: second\n\n")
			})
			resp := send(t, url+path, strings.NewReader(`{}`))
			line, err := bufio.NewReader(resp.Body).ReadString('\n')
			close(release)
			if err != nil || line != "data: first\n" {
				t.Fatalf("%s payloads=%s: line %q, err %v", path, payloads, line, err)
			}
		}
	}
}

// With log.payloads disabled, the gateway must stream request bodies through
// to the router without buffering the whole payload in memory first.
func TestRequestBodyStreamsWithoutBuffering(t *testing.T) {
	firstChunkSeen := make(chan struct{})
	url := limitedGateway(t, "false", func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 32)
		n, err := r.Body.Read(buf)
		if err != nil && err != io.EOF {
			t.Errorf("downstream read first chunk: %v", err)
			return
		}
		if !strings.Contains(string(buf[:n]), `"first":1`) {
			t.Errorf("unexpected first chunk: %q", string(buf[:n]))
			return
		}
		close(firstChunkSeen)
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusOK)
	})

	pr, pw := io.Pipe()
	go func() {
		_, _ = io.WriteString(pw, `{"first":1`)
		select {
		case <-firstChunkSeen:
			_, _ = io.WriteString(pw, `,"second":2}`)
			_ = pw.Close()
		case <-time.After(3 * time.Second):
			_ = pw.CloseWithError(io.ErrUnexpectedEOF)
		}
	}()

	resp := send(t, url+"/v1/chat/completions", pr)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (gateway buffered request body before downstream could read)", resp.StatusCode)
	}
}
