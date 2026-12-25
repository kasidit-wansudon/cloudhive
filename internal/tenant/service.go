package tenant

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/kasidit-wansudon/cloudhive/internal/pkg/errors"
	"github.com/kasidit-wansudon/cloudhive/internal/tenant/config"
	"github.com/kasidit-wansudon/cloudhive/internal/tenant/isolation"
	"github.com/kasidit-wansudon/cloudhive/internal/tenant/resolver"
)

var slugRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,62}$`)

// MemberRole represents the role a user holds within a tenant.
type MemberRole string

const (
	RoleOwner  MemberRole = "owner"
	RoleAdmin  MemberRole = "admin"
	RoleMember MemberRole = "member"
	RoleViewer MemberRole = "viewer"
)

// ValidRole returns true when the value is a recognised role.
func ValidRole(r MemberRole) bool {
	switch r {
	case RoleOwner, RoleAdmin, RoleMember, RoleViewer:
		return true
	}
	return false
}

// TenantMember links a user to a tenant with a role.
type TenantMember struct {
	TenantID  string     `json:"tenant_id"`
	UserID    string     `json:"user_id"`
	Email     string     `json:"email"`
	Role      MemberRole `json:"role"`
	JoinedAt  time.Time  `json:"joined_at"`
}

// CreateTenantInput carries the data required to provision a new tenant.
type CreateTenantInput struct {
	Name   string `json:"name"`
	Slug   string `json:"slug"`
	Domain string `json:"domain"`
	Plan   string `json:"plan"`
	// OwnerID is the user who creates and owns the tenant.
	OwnerID string `json:"owner_id"`
}

// Validate checks that all required fields are present and well-formed.
func (in *CreateTenantInput) Validate() *errors.AppError {
	issues := make(map[string]string)
	if strings.TrimSpace(in.Name) == "" {
		issues["name"] = "name is required"
	}
	if !slugRe.MatchString(in.Slug) {
		issues["slug"] = "slug must be lowercase alphanumeric with hyphens, 2-63 chars"
	}
	if strings.TrimSpace(in.OwnerID) == "" {
		issues["owner_id"] = "owner_id is required"
	}
	if in.Plan == "" {
		in.Plan = "free"
	}
	if len(issues) > 0 {
		return errors.Validation(issues)
	}
	return nil
}

// UpdateTenantInput carries optional fields for updating a tenant.
type UpdateTenantInput struct {
	Name   *string `json:"name,omitempty"`
	Domain *string `json:"domain,omitempty"`
	Plan   *string `json:"plan,omitempty"`
}

// ---------- Plan limits ----------

// planLimits maps plan names to their quotas.
var planLimits = map[string]config.Limits{
	"free":       {MaxUsers: 5, MaxStorage: 1 * 1024 * 1024 * 1024, MaxAPIRequests: 1000},
	"starter":    {MaxUsers: 20, MaxStorage: 10 * 1024 * 1024 * 1024, MaxAPIRequests: 50000},
	"business":   {MaxUsers: 100, MaxStorage: 100 * 1024 * 1024 * 1024, MaxAPIRequests: 500000},
	"enterprise": {MaxUsers: 0, MaxStorage: 0, MaxAPIRequests: 0}, // 0 = unlimited
}

// LimitsForPlan returns the quotas associated with a plan name.
func LimitsForPlan(plan string) config.Limits {
	if l, ok := planLimits[plan]; ok {
		return l
	}
	return planLimits["free"]
}

// ---------- TenantService ----------

// TenantService orchestrates tenant lifecycle operations.
type TenantService struct {
	DB        *sql.DB
	Isolator  isolation.Isolator
	ConfigSvc *config.ConfigService
}

// NewTenantService wires up a TenantService.
func NewTenantService(db *sql.DB, iso isolation.Isolator, cfgSvc *config.ConfigService) *TenantService {
	return &TenantService{DB: db, Isolator: iso, ConfigSvc: cfgSvc}
}

// Create provisions a new tenant, its schema, and adds the owner as first member.
func (s *TenantService) Create(ctx context.Context, in CreateTenantInput) (*resolver.Tenant, error) {
	if appErr := in.Validate(); appErr != nil {
		return nil, appErr
	}

	now := time.Now().UTC()
	t := &resolver.Tenant{
		ID:        generateID(),
		Slug:      in.Slug,
		Name:      in.Name,
		Domain:    in.Domain,
		Plan:      in.Plan,
		Status:    resolver.StatusTrial,
		Settings:  make(map[string]string),
		CreatedAt: now,
		UpdatedAt: now,
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, errors.Wrap(errors.CodeInternal, "begin tx", err)
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.ExecContext(ctx,
		`INSERT INTO tenants (id, slug, name, domain, plan, status, created_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		t.ID, t.Slug, t.Name, t.Domain, t.Plan, string(t.Status), t.CreatedAt, t.UpdatedAt)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate") || strings.Contains(err.Error(), "unique") {
			return nil, errors.Conflict("tenant slug already exists")
		}
		return nil, errors.Wrap(errors.CodeInternal, "insert tenant", err)
	}

	_, err = tx.ExecContext(ctx,
		`INSERT INTO tenant_members (tenant_id, user_id, role, joined_at) VALUES ($1,$2,$3,$4)`,
		t.ID, in.OwnerID, string(RoleOwner), now)
	if err != nil {
		return nil, errors.Wrap(errors.CodeInternal, "insert owner member", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, errors.Wrap(errors.CodeInternal, "commit tx", err)
	}

	// Create the tenant schema asynchronously-safe — failures here are logged
	// but do not roll back the tenant record.
	if err := s.Isolator.EnsureSchema(ctx, in.Slug); err != nil {
		// In production this would go to a logger; for now we wrap it.
		return t, fmt.Errorf("tenant created but schema provisioning failed: %w", err)
	}

	return t, nil
}

