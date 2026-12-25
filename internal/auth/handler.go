package auth

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/kasidit-wansudon/cloudhive/internal/auth/middleware"
	"github.com/kasidit-wansudon/cloudhive/internal/auth/oauth"
	apperrors "github.com/kasidit-wansudon/cloudhive/internal/pkg/errors"
)

// AuthHandler provides HTTP handlers for authentication endpoints.
type AuthHandler struct {
	service  *AuthService
	oauthReg *oauth.Registry
}

// NewAuthHandler creates a new AuthHandler with the given service and OAuth registry.
func NewAuthHandler(service *AuthService, oauthReg *oauth.Registry) *AuthHandler {
	return &AuthHandler{
		service:  service,
		oauthReg: oauthReg,
	}
}

// RegisterRoutes registers all authentication routes on the provided mux.
func (h *AuthHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /auth/login", h.Login)
	mux.HandleFunc("POST /auth/register", h.Register)
	mux.HandleFunc("POST /auth/refresh", h.RefreshToken)
	mux.HandleFunc("POST /auth/logout", h.Logout)
	mux.HandleFunc("GET /auth/oauth/{provider}", h.OAuthRedirect)
	mux.HandleFunc("GET /auth/oauth/{provider}/callback", h.OAuthCallback)
	mux.HandleFunc("POST /auth/mfa/setup", h.MFASetup)
	mux.HandleFunc("POST /auth/mfa/verify", h.MFAVerify)
	mux.HandleFunc("POST /auth/password/reset", h.PasswordReset)
	mux.HandleFunc("POST /auth/password/reset/confirm", h.PasswordResetConfirm)
}

// Login handles POST /auth/login — authenticates with email and password.
func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	var input LoginInput
	if err := decodeJSON(r, &input); err != nil {
		writeErrorResponse(w, apperrors.BadRequest("invalid request body"))
		return
	}

	input.Email = strings.TrimSpace(strings.ToLower(input.Email))
	if input.Email == "" || input.Password == "" {
		writeErrorResponse(w, apperrors.Validation(map[string]string{
			"email":    "email is required",
			"password": "password is required",
		}))
		return
	}

	pair, err := h.service.Login(r.Context(), input)
	if err != nil {
		if appErr, ok := err.(*apperrors.AppError); ok {
			writeErrorResponse(w, appErr)
			return
		}
		writeErrorResponse(w, apperrors.Internal("login failed"))
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"access_token":  pair.AccessToken,
		"refresh_token": pair.RefreshToken,
		"expires_at":    pair.ExpiresAt,
		"token_type":    "Bearer",
	})
}

// Register handles POST /auth/register — creates a new user account.
func (h *AuthHandler) Register(w http.ResponseWriter, r *http.Request) {
	var input RegisterInput
	if err := decodeJSON(r, &input); err != nil {
		writeErrorResponse(w, apperrors.BadRequest("invalid request body"))
		return
	}

	input.Email = strings.TrimSpace(strings.ToLower(input.Email))
	input.Name = strings.TrimSpace(input.Name)

	user, err := h.service.Register(r.Context(), input)
	if err != nil {
		if appErr, ok := err.(*apperrors.AppError); ok {
			writeErrorResponse(w, appErr)
			return
		}
		writeErrorResponse(w, apperrors.Internal("registration failed"))
		return
	}

	writeJSON(w, http.StatusCreated, map[string]interface{}{
		"id":    user.ID,
		"email": user.Email,
		"name":  user.Name,
		"role":  user.Role,
	})
}

