package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"time"

	authjwt "github.com/kasidit-wansudon/cloudhive/internal/auth/jwt"
	"github.com/kasidit-wansudon/cloudhive/internal/auth/mfa"
	"github.com/kasidit-wansudon/cloudhive/internal/auth/oauth"
	apperrors "github.com/kasidit-wansudon/cloudhive/internal/pkg/errors"

	"golang.org/x/crypto/bcrypt"
)

// User represents a registered user in the system.
type User struct {
	ID           string    `json:"id"`
	Email        string    `json:"email"`
	Name         string    `json:"name"`
	PasswordHash string    `json:"-"`
	TenantID     string    `json:"tenant_id"`
	Role         string    `json:"role"`
	Permissions  []string  `json:"permissions,omitempty"`
	MFAEnabled   bool      `json:"mfa_enabled"`
	MFASecret    string    `json:"-"`
	BackupCodes  []string  `json:"-"`
	Provider     string    `json:"provider,omitempty"`
	ProviderID   string    `json:"provider_id,omitempty"`
	AvatarURL    string    `json:"avatar_url,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// RegisterInput holds the data required to register a new user.
type RegisterInput struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Name     string `json:"name"`
	TenantID string `json:"tenant_id"`
}

// LoginInput holds the data required to authenticate a user.
type LoginInput struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// MFASetupResult is returned when a user enables MFA.
type MFASetupResult struct {
	Secret      string   `json:"secret"`
	QRCodeURL   string   `json:"qr_code_url"`
	BackupCodes []string `json:"backup_codes"`
}

// PasswordResetRequest holds data for initiating a password reset.
type PasswordResetRequest struct {
	Email string `json:"email"`
}

// PasswordResetConfirm holds data for completing a password reset.
type PasswordResetConfirm struct {
	Token       string `json:"token"`
	NewPassword string `json:"new_password"`
}

// UserStore defines the persistence interface the auth service requires.
type UserStore interface {
	CreateUser(ctx context.Context, user *User) error
	GetUserByEmail(ctx context.Context, email string) (*User, error)
	GetUserByID(ctx context.Context, id string) (*User, error)
	GetUserByProvider(ctx context.Context, provider, providerID string) (*User, error)
	UpdateUser(ctx context.Context, user *User) error
	StoreResetToken(ctx context.Context, userID, token string, expiresAt time.Time) error
	GetResetToken(ctx context.Context, token string) (userID string, err error)
	DeleteResetToken(ctx context.Context, token string) error
}

// CacheStore defines an optional caching layer for tokens and sessions.
type CacheStore interface {
	Set(ctx context.Context, key string, value interface{}, ttl time.Duration) error
	Get(ctx context.Context, key string) (string, error)
	Delete(ctx context.Context, key string) error
}

// AuthService provides the core authentication business logic.
type AuthService struct {
	store       UserStore
	cache       CacheStore
	jwtService  *authjwt.Service
	mfaService  *mfa.Service
	oauthReg    *oauth.Registry
	bcryptCost  int
	resetTTL    time.Duration
}

// NewAuthService creates a new authentication service with the given dependencies.
func NewAuthService(store UserStore, cache CacheStore, jwtSvc *authjwt.Service, mfaSvc *mfa.Service, oauthReg *oauth.Registry) *AuthService {
	return &AuthService{
		store:      store,
		cache:      cache,
		jwtService: jwtSvc,
		mfaService: mfaSvc,
		oauthReg:   oauthReg,
		bcryptCost: bcrypt.DefaultCost,
		resetTTL:   1 * time.Hour,
	}
}

// Register creates a new user account with the given credentials.
func (s *AuthService) Register(ctx context.Context, input RegisterInput) (*User, error) {
	if err := validateRegistration(input); err != nil {
		return nil, err
	}

	existing, _ := s.store.GetUserByEmail(ctx, input.Email)
	if existing != nil {
		return nil, apperrors.Conflict("a user with this email already exists")
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(input.Password), s.bcryptCost)
	if err != nil {
		return nil, apperrors.Internal("failed to hash password").WithError(err)
	}

	now := time.Now()
	user := &User{
		ID:           generateID(),
		Email:        input.Email,
		Name:         input.Name,
		PasswordHash: string(hash),
		TenantID:     input.TenantID,
		Role:         "member",
		Permissions:  []string{},
		MFAEnabled:   false,
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	if err := s.store.CreateUser(ctx, user); err != nil {
		return nil, apperrors.Internal("failed to create user").WithError(err)
	}

	return user, nil
}

// Login authenticates a user with email and password and returns a token pair.
// If MFA is enabled, a limited-scope token is returned that requires MFA verification.
func (s *AuthService) Login(ctx context.Context, input LoginInput) (*authjwt.TokenPair, error) {
	if input.Email == "" || input.Password == "" {
		return nil, apperrors.BadRequest("email and password are required")
	}

	user, err := s.store.GetUserByEmail(ctx, input.Email)
	if err != nil || user == nil {
		return nil, apperrors.Unauthorized("invalid email or password")
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(input.Password)); err != nil {
		return nil, apperrors.Unauthorized("invalid email or password")
	}

	if user.MFAEnabled {
		// Issue a short-lived token that only grants MFA verification.
		return s.jwtService.GenerateTokenPair(user.ID, user.TenantID, "mfa_pending", nil)
	}

	return s.jwtService.GenerateTokenPair(user.ID, user.TenantID, user.Role, user.Permissions)
}

// OAuthLogin authenticates or registers a user via an OAuth provider.
func (s *AuthService) OAuthLogin(ctx context.Context, providerName, code string) (*authjwt.TokenPair, error) {
	provider, err := s.oauthReg.Get(providerName)
	if err != nil {
		return nil, apperrors.BadRequest("unsupported OAuth provider")
	}

	token, err := provider.Exchange(ctx, code)
	if err != nil {
		return nil, apperrors.Internal("OAuth token exchange failed").WithError(err)
	}

	userInfo, err := provider.GetUserInfo(ctx, token)
	if err != nil {
		return nil, apperrors.Internal("failed to retrieve user info from provider").WithError(err)
	}

	// Try to find an existing user linked to this provider.
	user, _ := s.store.GetUserByProvider(ctx, userInfo.Provider, userInfo.ProviderID)
	if user == nil {
		// Try to link by email.
		user, _ = s.store.GetUserByEmail(ctx, userInfo.Email)
		if user == nil {
			// Auto-register.
			now := time.Now()
			user = &User{
				ID:         generateID(),
				Email:      userInfo.Email,
				Name:       userInfo.Name,
				AvatarURL:  userInfo.AvatarURL,
				Provider:   userInfo.Provider,
				ProviderID: userInfo.ProviderID,
				Role:       "member",
				CreatedAt:  now,
				UpdatedAt:  now,
			}
			if err := s.store.CreateUser(ctx, user); err != nil {
				return nil, apperrors.Internal("failed to create OAuth user").WithError(err)
			}
		} else {
			// Link provider to existing email account.
			user.Provider = userInfo.Provider
			user.ProviderID = userInfo.ProviderID
			if user.AvatarURL == "" {
				user.AvatarURL = userInfo.AvatarURL
			}
			user.UpdatedAt = time.Now()
			_ = s.store.UpdateUser(ctx, user)
		}
	}

	return s.jwtService.GenerateTokenPair(user.ID, user.TenantID, user.Role, user.Permissions)
}

// RefreshToken validates a refresh token and issues a new rotated token pair.
func (s *AuthService) RefreshToken(refreshToken string) (*authjwt.TokenPair, error) {
	pair, err := s.jwtService.RefreshTokenPair(refreshToken)
	if err != nil {
		return nil, apperrors.Unauthorized("invalid or expired refresh token")
	}
	return pair, nil
}

// Logout revokes the given token so it can no longer be used.
func (s *AuthService) Logout(tokenID string) {
	s.jwtService.RevokeAllForUser(tokenID)
}

// SetupMFA generates a new TOTP secret for the user and returns setup information.
func (s *AuthService) SetupMFA(ctx context.Context, userID string) (*MFASetupResult, error) {
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil || user == nil {
		return nil, apperrors.NotFound("user")
	}

	if user.MFAEnabled {
		return nil, apperrors.Conflict("MFA is already enabled for this account")
	}

	secret, err := s.mfaService.GenerateSecret(user.Email)
	if err != nil {
		return nil, apperrors.Internal("failed to generate MFA secret").WithError(err)
	}

	// Persist the secret (not yet activated) so it can be verified.
	user.MFASecret = secret.Key
	user.BackupCodes = secret.BackupCodes
	user.UpdatedAt = time.Now()
	if err := s.store.UpdateUser(ctx, user); err != nil {
		return nil, apperrors.Internal("failed to save MFA secret").WithError(err)
	}

	return &MFASetupResult{
		Secret:      secret.Key,
		QRCodeURL:   secret.URL,
		BackupCodes: secret.BackupCodes,
	}, nil
}

// VerifyMFA validates a TOTP code and, if this is the first verification,
// permanently enables MFA on the account. It returns a full-privilege token pair.
func (s *AuthService) VerifyMFA(ctx context.Context, userID, code string) (*authjwt.TokenPair, error) {
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil || user == nil {
		return nil, apperrors.NotFound("user")
	}

	if user.MFASecret == "" {
		return nil, apperrors.BadRequest("MFA has not been set up for this account")
	}

	if !s.mfaService.ValidateCode(user.MFASecret, code) {
		// Try backup codes.
		remaining, valid := mfa.ValidateBackupCode(user.BackupCodes, code)
		if !valid {
			return nil, apperrors.Unauthorized("invalid MFA code")
		}
		user.BackupCodes = remaining
	}

	// Activate MFA if not already enabled (first-time confirmation).
	if !user.MFAEnabled {
		user.MFAEnabled = true
		user.UpdatedAt = time.Now()
		if err := s.store.UpdateUser(ctx, user); err != nil {
			return nil, apperrors.Internal("failed to enable MFA").WithError(err)
		}
	}

	return s.jwtService.GenerateTokenPair(user.ID, user.TenantID, user.Role, user.Permissions)
}

// ResetPassword initiates a password reset by generating a token for the given email.
func (s *AuthService) ResetPassword(ctx context.Context, email string) error {
	user, err := s.store.GetUserByEmail(ctx, email)
	if err != nil || user == nil {
		// Do not reveal whether the email exists.
		return nil
	}

	token, err := generateSecureToken(32)
	if err != nil {
		return apperrors.Internal("failed to generate reset token").WithError(err)
	}

	expiresAt := time.Now().Add(s.resetTTL)
	if err := s.store.StoreResetToken(ctx, user.ID, token, expiresAt); err != nil {
		return apperrors.Internal("failed to store reset token").WithError(err)
	}

	// In a real system, send the token via email here.
	// For now the token is stored and can be retrieved via the store.
	return nil
}

// ConfirmReset completes the password reset by validating the token and updating the password.
func (s *AuthService) ConfirmReset(ctx context.Context, token, newPassword string) error {
	if len(newPassword) < 8 {
		return apperrors.BadRequest("password must be at least 8 characters")
	}

	userID, err := s.store.GetResetToken(ctx, token)
	if err != nil {
		return apperrors.Unauthorized("invalid or expired reset token")
	}

	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil || user == nil {
		return apperrors.NotFound("user")
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), s.bcryptCost)
	if err != nil {
		return apperrors.Internal("failed to hash password").WithError(err)
	}

	user.PasswordHash = string(hash)
	user.UpdatedAt = time.Now()
	if err := s.store.UpdateUser(ctx, user); err != nil {
		return apperrors.Internal("failed to update password").WithError(err)
	}

	_ = s.store.DeleteResetToken(ctx, token)
	return nil
}

// ---------- validation helpers ----------

func validateRegistration(input RegisterInput) *apperrors.AppError {
	errs := make(map[string]string)
	if input.Email == "" {
		errs["email"] = "email is required"
	}
	if len(input.Password) < 8 {
		errs["password"] = "password must be at least 8 characters"
	}
	if input.Name == "" {
		errs["name"] = "name is required"
	}
	if len(errs) > 0 {
		return apperrors.Validation(errs)
	}
	return nil
}

// ---------- ID and token generation ----------

func generateID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func generateSecureToken(length int) (string, error) {
	b := make([]byte, length)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// constantTimeCompare performs a constant-time comparison of two strings.
// Exported as a utility for callers that need timing-safe comparisons.
func ConstantTimeCompare(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
