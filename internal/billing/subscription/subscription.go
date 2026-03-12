// Package subscription provides Stripe-backed subscription lifecycle management
// for CloudHive tenants, including plan enumeration, seat management, trials,
// proration, and cancellation/resume flows.
package subscription

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/kasidit-wansudon/cloudhive/internal/pkg/errors"
	"github.com/kasidit-wansudon/cloudhive/internal/pkg/logger"
)

// Interval represents a billing cycle length.
type Interval string

const (
	IntervalMonthly Interval = "monthly"
	IntervalYearly  Interval = "yearly"
)

// Status represents the lifecycle state of a subscription.
type Status string

const (
	StatusTrialing Status = "trialing"
	StatusActive   Status = "active"
	StatusPastDue  Status = "past_due"
	StatusCanceled Status = "canceled"
	StatusUnpaid   Status = "unpaid"
)

// Plan describes a billable product tier.
type Plan struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	StripePriceID string   `json:"stripe_price_id"`
	Amount        int64    `json:"amount"`        // cents
	Currency      string   `json:"currency"`      // ISO 4217, e.g. "usd"
	Interval      Interval `json:"interval"`
	Features      []string `json:"features"`
	MaxSeats      int      `json:"max_seats"`
	TrialDays     int      `json:"trial_days"`
}

// Subscription holds the state of a tenant's active subscription.
type Subscription struct {
	ID                   string    `json:"id"`
	TenantID             string    `json:"tenant_id"`
	PlanID               string    `json:"plan_id"`
	StripeSubscriptionID string    `json:"stripe_subscription_id"`
	Status               Status    `json:"status"`
	CurrentPeriodStart   time.Time `json:"current_period_start"`
	CurrentPeriodEnd     time.Time `json:"current_period_end"`
	CancelAtPeriodEnd    bool      `json:"cancel_at_period_end"`
	TrialEnd             *time.Time `json:"trial_end,omitempty"`
	Seats                int       `json:"seats"`
	CreatedAt            time.Time `json:"created_at"`
	UpdatedAt            time.Time `json:"updated_at"`
}

// StripeClient abstracts the Stripe SDK so the service can be tested.
type StripeClient interface {
	CreateSubscription(ctx context.Context, customerID, priceID, paymentMethodID string, trialDays int, seats int) (stripeSubID string, periodStart, periodEnd time.Time, trialEnd *time.Time, err error)
	CancelSubscription(ctx context.Context, stripeSubID string, atPeriodEnd bool) error
	ResumeSubscription(ctx context.Context, stripeSubID string) error
	UpdateSubscription(ctx context.Context, stripeSubID, newPriceID string, prorate bool) error
	UpdateSubscriptionQuantity(ctx context.Context, stripeSubID string, quantity int) error
}

// Repository persists subscription and plan data.
type Repository interface {
	GetPlan(ctx context.Context, planID string) (*Plan, error)
	ListPlans(ctx context.Context) ([]Plan, error)
	GetSubscriptionByTenant(ctx context.Context, tenantID string) (*Subscription, error)
	GetSubscription(ctx context.Context, subID string) (*Subscription, error)
	SaveSubscription(ctx context.Context, sub *Subscription) error
	UpdateSubscription(ctx context.Context, sub *Subscription) error
	GetCustomerID(ctx context.Context, tenantID string) (string, error)
}

// SubscriptionService orchestrates subscription operations.
type SubscriptionService struct {
	stripe StripeClient
	repo   Repository
	log    *logger.Logger
	mu     sync.RWMutex
}

// NewSubscriptionService creates a new service with the given dependencies.
func NewSubscriptionService(stripe StripeClient, repo Repository, log *logger.Logger) *SubscriptionService {
	return &SubscriptionService{
		stripe: stripe,
		repo:   repo,
		log:    log.WithField("component", "subscription"),
	}
}