// RefreshToken handles POST /auth/refresh — exchanges a refresh token for a new pair.
func (h *AuthHandler) RefreshToken(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrorResponse(w, apperrors.BadRequest("invalid request body"))
		return
	}

	if body.RefreshToken == "" {
		writeErrorResponse(w, apperrors.BadRequest("refresh_token is required"))
		return
	}

	pair, err := h.service.RefreshToken(body.RefreshToken)
	if err != nil {
		if appErr, ok := err.(*apperrors.AppError); ok {
			writeErrorResponse(w, appErr)
			return
		}
		writeErrorResponse(w, apperrors.Unauthorized("token refresh failed"))
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"access_token":  pair.AccessToken,
		"refresh_token": pair.RefreshToken,
		"expires_at":    pair.ExpiresAt,
		"token_type":    "Bearer",
	})
}

// Logout handles POST /auth/logout — revokes the current token.
func (h *AuthHandler) Logout(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TokenID string `json:"token_id"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrorResponse(w, apperrors.BadRequest("invalid request body"))
		return
	}

	if body.TokenID == "" {
		// Try to extract from context if not in body.
		user, ok := middleware.GetUserFromContext(r.Context())
		if !ok {
			writeErrorResponse(w, apperrors.BadRequest("token_id is required"))
			return
		}
		body.TokenID = user.UserID
	}

	h.service.Logout(body.TokenID)

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"message": "successfully logged out",
	})
}

// OAuthRedirect handles GET /auth/oauth/:provider — redirects to the provider's auth page.
func (h *AuthHandler) OAuthRedirect(w http.ResponseWriter, r *http.Request) {
	providerName := r.PathValue("provider")
	if providerName == "" {
		writeErrorResponse(w, apperrors.BadRequest("provider is required"))
		return
	}

	provider, err := h.oauthReg.Get(providerName)
	if err != nil {
		writeErrorResponse(w, apperrors.BadRequest("unsupported OAuth provider: "+providerName))
		return
	}

	state := r.URL.Query().Get("state")
	if state == "" {
		tok, genErr := generateSecureToken(16)
		if genErr != nil {
			writeErrorResponse(w, apperrors.Internal("failed to generate state"))
			return
		}
		state = tok
	}

	authURL := provider.AuthURL(state)
	http.Redirect(w, r, authURL, http.StatusTemporaryRedirect) // #nosec G710 -- the host is the provider's constant; only the escaped state comes from the request
}

// OAuthCallback handles GET /auth/oauth/:provider/callback — completes the OAuth flow.
func (h *AuthHandler) OAuthCallback(w http.ResponseWriter, r *http.Request) {
	providerName := r.PathValue("provider")
	if providerName == "" {
		writeErrorResponse(w, apperrors.BadRequest("provider is required"))
		return
	}

	code := r.URL.Query().Get("code")
	if code == "" {
		oauthError := r.URL.Query().Get("error")
		desc := r.URL.Query().Get("error_description")
		if oauthError != "" {
			writeErrorResponse(w, apperrors.BadRequest("OAuth error: "+oauthError+" - "+desc))
			return
		}
		writeErrorResponse(w, apperrors.BadRequest("authorization code is required"))
		return
	}

	pair, err := h.service.OAuthLogin(r.Context(), providerName, code)
	if err != nil {
		if appErr, ok := err.(*apperrors.AppError); ok {
			writeErrorResponse(w, appErr)
			return
		}
		writeErrorResponse(w, apperrors.Internal("OAuth login failed"))
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"access_token":  pair.AccessToken,
		"refresh_token": pair.RefreshToken,
		"expires_at":    pair.ExpiresAt,
		"token_type":    "Bearer",
	})
}

// MFASetup handles POST /auth/mfa/setup — initiates MFA enrollment.
func (h *AuthHandler) MFASetup(w http.ResponseWriter, r *http.Request) {
	user, ok := middleware.GetUserFromContext(r.Context())
	if !ok {
		writeErrorResponse(w, apperrors.Unauthorized("authentication required"))
		return
	}

	result, err := h.service.SetupMFA(r.Context(), user.UserID)
	if err != nil {
		if appErr, ok := err.(*apperrors.AppError); ok {
			writeErrorResponse(w, appErr)
			return
		}
		writeErrorResponse(w, apperrors.Internal("MFA setup failed"))
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"secret":       result.Secret,
		"qr_code_url":  result.QRCodeURL,
		"backup_codes": result.BackupCodes,
	})
}

// MFAVerify handles POST /auth/mfa/verify — validates a TOTP code.
func (h *AuthHandler) MFAVerify(w http.ResponseWriter, r *http.Request) {
	user, ok := middleware.GetUserFromContext(r.Context())
	if !ok {
		writeErrorResponse(w, apperrors.Unauthorized("authentication required"))
		return
	}

	var body struct {
		Code string `json:"code"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrorResponse(w, apperrors.BadRequest("invalid request body"))
		return
	}

	if body.Code == "" {
		writeErrorResponse(w, apperrors.BadRequest("MFA code is required"))
		return
	}

	pair, err := h.service.VerifyMFA(r.Context(), user.UserID, body.Code)
	if err != nil {
		if appErr, ok := err.(*apperrors.AppError); ok {
			writeErrorResponse(w, appErr)
			return
		}
		writeErrorResponse(w, apperrors.Unauthorized("MFA verification failed"))
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"access_token":  pair.AccessToken,
		"refresh_token": pair.RefreshToken,
		"expires_at":    pair.ExpiresAt,
		"token_type":    "Bearer",
		"mfa_verified":  true,
	})
}

