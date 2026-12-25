package main

// v1.go implements the /api/v1 HTTP API consumed by the Vue frontend.
// It talks directly to the schema in migrations/ and reuses the JWT and TOTP
// services from internal/auth.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	authjwt "github.com/kasidit-wansudon/cloudhive/internal/auth/jwt"
	authmfa "github.com/kasidit-wansudon/cloudhive/internal/auth/mfa"
	"github.com/kasidit-wansudon/cloudhive/internal/pkg/database"
	"github.com/kasidit-wansudon/cloudhive/internal/pkg/logger"
)

type v1API struct {
	db           *pgxpool.Pool
	jwt          *authjwt.Service
	mfa          *authmfa.Service
	log          *logger.Logger
	localBilling bool // activate paid plans without a payment provider (development only)
	health       func(ctx context.Context) []healthCheck
}

// Platform admins are granted only directly in the database (emails are not verified):
//
//	UPDATE users SET is_platform_admin = TRUE WHERE email = '...';
func newV1API(db *pgxpool.Pool, jwt *authjwt.Service, mfa *authmfa.Service, log *logger.Logger, localBilling bool) *v1API {
	return &v1API{db: db, jwt: jwt, mfa: mfa, log: log, localBilling: localBilling}
}

// Handler returns the router to be mounted under /api/v1.
func (a *v1API) Handler() http.Handler {
	mux := http.NewServeMux()

	// Auth (public)
	mux.HandleFunc("POST /auth/register", a.register)
	mux.HandleFunc("POST /auth/login", a.login)
	mux.HandleFunc("POST /auth/refresh", a.refresh)

	// Auth (authenticated)
	mux.HandleFunc("POST /auth/logout", a.authed(a.logout))
	mux.HandleFunc("GET /auth/me", a.authed(a.me))
	mux.HandleFunc("PUT /auth/profile", a.authed(a.updateProfile))
	mux.HandleFunc("PUT /auth/password", a.authed(a.changePassword))
	mux.HandleFunc("DELETE /auth/account", a.authed(a.deleteAccount))
	mux.HandleFunc("POST /auth/mfa/setup", a.authed(a.mfaSetup))
	mux.HandleFunc("POST /auth/mfa/verify", a.authed(a.mfaVerify))
	mux.HandleFunc("POST /auth/mfa/disable", a.authed(a.mfaDisable))

	// Tenants
	mux.HandleFunc("GET /tenants", a.authed(a.listTenants))
	mux.HandleFunc("POST /tenants", a.authed(a.createTenant))
	mux.HandleFunc("GET /tenants/{id}", a.authed(a.getTenant))
	mux.HandleFunc("PUT /tenants/{id}", a.authed(a.updateTenant))
	mux.HandleFunc("DELETE /tenants/{id}", a.authed(a.deleteTenant))
	mux.HandleFunc("GET /tenants/{id}/members", a.authed(a.listMembers))
	mux.HandleFunc("POST /tenants/{id}/members/invite", a.authed(a.inviteMember))
	mux.HandleFunc("PUT /tenants/{id}/members/{userID}", a.authed(a.updateMemberRole))
	mux.HandleFunc("DELETE /tenants/{id}/members/{userID}", a.authed(a.removeMember))
	mux.HandleFunc("GET /tenants/{id}/invitations", a.authed(a.listInvitations))
	mux.HandleFunc("DELETE /tenants/{id}/invitations/{invitationID}", a.authed(a.withdrawInvitation))
	mux.HandleFunc("POST /tenants/{id}/suspend", a.authed(a.suspendTenant))
	mux.HandleFunc("POST /tenants/{id}/activate", a.authed(a.activateTenant))

	// Invitation links. The token travels in the body, so it never shows up in a log of addresses.
	mux.HandleFunc("POST /invitations/lookup", a.lookupInvitation)
	mux.HandleFunc("POST /invitations/accept", a.authed(a.acceptInvitation))

	// Billing (scoped to the caller's current tenant)
	mux.HandleFunc("GET /billing/plans", a.listPlans)
	mux.HandleFunc("GET /billing/subscription", a.authed(a.getSubscription))
	mux.HandleFunc("POST /billing/subscribe", a.authed(a.subscribe))
	mux.HandleFunc("PUT /billing/subscription", a.authed(a.subscribe))
	mux.HandleFunc("POST /billing/subscription/cancel", a.authed(a.cancelSubscription))
	mux.HandleFunc("POST /billing/subscription/resume", a.authed(a.resumeSubscription))
	mux.HandleFunc("GET /billing/invoices", a.authed(a.listInvoices))
	mux.HandleFunc("GET /billing/usage", a.authed(a.getUsage))

	// Dashboards
	mux.HandleFunc("GET /dashboard", a.authed(a.tenantDashboard))
	mux.HandleFunc("GET /admin/stats", a.authed(a.adminStats))
	mux.HandleFunc("GET /admin/users", a.authed(a.adminUsers))
	mux.HandleFunc("GET /admin/audit", a.authed(a.adminAudit))

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, http.StatusNotFound, "NOT_FOUND", "route not found")
	})
	return mux
}

