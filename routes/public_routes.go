package routes

import (
	"github.com/basktre/api-gateway/internal/middlewares"
	"github.com/basktre/api-gateway/internal/proxy"
	"github.com/gin-gonic/gin"
)

func PublicRoutes(engine *gin.Engine) {
	fwd := proxy.NewForwarder()
	api := engine.Group("/api/v1")
	{
		models := api.Group("/models", middlewares.APIKeyRequiredMiddleware())
		{
			models.POST("/call", fwd.Handler())
			models.POST("/stream", fwd.Handler())
			models.GET("", fwd.Handler())
			models.GET("/list", fwd.Handler())
			models.POST("/tokens/estimate", fwd.Handler())
			models.GET("/catalog", fwd.Handler())
		}

		dashboardModels := api.Group("/models", middlewares.GoogleAuthMiddleware())
		{
			dashboardModels.GET("/by-providers", fwd.GatewayAuthHandler())
		}

		providers := api.Group("/providers")
		{
			providers.GET("", fwd.Handler())
		}

		auth := api.Group("/auth", middlewares.GoogleAuthMiddleware())
		{
			auth.POST("/google-login", fwd.GatewayAuthHandler())
		}

		workspaces := api.Group("/workspace", middlewares.GoogleAuthMiddleware())
		{
			workspaces.POST("", fwd.GatewayAuthHandler())
			workspaces.GET("/user/:user_id", fwd.GatewayAuthHandler())
			workspaces.PUT("/:id", fwd.GatewayAuthHandler())
			workspaces.DELETE("/:id", fwd.GatewayAuthHandler())

			workspaces.POST("/:id/api-key", fwd.GatewayAuthHandler())
			workspaces.GET("/:id/api-key", fwd.GatewayAuthHandler())
			workspaces.PUT("/:id/api-key/:key_id", fwd.GatewayAuthHandler())
			workspaces.DELETE("/:id/api-key/:key_id", fwd.GatewayAuthHandler())

			workspaces.POST("/:id/byok/credentials/:provider", fwd.GatewayAuthHandler())
			workspaces.GET("/:id/byok/credentials", fwd.GatewayAuthHandler())
			workspaces.PUT("/:id/byok/credentials/:provider/order", fwd.GatewayAuthHandler())
			workspaces.DELETE("/:id/byok/credentials/:provider/:credential_id", fwd.GatewayAuthHandler())
			// Deprecated provider-wide BYOK routes (router sends Sunset 2027-03-31).
			workspaces.PUT("/:id/byok/credentials/:provider", fwd.GatewayAuthHandler())
			workspaces.DELETE("/:id/byok/credentials/:provider", fwd.GatewayAuthHandler())

			workspaces.GET("/:id/models", fwd.GatewayAuthHandler())
			workspaces.GET("/:id/navigation", fwd.GatewayAuthHandler())

			workspaces.GET("/:id/fallbacks", fwd.GatewayAuthHandler())
			workspaces.PUT("/:id/fallbacks/:primary_model_tag", fwd.GatewayAuthHandler())
			workspaces.DELETE("/:id/fallbacks/:primary_model_tag", fwd.GatewayAuthHandler())
		}

		wallet := api.Group("/wallet", middlewares.GoogleAuthMiddleware())
		{
			wallet.GET("/:workspace_id", fwd.GatewayAuthHandler())
		}

		// INR wallet top-ups (Cashfree). The router checks workspace membership.
		billing := api.Group("/billing", middlewares.GoogleAuthMiddleware())
		{
			billing.GET("/:workspace_id/fx-rate", fwd.GatewayAuthHandler())
			billing.GET("/:workspace_id/topups/quote", fwd.GatewayAuthHandler())
			billing.POST("/:workspace_id/topups", fwd.GatewayAuthHandler())
			billing.GET("/:workspace_id/topups/:order_id", fwd.GatewayAuthHandler())
		}

		waitlist := api.Group("/waitlist")
		{
			waitlist.POST("", fwd.Handler())
		}

		// Server-to-server payment webhooks: no Google auth. The router verifies
		// the provider's HMAC signature over the raw body, so the body and the
		// x-webhook-* / x-idempotency-key headers are passed through untouched
		// and the router's status is returned as is (Cashfree retries non-2xx).
		// Only Cashfree's published IPs reach it (server.security.webhooks.cashfree).
		webhooks := api.Group("/webhooks")
		{
			webhooks.POST("/cashfree", middlewares.CashfreeWebhookIPAllowlistMiddleware(), fwd.Handler())
		}

		dashboard := api.Group("/dashboard", middlewares.GoogleAuthMiddleware())
		{
			dashboard.GET("/workspace/:id/usage", fwd.GatewayAuthHandler())
			dashboard.GET("/workspace/:id/usage/daily", fwd.GatewayAuthHandler())
			dashboard.GET("/workspace/:id/usage/by-key", fwd.GatewayAuthHandler())
			dashboard.GET("/workspace/:id/transactions", fwd.GatewayAuthHandler())
		}
	}

	// OpenAI / Anthropic compatibility routes — forwarded to the router's
	// /v1 compatibility layer. Authorization: Bearer <api-key> is passed
	// through so the downstream router can authenticate the request.
	v1 := engine.Group("/v1")
	{
		// POST /v1/chat/completions — OpenAI Chat Completions (always SSE)
		v1.POST("/chat/completions", fwd.CompatibilityHandler())

		// GET /v1/models and GET /v1/models/:id — OpenAI-compatible model catalog
		v1.GET("/models", fwd.CompatibilityHandler())
		v1.GET("/models/:id", fwd.CompatibilityHandler())

		// POST /v1/messages and /v1/messages/count_tokens — Anthropic Messages API
		v1.POST("/messages", fwd.CompatibilityHandler())
		v1.POST("/messages/count_tokens", fwd.CompatibilityHandler())

		// POST /v1/responses — OpenAI Responses API (always SSE)
		v1.POST("/responses", fwd.CompatibilityHandler())
	}
}