// PasswordReset handles POST /auth/password/reset — sends a password reset email.
func (h *AuthHandler) PasswordReset(w http.ResponseWriter, r *http.Request) {
	var body PasswordResetRequest
	if err := decodeJSON(r, &body); err != nil {
		writeErrorResponse(w, apperrors.BadRequest("invalid request body"))
		return
	}

	body.Email = strings.TrimSpace(strings.ToLower(body.Email))
	if body.Email == "" {
		writeErrorResponse(w, apperrors.BadRequest("email is required"))
		return
	}

	// Always return success to prevent email enumeration.
	_ = h.service.ResetPassword(r.Context(), body.Email)

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"message": "if an account with that email exists, a reset link has been sent",
	})
}

// PasswordResetConfirm handles POST /auth/password/reset/confirm — completes the reset.
func (h *AuthHandler) PasswordResetConfirm(w http.ResponseWriter, r *http.Request) {
	var body PasswordResetConfirm
	if err := decodeJSON(r, &body); err != nil {
		writeErrorResponse(w, apperrors.BadRequest("invalid request body"))
		return
	}

	if body.Token == "" {
		writeErrorResponse(w, apperrors.BadRequest("reset token is required"))
		return
	}
	if len(body.NewPassword) < 8 {
		writeErrorResponse(w, apperrors.Validation(map[string]string{
			"password": "password must be at least 8 characters",
		}))
		return
	}

	err := h.service.ConfirmReset(r.Context(), body.Token, body.NewPassword)
	if err != nil {
		if appErr, ok := err.(*apperrors.AppError); ok {
			writeErrorResponse(w, appErr)
			return
		}
		writeErrorResponse(w, apperrors.Internal("password reset failed"))
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"message": "password has been reset successfully",
	})
}

// ---------- JSON helper functions ----------

// decodeJSON reads the request body and decodes it into the given value.
func decodeJSON(r *http.Request, v interface{}) error {
	if r.Body == nil {
		return apperrors.BadRequest("request body is empty")
	}
	defer r.Body.Close()

	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(v); err != nil {
		return err
	}
	return nil
}

// writeJSON writes a JSON response with the given status code and payload.
func writeJSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		http.Error(w, "failed to encode response", http.StatusInternalServerError)
	}
}

// writeErrorResponse writes a structured error response from an AppError.
func writeErrorResponse(w http.ResponseWriter, appErr *apperrors.AppError) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(appErr.HTTPStatusCode())
	_ = json.NewEncoder(w).Encode(appErr.ToResponse())
}
