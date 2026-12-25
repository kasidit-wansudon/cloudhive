package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/mail"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	qrcode "github.com/skip2/go-qrcode"
	"golang.org/x/crypto/bcrypt"
)

var slugRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{1,48}[a-z0-9])$`)

// dummyHash keeps login timing similar whether or not the email exists.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("cloudhive-timing-equalizer"), bcrypt.DefaultCost)

func validEmail(s string) bool {
	addr, err := mail.ParseAddress(s)
	return err == nil && addr.Address == s
}

// ==================== Register / Login / Refresh / Logout ====================

func (a *v1API) register(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name       string `json:"name"`
		Email      string `json:"email"`
		Password   string `json:"password"`
		TenantName string `json:"tenantName"`
		TenantSlug string `json:"tenantSlug"`
	}
	if !decodeBody(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	in.TenantName = strings.TrimSpace(in.TenantName)
	in.TenantSlug = strings.ToLower(strings.TrimSpace(in.TenantSlug))

	errs := map[string][]string{}
	if in.Name == "" {
		errs["name"] = []string{"name is required"}
	}
	if !validEmail(in.Email) {
		errs["email"] = []string{"a valid email is required"}
	}
	if len(in.Password) < 8 || len(in.Password) > 72 {
		errs["password"] = []string{"password must be 8-72 characters"}
	}
	if in.TenantName == "" {
		errs["tenantName"] = []string{"organization name is required"}
	}
	if !slugRe.MatchString(in.TenantSlug) {
		errs["tenantSlug"] = []string{"slug must be 3-50 chars: lowercase letters, digits, dashes"}
	}
	if len(errs) > 0 {
		writeValidation(w, errs)
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	first, last := splitName(in.Name)
	ctx := r.Context()

	tx, err := a.db.Begin(ctx)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// An invited user (created by "invite member", no password yet) claims the account on register.
	var userID string
	err = tx.QueryRow(ctx,
		`UPDATE users SET password_hash = $2, first_name = $3, last_name = $4, status = 'active', last_login_at = NOW()
		 WHERE email = $1 AND status = 'invited' AND password_hash IS NULL RETURNING id`,
		in.Email, string(hash), first, last).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx,
			`INSERT INTO users (email, password_hash, first_name, last_name, last_login_at)
			 VALUES ($1, $2, $3, $4, NOW()) RETURNING id`,
			in.Email, string(hash), first, last).Scan(&userID)
	}
	if isUniqueViolation(err) {
		writeErr(w, http.StatusConflict, "EMAIL_TAKEN", "an account with this email already exists")
		return
	}
	if err != nil {
		a.internal(w, r, err)
		return
	}

	var tenantID string
	err = tx.QueryRow(ctx, `INSERT INTO tenants (name, slug) VALUES ($1, $2) RETURNING id`,
		in.TenantName, in.TenantSlug).Scan(&tenantID)
	if isUniqueViolation(err) {
		writeValidation(w, map[string][]string{"tenantSlug": {"this slug is already taken"}})
		return
	}
	if err != nil {
		a.internal(w, r, err)
		return
	}
	if _, err = tx.Exec(ctx,
		`INSERT INTO tenant_members (tenant_id, user_id, role) VALUES ($1, $2, 'owner')`,
		tenantID, userID); err != nil {
		a.internal(w, r, err)
		return
	}
	if err = tx.Commit(ctx); err != nil {
		a.internal(w, r, err)
		return
	}

	tokens, err := a.issueTokens(ctx, r, userID, tenantID, "owner", "")
	if err != nil {
		a.internal(w, r, err)
		return
	}
	user, err := a.loadUser(ctx, userID, tenantID, "owner")
	if err != nil {
		a.internal(w, r, err)
		return
	}
	a.audit(ctx, r, tenantID, userID, "user.registered", "user", userID, map[string]string{"tenant": in.TenantSlug})
	writeJSONv1(w, http.StatusCreated, map[string]any{"tokens": tokens, "user": user})
}

func (a *v1API) login(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		MFACode  string `json:"mfaCode"`
	}
	if !decodeBody(w, r, &in) {
		return
	}
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	ctx := r.Context()

	var (
		userID, status string
		hash           *string
	)
	err := a.db.QueryRow(ctx,
		`SELECT id, password_hash, status FROM users WHERE email = $1`, in.Email,
	).Scan(&userID, &hash, &status)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		a.internal(w, r, err)
		return
	}
	if err != nil || hash == nil {
		_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(in.Password))
		writeErr(w, http.StatusUnauthorized, "INVALID_CREDENTIALS", "invalid email or password")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(*hash), []byte(in.Password)) != nil {
		writeErr(w, http.StatusUnauthorized, "INVALID_CREDENTIALS", "invalid email or password")
		return
	}
	if status != "active" {
		writeErr(w, http.StatusForbidden, "ACCOUNT_DISABLED", "this account is "+status)
		return
	}

	// Second factor.
	var secret string
	var backup []string
	err = a.db.QueryRow(ctx,
		`SELECT secret, COALESCE(backup_codes, '{}') FROM mfa_secrets WHERE user_id = $1 AND verified`, userID,
	).Scan(&secret, &backup)
	if err == nil {
		code := strings.TrimSpace(in.MFACode)
		if code == "" {
			writeErr(w, http.StatusUnauthorized, "MFA_REQUIRED", "enter the code from your authenticator app")
			return
		}
		if !a.mfa.ValidateCode(secret, code) && !a.consumeBackupCode(r, userID, backup, code) {
			writeErr(w, http.StatusUnauthorized, "MFA_INVALID", "invalid authentication code")
			return
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		a.internal(w, r, err)
		return
	}

	_, _ = a.db.Exec(ctx, `UPDATE users SET last_login_at = NOW() WHERE id = $1`, userID)

	tenantID, role := a.defaultTenant(ctx, userID)
	tokens, err := a.issueTokens(ctx, r, userID, tenantID, role, "")
	if err != nil {
		a.internal(w, r, err)
		return
	}
	user, err := a.loadUser(ctx, userID, tenantID, role)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	a.audit(ctx, r, tenantID, userID, "user.login", "user", userID, nil)
	writeJSONv1(w, http.StatusOK, map[string]any{"tokens": tokens, "user": user})
}

func (a *v1API) consumeBackupCode(r *http.Request, userID string, stored []string, code string) bool {
	h := hashToken(strings.ToUpper(code))
	for i, s := range stored {
		if s == h {
			rest := append(append([]string{}, stored[:i]...), stored[i+1:]...)
			_, err := a.db.Exec(r.Context(), `UPDATE mfa_secrets SET backup_codes = $2 WHERE user_id = $1`, userID, rest)
			return err == nil
		}
	}
	return false
}

func (a *v1API) refresh(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RefreshToken string `json:"refreshToken"`
	}
	if !decodeBody(w, r, &in) {
		return
	}
	claims, err := a.jwt.ValidateRefreshToken(in.RefreshToken)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "UNAUTHORIZED", "invalid refresh token")
		return
	}
	ctx := r.Context()

	// Rotate: the presented token must be live; revoke it in the same statement.
	var familyID string
	var revoked bool
	err = a.db.QueryRow(ctx,
		`WITH old AS (SELECT id, family_id, revoked FROM refresh_tokens WHERE token_hash = $1 FOR UPDATE)
		 UPDATE refresh_tokens t SET revoked = TRUE, revoked_at = NOW()
		 FROM old WHERE t.id = old.id RETURNING old.family_id, old.revoked`,
		hashToken(in.RefreshToken)).Scan(&familyID, &revoked)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "UNAUTHORIZED", "invalid refresh token")
		return
	}
	if revoked {
		// Reuse of a rotated token: assume theft and kill the whole family.
		_, _ = a.db.Exec(ctx, `UPDATE refresh_tokens SET revoked = TRUE, revoked_at = NOW() WHERE family_id = $1`, familyID)
		writeErr(w, http.StatusUnauthorized, "UNAUTHORIZED", "refresh token reuse detected")
		return
	}

	var status string
	if err := a.db.QueryRow(ctx, `SELECT status FROM users WHERE id = $1`, claims.UserID).Scan(&status); err != nil || status != "active" {
		writeErr(w, http.StatusUnauthorized, "UNAUTHORIZED", "account is not active")
		return
	}
	// Membership may have changed since the token was issued.
	tenantID, role := claims.TenantID, ""
	if tenantID != "" {
		if role, err = a.memberRole(ctx, tenantID, claims.UserID); err != nil {
			tenantID, role = a.defaultTenant(ctx, claims.UserID)
		}
	}
	tokens, err := a.issueTokens(ctx, r, claims.UserID, tenantID, role, familyID)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	writeJSONv1(w, http.StatusOK, tokens)
}

func (a *v1API) logout(w http.ResponseWriter, r *http.Request, p *principal) {
	var in struct {
		RefreshToken string `json:"refreshToken"`
	}
	_ = decodeBodyOptional(r, &in)
	if in.RefreshToken != "" {
		_, _ = a.db.Exec(r.Context(),
			`UPDATE refresh_tokens SET revoked = TRUE, revoked_at = NOW() WHERE token_hash = $1 AND user_id = $2`,
			hashToken(in.RefreshToken), p.UserID)
	} else {
		// The frontend does not send its refresh token: end every session of this user.
		_, _ = a.db.Exec(r.Context(),
			`UPDATE refresh_tokens SET revoked = TRUE, revoked_at = NOW() WHERE user_id = $1 AND NOT revoked`, p.UserID)
	}
	a.jwt.BlacklistToken(p.TokenID, p.TokenExpiry)
	w.WriteHeader(http.StatusNoContent)
}

// ==================== Profile ====================

func (a *v1API) me(w http.ResponseWriter, r *http.Request, p *principal) {
	user, err := a.loadUser(r.Context(), p.UserID, p.TenantID, p.TenantRole)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	writeJSONv1(w, http.StatusOK, user)
}

func (a *v1API) updateProfile(w http.ResponseWriter, r *http.Request, p *principal) {
	var in struct {
		Name  *string `json:"name"`
		Email *string `json:"email"`
	}
	if !decodeBody(w, r, &in) {
		return
	}
	ctx := r.Context()
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			writeValidation(w, map[string][]string{"name": {"name is required"}})
			return
		}
		first, last := splitName(name)
		if _, err := a.db.Exec(ctx, `UPDATE users SET first_name = $2, last_name = $3 WHERE id = $1`, p.UserID, first, last); err != nil {
			a.internal(w, r, err)
			return
		}
	}
	if in.Email != nil {
		email := strings.ToLower(strings.TrimSpace(*in.Email))
		if !validEmail(email) {
			writeValidation(w, map[string][]string{"email": {"a valid email is required"}})
			return
		}
		_, err := a.db.Exec(ctx, `UPDATE users SET email = $2, email_verified = (email = $2 AND email_verified) WHERE id = $1`, p.UserID, email)
		if isUniqueViolation(err) {
			writeErr(w, http.StatusConflict, "EMAIL_TAKEN", "an account with this email already exists")
			return
		}
		if err != nil {
			a.internal(w, r, err)
			return
		}
	}
	a.me(w, r, p)
}

func (a *v1API) changePassword(w http.ResponseWriter, r *http.Request, p *principal) {
	var in struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if !decodeBody(w, r, &in) {
		return
	}
	if len(in.NewPassword) < 8 || len(in.NewPassword) > 72 {
		writeValidation(w, map[string][]string{"newPassword": {"password must be 8-72 characters"}})
		return
	}
	ctx := r.Context()
	var hash *string
	if err := a.db.QueryRow(ctx, `SELECT password_hash FROM users WHERE id = $1`, p.UserID).Scan(&hash); err != nil {
		a.internal(w, r, err)
		return
	}
	if hash == nil || bcrypt.CompareHashAndPassword([]byte(*hash), []byte(in.CurrentPassword)) != nil {
		writeErr(w, http.StatusBadRequest, "INVALID_PASSWORD", "current password is incorrect")
		return
	}
	newHash, err := bcrypt.GenerateFromPassword([]byte(in.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	if _, err := a.db.Exec(ctx, `UPDATE users SET password_hash = $2 WHERE id = $1`, p.UserID, string(newHash)); err != nil {
		a.internal(w, r, err)
		return
	}
	// Other sessions must sign in again.
	_, _ = a.db.Exec(ctx, `UPDATE refresh_tokens SET revoked = TRUE, revoked_at = NOW() WHERE user_id = $1 AND NOT revoked`, p.UserID)
	a.audit(ctx, r, p.TenantID, p.UserID, "user.password_changed", "user", p.UserID, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (a *v1API) deleteAccount(w http.ResponseWriter, r *http.Request, p *principal) {
	ctx := r.Context()
	// Refuse if the user is the only owner of a tenant that still has other members.
	var blocking int
	err := a.db.QueryRow(ctx, `
		SELECT COUNT(*) FROM tenant_members m
		WHERE m.user_id = $1 AND m.role = 'owner'
		  AND NOT EXISTS (SELECT 1 FROM tenant_members o WHERE o.tenant_id = m.tenant_id AND o.role = 'owner' AND o.user_id <> $1)
		  AND EXISTS (SELECT 1 FROM tenant_members x WHERE x.tenant_id = m.tenant_id AND x.user_id <> $1)`,
		p.UserID).Scan(&blocking)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	if blocking > 0 {
		writeErr(w, http.StatusConflict, "OWNER_REQUIRED", "transfer ownership of your organizations before deleting your account")
		return
	}
	tx, err := a.db.Begin(ctx)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Tenants where this user is the only member go with the account.
	if _, err = tx.Exec(ctx, `
		DELETE FROM tenants t WHERE EXISTS (SELECT 1 FROM tenant_members m WHERE m.tenant_id = t.id AND m.user_id = $1)
		  AND NOT EXISTS (SELECT 1 FROM tenant_members m WHERE m.tenant_id = t.id AND m.user_id <> $1)`, p.UserID); err != nil {
		a.internal(w, r, err)
		return
	}
	if _, err = tx.Exec(ctx, `DELETE FROM users WHERE id = $1`, p.UserID); err != nil {
		a.internal(w, r, err)
		return
	}
	if err = tx.Commit(ctx); err != nil {
		a.internal(w, r, err)
		return
	}
	a.jwt.BlacklistToken(p.TokenID, p.TokenExpiry)
	w.WriteHeader(http.StatusNoContent)
}

// ==================== MFA ====================

func (a *v1API) mfaSetup(w http.ResponseWriter, r *http.Request, p *principal) {
	ctx := r.Context()
	var verified bool
	err := a.db.QueryRow(ctx, `SELECT verified FROM mfa_secrets WHERE user_id = $1`, p.UserID).Scan(&verified)
	if err == nil && verified {
		writeErr(w, http.StatusConflict, "MFA_ALREADY_ENABLED", "two-factor authentication is already enabled")
		return
	}
	sec, err := a.mfa.GenerateSecret(p.Email)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	hashed := make([]string, len(sec.BackupCodes))
	for i, c := range sec.BackupCodes {
		hashed[i] = hashToken(strings.ToUpper(c))
	}
	if _, err = a.db.Exec(ctx, `
		INSERT INTO mfa_secrets (user_id, secret, backup_codes, verified) VALUES ($1, $2, $3, FALSE)
		ON CONFLICT (user_id) DO UPDATE SET secret = EXCLUDED.secret, backup_codes = EXCLUDED.backup_codes, verified = FALSE, enabled_at = NULL`,
		p.UserID, sec.Key, hashed); err != nil {
		a.internal(w, r, err)
		return
	}
	png, err := qrcode.Encode(sec.URL, qrcode.Medium, 256)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	writeJSONv1(w, http.StatusOK, map[string]any{
		"secret":        sec.Key,
		"otpauthUrl":    sec.URL,
		"qrCodeUrl":     "data:image/png;base64," + base64.StdEncoding.EncodeToString(png),
		"recoveryCodes": sec.BackupCodes,
	})
}

func (a *v1API) mfaVerify(w http.ResponseWriter, r *http.Request, p *principal) {
	var in struct {
		Code string `json:"code"`
	}
	if !decodeBody(w, r, &in) {
		return
	}
	ctx := r.Context()
	var secret string
	if err := a.db.QueryRow(ctx, `SELECT secret FROM mfa_secrets WHERE user_id = $1 AND NOT verified`, p.UserID).Scan(&secret); err != nil {
		writeErr(w, http.StatusBadRequest, "MFA_NOT_PENDING", "start MFA setup first")
		return
	}
	if !a.mfa.ValidateCode(secret, strings.TrimSpace(in.Code)) {
		writeErr(w, http.StatusBadRequest, "MFA_INVALID", "invalid authentication code")
		return
	}
	if _, err := a.db.Exec(ctx, `UPDATE mfa_secrets SET verified = TRUE, enabled_at = NOW() WHERE user_id = $1`, p.UserID); err != nil {
		a.internal(w, r, err)
		return
	}
	a.audit(ctx, r, p.TenantID, p.UserID, "user.mfa_enabled", "user", p.UserID, nil)
	writeJSONv1(w, http.StatusOK, map[string]bool{"verified": true})
}

func (a *v1API) mfaDisable(w http.ResponseWriter, r *http.Request, p *principal) {
	var in struct {
		Code string `json:"code"`
	}
	if !decodeBody(w, r, &in) {
		return
	}
	ctx := r.Context()
	var secret string
	if err := a.db.QueryRow(ctx, `SELECT secret FROM mfa_secrets WHERE user_id = $1 AND verified`, p.UserID).Scan(&secret); err != nil {
		writeErr(w, http.StatusBadRequest, "MFA_NOT_ENABLED", "two-factor authentication is not enabled")
		return
	}
	if !a.mfa.ValidateCode(secret, strings.TrimSpace(in.Code)) {
		writeErr(w, http.StatusBadRequest, "MFA_INVALID", "invalid authentication code")
		return
	}
	if _, err := a.db.Exec(ctx, `DELETE FROM mfa_secrets WHERE user_id = $1`, p.UserID); err != nil {
		a.internal(w, r, err)
		return
	}
	a.audit(ctx, r, p.TenantID, p.UserID, "user.mfa_disabled", "user", p.UserID, nil)
	w.WriteHeader(http.StatusNoContent)
}

// decodeBodyOptional decodes a JSON body if present; an empty body is not an error.
func decodeBodyOptional(r *http.Request, v any) error {
	if r.Body == nil || r.ContentLength == 0 {
		return nil
	}
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20)).Decode(v)
}
