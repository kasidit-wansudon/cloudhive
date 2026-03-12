package config

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sync"
	"time"
)

// ---------- Configuration structs ----------

// Branding holds tenant-level visual identity settings.
type Branding struct {
	LogoURL      string `json:"logo_url"`
	PrimaryColor string `json:"primary_color"`
	AppName      string `json:"app_name"`
}

// SMTPConfig holds outbound email configuration for a tenant.
type SMTPConfig struct {
	Host      string `json:"host"`
	Port      int    `json:"port"`
	User      string `json:"user"`
	Pass      string `json:"pass"`
	FromEmail string `json:"from_email"`
}

// WebhookConfig controls the tenant webhook subsystem.
type WebhookConfig struct {
	Enabled bool   `json:"enabled"`
	Secret  string `json:"secret"`
}

// Limits defines quotas enforced per tenant.
type Limits struct {
	MaxUsers       int   `json:"max_users"`
	MaxStorage     int64 `json:"max_storage_bytes"`
	MaxAPIRequests int   `json:"max_api_requests"`
}

// TenantConfig is the complete per-tenant configuration document.
type TenantConfig struct {
	TenantID  string          `json:"tenant_id"`
	Branding  Branding        `json:"branding"`
	Features  map[string]bool `json:"features"`
	Limits    Limits          `json:"limits"`
	SMTP      SMTPConfig      `json:"smtp"`
	Webhooks  WebhookConfig   `json:"webhooks"`
	UpdatedAt time.Time       `json:"updated_at"`
}

// ---------- Cache layer (Redis-like in-memory stand-in) ----------

// CacheStore is a minimal interface so callers can supply a real Redis client.
type CacheStore interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key string, value string, ttl time.Duration) error
	Del(ctx context.Context, key string) error
}

// memoryCache is an in-process fallback when no external cache is available.
type memoryCache struct {
	mu    sync.RWMutex
	items map[string]memoryCacheItem
}

type memoryCacheItem struct {
	value     string
	expiresAt time.Time
}

func newMemoryCache() *memoryCache {
	return &memoryCache{items: make(map[string]memoryCacheItem)}
}

func (m *memoryCache) Get(_ context.Context, key string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	item, ok := m.items[key]
	if !ok || time.Now().After(item.expiresAt) {
		return "", fmt.Errorf("cache: key %q not found", key)
	}
	return item.value, nil
}

func (m *memoryCache) Set(_ context.Context, key, value string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.items[key] = memoryCacheItem{value: value, expiresAt: time.Now().Add(ttl)}
	return nil
}

func (m *memoryCache) Del(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.items, key)
	return nil
}

// ---------- ConfigService ----------

// ConfigService provides CRUD for per-tenant configuration, reading from
// cache first with a database fallback.
type ConfigService struct {
	DB       *sql.DB
	Cache    CacheStore
	CacheTTL time.Duration
}

// NewConfigService constructs a ConfigService.  If cache is nil an in-memory
// map is used instead.
func NewConfigService(db *sql.DB, cache CacheStore) *ConfigService {
	if cache == nil {
		cache = newMemoryCache()
	}
	return &ConfigService{
		DB:       db,
		Cache:    cache,
		CacheTTL: 5 * time.Minute,
	}
}

func (s *ConfigService) cacheKey(tenantID string) string {
	return "tenant_config:" + tenantID
}

// GetConfig returns the full configuration for a tenant.
func (s *ConfigService) GetConfig(ctx context.Context, tenantID string) (*TenantConfig, error) {
	// Try cache first.
	if raw, err := s.Cache.Get(ctx, s.cacheKey(tenantID)); err == nil {
		var cfg TenantConfig
		if err := json.Unmarshal([]byte(raw), &cfg); err == nil {
			return &cfg, nil
		}
	}

	// Fallback to database.
	row := s.DB.QueryRowContext(ctx,
		`SELECT tenant_id, config_json, updated_at FROM tenant_configs WHERE tenant_id = $1`, tenantID)

	var raw string
	var cfg TenantConfig
	if err := row.Scan(&cfg.TenantID, &raw, &cfg.UpdatedAt); err != nil {
		if err == sql.ErrNoRows {
			return s.defaultConfig(tenantID), nil
		}
		return nil, fmt.Errorf("config: get: %w", err)
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return nil, fmt.Errorf("config: unmarshal: %w", err)
	}
	cfg.TenantID = tenantID

	// Warm cache.
	_ = s.setCache(ctx, &cfg)
	return &cfg, nil
}

