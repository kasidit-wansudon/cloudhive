package main

import (
	"context"
	"net/http"
	"time"
)

// healthCheck reports one dependency's status for the admin dashboard.
type healthCheck struct {
	Name      string `json:"name"`
	Status    string `json:"status"` // healthy | degraded | down
	LatencyMs int64  `json:"latencyMs"`
	Error     string `json:"error,omitempty"`
}

// probe times a dependency check: slow answers are "degraded", errors are "down".
func probe(name string, fn func() error) healthCheck {
	start := time.Now()
	err := fn()
	h := healthCheck{Name: name, Status: "healthy", LatencyMs: time.Since(start).Milliseconds()}
	if err != nil {
		h.Status, h.Error = "down", err.Error()
	} else if h.LatencyMs > 500 {
		h.Status = "degraded"
	}
	return h
}

func requirePlatformAdmin(w http.ResponseWriter, p *principal) bool {
	if !p.IsPlatformAdmin {
		writeErr(w, http.StatusForbidden, "FORBIDDEN", "platform admin only")
		return false
	}
	return true
}

// growth returns the percent change from before to now, or nil when there is no base.
func growth(now, before float64) *float64 {
	if before == 0 {
		return nil
	}
	g := float64(int((now-before)/before*1000+0.5)) / 10
	return &g
}

// mrrSQL sums monthly revenue (cents) of subscriptions live at time $1.
// Billing cycle is not stored, so a period longer than ~40 days counts as yearly.
const mrrSQL = `
	SELECT plan, (current_period_end - current_period_start) > INTERVAL '40 days'
	FROM subscriptions
	WHERE created_at <= $1 AND (canceled_at IS NULL OR canceled_at > $1)
	  AND status IN ('active','trialing','past_due','canceled')`

func (a *v1API) mrrAt(ctx context.Context, at time.Time) (cents int64, subs int64, err error) {
	rows, err := a.db.Query(ctx, mrrSQL, at)
	if err != nil {
		return 0, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var planID string
		var yearly *bool
		if err := rows.Scan(&planID, &yearly); err != nil {
			return 0, 0, err
		}
		plan, ok := findPlan(planID)
		if !ok {
			continue
		}
		subs++
		if yearly != nil && *yearly {
			cents += int64(plan.YearlyPrice / 12)
		} else {
			cents += int64(plan.MonthlyPrice)
		}
	}
	return cents, subs, rows.Err()
}

// ==================== Tenant dashboard ====================

type activityJSON struct {
	ID          string    `json:"id"`
	Type        string    `json:"type"`
	Description string    `json:"description"`
	Actor       string    `json:"actor"`
	Timestamp   time.Time `json:"timestamp"`
}

// activityType maps audit actions to the icon groups the dashboard knows.
func activityType(action string) string {
	switch action {
	case "member.invited":
		return "member_invited"
	case "user.registered", "user.login", "member.joined":
		return "user_joined"
	case "billing.plan_changed", "billing.canceled", "billing.resumed":
		return "plan_upgraded"
	default:
		return "settings_changed"
	}
}

func activityText(action, resourceID string, newValues map[string]any) string {
	str := func(k string) string { s, _ := newValues[k].(string); return s }
	switch action {
	case "member.invited":
		return "Invited " + str("email") + " as " + str("role")
	case "member.joined":
		return "Joined the team as " + str("role")
	case "invitation.withdrawn":
		return "Withdrew the invitation for " + str("email")
	case "member.removed":
		return "Removed a member"
	case "member.role_changed":
		return "Changed a member's role to " + str("role")
	case "billing.plan_changed":
		return "Changed plan to " + resourceID
	case "billing.canceled":
		return "Scheduled subscription cancellation"
	case "billing.resumed":
		return "Resumed subscription"
	case "tenant.created":
		return "Created the workspace"
	case "tenant.updated":
		return "Updated workspace settings"
	case "user.registered":
		return "Joined CloudHive"
	case "user.login":
		return "Signed in"
	case "user.mfa_enabled":
		return "Enabled two-factor authentication"
	case "user.mfa_disabled":
		return "Disabled two-factor authentication"
	case "user.password_changed":
		return "Changed password"
	case "tenant.suspended":
		return "Workspace suspended by an administrator"
	case "tenant.active":
		return "Workspace reactivated by an administrator"
	}
	return action
}

