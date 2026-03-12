// Command api starts the CloudHive API server. It loads configuration from
// environment variables, initializes all services and infrastructure, registers
// HTTP routes with middleware, and performs a graceful shutdown on SIGINT/SIGTERM.
package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/kasidit-wansudon/cloudhive/internal/admin"
	"github.com/kasidit-wansudon/cloudhive/internal/admin/analytics"
	"github.com/kasidit-wansudon/cloudhive/internal/admin/audit"
	"github.com/kasidit-wansudon/cloudhive/internal/admin/impersonate"
	"github.com/kasidit-wansudon/cloudhive/internal/auth"
	authjwt "github.com/kasidit-wansudon/cloudhive/internal/auth/jwt"
	authmfa "github.com/kasidit-wansudon/cloudhive/internal/auth/mfa"
	authmw "github.com/kasidit-wansudon/cloudhive/internal/auth/middleware"
	"github.com/kasidit-wansudon/cloudhive/internal/auth/oauth"
	"github.com/kasidit-wansudon/cloudhive/internal/billing"
	"github.com/kasidit-wansudon/cloudhive/internal/billing/invoice"
	"github.com/kasidit-wansudon/cloudhive/internal/billing/subscription"
	"github.com/kasidit-wansudon/cloudhive/internal/billing/usage"
	"github.com/kasidit-wansudon/cloudhive/internal/billing/webhook"
	"github.com/kasidit-wansudon/cloudhive/internal/notification/realtime"
	"github.com/kasidit-wansudon/cloudhive/internal/pkg/cache"
	"github.com/kasidit-wansudon/cloudhive/internal/pkg/logger"
	"github.com/kasidit-wansudon/cloudhive/internal/pkg/queue"
	"github.com/kasidit-wansudon/cloudhive/internal/rbac"
	"github.com/kasidit-wansudon/cloudhive/internal/rbac/policy"
	"github.com/kasidit-wansudon/cloudhive/internal/rbac/resource"
	"github.com/kasidit-wansudon/cloudhive/internal/storage"
	"github.com/kasidit-wansudon/cloudhive/internal/tenant"
	tenantcfg "github.com/kasidit-wansudon/cloudhive/internal/tenant/config"
	"github.com/kasidit-wansudon/cloudhive/internal/tenant/isolation"
	"github.com/kasidit-wansudon/cloudhive/internal/tenant/resolver"
)

// appConfig holds all configuration values extracted from environment variables.
type appConfig struct {
	Port            int
	Host            string
	Env             string
	LogLevel        string
	LogFormat       string
	DatabaseURL     string
	RedisHost       string
	RedisPort       int
	RedisPassword   string
	RedisDB         int
	NatsURL         string
	JWTAccessSecret string
	JWTRefreshSecret string
	CORSOrigins     []string
	BaseDomain      string
	ShutdownTimeout time.Duration
	StorageProvider string
	StorageRoot     string
	StorageRegion   string
	StorageKey      string
	StorageSecret   string
	StorageProject  string
	StripeWebhookSecret string
}

func loadConfig() appConfig {
	return appConfig{
		Port:                envInt("PORT", 8080),
		Host:                envStr("HOST", "0.0.0.0"),
		Env:                 envStr("ENV", "development"),
		LogLevel:            envStr("LOG_LEVEL", "info"),
		LogFormat:           envStr("LOG_FORMAT", "json"),
		DatabaseURL:         envStr("DATABASE_URL", "postgres://cloudhive:cloudhive@localhost:5432/cloudhive?sslmode=disable"),
		RedisHost:           envStr("REDIS_HOST", "localhost"),
		RedisPort:           envInt("REDIS_PORT", 6379),
		RedisPassword:       envStr("REDIS_PASSWORD", ""),
		RedisDB:             envInt("REDIS_DB", 0),
		NatsURL:             envStr("NATS_URL", "nats://localhost:4222"),
		JWTAccessSecret:     envStr("JWT_ACCESS_SECRET", "cloudhive-access-secret-change-me"),
		JWTRefreshSecret:    envStr("JWT_REFRESH_SECRET", "cloudhive-refresh-secret-change-me"),
		CORSOrigins:         strings.Split(envStr("CORS_ORIGINS", "*"), ","),
		BaseDomain:          envStr("BASE_DOMAIN", "cloudhive.io"),
		ShutdownTimeout:     time.Duration(envInt("SHUTDOWN_TIMEOUT_SECONDS", 15)) * time.Second,
		StorageProvider:     envStr("STORAGE_PROVIDER", "local"),
		StorageRoot:         envStr("STORAGE_ROOT", "/tmp/cloudhive-storage"),
		StorageRegion:       envStr("STORAGE_REGION", "us-east-1"),
		StorageKey:          envStr("STORAGE_ACCESS_KEY", ""),
		StorageSecret:       envStr("STORAGE_SECRET_KEY", ""),
		StorageProject:      envStr("STORAGE_PROJECT_ID", ""),
		StripeWebhookSecret: envStr("STRIPE_WEBHOOK_SECRET", "whsec_test"),
	}
}

