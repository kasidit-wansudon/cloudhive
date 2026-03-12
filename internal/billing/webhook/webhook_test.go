package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/kasidit-wansudon/cloudhive/internal/pkg/logger"
)

// ---------- mocks ----------

type mockIdempotencyStore struct {
	processed map[string]bool
}

func newMockIdempotencyStore() *mockIdempotencyStore {
	return &mockIdempotencyStore{processed: make(map[string]bool)}
}
func (m *mockIdempotencyStore) Exists(_ context.Context, eventID string) (bool, error) {
	return m.processed[eventID], nil
}
func (m *mockIdempotencyStore) Mark(_ context.Context, eventID string, _ time.Duration) error {
	m.processed[eventID] = true
	return nil
}

type mockSubscriptionHandler struct {
	createdEvents []SubscriptionEvent
	updatedEvents []SubscriptionEvent
	deletedEvents []SubscriptionEvent
}

func (m *mockSubscriptionHandler) OnSubscriptionCreated(_ context.Context, evt SubscriptionEvent) error {
	m.createdEvents = append(m.createdEvents, evt)
	return nil
}
func (m *mockSubscriptionHandler) OnSubscriptionUpdated(_ context.Context, evt SubscriptionEvent) error {
	m.updatedEvents = append(m.updatedEvents, evt)
	return nil
}
func (m *mockSubscriptionHandler) OnSubscriptionDeleted(_ context.Context, evt SubscriptionEvent) error {
	m.deletedEvents = append(m.deletedEvents, evt)
	return nil
}

type mockInvoiceHandler struct {
	paidEvents   []InvoiceEvent
	failedEvents []InvoiceEvent
}

func (m *mockInvoiceHandler) OnInvoicePaid(_ context.Context, evt InvoiceEvent) error {
	m.paidEvents = append(m.paidEvents, evt)
	return nil
}
func (m *mockInvoiceHandler) OnInvoicePaymentFailed(_ context.Context, evt InvoiceEvent) error {
	m.failedEvents = append(m.failedEvents, evt)
	return nil
}

type mockCustomerHandler struct {
	events []CustomerEvent
}

func (m *mockCustomerHandler) OnCustomerUpdated(_ context.Context, evt CustomerEvent) error {
	m.events = append(m.events, evt)
	return nil
}

type mockPaymentMethodHandler struct {
	events []PaymentMethodEvent
}

func (m *mockPaymentMethodHandler) OnPaymentMethodAttached(_ context.Context, evt PaymentMethodEvent) error {
	m.events = append(m.events, evt)
	return nil
}

func buildSignature(payload []byte, secret string, ts int64) string {
	timestamp := strconv.FormatInt(ts, 10)
	signedPayload := fmt.Sprintf("%s.%s", timestamp, string(payload))
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(signedPayload))
	sig := hex.EncodeToString(mac.Sum(nil))
	return fmt.Sprintf("t=%d,v1=%s", ts, sig)
}

func buildEvent(t *testing.T, id, eventType string, object interface{}) []byte {
	t.Helper()
	objBytes, err := json.Marshal(object)
	if err != nil {
		t.Fatalf("failed to marshal object: %v", err)
	}
	dataObj := map[string]json.RawMessage{"object": objBytes}
	dataBytes, err := json.Marshal(dataObj)
	if err != nil {
		t.Fatalf("failed to marshal data: %v", err)
	}
	evt := StripeEvent{
		ID:      id,
		Type:    eventType,
		Created: time.Now().Unix(),
		Data:    dataBytes,
	}
	b, err := json.Marshal(evt)
	if err != nil {
		t.Fatalf("failed to marshal event: %v", err)
	}
	return b
}

func newTestWebhookHandler(secret string) (*WebhookHandler, *mockIdempotencyStore, *mockSubscriptionHandler, *mockInvoiceHandler) {
	log := logger.NewLogger("error", "json")
	idem := newMockIdempotencyStore()
	subH := &mockSubscriptionHandler{}
	invH := &mockInvoiceHandler{}
	custH := &mockCustomerHandler{}
	pmH := &mockPaymentMethodHandler{}

	h := NewWebhookHandler(secret, idem, subH, invH, custH, pmH, log)
	return h, idem, subH, invH
}

// ---------- tests ----------

func TestVerifySignatureValid(t *testing.T) {
	secret := "whsec_test_secret"
	h, _, _, _ := newTestWebhookHandler(secret)

	payload := []byte(`{"id":"evt_1","type":"test"}`)
	ts := time.Now().Unix()
	header := buildSignature(payload, secret, ts)

	err := h.verifySignature(payload, header)
	if err != nil {
		t.Fatalf("expected valid signature, got error: %v", err)
	}
}

func TestVerifySignatureInvalid(t *testing.T) {
	secret := "whsec_test_secret"
	h, _, _, _ := newTestWebhookHandler(secret)

	payload := []byte(`{"id":"evt_1","type":"test"}`)
	ts := time.Now().Unix()
	header := fmt.Sprintf("t=%d,v1=invalidsignature", ts)

	err := h.verifySignature(payload, header)
	if err == nil {
		t.Fatal("expected error for invalid signature, got nil")
	}
}

