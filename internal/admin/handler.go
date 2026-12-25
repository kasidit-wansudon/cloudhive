// Package admin provides HTTP handlers for the CloudHive admin panel. All
// routes require the super_admin role and expose tenant management,
// impersonation, audit log access, analytics, and system health endpoints.
package admin

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/kasidit-wansudon/cloudhive/internal/admin/analytics"
	"github.com/kasidit-wansudon/cloudhive/internal/admin/audit"
	"github.com/kasidit-wansudon/cloudhive/internal/admin/impersonate"
	"github.com/kasidit-wansudon/cloudhive/internal/pkg/logger"

	"github.com/jackc/pgx/v5/pgxpool"
)

// AdminHandler holds dependencies for all admin HTTP handlers.
type AdminHandler struct {
	db            *pgxpool.Pool
	analytics     *analytics.AnalyticsService
	impersonation *impersonate.ImpersonationService
	audit         *audit.AuditService
	log           *logger.Logger
}

// NewAdminHandler creates an AdminHandler with all required services.
func NewAdminHandler(
	db *pgxpool.Pool,
	analyticsService *analytics.AnalyticsService,
	impersonationService *impersonate.ImpersonationService,
	auditService *audit.AuditService,
	log *logger.Logger,
) *AdminHandler {
	return &AdminHandler{
		db:            db,
		analytics:     analyticsService,
		impersonation: impersonationService,
		audit:         auditService,
		log:           log,
	}
}

// RegisterRoutes attaches all admin routes to the given mux under /admin.
func (h *AdminHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/stats", h.requireSuperAdmin(h.GetStats))
	mux.HandleFunc("GET /admin/tenants", h.requireSuperAdmin(h.ListTenants))
	mux.HandleFunc("GET /admin/tenants/{id}", h.requireSuperAdmin(h.GetTenant))
	mux.HandleFunc("PUT /admin/tenants/{id}/suspend", h.requireSuperAdmin(h.SuspendTenant))
	mux.HandleFunc("PUT /admin/tenants/{id}/activate", h.requireSuperAdmin(h.ActivateTenant))
	mux.HandleFunc("GET /admin/users", h.requireSuperAdmin(h.ListUsers))
	mux.HandleFunc("GET /admin/users/{id}", h.requireSuperAdmin(h.GetUser))
	mux.HandleFunc("POST /admin/impersonate/{userID}", h.requireSuperAdmin(h.StartImpersonation))
	mux.HandleFunc("DELETE /admin/impersonate", h.requireSuperAdmin(h.EndImpersonation))
	mux.HandleFunc("GET /admin/audit", h.requireSuperAdmin(h.QueryAuditLog))
	mux.HandleFunc("GET /admin/audit/export", h.requireSuperAdmin(h.ExportAuditLog))
	mux.HandleFunc("GET /admin/health", h.requireSuperAdmin(h.GetHealth))
}

// requireSuperAdmin is middleware that checks the X-User-Role header for the
// super_admin role. In production this would verify a JWT claim.
func (h *AdminHandler) requireSuperAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		role := r.Header.Get("X-User-Role")
		if role != "super_admin" {
			h.writeError(w, http.StatusForbidden, "FORBIDDEN", "super_admin role required")
			return
		}
		next(w, r)
	}
}

// ---------- Handlers ----------

// GetStats returns dashboard analytics.
func (h *AdminHandler) GetStats(w http.ResponseWriter, r *http.Request) {
	periodStr := r.URL.Query().Get("period")
	period := 30 * 24 * time.Hour // default 30 days
	if d, err := time.ParseDuration(periodStr); err == nil && d > 0 {
		period = d
	}

	stats, err := h.analytics.GetDashboardStats(r.Context(), period)
	if err != nil {
		h.log.WithError(err).Error("admin: failed to get dashboard stats")
		h.writeError(w, http.StatusInternalServerError, "INTERNAL", "failed to retrieve stats")
		return
	}
	h.writeJSON(w, http.StatusOK, stats)
}

// ListTenants returns a paginated list of all tenants.
func (h *AdminHandler) ListTenants(w http.ResponseWriter, r *http.Request) {
	page, perPage := h.pagination(r)
	offset := (page - 1) * perPage

	rows, err := h.db.Query(r.Context(),
		"SELECT id, slug, name, domain, plan, status, created_at, updated_at FROM tenants ORDER BY created_at DESC LIMIT $1 OFFSET $2",
		perPage, offset,
	)
	if err != nil {
		h.writeError(w, http.StatusInternalServerError, "INTERNAL", "failed to list tenants")
		return
	}
	defer rows.Close()

	type tenantRow struct {
		ID        string    `json:"id"`
		Slug      string    `json:"slug"`
		Name      string    `json:"name"`
		Domain    string    `json:"domain"`
		Plan      string    `json:"plan"`
		Status    string    `json:"status"`
		CreatedAt time.Time `json:"created_at"`
		UpdatedAt time.Time `json:"updated_at"`
	}

	var tenants []tenantRow
	for rows.Next() {
		var t tenantRow
		if err := rows.Scan(&t.ID, &t.Slug, &t.Name, &t.Domain, &t.Plan, &t.Status, &t.CreatedAt, &t.UpdatedAt); err != nil {
			h.writeError(w, http.StatusInternalServerError, "INTERNAL", "failed to scan tenant")
			return
		}
		tenants = append(tenants, t)
	}
	h.writeJSON(w, http.StatusOK, map[string]interface{}{"tenants": tenants, "page": page, "per_page": perPage})
}

