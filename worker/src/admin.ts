import { fail, json } from './lib'
import { type Ctx, type UserRow, db, userJSON, userSelect } from './core'
import { PLANS, currentSubscription, findPlan, isYearly, requireTenant, settlePlans } from './billing'
import { tenantJSON, tenantSelect } from './tenants'

const DAY = 24 * 3600 * 1000

// ==================== Tenant dashboard ====================

function activityType(action: string): string {
  if (action === 'member.invited') return 'member_invited'
  if (action === 'user.registered' || action === 'member.joined') return 'user_joined'
  if (action.startsWith('billing.')) return 'plan_upgraded'
  return 'settings_changed'
}

function activityText(action: string, resourceId: string, v: Record<string, unknown>): string {
  const s = (k: string) => (typeof v[k] === 'string' ? (v[k] as string) : '')
  switch (action) {
    case 'member.invited': return `Invited ${s('email')} as ${s('role')}`
    case 'member.joined': return `Joined the team as ${s('role')}`
    case 'invitation.withdrawn': return `Withdrew the invitation for ${s('email')}`
    case 'member.removed': return 'Removed a member'
    case 'member.role_changed': return `Changed a member's role to ${s('role')}`
    case 'billing.plan_changed': return `Changed plan to ${resourceId}`
    case 'billing.canceled': return 'Scheduled subscription cancellation'
    case 'billing.resumed': return 'Resumed subscription'
    case 'tenant.created': return 'Created the workspace'
    case 'tenant.updated': return 'Updated workspace settings'
    case 'tenant.suspended': return 'Workspace suspended by an administrator'
    case 'tenant.active': return 'Workspace reactivated by an administrator'
    case 'user.registered': return 'Joined CloudHive'
    case 'user.mfa_enabled': return 'Enabled two-factor authentication'
    case 'user.mfa_disabled': return 'Disabled two-factor authentication'
    case 'user.password_changed': return 'Changed password'
  }
  return action
}

export async function tenantDashboard(c: Ctx) {
  const tenantId = await requireTenant(c)
  const since = new Date(Date.now() - 30 * DAY).toISOString()
  const [stats, activity] = await db(c).batch<Record<string, unknown>>([
    db(c)
      .prepare(`SELECT t.plan,
          (SELECT COUNT(*) FROM tenant_members m JOIN users u ON u.id = m.user_id WHERE m.tenant_id = t.id AND u.status = 'active') AS members,
          (SELECT COUNT(*) FROM tenant_members m JOIN users u ON u.id = m.user_id WHERE m.tenant_id = t.id AND u.last_login_at > ?2) AS active,
          (SELECT COUNT(*) FROM tenant_members m JOIN users u ON u.id = m.user_id WHERE m.tenant_id = t.id AND u.status = 'invited')
            + (SELECT COUNT(*) FROM invitations i WHERE i.tenant_id = t.id) AS pending
        FROM tenants t WHERE t.id = ?1`)
      .bind(tenantId, since),
    db(c)
      .prepare(`SELECT l.id, l.action, COALESCE(l.resource_id, '') AS resource_id, COALESCE(l.new_values, '{}') AS new_values,
          COALESCE(NULLIF(TRIM(COALESCE(u.first_name, '') || ' ' || COALESCE(u.last_name, '')), ''), u.email, 'Deleted user') AS actor,
          l.created_at
        FROM audit_logs l LEFT JOIN users u ON u.id = l.user_id
        WHERE l.tenant_id = ? AND l.action <> 'user.login'
        ORDER BY l.created_at DESC LIMIT 8`)
      .bind(tenantId),
  ])
  const s = stats.results[0] ?? {}
  const plan = findPlan(String(s.plan ?? 'free')) ?? PLANS[0]
  const sub = await currentSubscription(c, tenantId)
  const monthly = sub && isYearly(sub.currentPeriodStart, sub.currentPeriodEnd) ? Math.floor(plan.yearlyPrice / 12) : plan.monthlyPrice
  return json({
    plan,
    members: s.members ?? 0,
    activeMembers: s.active ?? 0,
    pendingInvites: s.pending ?? 0,
    monthlyCost: monthly,
    activity: activity.results.map((r) => {
      let nv: Record<string, unknown> = {}
      try {
        nv = JSON.parse(String(r.new_values)) ?? {}
      } catch {
        /* ignore */
      }
      return {
        id: r.id,
        type: activityType(String(r.action)),
        description: activityText(String(r.action), String(r.resource_id), nv),
        actor: r.actor,
        timestamp: r.created_at,
      }
    }),
  })
}

// ==================== Platform admin ====================

function requirePlatformAdmin(c: Ctx) {
  if (!c.p.isPlatformAdmin) fail(403, 'FORBIDDEN', 'platform admin only')
}

const growth = (nowV: number, before: number): number | null =>
  before === 0 ? null : Math.round(((nowV - before) / before) * 1000) / 10

interface SubSnap {
  tenant_id: string
  plan: string
  current_period_start: string | null
  current_period_end: string | null
  created_at: string
  canceled_at: string | null
}

