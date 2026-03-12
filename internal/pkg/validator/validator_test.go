package validator

import (
	"testing"
)

type testStruct struct {
	Name  string `json:"name" validate:"required,min=2"`
	Email string `json:"email" validate:"required,email"`
	Slug  string `json:"slug" validate:"omitempty,slug"`
	Phone string `json:"phone" validate:"omitempty,phone"`
}

func mustNewValidator(t *testing.T) *Validator {
	t.Helper()
	v, err := New()
	if err != nil {
		t.Fatalf("failed to create validator: %v", err)
	}
	return v
}

func TestValidStruct_Passes(t *testing.T) {
	v := mustNewValidator(t)
	s := testStruct{Name: "Alice", Email: "alice@example.com"}
	errs := v.Validate(s)
	if errs != nil {
		t.Errorf("expected no errors for valid struct, got %v", errs)
	}
}

func TestMissingRequiredField_Fails(t *testing.T) {
	v := mustNewValidator(t)
	s := testStruct{Name: "", Email: "alice@example.com"}
	errs := v.Validate(s)
	if errs == nil {
		t.Fatal("expected validation errors for missing required name")
	}
	if _, ok := errs["name"]; !ok {
		t.Error("expected error on field 'name'")
	}
}

func TestInvalidEmail_Fails(t *testing.T) {
	v := mustNewValidator(t)
	s := testStruct{Name: "Alice", Email: "not-an-email"}
	errs := v.Validate(s)
	if errs == nil {
		t.Fatal("expected validation errors for invalid email")
	}
	if _, ok := errs["email"]; !ok {
		t.Error("expected error on field 'email'")
	}
}

func TestSlugValidation(t *testing.T) {
	v := mustNewValidator(t)

	tests := []struct {
		name    string
		slug    string
		wantErr bool
	}{
		{"valid slug", "my-tenant", false},
		{"valid numeric", "tenant123", false},
		{"valid simple", "acme", false},
		{"uppercase invalid", "My-Tenant", true},
		{"spaces invalid", "my tenant", true},
		{"trailing hyphen", "tenant-", true},
		{"leading hyphen", "-tenant", true},
		{"double hyphen", "my--tenant", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := testStruct{Name: "Test", Email: "t@t.com", Slug: tt.slug}
			errs := v.Validate(s)
			hasErr := errs != nil && len(errs["slug"]) > 0
			if hasErr != tt.wantErr {
				t.Errorf("slug=%q: wantErr=%v, gotErr=%v (errs=%v)", tt.slug, tt.wantErr, hasErr, errs)
			}
		})
	}
}

func TestPhoneValidation(t *testing.T) {
	v := mustNewValidator(t)

	tests := []struct {
		name    string
		phone   string
		wantErr bool
	}{
		{"valid E164", "+14155551234", false},
		{"valid no plus", "14155551234", false},
		{"too short", "+1", true},
		{"letters", "+1abc", true},
		{"empty allowed (omitempty)", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := testStruct{Name: "Test", Email: "t@t.com", Phone: tt.phone}
			errs := v.Validate(s)
			hasErr := errs != nil && len(errs["phone"]) > 0
			if hasErr != tt.wantErr {
				t.Errorf("phone=%q: wantErr=%v, gotErr=%v (errs=%v)", tt.phone, tt.wantErr, hasErr, errs)
			}
		})
	}
}

func TestValidationErrorFormat_ReturnsFieldMap(t *testing.T) {
	v := mustNewValidator(t)
	s := testStruct{Name: "", Email: "bad"}
	errs := v.Validate(s)
	if errs == nil {
		t.Fatal("expected validation errors")
	}

	// Should have errors for both name and email
	if _, ok := errs["name"]; !ok {
		t.Error("expected error map to contain 'name'")
	}
	if _, ok := errs["email"]; !ok {
		t.Error("expected error map to contain 'email'")
	}

	// Check error interface
	errStr := errs.Error()
	if errStr == "" {
		t.Error("Error() should return non-empty string")
	}
	if !errs.HasErrors() {
		t.Error("HasErrors should return true")
	}
}

func TestValidationErrors_HasErrors_FalseWhenNil(t *testing.T) {
	v := mustNewValidator(t)
	s := testStruct{Name: "Alice", Email: "alice@example.com"}
	errs := v.Validate(s)
	if errs != nil && errs.HasErrors() {
		t.Error("HasErrors should be false for valid struct")
	}
}

func TestMustNew_DoesNotPanic(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("MustNew panicked: %v", r)
		}
	}()
	v := MustNew()
	if v == nil {
		t.Error("MustNew returned nil")
	}
}
