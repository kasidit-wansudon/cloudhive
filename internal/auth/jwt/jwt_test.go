package jwt

import (
	"strings"
	"testing"
	"time"
)

func newTestService() *Service {
	cfg := Config{
		AccessSecret:  "test-access-secret-key-32bytes!!",
		RefreshSecret: "test-refresh-secret-key-32bytes!",
		AccessTTL:     15 * time.Minute,
		RefreshTTL:    7 * 24 * time.Hour,
		Issuer:        "cloudhive-test",
	}
	return NewService(cfg)
}

func TestGenerateTokenPair_ReturnsBothTokens(t *testing.T) {
	svc := newTestService()
	pair, err := svc.GenerateTokenPair("user-1", "tenant-1", "admin", []string{"read", "write"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if pair.AccessToken == "" {
		t.Error("access token should not be empty")
	}
	if pair.RefreshToken == "" {
		t.Error("refresh token should not be empty")
	}
	if pair.ExpiresAt.IsZero() {
		t.Error("ExpiresAt should not be zero")
	}
	if pair.AccessToken == pair.RefreshToken {
		t.Error("access and refresh tokens should differ")
	}
}

func TestAccessToken_ContainsCorrectClaims(t *testing.T) {
	svc := newTestService()
	pair, err := svc.GenerateTokenPair("user-42", "tenant-7", "editor", []string{"read", "write"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	claims, err := svc.ValidateAccessToken(pair.AccessToken)
	if err != nil {
		t.Fatalf("failed to validate access token: %v", err)
	}

	if claims.UserID != "user-42" {
		t.Errorf("expected UserID 'user-42', got %q", claims.UserID)
	}
	if claims.TenantID != "tenant-7" {
		t.Errorf("expected TenantID 'tenant-7', got %q", claims.TenantID)
	}
	if claims.Role != "editor" {
		t.Errorf("expected Role 'editor', got %q", claims.Role)
	}
	if claims.TokenType != "access" {
		t.Errorf("expected TokenType 'access', got %q", claims.TokenType)
	}
	if len(claims.Permissions) != 2 {
		t.Errorf("expected 2 permissions, got %d", len(claims.Permissions))
	}
	if claims.Issuer != "cloudhive-test" {
		t.Errorf("expected Issuer 'cloudhive-test', got %q", claims.Issuer)
	}
}

func TestExpiredToken_FailsValidation(t *testing.T) {
	cfg := Config{
		AccessSecret:  "test-access-secret-key-32bytes!!",
		RefreshSecret: "test-refresh-secret-key-32bytes!",
		AccessTTL:     -1 * time.Hour, // already expired
		RefreshTTL:    7 * 24 * time.Hour,
		Issuer:        "cloudhive-test",
	}
	svc := NewService(cfg)

	pair, err := svc.GenerateTokenPair("user-1", "tenant-1", "admin", nil)
	if err != nil {
		t.Fatalf("unexpected error generating token: %v", err)
	}

	_, err = svc.ValidateAccessToken(pair.AccessToken)
	if err == nil {
		t.Error("expected error validating expired access token")
	}
}

func TestInvalidToken_FailsValidation(t *testing.T) {
	svc := newTestService()

	_, err := svc.ValidateAccessToken("totally.invalid.token")
	if err == nil {
		t.Error("expected error for invalid token string")
	}
}

func TestRefreshTokenRotation_ReturnsNewPair(t *testing.T) {
	svc := newTestService()
	original, err := svc.GenerateTokenPair("user-1", "tenant-1", "admin", []string{"all"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	rotated, err := svc.RefreshTokenPair(original.RefreshToken)
	if err != nil {
		t.Fatalf("unexpected error refreshing: %v", err)
	}

	if rotated.AccessToken == original.AccessToken {
		t.Error("rotated access token should differ from original")
	}
	if rotated.RefreshToken == original.RefreshToken {
		t.Error("rotated refresh token should differ from original")
	}

	// Old refresh token should now be blacklisted
	_, err = svc.RefreshTokenPair(original.RefreshToken)
	if err == nil {
		t.Error("expected error reusing old refresh token after rotation")
	}
}

func TestBlacklistedToken_Rejected(t *testing.T) {
	svc := newTestService()
	pair, err := svc.GenerateTokenPair("user-1", "tenant-1", "admin", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Extract the token ID to blacklist it
	claims, err := svc.ValidateAccessToken(pair.AccessToken)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	svc.BlacklistToken(claims.ID, time.Now().Add(1*time.Hour))

	_, err = svc.ValidateAccessToken(pair.AccessToken)
	if err == nil {
		t.Error("expected error for blacklisted token")
	}
	if !strings.Contains(err.Error(), "revoked") {
		t.Errorf("expected revoked error message, got: %v", err)
	}
}

func TestClaimsExtraction_Works(t *testing.T) {
	svc := newTestService()
	pair, err := svc.GenerateTokenPair("user-99", "tenant-5", "viewer", []string{"read"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	claims, err := svc.ExtractUnverifiedClaims(pair.AccessToken)
	if err != nil {
		t.Fatalf("unexpected error extracting claims: %v", err)
	}
	if claims.UserID != "user-99" {
		t.Errorf("expected UserID 'user-99', got %q", claims.UserID)
	}
	if claims.TenantID != "tenant-5" {
		t.Errorf("expected TenantID 'tenant-5', got %q", claims.TenantID)
	}
}

func TestDifferentSecrets_DontCrossValidate(t *testing.T) {
	svc1 := newTestService()
	svc2 := NewService(Config{
		AccessSecret:  "completely-different-secret-key!!",
		RefreshSecret: "completely-different-refresh-key!",
		AccessTTL:     15 * time.Minute,
		RefreshTTL:    7 * 24 * time.Hour,
		Issuer:        "cloudhive-test",
	})

	pair, err := svc1.GenerateTokenPair("user-1", "tenant-1", "admin", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	_, err = svc2.ValidateAccessToken(pair.AccessToken)
	if err == nil {
		t.Error("expected error validating token with different secret")
	}
}

func TestValidateRefreshToken_RejectsAccessToken(t *testing.T) {
	svc := newTestService()
	pair, err := svc.GenerateTokenPair("user-1", "tenant-1", "admin", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Access token validated as refresh should fail (different secret)
	_, err = svc.ValidateRefreshToken(pair.AccessToken)
	if err == nil {
		t.Error("expected error validating access token as refresh token")
	}
}

func TestValidateAccessToken_RejectsRefreshToken(t *testing.T) {
	svc := newTestService()
	pair, err := svc.GenerateTokenPair("user-1", "tenant-1", "admin", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Refresh token validated as access should fail (different secret)
	_, err = svc.ValidateAccessToken(pair.RefreshToken)
	if err == nil {
		t.Error("expected error validating refresh token as access token")
	}
}

func TestDefaultConfig(t *testing.T) {
	cfg := DefaultConfig("acc-secret", "ref-secret")
	if cfg.AccessSecret != "acc-secret" {
		t.Errorf("expected access secret 'acc-secret', got %q", cfg.AccessSecret)
	}
	if cfg.RefreshSecret != "ref-secret" {
		t.Errorf("expected refresh secret 'ref-secret', got %q", cfg.RefreshSecret)
	}
	if cfg.AccessTTL != 15*time.Minute {
		t.Errorf("expected 15m access TTL, got %v", cfg.AccessTTL)
	}
	if cfg.Issuer != "cloudhive" {
		t.Errorf("expected issuer 'cloudhive', got %q", cfg.Issuer)
	}
}

func TestRevokeAllForUser(t *testing.T) {
	svc := newTestService()
	pair, err := svc.GenerateTokenPair("user-1", "tenant-1", "admin", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	claims, err := svc.ValidateAccessToken(pair.AccessToken)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	svc.RevokeAllForUser(claims.ID)

	if !svc.IsBlacklisted(claims.ID) {
		t.Error("token should be blacklisted after RevokeAllForUser")
	}
}
