package jwt

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// Config holds the configuration for JWT token generation and validation.
type Config struct {
	AccessSecret  string        // Secret key used to sign access tokens
	RefreshSecret string        // Secret key used to sign refresh tokens
	AccessTTL     time.Duration // Lifetime of access tokens
	RefreshTTL    time.Duration // Lifetime of refresh tokens
	Issuer        string        // Token issuer identifier
}

// DefaultConfig returns a Config with sensible defaults.
func DefaultConfig(accessSecret, refreshSecret string) Config {
	return Config{
		AccessSecret:  accessSecret,
		RefreshSecret: refreshSecret,
		AccessTTL:     15 * time.Minute,
		RefreshTTL:    7 * 24 * time.Hour,
		Issuer:        "cloudhive",
	}
}

// TokenPair holds an access/refresh token pair returned to clients.
type TokenPair struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	ExpiresAt    time.Time `json:"expires_at"`
}

// Claims extends the standard JWT registered claims with application-specific fields.
type Claims struct {
	jwt.RegisteredClaims
	UserID      string   `json:"user_id"`
	TenantID    string   `json:"tenant_id"`
	Role        string   `json:"role"`
	Permissions []string `json:"permissions,omitempty"`
	TokenType   string   `json:"token_type"`    // "access" or "refresh"
	Version     int      `json:"ver,omitempty"` // users.token_version when the token was made
}

// Service provides JWT token generation, validation, and rotation.
type Service struct {
	config    Config
	blacklist map[string]time.Time // tokenID -> expiry
	mu        sync.RWMutex
}

// NewService creates a new JWT service with the given configuration.
func NewService(cfg Config) *Service {
	s := &Service{
		config:    cfg,
		blacklist: make(map[string]time.Time),
	}
	go s.cleanupBlacklist()
	return s
}

// GenerateTokenPair creates a new access/refresh token pair for the given user.
func (s *Service) GenerateTokenPair(userID, tenantID, role string, permissions []string) (*TokenPair, error) {
	return s.GenerateVersionedPair(userID, tenantID, role, permissions, 0)
}

// GenerateVersionedPair is GenerateTokenPair with a version the caller compares with the user's
// current one, so that all tokens of a user can be ended at once.
func (s *Service) GenerateVersionedPair(userID, tenantID, role string, permissions []string, version int) (*TokenPair, error) {
	now := time.Now()
	accessID, err := generateTokenID()
	if err != nil {
		return nil, fmt.Errorf("jwt: failed to generate access token id: %w", err)
	}
	refreshID, err := generateTokenID()
	if err != nil {
		return nil, fmt.Errorf("jwt: failed to generate refresh token id: %w", err)
	}

	accessExpiry := now.Add(s.config.AccessTTL)
	accessClaims := Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        accessID,
			Issuer:    s.config.Issuer,
			Subject:   userID,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(accessExpiry),
			NotBefore: jwt.NewNumericDate(now),
		},
		UserID:      userID,
		TenantID:    tenantID,
		Role:        role,
		Permissions: permissions,
		TokenType:   "access",
		Version:     version,
	}

	accessToken, err := s.signToken(accessClaims, s.config.AccessSecret)
	if err != nil {
		return nil, fmt.Errorf("jwt: failed to sign access token: %w", err)
	}

	refreshExpiry := now.Add(s.config.RefreshTTL)
	refreshClaims := Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        refreshID,
			Issuer:    s.config.Issuer,
			Subject:   userID,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(refreshExpiry),
			NotBefore: jwt.NewNumericDate(now),
		},
		UserID:    userID,
		TenantID:  tenantID,
		Role:      role,
		TokenType: "refresh",
		Version:   version,
	}

	refreshToken, err := s.signToken(refreshClaims, s.config.RefreshSecret)
	if err != nil {
		return nil, fmt.Errorf("jwt: failed to sign refresh token: %w", err)
	}

	return &TokenPair{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		ExpiresAt:    accessExpiry,
	}, nil
}

