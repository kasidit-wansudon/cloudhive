package subscription

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/kasidit-wansudon/cloudhive/internal/pkg/logger"
)

// ---------- mock implementations ----------

type mockStripeClient struct {
	createSubFn func(ctx context.Context, customerID, priceID, paymentMethodID string, trialDays int, seats int) (string, time.Time, time.Time, *time.Time, error)
	cancelFn    func(ctx context.Context, stripeSubID string, atPeriodEnd bool) error
	resumeFn    func(ctx context.Context, stripeSubID string) error
	updateFn    func(ctx context.Context, stripeSubID, newPriceID string, prorate bool) error
	updateQtyFn func(ctx context.Context, stripeSubID string, quantity int) error
}

func (m *mockStripeClient) CreateSubscription(ctx context.Context, customerID, priceID, paymentMethodID string, trialDays int, seats int) (string, time.Time, time.Time, *time.Time, error) {
	if m.createSubFn != nil {
		return m.createSubFn(ctx, customerID, priceID, paymentMethodID, trialDays, seats)
	}
	now := time.Now().UTC()
	return "stripe_sub_123", now, now.Add(30 * 24 * time.Hour), nil, nil
}
func (m *mockStripeClient) CancelSubscription(ctx context.Context, stripeSubID string, atPeriodEnd bool) error {
	if m.cancelFn != nil {
		return m.cancelFn(ctx, stripeSubID, atPeriodEnd)
	}
	return nil
}
func (m *mockStripeClient) ResumeSubscription(ctx context.Context, stripeSubID string) error {
	if m.resumeFn != nil {
		return m.resumeFn(ctx, stripeSubID)
	}
	return nil
}
func (m *mockStripeClient) UpdateSubscription(ctx context.Context, stripeSubID, newPriceID string, prorate bool) error {
	if m.updateFn != nil {
		return m.updateFn(ctx, stripeSubID, newPriceID, prorate)
	}
	return nil
}
func (m *mockStripeClient) UpdateSubscriptionQuantity(ctx context.Context, stripeSubID string, quantity int) error {
	if m.updateQtyFn != nil {
		return m.updateQtyFn(ctx, stripeSubID, quantity)
	}
	return nil
}

type mockRepository struct {
	plans         map[string]*Plan
	subscriptions map[string]*Subscription
	byTenant      map[string]*Subscription
	customerIDs   map[string]string
}

func newMockRepo() *mockRepository {
	return &mockRepository{
		plans:         make(map[string]*Plan),
		subscriptions: make(map[string]*Subscription),
		byTenant:      make(map[string]*Subscription),
		customerIDs:   make(map[string]string),
	}
}
func (m *mockRepository) GetPlan(_ context.Context, planID string) (*Plan, error) {
	p, ok := m.plans[planID]
	if !ok {
		return nil, fmt.Errorf("plan not found")
	}
	return p, nil
}
func (m *mockRepository) ListPlans(_ context.Context) ([]Plan, error) {
	var out []Plan
	for _, p := range m.plans {
		out = append(out, *p)
	}
	return out, nil
}
func (m *mockRepository) GetSubscriptionByTenant(_ context.Context, tenantID string) (*Subscription, error) {
	s, ok := m.byTenant[tenantID]
	if !ok {
		return nil, fmt.Errorf("not found")
	}
	return s, nil
}
func (m *mockRepository) GetSubscription(_ context.Context, subID string) (*Subscription, error) {
	s, ok := m.subscriptions[subID]
	if !ok {
		return nil, fmt.Errorf("not found")
	}
	return s, nil
}
func (m *mockRepository) SaveSubscription(_ context.Context, sub *Subscription) error {
	m.subscriptions[sub.ID] = sub
	m.byTenant[sub.TenantID] = sub
	return nil
}
func (m *mockRepository) UpdateSubscription(_ context.Context, sub *Subscription) error {
	m.subscriptions[sub.ID] = sub
	m.byTenant[sub.TenantID] = sub
	return nil
}
func (m *mockRepository) GetCustomerID(_ context.Context, tenantID string) (string, error) {
	id, ok := m.customerIDs[tenantID]
	if !ok {
		return "", fmt.Errorf("customer not found")
	}
	return id, nil
}

