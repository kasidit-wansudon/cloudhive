import { body, fail, isUUID, isUniqueViolation, json, noContent, now, pageParams, paginated, slugRe, str, validEmail, validation } from './lib'
import { type Ctx, audit, auditStmt, db, loadUser, memberRole } from './core'
import { findPlan } from './billing'

interface TenantRow {
  id: string
  name: string
  slug: string
  plan: string
  status: string
  settings: string
  created_at: string
  updated_at: string
  owner_id: string | null
  user_count: number
}

export const tenantSelect = `SELECT t.id, t.name, t.slug, t.plan, t.status, t.settings, t.created_at, t.updated_at,
  (SELECT m.user_id FROM tenant_members m WHERE m.tenant_id = t.id AND m.role = 'owner' ORDER BY m.joined_at LIMIT 1) AS owner_id,
  (SELECT COUNT(*) FROM tenant_members m WHERE m.tenant_id = t.id) AS user_count
  FROM tenants t`

export function tenantJSON(t: TenantRow) {
  let settings: Record<string, unknown> = {}
  try {
    settings = JSON.parse(t.settings) ?? {}
  } catch {
    /* keep empty */
  }
  return {
    id: t.id,
    name: t.name,
    slug: t.slug,
    plan: t.plan,
    status: t.status,
    ownerId: t.owner_id ?? '',
    logoUrl: typeof settings.logoUrl === 'string' ? settings.logoUrl : undefined,
    settings,
    userCount: t.user_count,
    createdAt: t.created_at,
    updatedAt: t.updated_at,
  }
}

const ROLES = new Set(['owner', 'admin', 'member', 'viewer'])

/** Resolves the caller's role in tenant {id}; platform admins pass as "platform". */
async function tenantAccess(c: Ctx, ...allowed: string[]): Promise<{ id: string; role: string }> {
  const id = c.params.id
  if (!isUUID(id)) fail(404, 'NOT_FOUND', 'tenant not found')
  const role = await memberRole(c, id, c.p.userId)
  if (!role) {
    if (c.p.isPlatformAdmin) return { id, role: 'platform' }
    fail(404, 'NOT_FOUND', 'tenant not found')
  }
  if (c.p.isPlatformAdmin || !allowed.length || allowed.includes(role!)) return { id, role: role! }
  return fail(403, 'FORBIDDEN', 'your role does not allow this action')
}

async function tenantResponse(c: Ctx, id: string, status = 200) {
  const t = await db(c).prepare(`${tenantSelect} WHERE t.id = ?`).bind(id).first<TenantRow>()
  if (!t) fail(404, 'NOT_FOUND', 'tenant not found')
  return json(tenantJSON(t!), status)
}

export async function listTenants(c: Ctx) {
  const { page, size } = pageParams(c.url)
  const search = `%${(c.url.searchParams.get('search') ?? '').trim().toLowerCase()}%`
  let where = ' WHERE (LOWER(t.name) LIKE ?1 OR t.slug LIKE ?1)'
  const args: unknown[] = [search]
  if (!c.p.isPlatformAdmin) {
    where += ' AND EXISTS (SELECT 1 FROM tenant_members m WHERE m.tenant_id = t.id AND m.user_id = ?2)'
    args.push(c.p.userId)
  }
  const n = args.length
  const [count, rows] = await db(c).batch<{ n?: number } & TenantRow>([
    db(c).prepare(`SELECT COUNT(*) AS n FROM tenants t${where}`).bind(...args),
    db(c)
      .prepare(`${tenantSelect}${where} ORDER BY t.created_at DESC LIMIT ?${n + 1} OFFSET ?${n + 2}`)
      .bind(...args, size, (page - 1) * size),
  ])
  return json(paginated(rows.results.map(tenantJSON), count.results[0]?.n ?? 0, page, size))
}

export async function getTenant(c: Ctx) {
  const { id } = await tenantAccess(c)
  return tenantResponse(c, id)
}

