package server

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	brconfig "github.com/basktre/api-gateway/pkg/config"
)

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	return addr
}

func TestServeGracefulDrainAndTimeout(t *testing.T) {
	tests := []struct {
		name    string
		timeout time.Duration
		cut     bool
	}{
		{name: "drains_open_request", timeout: 2 * time.Second, cut: false},
		{name: "cuts_at_deadline", timeout: 100 * time.Millisecond, cut: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			addr := freeAddr(t)
			started := make(chan struct{})
			release := make(chan struct{})
			cancelled := make(chan struct{})
			t.Cleanup(func() {
				select {
				case <-release:
				default:
					close(release)
				}
			})

			srv := &http.Server{
				Addr: addr,
				Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					close(started)
					select {
					case <-release:
						w.WriteHeader(http.StatusOK)
					case <-r.Context().Done():
						close(cancelled)
					}
				}),
			}

			// Called once, only when a request is still open, and before
			// that request's context is cancelled.
			notices := 0
			beforeCut := func(noticeCtx context.Context) {
				notices++
				if err := noticeCtx.Err(); err != nil {
					t.Errorf("notice context already done: %v", err)
				}
				select {
				case <-cancelled:
					t.Error("request was cancelled before the notice was answered")
				case <-time.After(100 * time.Millisecond):
				}
			}

			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- serve(ctx, srv, tc.timeout, beforeCut) }()

			reqDone := make(chan struct{})
			go func() {
				defer close(reqDone)
				deadline := time.Now().Add(4 * time.Second)
				for {
					resp, err := http.Get("http://" + addr)
					if err == nil {
						resp.Body.Close()
						return
					}
					if time.Now().After(deadline) {
						return
					}
					select {
					case <-ctx.Done():
						return
					case <-time.After(10 * time.Millisecond):
					}
				}
			}()

			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("request never reached handler")
			}

			cancel()
			if !tc.cut {
				time.Sleep(50 * time.Millisecond)
				close(release)
			}

			select {
			case err := <-done:
				if tc.cut && !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("serve = %v, want context.DeadlineExceeded", err)
				}
				if !tc.cut && err != nil {
					t.Fatalf("serve = %v, want nil", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("serve did not finish shutdown in time")
			}

			<-reqDone
			want := 0
			if tc.cut {
				want = 1
			}
			if notices != want {
				t.Fatalf("notices = %d, want %d", notices, want)
			}
		})
	}
}

func TestShutdownTimeoutFromConfigDefaultAndFallback(t *testing.T) {
	if got := shutdownTimeoutFromConfig(); got != 25*time.Second {
		t.Fatalf("uninitialized shutdownTimeoutFromConfig = %s, want 25s", got)
	}

	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("server:\n  shutdown_timeout_seconds: 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	brconfig.MustInit(path)
	if got := shutdownTimeoutFromConfig(); got != 25*time.Second {
		t.Fatalf("zero config shutdownTimeoutFromConfig = %s, want 25s fallback", got)
	}
}

// A request that ends because of the restart notice still reaches its client.
func TestServeWritesResponsesEndedByRestartNotice(t *testing.T) {
	for i := 0; i < 20; i++ {
		addr := freeAddr(t)
		started, ended := make(chan struct{}), make(chan struct{})
		srv := &http.Server{Addr: addr, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(started)
			<-ended
			time.Sleep(10 * time.Millisecond) // the answer is still on its way
			_, _ = w.Write([]byte("restarting"))
		})}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			done <- serve(ctx, srv, 50*time.Millisecond, func(context.Context) { close(ended) })
		}()
		reply := make(chan string, 1)
		go func() {
			// Wait for the listener first, so that only one request is made.
			for j := 0; j < 100; j++ {
				if conn, err := net.Dial("tcp", addr); err == nil {
					conn.Close()
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			resp, err := http.Get("http://" + addr)
			if err != nil {
				reply <- err.Error()
				return
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				reply <- err.Error()
				return
			}
			reply <- string(body)
		}()
		<-started
		cancel()
		if got := <-reply; got != "restarting" {
			t.Fatalf("run %d: client got %q", i, got)
		}
		<-done
	}
}
