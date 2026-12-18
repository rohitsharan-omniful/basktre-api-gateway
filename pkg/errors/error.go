package errors

import "fmt"

type AppError struct {
	Code    ErrorCode
	Message string
	Err     error
}

func (e AppError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("[%s] %s: %v", e.Code, e.Message, e.Err)
	}
	return fmt.Sprintf("[%s] %s", e.Code, e.Message)
}

func (e AppError) HTTPStatus() int { return HTTPStatusForCode(e.Code) }

func New(code ErrorCode, msg string) AppError {
	return AppError{Code: code, Message: msg}
}

// RequestTooLarge is the 413 for a body over server.max_body_bytes.
func RequestTooLarge() AppError {
	return New(ErrRequestTooLarge, "request body exceeds the size limit")
}

// RateLimitExceeded is the 429 when a client IP exceeds the gateway rate limit.
func RateLimitExceeded() AppError {
	return New(ErrRateLimitExceeded, "Too many requests from this IP address.")
}

func Wrap(code ErrorCode, msg string, err error) AppError {
	return AppError{Code: code, Message: msg, Err: err}
}
