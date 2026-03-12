// Package validator provides request validation for CloudHive using
// go-playground/validator. It registers custom validation rules, returns
// structured error maps, and offers HTTP framework integration helpers.
package validator

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"unicode/utf8"

	playgroundValidator "github.com/go-playground/validator/v10"
)

// ValidationError holds per-field validation errors returned to callers.
type ValidationError struct {
	Field   string `json:"field"`
	Tag     string `json:"tag"`
	Value   string `json:"value,omitempty"`
	Message string `json:"message"`
}

// ValidationErrors is a map from field name to the list of errors for that
// field. It implements the error interface so it can be returned directly.
type ValidationErrors map[string][]ValidationError

func (ve ValidationErrors) Error() string {
	count := 0
	for _, errs := range ve {
		count += len(errs)
	}
	return fmt.Sprintf("validation failed: %d error(s)", count)
}

// HasErrors returns true if there is at least one validation error.
func (ve ValidationErrors) HasErrors() bool {
	return len(ve) > 0
}

// Validator wraps go-playground/validator with custom rules and helpers.
type Validator struct {
	v *playgroundValidator.Validate
}

// Pre-compiled regexes for custom validators.
var (
	slugRegex     = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	phoneRegex    = regexp.MustCompile(`^\+?[1-9]\d{1,14}$`)                           // E.164-ish
	currencyRegex = regexp.MustCompile(`^[A-Z]{3}$`)                                    // ISO 4217
	uuidRegex     = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

// New creates a Validator with all custom validation rules registered.
func New() (*Validator, error) {
	v := playgroundValidator.New()

	// Use the JSON tag name for field names in error messages so that
	// clients see the same names they send.
	v.RegisterTagNameFunc(func(fld reflect.StructField) string {
		name := strings.SplitN(fld.Tag.Get("json"), ",", 2)[0]
		if name == "-" || name == "" {
			return fld.Name
		}
		return name
	})

	// Register custom validators.
	customs := map[string]playgroundValidator.Func{
		"slug":         validateSlug,
		"phone":        validatePhone,
		"currency":     validateCurrency,
		"url_or_empty": validateURLOrEmpty,
		"safe_string":  validateSafeString,
		"uuid_v4":      validateUUIDv4,
	}

	for tag, fn := range customs {
		if err := v.RegisterValidation(tag, fn); err != nil {
			return nil, fmt.Errorf("validator: register %q: %w", tag, err)
		}
	}

	return &Validator{v: v}, nil
}

// Validate checks the given struct against its validation tags and returns
// a structured error map. If there are no errors the returned map is nil.
func (val *Validator) Validate(s interface{}) ValidationErrors {
	err := val.v.Struct(s)
	if err == nil {
		return nil
	}

	fieldErrors, ok := err.(playgroundValidator.ValidationErrors)
	if !ok {
		// Unexpected error type; wrap it as a generic error.
		return ValidationErrors{
			"_": {{Field: "_", Tag: "unknown", Message: err.Error()}},
		}
	}

	result := make(ValidationErrors)
	for _, fe := range fieldErrors {
		field := fe.Field()
		result[field] = append(result[field], ValidationError{
			Field:   field,
			Tag:     fe.Tag(),
			Value:   fmt.Sprintf("%v", fe.Value()),
			Message: messageForTag(fe),
		})
	}

	return result
}

// ValidateVar validates a single variable against a tag string.
func (val *Validator) ValidateVar(field interface{}, tag string) error {
	return val.v.Var(field, tag)
}

// messageForTag returns a human-readable error message for common tags.
func messageForTag(fe playgroundValidator.FieldError) string {
	switch fe.Tag() {
	case "required":
		return fmt.Sprintf("%s is required", fe.Field())
	case "email":
		return fmt.Sprintf("%s must be a valid email address", fe.Field())
	case "min":
		return fmt.Sprintf("%s must be at least %s characters", fe.Field(), fe.Param())
	case "max":
		return fmt.Sprintf("%s must be at most %s characters", fe.Field(), fe.Param())
	case "gte":
		return fmt.Sprintf("%s must be greater than or equal to %s", fe.Field(), fe.Param())
	case "lte":
		return fmt.Sprintf("%s must be less than or equal to %s", fe.Field(), fe.Param())
	case "oneof":
		return fmt.Sprintf("%s must be one of [%s]", fe.Field(), fe.Param())
	case "slug":
		return fmt.Sprintf("%s must be a valid slug (lowercase alphanumeric with hyphens)", fe.Field())
	case "phone":
		return fmt.Sprintf("%s must be a valid phone number in E.164 format", fe.Field())
	case "currency":
		return fmt.Sprintf("%s must be a valid ISO 4217 currency code", fe.Field())
	case "url_or_empty":
		return fmt.Sprintf("%s must be a valid URL or empty", fe.Field())
	case "url":
		return fmt.Sprintf("%s must be a valid URL", fe.Field())
	case "uuid_v4":
		return fmt.Sprintf("%s must be a valid UUID v4", fe.Field())
	case "safe_string":
		return fmt.Sprintf("%s contains invalid characters", fe.Field())
	case "len":
		return fmt.Sprintf("%s must be exactly %s characters", fe.Field(), fe.Param())
	case "alphanum":
		return fmt.Sprintf("%s must contain only alphanumeric characters", fe.Field())
	default:
		return fmt.Sprintf("%s failed on tag %s", fe.Field(), fe.Tag())
	}
}

// --- Custom validation functions ---

func validateSlug(fl playgroundValidator.FieldLevel) bool {
	s := fl.Field().String()
	if s == "" {
		return false
	}
	if len(s) > 128 {
		return false
	}
	return slugRegex.MatchString(s)
}

func validatePhone(fl playgroundValidator.FieldLevel) bool {
	return phoneRegex.MatchString(fl.Field().String())
}

func validateCurrency(fl playgroundValidator.FieldLevel) bool {
	return currencyRegex.MatchString(fl.Field().String())
}

func validateURLOrEmpty(fl playgroundValidator.FieldLevel) bool {
	s := fl.Field().String()
	if s == "" {
		return true
	}
	u, err := url.ParseRequestURI(s)
	if err != nil {
		return false
	}
	return u.Scheme == "http" || u.Scheme == "https"
}

func validateSafeString(fl playgroundValidator.FieldLevel) bool {
	s := fl.Field().String()
	if !utf8.ValidString(s) {
		return false
	}
	// Reject common injection characters.
	for _, ch := range s {
		if ch == '<' || ch == '>' || ch == '\x00' {
			return false
		}
	}
	return true
}

func validateUUIDv4(fl playgroundValidator.FieldLevel) bool {
	return uuidRegex.MatchString(strings.ToLower(fl.Field().String()))
}

// --- HTTP helpers ---

// BindAndValidate decodes a JSON request body into dest and validates it.
// On validation failure it writes a 422 JSON response with structured errors
// and returns the validation errors. On decode failure it writes a 400 response.
// Returns nil when the request is valid.
func (val *Validator) BindAndValidate(w http.ResponseWriter, r *http.Request, dest interface{}) ValidationErrors {
	if r.Body == nil {
		writeJSONError(w, http.StatusBadRequest, "request body is required")
		return ValidationErrors{"_": {{Field: "_", Tag: "body", Message: "request body is required"}}}
	}

	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(dest); err != nil {
		msg := "invalid JSON: " + err.Error()
		writeJSONError(w, http.StatusBadRequest, msg)
		return ValidationErrors{"_": {{Field: "_", Tag: "json", Message: msg}}}
	}

	errs := val.Validate(dest)
	if errs != nil {
		writeValidationErrors(w, errs)
		return errs
	}

	return nil
}

// ErrorResponse is the standard error envelope returned by HTTP endpoints.
type ErrorResponse struct {
	Status  int              `json:"status"`
	Message string           `json:"message"`
	Errors  ValidationErrors `json:"errors,omitempty"`
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	resp := ErrorResponse{Status: status, Message: msg}
	_ = json.NewEncoder(w).Encode(resp)
}

func writeValidationErrors(w http.ResponseWriter, errs ValidationErrors) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnprocessableEntity)
	resp := ErrorResponse{
		Status:  http.StatusUnprocessableEntity,
		Message: "validation failed",
		Errors:  errs,
	}
	_ = json.NewEncoder(w).Encode(resp)
}

// MustNew is like New but panics on error. Suitable for package-level
// initialisation where failure is unrecoverable.
func MustNew() *Validator {
	v, err := New()
	if err != nil {
		panic(fmt.Sprintf("validator: %v", err))
	}
	return v
}

// RegisterCustom allows callers to register additional custom validation
// rules after construction.
func (val *Validator) RegisterCustom(tag string, fn playgroundValidator.Func) error {
	if err := val.v.RegisterValidation(tag, fn); err != nil {
		return fmt.Errorf("validator: register %q: %w", tag, err)
	}
	return nil
}

// Underlying returns the raw go-playground validator for advanced use.
func (val *Validator) Underlying() *playgroundValidator.Validate {
	return val.v
}