// ==================== Principal & auth middleware ====================

type principal struct {
	UserID          string
	Email           string
	IsPlatformAdmin bool
	TenantID        string // current tenant ("" if the user belongs to none)
	TenantRole      string // role in the current tenant
	TenantSuspended bool
	TokenID         string
	TokenExpiry     time.Time
}

type authedHandler func(w http.ResponseWriter, r *http.Request, p *principal)

func (a *v1API) authed(h authedHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		if raw == "" || raw == r.Header.Get("Authorization") {
			writeErr(w, http.StatusUnauthorized, "UNAUTHORIZED", "missing bearer token")
			return
		}
		claims, err := a.jwt.ValidateAccessToken(raw)
		if err != nil {
			writeErr(w, http.StatusUnauthorized, "UNAUTHORIZED", "invalid or expired token")
			return
		}

		// Re-check the user on every request so deleted/suspended users lose access immediately.
		p := &principal{UserID: claims.UserID, TokenID: claims.ID}
		if claims.ExpiresAt != nil {
			p.TokenExpiry = claims.ExpiresAt.Time
		}
		var status string
		var version int
		err = a.db.QueryRow(r.Context(),
			`SELECT email, status, is_platform_admin, token_version FROM users WHERE id = $1`, claims.UserID,
		).Scan(&p.Email, &status, &p.IsPlatformAdmin, &version)
		if err != nil || status != "active" || version != claims.Version {
			writeErr(w, http.StatusUnauthorized, "UNAUTHORIZED", "session is no longer valid")
			return
		}

		// Current tenant: X-Tenant-ID header overrides the token's tenant, but only for members.
		tenantID := claims.TenantID
		if h := strings.TrimSpace(r.Header.Get("X-Tenant-ID")); h != "" {
			tenantID = h
		}
		if tenantID != "" {
			role, status, err := a.membership(r.Context(), tenantID, p.UserID)
			if err == nil {
				p.TenantID, p.TenantRole, p.TenantSuspended = tenantID, role, status == statusSuspended
			} else if r.Header.Get("X-Tenant-ID") != "" && !p.IsPlatformAdmin {
				writeErr(w, http.StatusForbidden, "FORBIDDEN", "not a member of this tenant")
				return
			}
		}
		h(w, r, p)
	}
}

// membership returns a user's role in a tenant and the tenant's status, or pgx.ErrNoRows.
func (a *v1API) membership(ctx context.Context, tenantID, userID string) (role, tenantStatus string, err error) {
	if !isUUID(tenantID) || !isUUID(userID) {
		return "", "", pgx.ErrNoRows
	}
	err = a.db.QueryRow(ctx,
		`SELECT m.role, t.status FROM current_members m JOIN tenants t ON t.id = m.tenant_id
		 WHERE m.tenant_id = $1 AND m.user_id = $2`, tenantID, userID,
	).Scan(&role, &tenantStatus)
	return role, tenantStatus, err
}

