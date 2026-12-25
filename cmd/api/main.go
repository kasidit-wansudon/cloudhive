// Command api starts the CloudHive API server. It loads configuration from
// environment variables, initializes all services and infrastructure, registers
// HTTP routes with middleware, and performs a graceful shutdown on SIGINT/SIGTERM.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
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

	authjwt "github.com/kasidit-wansudon/cloudhive/internal/auth/jwt"
	authmfa "github.com/kasidit-wansudon/cloudhive/internal/auth/mfa"
	"github.com/kasidit-wansudon/cloudhive/internal/notification/realtime"
	"github.com/kasidit-wansudon/cloudhive/internal/pkg/cache"
	"github.com/kasidit-wansudon/cloudhive/internal/pkg/logger"
	"github.com/kasidit-wansudon/cloudhive/internal/pkg/queue"
	"github.com/kasidit-wansudon/cloudhive/internal/storage"
)

// appConfig holds all configuration values extracted from environment variables.
type appConfig struct {
	Port                int
	Host                string
	Env                 string
	LogLevel            string
	LogFormat           string
	DatabaseURL         string
	RedisHost           string
	RedisPort           int
	RedisPassword       string
	RedisDB             int
	NatsURL             string
	JWTAccessSecret     string
	JWTRefreshSecret    string
	CORSOrigins         []string
	BaseDomain          string
	ShutdownTimeout     time.Duration
	StorageProvider     string
	StorageRoot         string
	StorageRegion       string
	StorageKey          string
	StorageSecret       string
	StorageProject      string
	StripeWebhookSecret string
}

// Public values: with them anybody could sign tokens, so they work only in development.
const (
	exampleAccessSecret  = "cloudhive-access-secret-change-me"
	exampleRefreshSecret = "cloudhive-refresh-secret-change-me" // #nosec G101 -- refused outside development, see check
)

func (c appConfig) check() error {
	if c.Env != "development" && (c.JWTAccessSecret == exampleAccessSecret || c.JWTRefreshSecret == exampleRefreshSecret) {
		return errors.New("JWT_ACCESS_SECRET and JWT_REFRESH_SECRET must be set when ENV is not development")
	}
	return nil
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
		JWTAccessSecret:     envStr("JWT_ACCESS_SECRET", exampleAccessSecret),
		JWTRefreshSecret:    envStr("JWT_REFRESH_SECRET", exampleRefreshSecret),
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
	if err := cfg.check(); err != nil {
		log.WithError(err).Fatal("invalid configuration")
	}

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

	// ---- Redis cache / NATS queue (optional) ----
	// The /api/v1 handlers do not depend on either; set REDIS_HOST=off or NATS_URL=off
	// to run without them (e.g. on a free host with only Postgres).
	var redisCache *cache.Cache
	if cfg.RedisHost != "off" {
		redisCache, err = cache.NewRedisClient(ctx, cache.Config{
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
	}

	var q *queue.Queue
	if cfg.NatsURL != "off" {
		q, err = queue.NewQueue(queue.Config{
			URL:  cfg.NatsURL,
			Name: "cloudhive-api",
		})
		if err != nil {
			log.WithError(err).Fatal("failed to connect to NATS")
		}
		defer q.Close()
		log.Info("NATS connection established")
	}

	// ---- JWT and MFA services ----
	jwtCfg := authjwt.DefaultConfig(cfg.JWTAccessSecret, cfg.JWTRefreshSecret)
	jwtService := authjwt.NewService(jwtCfg)
	mfaService := authmfa.NewService("CloudHive")

	// ---- HTTP API (/api/v1) ----
	// The legacy per-package handlers (internal/*/handler.go) are not mounted: they were
	// unauthenticated and their SQL does not match migrations/. See cmd/api/v1*.go.
	api := newV1API(pool, jwtService, mfaService, log,
		envStr("BILLING_PROVIDER", defaultBillingProvider(cfg.Env)) == "local")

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

	api.health = func(ctx context.Context) []healthCheck {
		checks := []healthCheck{
			probe("API Server", func() error { return nil }),
			probe("PostgreSQL", func() error { return pool.Ping(ctx) }),
		}
		if redisCache != nil {
			checks = append(checks, probe("Redis", func() error { return redisCache.HealthCheck(ctx) }))
		}
		if q != nil {
			checks = append(checks, probe("NATS", q.HealthCheck))
		}
		return checks
	}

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
		if redisCache == nil {
			// disabled
		} else if err := redisCache.HealthCheck(r.Context()); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "not_ready", "error": err.Error()})
			return
		}
		if q == nil {
			// disabled
		} else if err := q.HealthCheck(); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "not_ready", "error": err.Error()})
			return
		}
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ready"})
	})

	// WebSocket endpoint.
	mux.HandleFunc("/ws", wsHub.ServeWS)

	// Application API.
	mux.Handle("/api/v1/", http.StripPrefix("/api/v1", api.Handler()))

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

	log.Info("cleanup complete, exiting")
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

// defaultBillingProvider: in development paid plans activate locally without a charge;
// elsewhere they are refused until a real payment provider is wired in.
func defaultBillingProvider(env string) string {
	if env == "development" {
		return "local"
	}
	return "none"
}
