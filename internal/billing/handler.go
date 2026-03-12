// Package billing provides the HTTP transport layer for CloudHive's billing
// engine. It exposes RESTful endpoints for plan enumeration, subscription
// management, usage queries, invoice retrieval, payment method attachment,
// and Stripe webhook ingestion.
package billing

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kasidit-wansudon/cloudhive/internal/billing/invoice"
	"github.com/kasidit-wansudon/cloudhive/internal/billing/subscription"
	"github.com/kasidit-wansudon/cloudhive/internal/billing/usage"
	"github.com/kasidit-wansudon/cloudhive/internal/billing/webhook"
	"github.com/kasidit-wansudon/cloudhive/internal/pkg/errors"
	"github.com/kasidit-wansudon/cloudhive/internal/pkg/logger"
)

// maxWebhookBody limits the size of incoming webhook payloads (64 KB).
const maxWebhookBody = 65536

// BillingHandler groups all billing-related HTTP handlers.
type BillingHandler struct {
	subscriptions *subscription.SubscriptionService
	usage         *usage.UsageService
	invoices      *invoice.InvoiceService
	webhooks      *webhook.WebhookHandler
	log           *logger.Logger
}

// NewBillingHandler constructs a BillingHandler from the domain services.
func NewBillingHandler(
	subs *subscription.SubscriptionService,
	usg *usage.UsageService,
	inv *invoice.InvoiceService,
	wh *webhook.WebhookHandler,
	log *logger.Logger,
) *BillingHandler {
	return &BillingHandler{
		subscriptions: subs,
		usage:         usg,
		invoices:      inv,
		webhooks:      wh,
		log:           log.WithField("component", "billing_handler"),
	}
}

// RegisterRoutes attaches all billing routes to the given mux.
func (h *BillingHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /billing/plans", h.ListPlans)
	mux.HandleFunc("GET /billing/subscription", h.GetSubscription)
	mux.HandleFunc("POST /billing/subscribe", h.CreateSubscription)
	mux.HandleFunc("PUT /billing/subscription", h.UpdateSubscription)
	mux.HandleFunc("DELETE /billing/subscription", h.CancelSubscription)
	mux.HandleFunc("POST /billing/subscription/seats", h.UpdateSeats)
	mux.HandleFunc("GET /billing/usage", h.GetUsage)
	mux.HandleFunc("GET /billing/invoices", h.ListInvoices)
	mux.HandleFunc("GET /billing/invoices/{id}", h.GetInvoice)
	mux.HandleFunc("POST /billing/payment-method", h.AttachPaymentMethod)
	mux.HandleFunc("POST /billing/webhooks/stripe", h.HandleStripeWebhook)
}

// tenantID extracts the authenticated tenant from the request context. In
// production this is set by auth middleware; here we fall back to a header.
func tenantID(r *http.Request) string {
	if tid := r.Context().Value("tenant_id"); tid != nil {
		if s, ok := tid.(string); ok && s != "" {
			return s
		}
	}
	return r.Header.Get("X-Tenant-ID")
}

// ---------- Plan endpoints ----------

// ListPlans returns all available billing plans.
func (h *BillingHandler) ListPlans(w http.ResponseWriter, r *http.Request) {
	plans, err := h.subscriptions.ListPlans(r.Context())
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]interface{}{"plans": plans})
}

// ---------- Subscription endpoints ----------

// GetSubscription returns the current subscription for the authenticated tenant.
func (h *BillingHandler) GetSubscription(w http.ResponseWriter, r *http.Request) {
	tid := tenantID(r)
	if tid == "" {
		h.writeError(w, errors.Unauthorized("tenant ID required"))
		return
	}

	sub, err := h.subscriptions.GetSubscription(r.Context(), tid)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusOK, sub)
}

// subscribeRequest is the body for POST /billing/subscribe.
type subscribeRequest struct {
	PlanID          string `json:"plan_id"`
	PaymentMethodID string `json:"payment_method_id"`
}

// CreateSubscription creates a new subscription for the tenant.
func (h *BillingHandler) CreateSubscription(w http.ResponseWriter, r *http.Request) {
	tid := tenantID(r)
	if tid == "" {
		h.writeError(w, errors.Unauthorized("tenant ID required"))
		return
	}

	var req subscribeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, errors.BadRequest("invalid request body"))
		return
	}
	if req.PlanID == "" {
		h.writeError(w, errors.Validation(map[string]string{"plan_id": "required"}))
		return
	}
	if req.PaymentMethodID == "" {
		h.writeError(w, errors.Validation(map[string]string{"payment_method_id": "required"}))
		return
	}

	sub, err := h.subscriptions.CreateSubscription(r.Context(), tid, req.PlanID, req.PaymentMethodID)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusCreated, sub)
}

