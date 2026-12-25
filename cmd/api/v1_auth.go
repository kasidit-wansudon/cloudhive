package main

import (
	"context"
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

	"github.com/kasidit-wansudon/cloudhive/internal/pkg/database"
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
	if bad := nameProblem(in.Name, "name"); bad != nil {
		errs["name"] = bad
	}
	if !validEmail(in.Email) {
		errs["email"] = []string{"a valid email is required"}
	}
	if len(in.Password) < 8 || len(in.Password) > 72 {
		errs["password"] = []string{"password must be 8-72 characters"}
	}
	if bad := nameProblem(in.TenantName, "organization name"); bad != nil {
		errs["tenantName"] = bad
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

	if err = replaceInvitedAccount(ctx, tx, in.Email); err != nil {
		a.internal(w, r, err)
		return
	}
	var userID string
	err = tx.QueryRow(ctx,
		`INSERT INTO users (email, password_hash, first_name, last_name, last_login_at)
		 VALUES ($1, $2, $3, $4, NOW()) RETURNING id`,
		in.Email, string(hash), first, last).Scan(&userID)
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

	tokens, err := a.issueTokens(ctx, a.db, r, userID, tenantID, "owner", "")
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
	attempts := loginKey(r, in.Email)
	if !a.takeAttempt(w, r, attempts) {
		return
	}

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
	a.clearAttempts(ctx, attempts)
	if status != "active" {
		writeErr(w, http.StatusForbidden, "ACCOUNT_DISABLED", "this account is "+status)
		return
	}

	// Second factor.
	secret, err := a.enabledMFA(ctx, userID)
	if err == nil {
		code := strings.TrimSpace(in.MFACode)
		if code == "" {
			writeErr(w, http.StatusUnauthorized, "MFA_REQUIRED", "enter the code from your authenticator app")
			return
		}
		if !a.useSecondFactor(w, r, userID, secret, code, http.StatusUnauthorized) {
			return
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		a.internal(w, r, err)
		return
	}

	_, _ = a.db.Exec(ctx, `UPDATE users SET last_login_at = NOW() WHERE id = $1`, userID)

	tenantID, role := a.defaultTenant(ctx, userID)
	tokens, err := a.issueTokens(ctx, a.db, r, userID, tenantID, role, "")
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

	var status string
	var version int
	if err := a.db.QueryRow(ctx, `SELECT status, token_version FROM users WHERE id = $1`, claims.UserID).Scan(&status, &version); err != nil ||
		status != "active" || version != claims.Version {
		writeErr(w, http.StatusUnauthorized, "UNAUTHORIZED", "session is no longer valid")
		return
	}

	// Membership may have changed since the token was issued.
	tenantID, role := claims.TenantID, ""
	if tenantID != "" {
		if role, err = a.memberRole(ctx, tenantID, claims.UserID); err != nil {
			tenantID, role = a.defaultTenant(ctx, claims.UserID)
		}
	}

	// Rotate: the presented token must be live. The answer to a refresh can get lost (a reload, a
	// dropped network), so for a moment the token before it is accepted once more.
	tx, err := a.db.Begin(ctx)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var tokenID, familyID string
	var usable bool
	err = tx.QueryRow(ctx, `
		SELECT id, family_id, NOT revoked OR revoked_at > NOW() - INTERVAL '15 seconds'
		FROM refresh_tokens WHERE token_hash = $1 FOR UPDATE`, hashToken(in.RefreshToken)).Scan(&tokenID, &familyID, &usable)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "UNAUTHORIZED", "invalid refresh token")
		return
	}
	var live bool // false when the session has ended meanwhile
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM refresh_tokens WHERE family_id = $1 AND NOT revoked)`, familyID).Scan(&live); err != nil {
		a.internal(w, r, err)
		return
	}
	if !usable || !live {
		// Reuse of a rotated token: assume theft and kill the whole family.
		_, err = tx.Exec(ctx, `UPDATE refresh_tokens SET revoked = TRUE, revoked_at = NOW() WHERE family_id = $1 AND NOT revoked`, familyID)
		if err == nil {
			err = tx.Commit(ctx)
		}
		if err != nil {
			a.internal(w, r, err)
			return
		}
		writeErr(w, http.StatusUnauthorized, "UNAUTHORIZED", "refresh token reuse detected")
		return
	}
	tokens, err := a.issueTokens(ctx, tx, r, claims.UserID, tenantID, role, familyID)
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE refresh_tokens SET revoked = TRUE, revoked_at = NOW() WHERE id = $1 AND NOT revoked`, tokenID)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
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
		if err := a.endSessions(r.Context(), a.db, p.UserID); err != nil {
			a.internal(w, r, err)
			return
		}
	}
	a.jwt.BlacklistToken(p.TokenID, p.TokenExpiry)
	w.WriteHeader(http.StatusNoContent)
}

