package policy

import (
	"context"
	"testing"
)

func TestAdminRole_HasExpectedPermissions(t *testing.T) {
	pe := NewPolicyEngine()
	ctx := context.Background()

	admin := &Subject{UserID: "u1", TenantID: "t1", Roles: []string{"admin"}}

	tests := []struct {
		resource string
		action   string
		expected bool
	}{
		{"members", "read", true},
		{"members", "write", true},
		{"members", "delete", true},
		{"settings", "read", true},
		{"settings", "write", true},
		{"project", "read", true},
		{"project", "write", true},
		{"api_keys", "read", true},
		{"api_keys", "write", true},
		{"billing", "read", true},
		{"billing", "write", false}, // denied explicitly
		{"billing", "delete", false}, // denied explicitly
	}

	for _, tt := range tests {
		t.Run(tt.resource+":"+tt.action, func(t *testing.T) {
			got := pe.Evaluate(ctx, admin, tt.resource, tt.action)
			if got != tt.expected {
				t.Errorf("admin %s:%s: expected %v, got %v", tt.resource, tt.action, tt.expected, got)
			}
		})
	}
}

func TestViewerRole_OnlyHasRead(t *testing.T) {
	pe := NewPolicyEngine()
	ctx := context.Background()

	viewer := &Subject{UserID: "u1", TenantID: "t1", Roles: []string{"viewer"}}

	tests := []struct {
		resource string
		action   string
		expected bool
	}{
		{"project", "read", true},
		{"members", "read", true},
		{"settings", "read", true},
		{"project", "write", false},
		{"project", "delete", false},
		{"members", "write", false},
		{"billing", "read", false},
	}

	for _, tt := range tests {
		t.Run(tt.resource+":"+tt.action, func(t *testing.T) {
			got := pe.Evaluate(ctx, viewer, tt.resource, tt.action)
			if got != tt.expected {
				t.Errorf("viewer %s:%s: expected %v, got %v", tt.resource, tt.action, tt.expected, got)
			}
		})
	}
}

func TestCustomRole_SpecificPermissions(t *testing.T) {
	pe := NewPolicyEngine()
	ctx := context.Background()

	// Add a custom role for tenant "t1"
	pe.AddPolicy("t1", "billing-manager", []PolicyRule{
		{Effect: EffectAllow, Resources: []string{"billing"}, Actions: []string{"read", "write"}},
	})

	subject := &Subject{UserID: "u1", TenantID: "t1", Roles: []string{"billing-manager"}}

	if !pe.Evaluate(ctx, subject, "billing", "read") {
		t.Error("billing-manager should be able to read billing")
	}
	if !pe.Evaluate(ctx, subject, "billing", "write") {
		t.Error("billing-manager should be able to write billing")
	}
	if pe.Evaluate(ctx, subject, "billing", "delete") {
		t.Error("billing-manager should not be able to delete billing")
	}
	if pe.Evaluate(ctx, subject, "members", "read") {
		t.Error("billing-manager should not access members")
	}
}

func TestWildcardMatching(t *testing.T) {
	pe := NewPolicyEngine()
	ctx := context.Background()

	// Add a policy with wildcard resources
	pe.AddPolicy("t1", "super-reader", []PolicyRule{
		{Effect: EffectAllow, Resources: []string{"billing:*"}, Actions: []string{"read"}},
	})

	subject := &Subject{UserID: "u1", TenantID: "t1", Roles: []string{"super-reader"}}

	if !pe.Evaluate(ctx, subject, "billing:invoices", "read") {
		t.Error("billing:* should match billing:invoices")
	}
	if !pe.Evaluate(ctx, subject, "billing:subscriptions", "read") {
		t.Error("billing:* should match billing:subscriptions")
	}
	if pe.Evaluate(ctx, subject, "members", "read") {
		t.Error("billing:* should not match members")
	}
}

func TestDenyOverridesAllow(t *testing.T) {
	pe := NewPolicyEngine()
	ctx := context.Background()

	pe.AddPolicy("t1", "mixed-role", []PolicyRule{
		{Effect: EffectAllow, Resources: []string{"project"}, Actions: []string{"*"}},
		{Effect: EffectDeny, Resources: []string{"project"}, Actions: []string{"delete"}},
	})

	subject := &Subject{UserID: "u1", TenantID: "t1", Roles: []string{"mixed-role"}}

	if !pe.Evaluate(ctx, subject, "project", "read") {
		t.Error("should allow project:read")
	}
	if !pe.Evaluate(ctx, subject, "project", "write") {
		t.Error("should allow project:write")
	}
	if pe.Evaluate(ctx, subject, "project", "delete") {
		t.Error("deny should override allow for project:delete")
	}
}