func main() {
	cfg := loadConfig()
	log := logger.NewLogger(cfg.LogLevel, cfg.LogFormat)

	printBanner(cfg)
	log.Info("starting CloudHive API server")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// ---- Database (pgxpool for admin services) ----
	poolCfg, err := pgxpool.ParseConfig(cfg.DatabaseURL)
	if err != nil {
		log.WithError(err).Fatal("failed to parse database URL")
	}
	poolCfg.MaxConns = 20
	poolCfg.MinConns = 2
	poolCfg.MaxConnLifetime = 30 * time.Minute
	poolCfg.MaxConnIdleTime = 5 * time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		log.WithError(err).Fatal("failed to create database pool")
	}
	defer pool.Close()

	if err := pool.Ping(ctx); err != nil {
		log.WithError(err).Fatal("database ping failed")
	}
	log.Info("database connection established")

	// ---- Standard database/sql connection (for tenant services) ----
	stdDB, err := sql.Open("pgx", cfg.DatabaseURL)
	if err != nil {
		log.WithError(err).Fatal("failed to open sql.DB")
	}
	defer stdDB.Close()
	stdDB.SetMaxOpenConns(20)
	stdDB.SetMaxIdleConns(5)
	stdDB.SetConnMaxLifetime(30 * time.Minute)

	// ---- Redis cache ----
	redisCache, err := cache.NewRedisClient(ctx, cache.Config{
		Host:     cfg.RedisHost,
		Port:     cfg.RedisPort,
		Password: cfg.RedisPassword,
		DB:       cfg.RedisDB,
	})
	if err != nil {
		log.WithError(err).Fatal("failed to connect to Redis")
	}
	defer redisCache.Close()
	log.Info("redis connection established")

	// ---- NATS queue ----
	q, err := queue.NewQueue(queue.Config{
		URL:  cfg.NatsURL,
		Name: "cloudhive-api",
	})
	if err != nil {
		log.WithError(err).Fatal("failed to connect to NATS")
	}
	defer q.Close()
	log.Info("NATS connection established")

	// ---- JWT and MFA services ----
	jwtCfg := authjwt.DefaultConfig(cfg.JWTAccessSecret, cfg.JWTRefreshSecret)
	jwtService := authjwt.NewService(jwtCfg)
	mfaService := authmfa.NewService("CloudHive")
	oauthRegistry := oauth.NewRegistry()

	// ---- Auth service ----
	authCacheAdapter := &authCacheStore{c: redisCache}
	authUserStore := &dbUserStore{db: stdDB}
	authService := auth.NewAuthService(authUserStore, authCacheAdapter, jwtService, mfaService, oauthRegistry)
	authHandler := auth.NewAuthHandler(authService, oauthRegistry)

	// ---- Tenant services ----
	configCacheAdapter := &configCacheStore{c: redisCache}
	configService := tenantcfg.NewConfigService(stdDB, configCacheAdapter)
	schemaIsolator := isolation.NewSchemaIsolator(stdDB)
	tenantService := tenant.NewTenantService(stdDB, schemaIsolator, configService)
	tenantHandler := tenant.NewTenantHandler(tenantService, configService)

	// ---- Tenant resolver ----
	headerResolver := resolver.NewHeaderResolver("X-Tenant-ID", func(id string) (*resolver.Tenant, error) {
		return tenantService.GetByID(ctx, id)
	})
	subdomainResolver := resolver.NewSubdomainResolver(cfg.BaseDomain, func(slug string) (*resolver.Tenant, error) {
		return tenantService.GetBySlug(ctx, slug)
	})
	_ = resolver.NewChainResolver(headerResolver, subdomainResolver)

	// ---- RBAC ----
	policyEngine := policy.NewPolicyEngine()
	resourceService := resource.NewResourceService()
	rbacHandler := rbac.NewRBACHandler(policyEngine, resourceService)

	// ---- Billing services ----
	billingLog := log.WithField("component", "billing")
	subService := subscription.NewSubscriptionService(nil, nil, billingLog)
	usageService := usage.NewUsageService(nil, nil, billingLog)
	invoiceService := invoice.NewInvoiceService(nil, nil, billingLog)
	webhookHandler := webhook.NewWebhookHandler(cfg.StripeWebhookSecret, nil, nil, nil, nil, nil, billingLog)
	billingHandler := billing.NewBillingHandler(subService, usageService, invoiceService, webhookHandler, log)

	// ---- Admin services ----
	analyticsService := analytics.NewAnalyticsService(pool)
	impersonationService := impersonate.NewImpersonationService(pool)
	auditService := audit.NewAuditService(pool, 5*time.Second, 100)
	defer auditService.Close()
	adminHandler := admin.NewAdminHandler(pool, analyticsService, impersonationService, auditService, log)

	// ---- Storage ----
	store, err := storage.NewStorage(storage.Config{
		Provider:  cfg.StorageProvider,
		LocalRoot: cfg.StorageRoot,
		Region:    cfg.StorageRegion,
		AccessKey: cfg.StorageKey,
		SecretKey: cfg.StorageSecret,
		ProjectID: cfg.StorageProject,
	})
	if err != nil {
		log.WithError(err).Fatal("failed to initialize storage")
	}
	_ = store // available for file upload handlers

	// ---- WebSocket hub ----
	wsHub := realtime.NewHub()
	go wsHub.Run()
	_ = q // queue available for publishing jobs

	// ---- Router ----
	mux := http.NewServeMux()

	// Health and readiness probes.
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})

	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if err := pool.Ping(r.Context()); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "not_ready", "error": err.Error()})
			return
		}
		if err := redisCache.HealthCheck(r.Context()); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "not_ready", "error": err.Error()})
			return
		}
		if err := q.HealthCheck(); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "not_ready", "error": err.Error()})
			return
		}
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ready"})
	})

	// WebSocket endpoint.
	mux.HandleFunc("/ws", wsHub.ServeWS)

	// Route groups: each handler registers its own route patterns.
	authHandler.RegisterRoutes(mux)
	tenantHandler.RegisterRoutes(mux)
	billingHandler.RegisterRoutes(mux)
	rbacHandler.RegisterRoutes(mux)
	adminHandler.RegisterRoutes(mux)

	// ---- Middleware stack ----
	// Applied outermost-first: CORS -> RequestID -> Logging -> Recovery
	var handler http.Handler = mux
	handler = recoveryMiddleware(log, handler)
	handler = log.HTTPRequestLogging(handler)
	handler = requestIDMiddleware(handler)
	handler = corsMiddleware(cfg.CORSOrigins, handler)

	// ---- Server ----
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20, // 1 MB
	}

	// Start server in background.
	errCh := make(chan error, 1)
	go func() {
		log.WithField("addr", addr).WithField("env", cfg.Env).Info("listening")
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()

	// ---- Graceful shutdown ----
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-sigCh:
		log.WithField("signal", sig.String()).Info("received shutdown signal")
	case err := <-errCh:
		log.WithError(err).Error("server error")
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer shutdownCancel()

	log.Info("shutting down server")
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.WithError(err).Error("server shutdown error")
	}

	log.Info("flushing audit log")
	_ = auditService.Flush(shutdownCtx)

	log.Info("cleanup complete, exiting")
}