// updateSubscriptionRequest is the body for PUT /billing/subscription.
type updateSubscriptionRequest struct {
	Action string `json:"action"` // "change_plan" or "resume"
	PlanID string `json:"plan_id,omitempty"`
}

// UpdateSubscription handles plan changes and subscription resumption.
func (h *BillingHandler) UpdateSubscription(w http.ResponseWriter, r *http.Request) {
	tid := tenantID(r)
	if tid == "" {
		h.writeError(w, errors.Unauthorized("tenant ID required"))
		return
	}

	var req updateSubscriptionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, errors.BadRequest("invalid request body"))
		return
	}

	sub, err := h.subscriptions.GetSubscription(r.Context(), tid)
	if err != nil {
		h.writeError(w, err)
		return
	}

	switch req.Action {
	case "change_plan":
		if req.PlanID == "" {
			h.writeError(w, errors.Validation(map[string]string{"plan_id": "required for plan change"}))
			return
		}
		updated, err := h.subscriptions.ChangeSubscription(r.Context(), sub.ID, req.PlanID)
		if err != nil {
			h.writeError(w, err)
			return
		}
		h.writeJSON(w, http.StatusOK, updated)

	case "resume":
		if err := h.subscriptions.ResumeSubscription(r.Context(), sub.ID); err != nil {
			h.writeError(w, err)
			return
		}
		h.writeJSON(w, http.StatusOK, map[string]string{"status": "resumed"})

	default:
		h.writeError(w, errors.Validation(map[string]string{
			"action": "must be 'change_plan' or 'resume'",
		}))
	}
}

// CancelSubscription schedules the subscription for cancellation.
func (h *BillingHandler) CancelSubscription(w http.ResponseWriter, r *http.Request) {
	tid := tenantID(r)
	if tid == "" {
		h.writeError(w, errors.Unauthorized("tenant ID required"))
		return
	}

	sub, err := h.subscriptions.GetSubscription(r.Context(), tid)
	if err != nil {
		h.writeError(w, err)
		return
	}

	if err := h.subscriptions.CancelSubscription(r.Context(), sub.ID); err != nil {
		h.writeError(w, err)
		return
	}

	h.writeJSON(w, http.StatusOK, map[string]string{"status": "cancel_scheduled"})
}

// seatRequest is the body for POST /billing/subscription/seats.
type seatRequest struct {
	Action string `json:"action"` // "add" or "remove"
	Count  int    `json:"count"`
}

// UpdateSeats adds or removes seats from the subscription.
func (h *BillingHandler) UpdateSeats(w http.ResponseWriter, r *http.Request) {
	tid := tenantID(r)
	if tid == "" {
		h.writeError(w, errors.Unauthorized("tenant ID required"))
		return
	}

	var req seatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, errors.BadRequest("invalid request body"))
		return
	}
	if req.Count <= 0 {
		h.writeError(w, errors.Validation(map[string]string{"count": "must be positive"}))
		return
	}

	sub, err := h.subscriptions.GetSubscription(r.Context(), tid)
	if err != nil {
		h.writeError(w, err)
		return
	}

	var updated *subscription.Subscription
	switch req.Action {
	case "add":
		updated, err = h.subscriptions.AddSeats(r.Context(), sub.ID, req.Count)
	case "remove":
		updated, err = h.subscriptions.RemoveSeats(r.Context(), sub.ID, req.Count)
	default:
		h.writeError(w, errors.Validation(map[string]string{"action": "must be 'add' or 'remove'"}))
		return
	}
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusOK, updated)
}

// ---------- Usage endpoints ----------

