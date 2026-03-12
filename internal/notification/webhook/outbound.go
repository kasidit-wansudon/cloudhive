// Package webhook implements outbound webhook delivery for CloudHive with
// HMAC-SHA256 payload signing, exponential-backoff retries, and delivery
// tracking.
package webhook

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"sync"
	"time"
)

// DeliveryStatus represents the outcome of a webhook delivery attempt.
type DeliveryStatus string

const (
	StatusPending   DeliveryStatus = "pending"
	StatusDelivered DeliveryStatus = "delivered"
	StatusFailed    DeliveryStatus = "failed"
	StatusRetrying  DeliveryStatus = "retrying"
)

const (
	maxAttempts       = 5
	baseRetryInterval = 5 * time.Second
	deliveryTimeout   = 15 * time.Second
	signatureHeader   = "X-CloudHive-Signature"
	eventHeader       = "X-CloudHive-Event"
	deliveryIDHeader  = "X-CloudHive-Delivery"
	timestampHeader   = "X-CloudHive-Timestamp"
)

// Webhook is a registered webhook endpoint for a tenant.
type Webhook struct {
	ID        string    `json:"id"`
	TenantID  string    `json:"tenant_id"`
	URL       string    `json:"url"`
	Secret    string    `json:"-"`
	Events    []string  `json:"events"`
	Active    bool      `json:"active"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// subscribesTo reports whether the webhook is interested in the given event.
func (w *Webhook) subscribesTo(event string) bool {
	for _, e := range w.Events {
		if e == "*" || e == event {
			return true
		}
	}
	return false
}

// WebhookDelivery tracks a single delivery attempt (or series of attempts)
// for an event payload to a registered webhook.
type WebhookDelivery struct {
	ID         string         `json:"id"`
	WebhookID  string         `json:"webhook_id"`
	Event      string         `json:"event"`
	Payload    json.RawMessage `json:"payload"`
	Response   string         `json:"response,omitempty"`
	StatusCode int            `json:"status_code,omitempty"`
	Attempts   int            `json:"attempts"`
	NextRetry  time.Time      `json:"next_retry,omitempty"`
	Status     DeliveryStatus `json:"status"`
	CreatedAt  time.Time      `json:"created_at"`
	UpdatedAt  time.Time      `json:"updated_at"`
}

// WebhookService manages webhook registrations and delivers events to them.
type WebhookService struct {
	mu         sync.RWMutex
	webhooks   map[string]*Webhook          // id -> webhook
	byTenant   map[string][]*Webhook        // tenantID -> webhooks
	deliveries map[string]*WebhookDelivery  // deliveryID -> delivery
	counter    int
	httpClient *http.Client
}

// NewWebhookService creates a WebhookService with sensible defaults.
func NewWebhookService() *WebhookService {
	return &WebhookService{
		webhooks:   make(map[string]*Webhook),
		byTenant:   make(map[string][]*Webhook),
		deliveries: make(map[string]*WebhookDelivery),
		httpClient: &http.Client{Timeout: deliveryTimeout},
	}
}

func (ws *WebhookService) nextID(prefix string) string {
	ws.counter++
	return fmt.Sprintf("%s_%d", prefix, ws.counter)
}

// ---------- Registration ----------

// Register creates a new webhook endpoint for a tenant.
func (ws *WebhookService) Register(tenantID, url, secret string, events []string) (*Webhook, error) {
	if tenantID == "" || url == "" || secret == "" {
		return nil, fmt.Errorf("webhook: tenantID, url, and secret are required")
	}
	if len(events) == 0 {
		return nil, fmt.Errorf("webhook: at least one event subscription is required")
	}

	ws.mu.Lock()
	defer ws.mu.Unlock()

	now := time.Now().UTC()
	wh := &Webhook{
		ID:        ws.nextID("wh"),
		TenantID:  tenantID,
		URL:       url,
		Secret:    secret,
		Events:    events,
		Active:    true,
		CreatedAt: now,
		UpdatedAt: now,
	}

	ws.webhooks[wh.ID] = wh
	ws.byTenant[tenantID] = append(ws.byTenant[tenantID], wh)
	return wh, nil
}

// Unregister deactivates a webhook by ID.
func (ws *WebhookService) Unregister(id string) error {
	ws.mu.Lock()
	defer ws.mu.Unlock()

	wh, ok := ws.webhooks[id]
	if !ok {
		return fmt.Errorf("webhook: %q not found", id)
	}
	wh.Active = false
	wh.UpdatedAt = time.Now().UTC()
	return nil
}

// List returns all active webhooks for a tenant.
func (ws *WebhookService) List(tenantID string) []*Webhook {
	ws.mu.RLock()
	defer ws.mu.RUnlock()

	var result []*Webhook
	for _, wh := range ws.byTenant[tenantID] {
		if wh.Active {
			result = append(result, wh)
		}
	}
	return result
}

// ---------- Delivery ----------

// Deliver fans out an event to every active webhook that subscribes to it.
// Each delivery is tracked independently with its own retry state.
func (ws *WebhookService) Deliver(tenantID, event string, payload interface{}) ([]*WebhookDelivery, error) {
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("webhook: marshal payload: %w", err)
	}

	ws.mu.RLock()
	hooks := ws.byTenant[tenantID]
	ws.mu.RUnlock()

	var deliveries []*WebhookDelivery
	for _, wh := range hooks {
		if !wh.Active || !wh.subscribesTo(event) {
			continue
		}
		d := ws.createDelivery(wh.ID, event, payloadBytes)
		deliveries = append(deliveries, d)
		go ws.attemptDelivery(d, wh)
	}
	return deliveries, nil
}

func (ws *WebhookService) createDelivery(webhookID, event string, payload json.RawMessage) *WebhookDelivery {
	ws.mu.Lock()
	defer ws.mu.Unlock()

	now := time.Now().UTC()
	d := &WebhookDelivery{
		ID:        ws.nextID("dlv"),
		WebhookID: webhookID,
		Event:     event,
		Payload:   payload,
		Status:    StatusPending,
		CreatedAt: now,
		UpdatedAt: now,
	}
	ws.deliveries[d.ID] = d
	return d
}

// attemptDelivery tries to POST the payload to the webhook URL. On failure
// it schedules the delivery for retry using exponential backoff.
func (ws *WebhookService) attemptDelivery(d *WebhookDelivery, wh *Webhook) {
	timestamp := time.Now().UTC().Format(time.RFC3339)
	signature := Sign(d.Payload, wh.Secret)

	req, err := http.NewRequest(http.MethodPost, wh.URL, bytes.NewReader(d.Payload))
	if err != nil {
		ws.markFailed(d, fmt.Sprintf("build request: %v", err))
		return
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(signatureHeader, signature)
	req.Header.Set(eventHeader, d.Event)
	req.Header.Set(deliveryIDHeader, d.ID)
	req.Header.Set(timestampHeader, timestamp)

	resp, err := ws.httpClient.Do(req)
	ws.mu.Lock()
	d.Attempts++
	d.UpdatedAt = time.Now().UTC()
	ws.mu.Unlock()

	if err != nil {
		ws.handleFailure(d, wh, fmt.Sprintf("http error: %v", err))
		return
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))

	ws.mu.Lock()
	d.StatusCode = resp.StatusCode
	d.Response = string(body)
	ws.mu.Unlock()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		ws.mu.Lock()
		d.Status = StatusDelivered
		d.UpdatedAt = time.Now().UTC()
		ws.mu.Unlock()
		return
	}

	ws.handleFailure(d, wh, fmt.Sprintf("http %d: %s", resp.StatusCode, string(body)))
}

// handleFailure marks the delivery for retry or as permanently failed.
func (ws *WebhookService) handleFailure(d *WebhookDelivery, wh *Webhook, reason string) {
	ws.mu.Lock()
	defer ws.mu.Unlock()

	d.Response = reason
	d.UpdatedAt = time.Now().UTC()

	if d.Attempts >= maxAttempts {
		d.Status = StatusFailed
		return
	}

	// Exponential backoff: 5s, 20s, 45s, 80s ...
	backoff := time.Duration(math.Pow(float64(d.Attempts), 2)) * baseRetryInterval
	d.NextRetry = time.Now().UTC().Add(backoff)
	d.Status = StatusRetrying
}

func (ws *WebhookService) markFailed(d *WebhookDelivery, reason string) {
	ws.mu.Lock()
	defer ws.mu.Unlock()
	d.Status = StatusFailed
	d.Response = reason
	d.UpdatedAt = time.Now().UTC()
}

// RetryFailed scans all deliveries in retrying state and re-attempts those
// whose NextRetry time has passed. This should be called periodically by
// a background worker.
func (ws *WebhookService) RetryFailed() int {
	ws.mu.RLock()
	var pending []*WebhookDelivery
	for _, d := range ws.deliveries {
		if d.Status == StatusRetrying && time.Now().UTC().After(d.NextRetry) {
			pending = append(pending, d)
		}
	}
	ws.mu.RUnlock()

	for _, d := range pending {
		ws.mu.RLock()
		wh, ok := ws.webhooks[d.WebhookID]
		ws.mu.RUnlock()
		if !ok || !wh.Active {
			ws.markFailed(d, "webhook no longer active")
			continue
		}
		go ws.attemptDelivery(d, wh)
	}
	return len(pending)
}

// GetDelivery returns a delivery by its ID.
func (ws *WebhookService) GetDelivery(id string) (*WebhookDelivery, bool) {
	ws.mu.RLock()
	defer ws.mu.RUnlock()
	d, ok := ws.deliveries[id]
	return d, ok
}

// ---------- HMAC Signing ----------

// Sign produces an HMAC-SHA256 hex digest of the payload using the given
// secret. The same function can be used by receivers to verify authenticity.
func Sign(payload []byte, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payload)
	return hex.EncodeToString(mac.Sum(nil))
}

// VerifySignature compares a received signature against the expected HMAC of
// the payload. It uses constant-time comparison to prevent timing attacks.
func VerifySignature(payload []byte, signature, secret string) bool {
	expected := Sign(payload, secret)
	return hmac.Equal([]byte(expected), []byte(signature))
}
