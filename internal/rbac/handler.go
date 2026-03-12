// Package rbac provides HTTP handlers for the CloudHive RBAC system, exposing
// role management and resource-level permission endpoints.
package rbac

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/kasidit-wansudon/cloudhive/internal/rbac/policy"
	"github.com/kasidit-wansudon/cloudhive/internal/rbac/resource"
)

// RBACHandler exposes RBAC operations over HTTP.
type RBACHandler struct {
	engine     *policy.PolicyEngine
	resources  *resource.ResourceService
}

// NewRBACHandler creates an RBACHandler wired to the given policy engine and
// resource service.
func NewRBACHandler(engine *policy.PolicyEngine, resources *resource.ResourceService) *RBACHandler {
	return &RBACHandler{engine: engine, resources: resources}
}

// RegisterRoutes registers all RBAC-related routes on the provided mux.
// All paths are expected to be prefixed by the caller (e.g. "/api/v1").
func (h *RBACHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/roles", h.handleRoles)
	mux.HandleFunc("/roles/", h.handleRoleByID)
	mux.HandleFunc("/resources/", h.handleResourcePermissions)
}

// ---------- JSON helpers ----------

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func tenantIDFromRequest(r *http.Request) string {
	if tid := r.Header.Get("X-Tenant-ID"); tid != "" {
		return tid
	}
	return r.URL.Query().Get("tenant_id")
}

// ---------- /roles ----------

func (h *RBACHandler) handleRoles(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.listRoles(w, r)
	case http.MethodPost:
		h.createRole(w, r)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (h *RBACHandler) listRoles(w http.ResponseWriter, r *http.Request) {
	tenantID := tenantIDFromRequest(r)
	roles := h.engine.GetRoles(tenantID)
	writeJSON(w, http.StatusOK, map[string]interface{}{"roles": roles})
}

type createRoleRequest struct {
	Name        string              `json:"name"`
	Permissions []policy.Permission `json:"permissions"`
	Rules       []policy.PolicyRule `json:"rules,omitempty"`
}

func (h *RBACHandler) createRole(w http.ResponseWriter, r *http.Request) {
	tenantID := tenantIDFromRequest(r)
	if tenantID == "" {
		writeError(w, http.StatusBadRequest, "missing tenant_id")
		return
	}

	var req createRoleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}

	role := policy.Role{
		ID:          "role_" + tenantID + "_" + req.Name,
		Name:        req.Name,
		TenantID:    tenantID,
		Permissions: req.Permissions,
		IsSystem:    false,
	}
	if err := h.engine.AddRole(role); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}

	// Optionally register policy rules for this role.
	if len(req.Rules) > 0 {
		h.engine.AddPolicy(tenantID, req.Name, req.Rules)
	}

	writeJSON(w, http.StatusCreated, role)
}

// ---------- /roles/:id ----------

func (h *RBACHandler) handleRoleByID(w http.ResponseWriter, r *http.Request) {
	// Path: /roles/{id} or /roles/{id}/permissions
	path := strings.TrimPrefix(r.URL.Path, "/roles/")
	parts := strings.SplitN(path, "/", 2)
	roleID := parts[0]

	if len(parts) == 2 && parts[1] == "permissions" {
		h.handleRolePermissions(w, r, roleID)
		return
	}

	switch r.Method {
	case http.MethodPut:
		h.updateRole(w, r, roleID)
	case http.MethodDelete:
		h.deleteRole(w, r, roleID)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

type updateRoleRequest struct {
	Name        string              `json:"name"`
	Permissions []policy.Permission `json:"permissions"`
}

func (h *RBACHandler) updateRole(w http.ResponseWriter, r *http.Request, roleID string) {
	tenantID := tenantIDFromRequest(r)

	var req updateRoleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	// Look up existing role.
	role, ok := h.engine.GetRoleByName(tenantID, roleID)
	if !ok {
		writeError(w, http.StatusNotFound, "role not found")
		return
	}
	if role.IsSystem {
		writeError(w, http.StatusForbidden, "cannot modify system roles")
		return
	}

	if req.Name != "" {
		role.Name = req.Name
	}
	if req.Permissions != nil {
		role.Permissions = req.Permissions
	}
	role.UpdatedAt = time.Now().UTC()

	writeJSON(w, http.StatusOK, role)
}

func (h *RBACHandler) deleteRole(w http.ResponseWriter, r *http.Request, roleID string) {
	tenantID := tenantIDFromRequest(r)

	role, ok := h.engine.GetRoleByName(tenantID, roleID)
	if !ok {
		writeError(w, http.StatusNotFound, "role not found")
		return
	}
	if role.IsSystem {
		writeError(w, http.StatusForbidden, "cannot delete system roles")
		return
	}

	h.engine.RemovePolicy(tenantID, roleID)
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// ---------- /roles/:id/permissions ----------

func (h *RBACHandler) handleRolePermissions(w http.ResponseWriter, r *http.Request, roleID string) {
	tenantID := tenantIDFromRequest(r)

	switch r.Method {
	case http.MethodGet:
		role, ok := h.engine.GetRoleByName(tenantID, roleID)
		if !ok {
			writeError(w, http.StatusNotFound, "role not found")
			return
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{"permissions": role.Permissions})

	case http.MethodPut:
		role, ok := h.engine.GetRoleByName(tenantID, roleID)
		if !ok {
			writeError(w, http.StatusNotFound, "role not found")
			return
		}
		if role.IsSystem {
			writeError(w, http.StatusForbidden, "cannot modify system role permissions")
			return
		}
		var body struct {
			Permissions []policy.Permission `json:"permissions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		role.Permissions = body.Permissions
		role.UpdatedAt = time.Now().UTC()
		writeJSON(w, http.StatusOK, role)

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// ---------- /resources/:type/:id/permissions ----------

func (h *RBACHandler) handleResourcePermissions(w http.ResponseWriter, r *http.Request) {
	// Path: /resources/{type}/{id}/permissions or
	//       /resources/{type}/{id}/permissions/{permID}
	path := strings.TrimPrefix(r.URL.Path, "/resources/")
	parts := strings.Split(path, "/")

	if len(parts) < 3 || parts[2] != "permissions" {
		writeError(w, http.StatusBadRequest, "invalid resource permission path")
		return
	}

	resType := parts[0]
	resID := parts[1]

	if err := resource.ValidateResourceType(resType); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	// DELETE /resources/:type/:id/permissions/:permID
	if len(parts) == 4 && r.Method == http.MethodDelete {
		permID := parts[3]
		if err := h.resources.RevokePermission(permID); err != nil {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "revoked"})
		return
	}

	tenantID := tenantIDFromRequest(r)

	switch r.Method {
	case http.MethodPost:
		var body struct {
			UserID      string   `json:"user_id"`
			Permissions []string `json:"permissions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		if body.UserID == "" || len(body.Permissions) == 0 {
			writeError(w, http.StatusBadRequest, "user_id and permissions are required")
			return
		}
		perm, err := h.resources.GrantPermission(tenantID, body.UserID, resType, resID, body.Permissions)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, perm)

	case http.MethodGet:
		perms := h.resources.ListResourcePermissions(tenantID, resType, resID)
		writeJSON(w, http.StatusOK, map[string]interface{}{"permissions": perms})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