func TestEvaluate_UnknownResource_ReturnsFalse(t *testing.T) {
	pe := NewPolicyEngine()
	ctx := context.Background()

	viewer := &Subject{UserID: "u1", TenantID: "t1", Roles: []string{"viewer"}}
	if pe.Evaluate(ctx, viewer, "nonexistent", "read") {
		t.Error("unknown resource should return false")
	}
}

func TestEmptyPolicies_DenyByDefault(t *testing.T) {
	pe := NewPolicyEngine()
	ctx := context.Background()

	// Subject with a role that has no policies
	subject := &Subject{UserID: "u1", TenantID: "t1", Roles: []string{"unknown-role"}}
	if pe.Evaluate(ctx, subject, "project", "read") {
		t.Error("unknown role with no policies should be denied")
	}
}

func TestNilSubject_DeniedByDefault(t *testing.T) {
	pe := NewPolicyEngine()
	ctx := context.Background()

	if pe.Evaluate(ctx, nil, "project", "read") {
		t.Error("nil subject should be denied")
	}
}

func TestEmptyRoles_DeniedByDefault(t *testing.T) {
	pe := NewPolicyEngine()
	ctx := context.Background()

	subject := &Subject{UserID: "u1", TenantID: "t1", Roles: []string{}}
	if pe.Evaluate(ctx, subject, "project", "read") {
		t.Error("subject with empty roles should be denied")
	}
}

func TestOwnerRole_BypassesAllChecks(t *testing.T) {
	pe := NewPolicyEngine()
	ctx := context.Background()

	owner := &Subject{UserID: "u1", TenantID: "t1", Roles: []string{"owner"}}

	resources := []string{"project", "members", "settings", "billing", "api_keys", "anything"}
	actions := []string{"read", "write", "delete", "admin", "anything"}

	for _, res := range resources {
		for _, act := range actions {
			if !pe.Evaluate(ctx, owner, res, act) {
				t.Errorf("owner should have access to %s:%s", res, act)
			}
		}
	}
}

func TestAddRole_PreventsDuplicates(t *testing.T) {
	pe := NewPolicyEngine()
	role := Role{ID: "r1", Name: "custom", TenantID: "t1"}
	err := pe.AddRole(role)
	if err != nil {
		t.Fatalf("first AddRole should succeed: %v", err)
	}

	err = pe.AddRole(role)
	if err == nil {
		t.Error("duplicate role name should return error")
	}
}

func TestGetRoleByName_SystemRoles(t *testing.T) {
	pe := NewPolicyEngine()

	for _, name := range []string{"owner", "admin", "member", "viewer"} {
		role, ok := pe.GetRoleByName("any-tenant", name)
		if !ok {
			t.Errorf("expected to find system role %q", name)
			continue
		}
		if !role.IsSystem {
			t.Errorf("role %q should be a system role", name)
		}
	}
}

func TestContextWithSubject(t *testing.T) {
	subject := &Subject{UserID: "u1", TenantID: "t1", Roles: []string{"admin"}}
	ctx := ContextWithSubject(context.Background(), subject)

	recovered, ok := SubjectFromContext(ctx)
	if !ok {
		t.Fatal("expected to recover subject from context")
	}
	if recovered.UserID != "u1" {
		t.Errorf("expected UserID 'u1', got %q", recovered.UserID)
	}
}

func TestRemovePolicy(t *testing.T) {
	pe := NewPolicyEngine()
	ctx := context.Background()

	pe.AddPolicy("t1", "temp-role", []PolicyRule{
		{Effect: EffectAllow, Resources: []string{"project"}, Actions: []string{"read"}},
	})

	subject := &Subject{UserID: "u1", TenantID: "t1", Roles: []string{"temp-role"}}
	if !pe.Evaluate(ctx, subject, "project", "read") {
		t.Fatal("temp-role should have access before removal")
	}

	pe.RemovePolicy("t1", "temp-role")
	if pe.Evaluate(ctx, subject, "project", "read") {
		t.Error("temp-role should not have access after removal")
	}
}