// UpdateConfig merges the provided partial updates into the existing config
// and persists the result.
func (s *ConfigService) UpdateConfig(ctx context.Context, tenantID string, updates *TenantConfig) (*TenantConfig, error) {
	current, err := s.GetConfig(ctx, tenantID)
	if err != nil {
		return nil, err
	}

	mergeConfig(current, updates)
	current.UpdatedAt = time.Now().UTC()

	data, err := json.Marshal(current)
	if err != nil {
		return nil, fmt.Errorf("config: marshal: %w", err)
	}

	_, err = s.DB.ExecContext(ctx,
		`INSERT INTO tenant_configs (tenant_id, config_json, updated_at)
		 VALUES ($1, $2, $3)
		 ON CONFLICT (tenant_id) DO UPDATE SET config_json = $2, updated_at = $3`,
		tenantID, string(data), current.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("config: upsert: %w", err)
	}

	_ = s.setCache(ctx, current)
	return current, nil
}

// GetFeatureFlag returns whether a feature is enabled for the tenant.
func (s *ConfigService) GetFeatureFlag(ctx context.Context, tenantID, feature string) (bool, error) {
	cfg, err := s.GetConfig(ctx, tenantID)
	if err != nil {
		return false, err
	}
	return cfg.Features[feature], nil
}

// SetFeatureFlag toggles a single feature flag for the tenant.
func (s *ConfigService) SetFeatureFlag(ctx context.Context, tenantID, feature string, enabled bool) error {
	cfg, err := s.GetConfig(ctx, tenantID)
	if err != nil {
		return err
	}
	if cfg.Features == nil {
		cfg.Features = make(map[string]bool)
	}
	cfg.Features[feature] = enabled
	_, err = s.UpdateConfig(ctx, tenantID, cfg)
	return err
}

// GetBranding returns the branding settings for a tenant.
func (s *ConfigService) GetBranding(ctx context.Context, tenantID string) (*Branding, error) {
	cfg, err := s.GetConfig(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	return &cfg.Branding, nil
}

// ---------- helpers ----------

func (s *ConfigService) setCache(ctx context.Context, cfg *TenantConfig) error {
	data, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return s.Cache.Set(ctx, s.cacheKey(cfg.TenantID), string(data), s.CacheTTL)
}

func (s *ConfigService) defaultConfig(tenantID string) *TenantConfig {
	return &TenantConfig{
		TenantID: tenantID,
		Branding: Branding{
			PrimaryColor: "#4F46E5",
			AppName:      "CloudHive",
		},
		Features: map[string]bool{
			"webhooks":  false,
			"sso":       false,
			"audit_log": true,
		},
		Limits: Limits{
			MaxUsers:       10,
			MaxStorage:     5 * 1024 * 1024 * 1024, // 5 GB
			MaxAPIRequests: 10000,
		},
		Webhooks: WebhookConfig{Enabled: false},
	}
}

// mergeConfig applies non-zero fields from src into dst.
func mergeConfig(dst, src *TenantConfig) {
	if src.Branding.LogoURL != "" {
		dst.Branding.LogoURL = src.Branding.LogoURL
	}
	if src.Branding.PrimaryColor != "" {
		dst.Branding.PrimaryColor = src.Branding.PrimaryColor
	}
	if src.Branding.AppName != "" {
		dst.Branding.AppName = src.Branding.AppName
	}
	if src.Limits.MaxUsers > 0 {
		dst.Limits.MaxUsers = src.Limits.MaxUsers
	}
	if src.Limits.MaxStorage > 0 {
		dst.Limits.MaxStorage = src.Limits.MaxStorage
	}
	if src.Limits.MaxAPIRequests > 0 {
		dst.Limits.MaxAPIRequests = src.Limits.MaxAPIRequests
	}
	if src.SMTP.Host != "" {
		dst.SMTP = src.SMTP
	}
	dst.Webhooks = src.Webhooks
	for k, v := range src.Features {
		if dst.Features == nil {
			dst.Features = make(map[string]bool)
		}
		dst.Features[k] = v
	}
}
