package errors

import "net/http"

var ErrorCodeToHTTPStatus = map[ErrorCode]int{
	ErrUnauthorized:      http.StatusUnauthorized,
	ErrRateLimitExceeded: http.StatusTooManyRequests,
	ErrExternalAPI:       http.StatusBadGateway,
	ErrInternalServer:    http.StatusInternalServerError,
	ErrRequestTooLarge:   http.StatusRequestEntityTooLarge,
	ErrNotFound:          http.StatusNotFound,
	ErrMethodNotAllowed:  http.StatusMethodNotAllowed,
}

func HTTPStatusForCode(code ErrorCode) int {
	if status, ok := ErrorCodeToHTTPStatus[code]; ok {
		return status
	}
	return http.StatusInternalServerError
}
