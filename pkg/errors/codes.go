package errors

type ErrorCode string

const (
	ErrUnauthorized      ErrorCode = "UNAUTHORIZED"
	ErrRateLimitExceeded ErrorCode = "RATE_LIMIT_EXCEEDED"
	ErrInternalServer    ErrorCode = "INTERNAL_SERVER_ERROR"
	ErrExternalAPI       ErrorCode = "EXTERNAL_API_ERROR"
	// ErrRequestTooLarge is the code the router uses for its own 413.
	ErrRequestTooLarge ErrorCode = "REQUEST_TOO_LARGE"
	// ErrNotFound is the code the router uses for its own 404.
	ErrNotFound         ErrorCode = "NOT_FOUND"
	ErrMethodNotAllowed ErrorCode = "METHOD_NOT_ALLOWED"
)