func (a *v1API) memberRole(ctx context.Context, tenantID, userID string) (string, error) {
	role, _, err := a.membership(ctx, tenantID, userID)
	return role, err
}

// A suspended organization is closed to its members; platform admins still get in.
const statusSuspended = "suspended"

func writeSuspended(w http.ResponseWriter) {
	writeErr(w, http.StatusForbidden, "TENANT_SUSPENDED", "this organization is suspended")
}

// ==================== Token issuing ====================

type tokensJSON struct {
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken"`
	ExpiresAt    int64  `json:"expiresAt"` // unix milliseconds
}

// issueTokens creates a JWT pair and records the refresh token (hashed) so it can be revoked.
func (a *v1API) issueTokens(ctx context.Context, db database.Querier, r *http.Request, userID, tenantID, role, familyID string) (*tokensJSON, error) {
	var version int
	if err := db.QueryRow(ctx, `SELECT token_version FROM users WHERE id = $1`, userID).Scan(&version); err != nil {
		return nil, err
	}
	pair, err := a.jwt.GenerateVersionedPair(userID, tenantID, role, nil, version)
	if err != nil {
		return nil, err
	}
	refreshClaims, err := a.jwt.ValidateRefreshToken(pair.RefreshToken)
	if err != nil {
		return nil, err
	}
	var family any
	if familyID != "" {
		family = familyID
	}
	_, err = db.Exec(ctx,
		`INSERT INTO refresh_tokens (user_id, token_hash, family_id, user_agent, ip_address, expires_at)
		 VALUES ($1, $2, COALESCE($3::uuid, uuid_generate_v4()), $4, $5, $6)`,
		userID, hashToken(pair.RefreshToken), family, r.UserAgent(), clientIP(r), refreshClaims.ExpiresAt.Time)
	if err != nil {
		return nil, err
	}
	return &tokensJSON{
		AccessToken:  pair.AccessToken,
		RefreshToken: pair.RefreshToken,
		ExpiresAt:    pair.ExpiresAt.UnixMilli(),
	}, nil
}

// defaultTenant picks the tenant a fresh session starts in: the oldest active membership.
func (a *v1API) defaultTenant(ctx context.Context, userID string) (tenantID, role string) {
	_ = a.db.QueryRow(ctx,
		`SELECT m.tenant_id, m.role FROM tenant_members m JOIN tenants t ON t.id = m.tenant_id
		 WHERE m.user_id = $1 ORDER BY (t.status = 'active') DESC, m.joined_at ASC LIMIT 1`, userID,
	).Scan(&tenantID, &role)
	return
}

// ==================== User loading ====================

type userJSON struct {
	ID            string     `json:"id"`
	Email         string     `json:"email"`
	Name          string     `json:"name"`
	AvatarURL     *string    `json:"avatarUrl,omitempty"`
	Role          string     `json:"role"`
	Status        string     `json:"status"`
	TenantID      string     `json:"tenantId"`
	MFAEnabled    bool       `json:"mfaEnabled"`
	EmailVerified bool       `json:"emailVerified"`
	LastLoginAt   *time.Time `json:"lastLoginAt,omitempty"`
	CreatedAt     time.Time  `json:"createdAt"`
	UpdatedAt     time.Time  `json:"updatedAt"`
}

const userSelect = `SELECT u.id, u.email, TRIM(CONCAT(u.first_name, ' ', u.last_name)), u.avatar_url, u.status,
	u.email_verified, u.last_login_at, u.created_at, u.updated_at, u.is_platform_admin,
	EXISTS (SELECT 1 FROM mfa_secrets s WHERE s.user_id = u.id AND s.verified)
	FROM users u`