// GetByID retrieves a tenant by primary key.
func (s *TenantService) GetByID(ctx context.Context, id string) (*resolver.Tenant, error) {
	return s.scanTenant(s.DB.QueryRowContext(ctx,
		`SELECT id,slug,name,domain,plan,status,created_at,updated_at FROM tenants WHERE id=$1`, id))
}

// GetBySlug retrieves a tenant by its unique slug.
func (s *TenantService) GetBySlug(ctx context.Context, slug string) (*resolver.Tenant, error) {
	return s.scanTenant(s.DB.QueryRowContext(ctx,
		`SELECT id,slug,name,domain,plan,status,created_at,updated_at FROM tenants WHERE slug=$1`, slug))
}

// Update patches mutable tenant fields.
func (s *TenantService) Update(ctx context.Context, id string, in UpdateTenantInput) (*resolver.Tenant, error) {
	t, err := s.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if in.Name != nil {
		t.Name = *in.Name
	}
	if in.Domain != nil {
		t.Domain = *in.Domain
	}
	if in.Plan != nil {
		t.Plan = *in.Plan
	}
	t.UpdatedAt = time.Now().UTC()

	_, err = s.DB.ExecContext(ctx,
		`UPDATE tenants SET name=$1, domain=$2, plan=$3, updated_at=$4 WHERE id=$5`,
		t.Name, t.Domain, t.Plan, t.UpdatedAt, t.ID)
	if err != nil {
		return nil, errors.Wrap(errors.CodeInternal, "update tenant", err)
	}
	return t, nil
}

