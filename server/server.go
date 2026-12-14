package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	brconfig "github.com/basktre/api-gateway/pkg/config"
	"github.com/basktre/api-gateway/pkg/logger"
	"github.com/basktre/api-gateway/routes"
	"github.com/gin-gonic/gin"
)

// defaultShutdownTimeoutSeconds is how long a restart waits for open requests.
// No new requests are served meanwhile, so it also bounds the restart.
const defaultShutdownTimeoutSeconds = 25

// Initialize creates the gin engine, wires routes, and serves HTTP traffic
// until SIGINT/SIGTERM or ctx cancellation, draining open requests for up to
// server.shutdown_timeout_seconds before stopping.
func Initialize(ctx context.Context) {
	env := brconfig.GetStringDefault("server.environment", "local")
	if env == "prod" || env == "stage" {
		gin.SetMode(gin.ReleaseMode)
	}

	engine := gin.New()

	if err := routes.Initialize(engine); err != nil {
		logger.Fatalf("failed to initialize routes: %v", err)
	}

	port := listenPort()
	srv := &http.Server{Addr: port, Handler: engine.Handler()}

	sigCtx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	logger.Infof("Starting api-gateway HTTP server on %s", port)
	if err := serve(sigCtx, srv, shutdownTimeoutFromConfig()); err != nil {
		logger.Fatalf("server exited with error: %v", err)
	}
}

func listenPort() string {
	port := brconfig.GetStringDefault("server.port", ":8081")
	if envPort := strings.TrimSpace(os.Getenv("PORT")); envPort != "" {
		if strings.HasPrefix(envPort, ":") {
			return envPort
		}
		return ":" + envPort
	}
	return port
}

func shutdownTimeoutFromConfig() time.Duration {
	secs := brconfig.GetPositiveIntDefault("server.shutdown_timeout_seconds", defaultShutdownTimeoutSeconds)
	return time.Duration(secs) * time.Second
}

// serve runs srv until ctx is cancelled, then drains open requests for up to timeout.
func serve(ctx context.Context, srv *http.Server, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = time.Duration(defaultShutdownTimeoutSeconds) * time.Second
	}
	shutdownCtx, cancelShutdown := context.WithCancel(context.Background())
	defer cancelShutdown()
	if srv.BaseContext == nil {
		srv.BaseContext = func(net.Listener) context.Context { return shutdownCtx }
	}

	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()

	select {
	case err := <-errc:
		return fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
	}

	logger.Infof("Shutting down HTTP server; waiting up to %s for open requests", timeout)
	sctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		cancelShutdown()
		_ = srv.Close()
		return fmt.Errorf("http shutdown: %w", err)
	}
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("http server: %w", err)
	}
	return nil
}
