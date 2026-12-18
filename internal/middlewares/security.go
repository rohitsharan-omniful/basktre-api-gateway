package middlewares

import (
	"net/http"
	"os"
	"strings"

	"github.com/basktre/api-gateway/pkg/config"
	"github.com/gin-gonic/gin"
)

// SecurityHeadersMiddleware stops browsers from guessing a content type.
// Strict-Transport-Security belongs to nginx, which terminates TLS.
func SecurityHeadersMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Next()
	}
}

func CORSMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		allowedOrigins := config.GetStringSlice("server.security.cors.allowedOrigins")
		if configured := strings.TrimSpace(os.Getenv("CORS_ALLOWED_ORIGINS")); configured != "" {
			allowedOrigins = strings.Split(configured, ",")
		}

		origin := strings.TrimSpace(c.Request.Header.Get("Origin"))
		if origin == "" {
			c.Next()
			return
		}

		allowed := false
		for _, configuredOrigin := range allowedOrigins {
			configuredOrigin = strings.TrimSpace(configuredOrigin)
			if configuredOrigin == "*" || configuredOrigin == origin {
				allowed = true
				break
			}
		}
		if !allowed {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "origin is not allowed"})
			return
		}

		c.Writer.Header().Add("Vary", "Origin")
		c.Writer.Header().Set("Access-Control-Allow-Origin", origin)
		c.Writer.Header().Set("Access-Control-Allow-Credentials", "true")
		c.Writer.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept, Origin, Cache-Control, api-key, x-api-key, anthropic-version, anthropic-beta, x-session-id, X-CSRF-Token, X-Requested-With, X-Request-ID")
		c.Writer.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, POST, PUT, DELETE, OPTIONS")
		c.Writer.Header().Set("Access-Control-Max-Age", "600")
		if c.Request.Method == "OPTIONS" {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

// MethodRestrictionMiddleware refuses unexpected methods on registered routes.
// A request that matched no route is left to the NoRoute and NoMethod handlers.
func MethodRestrictionMiddleware() gin.HandlerFunc {
	allowedMethods := map[string]bool{"GET": true, "POST": true, "PUT": true, "DELETE": true, "HEAD": true}
	return func(c *gin.Context) {
		method := strings.ToUpper(c.Request.Method)
		if !allowedMethods[method] && c.FullPath() != "" {
			c.AbortWithStatusJSON(http.StatusMethodNotAllowed, gin.H{"error": "HTTP method not allowed"})
			return
		}
		c.Next()
	}
}