// GetTenant returns a single tenant by ID.
func (h *AdminHandler) GetTenant(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		h.writeError(w, http.StatusBadRequest, "BAD_REQUEST", "tenant id is required")
		return
	}

	var t struct {
		ID        string    `json:"id"`
		Slug      string    `json:"slug"`
		Name      string    `json:"name"`
		Domain    string    `json:"domain"`
		Plan      string    `json:"plan"`
		Status    string    `json:"status"`
		CreatedAt time.Time `json:"created_at"`
		UpdatedAt time.Time `json:"updated_at"`
	}
	err := h.db.QueryRow(r.Context(),
		"SELECT id, slug, name, domain, plan, status, created_at, updated_at FROM tenants WHERE id = $1", id,
	).Scan(&t.ID, &t.Slug, &t.Name, &t.Domain, &t.Plan, &t.Status, &t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		h.writeError(w, http.StatusNotFound, "NOT_FOUND", "tenant not found")
		return
	}
	h.writeJSON(w, http.StatusOK, t)
}

// SuspendTenant sets a tenant's status to suspended.
func (h *AdminHandler) SuspendTenant(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	tag, err := h.db.Exec(r.Context(), "UPDATE tenants SET status = 'suspended', updated_at = NOW() WHERE id = $1", id)
	if err != nil || tag.RowsAffected() == 0 {
		h.writeError(w, http.StatusNotFound, "NOT_FOUND", "tenant not found")
		return
	}
	h.audit.Log(audit.AuditEntry{
		ActorID: r.Header.Get("X-User-ID"), ActorType: audit.ActorAdmin,
		Action: "tenant.suspend", ResourceType: "tenant", ResourceID: id,
		IPAddress: r.RemoteAddr, UserAgent: r.UserAgent(),
	})
	h.writeJSON(w, http.StatusOK, map[string]string{"status": "suspended"})
}

// ActivateTenant sets a tenant's status to active.
func (h *AdminHandler) ActivateTenant(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	tag, err := h.db.Exec(r.Context(), "UPDATE tenants SET status = 'active', updated_at = NOW() WHERE id = $1", id)
	if err != nil || tag.RowsAffected() == 0 {
		h.writeError(w, http.StatusNotFound, "NOT_FOUND", "tenant not found")
		return
	}
	h.audit.Log(audit.AuditEntry{
		ActorID: r.Header.Get("X-User-ID"), ActorType: audit.ActorAdmin,
		Action: "tenant.activate", ResourceType: "tenant", ResourceID: id,
		IPAddress: r.RemoteAddr, UserAgent: r.UserAgent(),
	})
	h.writeJSON(w, http.StatusOK, map[string]string{"status": "active"})
}

// ListUsers returns a paginated list of all users across tenants.
func (h *AdminHandler) ListUsers(w http.ResponseWriter, r *http.Request) {
	page, perPage := h.pagination(r)
	offset := (page - 1) * perPage

	rows, err := h.db.Query(r.Context(),
		"SELECT id, tenant_id, email, name, role, status, created_at FROM users ORDER BY created_at DESC LIMIT $1 OFFSET $2",
		perPage, offset,
	)
	if err != nil {
		h.writeError(w, http.StatusInternalServerError, "INTERNAL", "failed to list users")
		return
	}
	defer rows.Close()

	type userRow struct {
		ID        string    `json:"id"`
		TenantID  string    `json:"tenant_id"`
		Email     string    `json:"email"`
		Name      string    `json:"name"`
		Role      string    `json:"role"`
		Status    string    `json:"status"`
		CreatedAt time.Time `json:"created_at"`
	}

	var users []userRow
	for rows.Next() {
		var u userRow
		if err := rows.Scan(&u.ID, &u.TenantID, &u.Email, &u.Name, &u.Role, &u.Status, &u.CreatedAt); err != nil {
			h.writeError(w, http.StatusInternalServerError, "INTERNAL", "failed to scan user")
			return
		}
		users = append(users, u)
	}
	h.writeJSON(w, http.StatusOK, map[string]interface{}{"users": users, "page": page, "per_page": perPage})
}