export async function createTenant(c: Ctx) {
  const b = await body<Record<string, unknown>>(c.req)
  const name = str(b.name).trim()
  const slug = str(b.slug).trim().toLowerCase()
  const errs: Record<string, string[]> = {}
  if (!name) errs.name = ['name is required']
  if (!slugRe.test(slug)) errs.slug = ['slug must be 3-50 chars: lowercase letters, digits, dashes']
  if (Object.keys(errs).length) validation(errs)
  const id = crypto.randomUUID()
  const ts = now()
  try {
    await db(c).batch([
      db(c).prepare('INSERT INTO tenants (id, name, slug, created_at, updated_at) VALUES (?, ?, ?, ?, ?)').bind(id, name, slug, ts, ts),
      db(c).prepare(`INSERT INTO tenant_members (tenant_id, user_id, role, joined_at) VALUES (?, ?, 'owner', ?)`).bind(id, c.p.userId, ts),
      auditStmt(c, id, c.p.userId, 'tenant.created', 'tenant', id, { name, slug }),
    ])
  } catch (e) {
    if (isUniqueViolation(e)) validation({ slug: ['this slug is already taken'] })
    throw e
  }
  return tenantResponse(c, id, 201)
}

export async function updateTenant(c: Ctx) {
  const { id } = await tenantAccess(c, 'owner', 'admin')
  const b = await body<Record<string, unknown>>(c.req)
  const stmts: D1PreparedStatement[] = []
  if (b.name !== undefined) {
    const name = str(b.name).trim()
    if (!name) validation({ name: ['name is required'] })
    stmts.push(db(c).prepare('UPDATE tenants SET name = ?, updated_at = ? WHERE id = ?').bind(name, now(), id))
  }
  const patch: Record<string, unknown> = {}
  if (b.settings && typeof b.settings === 'object' && !Array.isArray(b.settings)) Object.assign(patch, b.settings)
  if (b.logoUrl !== undefined) patch.logoUrl = str(b.logoUrl)
  if (Object.keys(patch).length) {
    stmts.push(db(c).prepare('UPDATE tenants SET settings = json_patch(settings, ?), updated_at = ? WHERE id = ?').bind(JSON.stringify(patch), now(), id))
  }
  stmts.push(auditStmt(c, id, c.p.userId, 'tenant.updated', 'tenant', id, b))
  await db(c).batch(stmts)
  return tenantResponse(c, id)
}

export async function deleteTenant(c: Ctx) {
  const { id } = await tenantAccess(c, 'owner')
  await db(c).batch([
    db(c).prepare('DELETE FROM tenants WHERE id = ?').bind(id),
    auditStmt(c, '', c.p.userId, 'tenant.deleted', 'tenant', id),
  ])
  return noContent()
}

async function setTenantStatus(c: Ctx, status: 'suspended' | 'active') {
  if (!c.p.isPlatformAdmin) fail(403, 'FORBIDDEN', 'platform admin only')
  const id = c.params.id
  if (!isUUID(id)) fail(404, 'NOT_FOUND', 'tenant not found')
  const r = await db(c).prepare('UPDATE tenants SET status = ?, updated_at = ? WHERE id = ?').bind(status, now(), id).run()
  if (r.meta.changes === 0) fail(404, 'NOT_FOUND', 'tenant not found')
  await audit(c, id, c.p.userId, `tenant.${status}`, 'tenant', id)
  return noContent()
}

export const suspendTenant = (c: Ctx) => setTenantStatus(c, 'suspended')
export const activateTenant = (c: Ctx) => setTenantStatus(c, 'active')

// ==================== Members ====================

export async function listMembers(c: Ctx) {
  const { id } = await tenantAccess(c)
  const rows = await db(c)
    .prepare('SELECT user_id, role, joined_at FROM tenant_members WHERE tenant_id = ? ORDER BY joined_at')
    .bind(id)
    .all<{ user_id: string; role: string; joined_at: string }>()
  const out = []
  for (const m of rows.results) {
    out.push({ userId: m.user_id, user: await loadUser(c, m.user_id, id, m.role), role: m.role, joinedAt: m.joined_at })
  }
  return json(out)
}

