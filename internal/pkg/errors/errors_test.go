package errors

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
)

func TestNew_CreatesErrorWithCodeAndMessage(t *testing.T) {
	err := New(CodeNotFound, "user not found")
	if err.Code != CodeNotFound {
		t.Errorf("expected code %q, got %q", CodeNotFound, err.Code)
	}
	if err.Message != "user not found" {
		t.Errorf("expected message %q, got %q", "user not found", err.Message)
	}
	if err.Err != nil {
		t.Error("expected wrapped error to be nil")
	}
}

func TestWrap_IncludesOriginalError(t *testing.T) {
	original := fmt.Errorf("connection refused")
	wrapped := Wrap(CodeInternal, "database error", original)

	if wrapped.Err != original {
		t.Error("expected Err to be the original error")
	}
	if !errors.Is(wrapped, original) {
		t.Error("errors.Is should find original error via Unwrap")
	}
}

func TestHTTPStatusCode_MappingForEachCode(t *testing.T) {
	tests := []struct {
		code     Code
		expected int
	}{
		{CodeNotFound, http.StatusNotFound},
		{CodeTenantNotFound, http.StatusNotFound},
		{CodeBadRequest, http.StatusBadRequest},
		{CodeValidation, http.StatusBadRequest},
		{CodeUnauthorized, http.StatusUnauthorized},
		{CodeTokenExpired, http.StatusUnauthorized},
		{CodeTokenInvalid, http.StatusUnauthorized},
		{CodeForbidden, http.StatusForbidden},
		{CodeMFARequired, http.StatusForbidden},
		{CodeTenantInactive, http.StatusForbidden},
		{CodeConflict, http.StatusConflict},
		{CodeRateLimited, http.StatusTooManyRequests},
		{CodeInternal, http.StatusInternalServerError},
		{CodeBillingError, http.StatusInternalServerError},
	}

	for _, tt := range tests {
		t.Run(string(tt.code), func(t *testing.T) {
			err := New(tt.code, "test")
			got := err.HTTPStatusCode()
			if got != tt.expected {
				t.Errorf("code %q: expected HTTP %d, got %d", tt.code, tt.expected, got)
			}
		})
	}
}

func TestHTTPStatusCode_CustomOverride(t *testing.T) {
	err := New(CodeNotFound, "test")
	err.HTTPStatus = http.StatusTeapot
	if err.HTTPStatusCode() != http.StatusTeapot {
		t.Errorf("expected custom HTTP status %d, got %d", http.StatusTeapot, err.HTTPStatusCode())
	}
}

func TestToResponse_Format(t *testing.T) {
	details := map[string]string{"field": "email"}
	err := New(CodeValidation, "validation failed").WithDetails(details)
	resp := err.ToResponse()

	if resp.Error.Code != CodeValidation {
		t.Errorf("expected response code %q, got %q", CodeValidation, resp.Error.Code)
	}
	if resp.Error.Message != "validation failed" {
		t.Errorf("expected response message %q, got %q", "validation failed", resp.Error.Message)
	}
	if resp.Error.Details["field"] != "email" {
		t.Errorf("expected details field=email, got %v", resp.Error.Details)
	}
}

func TestWithDetails_AddsDetails(t *testing.T) {
	err := New(CodeBadRequest, "invalid input")
	details := map[string]string{"name": "too short", "email": "invalid format"}
	result := err.WithDetails(details)

	if result != err {
		t.Error("WithDetails should return same pointer for chaining")
	}
	if len(err.Details) != 2 {
		t.Errorf("expected 2 details, got %d", len(err.Details))
	}
	if err.Details["name"] != "too short" {
		t.Errorf("expected detail name='too short', got %q", err.Details["name"])
	}
}

func TestErrorString_WithoutWrappedError(t *testing.T) {
	err := New(CodeNotFound, "user not found")
	expected := "[NOT_FOUND] user not found"
	if err.Error() != expected {
		t.Errorf("expected %q, got %q", expected, err.Error())
	}
}

func TestErrorString_WithWrappedError(t *testing.T) {
	original := fmt.Errorf("timeout")
	err := Wrap(CodeInternal, "db failure", original)
	expected := "[INTERNAL] db failure: timeout"
	if err.Error() != expected {
		t.Errorf("expected %q, got %q", expected, err.Error())
	}
}

func TestUnwrap_ReturnsWrappedError(t *testing.T) {
	original := fmt.Errorf("root cause")
	err := Wrap(CodeInternal, "wrapper", original)
	unwrapped := err.Unwrap()
	if unwrapped != original {
		t.Errorf("Unwrap should return original error, got %v", unwrapped)
	}
}

func TestUnwrap_ReturnsNilWhenNoWrappedError(t *testing.T) {
	err := New(CodeBadRequest, "bad")
	if err.Unwrap() != nil {
		t.Error("Unwrap should return nil when no wrapped error")
	}
}

func TestConvenienceConstructors(t *testing.T) {
	tests := []struct {
		name    string
		err     *AppError
		code    Code
		msgSub  string
	}{
		{"Internal", Internal("boom"), CodeInternal, "boom"},
		{"NotFound", NotFound("user"), CodeNotFound, "user not found"},
		{"BadRequest", BadRequest("nope"), CodeBadRequest, "nope"},
		{"Unauthorized", Unauthorized("denied"), CodeUnauthorized, "denied"},
		{"Forbidden", Forbidden("nope"), CodeForbidden, "nope"},
		{"Conflict", Conflict("dup"), CodeConflict, "dup"},
		{"RateLimited", RateLimited(), CodeRateLimited, "rate limit"},
		{"TenantNotFound", TenantNotFound("acme"), CodeTenantNotFound, "acme"},
		{"BillingError", BillingError("charge failed"), CodeBillingError, "charge failed"},
		{"MFARequired", MFARequired(), CodeMFARequired, "multi-factor"},
		{"TokenExpired", TokenExpired(), CodeTokenExpired, "expired"},
		{"TokenInvalid", TokenInvalid(), CodeTokenInvalid, "invalid"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.err.Code != tt.code {
				t.Errorf("expected code %q, got %q", tt.code, tt.err.Code)
			}
			if !contains(tt.err.Message, tt.msgSub) {
				t.Errorf("expected message to contain %q, got %q", tt.msgSub, tt.err.Message)
			}
		})
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(s) > 0 && containsSubstring(s, sub))
}

func containsSubstring(s, sub string) bool {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
