// Package webhook implements Stripe webhook event processing for CloudHive.
// It verifies signatures, enforces idempotency via Redis, and routes events
// to domain-specific handlers for subscriptions, invoices, payments, and
// customer updates.
package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/kasidit-wansudon/cloudhive/internal/pkg/errors"
	"github.com/kasidit-wansudon/cloudhive/internal/pkg/logger"
)

// Supported Stripe event types.
const (
	EventSubscriptionCreated  = "customer.subscription.created"
	EventSubscriptionUpdated  = "customer.subscription.updated"
	EventSubscriptionDeleted  = "customer.subscription.deleted"
	EventInvoicePaid          = "invoice.paid"
	EventInvoicePaymentFailed = "invoice.payment_failed"
	EventCustomerUpdated      = "customer.updated"
	EventPaymentMethodAttached = "payment_method.attached"
)

// toleranceSeconds is the maximum age (in seconds) of a webhook timestamp
// before it is rejected. Stripe recommends 300.
const toleranceSeconds = 300

// StripeEvent represents the top-level structure of a Stripe webhook payload.
type StripeEvent struct {
	ID      string          `json:"id"`
	Type    string          `json:"type"`
	Created int64           `json:"created"`
	Data    json.RawMessage `json:"data"`
}

// EventObject is the `data.object` wrapper.
type EventObject struct {
	Object json.RawMessage `json:"object"`
}

// SubscriptionEvent carries fields relevant to subscription lifecycle events.
type SubscriptionEvent struct {
	ID                 string `json:"id"`
	CustomerID         string `json:"customer"`
	Status             string `json:"status"`
	CurrentPeriodStart int64  `json:"current_period_start"`
	CurrentPeriodEnd   int64  `json:"current_period_end"`
	CancelAtPeriodEnd  bool   `json:"cancel_at_period_end"`
	TrialEnd           *int64 `json:"trial_end,omitempty"`
}

// InvoiceEvent carries fields relevant to invoice events.
type InvoiceEvent struct {
	ID             string `json:"id"`
	CustomerID     string `json:"customer"`
	SubscriptionID string `json:"subscription"`
	Status         string `json:"status"`
	AmountDue      int64  `json:"amount_due"`
	AmountPaid     int64  `json:"amount_paid"`
	Currency       string `json:"currency"`
}

// CustomerEvent carries fields for customer.updated events.
type CustomerEvent struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

// PaymentMethodEvent carries fields for payment_method.attached events.
type PaymentMethodEvent struct {
	ID       string `json:"id"`
	Customer string `json:"customer"`
	Type     string `json:"type"`
}

// IdempotencyStore checks and records processed event IDs to prevent
// duplicate processing. Typically backed by Redis with a TTL.
type IdempotencyStore interface {
	// Exists returns true if the event ID has already been processed.
	Exists(ctx context.Context, eventID string) (bool, error)
	// Mark records the event ID with a TTL so it expires eventually.
	Mark(ctx context.Context, eventID string, ttl time.Duration) error
}

// SubscriptionHandler processes subscription lifecycle events.
type SubscriptionHandler interface {
	OnSubscriptionCreated(ctx context.Context, evt SubscriptionEvent) error
	OnSubscriptionUpdated(ctx context.Context, evt SubscriptionEvent) error
	OnSubscriptionDeleted(ctx context.Context, evt SubscriptionEvent) error
}

// InvoiceHandler processes invoice events.
type InvoiceHandler interface {
	OnInvoicePaid(ctx context.Context, evt InvoiceEvent) error
	OnInvoicePaymentFailed(ctx context.Context, evt InvoiceEvent) error
}

// CustomerHandler processes customer update events.
type CustomerHandler interface {
	OnCustomerUpdated(ctx context.Context, evt CustomerEvent) error
}

// PaymentMethodHandler processes payment method events.
type PaymentMethodHandler interface {
	OnPaymentMethodAttached(ctx context.Context, evt PaymentMethodEvent) error
}

// WebhookHandler is the top-level entry point for incoming Stripe webhooks.
type WebhookHandler struct {
	webhookSecret      string
	idempotency        IdempotencyStore
	subscriptionHandler SubscriptionHandler
	invoiceHandler     InvoiceHandler
	customerHandler    CustomerHandler
	paymentHandler     PaymentMethodHandler
	log                *logger.Logger
	idempotencyTTL     time.Duration
}

// NewWebhookHandler creates a handler wired with the webhook signing secret
// and all domain-specific sub-handlers.
func NewWebhookHandler(
	webhookSecret string,
	idempotency IdempotencyStore,
	subHandler SubscriptionHandler,
	invHandler InvoiceHandler,
	custHandler CustomerHandler,
	pmHandler PaymentMethodHandler,
	log *logger.Logger,
) *WebhookHandler {
	return &WebhookHandler{
		webhookSecret:       webhookSecret,
		idempotency:         idempotency,
		subscriptionHandler: subHandler,
		invoiceHandler:      invHandler,
		customerHandler:     custHandler,
		paymentHandler:      pmHandler,
		log:                 log.WithField("component", "webhook"),
		idempotencyTTL:      24 * time.Hour,
	}
}

