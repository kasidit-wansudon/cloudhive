import { body, fail, isUUID, isUniqueViolation, json, nameProblem, noContent, now, pageParams, paginated, slugRe, str, validation } from './lib'
import { type Ctx, type UserRow, audit, auditStmt, db, memberRole, membership, refuseSuspended, userJSON, userSelect } from './core'
import { settlePlans } from './billing'
import { disableLinks } from './invitations'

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
  (SELECT COUNT(*) FROM current_members m WHERE m.tenant_id = t.id) AS user_count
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

export const ROLES = new Set(['owner', 'admin', 'member', 'viewer'])

/** What a member still sees of a suspended organization: enough to name it. */
function closedTenantJSON(t: TenantRow) {
  return { ...tenantJSON(t), ownerId: '', logoUrl: undefined, settings: {}, userCount: 0 }
}

/** Resolves the caller's role in tenant {id}; platform admins pass as "platform". */
export async function tenantAccess(c: Ctx, ...allowed: string[]): Promise<{ id: string; role: string }> {
  const id = c.params.id
  if (!isUUID(id)) fail(404, 'NOT_FOUND', 'tenant not found')
  const m = await membership(c, id, c.p.userId)
  if (!m) {
    if (c.p.isPlatformAdmin) return { id, role: 'platform' }
    return fail(404, 'NOT_FOUND', 'tenant not found')
  }
  refuseSuspended(c, m.status === 'suspended')
  if (c.p.isPlatformAdmin || !allowed.length || allowed.includes(m.role)) return { id, role: m.role }
  return fail(403, 'FORBIDDEN', 'your role does not allow this action')
}

async function tenantResponse(c: Ctx, id: string, status = 200) {
  const t = await db(c).prepare(`${tenantSelect} WHERE t.id = ?`).bind(id).first<TenantRow>()
  if (!t) fail(404, 'NOT_FOUND', 'tenant not found')
  return json(tenantJSON(t!), status)
}

export async function listTenants(c: Ctx) {
  const { page, size } = pageParams(c.url)
  const param = (name: string) => (c.url.searchParams.get(name) ?? '').trim().slice(0, 100)
  // instr, not LIKE: D1 takes patterns of 50 bytes at most, and % and _ would match anything.
  let where = ' WHERE (instr(LOWER(t.name), ?1) > 0 OR instr(t.slug, ?1) > 0)'
  const args: unknown[] = [param('search').toLowerCase()]
  for (const column of ['status', 'plan']) {
    if (param(column)) where += ` AND t.${column} = ?${args.push(param(column))}`
  }
  if (!c.p.isPlatformAdmin) {
    where += ` AND EXISTS (SELECT 1 FROM tenant_members m WHERE m.tenant_id = t.id AND m.user_id = ?${args.push(c.p.userId)})`
  }
  await settlePlans(c)
  const n = args.length
  const [count, rows] = await db(c).batch<{ n?: number } & TenantRow>([
    db(c).prepare(`SELECT COUNT(*) AS n FROM tenants t${where}`).bind(...args),
    db(c)
      .prepare(`${tenantSelect}${where} ORDER BY t.created_at DESC LIMIT ?${n + 1} OFFSET ?${n + 2}`)
      .bind(...args, size, (page - 1) * size),
  ])
  const show = (t: TenantRow) => (t.status === 'suspended' && !c.p.isPlatformAdmin ? closedTenantJSON(t) : tenantJSON(t))
  return json(paginated(rows.results.map(show), count.results[0]?.n ?? 0, page, size))
}

export async function getTenant(c: Ctx) {
  const { id } = await tenantAccess(c)
  await settlePlans(c, id)
  return tenantResponse(c, id)
}