// CreateSubscription provisions a new Stripe subscription for a tenant.
// If the plan includes trial days the subscription starts in a trialing state.
func (s *SubscriptionService) CreateSubscription(ctx context.Context, tenantID, planID, paymentMethodID string) (*Subscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Ensure the tenant does not already have an active subscription.
	existing, err := s.repo.GetSubscriptionByTenant(ctx, tenantID)
	if err == nil && existing != nil && existing.Status != StatusCanceled {
		return nil, errors.Conflict("tenant already has an active subscription")
	}

	plan, err := s.repo.GetPlan(ctx, planID)
	if err != nil {
		return nil, errors.Wrap(errors.CodeNotFound, "plan not found", err)
	}

	customerID, err := s.repo.GetCustomerID(ctx, tenantID)
	if err != nil {
		return nil, errors.Wrap(errors.CodeBillingError, "failed to resolve Stripe customer", err)
	}

	stripeSubID, periodStart, periodEnd, trialEnd, err := s.stripe.CreateSubscription(
		ctx, customerID, plan.StripePriceID, paymentMethodID, plan.TrialDays, 1,
	)
	if err != nil {
		s.log.WithError(err).Error("stripe subscription creation failed")
		return nil, errors.Wrap(errors.CodeBillingError, "failed to create Stripe subscription", err)
	}

	status := StatusActive
	if plan.TrialDays > 0 && trialEnd != nil {
		status = StatusTrialing
	}

	now := time.Now().UTC()
	sub := &Subscription{
		ID:                   fmt.Sprintf("sub_%s_%d", tenantID, now.UnixNano()),
		TenantID:             tenantID,
		PlanID:               planID,
		StripeSubscriptionID: stripeSubID,
		Status:               status,
		CurrentPeriodStart:   periodStart,
		CurrentPeriodEnd:     periodEnd,
		CancelAtPeriodEnd:    false,
		TrialEnd:             trialEnd,
		Seats:                1,
		CreatedAt:            now,
		UpdatedAt:            now,
	}

	if err := s.repo.SaveSubscription(ctx, sub); err != nil {
		return nil, errors.Wrap(errors.CodeInternal, "failed to persist subscription", err)
	}

	s.log.WithField("subscription_id", sub.ID).WithField("tenant_id", tenantID).Info("subscription created")
	return sub, nil
}

// CancelSubscription marks the subscription to cancel at the end of the
// current billing period (no immediate revocation).
func (s *SubscriptionService) CancelSubscription(ctx context.Context, subID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	sub, err := s.repo.GetSubscription(ctx, subID)
	if err != nil {
		return errors.Wrap(errors.CodeNotFound, "subscription not found", err)
	}
	if sub.Status == StatusCanceled {
		return errors.BadRequest("subscription is already canceled")
	}

	if err := s.stripe.CancelSubscription(ctx, sub.StripeSubscriptionID, true); err != nil {
		return errors.Wrap(errors.CodeBillingError, "failed to cancel Stripe subscription", err)
	}

	sub.CancelAtPeriodEnd = true
	sub.UpdatedAt = time.Now().UTC()
	if err := s.repo.UpdateSubscription(ctx, sub); err != nil {
		return errors.Wrap(errors.CodeInternal, "failed to persist cancellation", err)
	}

	s.log.WithField("subscription_id", subID).Info("subscription scheduled for cancellation")
	return nil
}

// ResumeSubscription reverses a pending cancellation so the subscription
// renews at the end of the current period.
func (s *SubscriptionService) ResumeSubscription(ctx context.Context, subID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	sub, err := s.repo.GetSubscription(ctx, subID)
	if err != nil {
		return errors.Wrap(errors.CodeNotFound, "subscription not found", err)
	}
	if !sub.CancelAtPeriodEnd {
		return errors.BadRequest("subscription is not scheduled for cancellation")
	}

	if err := s.stripe.ResumeSubscription(ctx, sub.StripeSubscriptionID); err != nil {
		return errors.Wrap(errors.CodeBillingError, "failed to resume Stripe subscription", err)
	}

	sub.CancelAtPeriodEnd = false
	sub.UpdatedAt = time.Now().UTC()
	if err := s.repo.UpdateSubscription(ctx, sub); err != nil {
		return errors.Wrap(errors.CodeInternal, "failed to persist resumption", err)
	}

	s.log.WithField("subscription_id", subID).Info("subscription resumed")
	return nil
}