func scanUser(row pgx.Row) (*userJSON, bool, error) {
	u := &userJSON{}
	var isAdmin bool
	err := row.Scan(&u.ID, &u.Email, &u.Name, &u.AvatarURL, &u.Status, &u.EmailVerified,
		&u.LastLoginAt, &u.CreatedAt, &u.UpdatedAt, &isAdmin, &u.MFAEnabled)
	return u, isAdmin, err
}

// loadUser returns the user as the frontend sees it, with the role in the given tenant.
func (a *v1API) loadUser(ctx context.Context, userID, tenantID, tenantRole string) (*userJSON, error) {
	u, isAdmin, err := scanUser(a.db.QueryRow(ctx, userSelect+` WHERE u.id = $1`, userID))
	if err != nil {
		return nil, err
	}
	u.TenantID = tenantID
	u.Role = tenantRole
	if u.Role == "" {
		u.Role = "member"
	}
	if isAdmin {
		u.Role = "super_admin"
	}
	return u, nil
}

// ==================== Audit ====================

func (a *v1API) audit(ctx context.Context, r *http.Request, tenantID, userID, action, resource, resourceID string, newValues any) {
	var nv []byte
	if newValues != nil {
		nv, _ = json.Marshal(newValues)
	}
	_, err := a.db.Exec(ctx,
		`INSERT INTO audit_logs (tenant_id, user_id, action, resource, resource_id, new_values, ip_address, user_agent)
		 VALUES (NULLIF($1,'')::uuid, NULLIF($2,'')::uuid, $3, $4, $5, $6, $7, $8)`,
		tenantID, userID, action, resource, resourceID, nv, clientIP(r), r.UserAgent())
	if err != nil {
		a.log.WithError(err).Warn("audit insert failed")
	}
}

// ==================== HTTP helpers ====================

func writeJSONv1(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSONv1(w, status, map[string]any{"code": code, "message": msg})
}

func writeValidation(w http.ResponseWriter, details map[string][]string) {
	writeJSONv1(w, http.StatusUnprocessableEntity, map[string]any{
		"code": "VALIDATION_ERROR", "message": "validation failed", "details": details,
	})
}

func (a *v1API) internal(w http.ResponseWriter, r *http.Request, err error) {
	a.log.WithError(err).WithField("path", r.URL.Path).Error("request failed")
	writeErr(w, http.StatusInternalServerError, "INTERNAL", "internal server error")
}

func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, "BAD_REQUEST", "invalid JSON body")
		return false
	}
	return true
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
				return false
			}
		}
	}
	return true
}

func hashToken(t string) string {
	sum := sha256.Sum256([]byte(t))
	return hex.EncodeToString(sum[:])
}

// clientIP returns the peer address for audit/session records (nil if unparsable).
func clientIP(r *http.Request) any {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if net.ParseIP(host) == nil {
		return nil
	}
	return host
}

const maxName = 100 // characters in the name of a person or an organization

// nameProblem says what is wrong with a name, or nil.
func nameProblem(name, what string) []string {
	if name == "" {
		return []string{what + " is required"}
	}
	if utf8.RuneCountInString(name) > maxName {
		return []string{fmt.Sprintf("%s must be at most %d characters", what, maxName)}
	}
	return nil
}

func splitName(name string) (first, last string) {
	name = strings.TrimSpace(name)
	if i := strings.LastIndex(name, " "); i > 0 {
		return strings.TrimSpace(name[:i]), strings.TrimSpace(name[i+1:])
	}
	return name, ""
}

func pageParams(r *http.Request) (page, size int) {
	page, _ = strconv.Atoi(r.URL.Query().Get("page"))
	size, _ = strconv.Atoi(r.URL.Query().Get("pageSize"))
	page = min(max(page, 1), 1_000_000)
	if size < 1 || size > 100 {
		size = 20
	}
	return
}

func paginated(data any, total, page, size int) map[string]any {
	pages := (total + size - 1) / size
	return map[string]any{
		"data": data, "total": total, "page": page, "pageSize": size,
		"totalPages": pages, "hasMore": page < pages,
	}
}
