package routes

import (
	"net/http"

	"github.com/basktre/api-gateway/internal/middlewares"
	"github.com/basktre/api-gateway/pkg/config"
	brerr "github.com/basktre/api-gateway/pkg/errors"
	"github.com/basktre/api-gateway/pkg/newrelic"
	"github.com/gin-gonic/gin"
	nrgin "github.com/newrelic/go-agent/v3/integrations/nrgin"
)

func Initialize(engine *gin.Engine) error {
	engine.Use(middlewares.RecoveryMiddleware())
	engine.Use(middlewares.RequestIDMiddleware())
	engine.Use(middlewares.SecurityHeadersMiddleware())
	engine.Use(middlewares.CORSMiddleware())
	engine.Use(middlewares.MethodRestrictionMiddleware())
	engine.Use(middlewares.RateLimitMiddleware())
	engine.Use(middlewares.BodyLimitMiddleware(int64(config.GetIntDefault("server.max_body_bytes", middlewares.DefaultMaxBodyBytes))))
	engine.Use(middlewares.RequestLoggerMiddleware(config.GetBool("log.payloads")))
	engine.Use(middlewares.ErrorReporterMiddleware())

	if newrelic.IsEnabled() {
		engine.Use(nrgin.Middleware(newrelic.GetApplication()))
	}

	// Errors in the shape of the API the path belongs to, not plain text. Gin
	// adds the Allow header to a 405.
	engine.HandleMethodNotAllowed = true
	engine.NoRoute(func(c *gin.Context) {
		brerr.RespondError(c, brerr.New(brerr.ErrNotFound, "endpoint not found"))
	})
	engine.NoMethod(func(c *gin.Context) {
		brerr.RespondError(c, brerr.New(brerr.ErrMethodNotAllowed, "method not allowed on this endpoint"))
	})

	engine.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	engine.GET("/ping", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	PublicRoutes(engine)
	return nil
}
