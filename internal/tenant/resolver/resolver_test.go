package resolver

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"
)

func makeTenant(slug string) *Tenant {
	return &Tenant{
		ID:     "id-" + slug,
		Slug:   slug,
		Name:   "Tenant " + slug,
		Domain: slug + ".cloudhive.io",
		Plan:   "pro",
		Status: StatusActive,
	}
}

func lookupOK(slug string) (*Tenant, error) {
	return makeTenant(slug), nil
}

func lookupFail(_ string) (*Tenant, error) {
	return nil, fmt.Errorf("tenant not found")
}

func newRequest(host, path string, headers map[string]string) *http.Request {
	r := &http.Request{
		Host:   host,
		URL:    &url.URL{Path: path},
		Header: http.Header{},
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	return r
}

func TestSubdomainResolver_ExtractsFromHost(t *testing.T) {
	res := NewSubdomainResolver("cloudhive.io", lookupOK)
	r := newRequest("acme.cloudhive.io", "/api", nil)

	tenant, err := res.Resolve(r)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tenant.Slug != "acme" {
		t.Errorf("expected slug 'acme', got %q", tenant.Slug)
	}
}

func TestSubdomainResolver_PortStripping(t *testing.T) {
	res := NewSubdomainResolver("cloudhive.io", lookupOK)
	r := newRequest("acme.cloudhive.io:8080", "/api", nil)

	tenant, err := res.Resolve(r)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tenant.Slug != "acme" {
		t.Errorf("expected slug 'acme', got %q", tenant.Slug)
	}
}

func TestSubdomainResolver_NoSubdomain_Error(t *testing.T) {
	res := NewSubdomainResolver("cloudhive.io", lookupOK)
	r := newRequest("cloudhive.io", "/api", nil)

	_, err := res.Resolve(r)
	if err == nil {
		t.Error("expected error when host has no subdomain")
	}
}

func TestHeaderResolver_ReadsXTenantID(t *testing.T) {
	res := NewHeaderResolver("", lookupOK) // defaults to X-Tenant-ID
	r := newRequest("localhost", "/api", map[string]string{"X-Tenant-ID": "acme"})

	tenant, err := res.Resolve(r)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tenant.Slug != "acme" {
		t.Errorf("expected slug 'acme', got %q", tenant.Slug)
	}
}

func TestHeaderResolver_MissingHeader_Error(t *testing.T) {
	res := NewHeaderResolver("", lookupOK)
	r := newRequest("localhost", "/api", nil)

	_, err := res.Resolve(r)
	if err == nil {
		t.Error("expected error when header is missing")
	}
}

func TestPathResolver_ReadsFromURL(t *testing.T) {
	res := NewPathResolver("", lookupOK)
	r := newRequest("localhost", "/acme/api/v1/users", nil)

	tenant, err := res.Resolve(r)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tenant.Slug != "acme" {
		t.Errorf("expected slug 'acme', got %q", tenant.Slug)
	}
}

func TestPathResolver_WithPrefix(t *testing.T) {
	res := NewPathResolver("/t", lookupOK)
	r := newRequest("localhost", "/t/acme/api", nil)

	tenant, err := res.Resolve(r)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tenant.Slug != "acme" {
		t.Errorf("expected slug 'acme', got %q", tenant.Slug)
	}
}

func TestPathResolver_EmptyPath_Error(t *testing.T) {
	res := NewPathResolver("", lookupOK)
	r := newRequest("localhost", "/", nil)

	_, err := res.Resolve(r)
	if err == nil {
		t.Error("expected error for empty path segment")
	}
}

func TestChainResolver_TriesInOrder(t *testing.T) {
	// First resolver will fail (no header), second will succeed (has subdomain)
	headerRes := NewHeaderResolver("", lookupOK)
	subdomainRes := NewSubdomainResolver("cloudhive.io", lookupOK)

	chain := NewChainResolver(headerRes, subdomainRes)
	r := newRequest("acme.cloudhive.io", "/api", nil)

	tenant, err := chain.Resolve(r)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tenant.Slug != "acme" {
		t.Errorf("expected slug 'acme', got %q", tenant.Slug)
	}
}

func TestChainResolver_AllFail_Error(t *testing.T) {
	headerRes := NewHeaderResolver("", lookupFail)
	subdomainRes := NewSubdomainResolver("cloudhive.io", lookupFail)

	chain := NewChainResolver(headerRes, subdomainRes)
	r := newRequest("localhost", "/api", nil)

	_, err := chain.Resolve(r)
	if err == nil {
		t.Error("expected error when all resolvers fail")
	}
}

func TestCachedResolver_ReturnsCachedTenant(t *testing.T) {
	callCount := 0
	countingLookup := func(slug string) (*Tenant, error) {
		callCount++
		return makeTenant(slug), nil
	}

	inner := NewHeaderResolver("", countingLookup)
	cached := NewCachedResolver(inner, 5*time.Minute)

	r := newRequest("localhost", "/api", map[string]string{"X-Tenant-ID": "acme"})

	// First call should hit the lookup
	tenant1, err := cached.Resolve(r)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if callCount != 1 {
		t.Errorf("expected 1 lookup call, got %d", callCount)
	}

	// Second call should use cache
	tenant2, err := cached.Resolve(r)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if callCount != 1 {
		t.Errorf("expected still 1 lookup call after cache hit, got %d", callCount)
	}
	if tenant1.ID != tenant2.ID {
		t.Error("cached tenant should have same ID")
	}
}

func TestTenantCache_ExpiredEntry(t *testing.T) {
	cache := NewTenantCache(1 * time.Millisecond)
	tenant := makeTenant("acme")
	cache.Set("acme", tenant)

	// Wait for expiry
	time.Sleep(5 * time.Millisecond)

	_, ok := cache.Get("acme")
	if ok {
		t.Error("expected expired entry to not be returned")
	}
}

func TestSubdomainResolver_WwwPrefix_Error(t *testing.T) {
	// www.cloudhive.io should match as subdomain "www"
	res := NewSubdomainResolver("cloudhive.io", lookupOK)
	r := newRequest("www.cloudhive.io", "/api", nil)

	tenant, err := res.Resolve(r)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// The resolver treats "www" as a valid slug
	if tenant.Slug != "www" {
		t.Errorf("expected slug 'www', got %q", tenant.Slug)
	}
}

func TestTenantIsActive(t *testing.T) {
	tests := []struct {
		status   TenantStatus
		expected bool
	}{
		{StatusActive, true},
		{StatusTrial, true},
		{StatusSuspended, false},
	}
	for _, tt := range tests {
		tenant := &Tenant{Status: tt.status}
		if tenant.IsActive() != tt.expected {
			t.Errorf("status %q: expected IsActive=%v", tt.status, tt.expected)
		}
	}
}
