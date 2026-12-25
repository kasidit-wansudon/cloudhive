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

	"github.com/kasidit-wansudon/cloudhive/internal/pkg/database"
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
	(SELECT COUNT(*) FROM current_members m WHERE m.tenant_id = t.id)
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
	role, status, err := a.membership(r.Context(), tenantID, p.UserID)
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
	if status == statusSuspended && !p.IsPlatformAdmin {
		writeSuspended(w)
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
	param := func(name string) string { return strings.TrimSpace(r.URL.Query().Get(name)) }
	// strpos, not LIKE: % and _ would match anything.
	where := ` WHERE (strpos(LOWER(t.name), $1) > 0 OR strpos(t.slug, $1) > 0)`
	args := []any{strings.ToLower(param("search"))}
	for _, column := range []string{"status", "plan"} {
		if v := param(column); v != "" {
			args = append(args, v)
			where += ` AND t.` + column + ` = $` + itoa(len(args))
		}
	}
	if !p.IsPlatformAdmin {
		args = append(args, p.UserID)
		where += ` AND EXISTS (SELECT 1 FROM tenant_members m WHERE m.tenant_id = t.id AND m.user_id = $` + itoa(len(args)) + `)`
	}
	ctx := r.Context()
	if err := a.settlePlans(ctx, ""); err != nil {
		a.internal(w, r, err)
		return
	}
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
		if t.Status == statusSuspended && !p.IsPlatformAdmin {
			// What a member still sees of a suspended organization: enough to name it.
			t.OwnerID, t.LogoURL, t.Settings, t.UserCount = "", "", map[string]any{}, 0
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
	if err := a.settlePlans(r.Context(), id); err != nil {
		a.internal(w, r, err)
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
	if bad := nameProblem(in.Name, "name"); bad != nil {
		errs["name"] = bad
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

const maxSettings = 4096 // characters of JSON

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
	patch := map[string]any{}
	for k, v := range in.Settings {
		patch[k] = v
	}
	if in.LogoURL != nil {
		patch["logoUrl"] = *in.LogoURL
	}
	settings, _ := json.Marshal(patch)
	if logo, _ := patch["logoUrl"].(string); logo != "" && (len(logo) > 500 || !strings.HasPrefix(strings.ToLower(logo), "https://")) {
		writeValidation(w, map[string][]string{"logoUrl": {"logo address must start with https:// and have at most 500 characters"}})
		return
	}
	ctx := r.Context()
	var size int
	if err := a.db.QueryRow(ctx, `SELECT length((settings || $2::jsonb)::text) FROM tenants WHERE id = $1`, id, settings).Scan(&size); err != nil {
		a.internal(w, r, err)
		return
	}
	if size > maxSettings || len(settings) > maxSettings {
		writeValidation(w, map[string][]string{"settings": {"settings must be at most " + itoa(maxSettings) + " characters"}})
		return
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if bad := nameProblem(name, "name"); bad != nil {
			writeValidation(w, map[string][]string{"name": bad})
			return
		}
		if _, err := a.db.Exec(ctx, `UPDATE tenants SET name = $2 WHERE id = $1`, id, name); err != nil {
			a.internal(w, r, err)
			return
		}
	}
	if len(patch) > 0 {
		if _, err := a.db.Exec(ctx, `UPDATE tenants SET settings = settings || $2::jsonb WHERE id = $1`, id, settings); err != nil {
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
	a.setTenantStatus(w, r, p, statusSuspended)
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
	rows, err := a.db.Query(ctx, `SELECT m.user_id, m.role, m.joined_at FROM current_members m WHERE m.tenant_id = $1 ORDER BY m.joined_at`, id)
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

var (
	errMemberGone = errors.New("member not found")
	errLastOwner  = errors.New("a tenant must keep at least one owner")
)

// changeMember changes or removes a member and stops the links of somebody who may no longer invite.
// The lock on the tenant makes sure that of two owners who step down at the same moment, one stays.
func (a *v1API) changeMember(ctx context.Context, tenantID, userID string, staysOwner bool, change string, args ...any) error {
	return database.WithTx(ctx, a.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM tenants WHERE id = $1 FOR UPDATE`, tenantID); err != nil {
			return err
		}
		var owner, otherOwner bool
		err := tx.QueryRow(ctx, `
			SELECT m.role = 'owner', EXISTS (SELECT 1 FROM current_members o WHERE o.tenant_id = $1 AND o.role = 'owner' AND o.user_id <> $2)
			FROM current_members m WHERE m.tenant_id = $1 AND m.user_id = $2`, tenantID, userID).Scan(&owner, &otherOwner)
		if errors.Is(err, pgx.ErrNoRows) {
			return errMemberGone
		}
		if err != nil {
			return err
		}
		if owner && !staysOwner && !otherOwner {
			return errLastOwner
		}
		if _, err := tx.Exec(ctx, change, append([]any{tenantID, userID}, args...)...); err != nil {
			return err
		}
		return disableLinks(ctx, tx, userID, tenantID)
	})
}

func (a *v1API) writeChangeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, errMemberGone):
		writeErr(w, http.StatusNotFound, "NOT_FOUND", err.Error())
	case errors.Is(err, errLastOwner):
		writeErr(w, http.StatusConflict, "LAST_OWNER", err.Error())
	default:
		a.internal(w, r, err)
	}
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
	if err := a.changeMember(ctx, id, target, in.Role == "owner",
		`UPDATE tenant_members SET role = $3 WHERE tenant_id = $1 AND user_id = $2`, in.Role); err != nil {
		a.writeChangeError(w, r, err)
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
	if current == "owner" && callerRole != "owner" && !p.IsPlatformAdmin {
		writeErr(w, http.StatusForbidden, "FORBIDDEN", "only an owner can remove an owner")
		return
	}
	if err := a.changeMember(ctx, id, target, false,
		`DELETE FROM tenant_members WHERE tenant_id = $1 AND user_id = $2`); err != nil {
		a.writeChangeError(w, r, err)
		return
	}
	a.audit(ctx, r, id, p.UserID, "member.removed", "tenant_member", target, nil)
	w.WriteHeader(http.StatusNoContent)
}

func itoa(n int) string { return strconv.Itoa(n) }