// ChangeSubscription upgrades or downgrades the subscription to a different
// plan. Stripe handles proration automatically.
func (s *SubscriptionService) ChangeSubscription(ctx context.Context, subID, newPlanID string) (*Subscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sub, err := s.repo.GetSubscription(ctx, subID)
	if err != nil {
		return nil, errors.Wrap(errors.CodeNotFound, "subscription not found", err)
	}
	if sub.PlanID == newPlanID {
		return nil, errors.BadRequest("subscription is already on the requested plan")
	}

	newPlan, err := s.repo.GetPlan(ctx, newPlanID)
	if err != nil {
		return nil, errors.Wrap(errors.CodeNotFound, "target plan not found", err)
	}

	// Validate seat count against the new plan's limit.
	if newPlan.MaxSeats > 0 && sub.Seats > newPlan.MaxSeats {
		return nil, errors.BadRequest(fmt.Sprintf(
			"current seat count %d exceeds new plan limit %d; remove seats first",
			sub.Seats, newPlan.MaxSeats,
		))
	}

	if err := s.stripe.UpdateSubscription(ctx, sub.StripeSubscriptionID, newPlan.StripePriceID, true); err != nil {
		return nil, errors.Wrap(errors.CodeBillingError, "failed to change Stripe subscription", err)
	}

	sub.PlanID = newPlanID
	sub.UpdatedAt = time.Now().UTC()
	if err := s.repo.UpdateSubscription(ctx, sub); err != nil {
		return nil, errors.Wrap(errors.CodeInternal, "failed to persist plan change", err)
	}

	s.log.WithField("subscription_id", subID).WithField("new_plan", newPlanID).Info("subscription plan changed")
	return sub, nil
}

// AddSeats increases the seat quantity on the subscription, charging a prorated
// amount for the remainder of the current period.
func (s *SubscriptionService) AddSeats(ctx context.Context, subID string, count int) (*Subscription, error) {
	if count <= 0 {
		return nil, errors.BadRequest("seat count must be positive")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	sub, err := s.repo.GetSubscription(ctx, subID)
	if err != nil {
		return nil, errors.Wrap(errors.CodeNotFound, "subscription not found", err)
	}

	plan, err := s.repo.GetPlan(ctx, sub.PlanID)
	if err != nil {
		return nil, errors.Wrap(errors.CodeInternal, "failed to load plan", err)
	}

	newTotal := sub.Seats + count
	if plan.MaxSeats > 0 && newTotal > plan.MaxSeats {
		return nil, errors.BadRequest(fmt.Sprintf("adding %d seats would exceed plan limit of %d", count, plan.MaxSeats))
	}

	if err := s.stripe.UpdateSubscriptionQuantity(ctx, sub.StripeSubscriptionID, newTotal); err != nil {
		return nil, errors.Wrap(errors.CodeBillingError, "failed to update Stripe seat quantity", err)
	}

	sub.Seats = newTotal
	sub.UpdatedAt = time.Now().UTC()
	if err := s.repo.UpdateSubscription(ctx, sub); err != nil {
		return nil, errors.Wrap(errors.CodeInternal, "failed to persist seat change", err)
	}

	s.log.WithField("subscription_id", subID).WithField("seats", newTotal).Info("seats added")
	return sub, nil
}

// RemoveSeats decreases the seat quantity. The minimum is 1 seat.
func (s *SubscriptionService) RemoveSeats(ctx context.Context, subID string, count int) (*Subscription, error) {
	if count <= 0 {
		return nil, errors.BadRequest("seat count must be positive")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	sub, err := s.repo.GetSubscription(ctx, subID)
	if err != nil {
		return nil, errors.Wrap(errors.CodeNotFound, "subscription not found", err)
	}

	newTotal := sub.Seats - count
	if newTotal < 1 {
		return nil, errors.BadRequest("cannot reduce seats below 1")
	}

	if err := s.stripe.UpdateSubscriptionQuantity(ctx, sub.StripeSubscriptionID, newTotal); err != nil {
		return nil, errors.Wrap(errors.CodeBillingError, "failed to update Stripe seat quantity", err)
	}

	sub.Seats = newTotal
	sub.UpdatedAt = time.Now().UTC()
	if err := s.repo.UpdateSubscription(ctx, sub); err != nil {
		return nil, errors.Wrap(errors.CodeInternal, "failed to persist seat change", err)
	}

	s.log.WithField("subscription_id", subID).WithField("seats", newTotal).Info("seats removed")
	return sub, nil
}

// GetSubscription returns the current subscription for a tenant.
func (s *SubscriptionService) GetSubscription(ctx context.Context, tenantID string) (*Subscription, error) {
	sub, err := s.repo.GetSubscriptionByTenant(ctx, tenantID)
	if err != nil {
		return nil, errors.Wrap(errors.CodeNotFound, "no subscription found for tenant", err)
	}
	return sub, nil
}

// ListPlans returns all available billing plans.
func (s *SubscriptionService) ListPlans(ctx context.Context) ([]Plan, error) {
	plans, err := s.repo.ListPlans(ctx)
	if err != nil {
		return nil, errors.Wrap(errors.CodeInternal, "failed to list plans", err)
	}
	return plans, nil
}
