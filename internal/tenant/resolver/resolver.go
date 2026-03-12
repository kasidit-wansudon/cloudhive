package resolver

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// TenantStatus represents the status of a tenant account.
type TenantStatus string

const (
	StatusActive    TenantStatus = "active"
	StatusSuspended TenantStatus = "suspended"
	StatusTrial     TenantStatus = "trial"
)

// Tenant holds the core identity and metadata of a resolved tenant.
type Tenant struct {
	ID        string            `json:"id"`
	Slug      string            `json:"slug"`
	Name      string            `json:"name"`
	Domain    string            `json:"domain"`
	Plan      string            `json:"plan"`
	Status    TenantStatus      `json:"status"`
	Settings  map[string]string `json:"settings,omitempty"`
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
}

// IsActive returns true when the tenant is in an operational state.
func (t *Tenant) IsActive() bool {
	return t.Status == StatusActive || t.Status == StatusTrial
}

// Resolver resolves an incoming HTTP request to a Tenant.
type Resolver interface {
	Resolve(r *http.Request) (*Tenant, error)
}

// ---------- Subdomain resolver ----------

// SubdomainResolver extracts the tenant slug from the first subdomain label.
// For example, "acme.cloudhive.io" resolves slug "acme".
type SubdomainResolver struct {
	BaseDomain string
	Lookup     func(slug string) (*Tenant, error)
}

func NewSubdomainResolver(baseDomain string, lookup func(string) (*Tenant, error)) *SubdomainResolver {
	return &SubdomainResolver{BaseDomain: baseDomain, Lookup: lookup}
}

func (s *SubdomainResolver) Resolve(r *http.Request) (*Tenant, error) {
	host := r.Host
	// Strip port if present.
	if idx := strings.LastIndex(host, ":"); idx != -1 {
		host = host[:idx]
	}

	if !strings.HasSuffix(host, "."+s.BaseDomain) {
		return nil, fmt.Errorf("resolver/subdomain: host %q does not match base domain %q", host, s.BaseDomain)
	}

	slug := strings.TrimSuffix(host, "."+s.BaseDomain)
	if slug == "" || strings.Contains(slug, ".") {
		return nil, fmt.Errorf("resolver/subdomain: invalid subdomain in host %q", host)
	}

	return s.Lookup(slug)
}

// ---------- Header resolver ----------

// HeaderResolver reads the tenant identifier from an HTTP header,
// defaulting to "X-Tenant-ID".
type HeaderResolver struct {
	HeaderName string
	Lookup     func(id string) (*Tenant, error)
}

func NewHeaderResolver(headerName string, lookup func(string) (*Tenant, error)) *HeaderResolver {
	if headerName == "" {
		headerName = "X-Tenant-ID"
	}
	return &HeaderResolver{HeaderName: headerName, Lookup: lookup}
}

func (h *HeaderResolver) Resolve(r *http.Request) (*Tenant, error) {
	val := r.Header.Get(h.HeaderName)
	if val == "" {
		return nil, fmt.Errorf("resolver/header: missing header %q", h.HeaderName)
	}
	return h.Lookup(strings.TrimSpace(val))
}

// ---------- Path resolver ----------

// PathResolver extracts the tenant slug from the first segment of the URL path.
// For example, "/acme/api/v1/users" resolves slug "acme".
type PathResolver struct {
	Prefix string // optional path prefix to strip first, e.g. "/t"
	Lookup func(slug string) (*Tenant, error)
}

func NewPathResolver(prefix string, lookup func(string) (*Tenant, error)) *PathResolver {
	return &PathResolver{Prefix: prefix, Lookup: lookup}
}

func (p *PathResolver) Resolve(r *http.Request) (*Tenant, error) {
	path := r.URL.Path
	if p.Prefix != "" {
		if !strings.HasPrefix(path, p.Prefix+"/") {
			return nil, fmt.Errorf("resolver/path: path %q does not start with prefix %q", path, p.Prefix)
		}
		path = strings.TrimPrefix(path, p.Prefix)
	}

	path = strings.TrimPrefix(path, "/")
	segments := strings.SplitN(path, "/", 2)
	if len(segments) == 0 || segments[0] == "" {
		return nil, fmt.Errorf("resolver/path: no tenant segment in path %q", r.URL.Path)
	}

	return p.Lookup(segments[0])
}

// ---------- Chain resolver ----------

// ChainResolver iterates through a list of resolvers and returns the first
// successful result.  All errors are collected; if no resolver succeeds the
// combined error is returned.
type ChainResolver struct {
	resolvers []Resolver
}

func NewChainResolver(resolvers ...Resolver) *ChainResolver {
	return &ChainResolver{resolvers: resolvers}
}

func (c *ChainResolver) Resolve(r *http.Request) (*Tenant, error) {
	var errs []string
	for _, res := range c.resolvers {
		tenant, err := res.Resolve(r)
		if err == nil && tenant != nil {
			return tenant, nil
		}
		if err != nil {
			errs = append(errs, err.Error())
		}
	}
	return nil, fmt.Errorf("resolver/chain: all resolvers failed: %s", strings.Join(errs, "; "))
}

// ---------- Tenant cache ----------

type cachedEntry struct {
	tenant    *Tenant
	expiresAt time.Time
}

// TenantCache provides an in-memory cache for resolved tenants with a
// configurable TTL.  It is safe for concurrent use.
type TenantCache struct {
	store sync.Map
	ttl   time.Duration
}

// NewTenantCache creates a cache with the given TTL.
func NewTenantCache(ttl time.Duration) *TenantCache {
	return &TenantCache{ttl: ttl}
}

// Get retrieves a tenant by key if present and not expired.
func (c *TenantCache) Get(key string) (*Tenant, bool) {
	val, ok := c.store.Load(key)
	if !ok {
		return nil, false
	}
	entry := val.(*cachedEntry)
	if time.Now().After(entry.expiresAt) {
		c.store.Delete(key)
		return nil, false
	}
	return entry.tenant, true
}

// Set stores a tenant under the given key.
func (c *TenantCache) Set(key string, tenant *Tenant) {
	c.store.Store(key, &cachedEntry{
		tenant:    tenant,
		expiresAt: time.Now().Add(c.ttl),
	})
}

// Delete removes a cached tenant.
func (c *TenantCache) Delete(key string) {
	c.store.Delete(key)
}

// Purge removes all expired entries.  Intended to be called periodically.
func (c *TenantCache) Purge() {
	now := time.Now()
	c.store.Range(func(key, value any) bool {
		entry := value.(*cachedEntry)
		if now.After(entry.expiresAt) {
			c.store.Delete(key)
		}
		return true
	})
}

// CachedResolver wraps another Resolver with a TenantCache layer.
type CachedResolver struct {
	inner Resolver
	cache *TenantCache
}

// NewCachedResolver decorates an existing resolver with caching.
func NewCachedResolver(inner Resolver, ttl time.Duration) *CachedResolver {
	return &CachedResolver{
		inner: inner,
		cache: NewTenantCache(ttl),
	}
}

func (cr *CachedResolver) Resolve(r *http.Request) (*Tenant, error) {
	key := r.Host + r.URL.Path + r.Header.Get("X-Tenant-ID")
	if tenant, ok := cr.cache.Get(key); ok {
		return tenant, nil
	}

	tenant, err := cr.inner.Resolve(r)
	if err != nil {
		return nil, err
	}
	cr.cache.Set(key, tenant)
	return tenant, nil
}

// InvalidateCache removes a cached tenant entry.
func (cr *CachedResolver) InvalidateCache(key string) {
	cr.cache.Delete(key)
}