// endSessions makes every token of the user worthless.
func (a *v1API) endSessions(ctx context.Context, db database.Querier, userID string) error {
	_, err := db.Exec(ctx, `UPDATE refresh_tokens SET revoked = TRUE, revoked_at = NOW() WHERE user_id = $1 AND NOT revoked`, userID)
	if err == nil {
		_, err = db.Exec(ctx, `UPDATE users SET token_version = token_version + 1 WHERE id = $1`, userID)
	}
	return err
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
		if bad := nameProblem(name, "name"); bad != nil {
			writeValidation(w, map[string][]string{"name": bad})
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
	if hash == nil {
		writeErr(w, http.StatusBadRequest, "NO_PASSWORD", "This account has no password.")
		return
	}
	attempts := "password:" + p.UserID
	if !a.takeAttempt(w, r, attempts) {
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(*hash), []byte(in.CurrentPassword)) != nil {
		writeErr(w, http.StatusBadRequest, "INVALID_PASSWORD", "current password is incorrect")
		return
	}
	a.clearAttempts(ctx, attempts)
	newHash, err := bcrypt.GenerateFromPassword([]byte(in.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	// Every session ends at once; this one goes on with the new tokens in the answer.
	var tokens *tokensJSON
	err = database.WithTx(ctx, a.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE users SET password_hash = $2 WHERE id = $1`, p.UserID, string(newHash)); err != nil {
			return err
		}
		if err := a.endSessions(ctx, tx, p.UserID); err != nil {
			return err
		}
		var err error
		tokens, err = a.issueTokens(ctx, tx, r, p.UserID, p.TenantID, p.TenantRole, "")
		return err
	})
	if err != nil {
		a.internal(w, r, err)
		return
	}
	a.audit(ctx, r, p.TenantID, p.UserID, "user.password_changed", "user", p.UserID, nil)
	writeJSONv1(w, http.StatusOK, tokens)
}

func (a *v1API) deleteAccount(w http.ResponseWriter, r *http.Request, p *principal) {
	ctx := r.Context()
	tx, err := a.db.Begin(ctx)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Of two owners who leave at the same moment, the second waits here.
	if _, err = tx.Exec(ctx, `
		SELECT id FROM tenants WHERE id IN (SELECT tenant_id FROM tenant_members WHERE user_id = $1) ORDER BY id FOR UPDATE`, p.UserID); err != nil {
		a.internal(w, r, err)
		return
	}
	// Refuse if the user is the only owner of a tenant that still has other members.
	var blocking int
	err = tx.QueryRow(ctx, `
		SELECT COUNT(*) FROM tenant_members m
		WHERE m.user_id = $1 AND m.role = 'owner'
		  AND NOT EXISTS (SELECT 1 FROM current_members o WHERE o.tenant_id = m.tenant_id AND o.role = 'owner' AND o.user_id <> $1)
		  AND EXISTS (SELECT 1 FROM current_members x WHERE x.tenant_id = m.tenant_id AND x.user_id <> $1)`,
		p.UserID).Scan(&blocking)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	if blocking > 0 {
		writeErr(w, http.StatusConflict, "OWNER_REQUIRED", "transfer ownership of your organizations before deleting your account")
		return
	}
	// Tenants where this user is the only member go with the account.
	if _, err = tx.Exec(ctx, `
		DELETE FROM tenants t WHERE EXISTS (SELECT 1 FROM tenant_members m WHERE m.tenant_id = t.id AND m.user_id = $1)
		  AND NOT EXISTS (SELECT 1 FROM current_members m WHERE m.tenant_id = t.id AND m.user_id <> $1)`, p.UserID); err != nil {
		a.internal(w, r, err)
		return
	}
	if err = disableLinks(ctx, tx, p.UserID, ""); err != nil {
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
	secret, err := a.enabledMFA(ctx, p.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		writeErr(w, http.StatusBadRequest, "MFA_NOT_ENABLED", "two-factor authentication is not enabled")
		return
	}
	if err != nil {
		a.internal(w, r, err)
		return
	}
	if !a.useSecondFactor(w, r, p.UserID, secret, strings.TrimSpace(in.Code), http.StatusBadRequest) {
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