func newTestService() (*SubscriptionService, *mockRepository, *mockStripeClient) {
	repo := newMockRepo()
	stripe := &mockStripeClient{}
	log := newTestLogger()
	svc := NewSubscriptionService(stripe, repo, log)
	return svc, repo, stripe
}

func newTestLogger() *logger.Logger {
	return logger.NewLogger("error", "json")
}

// ---------- tests ----------

func TestPlanStructCreation(t *testing.T) {
	plan := Plan{
		ID:            "plan_pro",
		Name:          "Pro",
		StripePriceID: "price_abc",
		Amount:        4999,
		Currency:      "usd",
		Interval:      IntervalMonthly,
		Features:      []string{"sso", "audit"},
		MaxSeats:      50,
		TrialDays:     14,
	}
	if plan.ID != "plan_pro" {
		t.Errorf("expected plan ID %q, got %q", "plan_pro", plan.ID)
	}
	if plan.Amount != 4999 {
		t.Errorf("expected amount 4999, got %d", plan.Amount)
	}
	if plan.Interval != IntervalMonthly {
		t.Errorf("expected interval %q, got %q", IntervalMonthly, plan.Interval)
	}
	if len(plan.Features) != 2 {
		t.Errorf("expected 2 features, got %d", len(plan.Features))
	}
}

func TestSubscriptionStatusConstants(t *testing.T) {
	statuses := map[Status]string{
		StatusTrialing: "trialing",
		StatusActive:   "active",
		StatusPastDue:  "past_due",
		StatusCanceled: "canceled",
		StatusUnpaid:   "unpaid",
	}
	for status, expected := range statuses {
		if string(status) != expected {
			t.Errorf("expected status %q, got %q", expected, status)
		}
	}
}

func TestSubscriptionStatusTransitions(t *testing.T) {
	sub := Subscription{
		ID:     "sub_1",
		Status: StatusTrialing,
		Seats:  1,
	}
	if sub.Status != StatusTrialing {
		t.Fatalf("expected trialing, got %s", sub.Status)
	}
	sub.Status = StatusActive
	if sub.Status != StatusActive {
		t.Fatalf("expected active, got %s", sub.Status)
	}
	sub.Status = StatusPastDue
	if sub.Status != StatusPastDue {
		t.Fatalf("expected past_due, got %s", sub.Status)
	}
	sub.Status = StatusCanceled
	if sub.Status != StatusCanceled {
		t.Fatalf("expected canceled, got %s", sub.Status)
	}
}

func TestCreateSubscriptionSuccess(t *testing.T) {
	svc, repo, _ := newTestService()
	ctx := context.Background()

	repo.plans["plan_pro"] = &Plan{
		ID:            "plan_pro",
		Name:          "Pro",
		StripePriceID: "price_abc",
		Amount:        4999,
		Currency:      "usd",
		Interval:      IntervalMonthly,
		MaxSeats:      50,
		TrialDays:     0,
	}
	repo.customerIDs["tenant_1"] = "cus_123"

	sub, err := svc.CreateSubscription(ctx, "tenant_1", "plan_pro", "pm_abc")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if sub.TenantID != "tenant_1" {
		t.Errorf("expected tenant_id %q, got %q", "tenant_1", sub.TenantID)
	}
	if sub.PlanID != "plan_pro" {
		t.Errorf("expected plan_id %q, got %q", "plan_pro", sub.PlanID)
	}
	if sub.Status != StatusActive {
		t.Errorf("expected status %q, got %q", StatusActive, sub.Status)
	}
	if sub.Seats != 1 {
		t.Errorf("expected 1 seat, got %d", sub.Seats)
	}
}

