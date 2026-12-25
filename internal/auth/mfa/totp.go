package mfa

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" // #nosec G505 -- TOTP (RFC 6238) uses HMAC-SHA1; authenticator apps expect it
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"
)

const (
	// DefaultDigits is the number of digits in a TOTP code.
	DefaultDigits = 6
	// DefaultPeriod is the time step in seconds for TOTP generation.
	DefaultPeriod = 30
	// DefaultSecretSize is the number of random bytes used to generate a secret.
	DefaultSecretSize = 20
	// DefaultBackupCodeCount is the default number of backup codes to generate.
	DefaultBackupCodeCount = 10
	// DefaultSkew allows codes from one time step before and after the current step.
	DefaultSkew = 1
)

// Secret holds the TOTP secret material and associated recovery codes.
type Secret struct {
	Key         string   `json:"key"`          // Base32-encoded secret key
	URL         string   `json:"url"`          // otpauth:// URI for QR code generation
	BackupCodes []string `json:"backup_codes"` // One-time-use recovery codes
}

// Service provides TOTP multi-factor authentication operations.
type Service struct {
	issuer string // Name shown in authenticator apps
	digits int
	period int
	skew   int
}

// NewService creates a new MFA service with the given issuer name.
func NewService(issuer string) *Service {
	return &Service{
		issuer: issuer,
		digits: DefaultDigits,
		period: DefaultPeriod,
		skew:   DefaultSkew,
	}
}

// GenerateSecret creates a new TOTP secret for the given user email.
// It returns the secret key, an otpauth URI suitable for QR code display,
// and a set of single-use backup codes.
func (s *Service) GenerateSecret(userEmail string) (*Secret, error) {
	key, err := generateRandomSecret(DefaultSecretSize)
	if err != nil {
		return nil, fmt.Errorf("mfa: failed to generate secret: %w", err)
	}

	otpauthURL := s.buildOTPAuthURL(key, userEmail)
	backupCodes := GenerateBackupCodes(DefaultBackupCodeCount)

	return &Secret{
		Key:         key,
		URL:         otpauthURL,
		BackupCodes: backupCodes,
	}, nil
}

// ValidateCode checks whether the provided TOTP code matches the given secret
// at the current time. It allows for clock skew by also checking adjacent periods.
func (s *Service) ValidateCode(secret, code string) bool {
	if len(code) != s.digits {
		return false
	}

	secretBytes, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(secret))
	if err != nil {
		return false
	}

	now := time.Now().Unix()
	currentCounter := now / int64(s.period)

	// Check current period and adjacent periods within the allowed skew.
	for i := -s.skew; i <= s.skew; i++ {
		counter := currentCounter + int64(i)
		expected := generateTOTP(secretBytes, counter, s.digits)
		if subtleEqual(expected, code) {
			return true
		}
	}
	return false
}

// ValidateCodeAtTime is like ValidateCode but uses an explicit timestamp.
// Useful for testing.
func (s *Service) ValidateCodeAtTime(secret, code string, t time.Time) bool {
	_, ok := s.CodeStep(secret, code, t)
	return ok
}

// CodeStep returns the time step a code belongs to. Callers that remember the last step they
// accepted can refuse a code that is used a second time.
func (s *Service) CodeStep(secret, code string, t time.Time) (step int64, ok bool) {
	if len(code) != s.digits {
		return 0, false
	}

	secretBytes, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(secret))
	if err != nil {
		return 0, false
	}

	counter := t.Unix() / int64(s.period)
	for i := s.skew; i >= -s.skew; i-- {
		step := counter + int64(i)
		if subtleEqual(generateTOTP(secretBytes, step, s.digits), code) {
			return step, true
		}
	}
	return 0, false
}

// GenerateBackupCodes creates the specified number of single-use recovery codes.
// Each code is an 8-character alphanumeric string formatted as XXXX-XXXX.
func GenerateBackupCodes(count int) []string {
	codes := make([]string, 0, count)
	for i := 0; i < count; i++ {
		code := generateBackupCode()
		codes = append(codes, code)
	}
	return codes
}

// ValidateBackupCode checks a provided code against a list of stored codes.
// If valid, it returns the remaining codes (with the used one removed) and true.
// If no match is found, the original slice and false are returned.
func ValidateBackupCode(stored []string, provided string) ([]string, bool) {
	provided = strings.TrimSpace(strings.ToUpper(provided))
	for i, code := range stored {
		if strings.ToUpper(code) == provided {
			remaining := make([]string, 0, len(stored)-1)
			remaining = append(remaining, stored[:i]...)
			remaining = append(remaining, stored[i+1:]...)
			return remaining, true
		}
	}
	return stored, false
}

// buildOTPAuthURL constructs the otpauth:// URI used by authenticator apps.
func (s *Service) buildOTPAuthURL(secret, account string) string {
	v := url.Values{}
	v.Set("secret", secret)
	v.Set("issuer", s.issuer)
	v.Set("algorithm", "SHA1")
	v.Set("digits", fmt.Sprintf("%d", s.digits))
	v.Set("period", fmt.Sprintf("%d", s.period))

	u := url.URL{
		Scheme:   "otpauth",
		Host:     "totp",
		Path:     fmt.Sprintf("/%s:%s", url.PathEscape(s.issuer), url.PathEscape(account)),
		RawQuery: v.Encode(),
	}
	return u.String()
}

// generateTOTP computes a TOTP value for the given secret, counter, and digit count.
func generateTOTP(secret []byte, counter int64, digits int) string {
	// Convert counter to big-endian 8-byte value.
	buf := make([]byte, 8)
	binary.BigEndian.PutUint64(buf, uint64(counter)) // #nosec G115 -- time step since 1970, never negative

	// Compute HMAC-SHA1.
	mac := hmac.New(sha1.New, secret)
	mac.Write(buf)
	hash := mac.Sum(nil)

	// Dynamic truncation (RFC 4226 section 5.4).
	offset := hash[len(hash)-1] & 0x0f
	truncated := binary.BigEndian.Uint32(hash[offset:offset+4]) & 0x7fffffff

	// Modulo to get the desired number of digits.
	mod := uint32(math.Pow10(digits))
	code := truncated % mod

	return fmt.Sprintf("%0*d", digits, code)
}

// generateRandomSecret produces a cryptographically random base32-encoded secret.
func generateRandomSecret(size int) (string, error) {
	b := make([]byte, size)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b), nil
}

// generateBackupCode creates a single 8-character backup code in XXXX-XXXX format.
func generateBackupCode() string {
	const charset = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789" // no O, 0, 1, I to avoid confusion
	b := make([]byte, 8)
	randBytes := make([]byte, 8)
	_, _ = rand.Read(randBytes)
	for i := range b {
		b[i] = charset[randBytes[i]%byte(len(charset))]
	}
	return string(b[:4]) + "-" + string(b[4:])
}

// subtleEqual performs a constant-time string comparison to mitigate timing attacks.
func subtleEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var result byte
	for i := 0; i < len(a); i++ {
		result |= a[i] ^ b[i]
	}
	return result == 0
}
