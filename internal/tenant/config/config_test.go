package config

import (
	"context"
	"testing"
	"time"
)

func TestDefaultConfigValues(t *testing.T) {
	svc := &ConfigService{
		Cache:    newMemoryCache(),
		CacheTTL: 5 * time.Minute,
	}
	cfg := svc.defaultConfig("tenant_1")

	if cfg.TenantID != "tenant_1" {
		t.Errorf("expected tenant_id %q, got %q", "tenant_1", cfg.TenantID)
	}
	if cfg.Branding.PrimaryColor != "#4F46E5" {
		t.Errorf("expected primary color %q, got %q", "#4F46E5", cfg.Branding.PrimaryColor)
	}
	if cfg.Branding.AppName != "CloudHive" {
		t.Errorf("expected app name %q, got %q", "CloudHive", cfg.Branding.AppName)
	}
	if cfg.Limits.MaxUsers != 10 {
		t.Errorf("expected max users 10, got %d", cfg.Limits.MaxUsers)
	}
	if cfg.Limits.MaxStorage != 5*1024*1024*1024 {
		t.Errorf("expected max storage 5GB, got %d", cfg.Limits.MaxStorage)
	}
	if cfg.Limits.MaxAPIRequests != 10000 {
		t.Errorf("expected max api requests 10000, got %d", cfg.Limits.MaxAPIRequests)
	}
}

func TestDefaultConfigFeatureFlags(t *testing.T) {
	svc := &ConfigService{
		Cache:    newMemoryCache(),
		CacheTTL: 5 * time.Minute,
	}
	cfg := svc.defaultConfig("t1")

	expected := map[string]bool{
		"webhooks":  false,
		"sso":       false,
		"audit_log": true,
	}
	for feature, want := range expected {
		got, ok := cfg.Features[feature]
		if !ok {
			t.Errorf("expected feature %q to be present", feature)
			continue
		}
		if got != want {
			t.Errorf("feature %q: expected %v, got %v", feature, want, got)
		}
	}
}

func TestMergeConfigBranding(t *testing.T) {
	dst := &TenantConfig{
		Branding: Branding{
			PrimaryColor: "#000000",
			AppName:      "Original",
		},
	}
	src := &TenantConfig{
		Branding: Branding{
			LogoURL:      "https://example.com/logo.png",
			PrimaryColor: "#FF0000",
		},
	}
	mergeConfig(dst, src)

	if dst.Branding.LogoURL != "https://example.com/logo.png" {
		t.Errorf("expected logo URL to be merged, got %q", dst.Branding.LogoURL)
	}
	if dst.Branding.PrimaryColor != "#FF0000" {
		t.Errorf("expected primary color #FF0000, got %q", dst.Branding.PrimaryColor)
	}
	// AppName should remain since src.AppName is empty
	if dst.Branding.AppName != "Original" {
		t.Errorf("expected app name to remain %q, got %q", "Original", dst.Branding.AppName)
	}
}

func TestMergeConfigLimits(t *testing.T) {
	dst := &TenantConfig{
		Limits: Limits{MaxUsers: 10, MaxStorage: 1000, MaxAPIRequests: 5000},
	}
	src := &TenantConfig{
		Limits: Limits{MaxUsers: 50},
	}
	mergeConfig(dst, src)

	if dst.Limits.MaxUsers != 50 {
		t.Errorf("expected max users 50, got %d", dst.Limits.MaxUsers)
	}
	// MaxStorage and MaxAPIRequests should remain unchanged (src is 0)
	if dst.Limits.MaxStorage != 1000 {
		t.Errorf("expected max storage 1000, got %d", dst.Limits.MaxStorage)
	}
	if dst.Limits.MaxAPIRequests != 5000 {
		t.Errorf("expected max api requests 5000, got %d", dst.Limits.MaxAPIRequests)
	}
}

func TestMergeConfigSMTP(t *testing.T) {
	dst := &TenantConfig{
		SMTP: SMTPConfig{Host: "old.smtp.com", Port: 25},
	}
	src := &TenantConfig{
		SMTP: SMTPConfig{Host: "new.smtp.com", Port: 587, User: "user", Pass: "pass", FromEmail: "noreply@new.com"},
	}
	mergeConfig(dst, src)

	if dst.SMTP.Host != "new.smtp.com" {
		t.Errorf("expected SMTP host %q, got %q", "new.smtp.com", dst.SMTP.Host)
	}
	if dst.SMTP.Port != 587 {
		t.Errorf("expected SMTP port 587, got %d", dst.SMTP.Port)
	}
	if dst.SMTP.FromEmail != "noreply@new.com" {
		t.Errorf("expected from email %q, got %q", "noreply@new.com", dst.SMTP.FromEmail)
	}
}

func TestMergeConfigFeatures(t *testing.T) {
	dst := &TenantConfig{
		Features: map[string]bool{"webhooks": false, "sso": false},
	}
	src := &TenantConfig{
		Features: map[string]bool{"sso": true, "new_feature": true},
	}
	mergeConfig(dst, src)

	if !dst.Features["sso"] {
		t.Error("expected sso to be true after merge")
	}
	if !dst.Features["new_feature"] {
		t.Error("expected new_feature to be true after merge")
	}
	if dst.Features["webhooks"] {
		t.Error("expected webhooks to remain false")
	}
}

func TestMemoryCacheSetAndGet(t *testing.T) {
	cache := newMemoryCache()
	ctx := context.Background()

	if err := cache.Set(ctx, "key1", "value1", 5*time.Minute); err != nil {
		t.Fatalf("unexpected error on Set: %v", err)
	}

	val, err := cache.Get(ctx, "key1")
	if err != nil {
		t.Fatalf("unexpected error on Get: %v", err)
	}
	if val != "value1" {
		t.Errorf("expected %q, got %q", "value1", val)
	}
}

func TestMemoryCacheKeyNotFound(t *testing.T) {
	cache := newMemoryCache()
	ctx := context.Background()

	_, err := cache.Get(ctx, "nonexistent")
	if err == nil {
		t.Fatal("expected error for missing key, got nil")
	}
}

func TestMemoryCacheDel(t *testing.T) {
	cache := newMemoryCache()
	ctx := context.Background()

	_ = cache.Set(ctx, "key1", "value1", 5*time.Minute)
	_ = cache.Del(ctx, "key1")

	_, err := cache.Get(ctx, "key1")
	if err == nil {
		t.Fatal("expected error after delete, got nil")
	}
}

func TestNewConfigServiceDefaultCache(t *testing.T) {
	svc := NewConfigService(nil, nil)
	if svc.Cache == nil {
		t.Fatal("expected non-nil cache when nil is passed")
	}
	if svc.CacheTTL != 5*time.Minute {
		t.Errorf("expected cache TTL 5m, got %v", svc.CacheTTL)
	}
}
