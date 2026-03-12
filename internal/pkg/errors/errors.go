package errors

import (
	"fmt"
	"net/http"
)

// Code represents an application error code.
type Code string

const (
	CodeInternal       Code = "INTERNAL"
	CodeNotFound       Code = "NOT_FOUND"
	CodeBadRequest     Code = "BAD_REQUEST"
	CodeUnauthorized   Code = "UNAUTHORIZED"
	CodeForbidden      Code = "FORBIDDEN"
	CodeConflict       Code = "CONFLICT"
	CodeValidation     Code = "VALIDATION_ERROR"
	CodeRateLimited    Code = "RATE_LIMITED"
	CodeTenantNotFound Code = "TENANT_NOT_FOUND"
	CodeTenantInactive Code = "TENANT_INACTIVE"
	CodeBillingError   Code = "BILLING_ERROR"
	CodeMFARequired    Code = "MFA_REQUIRED"
	CodeTokenExpired   Code = "TOKEN_EXPIRED"
	CodeTokenInvalid   Code = "TOKEN_INVALID"
)

// AppError represents a structured application error.
type AppError struct {
	Code       Code              `json:"code"`
	Message    string            `json:"message"`
	Details    map[string]string `json:"details,omitempty"`
	HTTPStatus int               `json:"-"`
	Err        error             `json:"-"`
}

func (e *AppError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("[%s] %s: %v", e.Code, e.Message, e.Err)
	}
	return fmt.Sprintf("[%s] %s", e.Code, e.Message)
}

func (e *AppError) Unwrap() error {
	return e.Err
}

func (e *AppError) WithDetails(details map[string]string) *AppError {
	e.Details = details
	return e
}

func (e *AppError) WithError(err error) *AppError {
	e.Err = err
	return e
}

// HTTPStatusCode returns the HTTP status code for the error.
func (e *AppError) HTTPStatusCode() int {
	if e.HTTPStatus != 0 {
		return e.HTTPStatus
	}
	return codeToHTTPStatus(e.Code)
}

func codeToHTTPStatus(code Code) int {
	switch code {
	case CodeNotFound, CodeTenantNotFound:
		return http.StatusNotFound
	case CodeBadRequest, CodeValidation:
		return http.StatusBadRequest
	case CodeUnauthorized, CodeTokenExpired, CodeTokenInvalid:
		return http.StatusUnauthorized
	case CodeForbidden:
		return http.StatusForbidden
	case CodeConflict:
		return http.StatusConflict
	case CodeRateLimited:
		return http.StatusTooManyRequests
	case CodeMFARequired:
		return http.StatusForbidden
	case CodeTenantInactive:
		return http.StatusForbidden
	default:
		return http.StatusInternalServerError
	}
}

// Constructor functions.

func New(code Code, message string) *AppError {
	return &AppError{Code: code, Message: message}
}

func Wrap(code Code, message string, err error) *AppError {
	return &AppError{Code: code, Message: message, Err: err}
}

func Internal(message string) *AppError {
	return New(CodeInternal, message)
}

func NotFound(resource string) *AppError {
	return New(CodeNotFound, fmt.Sprintf("%s not found", resource))
}

func BadRequest(message string) *AppError {
	return New(CodeBadRequest, message)
}

func Unauthorized(message string) *AppError {
	return New(CodeUnauthorized, message)
}

func Forbidden(message string) *AppError {
	return New(CodeForbidden, message)
}

func Conflict(message string) *AppError {
	return New(CodeConflict, message)
}

func Validation(details map[string]string) *AppError {
	return &AppError{
		Code:    CodeValidation,
		Message: "validation failed",
		Details: details,
	}
}

func RateLimited() *AppError {
	return New(CodeRateLimited, "rate limit exceeded")
}

func TenantNotFound(slug string) *AppError {
	return New(CodeTenantNotFound, fmt.Sprintf("tenant %q not found", slug))
}

func BillingError(message string) *AppError {
	return New(CodeBillingError, message)
}

func MFARequired() *AppError {
	return New(CodeMFARequired, "multi-factor authentication required")
}

func TokenExpired() *AppError {
	return New(CodeTokenExpired, "token has expired")
}

func TokenInvalid() *AppError {
	return New(CodeTokenInvalid, "token is invalid")
}

// ErrorResponse is the standard JSON error response.
type ErrorResponse struct {
	Error ErrorBody `json:"error"`
}

type ErrorBody struct {
	Code    Code              `json:"code"`
	Message string            `json:"message"`
	Details map[string]string `json:"details,omitempty"`
}

// ToResponse converts an AppError to an ErrorResponse.
func (e *AppError) ToResponse() ErrorResponse {
	return ErrorResponse{
		Error: ErrorBody{
			Code:    e.Code,
			Message: e.Message,
			Details: e.Details,
		},
	}
}