func TestEventRoutingToSubscriptionHandler(t *testing.T) {
	secret := "whsec_route_test"
	h, _, subH, _ := newTestWebhookHandler(secret)
	ctx := context.Background()

	subEvt := SubscriptionEvent{
		ID:         "sub_123",
		CustomerID: "cus_abc",
		Status:     "active",
	}
	payload := buildEvent(t, "evt_sub_1", EventSubscriptionCreated, subEvt)
	ts := time.Now().Unix()
	header := buildSignature(payload, secret, ts)

	err := h.ProcessEvent(ctx, payload, header)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(subH.createdEvents) != 1 {
		t.Errorf("expected 1 created event, got %d", len(subH.createdEvents))
	}
	if subH.createdEvents[0].ID != "sub_123" {
		t.Errorf("expected subscription ID %q, got %q", "sub_123", subH.createdEvents[0].ID)
	}
}

func TestEventRoutingToInvoiceHandler(t *testing.T) {
	secret := "whsec_inv_test"
	h, _, _, invH := newTestWebhookHandler(secret)
	ctx := context.Background()

	invEvt := InvoiceEvent{
		ID:             "inv_456",
		CustomerID:     "cus_abc",
		SubscriptionID: "sub_xyz",
		Status:         "paid",
		AmountDue:      4999,
		AmountPaid:     4999,
		Currency:       "usd",
	}
	payload := buildEvent(t, "evt_inv_1", EventInvoicePaid, invEvt)
	ts := time.Now().Unix()
	header := buildSignature(payload, secret, ts)

	err := h.ProcessEvent(ctx, payload, header)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(invH.paidEvents) != 1 {
		t.Errorf("expected 1 paid invoice event, got %d", len(invH.paidEvents))
	}
}

func TestIdempotencyDuplicateEventSkipped(t *testing.T) {
	secret := "whsec_idem_test"
	h, idem, subH, _ := newTestWebhookHandler(secret)
	ctx := context.Background()

	subEvt := SubscriptionEvent{ID: "sub_dup", CustomerID: "cus_1", Status: "active"}
	payload := buildEvent(t, "evt_dup_1", EventSubscriptionCreated, subEvt)
	ts := time.Now().Unix()
	header := buildSignature(payload, secret, ts)

	// Process first time
	err := h.ProcessEvent(ctx, payload, header)
	if err != nil {
		t.Fatalf("unexpected error on first process: %v", err)
	}
	if !idem.processed["evt_dup_1"] {
		t.Fatal("expected event to be marked as processed")
	}

	// Process second time - should be skipped
	err = h.ProcessEvent(ctx, payload, header)
	if err != nil {
		t.Fatalf("unexpected error on duplicate process: %v", err)
	}
	if len(subH.createdEvents) != 1 {
		t.Errorf("expected only 1 created event (duplicate skipped), got %d", len(subH.createdEvents))
	}
}

func TestUnknownEventTypeHandledGracefully(t *testing.T) {
	secret := "whsec_unknown_test"
	h, _, _, _ := newTestWebhookHandler(secret)
	ctx := context.Background()

	payload := buildEvent(t, "evt_unknown_1", "some.unknown.event", map[string]string{"id": "obj_1"})
	ts := time.Now().Unix()
	header := buildSignature(payload, secret, ts)

	err := h.ProcessEvent(ctx, payload, header)
	if err != nil {
		t.Fatalf("expected unknown event to be handled gracefully, got error: %v", err)
	}
}

func TestVerifySignatureTimestampTooOld(t *testing.T) {
	secret := "whsec_old_test"
	h, _, _, _ := newTestWebhookHandler(secret)

	payload := []byte(`{"id":"evt_old","type":"test"}`)
	// Timestamp 600 seconds ago (beyond 300s tolerance)
	ts := time.Now().Unix() - 600
	header := buildSignature(payload, secret, ts)

	err := h.verifySignature(payload, header)
	if err == nil {
		t.Fatal("expected error for expired timestamp, got nil")
	}
}

func TestVerifySignatureMalformedHeader(t *testing.T) {
	secret := "whsec_malformed"
	h, _, _, _ := newTestWebhookHandler(secret)

	payload := []byte(`{"id":"evt_1"}`)
	err := h.verifySignature(payload, "garbage_header")
	if err == nil {
		t.Fatal("expected error for malformed header, got nil")
	}
}

func TestEventConstants(t *testing.T) {
	expected := map[string]string{
		EventSubscriptionCreated:   "customer.subscription.created",
		EventSubscriptionUpdated:   "customer.subscription.updated",
		EventSubscriptionDeleted:   "customer.subscription.deleted",
		EventInvoicePaid:           "invoice.paid",
		EventInvoicePaymentFailed:  "invoice.payment_failed",
		EventCustomerUpdated:       "customer.updated",
		EventPaymentMethodAttached: "payment_method.attached",
	}
	for got, want := range expected {
		if got != want {
			t.Errorf("expected constant %q, got %q", want, got)
		}
	}
}