// Delete soft-deletes (or hard-deletes) a tenant.
func (s *TenantService) Delete(ctx context.Context, id string) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM tenants WHERE id=$1`, id)
	if err != nil {
		return errors.Wrap(errors.CodeInternal, "delete tenant", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return errors.NotFound("tenant")
	}
	return nil
}

// Suspend marks a tenant as suspended.
func (s *TenantService) Suspend(ctx context.Context, id string) error {
	return s.setStatus(ctx, id, resolver.StatusSuspended)
}

// Activate marks a tenant as active.
func (s *TenantService) Activate(ctx context.Context, id string) error {
	return s.setStatus(ctx, id, resolver.StatusActive)
}

func (s *TenantService) setStatus(ctx context.Context, id string, status resolver.TenantStatus) error {
	res, err := s.DB.ExecContext(ctx,
		`UPDATE tenants SET status=$1, updated_at=$2 WHERE id=$3`,
		string(status), time.Now().UTC(), id)
	if err != nil {
		return errors.Wrap(errors.CodeInternal, "set status", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return errors.NotFound("tenant")
	}
	return nil
}

// ---------- Member management ----------

// InviteMember adds a user to a tenant. In a full implementation this would
// send an email invitation; here it directly inserts a membership row.
func (s *TenantService) InviteMember(ctx context.Context, tenantID, email string, role MemberRole) (*TenantMember, error) {
	if !ValidRole(role) {
		return nil, errors.BadRequest("invalid role")
	}
	if err := s.checkMemberLimit(ctx, tenantID); err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	m := &TenantMember{
		TenantID: tenantID,
		UserID:   generateID(), // placeholder; in reality resolved from email
		Email:    email,
		Role:     role,
		JoinedAt: now,
	}

	_, err := s.DB.ExecContext(ctx,
		`INSERT INTO tenant_members (tenant_id, user_id, email, role, joined_at) VALUES ($1,$2,$3,$4,$5)`,
		m.TenantID, m.UserID, m.Email, string(m.Role), m.JoinedAt)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate") || strings.Contains(err.Error(), "unique") {
			return nil, errors.Conflict("user is already a member")
		}
		return nil, errors.Wrap(errors.CodeInternal, "invite member", err)
	}
	return m, nil
}

// RemoveMember removes a user from a tenant.
func (s *TenantService) RemoveMember(ctx context.Context, tenantID, userID string) error {
	res, err := s.DB.ExecContext(ctx,
		`DELETE FROM tenant_members WHERE tenant_id=$1 AND user_id=$2`, tenantID, userID)
	if err != nil {
		return errors.Wrap(errors.CodeInternal, "remove member", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return errors.NotFound("member")
	}
	return nil
}

// UpdateMemberRole changes a member's role.
func (s *TenantService) UpdateMemberRole(ctx context.Context, tenantID, userID string, role MemberRole) error {
	if !ValidRole(role) {
		return errors.BadRequest("invalid role")
	}
	res, err := s.DB.ExecContext(ctx,
		`UPDATE tenant_members SET role=$1 WHERE tenant_id=$2 AND user_id=$3`,
		string(role), tenantID, userID)
	if err != nil {
		return errors.Wrap(errors.CodeInternal, "update member role", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return errors.NotFound("member")
	}
	return nil
}

// ListMembers returns all members of a tenant.
func (s *TenantService) ListMembers(ctx context.Context, tenantID string) ([]TenantMember, error) {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT tenant_id, user_id, COALESCE(email,''), role, joined_at
		 FROM tenant_members WHERE tenant_id=$1 ORDER BY joined_at`, tenantID)
	if err != nil {
		return nil, errors.Wrap(errors.CodeInternal, "list members", err)
	}
	defer rows.Close()

	var members []TenantMember
	for rows.Next() {
		var m TenantMember
		var role string
		if err := rows.Scan(&m.TenantID, &m.UserID, &m.Email, &role, &m.JoinedAt); err != nil {
			return nil, errors.Wrap(errors.CodeInternal, "scan member", err)
		}
		m.Role = MemberRole(role)
		members = append(members, m)
	}
	return members, rows.Err()
}

// ---------- Internal helpers ----------

func (s *TenantService) scanTenant(row *sql.Row) (*resolver.Tenant, error) {
	var t resolver.Tenant
	var status string
	err := row.Scan(&t.ID, &t.Slug, &t.Name, &t.Domain, &t.Plan, &status, &t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, errors.NotFound("tenant")
		}
		return nil, errors.Wrap(errors.CodeInternal, "scan tenant", err)
	}
	t.Status = resolver.TenantStatus(status)
	return &t, nil
}

func (s *TenantService) checkMemberLimit(ctx context.Context, tenantID string) error {
	t, err := s.GetByID(ctx, tenantID)
	if err != nil {
		return err
	}
	limits := LimitsForPlan(t.Plan)
	if limits.MaxUsers == 0 { // unlimited
		return nil
	}

	var count int
	err = s.DB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM tenant_members WHERE tenant_id=$1`, tenantID).Scan(&count)
	if err != nil {
		return errors.Wrap(errors.CodeInternal, "count members", err)
	}
	if count >= limits.MaxUsers {
		return errors.BadRequest(fmt.Sprintf("member limit of %d reached for plan %q", limits.MaxUsers, t.Plan))
	}
	return nil
}

// generateID returns a time-sortable unique ID.  In production this would use
// ULID or UUID; here we derive one from the current nanosecond timestamp.
func generateID() string {
	return fmt.Sprintf("tnt_%d", time.Now().UnixNano())
}
