// Package resource implements resource-level permission management for
// CloudHive. It allows granting, revoking, and checking fine-grained
// permissions on individual resources (projects, billing accounts, etc.)
// within a tenant.
package resource

import (
	"fmt"
	"sync"
	"time"
)

// Supported resource types.
const (
	TypeProject  = "project"
	TypeBilling  = "billing"
	TypeSettings = "settings"
	TypeMembers  = "members"
	TypeAPIKeys  = "api_keys"
)

// validResourceTypes is the set of recognised resource type strings.
var validResourceTypes = map[string]bool{
	TypeProject:  true,
	TypeBilling:  true,
	TypeSettings: true,
	TypeMembers:  true,
	TypeAPIKeys:  true,
}

// ValidateResourceType returns an error if rt is not a known resource type.
func ValidateResourceType(rt string) error {
	if !validResourceTypes[rt] {
		return fmt.Errorf("resource: unknown resource type %q", rt)
	}
	return nil
}

// ResourcePermission represents a set of permissions granted to a user on a
// specific resource within a tenant.
type ResourcePermission struct {
	ID           string    `json:"id"`
	TenantID     string    `json:"tenant_id"`
	UserID       string    `json:"user_id"`
	ResourceType string    `json:"resource_type"`
	ResourceID   string    `json:"resource_id"`
	Permissions  []string  `json:"permissions"` // e.g. ["read", "write"]
	GrantedBy    string    `json:"granted_by,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// HasPermission returns true if the entry includes the given action.
func (rp *ResourcePermission) HasPermission(action string) bool {
	for _, p := range rp.Permissions {
		if p == action || p == "*" {
			return true
		}
	}
	return false
}

// permKey is the composite key used to look up a specific permission entry.
type permKey struct {
	TenantID     string
	UserID       string
	ResourceType string
	ResourceID   string
}

// ResourceService manages resource-level permissions in memory. It is safe
// for concurrent use.
type ResourceService struct {
	mu      sync.RWMutex
	byID    map[string]*ResourcePermission          // id -> perm
	byKey   map[permKey]*ResourcePermission          // composite key -> perm
	byRes   map[string]map[string]*ResourcePermission // "tenantID:type:resID" -> id -> perm
	counter int
}

// NewResourceService creates an empty ResourceService.
func NewResourceService() *ResourceService {
	return &ResourceService{
		byID:  make(map[string]*ResourcePermission),
		byKey: make(map[permKey]*ResourcePermission),
		byRes: make(map[string]map[string]*ResourcePermission),
	}
}

// nextID generates a monotonically increasing ID (suitable for in-memory use).
func (s *ResourceService) nextID() string {
	s.counter++
	return fmt.Sprintf("rp_%d", s.counter)
}

// resKey builds the key used for the byRes index.
func resKey(tenantID, resourceType, resourceID string) string {
	return tenantID + ":" + resourceType + ":" + resourceID
}

// GrantPermission creates or updates a resource-level permission entry. If the
// user already has an entry for the same (tenant, resource type, resource ID),
// the permissions slice is merged.
func (s *ResourceService) GrantPermission(tenantID, userID, resourceType, resourceID string, permissions []string) (*ResourcePermission, error) {
	if err := ValidateResourceType(resourceType); err != nil {
		return nil, err
	}
	if tenantID == "" || userID == "" || resourceID == "" {
		return nil, fmt.Errorf("resource: tenantID, userID, and resourceID are required")
	}
	if len(permissions) == 0 {
		return nil, fmt.Errorf("resource: at least one permission is required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	key := permKey{TenantID: tenantID, UserID: userID, ResourceType: resourceType, ResourceID: resourceID}
	now := time.Now().UTC()

	if existing, ok := s.byKey[key]; ok {
		// Merge permissions, avoiding duplicates.
		merged := mergeStrings(existing.Permissions, permissions)
		existing.Permissions = merged
		existing.UpdatedAt = now
		return existing, nil
	}

	perm := &ResourcePermission{
		ID:           s.nextID(),
		TenantID:     tenantID,
		UserID:       userID,
		ResourceType: resourceType,
		ResourceID:   resourceID,
		Permissions:  uniqueStrings(permissions),
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	s.byID[perm.ID] = perm
	s.byKey[key] = perm

	rk := resKey(tenantID, resourceType, resourceID)
	if s.byRes[rk] == nil {
		s.byRes[rk] = make(map[string]*ResourcePermission)
	}
	s.byRes[rk][perm.ID] = perm

	return perm, nil
}

// RevokePermission removes a permission entry by ID.
func (s *ResourceService) RevokePermission(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	perm, ok := s.byID[id]
	if !ok {
		return fmt.Errorf("resource: permission %q not found", id)
	}

	key := permKey{
		TenantID:     perm.TenantID,
		UserID:       perm.UserID,
		ResourceType: perm.ResourceType,
		ResourceID:   perm.ResourceID,
	}
	delete(s.byKey, key)
	delete(s.byID, id)

	rk := resKey(perm.TenantID, perm.ResourceType, perm.ResourceID)
	if m, ok := s.byRes[rk]; ok {
		delete(m, id)
		if len(m) == 0 {
			delete(s.byRes, rk)
		}
	}

	return nil
}

// GetPermissions returns the permission entry for a specific user on a
// specific resource, or nil if none exists.
func (s *ResourceService) GetPermissions(tenantID, userID, resourceType, resourceID string) *ResourcePermission {
	s.mu.RLock()
	defer s.mu.RUnlock()

	key := permKey{TenantID: tenantID, UserID: userID, ResourceType: resourceType, ResourceID: resourceID}
	return s.byKey[key]
}

// CheckPermission returns true if the user holds the given action on the
// specified resource within the tenant.
func (s *ResourceService) CheckPermission(tenantID, userID, resourceType, resourceID, action string) bool {
	perm := s.GetPermissions(tenantID, userID, resourceType, resourceID)
	if perm == nil {
		return false
	}
	return perm.HasPermission(action)
}

// ListResourcePermissions returns all permission entries for a given resource
// within a tenant, regardless of user.
func (s *ResourceService) ListResourcePermissions(tenantID, resourceType, resourceID string) []*ResourcePermission {
	s.mu.RLock()
	defer s.mu.RUnlock()

	rk := resKey(tenantID, resourceType, resourceID)
	m, ok := s.byRes[rk]
	if !ok {
		return nil
	}

	result := make([]*ResourcePermission, 0, len(m))
	for _, p := range m {
		result = append(result, p)
	}
	return result
}

// ListUserPermissions returns every permission entry for a user across all
// resources within a tenant. This is an O(n) scan intended for admin views.
func (s *ResourceService) ListUserPermissions(tenantID, userID string) []*ResourcePermission {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var result []*ResourcePermission
	for _, perm := range s.byID {
		if perm.TenantID == tenantID && perm.UserID == userID {
			result = append(result, perm)
		}
	}
	return result
}

// ---------- helpers ----------

func mergeStrings(existing, additions []string) []string {
	set := make(map[string]struct{}, len(existing)+len(additions))
	for _, s := range existing {
		set[s] = struct{}{}
	}
	for _, s := range additions {
		set[s] = struct{}{}
	}
	merged := make([]string, 0, len(set))
	for s := range set {
		merged = append(merged, s)
	}
	return merged
}

func uniqueStrings(ss []string) []string {
	set := make(map[string]struct{}, len(ss))
	out := make([]string, 0, len(ss))
	for _, s := range ss {
		if _, dup := set[s]; !dup {
			set[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}