export async function inviteMember(c: Ctx) {
  const { id } = await tenantAccess(c, 'owner', 'admin')
  const b = await body<Record<string, unknown>>(c.req)
  const email = str(b.email).trim().toLowerCase()
  const role = str(b.role) || 'member'
  const errs: Record<string, string[]> = {}
  if (!validEmail(email)) errs.email = ['a valid email is required']
  if (!ROLES.has(role) || role === 'owner') errs.role = ['role must be admin, member or viewer']
  if (Object.keys(errs).length) validation(errs)

  // Enforce the plan's seat limit.
  const t = await db(c)
    .prepare('SELECT plan, (SELECT COUNT(*) FROM tenant_members WHERE tenant_id = ?1) AS n FROM tenants WHERE id = ?1')
    .bind(id)
    .first<{ plan: string; n: number }>()
  const plan = findPlan(t?.plan ?? 'free')
  if (plan && plan.limits.maxUsers > 0 && (t?.n ?? 0) >= plan.limits.maxUsers) {
    fail(402, 'SEAT_LIMIT', "your plan's member limit is reached; upgrade to add more")
  }

  // Unknown emails get a placeholder account (status 'invited', no password);
  // registering with that email later claims it.
  await db(c)
    .prepare(`INSERT INTO users (id, email, status) VALUES (?, ?, 'invited') ON CONFLICT (email) DO NOTHING`)
    .bind(crypto.randomUUID(), email)
    .run()
  const u = await db(c).prepare('SELECT id FROM users WHERE email = ?').bind(email).first<{ id: string }>()
  try {
    await db(c).batch([
      db(c).prepare('INSERT INTO tenant_members (tenant_id, user_id, role, invited_by, joined_at) VALUES (?, ?, ?, ?, ?)').bind(id, u!.id, role, c.p.userId, now()),
      auditStmt(c, id, c.p.userId, 'member.invited', 'tenant_member', u!.id, { email, role }),
    ])
  } catch (e) {
    if (isUniqueViolation(e)) fail(409, 'ALREADY_MEMBER', 'this user is already a member')
    throw e
  }
  return json({ userId: u!.id, role }, 201)
}

const ownerCount = async (c: Ctx, tenantId: string) =>
  (await db(c).prepare(`SELECT COUNT(*) AS n FROM tenant_members WHERE tenant_id = ? AND role = 'owner'`).bind(tenantId).first<{ n: number }>())?.n ?? 0

export async function updateMemberRole(c: Ctx) {
  const { id, role: callerRole } = await tenantAccess(c, 'owner', 'admin')
  const b = await body<Record<string, unknown>>(c.req)
  const role = str(b.role)
  if (!ROLES.has(role)) validation({ role: ['role must be owner, admin, member or viewer'] })
  const target = c.params.userID
  const current = await memberRole(c, id, target)
  if (!current) fail(404, 'NOT_FOUND', 'member not found')
  // Only owners may grant or take away ownership.
  if ((role === 'owner' || current === 'owner') && callerRole !== 'owner' && !c.p.isPlatformAdmin) {
    fail(403, 'FORBIDDEN', 'only an owner can change ownership')
  }
  if (current === 'owner' && role !== 'owner' && (await ownerCount(c, id)) <= 1) {
    fail(409, 'LAST_OWNER', 'a tenant must keep at least one owner')
  }
  await db(c).batch([
    db(c).prepare('UPDATE tenant_members SET role = ? WHERE tenant_id = ? AND user_id = ?').bind(role, id, target),
    auditStmt(c, id, c.p.userId, 'member.role_changed', 'tenant_member', target, { role }),
  ])
  return noContent()
}

export async function removeMember(c: Ctx) {
  const { id, role: callerRole } = await tenantAccess(c)
  const target = c.params.userID
  // Members may remove themselves; otherwise owner/admin only.
  if (target !== c.p.userId && callerRole !== 'owner' && callerRole !== 'admin' && !c.p.isPlatformAdmin) {
    fail(403, 'FORBIDDEN', 'your role does not allow this action')
  }
  const current = await memberRole(c, id, target)
  if (!current) fail(404, 'NOT_FOUND', 'member not found')
  if (current === 'owner') {
    if (callerRole !== 'owner' && !c.p.isPlatformAdmin) fail(403, 'FORBIDDEN', 'only an owner can remove an owner')
    if ((await ownerCount(c, id)) <= 1) fail(409, 'LAST_OWNER', 'a tenant must keep at least one owner')
  }
  await db(c).batch([
    db(c).prepare('DELETE FROM tenant_members WHERE tenant_id = ? AND user_id = ?').bind(id, target),
    auditStmt(c, id, c.p.userId, 'member.removed', 'tenant_member', target),
  ])
  return noContent()
}