func (a *v1API) tenantDashboard(w http.ResponseWriter, r *http.Request, p *principal) {
	if !a.requireTenant(w, r, p) {
		return
	}
	ctx := r.Context()
	var planID string
	var members, active30, pending int64
	err := a.db.QueryRow(ctx, `
		SELECT t.plan,
		  (SELECT COUNT(*) FROM tenant_members m JOIN users u ON u.id = m.user_id WHERE m.tenant_id = t.id AND u.status = 'active'),
		  (SELECT COUNT(*) FROM tenant_members m JOIN users u ON u.id = m.user_id WHERE m.tenant_id = t.id AND u.last_login_at > NOW() - INTERVAL '30 days'),
		  (SELECT COUNT(*) FROM tenant_members m JOIN users u ON u.id = m.user_id WHERE m.tenant_id = t.id AND u.status = 'invited')
		    + (SELECT COUNT(*) FROM invitations i WHERE i.tenant_id = t.id)
		FROM tenants t WHERE t.id = $1`, p.TenantID).Scan(&planID, &members, &active30, &pending)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	plan, _ := findPlan(planID)
	monthly := int64(plan.MonthlyPrice)
	if s, err := a.currentSubscription(r, p.TenantID); err == nil && s != nil &&
		s.CurrentPeriodEnd.Sub(s.CurrentPeriodStart) > 40*24*time.Hour {
		monthly = int64(plan.YearlyPrice / 12)
	}

	rows, err := a.db.Query(ctx, `
		SELECT l.id, l.action, COALESCE(l.resource_id, ''), COALESCE(l.new_values, '{}'::jsonb),
		       COALESCE(NULLIF(TRIM(CONCAT(u.first_name, ' ', u.last_name)), ''), u.email, 'Deleted user'), l.created_at
		FROM audit_logs l LEFT JOIN users u ON u.id = l.user_id
		WHERE l.tenant_id = $1 AND l.action <> 'user.login'
		ORDER BY l.created_at DESC LIMIT 8`, p.TenantID)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	defer rows.Close()
	activity := []activityJSON{}
	for rows.Next() {
		var act activityJSON
		var action, resID string
		var nv map[string]any
		if err := rows.Scan(&act.ID, &action, &resID, &nv, &act.Actor, &act.Timestamp); err != nil {
			a.internal(w, r, err)
			return
		}
		act.Type = activityType(action)
		act.Description = activityText(action, resID, nv)
		activity = append(activity, act)
	}
	writeJSONv1(w, http.StatusOK, map[string]any{
		"plan":           plan,
		"members":        members,
		"activeMembers":  active30,
		"pendingInvites": pending,
		"monthlyCost":    monthly,
		"activity":       activity,
	})
}

// ==================== Platform admin ====================

func (a *v1API) adminStats(w http.ResponseWriter, r *http.Request, p *principal) {
	if !requirePlatformAdmin(w, p) {
		return
	}
	ctx := r.Context()
	if err := a.settlePlans(ctx, ""); err != nil {
		a.internal(w, r, err)
		return
	}
	monthAgo := time.Now().AddDate(0, 0, -30)

	var users, usersBefore, active30, tenantsActive, tenantsTotal, tenantsBefore int64
	err := a.db.QueryRow(ctx, `
		SELECT
		  (SELECT COUNT(*) FROM users WHERE status = 'active'),
		  (SELECT COUNT(*) FROM users WHERE status = 'active' AND created_at <= $1),
		  (SELECT COUNT(*) FROM users WHERE last_login_at > $1),
		  (SELECT COUNT(*) FROM tenants WHERE status = 'active'),
		  (SELECT COUNT(*) FROM tenants),
		  (SELECT COUNT(*) FROM tenants WHERE status = 'active' AND created_at <= $1)`, monthAgo,
	).Scan(&users, &usersBefore, &active30, &tenantsActive, &tenantsTotal, &tenantsBefore)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	mrrNow, _, err := a.mrrAt(ctx, time.Now())
	if err != nil {
		a.internal(w, r, err)
		return
	}
	mrrBefore, subsBefore, err := a.mrrAt(ctx, monthAgo)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	var churned int64
	if err := a.db.QueryRow(ctx, `
		SELECT COUNT(DISTINCT s.tenant_id) FROM subscriptions s
		WHERE s.created_at <= $1 AND (s.canceled_at IS NULL OR s.canceled_at > $1)
		  AND NOT EXISTS (SELECT 1 FROM subscriptions n WHERE n.tenant_id = s.tenant_id
		                  AND n.status IN ('active','trialing','past_due'))`, monthAgo).Scan(&churned); err != nil {
		a.internal(w, r, err)
		return
	}
	var churn float64
	if subsBefore > 0 {
		churn = float64(int(float64(churned)/float64(subsBefore)*1000+0.5)) / 10
	}

	// Recent tenants for the overview table.
	trows, err := a.db.Query(ctx, tenantSelect+` ORDER BY t.created_at DESC LIMIT 10`)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	recent := []*tenantJSON{}
	for trows.Next() {
		t, err := scanTenant(trows)
		if err != nil {
			trows.Close()
			a.internal(w, r, err)
			return
		}
		recent = append(recent, t)
	}
	trows.Close()

	var health []healthCheck
	if a.health != nil {
		health = a.health(ctx)
	}

	writeJSONv1(w, http.StatusOK, map[string]any{
		"totalUsers":    users,
		"activeUsers":   active30,
		"totalTenants":  tenantsTotal,
		"activeTenants": tenantsActive,
		"mrr":           mrrNow,
		"userGrowth":    growth(float64(users), float64(usersBefore)),
		"tenantGrowth":  growth(float64(tenantsActive), float64(tenantsBefore)),
		"mrrGrowth":     growth(float64(mrrNow), float64(mrrBefore)),
		"churnRate":     churn,
		"recentTenants": recent,
		"health":        health,
	})
}