// GetUser returns a single user by ID.
func (h *AdminHandler) GetUser(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var u struct {
		ID        string    `json:"id"`
		TenantID  string    `json:"tenant_id"`
		Email     string    `json:"email"`
		Name      string    `json:"name"`
		Role      string    `json:"role"`
		Status    string    `json:"status"`
		CreatedAt time.Time `json:"created_at"`
	}
	err := h.db.QueryRow(r.Context(),
		"SELECT id, tenant_id, email, name, role, status, created_at FROM users WHERE id = $1", id,
	).Scan(&u.ID, &u.TenantID, &u.Email, &u.Name, &u.Role, &u.Status, &u.CreatedAt)
	if err != nil {
		h.writeError(w, http.StatusNotFound, "NOT_FOUND", "user not found")
		return
	}
	h.writeJSON(w, http.StatusOK, u)
}

// StartImpersonation begins an impersonation session for the given user.
func (h *AdminHandler) StartImpersonation(w http.ResponseWriter, r *http.Request) {
	userID := r.PathValue("userID")
	adminID := r.Header.Get("X-User-ID")
	adminRole := r.Header.Get("X-User-Role")

	var body struct {
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		h.writeError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid request body")
		return
	}

	pair, err := h.impersonation.StartImpersonation(r.Context(), adminID, adminRole, userID, body.Reason, r.RemoteAddr)
	if err != nil {
		h.log.WithError(err).Error("admin: impersonation failed")
		h.writeError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error())
		return
	}

	h.writeJSON(w, http.StatusOK, pair)
}

// EndImpersonation terminates the current impersonation session.
func (h *AdminHandler) EndImpersonation(w http.ResponseWriter, r *http.Request) {
	sessionID := r.Header.Get("X-Impersonation-Session")
	if sessionID == "" {
		h.writeError(w, http.StatusBadRequest, "BAD_REQUEST", "X-Impersonation-Session header required")
		return
	}

	if err := h.impersonation.EndImpersonation(r.Context(), sessionID, r.RemoteAddr); err != nil {
		h.writeError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error())
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]string{"status": "ended"})
}

// QueryAuditLog returns paginated audit log entries.
func (h *AdminHandler) QueryAuditLog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, perPage := h.pagination(r)

	filter := audit.AuditFilter{
		TenantID:     q.Get("tenant_id"),
		ActorID:      q.Get("actor_id"),
		Action:       q.Get("action"),
		ResourceType: q.Get("resource_type"),
		Page:         page,
		PerPage:      perPage,
	}
	if from := q.Get("from"); from != "" {
		if t, err := time.Parse(time.RFC3339, from); err == nil {
			filter.From = t
		}
	}
	if to := q.Get("to"); to != "" {
		if t, err := time.Parse(time.RFC3339, to); err == nil {
			filter.To = t
		}
	}

	entries, total, err := h.audit.Query(r.Context(), filter)
	if err != nil {
		h.writeError(w, http.StatusInternalServerError, "INTERNAL", "audit query failed")
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]interface{}{
		"entries": entries, "total": total, "page": page, "per_page": perPage,
	})
}

// ExportAuditLog exports audit data as CSV or JSON.
func (h *AdminHandler) ExportAuditLog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	tenantID := q.Get("tenant_id")
	format := q.Get("format")
	if format == "" {
		format = "csv"
	}

	from := time.Now().AddDate(0, -1, 0)
	to := time.Now()
	if f := q.Get("from"); f != "" {
		if t, err := time.Parse(time.RFC3339, f); err == nil {
			from = t
		}
	}
	if t := q.Get("to"); t != "" {
		if parsed, err := time.Parse(time.RFC3339, t); err == nil {
			to = parsed
		}
	}

	data, err := h.audit.Export(r.Context(), tenantID, from, to, format)
	if err != nil {
		h.writeError(w, http.StatusInternalServerError, "INTERNAL", "export failed")
		return
	}

	switch format {
	case "json":
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", "attachment; filename=audit_export.json")
	default:
		w.Header().Set("Content-Type", "text/csv")
		w.Header().Set("Content-Disposition", "attachment; filename=audit_export.csv")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data) // #nosec G705 -- CSV or JSON sent as a download, never rendered as HTML
}

// GetHealth returns system health metrics.
func (h *AdminHandler) GetHealth(w http.ResponseWriter, r *http.Request) {
	metrics := h.analytics.GetHealthMetrics()
	h.writeJSON(w, http.StatusOK, metrics)
}

// ---------- Helpers ----------

func (h *AdminHandler) pagination(r *http.Request) (int, int) {
	page := 1
	perPage := 50
	if p := r.URL.Query().Get("page"); p != "" {
		if v, err := strconv.Atoi(p); err == nil && v > 0 {
			page = v
		}
	}
	if pp := r.URL.Query().Get("per_page"); pp != "" {
		if v, err := strconv.Atoi(pp); err == nil && v > 0 && v <= 200 {
			perPage = v
		}
	}
	return page, perPage
}

func (h *AdminHandler) writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		h.log.WithError(err).Error("admin: failed to encode response")
	}
}

func (h *AdminHandler) writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"error": map[string]string{
			"code":    code,
			"message": message,
		},
	})
}