func TestCreateSubscriptionWithTrial(t *testing.T) {
	svc, repo, stripe := newTestService()
	ctx := context.Background()

	trialEnd := time.Now().Add(14 * 24 * time.Hour)
	stripe.createSubFn = func(_ context.Context, _, _, _ string, trialDays int, seats int) (string, time.Time, time.Time, *time.Time, error) {
		now := time.Now().UTC()
		return "stripe_sub_trial", now, now.Add(30 * 24 * time.Hour), &trialEnd, nil
	}

	repo.plans["plan_trial"] = &Plan{
		ID:            "plan_trial",
		Name:          "Trial",
		StripePriceID: "price_trial",
		Amount:        0,
		Currency:      "usd",
		Interval:      IntervalMonthly,
		MaxSeats:      5,
		TrialDays:     14,
	}
	repo.customerIDs["tenant_2"] = "cus_456"

	sub, err := svc.CreateSubscription(ctx, "tenant_2", "plan_trial", "pm_xyz")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if sub.Status != StatusTrialing {
		t.Errorf("expected status %q for trial plan, got %q", StatusTrialing, sub.Status)
	}
	if sub.TrialEnd == nil {
		t.Fatal("expected TrialEnd to be set for trial plan")
	}
}

func TestCreateSubscriptionDuplicate(t *testing.T) {
	svc, repo, _ := newTestService()
	ctx := context.Background()

	repo.byTenant["tenant_dup"] = &Subscription{
		ID:       "sub_existing",
		TenantID: "tenant_dup",
		Status:   StatusActive,
	}

	_, err := svc.CreateSubscription(ctx, "tenant_dup", "plan_pro", "pm_abc")
	if err == nil {
		t.Fatal("expected error for duplicate subscription, got nil")
	}
}

func TestAddSeats(t *testing.T) {
	svc, repo, _ := newTestService()
	ctx := context.Background()

	repo.plans["plan_pro"] = &Plan{ID: "plan_pro", MaxSeats: 10}
	repo.subscriptions["sub_1"] = &Subscription{
		ID:                   "sub_1",
		TenantID:             "t1",
		PlanID:               "plan_pro",
		StripeSubscriptionID: "stripe_1",
		Status:               StatusActive,
		Seats:                3,
	}

	sub, err := svc.AddSeats(ctx, "sub_1", 2)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if sub.Seats != 5 {
		t.Errorf("expected 5 seats, got %d", sub.Seats)
	}
}

func TestAddSeatsExceedLimit(t *testing.T) {
	svc, repo, _ := newTestService()
	ctx := context.Background()

	repo.plans["plan_small"] = &Plan{ID: "plan_small", MaxSeats: 5}
	repo.subscriptions["sub_2"] = &Subscription{
		ID:                   "sub_2",
		TenantID:             "t2",
		PlanID:               "plan_small",
		StripeSubscriptionID: "stripe_2",
		Status:               StatusActive,
		Seats:                4,
	}

	_, err := svc.AddSeats(ctx, "sub_2", 5)
	if err == nil {
		t.Fatal("expected error when exceeding seat limit, got nil")
	}
}

func TestRemoveSeats(t *testing.T) {
	svc, repo, _ := newTestService()
	ctx := context.Background()

	repo.subscriptions["sub_3"] = &Subscription{
		ID:                   "sub_3",
		TenantID:             "t3",
		PlanID:               "plan_pro",
		StripeSubscriptionID: "stripe_3",
		Status:               StatusActive,
		Seats:                5,
	}

	sub, err := svc.RemoveSeats(ctx, "sub_3", 3)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if sub.Seats != 2 {
		t.Errorf("expected 2 seats, got %d", sub.Seats)
	}
}

func TestRemoveSeatsBelowMinimum(t *testing.T) {
	svc, repo, _ := newTestService()
	ctx := context.Background()

	repo.subscriptions["sub_4"] = &Subscription{
		ID:                   "sub_4",
		TenantID:             "t4",
		PlanID:               "plan_pro",
		StripeSubscriptionID: "stripe_4",
		Status:               StatusActive,
		Seats:                2,
	}

	_, err := svc.RemoveSeats(ctx, "sub_4", 5)
	if err == nil {
		t.Fatal("expected error when reducing seats below 1, got nil")
	}
}

func TestPlanLookupByID(t *testing.T) {
	svc, repo, _ := newTestService()
	ctx := context.Background()

	repo.plans["plan_a"] = &Plan{ID: "plan_a", Name: "Alpha", Amount: 999}
	repo.plans["plan_b"] = &Plan{ID: "plan_b", Name: "Beta", Amount: 1999}

	plans, err := svc.ListPlans(ctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(plans) != 2 {
		t.Errorf("expected 2 plans, got %d", len(plans))
	}
}
