package webhook

import (
	"testing"
	"time"
)

func TestSignProducesHexDigest(t *testing.T) {
	payload := []byte(`{"event":"test"}`)
	sig := Sign(payload, "secret123")
	if sig == "" {
		t.Fatal("expected non-empty signature")
	}
	// HMAC-SHA256 hex is always 64 chars
	if len(sig) != 64 {
		t.Errorf("expected 64-char hex signature, got %d chars", len(sig))
	}
}

func TestSignDeterministic(t *testing.T) {
	payload := []byte(`{"event":"test"}`)
	sig1 := Sign(payload, "secret123")
	sig2 := Sign(payload, "secret123")
	if sig1 != sig2 {
		t.Error("expected same payload+secret to produce same signature")
	}
}

func TestSignDifferentSecretsProduceDifferentSignatures(t *testing.T) {
	payload := []byte(`{"event":"test"}`)
	sig1 := Sign(payload, "secret_a")
	sig2 := Sign(payload, "secret_b")
	if sig1 == sig2 {
		t.Error("expected different secrets to produce different signatures")
	}
}

func TestVerifySignatureValid(t *testing.T) {
	payload := []byte(`{"data":"hello"}`)
	secret := "my_secret"
	sig := Sign(payload, secret)

	if !VerifySignature(payload, sig, secret) {
		t.Error("expected valid signature to verify")
	}
}

func TestVerifySignatureInvalid(t *testing.T) {
	payload := []byte(`{"data":"hello"}`)
	if VerifySignature(payload, "invalidsignature", "secret") {
		t.Error("expected invalid signature to fail verification")
	}
}

func TestRegisterWebhook(t *testing.T) {
	svc := NewWebhookService()
	wh, err := svc.Register("tenant_1", "https://example.com/hook", "secret", []string{"user.created"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if wh.TenantID != "tenant_1" {
		t.Errorf("expected tenant_id %q, got %q", "tenant_1", wh.TenantID)
	}
	if !wh.Active {
		t.Error("expected webhook to be active")
	}
	if wh.ID == "" {
		t.Error("expected webhook to have an ID")
	}
}

func TestRegisterWebhookMissingFields(t *testing.T) {
	svc := NewWebhookService()

	tests := []struct {
		name     string
		tenant   string
		url      string
		secret   string
		events   []string
	}{
		{"missing tenant", "", "https://example.com", "secret", []string{"event"}},
		{"missing url", "t1", "", "secret", []string{"event"}},
		{"missing secret", "t1", "https://example.com", "", []string{"event"}},
		{"missing events", "t1", "https://example.com", "secret", []string{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := svc.Register(tt.tenant, tt.url, tt.secret, tt.events)
			if err == nil {
				t.Errorf("expected error for %s, got nil", tt.name)
			}
		})
	}
}

func TestUnregisterWebhook(t *testing.T) {
	svc := NewWebhookService()
	wh, _ := svc.Register("t1", "https://example.com/hook", "secret", []string{"*"})

	err := svc.Unregister(wh.ID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	list := svc.List("t1")
	if len(list) != 0 {
		t.Errorf("expected 0 active webhooks after unregister, got %d", len(list))
	}
}

func TestUnregisterNotFound(t *testing.T) {
	svc := NewWebhookService()
	err := svc.Unregister("nonexistent")
	if err == nil {
		t.Fatal("expected error for unregistering nonexistent webhook, got nil")
	}
}

func mustRegister(t *testing.T, svc *WebhookService, tenantID, url, secret string, events []string) {
	t.Helper()
	if _, err := svc.Register(tenantID, url, secret, events); err != nil {
		t.Fatalf("register %s: %v", url, err)
	}
}

func TestListWebhooksFiltersByTenant(t *testing.T) {
	svc := NewWebhookService()
	mustRegister(t, svc, "t1", "https://a.com/hook", "s1", []string{"*"})
	mustRegister(t, svc, "t1", "https://b.com/hook", "s2", []string{"*"})
	mustRegister(t, svc, "t2", "https://c.com/hook", "s3", []string{"*"})

	t1List := svc.List("t1")
	if len(t1List) != 2 {
		t.Errorf("expected 2 webhooks for t1, got %d", len(t1List))
	}

	t2List := svc.List("t2")
	if len(t2List) != 1 {
		t.Errorf("expected 1 webhook for t2, got %d", len(t2List))
	}
}

func TestSubscribesToWildcard(t *testing.T) {
	wh := &Webhook{Events: []string{"*"}}
	if !wh.subscribesTo("user.created") {
		t.Error("expected wildcard subscription to match any event")
	}
	if !wh.subscribesTo("invoice.paid") {
		t.Error("expected wildcard subscription to match any event")
	}
}

func TestSubscribesToSpecificEvent(t *testing.T) {
	wh := &Webhook{Events: []string{"user.created", "user.deleted"}}
	if !wh.subscribesTo("user.created") {
		t.Error("expected matching event to return true")
	}
	if wh.subscribesTo("invoice.paid") {
		t.Error("expected non-matching event to return false")
	}
}

func TestDeliveryStatusConstants(t *testing.T) {
	statuses := map[DeliveryStatus]string{
		StatusPending:   "pending",
		StatusDelivered: "delivered",
		StatusFailed:    "failed",
		StatusRetrying:  "retrying",
	}
	for status, expected := range statuses {
		if string(status) != expected {
			t.Errorf("expected status %q, got %q", expected, status)
		}
	}
}

func TestGetDeliveryNotFound(t *testing.T) {
	svc := NewWebhookService()
	_, ok := svc.GetDelivery("nonexistent")
	if ok {
		t.Error("expected GetDelivery to return false for nonexistent delivery")
	}
}

func TestWebhookTimestamps(t *testing.T) {
	svc := NewWebhookService()
	before := time.Now().UTC().Add(-1 * time.Second)
	wh, _ := svc.Register("t1", "https://example.com/hook", "secret", []string{"*"})
	after := time.Now().UTC().Add(1 * time.Second)

	if wh.CreatedAt.Before(before) || wh.CreatedAt.After(after) {
		t.Error("expected CreatedAt to be roughly now")
	}
	if wh.UpdatedAt.Before(before) || wh.UpdatedAt.After(after) {
		t.Error("expected UpdatedAt to be roughly now")
	}
}
