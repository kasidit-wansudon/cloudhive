package mfa

import (
	"strings"
	"testing"
)

func TestGenerateSecret_ReturnsKeyURLAndBackupCodes(t *testing.T) {
	svc := NewService("CloudHive")
	secret, err := svc.GenerateSecret("user@example.com")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if secret.Key == "" {
		t.Error("Key should not be empty")
	}
	if secret.URL == "" {
		t.Error("URL should not be empty")
	}
	if len(secret.BackupCodes) == 0 {
		t.Error("BackupCodes should not be empty")
	}
}

func TestBackupCodes_AreUnique(t *testing.T) {
	codes := GenerateBackupCodes(DefaultBackupCodeCount)
	seen := make(map[string]bool)
	for _, code := range codes {
		if seen[code] {
			t.Errorf("duplicate backup code found: %s", code)
		}
		seen[code] = true
	}
}

func TestBackupCodes_CorrectCount(t *testing.T) {
	counts := []int{5, 10, 15, 1}
	for _, count := range counts {
		codes := GenerateBackupCodes(count)
		if len(codes) != count {
			t.Errorf("expected %d backup codes, got %d", count, len(codes))
		}
	}
}

func TestBackupCodes_Format(t *testing.T) {
	codes := GenerateBackupCodes(10)
	for _, code := range codes {
		// Should be in XXXX-XXXX format (9 chars total with hyphen)
		if len(code) != 9 {
			t.Errorf("expected code length 9, got %d for %q", len(code), code)
		}
		if code[4] != '-' {
			t.Errorf("expected hyphen at position 4, got %q in %q", code[4], code)
		}
	}
}

func TestValidateBackupCode_MarksAsUsed(t *testing.T) {
	codes := GenerateBackupCodes(5)
	target := codes[2]

	remaining, ok := ValidateBackupCode(codes, target)
	if !ok {
		t.Fatal("expected backup code to be valid")
	}
	if len(remaining) != 4 {
		t.Errorf("expected 4 remaining codes, got %d", len(remaining))
	}

	// The used code should not be in remaining
	for _, c := range remaining {
		if strings.ToUpper(c) == strings.ToUpper(target) {
			t.Error("used code should not appear in remaining codes")
		}
	}
}

func TestBackupCode_CannotBeReused(t *testing.T) {
	codes := GenerateBackupCodes(5)
	target := codes[0]

	remaining, ok := ValidateBackupCode(codes, target)
	if !ok {
		t.Fatal("first use should succeed")
	}

	// Try to use same code again
	remaining2, ok := ValidateBackupCode(remaining, target)
	if ok {
		t.Error("reusing a backup code should fail")
	}
	if len(remaining2) != len(remaining) {
		t.Error("remaining codes should not change on failed validation")
	}
}

func TestValidateBackupCode_InvalidCode(t *testing.T) {
	codes := GenerateBackupCodes(5)
	remaining, ok := ValidateBackupCode(codes, "INVALID-CODE")
	if ok {
		t.Error("invalid code should not pass validation")
	}
	if len(remaining) != 5 {
		t.Error("codes list should be unchanged for invalid code")
	}
}

func TestSecretURL_Format(t *testing.T) {
	svc := NewService("CloudHive")
	secret, err := svc.GenerateSecret("user@example.com")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	url := secret.URL
	if !strings.HasPrefix(url, "otpauth://totp/") {
		t.Errorf("URL should start with 'otpauth://totp/', got %q", url)
	}
	if !strings.Contains(url, "CloudHive") {
		t.Errorf("URL should contain issuer 'CloudHive', got %q", url)
	}
	if !strings.Contains(url, "secret=") {
		t.Errorf("URL should contain 'secret=' param, got %q", url)
	}
	if !strings.Contains(url, "algorithm=SHA1") {
		t.Errorf("URL should contain 'algorithm=SHA1', got %q", url)
	}
	if !strings.Contains(url, "digits=6") {
		t.Errorf("URL should contain 'digits=6', got %q", url)
	}
}

func TestValidateBackupCode_CaseInsensitive(t *testing.T) {
	codes := []string{"ABCD-EFGH"}

	_, ok := ValidateBackupCode(codes, "abcd-efgh")
	if !ok {
		t.Error("backup code validation should be case insensitive")
	}
}
