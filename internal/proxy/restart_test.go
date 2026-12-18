package proxy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestNotifyRestartPostsInstanceAndSecret(t *testing.T) {
	t.Setenv(gatewaySecretEnv, "shared-secret")

	calls := 0
	downstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != http.MethodPost || r.URL.Path != "/internal/api/v1/gateway-restart" {
			t.Errorf("got %s %s, want POST /internal/api/v1/gateway-restart", r.Method, r.URL.Path)
		}
		if got := r.Header.Get(gatewaySecretHeader); got != "shared-secret" {
			t.Errorf("gateway secret = %q, want shared-secret", got)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q, want application/json", got)
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]string
		if err := json.Unmarshal(raw, &body); err != nil || len(body) != 1 || body["instance"] != instanceID {
			t.Errorf("body = %s, want {\"instance\":%q}", raw, instanceID)
		}
	}))
	defer downstream.Close()
	t.Setenv("DOWNSTREAM_BASE_URL", downstream.URL+"/")

	if err := NotifyRestart(context.Background()); err != nil {
		t.Fatalf("NotifyRestart = %v, want nil", err)
	}
	if calls != 1 {
		t.Fatalf("router calls = %d, want 1", calls)
	}
}

func TestNotifyRestartReportsFailures(t *testing.T) {
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("redirect was followed, secret = %q", r.Header.Get(gatewaySecretHeader))
	}))
	defer elsewhere.Close()

	for name, handler := range map[string]http.HandlerFunc{
		"error_status": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) },
		"redirect": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, elsewhere.URL, http.StatusTemporaryRedirect)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(gatewaySecretEnv, "shared-secret")
			downstream := httptest.NewServer(handler)
			defer downstream.Close()
			t.Setenv("DOWNSTREAM_BASE_URL", downstream.URL)

			if err := NotifyRestart(context.Background()); err == nil {
				t.Fatal("NotifyRestart = nil, want an error")
			}
		})
	}

	t.Run("no_secret", func(t *testing.T) {
		t.Setenv(gatewaySecretEnv, "")
		downstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			t.Error("router was called without a secret")
		}))
		defer downstream.Close()
		t.Setenv("DOWNSTREAM_BASE_URL", downstream.URL)

		if err := NotifyRestart(context.Background()); err == nil {
			t.Fatal("NotifyRestart = nil, want an error")
		}
	})
}

func TestNotifyRestartGivesUpAfterTwoSeconds(t *testing.T) {
	t.Setenv(gatewaySecretEnv, "shared-secret")
	release := make(chan struct{})
	downstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		<-release
	}))
	defer downstream.Close()
	defer close(release)
	t.Setenv("DOWNSTREAM_BASE_URL", downstream.URL)

	start := time.Now()
	err := NotifyRestart(context.Background())
	elapsed := time.Since(start)
	if err == nil || elapsed < 1900*time.Millisecond || elapsed > 4*time.Second {
		t.Fatalf("NotifyRestart = %v after %s, want an error after about 2s", err, elapsed)
	}
}
