package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type tenantJSON struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Slug      string         `json:"slug"`
	Plan      string         `json:"plan"`
	Status    string         `json:"status"`
	OwnerID   string         `json:"ownerId"`
	LogoURL   string         `json:"logoUrl,omitempty"`
	Settings  map[string]any `json:"settings"`
	UserCount int            `json:"userCount"`
	CreatedAt time.Time      `json:"createdAt"`
	UpdatedAt time.Time      `json:"updatedAt"`
}

const tenantSelect = `SELECT t.id, t.name, t.slug, t.plan, t.status, t.settings, t.created_at, t.updated_at,
	COALESCE((SELECT m.user_id::text FROM tenant_members m WHERE m.tenant_id = t.id AND m.role = 'owner' ORDER BY m.joined_at LIMIT 1), ''),
	(SELECT COUNT(*) FROM tenant_members m WHERE m.tenant_id = t.id)
	FROM tenants t`

func scanTenant(row pgx.Row) (*tenantJSON, error) {
	t := &tenantJSON{}
	var settings []byte
	if err := row.Scan(&t.ID, &t.Name, &t.Slug, &t.Plan, &t.Status, &settings, &t.CreatedAt, &t.UpdatedAt, &t.OwnerID, &t.UserCount); err != nil {
		return nil, err
	}
	_ = json.Unmarshal(settings, &t.Settings)
	if t.Settings == nil {
		t.Settings = map[string]any{}
	}
	if logo, ok := t.Settings["logoUrl"].(string); ok {
		t.LogoURL = logo
	}
	return t, nil
}

var tenantRoles = map[string]bool{"owner": true, "admin": true, "member": true, "viewer": true}

// tenantAccess loads the tenant role of the caller for {id}; platform admins get "platform".
// It writes the error response itself and returns ok=false when access is denied.
func (a *v1API) tenantAccess(w http.ResponseWriter, r *http.Request, p *principal, allowed ...string) (tenantID, role string, ok bool) {
	tenantID = r.PathValue("id")
	if !isUUID(tenantID) {
		writeErr(w, http.StatusNotFound, "NOT_FOUND", "tenant not found")
		return "", "", false
	}
	role, err := a.memberRole(r.Context(), tenantID, p.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		if p.IsPlatformAdmin {
			return tenantID, "platform", true
		}
		writeErr(w, http.StatusNotFound, "NOT_FOUND", "tenant not found")
		return "", "", false
	}
	if err != nil {
		a.internal(w, r, err)
		return "", "", false
	}
	if p.IsPlatformAdmin || len(allowed) == 0 {
		return tenantID, role, true
	}
	for _, al := range allowed {
		if role == al {
			return tenantID, role, true
		}
	}
	writeErr(w, http.StatusForbidden, "FORBIDDEN", "your role does not allow this action")
	return "", "", false
}

func (a *v1API) listTenants(w http.ResponseWriter, r *http.Request, p *principal) {
	page, size := pageParams(r)
	search := "%" + strings.ToLower(strings.TrimSpace(r.URL.Query().Get("search"))) + "%"
	where := ` WHERE (LOWER(t.name) LIKE $1 OR t.slug LIKE $1)`
	args := []any{search}
	if !p.IsPlatformAdmin {
		where += ` AND EXISTS (SELECT 1 FROM tenant_members m WHERE m.tenant_id = t.id AND m.user_id = $2)`
		args = append(args, p.UserID)
	}
	ctx := r.Context()
	var total int
	if err := a.db.QueryRow(ctx, `SELECT COUNT(*) FROM tenants t`+where, args...).Scan(&total); err != nil {
		a.internal(w, r, err)
		return
	}
	n := len(args)
	args = append(args, size, (page-1)*size)
	rows, err := a.db.Query(ctx, tenantSelect+where+` ORDER BY t.created_at DESC LIMIT $`+itoa(n+1)+` OFFSET $`+itoa(n+2), args...)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	defer rows.Close()
	list := []*tenantJSON{}
	for rows.Next() {
		t, err := scanTenant(rows)
		if err != nil {
			a.internal(w, r, err)
			return
		}
		list = append(list, t)
	}
	writeJSONv1(w, http.StatusOK, paginated(list, total, page, size))
}

