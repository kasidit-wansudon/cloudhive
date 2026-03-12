package isolation

import (
	"testing"
)

func TestSchemaNameGenerationFromSlug(t *testing.T) {
	iso := &SchemaIsolator{SchemaPrefix: "tenant_"}
	tests := []struct {
		slug     string
		expected string
	}{
		{"acme", "tenant_acme"},
		{"my_company", "tenant_my_company"},
		{"a123", "tenant_a123"},
	}
	for _, tt := range tests {
		got := iso.schemaName(tt.slug)
		if got != tt.expected {
			t.Errorf("schemaName(%q) = %q, want %q", tt.slug, got, tt.expected)
		}
	}
}

func TestSchemaNameCustomPrefix(t *testing.T) {
	iso := &SchemaIsolator{SchemaPrefix: "org_"}
	got := iso.schemaName("acme")
	if got != "org_acme" {
		t.Errorf("expected %q, got %q", "org_acme", got)
	}
}

func TestSearchPathFormat(t *testing.T) {
	// Verify the quoteIdent produces the expected format for search_path
	result := quoteIdent("tenant_acme")
	expected := `"tenant_acme"`
	if result != expected {
		t.Errorf("quoteIdent(%q) = %q, want %q", "tenant_acme", result, expected)
	}
}

func TestSQLInjectionPreventionInSchemaNames(t *testing.T) {
	iso := &SchemaIsolator{SchemaPrefix: "tenant_"}
	// Slugs with SQL injection attempts should be rejected by validateSlug
	malicious := []string{
		"'; DROP TABLE users; --",
		"acme; DELETE FROM",
		`acme" OR 1=1`,
		"ACME",       // uppercase not allowed
		"a",          // too short (min 2 chars after first)
		"123abc",     // must start with letter
		"-invalid",   // dash not allowed
		"a b c",      // spaces not allowed
		"a.b",        // dot not allowed
	}
	for _, slug := range malicious {
		err := iso.validateSlug(slug)
		if err == nil {
			t.Errorf("expected validateSlug(%q) to return error, got nil", slug)
		}
	}
}

func TestValidSchemaNamePattern(t *testing.T) {
	iso := &SchemaIsolator{SchemaPrefix: "tenant_"}
	// Valid slugs: start with lowercase letter, followed by lowercase alphanumeric or underscore, 2-63 chars total
	valid := []string{
		"acme",
		"my_company",
		"a1",
		"tenant123",
		"abc_def_ghi",
		"ab",
	}
	for _, slug := range valid {
		err := iso.validateSlug(slug)
		if err != nil {
			t.Errorf("expected validateSlug(%q) to succeed, got: %v", slug, err)
		}
	}
}

func TestQuoteIdentEscapesDoubleQuotes(t *testing.T) {
	// quoteIdent should escape embedded double quotes by doubling them
	input := `tenant_acme"injection`
	result := quoteIdent(input)
	expected := `"tenant_acme""injection"`
	if result != expected {
		t.Errorf("quoteIdent(%q) = %q, want %q", input, result, expected)
	}
}

func TestRowLevelIsolationAddsTenantIDCondition(t *testing.T) {
	tests := []struct {
		name       string
		query      string
		paramIndex int
		expected   string
	}{
		{
			name:       "query without WHERE clause",
			query:      "SELECT * FROM orders",
			paramIndex: 1,
			expected:   "SELECT * FROM orders WHERE tenant_id = $1",
		},
		{
			name:       "query with existing WHERE clause",
			query:      "SELECT * FROM orders WHERE status = $1",
			paramIndex: 2,
			expected:   "SELECT * FROM orders WHERE status = $1 AND tenant_id = $2",
		},
		{
			name:       "query with lowercase where",
			query:      "SELECT * FROM orders where active = true",
			paramIndex: 1,
			expected:   "SELECT * FROM orders where active = true AND tenant_id = $1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := injectTenantFilter(tt.query, tt.paramIndex)
			if result != tt.expected {
				t.Errorf("injectTenantFilter(%q, %d) = %q, want %q",
					tt.query, tt.paramIndex, result, tt.expected)
			}
		})
	}
}

func TestSlugPatternRegexp(t *testing.T) {
	// Test the pattern directly
	if !slugPattern.MatchString("ab") {
		t.Error("expected 'ab' to match slug pattern")
	}
	if slugPattern.MatchString("A") {
		t.Error("expected uppercase 'A' to not match slug pattern")
	}
	if slugPattern.MatchString("") {
		t.Error("expected empty string to not match slug pattern")
	}
	// Test max length (63 chars total: 1 first char + 62 remaining)
	longSlug := "a" + string(make([]byte, 62))
	for i := range longSlug[1:] {
		_ = i
	}
	// Create a valid long slug of exactly 63 chars
	validLong := "a"
	for len(validLong) < 63 {
		validLong += "b"
	}
	if !slugPattern.MatchString(validLong) {
		t.Errorf("expected 63-char slug to match, got no match")
	}

	// 64 chars should be too long
	tooLong := validLong + "c"
	if slugPattern.MatchString(tooLong) {
		t.Error("expected 64-char slug to not match slug pattern")
	}
}