// ==================== Interface adapters ====================

// authCacheStore adapts *cache.Cache to auth.CacheStore.
type authCacheStore struct {
	c *cache.Cache
}

func (a *authCacheStore) Set(ctx context.Context, key string, value interface{}, ttl time.Duration) error {
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("marshal cache value: %w", err)
	}
	return a.c.SetWithTTL(ctx, key, string(data), ttl)
}

func (a *authCacheStore) Get(ctx context.Context, key string) (string, error) {
	return a.c.Get(ctx, key)
}

func (a *authCacheStore) Delete(ctx context.Context, key string) error {
	return a.c.Delete(ctx, key)
}

// configCacheStore adapts *cache.Cache to tenantcfg.CacheStore.
type configCacheStore struct {
	c *cache.Cache
}

func (cc *configCacheStore) Get(ctx context.Context, key string) (string, error) {
	return cc.c.Get(ctx, key)
}

func (cc *configCacheStore) Set(ctx context.Context, key string, value string, ttl time.Duration) error {
	return cc.c.SetWithTTL(ctx, key, value, ttl)
}

func (cc *configCacheStore) Del(ctx context.Context, key string) error {
	return cc.c.Delete(ctx, key)
}

// dbUserStore adapts *sql.DB to auth.UserStore.
type dbUserStore struct {
	db *sql.DB
}

func (s *dbUserStore) CreateUser(ctx context.Context, user *auth.User) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO users (id, email, name, password_hash, tenant_id, role, mfa_enabled, mfa_secret, provider, provider_id, avatar_url, created_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		user.ID, user.Email, user.Name, user.PasswordHash, user.TenantID, user.Role,
		user.MFAEnabled, user.MFASecret, user.Provider, user.ProviderID, user.AvatarURL,
		user.CreatedAt, user.UpdatedAt)
	return err
}