// ValidateAccessToken parses and validates an access token string, returning its claims.
func (s *Service) ValidateAccessToken(tokenStr string) (*Claims, error) {
	claims, err := s.parseToken(tokenStr, s.config.AccessSecret)
	if err != nil {
		return nil, fmt.Errorf("jwt: invalid access token: %w", err)
	}
	if claims.TokenType != "access" {
		return nil, fmt.Errorf("jwt: token is not an access token")
	}
	if s.IsBlacklisted(claims.ID) {
		return nil, fmt.Errorf("jwt: token has been revoked")
	}
	return claims, nil
}

// ValidateRefreshToken parses and validates a refresh token string, returning its claims.
func (s *Service) ValidateRefreshToken(tokenStr string) (*Claims, error) {
	claims, err := s.parseToken(tokenStr, s.config.RefreshSecret)
	if err != nil {
		return nil, fmt.Errorf("jwt: invalid refresh token: %w", err)
	}
	if claims.TokenType != "refresh" {
		return nil, fmt.Errorf("jwt: token is not a refresh token")
	}
	if s.IsBlacklisted(claims.ID) {
		return nil, fmt.Errorf("jwt: refresh token has been revoked")
	}
	return claims, nil
}

// RefreshTokenPair validates the given refresh token, blacklists it, and issues
// a new token pair (refresh token rotation).
func (s *Service) RefreshTokenPair(refreshTokenStr string) (*TokenPair, error) {
	claims, err := s.ValidateRefreshToken(refreshTokenStr)
	if err != nil {
		return nil, fmt.Errorf("jwt: cannot refresh: %w", err)
	}

	// Blacklist the old refresh token to prevent reuse.
	s.BlacklistToken(claims.ID, claims.ExpiresAt.Time)

	// Issue a fresh token pair with the same identity claims.
	return s.GenerateTokenPair(claims.UserID, claims.TenantID, claims.Role, claims.Permissions)
}

// BlacklistToken adds a token ID to the in-memory blacklist until its expiry.
func (s *Service) BlacklistToken(tokenID string, expiresAt time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.blacklist[tokenID] = expiresAt
}

// IsBlacklisted checks whether a token ID has been revoked.
func (s *Service) IsBlacklisted(tokenID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, exists := s.blacklist[tokenID]
	return exists
}

// RevokeAllForUser is a convenience wrapper that blacklists a specific token ID.
// In a production system this would iterate over a persistent store; here we
// demonstrate the pattern by accepting the token ID directly.
func (s *Service) RevokeAllForUser(tokenID string) {
	s.BlacklistToken(tokenID, time.Now().Add(s.config.RefreshTTL))
}

// ExtractUnverifiedClaims extracts claims from a token without validating the
// signature. Useful for reading the token ID before deciding whether to validate.
func (s *Service) ExtractUnverifiedClaims(tokenStr string) (*Claims, error) {
	parser := jwt.NewParser()
	claims := &Claims{}
	_, _, err := parser.ParseUnverified(tokenStr, claims)
	if err != nil {
		return nil, fmt.Errorf("jwt: failed to parse unverified token: %w", err)
	}
	return claims, nil
}

// signToken creates a signed JWT string from the given claims and secret.
func (s *Service) signToken(claims Claims, secret string) (string, error) {
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString([]byte(secret))
	if err != nil {
		return "", err
	}
	return signed, nil
}

// parseToken parses a JWT string and returns the validated claims.
func (s *Service) parseToken(tokenStr, secret string) (*Claims, error) {
	claims := &Claims{}
	token, err := jwt.ParseWithClaims(tokenStr, claims, func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("jwt: unexpected signing method %v", t.Header["alg"])
		}
		return []byte(secret), nil
	})
	if err != nil {
		return nil, err
	}
	if !token.Valid {
		return nil, fmt.Errorf("jwt: token is not valid")
	}
	return claims, nil
}

// cleanupBlacklist periodically removes expired entries from the blacklist.
func (s *Service) cleanupBlacklist() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		s.mu.Lock()
		now := time.Now()
		for id, exp := range s.blacklist {
			if now.After(exp) {
				delete(s.blacklist, id)
			}
		}
		s.mu.Unlock()
	}
}

// generateTokenID produces a cryptographically random 16-byte hex string.
func generateTokenID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