// ProcessEvent is the main entry point. It verifies the signature, checks
// idempotency, parses the event, and routes to the correct handler.
func (h *WebhookHandler) ProcessEvent(ctx context.Context, payload []byte, signatureHeader string) error {
	// 1. Verify signature.
	if err := h.verifySignature(payload, signatureHeader); err != nil {
		h.log.WithError(err).Warn("webhook signature verification failed")
		return errors.Unauthorized("invalid webhook signature")
	}

	// 2. Parse event envelope.
	var event StripeEvent
	if err := json.Unmarshal(payload, &event); err != nil {
		return errors.Wrap(errors.CodeBadRequest, "malformed event payload", err)
	}

	// 3. Idempotency check.
	already, err := h.idempotency.Exists(ctx, event.ID)
	if err != nil {
		h.log.WithError(err).Error("idempotency store lookup failed")
		// Proceed anyway to avoid dropping events.
	}
	if already {
		h.log.WithField("event_id", event.ID).Info("duplicate event skipped")
		return nil
	}

	// 4. Unwrap data.object.
	var dataObj EventObject
	if err := json.Unmarshal(event.Data, &dataObj); err != nil {
		return errors.Wrap(errors.CodeBadRequest, "malformed event data", err)
	}

	// 5. Route to handler.
	if err := h.route(ctx, event.Type, dataObj.Object); err != nil {
		h.log.WithError(err).WithField("event_type", event.Type).Error("event handler failed")
		return err
	}

	// 6. Mark as processed.
	if err := h.idempotency.Mark(ctx, event.ID, h.idempotencyTTL); err != nil {
		h.log.WithError(err).Error("failed to mark event as processed")
	}

	h.log.WithField("event_id", event.ID).WithField("event_type", event.Type).Info("webhook event processed")
	return nil
}

// route dispatches the raw object JSON to the appropriate typed handler.
func (h *WebhookHandler) route(ctx context.Context, eventType string, objectJSON json.RawMessage) error {
	switch eventType {
	case EventSubscriptionCreated:
		var evt SubscriptionEvent
		if err := json.Unmarshal(objectJSON, &evt); err != nil {
			return errors.Wrap(errors.CodeBadRequest, "invalid subscription payload", err)
		}
		return h.subscriptionHandler.OnSubscriptionCreated(ctx, evt)

	case EventSubscriptionUpdated:
		var evt SubscriptionEvent
		if err := json.Unmarshal(objectJSON, &evt); err != nil {
			return errors.Wrap(errors.CodeBadRequest, "invalid subscription payload", err)
		}
		return h.subscriptionHandler.OnSubscriptionUpdated(ctx, evt)

	case EventSubscriptionDeleted:
		var evt SubscriptionEvent
		if err := json.Unmarshal(objectJSON, &evt); err != nil {
			return errors.Wrap(errors.CodeBadRequest, "invalid subscription payload", err)
		}
		return h.subscriptionHandler.OnSubscriptionDeleted(ctx, evt)

	case EventInvoicePaid:
		var evt InvoiceEvent
		if err := json.Unmarshal(objectJSON, &evt); err != nil {
			return errors.Wrap(errors.CodeBadRequest, "invalid invoice payload", err)
		}
		return h.invoiceHandler.OnInvoicePaid(ctx, evt)

	case EventInvoicePaymentFailed:
		var evt InvoiceEvent
		if err := json.Unmarshal(objectJSON, &evt); err != nil {
			return errors.Wrap(errors.CodeBadRequest, "invalid invoice payload", err)
		}
		return h.invoiceHandler.OnInvoicePaymentFailed(ctx, evt)

	case EventCustomerUpdated:
		var evt CustomerEvent
		if err := json.Unmarshal(objectJSON, &evt); err != nil {
			return errors.Wrap(errors.CodeBadRequest, "invalid customer payload", err)
		}
		return h.customerHandler.OnCustomerUpdated(ctx, evt)

	case EventPaymentMethodAttached:
		var evt PaymentMethodEvent
		if err := json.Unmarshal(objectJSON, &evt); err != nil {
			return errors.Wrap(errors.CodeBadRequest, "invalid payment method payload", err)
		}
		return h.paymentHandler.OnPaymentMethodAttached(ctx, evt)

	default:
		h.log.WithField("event_type", eventType).Debug("unhandled event type")
		return nil
	}
}

// verifySignature validates the Stripe-Signature header against the payload.
// The header format is: t=<timestamp>,v1=<signature>[,v1=<signature>...]
func (h *WebhookHandler) verifySignature(payload []byte, header string) error {
	if h.webhookSecret == "" {
		return fmt.Errorf("webhook secret not configured")
	}

	parts := strings.Split(header, ",")
	var timestamp string
	var signatures []string

	for _, part := range parts {
		kv := strings.SplitN(part, "=", 2)
		if len(kv) != 2 {
			continue
		}
		key := strings.TrimSpace(kv[0])
		val := strings.TrimSpace(kv[1])
		switch key {
		case "t":
			timestamp = val
		case "v1":
			signatures = append(signatures, val)
		}
	}

	if timestamp == "" || len(signatures) == 0 {
		return fmt.Errorf("malformed Stripe-Signature header")
	}

	// Verify timestamp is within tolerance.
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid timestamp in signature: %w", err)
	}
	age := time.Now().Unix() - ts
	if age < 0 {
		age = -age
	}
	if age > toleranceSeconds {
		return fmt.Errorf("webhook timestamp too old (%d seconds)", age)
	}

	// Compute expected signature: HMAC-SHA256 of "timestamp.payload".
	signedPayload := fmt.Sprintf("%s.%s", timestamp, string(payload))
	mac := hmac.New(sha256.New, []byte(h.webhookSecret))
	mac.Write([]byte(signedPayload))
	expected := hex.EncodeToString(mac.Sum(nil))

	for _, sig := range signatures {
		if hmac.Equal([]byte(sig), []byte(expected)) {
			return nil
		}
	}

	return fmt.Errorf("no matching v1 signature found")
}