func (a *v1API) getTenant(w http.ResponseWriter, r *http.Request, p *principal) {
	id, _, ok := a.tenantAccess(w, r, p)
	if !ok {
		return
	}
	a.writeTenant(w, r, id, http.StatusOK)
}

func (a *v1API) writeTenant(w http.ResponseWriter, r *http.Request, id string, status int) {
	t, err := scanTenant(a.db.QueryRow(r.Context(), tenantSelect+` WHERE t.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "NOT_FOUND", "tenant not found")
		return
	}
	if err != nil {
		a.internal(w, r, err)
		return
	}
	writeJSONv1(w, status, t)
}

func (a *v1API) createTenant(w http.ResponseWriter, r *http.Request, p *principal) {
	var in struct {
		Name string `json:"name"`
		Slug string `json:"slug"`
	}
	if !decodeBody(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	in.Slug = strings.ToLower(strings.TrimSpace(in.Slug))
	errs := map[string][]string{}
	if in.Name == "" {
		errs["name"] = []string{"name is required"}
	}
	if !slugRe.MatchString(in.Slug) {
		errs["slug"] = []string{"slug must be 3-50 chars: lowercase letters, digits, dashes"}
	}
	if len(errs) > 0 {
		writeValidation(w, errs)
		return
	}
	ctx := r.Context()
	tx, err := a.db.Begin(ctx)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var id string
	err = tx.QueryRow(ctx, `INSERT INTO tenants (name, slug) VALUES ($1, $2) RETURNING id`, in.Name, in.Slug).Scan(&id)
	if isUniqueViolation(err) {
		writeValidation(w, map[string][]string{"slug": {"this slug is already taken"}})
		return
	}
	if err != nil {
		a.internal(w, r, err)
		return
	}
	if _, err = tx.Exec(ctx, `INSERT INTO tenant_members (tenant_id, user_id, role) VALUES ($1, $2, 'owner')`, id, p.UserID); err != nil {
		a.internal(w, r, err)
		return
	}
	if err = tx.Commit(ctx); err != nil {
		a.internal(w, r, err)
		return
	}
	a.audit(ctx, r, id, p.UserID, "tenant.created", "tenant", id, in)
	a.writeTenant(w, r, id, http.StatusCreated)
}

func (a *v1API) updateTenant(w http.ResponseWriter, r *http.Request, p *principal) {
	id, _, ok := a.tenantAccess(w, r, p, "owner", "admin")
	if !ok {
		return
	}
	var in struct {
		Name     *string        `json:"name"`
		Settings map[string]any `json:"settings"`
		LogoURL  *string        `json:"logoUrl"`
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
		if _, err := a.db.Exec(ctx, `UPDATE tenants SET name = $2 WHERE id = $1`, id, name); err != nil {
			a.internal(w, r, err)
			return
		}
	}
	patch := map[string]any{}
	for k, v := range in.Settings {
		patch[k] = v
	}
	if in.LogoURL != nil {
		patch["logoUrl"] = *in.LogoURL
	}
	if len(patch) > 0 {
		b, _ := json.Marshal(patch)
		if _, err := a.db.Exec(ctx, `UPDATE tenants SET settings = settings || $2::jsonb WHERE id = $1`, id, b); err != nil {
			a.internal(w, r, err)
			return
		}
	}
	a.audit(ctx, r, id, p.UserID, "tenant.updated", "tenant", id, in)
	a.writeTenant(w, r, id, http.StatusOK)
}

func (a *v1API) deleteTenant(w http.ResponseWriter, r *http.Request, p *principal) {
	id, _, ok := a.tenantAccess(w, r, p, "owner")
	if !ok {
		return
	}
	if _, err := a.db.Exec(r.Context(), `DELETE FROM tenants WHERE id = $1`, id); err != nil {
		a.internal(w, r, err)
		return
	}
	a.audit(r.Context(), r, "", p.UserID, "tenant.deleted", "tenant", id, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (a *v1API) setTenantStatus(w http.ResponseWriter, r *http.Request, p *principal, status string) {
	if !p.IsPlatformAdmin {
		writeErr(w, http.StatusForbidden, "FORBIDDEN", "platform admin only")
		return
	}
	id := r.PathValue("id")
	if !isUUID(id) {
		writeErr(w, http.StatusNotFound, "NOT_FOUND", "tenant not found")
		return
	}
	tag, err := a.db.Exec(r.Context(), `UPDATE tenants SET status = $2 WHERE id = $1`, id, status)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	if tag.RowsAffected() == 0 {
		writeErr(w, http.StatusNotFound, "NOT_FOUND", "tenant not found")
		return
	}
	a.audit(r.Context(), r, id, p.UserID, "tenant."+status, "tenant", id, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (a *v1API) suspendTenant(w http.ResponseWriter, r *http.Request, p *principal) {
	a.setTenantStatus(w, r, p, "suspended")
}

func (a *v1API) activateTenant(w http.ResponseWriter, r *http.Request, p *principal) {
	a.setTenantStatus(w, r, p, "active")
}

// ==================== Members ====================

type memberJSON struct {
	UserID   string    `json:"userId"`
	User     *userJSON `json:"user"`
	Role     string    `json:"role"`
	JoinedAt time.Time `json:"joinedAt"`
}

func (a *v1API) listMembers(w http.ResponseWriter, r *http.Request, p *principal) {
	id, _, ok := a.tenantAccess(w, r, p)
	if !ok {
		return
	}
	ctx := r.Context()
	rows, err := a.db.Query(ctx, `SELECT m.user_id, m.role, m.joined_at FROM tenant_members m WHERE m.tenant_id = $1 ORDER BY m.joined_at`, id)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	type row struct {
		uid, role string
		joined    time.Time
	}
	var raw []row
	for rows.Next() {
		var x row
		if err := rows.Scan(&x.uid, &x.role, &x.joined); err != nil {
			rows.Close()
			a.internal(w, r, err)
			return
		}
		raw = append(raw, x)
	}
	rows.Close()
	list := []memberJSON{}
	for _, x := range raw {
		u, err := a.loadUser(ctx, x.uid, id, x.role)
		if err != nil {
			a.internal(w, r, err)
			return
		}
		list = append(list, memberJSON{UserID: x.uid, User: u, Role: x.role, JoinedAt: x.joined})
	}
	writeJSONv1(w, http.StatusOK, list)
}

func (a *v1API) inviteMember(w http.ResponseWriter, r *http.Request, p *principal) {
	id, _, ok := a.tenantAccess(w, r, p, "owner", "admin")
	if !ok {
		return
	}
	var in struct {
		Email string `json:"email"`
		Role  string `json:"role"`
	}
	if !decodeBody(w, r, &in) {
		return
	}
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	if in.Role == "" {
		in.Role = "member"
	}
	errs := map[string][]string{}
	if !validEmail(in.Email) {
		errs["email"] = []string{"a valid email is required"}
	}
	if !tenantRoles[in.Role] || in.Role == "owner" {
		errs["role"] = []string{"role must be admin, member or viewer"}
	}
	if len(errs) > 0 {
		writeValidation(w, errs)
		return
	}
	ctx := r.Context()
	// Enforce the plan's seat limit.
	var planID string
	var members int
	if err := a.db.QueryRow(ctx, `SELECT plan, (SELECT COUNT(*) FROM tenant_members WHERE tenant_id = $1) FROM tenants WHERE id = $1`, id).Scan(&planID, &members); err != nil {
		a.internal(w, r, err)
		return
	}
	if plan, ok := findPlan(planID); ok && plan.Limits.MaxUsers > 0 && members >= plan.Limits.MaxUsers {
		writeErr(w, http.StatusPaymentRequired, "SEAT_LIMIT", "your plan's member limit is reached; upgrade to add more")
		return
	}
	tx, err := a.db.Begin(ctx)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Unknown emails get a placeholder account (status 'invited', no password);
	// registering with that email later claims it.
	var userID string
	err = tx.QueryRow(ctx, `
		INSERT INTO users (email, status) VALUES ($1, 'invited')
		ON CONFLICT (email) DO UPDATE SET email = EXCLUDED.email RETURNING id`, in.Email).Scan(&userID)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	_, err = tx.Exec(ctx, `INSERT INTO tenant_members (tenant_id, user_id, role, invited_by) VALUES ($1, $2, $3, $4)`,
		id, userID, in.Role, p.UserID)
	if isUniqueViolation(err) {
		writeErr(w, http.StatusConflict, "ALREADY_MEMBER", "this user is already a member")
		return
	}
	if err != nil {
		a.internal(w, r, err)
		return
	}
	if err = tx.Commit(ctx); err != nil {
		a.internal(w, r, err)
		return
	}
	a.audit(ctx, r, id, p.UserID, "member.invited", "tenant_member", userID, in)
	writeJSONv1(w, http.StatusCreated, map[string]string{"userId": userID, "role": in.Role})
}

// ownerCount returns how many owners a tenant has.
func (a *v1API) ownerCount(ctx context.Context, tenantID string) (int, error) {
	var n int
	err := a.db.QueryRow(ctx, `SELECT COUNT(*) FROM tenant_members WHERE tenant_id = $1 AND role = 'owner'`, tenantID).Scan(&n)
	return n, err
}

func (a *v1API) updateMemberRole(w http.ResponseWriter, r *http.Request, p *principal) {
	id, callerRole, ok := a.tenantAccess(w, r, p, "owner", "admin")
	if !ok {
		return
	}
	var in struct {
		Role string `json:"role"`
	}
	if !decodeBody(w, r, &in) {
		return
	}
	if !tenantRoles[in.Role] {
		writeValidation(w, map[string][]string{"role": {"role must be owner, admin, member or viewer"}})
		return
	}
	ctx := r.Context()
	target := r.PathValue("userID")
	current, err := a.memberRole(ctx, id, target)
	if err != nil {
		writeErr(w, http.StatusNotFound, "NOT_FOUND", "member not found")
		return
	}
	// Only owners may grant or take away ownership.
	if (in.Role == "owner" || current == "owner") && callerRole != "owner" && !p.IsPlatformAdmin {
		writeErr(w, http.StatusForbidden, "FORBIDDEN", "only an owner can change ownership")
		return
	}
	if current == "owner" && in.Role != "owner" {
		if n, err := a.ownerCount(ctx, id); err != nil || n <= 1 {
			writeErr(w, http.StatusConflict, "LAST_OWNER", "a tenant must keep at least one owner")
			return
		}
	}
	if _, err := a.db.Exec(ctx, `UPDATE tenant_members SET role = $3 WHERE tenant_id = $1 AND user_id = $2`, id, target, in.Role); err != nil {
		a.internal(w, r, err)
		return
	}
	a.audit(ctx, r, id, p.UserID, "member.role_changed", "tenant_member", target, in)
	w.WriteHeader(http.StatusNoContent)
}

func (a *v1API) removeMember(w http.ResponseWriter, r *http.Request, p *principal) {
	id, callerRole, ok := a.tenantAccess(w, r, p)
	if !ok {
		return
	}
	ctx := r.Context()
	target := r.PathValue("userID")
	// Members may remove themselves; otherwise owner/admin only.
	if target != p.UserID && callerRole != "owner" && callerRole != "admin" && !p.IsPlatformAdmin {
		writeErr(w, http.StatusForbidden, "FORBIDDEN", "your role does not allow this action")
		return
	}
	current, err := a.memberRole(ctx, id, target)
	if err != nil {
		writeErr(w, http.StatusNotFound, "NOT_FOUND", "member not found")
		return
	}
	if current == "owner" {
		if callerRole != "owner" && !p.IsPlatformAdmin {
			writeErr(w, http.StatusForbidden, "FORBIDDEN", "only an owner can remove an owner")
			return
		}
		if n, err := a.ownerCount(ctx, id); err != nil || n <= 1 {
			writeErr(w, http.StatusConflict, "LAST_OWNER", "a tenant must keep at least one owner")
			return
		}
	}
	if _, err := a.db.Exec(ctx, `DELETE FROM tenant_members WHERE tenant_id = $1 AND user_id = $2`, id, target); err != nil {
		a.internal(w, r, err)
		return
	}
	a.audit(ctx, r, id, p.UserID, "member.removed", "tenant_member", target, nil)
	w.WriteHeader(http.StatusNoContent)
}

func itoa(n int) string { return strconv.Itoa(n) }
