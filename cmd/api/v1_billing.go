package main

import (
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

type planLimits struct {
	MaxUsers    int `json:"maxUsers"`    // -1 = unlimited
	MaxStorage  int `json:"maxStorage"`  // GB
	MaxAPICalls int `json:"maxApiCalls"` // per month
	MaxProjects int `json:"maxProjects"`
}

type planJSON struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	Tier         string     `json:"tier"`
	Description  string     `json:"description"`
	MonthlyPrice int        `json:"monthlyPrice"` // cents
	YearlyPrice  int        `json:"yearlyPrice"`  // cents
	Features     []string   `json:"features"`
	Limits       planLimits `json:"limits"`
	IsPopular    bool       `json:"isPopular,omitempty"`
}

var planCatalog = []planJSON{
	{ID: "free", Name: "Free", Tier: "free", Description: "For individuals and small projects",
		Features: []string{"Up to 5 users", "1 GB storage", "1,000 API calls/mo", "Community support"},
		Limits:   planLimits{MaxUsers: 5, MaxStorage: 1, MaxAPICalls: 1000, MaxProjects: 3}},
	{ID: "starter", Name: "Starter", Tier: "starter", Description: "For growing teams", MonthlyPrice: 2900, YearlyPrice: 29000,
		Features: []string{"Up to 25 users", "10 GB storage", "50,000 API calls/mo", "Email support", "Custom branding"},
		Limits:   planLimits{MaxUsers: 25, MaxStorage: 10, MaxAPICalls: 50000, MaxProjects: 20}, IsPopular: true},
	{ID: "pro", Name: "Professional", Tier: "professional", Description: "For scaling businesses", MonthlyPrice: 9900, YearlyPrice: 99000,
		Features: []string{"Unlimited users", "100 GB storage", "500,000 API calls/mo", "Priority support", "SSO & SAML", "Audit logs", "Advanced analytics"},
		Limits:   planLimits{MaxUsers: -1, MaxStorage: 100, MaxAPICalls: 500000, MaxProjects: -1}},
	{ID: "enterprise", Name: "Enterprise", Tier: "enterprise", Description: "For large organizations", MonthlyPrice: 29900, YearlyPrice: 299000,
		Features: []string{"Everything in Pro", "Dedicated support", "SLA guarantee", "Custom integrations", "On-premise option", "Compliance reports"},
		Limits:   planLimits{MaxUsers: -1, MaxStorage: -1, MaxAPICalls: -1, MaxProjects: -1}},
}

func findPlan(id string) (planJSON, bool) {
	for _, p := range planCatalog {
		if p.ID == id {
			return p, true
		}
	}
	return planJSON{}, false
}

type subscriptionJSON struct {
	ID                 string    `json:"id"`
	TenantID           string    `json:"tenantId"`
	PlanID             string    `json:"planId"`
	Plan               planJSON  `json:"plan"`
	Status             string    `json:"status"`
	CurrentPeriodStart time.Time `json:"currentPeriodStart"`
	CurrentPeriodEnd   time.Time `json:"currentPeriodEnd"`
	CancelAtPeriodEnd  bool      `json:"cancelAtPeriodEnd"`
}

// requireTenant ensures the caller has a current tenant that is not suspended.
func requireTenant(w http.ResponseWriter, p *principal) bool {
	if p.TenantID == "" {
		writeErr(w, http.StatusBadRequest, "NO_TENANT", "you do not belong to an organization")
		return false
	}
	return true
}

func (a *v1API) listPlans(w http.ResponseWriter, r *http.Request) {
	writeJSONv1(w, http.StatusOK, planCatalog)
}

