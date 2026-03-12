// Command worker runs the CloudHive background job processor. It connects to
// NATS for job queue consumption, registers handlers for each job type, and
// processes jobs via load-balanced queue subscriptions. A lightweight HTTP
// health endpoint is exposed for orchestrator probes.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/kasidit-wansudon/cloudhive/internal/pkg/queue"
)

// workerConfig holds all configuration values for the worker process.
type workerConfig struct {
	NatsURL     string
	Concurrency int
	HealthAddr  string
}

func loadConfig() workerConfig {
	return workerConfig{
		NatsURL:     envStr("NATS_URL", "nats://localhost:4222"),
		Concurrency: envInt("WORKER_CONCURRENCY", 10),
		HealthAddr:  envStr("WORKER_HEALTH_ADDR", ":8081"),
	}
}

func main() {
	cfg := loadConfig()

	logf("starting CloudHive worker (concurrency=%d)", cfg.Concurrency)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// ---- NATS queue ----
	q, err := queue.NewQueue(queue.Config{
		URL:  cfg.NatsURL,
		Name: "cloudhive-worker",
	},
		queue.WithErrorHandler(func(subject string, job *queue.Job, err error) {
			id := "<nil>"
			if job != nil {
				id = job.ID
			}
			logf("job error on %s (id=%s): %v", subject, id, err)
		}),
		queue.WithDeadLetterHandler(func(subject string, job *queue.Job) {
			logf("dead-letter on %s (id=%s, attempts=%d)", subject, job.ID, job.Attempts)
		}),
	)
	if err != nil {
		fatalf("connect to NATS: %v", err)
	}
	defer q.Close()
	logf("NATS connection established")

	// ---- Register job handlers via queue group subscriptions ----
	// Using SubscribeQueue for load-balanced consumption across worker instances.
	handlers := map[string]queue.Handler{
		"email.send":        emailSendHandler,
		"webhook.deliver":   webhookDeliveryHandler,
		"usage.report":      usageReportHandler,
		"invoice.generate":  invoiceGenerateHandler,
		"audit.flush":       auditFlushHandler,
	}

	for subject, handler := range handlers {
		if err := q.SubscribeQueue(subject, "workers", handler); err != nil {
			fatalf("subscribe to %s: %v", subject, err)
		}
		logf("subscribed to %s", subject)
	}

	logf("all handlers registered, worker ready")

	// ---- Health check HTTP server ----
	healthMux := http.NewServeMux()
	healthMux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		if err := q.HealthCheck(); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"status": "unhealthy",
				"error":  err.Error(),
			})
			return
		}

		stats := q.GetStats()
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"status":    "ok",
			"service":   "worker",
			"in_msgs":   stats.InMsgs,
			"out_msgs":  stats.OutMsgs,
		})
	})

	healthSrv := &http.Server{
		Addr:              cfg.HealthAddr,
		Handler:           healthMux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
	}

	go func() {
		logf("health check listening on %s", cfg.HealthAddr)
		if err := healthSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logf("health server error: %v", err)
		}
	}()

	// ---- Graceful shutdown ----
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	sig := <-sigCh
	logf("received signal %s, shutting down", sig)
	cancel()

	// Drain NATS subscriptions (allows in-flight jobs to finish).
	logf("draining NATS subscriptions")
	if err := q.Close(); err != nil {
		logf("queue close error: %v", err)
	}

	// Shutdown health server.
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	_ = healthSrv.Shutdown(shutdownCtx)

	logf("worker shutdown complete")
	_ = ctx // suppress unused warning after cancel
}

// ==================== Job Handlers ====================

func emailSendHandler(_ context.Context, job *queue.Job) error {
	var payload struct {
		To      string `json:"to"`
		Subject string `json:"subject"`
		Body    string `json:"body"`
	}
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return fmt.Errorf("invalid email payload: %w", err)
	}
	if payload.To == "" || payload.Subject == "" {
		return fmt.Errorf("missing required email fields (to=%q, subject=%q)", payload.To, payload.Subject)
	}

	// In production, call an SMTP service or SendGrid/SES API.
	logf("job %s: sent email to %s (subject=%q)", job.ID, payload.To, payload.Subject)
	return nil
}

func webhookDeliveryHandler(_ context.Context, job *queue.Job) error {
	var payload struct {
		URL     string            `json:"url"`
		Body    json.RawMessage   `json:"body"`
		Headers map[string]string `json:"headers"`
	}
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return fmt.Errorf("invalid webhook payload: %w", err)
	}
	if payload.URL == "" {
		return fmt.Errorf("webhook delivery missing URL")
	}

	// In production, make an HTTP POST to payload.URL with the body and headers.
	logf("job %s: delivered webhook to %s", job.ID, payload.URL)
	return nil
}

func usageReportHandler(_ context.Context, job *queue.Job) error {
	var payload struct {
		TenantID string `json:"tenant_id"`
		Period   string `json:"period"`
	}
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return fmt.Errorf("invalid usage report payload: %w", err)
	}
	if payload.TenantID == "" {
		return fmt.Errorf("usage report missing tenant_id")
	}

	// In production, aggregate usage data and store or email the report.
	logf("job %s: generated usage report for tenant %s (period=%s)", job.ID, payload.TenantID, payload.Period)
	return nil
}

func invoiceGenerateHandler(_ context.Context, job *queue.Job) error {
	var payload struct {
		TenantID       string `json:"tenant_id"`
		SubscriptionID string `json:"subscription_id"`
		PeriodStart    string `json:"period_start"`
		PeriodEnd      string `json:"period_end"`
	}
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return fmt.Errorf("invalid invoice payload: %w", err)
	}
	if payload.TenantID == "" || payload.SubscriptionID == "" {
		return fmt.Errorf("invoice generation missing tenant_id or subscription_id")
	}

	// In production, generate an invoice PDF, store it, and update billing records.
	logf("job %s: generated invoice for tenant %s (subscription=%s, period=%s..%s)",
		job.ID, payload.TenantID, payload.SubscriptionID, payload.PeriodStart, payload.PeriodEnd)
	return nil
}

func auditFlushHandler(_ context.Context, job *queue.Job) error {
	// In production, trigger a flush of the audit buffer to the database.
	logf("job %s: flushed audit log buffer", job.ID)
	return nil
}

// ==================== Helpers ====================

func logf(format string, args ...interface{}) {
	fmt.Printf("[worker] %s %s\n", time.Now().Format(time.RFC3339), fmt.Sprintf(format, args...))
}

func fatalf(format string, args ...interface{}) {
	fmt.Fprintf(os.Stderr, "[worker] error: "+format+"\n", args...)
	os.Exit(1)
}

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
