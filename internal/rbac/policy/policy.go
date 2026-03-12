// Package policy implements a policy-based RBAC engine for CloudHive.
// It supports tenant-scoped roles with allow/deny rules, wildcard resource
// matching, and a set of built-in system roles (owner, admin, member, viewer).
package policy

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Effect represents whether a policy rule allows or denies access.
type Effect string

const (
	EffectAllow Effect = "allow"
	EffectDeny  Effect = "deny"
)

// Permission describes a single allowed action on a resource.
type Permission struct {
	Resource   string            `json:"resource"`
	Action     string            `json:"action"`
	Conditions map[string]string `json:"conditions,omitempty"`
}

// Role represents an RBAC role within a tenant.
type Role struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	TenantID    string       `json:"tenant_id"`
	Permissions []Permission `json:"permissions"`
	IsSystem    bool         `json:"is_system"`
	CreatedAt   time.Time    `json:"created_at"`
	UpdatedAt   time.Time    `json:"updated_at"`
}

// PolicyRule defines a single access control rule that can either allow or
// deny a set of actions on a set of resources.
type PolicyRule struct {
	Effect     Effect            `json:"effect"`
	Resources  []string          `json:"resources"`
	Actions    []string          `json:"actions"`
	Conditions map[string]string `json:"conditions,omitempty"`
}

// policyEntry groups the rules attached to a specific role within a tenant.
type policyEntry struct {
	TenantID string
	RoleName string
	Rules    []PolicyRule
}

// PolicyEngine evaluates access control decisions based on registered policy
// rules. It is safe for concurrent use.
type PolicyEngine struct {
	mu       sync.RWMutex
	policies map[string][]policyEntry // keyed by tenantID
	roles    map[string][]Role        // keyed by tenantID
}

// NewPolicyEngine creates a PolicyEngine pre-loaded with the built-in system
// roles (owner, admin, member, viewer).
func NewPolicyEngine() *PolicyEngine {
	pe := &PolicyEngine{
		policies: make(map[string][]policyEntry),
		roles:    make(map[string][]Role),
	}
	pe.registerBuiltinRoles()
	return pe
}

// ---------- built-in roles ----------