// GetUsage returns current or historical usage for a metric.
func (h *BillingHandler) GetUsage(w http.ResponseWriter, r *http.Request) {
	tid := tenantID(r)
	if tid == "" {
		h.writeError(w, errors.Unauthorized("tenant ID required"))
		return
	}

	metric := r.URL.Query().Get("metric")
	if metric == "" {
		h.writeError(w, errors.Validation(map[string]string{"metric": "required"}))
		return
	}

	fromStr := r.URL.Query().Get("from")
	toStr := r.URL.Query().Get("to")

	if fromStr != "" && toStr != "" {
		from, err := time.Parse(time.RFC3339, fromStr)
		if err != nil {
			h.writeError(w, errors.BadRequest("invalid 'from' timestamp"))
			return
		}
		to, err := time.Parse(time.RFC3339, toStr)
		if err != nil {
			h.writeError(w, errors.BadRequest("invalid 'to' timestamp"))
			return
		}
		summary, err := h.usage.GetUsageHistory(r.Context(), tid, metric, from, to)
		if err != nil {
			h.writeError(w, err)
			return
		}
		h.writeJSON(w, http.StatusOK, summary)
		return
	}

	summary, err := h.usage.GetCurrentUsage(r.Context(), tid, metric)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusOK, summary)
}

// ---------- Invoice endpoints ----------

// ListInvoices returns a paginated list of invoices.
func (h *BillingHandler) ListInvoices(w http.ResponseWriter, r *http.Request) {
	tid := tenantID(r)
	if tid == "" {
		h.writeError(w, errors.Unauthorized("tenant ID required"))
		return
	}

	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	perPage, _ := strconv.Atoi(r.URL.Query().Get("per_page"))

	result, err := h.invoices.ListInvoices(r.Context(), tid, page, perPage)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusOK, result)
}

// GetInvoice returns a single invoice by ID.
func (h *BillingHandler) GetInvoice(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		// Fallback: extract from URL path manually.
		parts := strings.Split(strings.TrimRight(r.URL.Path, "/"), "/")
		if len(parts) > 0 {
			id = parts[len(parts)-1]
		}
	}
	if id == "" {
		h.writeError(w, errors.BadRequest("invoice ID required"))
		return
	}

	inv, err := h.invoices.GetInvoice(r.Context(), id)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.writeJSON(w, http.StatusOK, inv)
}

// ---------- Payment method endpoint ----------

// paymentMethodRequest is the body for POST /billing/payment-method.
type paymentMethodRequest struct {
	PaymentMethodID string `json:"payment_method_id"`
}

// AttachPaymentMethod is a placeholder that records a payment method attachment
// request. The actual attachment is handled through Stripe's client-side SDK
// and confirmed via the payment_method.attached webhook event.
func (h *BillingHandler) AttachPaymentMethod(w http.ResponseWriter, r *http.Request) {
	tid := tenantID(r)
	if tid == "" {
		h.writeError(w, errors.Unauthorized("tenant ID required"))
		return
	}

	var req paymentMethodRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, errors.BadRequest("invalid request body"))
		return
	}
	if req.PaymentMethodID == "" {
		h.writeError(w, errors.Validation(map[string]string{
			"payment_method_id": "required",
		}))
		return
	}

	h.log.WithField("tenant_id", tid).WithField("pm_id", req.PaymentMethodID).Info("payment method attach requested")
	h.writeJSON(w, http.StatusAccepted, map[string]string{
		"status":            "accepted",
		"payment_method_id": req.PaymentMethodID,
	})
}

// ---------- Stripe webhook endpoint ----------

// HandleStripeWebhook receives and processes incoming Stripe webhook events.
func (h *BillingHandler) HandleStripeWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxWebhookBody))
	if err != nil {
		h.writeError(w, errors.BadRequest("failed to read request body"))
		return
	}

	signature := r.Header.Get("Stripe-Signature")
	if signature == "" {
		h.writeError(w, errors.Unauthorized("missing Stripe-Signature header"))
		return
	}

	if err := h.webhooks.ProcessEvent(r.Context(), body, signature); err != nil {
		if appErr, ok := err.(*errors.AppError); ok {
			h.writeError(w, appErr)
			return
		}
		h.writeError(w, errors.Internal("webhook processing failed"))
		return
	}

	h.writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// ---------- Response helpers ----------

func (h *BillingHandler) writeJSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		h.log.WithError(err).Error("failed to encode JSON response")
	}
}

func (h *BillingHandler) writeError(w http.ResponseWriter, err error) {
	appErr, ok := err.(*errors.AppError)
	if !ok {
		appErr = errors.Internal(err.Error())
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(appErr.HTTPStatusCode())
	if encErr := json.NewEncoder(w).Encode(appErr.ToResponse()); encErr != nil {
		h.log.WithError(encErr).Error("failed to encode error response")
	}
}