// currentSubscription returns the live subscription of a tenant, or nil (= free plan).
func (a *v1API) currentSubscription(r *http.Request, tenantID string) (*subscriptionJSON, error) {
	s := &subscriptionJSON{TenantID: tenantID}
	var start, end *time.Time
	err := a.db.QueryRow(r.Context(), `
		SELECT id, plan, status, current_period_start, current_period_end, cancel_at_period_end
		FROM subscriptions WHERE tenant_id = $1 AND status IN ('active','trialing','past_due')
		ORDER BY created_at DESC LIMIT 1`, tenantID,
	).Scan(&s.ID, &s.PlanID, &s.Status, &start, &end, &s.CancelAtPeriodEnd)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if start != nil {
		s.CurrentPeriodStart = *start
	}
	if end != nil {
		s.CurrentPeriodEnd = *end
	}
	s.Plan, _ = findPlan(s.PlanID)
	return s, nil
}

func (a *v1API) getSubscription(w http.ResponseWriter, r *http.Request, p *principal) {
	if !requireTenant(w, p) {
		return
	}
	s, err := a.currentSubscription(r, p.TenantID)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	writeJSONv1(w, http.StatusOK, s) // null when on the free plan
}

func (a *v1API) canManageBilling(w http.ResponseWriter, p *principal) bool {
	if !requireTenant(w, p) {
		return false
	}
	if p.TenantRole != "owner" && p.TenantRole != "admin" && !p.IsPlatformAdmin {
		writeErr(w, http.StatusForbidden, "FORBIDDEN", "only owners and admins can manage billing")
		return false
	}
	return true
}

