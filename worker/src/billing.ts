import { body, fail, json, now, pageParams, paginated, str, validation } from './lib'
import { type Ctx, auditStmt, db, refuseSuspended } from './core'
import { addMonths } from './months'

export interface Plan {
  id: string
  name: string
  tier: string
  description: string
  monthlyPrice: number // cents
  yearlyPrice: number // cents
  features: string[]
  limits: { maxUsers: number; maxStorage: number; maxApiCalls: number; maxProjects: number } // -1 = unlimited
  isPopular?: boolean
}

export const PLANS: Plan[] = [
  { id: 'free', name: 'Free', tier: 'free', description: 'For individuals and small projects', monthlyPrice: 0, yearlyPrice: 0,
    features: ['Up to 5 users', '1 GB storage', '1,000 API calls/mo'],
    limits: { maxUsers: 5, maxStorage: 1, maxApiCalls: 1000, maxProjects: 3 } },
  { id: 'starter', name: 'Starter', tier: 'starter', description: 'For growing teams', monthlyPrice: 2900, yearlyPrice: 29000,
    features: ['Up to 25 users', '10 GB storage', '50,000 API calls/mo'],
    limits: { maxUsers: 25, maxStorage: 10, maxApiCalls: 50000, maxProjects: 20 }, isPopular: true },
  { id: 'pro', name: 'Professional', tier: 'professional', description: 'For scaling businesses', monthlyPrice: 9900, yearlyPrice: 99000,
    features: ['Unlimited users', '100 GB storage', '500,000 API calls/mo'],
    limits: { maxUsers: -1, maxStorage: 100, maxApiCalls: 500000, maxProjects: -1 } },
  { id: 'enterprise', name: 'Enterprise', tier: 'enterprise', description: 'For large organizations', monthlyPrice: 29900, yearlyPrice: 299000,
    features: ['Unlimited users', 'Unlimited storage', 'Unlimited API calls'],
    limits: { maxUsers: -1, maxStorage: -1, maxApiCalls: -1, maxProjects: -1 } },
]

export const findPlan = (id: string): Plan | undefined => PLANS.find((p) => p.id === id)

const LIVE = `status IN ('active','trialing','past_due')`
const YEARLY_MS = 40 * 24 * 3600 * 1000 // billing cycle is not stored: a period > 40 days is yearly

interface SubRow {
  id: string
  plan: string
  status: string
  current_period_start: string | null
  current_period_end: string | null
  cancel_at_period_end: number
}

export const isYearly = (start: string | null, end: string | null): boolean =>
  !!start && !!end && Date.parse(end) - Date.parse(start) > YEARLY_MS

/**
 * Brings plans up to date before they are read; there is no payment provider that would do it.
 * Canceled plans whose period is over fall back to Free, everywhere. The other plans of the given
 * organization renew: their period moves on, counted from the day the plan was chosen.
 */
export async function settlePlans(c: Ctx, tenantId?: string): Promise<void> {
  const ts = now()
  const over = `${LIVE} AND current_period_end <= ?1`
  const due = await db(c)
    .prepare(
      `SELECT id, current_period_start, current_period_end, cancel_at_period_end, created_at FROM subscriptions
       WHERE ${over} AND (cancel_at_period_end = 1 OR tenant_id = ?2)`,
    )
    .bind(ts, tenantId ?? '')
    .all<SubRow & { created_at: string }>()
  if (!due.results.length) return

  const ended = `${over} AND cancel_at_period_end = 1`
  const renewed = due.results.filter((s) => !s.cancel_at_period_end).map((s) => {
    const first = new Date(s.created_at)
    const step = isYearly(s.current_period_start, s.current_period_end) ? 12 : 1
    let n = step
    while (addMonths(first, n).toISOString() <= ts) n += step
    return db(c)
      .prepare(`UPDATE subscriptions SET current_period_start = ?, current_period_end = ? WHERE id = ? AND ${LIVE} AND cancel_at_period_end = 0`)
      .bind(addMonths(first, n - step).toISOString(), addMonths(first, n).toISOString(), s.id)
  })
  await db(c).batch([
    db(c).prepare(`UPDATE tenants SET plan = 'free', updated_at = ?1 WHERE id IN (SELECT tenant_id FROM subscriptions WHERE ${ended})`).bind(ts),
    db(c).prepare(`UPDATE subscriptions SET status = 'canceled', canceled_at = current_period_end WHERE ${ended}`).bind(ts),
    ...renewed,
  ])
}

export async function currentSubscription(c: Ctx, tenantId: string) {
  const s = await db(c)
    .prepare(`SELECT id, plan, status, current_period_start, current_period_end, cancel_at_period_end
              FROM subscriptions WHERE tenant_id = ? AND ${LIVE} ORDER BY created_at DESC LIMIT 1`)
    .bind(tenantId)
    .first<SubRow>()
  if (!s) return null // free plan
  return {
    id: s.id,
    tenantId,
    planId: s.plan,
    plan: findPlan(s.plan),
    status: s.status,
    currentPeriodStart: s.current_period_start,
    currentPeriodEnd: s.current_period_end,
    cancelAtPeriodEnd: s.cancel_at_period_end === 1,
  }
}

/** The caller's current tenant, which must not be suspended. */
export async function requireTenant(c: Ctx): Promise<string> {
  if (!c.p.tenantId) fail(400, 'NO_TENANT', 'you do not belong to an organization')
  refuseSuspended(c, c.p.tenantSuspended)
  await settlePlans(c, c.p.tenantId)
  return c.p.tenantId
}