func (s *dbUserStore) GetUserByEmail(ctx context.Context, email string) (*auth.User, error) {
	return s.scanUser(s.db.QueryRowContext(ctx,
		`SELECT id, email, name, password_hash, tenant_id, role, mfa_enabled, mfa_secret, provider, provider_id, avatar_url, created_at, updated_at
		 FROM users WHERE email = $1`, email))
}

func (s *dbUserStore) GetUserByID(ctx context.Context, id string) (*auth.User, error) {
	return s.scanUser(s.db.QueryRowContext(ctx,
		`SELECT id, email, name, password_hash, tenant_id, role, mfa_enabled, mfa_secret, provider, provider_id, avatar_url, created_at, updated_at
		 FROM users WHERE id = $1`, id))
}

func (s *dbUserStore) GetUserByProvider(ctx context.Context, provider, providerID string) (*auth.User, error) {
	return s.scanUser(s.db.QueryRowContext(ctx,
		`SELECT id, email, name, password_hash, tenant_id, role, mfa_enabled, mfa_secret, provider, provider_id, avatar_url, created_at, updated_at
		 FROM users WHERE provider = $1 AND provider_id = $2`, provider, providerID))
}

func (s *dbUserStore) UpdateUser(ctx context.Context, user *auth.User) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE users SET email=$1, name=$2, password_hash=$3, tenant_id=$4, role=$5,
		 mfa_enabled=$6, mfa_secret=$7, provider=$8, provider_id=$9, avatar_url=$10, updated_at=$11
		 WHERE id=$12`,
		user.Email, user.Name, user.PasswordHash, user.TenantID, user.Role,
		user.MFAEnabled, user.MFASecret, user.Provider, user.ProviderID, user.AvatarURL,
		user.UpdatedAt, user.ID)
	return err
}

func (s *dbUserStore) StoreResetToken(ctx context.Context, userID, token string, expiresAt time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO password_reset_tokens (token, user_id, expires_at) VALUES ($1, $2, $3)`,
		token, userID, expiresAt)
	return err
}

func (s *dbUserStore) GetResetToken(ctx context.Context, token string) (string, error) {
	var userID string
	err := s.db.QueryRowContext(ctx,
		`SELECT user_id FROM password_reset_tokens WHERE token = $1 AND expires_at > NOW()`,
		token).Scan(&userID)
	if err != nil {
		return "", err
	}
	return userID, nil
}

func (s *dbUserStore) DeleteResetToken(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM password_reset_tokens WHERE token = $1`, token)
	return err
}

func (s *dbUserStore) scanUser(row *sql.Row) (*auth.User, error) {
	u := &auth.User{}
	err := row.Scan(&u.ID, &u.Email, &u.Name, &u.PasswordHash, &u.TenantID, &u.Role,
		&u.MFAEnabled, &u.MFASecret, &u.Provider, &u.ProviderID, &u.AvatarURL,
		&u.CreatedAt, &u.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return u, nil
}

// ==================== Middleware ====================

func requestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-ID")
		if id == "" {
			b := make([]byte, 16)
			_, _ = rand.Read(b)
			id = hex.EncodeToString(b)
		}
		w.Header().Set("X-Request-ID", id)
		r.Header.Set("X-Request-ID", id)
		next.ServeHTTP(w, r)
	})
}

func corsMiddleware(origins []string, next http.Handler) http.Handler {
	allowAll := len(origins) == 1 && origins[0] == "*"
	originSet := make(map[string]bool, len(origins))
	for _, o := range origins {
		originSet[strings.TrimSpace(o)] = true
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if allowAll {
			w.Header().Set("Access-Control-Allow-Origin", "*")
		} else if originSet[origin] {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
		}

		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Request-ID, X-Tenant-ID")
		w.Header().Set("Access-Control-Max-Age", "86400")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}

func recoveryMiddleware(log *logger.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rv := recover(); rv != nil {
				log.WithField("panic", rv).Error("panic recovered in HTTP handler")
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]interface{}{
					"error": map[string]string{
						"code":    "INTERNAL",
						"message": "internal server error",
					},
				})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func printBanner(cfg appConfig) {
	fmt.Println("  ____  _                   _  _   _  _")
	fmt.Println(" / ___|| |  ___   _   _  __| || | | |(_)__   __ ___")
	fmt.Println("| |    | | / _ \\ | | | |/ _` || |_| || |\\ \\ / // _ \\")
	fmt.Println("| |___ | || (_) || |_| || (_| ||  _  || | \\ V /|  __/")
	fmt.Println(" \\____||_| \\___/  \\__,_| \\__,_||_| |_||_|  \\_/  \\___|")
	fmt.Println()
	fmt.Printf("  env=%s  port=%d\n\n", cfg.Env, cfg.Port)
}

// ==================== Env helpers ====================

func envStr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}

// Ensure the authmw package is referenced so the import is not unused.
// The middleware functions are available for protected route groups.
var _ = authmw.Chain