func (a *v1API) subscribe(w http.ResponseWriter, r *http.Request, p *principal) {
	if !a.canManageBilling(w, p) {
		return
	}
	var in struct {
		PlanID       string `json:"planId"`
		BillingCycle string `json:"billingCycle"`
	}
	if !decodeBody(w, r, &in) {
		return
	}
	plan, ok := findPlan(in.PlanID)
	if !ok {
		writeValidation(w, map[string][]string{"planId": {"unknown plan"}})
		return
	}
	if in.BillingCycle != "yearly" {
		in.BillingCycle = "monthly"
	}
	if plan.MonthlyPrice > 0 && !a.localBilling {
		writeErr(w, http.StatusNotImplemented, "PAYMENTS_NOT_CONFIGURED",
			"paid plans need a payment provider; none is configured on this server")
		return
	}

	ctx := r.Context()
	tx, err := a.db.Begin(ctx)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, `
		UPDATE subscriptions SET status = 'canceled', canceled_at = NOW()
		WHERE tenant_id = $1 AND status IN ('active','trialing','past_due')`, p.TenantID); err != nil {
		a.internal(w, r, err)
		return
	}
	if plan.MonthlyPrice > 0 {
		now := time.Now()
		end := now.AddDate(0, 1, 0)
		if in.BillingCycle == "yearly" {
			end = now.AddDate(1, 0, 0)
		}
		if _, err = tx.Exec(ctx, `
			INSERT INTO subscriptions (tenant_id, plan, status, current_period_start, current_period_end)
			VALUES ($1, $2, 'active', $3, $4)`, p.TenantID, plan.ID, now, end); err != nil {
			a.internal(w, r, err)
			return
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE tenants SET plan = $2 WHERE id = $1`, p.TenantID, plan.ID); err != nil {
		a.internal(w, r, err)
		return
	}
	if err = tx.Commit(ctx); err != nil {
		a.internal(w, r, err)
		return
	}
	a.audit(ctx, r, p.TenantID, p.UserID, "billing.plan_changed", "subscription", plan.ID, in)
	a.getSubscription(w, r, p)
}

func (a *v1API) setCancelAtPeriodEnd(w http.ResponseWriter, r *http.Request, p *principal, cancel bool) {
	if !a.canManageBilling(w, p) {
		return
	}
	tag, err := a.db.Exec(r.Context(), `
		UPDATE subscriptions SET cancel_at_period_end = $2
		WHERE tenant_id = $1 AND status IN ('active','trialing','past_due')`, p.TenantID, cancel)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	if tag.RowsAffected() == 0 {
		writeErr(w, http.StatusNotFound, "NO_SUBSCRIPTION", "there is no paid subscription")
		return
	}
	action := "billing.resumed"
	if cancel {
		action = "billing.canceled"
	}
	a.audit(r.Context(), r, p.TenantID, p.UserID, action, "subscription", "", nil)
	a.getSubscription(w, r, p)
}

func (a *v1API) cancelSubscription(w http.ResponseWriter, r *http.Request, p *principal) {
	a.setCancelAtPeriodEnd(w, r, p, true)
}

func (a *v1API) resumeSubscription(w http.ResponseWriter, r *http.Request, p *principal) {
	a.setCancelAtPeriodEnd(w, r, p, false)
}

type invoiceJSON struct {
	ID        string     `json:"id"`
	Number    string     `json:"number"`
	TenantID  string     `json:"tenantId"`
	Amount    int64      `json:"amount"` // cents
	Currency  string     `json:"currency"`
	Status    string     `json:"status"`
	PaidAt    *time.Time `json:"paidAt,omitempty"`
	DueDate   *time.Time `json:"dueDate,omitempty"`
	PdfURL    *string    `json:"pdfUrl,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
}

func (a *v1API) listInvoices(w http.ResponseWriter, r *http.Request, p *principal) {
	if !requireTenant(w, p) {
		return
	}
	page, size := pageParams(r)
	ctx := r.Context()
	var total int
	if err := a.db.QueryRow(ctx, `SELECT COUNT(*) FROM invoices WHERE tenant_id = $1`, p.TenantID).Scan(&total); err != nil {
		a.internal(w, r, err)
		return
	}
	rows, err := a.db.Query(ctx, `
		SELECT id, amount_cents, currency, status, paid_at, due_date::timestamptz, invoice_url, created_at
		FROM invoices WHERE tenant_id = $1 ORDER BY created_at DESC LIMIT $2 OFFSET $3`,
		p.TenantID, size, (page-1)*size)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	defer rows.Close()
	list := []invoiceJSON{}
	for rows.Next() {
		inv := invoiceJSON{TenantID: p.TenantID}
		if err := rows.Scan(&inv.ID, &inv.Amount, &inv.Currency, &inv.Status, &inv.PaidAt, &inv.DueDate, &inv.PdfURL, &inv.CreatedAt); err != nil {
			a.internal(w, r, err)
			return
		}
		inv.Number = "INV-" + inv.ID[:8]
		list = append(list, inv)
	}
	writeJSONv1(w, http.StatusOK, paginated(list, total, page, size))
}

type usageJSON struct {
	Metric     string  `json:"metric"`
	Current    int64   `json:"current"`
	Limit      int64   `json:"limit"`
	Unit       string  `json:"unit"`
	Percentage float64 `json:"percentage"`
}

func usageItem(metric, unit string, current int64, limit int) usageJSON {
	u := usageJSON{Metric: metric, Unit: unit, Current: current, Limit: int64(limit)}
	if limit > 0 {
		u.Percentage = float64(current) * 100 / float64(limit)
	}
	return u
}

func (a *v1API) getUsage(w http.ResponseWriter, r *http.Request, p *principal) {
	if !requireTenant(w, p) {
		return
	}
	ctx := r.Context()
	var planID string
	var members, apiCalls int64
	err := a.db.QueryRow(ctx, `
		SELECT t.plan,
		       (SELECT COUNT(*) FROM tenant_members m WHERE m.tenant_id = t.id),
		       (SELECT COALESCE(SUM(quantity), 0) FROM usage_records u
		         WHERE u.tenant_id = t.id AND u.metric = 'api_calls' AND u.recorded_at >= date_trunc('month', NOW()))
		FROM tenants t WHERE t.id = $1`, p.TenantID).Scan(&planID, &members, &apiCalls)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	plan, ok := findPlan(planID)
	if !ok {
		plan, _ = findPlan("free")
	}
	writeJSONv1(w, http.StatusOK, []usageJSON{
		usageItem("Team members", "users", members, plan.Limits.MaxUsers),
		usageItem("API calls", "calls this month", apiCalls, plan.Limits.MaxAPICalls),
	})
}