async function requireBillingManager(c: Ctx): Promise<string> {
  const t = await requireTenant(c)
  if (c.p.tenantRole !== 'owner' && c.p.tenantRole !== 'admin' && !c.p.isPlatformAdmin) {
    fail(403, 'FORBIDDEN', 'only owners and admins can manage billing')
  }
  return t
}

export const listPlans = () => json(PLANS)

export async function getSubscription(c: Ctx) {
  return json(await currentSubscription(c, await requireTenant(c)))
}

export async function subscribe(c: Ctx) {
  const tenantId = await requireBillingManager(c)
  const b = await body<Record<string, unknown>>(c.req)
  const plan = findPlan(str(b.planId))
  if (!plan) validation({ planId: ['unknown plan'] })
  const cycle = str(b.billingCycle) === 'yearly' ? 'yearly' : 'monthly'
  if (plan!.monthlyPrice > 0 && c.env.BILLING_PROVIDER !== 'local') {
    fail(501, 'PAYMENTS_NOT_CONFIGURED', 'paid plans need a payment provider; none is configured on this server')
  }
  const ts = now()
  const stmts = [
    db(c).prepare(`UPDATE subscriptions SET status = 'canceled', canceled_at = ? WHERE tenant_id = ? AND ${LIVE}`).bind(ts, tenantId),
  ]
  if (plan!.monthlyPrice > 0) {
    const end = addMonths(new Date(ts), cycle === 'yearly' ? 12 : 1)
    stmts.push(
      db(c)
        .prepare(`INSERT INTO subscriptions (id, tenant_id, plan, status, current_period_start, current_period_end, created_at)
                  VALUES (?, ?, ?, 'active', ?, ?, ?)`)
        .bind(crypto.randomUUID(), tenantId, plan!.id, ts, end.toISOString(), ts),
    )
  }
  stmts.push(
    db(c).prepare('UPDATE tenants SET plan = ?, updated_at = ? WHERE id = ?').bind(plan!.id, ts, tenantId),
    auditStmt(c, tenantId, c.p.userId, 'billing.plan_changed', 'subscription', plan!.id, { planId: plan!.id, billingCycle: cycle }),
  )
  await db(c).batch(stmts)
  return getSubscription(c)
}

async function setCancel(c: Ctx, cancel: boolean) {
  const tenantId = await requireBillingManager(c)
  const [r] = await db(c).batch([
    db(c).prepare(`UPDATE subscriptions SET cancel_at_period_end = ? WHERE tenant_id = ? AND ${LIVE}`).bind(cancel ? 1 : 0, tenantId),
  ])
  if (r.meta.changes === 0) fail(404, 'NO_SUBSCRIPTION', 'there is no paid subscription')
  await auditStmt(c, tenantId, c.p.userId, cancel ? 'billing.canceled' : 'billing.resumed', 'subscription', '').run()
  return getSubscription(c)
}

export const cancelSubscription = (c: Ctx) => setCancel(c, true)
export const resumeSubscription = (c: Ctx) => setCancel(c, false)

export async function listInvoices(c: Ctx) {
  const tenantId = await requireTenant(c)
  const { page, size } = pageParams(c.url)
  const [count, rows] = await db(c).batch<Record<string, unknown>>([
    db(c).prepare('SELECT COUNT(*) AS n FROM invoices WHERE tenant_id = ?').bind(tenantId),
    db(c)
      .prepare(`SELECT id, amount_cents, currency, status, paid_at, due_date, invoice_url, created_at
                FROM invoices WHERE tenant_id = ? ORDER BY created_at DESC LIMIT ? OFFSET ?`)
      .bind(tenantId, size, (page - 1) * size),
  ])
  const data = rows.results.map((r) => ({
    id: r.id,
    number: `INV-${String(r.id).slice(0, 8)}`,
    tenantId,
    amount: r.amount_cents,
    currency: r.currency,
    status: r.status,
    paidAt: r.paid_at ?? undefined,
    dueDate: r.due_date ?? undefined,
    pdfUrl: r.invoice_url ?? undefined,
    createdAt: r.created_at,
  }))
  return json(paginated(data, Number(count.results[0]?.n ?? 0), page, size))
}

const usageItem = (metric: string, unit: string, current: number, limit: number) => ({
  metric,
  unit,
  current,
  limit,
  percentage: limit > 0 ? (current * 100) / limit : 0,
})

export async function getUsage(c: Ctx) {
  const tenantId = await requireTenant(c)
  const monthStart = new Date()
  monthStart.setUTCDate(1)
  monthStart.setUTCHours(0, 0, 0, 0)
  const r = await db(c)
    .prepare(`SELECT t.plan,
                (SELECT COUNT(*) FROM current_members m WHERE m.tenant_id = t.id) AS members,
                (SELECT COALESCE(SUM(quantity), 0) FROM usage_records u
                  WHERE u.tenant_id = t.id AND u.metric = 'api_calls' AND u.recorded_at >= ?2) AS api_calls
              FROM tenants t WHERE t.id = ?1`)
    .bind(tenantId, monthStart.toISOString())
    .first<{ plan: string; members: number; api_calls: number }>()
  const plan = findPlan(r?.plan ?? 'free') ?? PLANS[0]
  return json([
    usageItem('Team members', 'users', r?.members ?? 0, plan.limits.maxUsers),
    usageItem('API calls', 'calls this month', r?.api_calls ?? 0, plan.limits.maxApiCalls),
  ])
}