func (pe *PolicyEngine) registerBuiltinRoles() {
	now := time.Now().UTC()

	builtins := []struct {
		name  string
		perms []Permission
		rules []PolicyRule
	}{
		{
			name: "owner",
			perms: []Permission{
				{Resource: "*", Action: "*"},
			},
			rules: []PolicyRule{
				{Effect: EffectAllow, Resources: []string{"*"}, Actions: []string{"*"}},
			},
		},
		{
			name: "admin",
			perms: []Permission{
				{Resource: "members", Action: "*"},
				{Resource: "settings", Action: "*"},
				{Resource: "project", Action: "*"},
				{Resource: "billing", Action: "read"},
				{Resource: "api_keys", Action: "*"},
			},
			rules: []PolicyRule{
				{Effect: EffectAllow, Resources: []string{"members", "settings", "project", "api_keys"}, Actions: []string{"*"}},
				{Effect: EffectAllow, Resources: []string{"billing"}, Actions: []string{"read"}},
				{Effect: EffectDeny, Resources: []string{"billing"}, Actions: []string{"write", "delete"}},
			},
		},
		{
			name: "member",
			perms: []Permission{
				{Resource: "project", Action: "*"},
				{Resource: "api_keys", Action: "read"},
				{Resource: "members", Action: "read"},
				{Resource: "settings", Action: "read"},
			},
			rules: []PolicyRule{
				{Effect: EffectAllow, Resources: []string{"project"}, Actions: []string{"*"}},
				{Effect: EffectAllow, Resources: []string{"api_keys", "members", "settings"}, Actions: []string{"read"}},
			},
		},
		{
			name: "viewer",
			perms: []Permission{
				{Resource: "project", Action: "read"},
				{Resource: "members", Action: "read"},
				{Resource: "settings", Action: "read"},
			},
			rules: []PolicyRule{
				{Effect: EffectAllow, Resources: []string{"project", "members", "settings"}, Actions: []string{"read"}},
			},
		},
	}

	// The system tenant ID is empty, meaning these roles apply globally.
	for _, b := range builtins {
		role := Role{
			ID:          fmt.Sprintf("system_%s", b.name),
			Name:        b.name,
			TenantID:    "",
			Permissions: b.perms,
			IsSystem:    true,
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		pe.roles[""] = append(pe.roles[""], role)
		pe.policies[""] = append(pe.policies[""], policyEntry{
			TenantID: "",
			RoleName: b.name,
			Rules:    b.rules,
		})
	}
}

// ---------- Subject ----------

// Subject carries the identity information used during policy evaluation.
type Subject struct {
	UserID   string
	TenantID string
	Roles    []string
}

// SubjectFromContext is a convenience helper that extracts a Subject from
// context values. Callers are expected to populate the context via middleware.
func SubjectFromContext(ctx context.Context) (*Subject, bool) {
	s, ok := ctx.Value(subjectCtxKey).(*Subject)
	return s, ok
}

type ctxKey string

const subjectCtxKey ctxKey = "rbac_subject"

// ContextWithSubject stores the Subject in the context.
func ContextWithSubject(ctx context.Context, s *Subject) context.Context {
	return context.WithValue(ctx, subjectCtxKey, s)
}

// ---------- Evaluation ----------

// Evaluate checks whether the given subject is allowed to perform action on
// resource within the subject's tenant scope.  Deny rules take precedence
// over allow rules.
func (pe *PolicyEngine) Evaluate(_ context.Context, subject *Subject, resource, action string) bool {
	if subject == nil || len(subject.Roles) == 0 {
		return false
	}

	pe.mu.RLock()
	defer pe.mu.RUnlock()

	allowed := false
	denied := false

	// Check tenant-scoped policies first, then system policies (tenantID "").
	scopes := []string{subject.TenantID, ""}

	for _, scope := range scopes {
		entries, ok := pe.policies[scope]
		if !ok {
			continue
		}

		for _, entry := range entries {
			if !containsString(subject.Roles, entry.RoleName) {
				continue
			}
			for _, rule := range entry.Rules {
				if !matchesAny(rule.Resources, resource) {
					continue
				}
				if !matchesAny(rule.Actions, action) {
					continue
				}
				switch rule.Effect {
				case EffectDeny:
					denied = true
				case EffectAllow:
					allowed = true
				}
			}
		}
	}

	// Explicit deny always wins.
	if denied {
		return false
	}
	return allowed
}

// ---------- Policy management ----------

// AddPolicy registers a set of rules for a role within a tenant.
func (pe *PolicyEngine) AddPolicy(tenantID, roleName string, rules []PolicyRule) {
	pe.mu.Lock()
	defer pe.mu.Unlock()

	pe.policies[tenantID] = append(pe.policies[tenantID], policyEntry{
		TenantID: tenantID,
		RoleName: roleName,
		Rules:    rules,
	})
}

// RemovePolicy removes all policy entries for a role within a tenant.
func (pe *PolicyEngine) RemovePolicy(tenantID, roleName string) {
	pe.mu.Lock()
	defer pe.mu.Unlock()

	entries := pe.policies[tenantID]
	filtered := entries[:0]
	for _, e := range entries {
		if e.RoleName != roleName {
			filtered = append(filtered, e)
		}
	}
	pe.policies[tenantID] = filtered
}

// GetPolicies returns all policy entries for a tenant plus the system entries.
func (pe *PolicyEngine) GetPolicies(tenantID string) []policyEntry {
	pe.mu.RLock()
	defer pe.mu.RUnlock()

	var result []policyEntry
	result = append(result, pe.policies[""]...)
	if tenantID != "" {
		result = append(result, pe.policies[tenantID]...)
	}
	return result
}

// ---------- Role management ----------

// AddRole registers a custom role for a tenant.
func (pe *PolicyEngine) AddRole(role Role) error {
	pe.mu.Lock()
	defer pe.mu.Unlock()

	// Prevent duplicate names within the same tenant.
	for _, r := range pe.roles[role.TenantID] {
		if r.Name == role.Name {
			return fmt.Errorf("policy: role %q already exists in tenant %q", role.Name, role.TenantID)
		}
	}

	now := time.Now().UTC()
	role.CreatedAt = now
	role.UpdatedAt = now
	pe.roles[role.TenantID] = append(pe.roles[role.TenantID], role)
	return nil
}

// GetRoles returns all roles visible to a tenant (custom + system).
func (pe *PolicyEngine) GetRoles(tenantID string) []Role {
	pe.mu.RLock()
	defer pe.mu.RUnlock()

	var result []Role
	result = append(result, pe.roles[""]...)
	if tenantID != "" {
		result = append(result, pe.roles[tenantID]...)
	}
	return result
}

// GetRoleByName looks up a role by name within the tenant scope, falling back
// to system roles.
func (pe *PolicyEngine) GetRoleByName(tenantID, name string) (*Role, bool) {
	pe.mu.RLock()
	defer pe.mu.RUnlock()

	for _, scope := range []string{tenantID, ""} {
		for i := range pe.roles[scope] {
			if pe.roles[scope][i].Name == name {
				return &pe.roles[scope][i], true
			}
		}
	}
	return nil, false
}

// ---------- helpers ----------

// matchesAny returns true when at least one pattern matches the target string.
// Patterns support trailing wildcard (e.g. "billing:*" matches "billing:read").
func matchesAny(patterns []string, target string) bool {
	for _, p := range patterns {
		if matchWildcard(p, target) {
			return true
		}
	}
	return false
}

// matchWildcard performs simple wildcard matching.
//   - "*" matches everything.
//   - "prefix:*" matches any string starting with "prefix:".
//   - Exact match otherwise.
func matchWildcard(pattern, value string) bool {
	if pattern == "*" {
		return true
	}
	if strings.HasSuffix(pattern, ":*") {
		prefix := strings.TrimSuffix(pattern, "*")
		return strings.HasPrefix(value, prefix) || value == strings.TrimSuffix(prefix, ":")
	}
	if strings.HasSuffix(pattern, "*") {
		prefix := strings.TrimSuffix(pattern, "*")
		return strings.HasPrefix(value, prefix)
	}
	return pattern == value
}

// containsString reports whether ss contains s.
func containsString(ss []string, s string) bool {
	for _, v := range ss {
		if v == s {
			return true
		}
	}
	return false
}
