package tenant

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/kasidit-wansudon/cloudhive/internal/pkg/errors"
	"github.com/kasidit-wansudon/cloudhive/internal/tenant/config"
)

// TenantHandler exposes HTTP endpoints for tenant management.
type TenantHandler struct {
	Service   *TenantService
	ConfigSvc *config.ConfigService
}

// NewTenantHandler creates a handler wired to the given services.
func NewTenantHandler(svc *TenantService, cfgSvc *config.ConfigService) *TenantHandler {
	return &TenantHandler{Service: svc, ConfigSvc: cfgSvc}
}

// RegisterRoutes attaches handlers to the provided mux under /tenants.
func (h *TenantHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /tenants", h.Create)
	mux.HandleFunc("GET /tenants/{id}", h.Get)
	mux.HandleFunc("PUT /tenants/{id}", h.Update)
	mux.HandleFunc("DELETE /tenants/{id}", h.Delete)
	mux.HandleFunc("GET /tenants/{id}/config", h.GetConfig)
	mux.HandleFunc("PUT /tenants/{id}/config", h.UpdateConfig)
	mux.HandleFunc("POST /tenants/{id}/invite", h.InviteMember)
	mux.HandleFunc("GET /tenants/{id}/members", h.ListMembers)
	mux.HandleFunc("PUT /tenants/{id}/members/{userID}/role", h.UpdateMemberRole)
	mux.HandleFunc("DELETE /tenants/{id}/members/{userID}", h.RemoveMember)
}

// ---------- Tenant CRUD ----------

// Create handles POST /tenants.
func (h *TenantHandler) Create(w http.ResponseWriter, r *http.Request) {
	var in CreateTenantInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, errors.BadRequest("invalid request body"))
		return
	}

	tenant, err := h.Service.Create(r.Context(), in)
	if err != nil {
		writeAppError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, tenant)
}

// Get handles GET /tenants/{id}.
func (h *TenantHandler) Get(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, errors.BadRequest("missing tenant id"))
		return
	}

	tenant, err := h.Service.GetByID(r.Context(), id)
	if err != nil {
		writeAppError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tenant)
}

// Update handles PUT /tenants/{id}.
func (h *TenantHandler) Update(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, errors.BadRequest("missing tenant id"))
		return
	}

	var in UpdateTenantInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, errors.BadRequest("invalid request body"))
		return
	}

	tenant, err := h.Service.Update(r.Context(), id, in)
	if err != nil {
		writeAppError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tenant)
}

// Delete handles DELETE /tenants/{id}.
func (h *TenantHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, errors.BadRequest("missing tenant id"))
		return
	}

	if err := h.Service.Delete(r.Context(), id); err != nil {
		writeAppError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// ---------- Config endpoints ----------

// GetConfig handles GET /tenants/{id}/config.
func (h *TenantHandler) GetConfig(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, errors.BadRequest("missing tenant id"))
		return
	}

	cfg, err := h.ConfigSvc.GetConfig(r.Context(), id)
	if err != nil {
		writeAppError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

// UpdateConfig handles PUT /tenants/{id}/config.
func (h *TenantHandler) UpdateConfig(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, errors.BadRequest("missing tenant id"))
		return
	}

	var updates config.TenantConfig
	if err := decodeJSON(r, &updates); err != nil {
		writeError(w, errors.BadRequest("invalid request body"))
		return
	}

	cfg, err := h.ConfigSvc.UpdateConfig(r.Context(), id, &updates)
	if err != nil {
		writeAppError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

// ---------- Member endpoints ----------

// inviteRequest is the JSON body for POST /tenants/{id}/invite.
type inviteRequest struct {
	Email string     `json:"email"`
	Role  MemberRole `json:"role"`
}

// InviteMember handles POST /tenants/{id}/invite.
func (h *TenantHandler) InviteMember(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, errors.BadRequest("missing tenant id"))
		return
	}

	var body inviteRequest
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, errors.BadRequest("invalid request body"))
		return
	}
	if body.Email == "" || !strings.Contains(body.Email, "@") {
		writeError(w, errors.Validation(map[string]string{"email": "valid email required"}))
		return
	}
	if body.Role == "" {
		body.Role = RoleMember
	}

	member, err := h.Service.InviteMember(r.Context(), id, body.Email, body.Role)
	if err != nil {
		writeAppError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, member)
}

// ListMembers handles GET /tenants/{id}/members.
func (h *TenantHandler) ListMembers(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, errors.BadRequest("missing tenant id"))
		return
	}

	members, err := h.Service.ListMembers(r.Context(), id)
	if err != nil {
		writeAppError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, members)
}

// roleUpdateRequest is the JSON body for PUT /tenants/{id}/members/{userID}/role.
type roleUpdateRequest struct {
	Role MemberRole `json:"role"`
}

// UpdateMemberRole handles PUT /tenants/{id}/members/{userID}/role.
func (h *TenantHandler) UpdateMemberRole(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	userID := r.PathValue("userID")
	if id == "" || userID == "" {
		writeError(w, errors.BadRequest("missing tenant id or user id"))
		return
	}

	var body roleUpdateRequest
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, errors.BadRequest("invalid request body"))
		return
	}

	if err := h.Service.UpdateMemberRole(r.Context(), id, userID, body.Role); err != nil {
		writeAppError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "updated"})
}

// RemoveMember handles DELETE /tenants/{id}/members/{userID}.
func (h *TenantHandler) RemoveMember(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	userID := r.PathValue("userID")
	if id == "" || userID == "" {
		writeError(w, errors.BadRequest("missing tenant id or user id"))
		return
	}

	if err := h.Service.RemoveMember(r.Context(), id, userID); err != nil {
		writeAppError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "removed"})
}

// ---------- JSON helpers ----------

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, appErr *errors.AppError) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(appErr.HTTPStatusCode())
	_ = json.NewEncoder(w).Encode(appErr.ToResponse())
}

func writeAppError(w http.ResponseWriter, err error) {
	if appErr, ok := err.(*errors.AppError); ok {
		writeError(w, appErr)
		return
	}
	writeError(w, errors.Internal(err.Error()))
}