func (a *v1API) adminUsers(w http.ResponseWriter, r *http.Request, p *principal) {
	if !requirePlatformAdmin(w, p) {
		return
	}
	// Role shown per user: platform admin, else their highest role in any tenant.
	rows, err := a.db.Query(r.Context(), userSelect+`
		ORDER BY u.created_at DESC LIMIT 1000`)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	type urow struct {
		u       *userJSON
		isAdmin bool
	}
	var list []urow
	for rows.Next() {
		u, isAdmin, err := scanUser(rows)
		if err != nil {
			rows.Close()
			a.internal(w, r, err)
			return
		}
		list = append(list, urow{u, isAdmin})
	}
	rows.Close()

	roles := map[string]struct{ role, tenant string }{}
	mrows, err := a.db.Query(r.Context(), `
		SELECT DISTINCT ON (user_id) user_id, role, tenant_id FROM tenant_members
		ORDER BY user_id, CASE role WHEN 'owner' THEN 0 WHEN 'admin' THEN 1 WHEN 'member' THEN 2 ELSE 3 END, joined_at`)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	for mrows.Next() {
		var uid, role, tid string
		if err := mrows.Scan(&uid, &role, &tid); err != nil {
			mrows.Close()
			a.internal(w, r, err)
			return
		}
		roles[uid] = struct{ role, tenant string }{role, tid}
	}
	mrows.Close()

	out := make([]*userJSON, 0, len(list))
	for _, x := range list {
		m := roles[x.u.ID]
		x.u.Role, x.u.TenantID = m.role, m.tenant
		if x.u.Role == "" {
			x.u.Role = "member"
		}
		if x.isAdmin {
			x.u.Role = "super_admin"
		}
		out = append(out, x.u)
	}
	writeJSONv1(w, http.StatusOK, out)
}

type auditJSON struct {
	ID         string         `json:"id"`
	Actor      string         `json:"actor"`
	ActorEmail string         `json:"actorEmail"`
	Action     string         `json:"action"`
	Resource   string         `json:"resource"`
	ResourceID string         `json:"resourceId"`
	Details    map[string]any `json:"details"`
	IPAddress  string         `json:"ipAddress"`
	UserAgent  string         `json:"userAgent"`
	Timestamp  time.Time      `json:"timestamp"`
}

func (a *v1API) adminAudit(w http.ResponseWriter, r *http.Request, p *principal) {
	if !requirePlatformAdmin(w, p) {
		return
	}
	rows, err := a.db.Query(r.Context(), `
		SELECT l.id, COALESCE(NULLIF(TRIM(CONCAT(u.first_name, ' ', u.last_name)), ''), 'Deleted user'), COALESCE(u.email, ''),
		       l.action, l.resource, COALESCE(l.resource_id, ''), COALESCE(l.new_values, '{}'::jsonb),
		       COALESCE(host(l.ip_address), ''), COALESCE(l.user_agent, ''), l.created_at
		FROM audit_logs l LEFT JOIN users u ON u.id = l.user_id
		ORDER BY l.created_at DESC LIMIT 500`)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	defer rows.Close()
	out := []auditJSON{}
	for rows.Next() {
		var e auditJSON
		if err := rows.Scan(&e.ID, &e.Actor, &e.ActorEmail, &e.Action, &e.Resource, &e.ResourceID,
			&e.Details, &e.IPAddress, &e.UserAgent, &e.Timestamp); err != nil {
			a.internal(w, r, err)
			return
		}
		out = append(out, e)
	}
	writeJSONv1(w, http.StatusOK, out)
}