export async function createTenant(c: Ctx) {
  const b = await body<Record<string, unknown>>(c.req)
  const name = str(b.name).trim()
  const slug = str(b.slug).trim().toLowerCase()
  const errs: Record<string, string[]> = {}
  const badName = nameProblem(name)
  if (badName) errs.name = badName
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

const MAX_SETTINGS = 4096 // characters of JSON

export async function updateTenant(c: Ctx) {
  const { id } = await tenantAccess(c, 'owner', 'admin')
  const b = await body<Record<string, unknown>>(c.req)
  const stmts: D1PreparedStatement[] = []
  const changed: Record<string, unknown> = {} // for the audit log: never the whole request
  if (b.name !== undefined) {
    const name = str(b.name).trim()
    const bad = nameProblem(name)
    if (bad) validation({ name: bad })
    changed.name = name
    stmts.push(db(c).prepare('UPDATE tenants SET name = ?, updated_at = ? WHERE id = ?').bind(name, now(), id))
  }
  const patch: Record<string, unknown> = {}
  if (b.settings && typeof b.settings === 'object' && !Array.isArray(b.settings)) Object.assign(patch, b.settings)
  if (b.logoUrl !== undefined) patch.logoUrl = str(b.logoUrl)
  if (Object.keys(patch).length) {
    const logo = str(patch.logoUrl)
    if (logo && (logo.length > 500 || !/^https:\/\//i.test(logo))) validation({ logoUrl: ['logo address must start with https:// and have at most 500 characters'] })
    const size = await db(c)
      .prepare('SELECT length(json_patch(settings, ?)) AS n FROM tenants WHERE id = ?')
      .bind(JSON.stringify(patch), id)
      .first<{ n: number }>()
    if ((size?.n ?? 0) > MAX_SETTINGS || JSON.stringify(patch).length > MAX_SETTINGS) validation({ settings: [`settings must be at most ${MAX_SETTINGS} characters`] })
    changed.settings = patch
    stmts.push(db(c).prepare('UPDATE tenants SET settings = json_patch(settings, ?), updated_at = ? WHERE id = ?').bind(JSON.stringify(patch), now(), id))
  }
  stmts.push(auditStmt(c, id, c.p.userId, 'tenant.updated', 'tenant', id, changed))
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
    .prepare(`SELECT s.*, m.role, m.joined_at FROM current_members m JOIN (${userSelect}) s ON s.id = m.user_id
              WHERE m.tenant_id = ? ORDER BY m.joined_at`)
    .bind(id)
    .all<UserRow & { role: string; joined_at: string }>()
  return json(rows.results.map((m) => ({ userId: m.id, user: userJSON(m, id, m.role), role: m.role, joinedAt: m.joined_at })))
}

// Part of the write itself: of two owners who step down at the same moment, one stays.
const NOT_LAST_OWNER = `(role <> 'owner' OR (SELECT COUNT(*) FROM current_members WHERE tenant_id = ?1 AND role = 'owner') > 1)`

/** Changes or removes a member and stops the links of somebody who may no longer invite. */
async function changeMember(c: Ctx, tenantId: string, userId: string, change: D1PreparedStatement) {
  const [r] = await db(c).batch([change, disableLinks(c, userId, tenantId)])
  if (r.meta.changes > 0) return
  if (!(await memberRole(c, tenantId, userId))) fail(404, 'NOT_FOUND', 'member not found')
  fail(409, 'LAST_OWNER', 'a tenant must keep at least one owner')
}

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
  await changeMember(c, id, target,
    db(c).prepare(`UPDATE tenant_members SET role = ?3 WHERE tenant_id = ?1 AND user_id = ?2 AND (?3 = 'owner' OR ${NOT_LAST_OWNER})`).bind(id, target, role))
  await audit(c, id, c.p.userId, 'member.role_changed', 'tenant_member', target, { role })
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
  if (current === 'owner' && callerRole !== 'owner' && !c.p.isPlatformAdmin) fail(403, 'FORBIDDEN', 'only an owner can remove an owner')
  await changeMember(c, id, target,
    db(c).prepare(`DELETE FROM tenant_members WHERE tenant_id = ?1 AND user_id = ?2 AND ${NOT_LAST_OWNER}`).bind(id, target))
  await audit(c, id, c.p.userId, 'member.removed', 'tenant_member', target)
  return noContent()
}