/** Monthly revenue (cents) and paying tenants of subscriptions live at time `at`. */
function mrrAt(subs: SubSnap[], at: string): { cents: number; tenants: Set<string> } {
  let cents = 0
  const tenants = new Set<string>()
  for (const s of subs) {
    if (s.created_at > at || (s.canceled_at !== null && s.canceled_at <= at)) continue
    const plan = findPlan(s.plan)
    if (!plan) continue
    tenants.add(s.tenant_id)
    cents += isYearly(s.current_period_start, s.current_period_end) ? Math.floor(plan.yearlyPrice / 12) : plan.monthlyPrice
  }
  return { cents, tenants }
}

export async function adminStats(c: Ctx) {
  requirePlatformAdmin(c)
  await settlePlans(c)
  const nowIso = new Date().toISOString()
  const monthAgo = new Date(Date.now() - 30 * DAY).toISOString()
  const t0 = Date.now()
  const [counts, subs, recent] = await db(c).batch<Record<string, unknown>>([
    db(c)
      .prepare(`SELECT
          (SELECT COUNT(*) FROM users WHERE status = 'active') AS users,
          (SELECT COUNT(*) FROM users WHERE status = 'active' AND created_at <= ?1) AS users_before,
          (SELECT COUNT(*) FROM users WHERE last_login_at > ?1) AS active30,
          (SELECT COUNT(*) FROM tenants WHERE status = 'active') AS tenants_active,
          (SELECT COUNT(*) FROM tenants) AS tenants_total,
          (SELECT COUNT(*) FROM tenants WHERE status = 'active' AND created_at <= ?1) AS tenants_before`)
      .bind(monthAgo),
    db(c).prepare(`SELECT tenant_id, plan, current_period_start, current_period_end, created_at, canceled_at FROM subscriptions`),
    db(c).prepare(`${tenantSelect} ORDER BY t.created_at DESC LIMIT 10`),
  ])
  const dbLatency = Date.now() - t0
  const k = counts.results[0] as Record<string, number>
  const snaps = subs.results as unknown as SubSnap[]
  const mNow = mrrAt(snaps, nowIso)
  const mBefore = mrrAt(snaps, monthAgo)
  const churned = [...mBefore.tenants].filter((t) => !mNow.tenants.has(t)).length
  const churn = mBefore.tenants.size ? Math.round((churned / mBefore.tenants.size) * 1000) / 10 : 0

  return json({
    totalUsers: k.users,
    activeUsers: k.active30,
    totalTenants: k.tenants_total,
    activeTenants: k.tenants_active,
    mrr: mNow.cents,
    userGrowth: growth(k.users, k.users_before),
    tenantGrowth: growth(k.tenants_active, k.tenants_before),
    mrrGrowth: growth(mNow.cents, mBefore.cents),
    churnRate: churn,
    recentTenants: recent.results.map((r) => tenantJSON(r as never)),
    health: [
      { name: 'API Server', status: 'healthy', latencyMs: 0 },
      { name: 'D1 Database', status: dbLatency > 500 ? 'degraded' : 'healthy', latencyMs: dbLatency },
    ],
  })
}

export async function adminUsers(c: Ctx) {
  requirePlatformAdmin(c)
  const [users, roles] = await db(c).batch<Record<string, unknown>>([
    db(c).prepare(`SELECT * FROM (${userSelect}) ORDER BY created_at DESC LIMIT 1000`),
    // Highest role of each user across tenants.
    db(c).prepare(`SELECT user_id, role, tenant_id FROM (
        SELECT user_id, role, tenant_id, ROW_NUMBER() OVER (PARTITION BY user_id ORDER BY
          CASE role WHEN 'owner' THEN 0 WHEN 'admin' THEN 1 WHEN 'member' THEN 2 ELSE 3 END, joined_at) AS rn
        FROM tenant_members) WHERE rn = 1`),
  ])
  const byUser = new Map(roles.results.map((r) => [String(r.user_id), r]))
  return json(
    users.results.map((u) => {
      const m = byUser.get(String(u.id))
      return userJSON(u as unknown as UserRow, String(m?.tenant_id ?? ''), String(m?.role ?? ''))
    }),
  )
}

export async function adminAudit(c: Ctx) {
  requirePlatformAdmin(c)
  const rows = await db(c)
    .prepare(`SELECT l.id,
        COALESCE(NULLIF(TRIM(COALESCE(u.first_name, '') || ' ' || COALESCE(u.last_name, '')), ''), u.email, 'Deleted user') AS actor,
        COALESCE(u.email, '') AS actor_email, l.action, l.resource, COALESCE(l.resource_id, '') AS resource_id,
        COALESCE(l.new_values, '{}') AS new_values, COALESCE(l.ip_address, '') AS ip, COALESCE(l.user_agent, '') AS ua, l.created_at
      FROM audit_logs l LEFT JOIN users u ON u.id = l.user_id
      ORDER BY l.created_at DESC LIMIT 500`)
    .all<Record<string, string>>()
  return json(
    rows.results.map((r) => {
      let details: Record<string, unknown> = {}
      try {
        details = JSON.parse(r.new_values) ?? {}
      } catch {
        /* ignore */
      }
      return {
        id: r.id,
        actor: r.actor,
        actorEmail: r.actor_email,
        action: r.action,
        resource: r.resource,
        resourceId: r.resource_id,
        details,
        ipAddress: r.ip,
        userAgent: r.ua,
        timestamp: r.created_at,
      }
    }),
  )
}
