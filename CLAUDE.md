# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

A thin Go (Gin) reverse-proxy gateway in front of the Basktre "router" service (the downstream that does model calls, workspaces, wallets, etc.). The gateway owns edge concerns only: CORS, rate limiting, request IDs, logging, 5xx alerting, and **authentication**. It does not implement business logic; every `/api/v1/*` and `/v1/*` route forwards to `DOWNSTREAM_BASE_URL` with the same path and query string.

## Commands

```sh
go run .                                  # uses ./config/config.yaml (+ config.local.yaml overlay)
go run . -config ./config/config.yaml     # explicit config path
go build ./...
go test ./... -timeout 60s                # what CI runs
go test ./internal/proxy -run TestGatewayAuthHandlerAndHeaderStripping -v   # single test
go vet ./...
```

There is no Makefile or linter config. CI (`.github/workflows/deploy.yml`) builds a static linux/amd64 binary; pushes to `dev` auto-deploy, pushes to `main` deploy to prod after manual approval. Note that CI runs tests with `continue-on-error: true`, so a failing test does **not** block a deploy: run tests locally.

## Configuration

`pkg/config` loads the YAML at `-config`, then deep-merges `<name>.local.yaml` next to it if present (the tracked `config/config.local.yaml` sets port `:3000`, which is what the deploy health check hits). A `.env` file is loaded via godotenv.

Lookup precedence for `GetString`/`GetStringDefault`/`GetBool`: env var derived from the key (`server.port` → `SERVER_PORT`, dots → underscores, uppercased) wins over YAML. `GetIntDefault` and `GetStringSlice` read YAML only. Some values have explicit env overrides with different names:

| Purpose | Env var | YAML key |
|---|---|---|
| Downstream router URL | `DOWNSTREAM_BASE_URL` | `downstream.baseURL` |
| Secret sent to router on identity-forwarding routes | `GATEWAY_INTERNAL_SECRET` | `server.security.gateway_internal_secret` |
| Google OAuth client ID for ID-token validation | `GOOGLE_CLIENT_ID` | `google.clientID` |
| CORS allowlist (comma-separated) | `CORS_ALLOWED_ORIGINS` | `server.security.cors.allowedOrigins` |
| Listen port | `PORT` | `server.port` |

Env values take priority over YAML even when the YAML value is empty (see recent fixes for `GOOGLE_CLIENT_ID`); keep that pattern when adding new secrets.

## Request flow

`main.go` → `pkg/config.MustInit` → `init.Initialize` (zap logger, New Relic, Slack webhook client) → `server.Initialize` → `routes.Initialize`.

Global middleware order (`routes/router.go`): Recovery → RequestID (a client `X-Request-ID` is kept only if it is 1-128 letters, digits, `-`, `_` or `.`) → `X-Content-Type-Options` → CORS → method restriction (no PATCH/OPTIONS beyond CORS preflight) → per-IP rate limit (tollbooth) → body size limit (`server.max_body_bytes`, 413) → request logger → 5xx reporter (logs, New Relic, async Slack alert).

Routes are declared in `routes/public_routes.go` and fall into three auth tiers, each paired with a specific `proxy.Forwarder` handler:

1. **API-key routes** (`/api/v1/models/*`): `APIKeyRequiredMiddleware` only checks that an `api-key` header is present; the router validates it. Uses `fwd.Handler()`, which strips `Authorization`, `X-Basktre-Gateway-Secret`, and `X-User-*` headers from the client.
2. **Google-auth routes** (auth, workspace, wallet, billing, dashboard, `models/by-providers`): `GoogleAuthMiddleware` validates the Bearer Google ID token (issuer, verified email, sub) and stores identity in the Gin context. Must use `fwd.GatewayAuthHandler()`, which strips client-supplied identity headers, then sets `X-User-Email`/`X-User-Sub`/`X-User-Name` from the verified identity and adds `X-Basktre-Gateway-Secret`. The router trusts these headers only because of that secret, so never forward identity on a route without the Google middleware, and never let client copies of these headers through.
3. **OpenAI/Anthropic compatibility routes** (`/v1/chat/completions`, `/v1/models`, `/v1/messages`): `fwd.CompatibilityHandler()` keeps `Authorization: Bearer <api-key>` (the router reads the key from it) but still strips the gateway secret and `X-User-*`.

Billing (INR top-ups via Cashfree): `GET /api/v1/billing/:workspace_id/fx-rate`, `GET .../topups/quote?amount_inr=`, `POST .../topups`, `GET .../topups/:order_id`.

Unauthenticated passthroughs: `/api/v1/providers`, `/api/v1/waitlist`, `POST /api/v1/webhooks/cashfree` (server-to-server; the router verifies the HMAC over the raw body, so the body and `x-webhook-*`/`x-idempotency-key` headers pass through untouched and the router's status is returned as is; before forwarding, the gateway admits only Cashfree's IPs via `CashfreeWebhookIPAllowlistMiddleware`, config `server.security.webhooks.cashfree`: behind nginx it reads `X-Real-IP` only from a loopback peer, so nginx must set `proxy_set_header X-Real-IP $remote_addr`), plus local `/health` and `/ping`. Routes not listed are 404 at the gateway: the router's internal routes must not be exposed (`TestInternalRoutesAreNotExposed`).

When adding a route, add it to the matching table in `routes/public_routes_test.go` so its auth requirement is asserted.

## Streaming

SSE responses must reach the client unbuffered:
- `proxy.writeDownstreamResponse` flushes after every chunk when the downstream `Content-Type` is `text/event-stream`.
- `RequestLoggerMiddleware` does not wrap the writer for streaming paths (`/models/stream`, `/v1/chat/completions`, `/v1/messages`) and stops buffering if it sees an event-stream content type. If you add a new streaming route, add it to `isStreamingPath`.
- Downstream `Access-Control-*`, `X-Request-ID` and `X-Content-Type-Options` headers are dropped; the gateway's middlewares are the only source.

The request logger logs only method, path (without the query string), status, latency and sizes. `log.payloads: true` (default false, local debugging only) adds full request and response bodies, except on unmatched (404) requests and on the api-key, BYOK, auth, billing and webhook routes (`IsSensitiveRoute`: keys, identities, phone numbers, GSTINs, checkout session ids; those bodies are not read or buffered at all). Every new route must be classified: `TestPayloadLoggingIsClassifiedForEveryRoute` fails until it is either excluded there or listed as loggable. `RecoveryMiddleware` replaces `gin.Recovery`, which can log the `api-key` header.

## Errors

Use `pkg/errors` (`brerr.New`/`brerr.Wrap` + `brerr.RespondError`) for gateway-generated errors; it produces `{"success": false, "error": {"code", "message"}, "request_id"}` with status mapped from the `ErrorCode`. Paths under `/v1` get the OpenAI error shape, and `/v1/messages*` the Anthropic one. Unknown paths (404) and wrong methods (405 with `Allow`) are answered the same way by the handlers in `routes/router.go`. Middlewares must `c.Abort()` after responding.
