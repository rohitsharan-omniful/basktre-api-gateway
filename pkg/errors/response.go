package errors

import (
	"net/http"
	"strings"

	"github.com/basktre/api-gateway/pkg/requestid"
	"github.com/gin-gonic/gin"
)

type ErrorBody struct {
	Code    ErrorCode `json:"code"`
	Message string    `json:"message"`
}

func RespondError(c *gin.Context, err AppError) {
	status := err.HTTPStatus()
	requestID := requestid.GetRequestID(c.Request.Context())
	switch compatibilityProtocol(c) {
	case "anthropic":
		c.JSON(status, gin.H{
			"type": "error",
			"error": gin.H{
				"type":    errorKind(status),
				"message": err.Message,
			},
			"request_id": requestID,
		})
		return
	case "openai":
		c.JSON(status, gin.H{
			"error": gin.H{
				"type":    errorKind(status),
				"message": err.Message,
				"param":   nil,
				"code":    err.Code,
			},
		})
		return
	}

	c.JSON(status, gin.H{
		"success": false,
		"error": ErrorBody{
			Code:    err.Code,
			Message: err.Message,
		},
		"request_id": requestID,
	})
}

func compatibilityProtocol(c *gin.Context) string {
	if c == nil || c.Request == nil || c.Request.URL == nil {
		return ""
	}
	path := c.Request.URL.Path
	if path == "/v1/messages" || strings.HasPrefix(path, "/v1/messages/") {
		return "anthropic"
	}
	if path == "/v1/models" || strings.HasPrefix(path, "/v1/models/") ||
		path == "/v1/chat/completions" || strings.HasPrefix(path, "/v1/chat/completions/") ||
		path == "/v1/responses" || strings.HasPrefix(path, "/v1/responses/") {
		return "openai"
	}
	return ""
}

func errorKind(status int) string {
	switch status {
	case http.StatusBadRequest, http.StatusMethodNotAllowed, http.StatusUnprocessableEntity:
		return "invalid_request_error"
	case http.StatusUnauthorized:
		return "authentication_error"
	case http.StatusForbidden:
		return "permission_error"
	case http.StatusNotFound:
		return "not_found_error"
	case http.StatusRequestEntityTooLarge:
		return "request_too_large"
	case http.StatusTooManyRequests:
		return "rate_limit_error"
	case http.StatusServiceUnavailable, 529:
		return "overloaded_error"
	default:
		return "api_error"
	}
}
