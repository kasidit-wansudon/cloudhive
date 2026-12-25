// Request context, authentication, user/tenant loading and audit logging.

import { type Env, fail, isUUID, now, sha256, signTokenPair, verifyJWT, clientIP } from './lib'

export interface Principal {
  userId: string
  email: string
  isPlatformAdmin: boolean
  tenantId: string // current tenant ('' if the user belongs to none)
  tenantRole: string
  tenantSuspended: boolean
}

export interface Ctx {
  req: Request
  env: Env
  url: URL
  params: Record<string, string>
  p: Principal // set only for authenticated routes
}

export const db = (c: Ctx) => c.env.DB

const userAgent = (c: Ctx): string | null => c.req.headers.get('User-Agent')?.slice(0, 300) ?? null

export async function membership(c: Ctx, tenantId: string, userId: string): Promise<{ role: string; status: string } | null> {
  if (!isUUID(tenantId)) return null
  return db(c)
    .prepare('SELECT m.role, t.status FROM current_members m JOIN tenants t ON t.id = m.tenant_id WHERE m.tenant_id = ? AND m.user_id = ?')
    .bind(tenantId, userId)
    .first<{ role: string; status: string }>()
}

export const memberRole = async (c: Ctx, tenantId: string, userId: string): Promise<string | null> =>
  (await membership(c, tenantId, userId))?.role ?? null

/** A suspended organization is closed to its members; platform admins still get in. */
export function refuseSuspended(c: Ctx, suspended: boolean): void {
  if (suspended && !c.p.isPlatformAdmin) fail(403, 'TENANT_SUSPENDED', 'this organization is suspended')
}

/** Authenticates the bearer token and fills c.p. Re-checks the user on every request. */
export async function authenticate(c: Ctx): Promise<void> {
  const h = c.req.headers.get('Authorization') ?? ''
  if (!h.startsWith('Bearer ')) fail(401, 'UNAUTHORIZED', 'missing bearer token')
  const claims = await verifyJWT(h.slice(7).trim(), c.env.JWT_ACCESS_SECRET, 'access')
  if (!claims) fail(401, 'UNAUTHORIZED', 'invalid or expired token')

  const u = await db(c)
    .prepare('SELECT email, status, is_platform_admin, token_version FROM users WHERE id = ?')
    .bind(claims!.sub)
    .first<{ email: string; status: string; is_platform_admin: number; token_version: number }>()
  if (!u || u.status !== 'active' || u.token_version !== claims!.ver) {
    fail(401, 'UNAUTHORIZED', 'session is no longer valid')
  }

  const p: Principal = {
    userId: claims!.sub,
    email: u!.email,
    isPlatformAdmin: u!.is_platform_admin === 1,
    tenantId: '',
    tenantRole: '',
    tenantSuspended: false,
  }
  // X-Tenant-ID overrides the token's tenant, but only for members.
  const header = (c.req.headers.get('X-Tenant-ID') ?? '').trim()
  const tid = header || claims!.tid
  if (tid) {
    const m = await membership(c, tid, p.userId)
    if (m) {
      p.tenantId = tid
      p.tenantRole = m.role
      p.tenantSuspended = m.status === 'suspended'
    } else if (header && !p.isPlatformAdmin) {
      fail(403, 'FORBIDDEN', 'not a member of this tenant')
    }
  }
  c.p = p
}

// ==================== Tokens ====================

/** Signs a token pair and records the refresh token (hashed) so it can be rotated/revoked. */
export async function issueTokens(c: Ctx, userId: string, tenantId: string) {
  const u = await db(c).prepare('SELECT token_version FROM users WHERE id = ?').bind(userId).first<{ token_version: number }>()
  const t = await signTokenPair(c.env, userId, tenantId, u?.token_version ?? 0)
  await db(c)
    .prepare(
      `INSERT INTO refresh_tokens (id, user_id, token_hash, family_id, user_agent, ip_address, expires_at)
       VALUES (?, ?, ?, ?, ?, ?, ?)`,
    )
    .bind(crypto.randomUUID(), userId, await sha256(t.refresh), crypto.randomUUID(), userAgent(c), clientIP(c.req), t.refreshExp)
    .run()
  return { accessToken: t.access, refreshToken: t.refresh, expiresAt: t.accessExp }
}

// The answer to a refresh can get lost: the page is reloaded or the network drops. For this long the
// browser may show the old token once more; after that it counts as stolen.
const LOST_ANSWER_MS = 15_000

/** Exchanges a refresh token for a new pair in the same family. Null: it was used before or its session is over. */
export async function rotateTokens(c: Ctx, old: { id: string; family_id: string }, userId: string, tenantId: string, version: number) {
  const t = await signTokenPair(c.env, userId, tenantId, version)
  const [added] = await db(c).batch([
    db(c)
      .prepare(
        `INSERT INTO refresh_tokens (id, user_id, token_hash, family_id, user_agent, ip_address, expires_at)
         SELECT ?1, ?2, ?3, ?4, ?5, ?6, ?7
         WHERE EXISTS (SELECT 1 FROM refresh_tokens WHERE id = ?8 AND (revoked = 0 OR revoked_at > ?9))
           AND EXISTS (SELECT 1 FROM refresh_tokens WHERE family_id = ?4 AND revoked = 0)`,
      )
      .bind(
        crypto.randomUUID(), userId, await sha256(t.refresh), old.family_id, userAgent(c), clientIP(c.req), t.refreshExp,
        old.id, new Date(Date.now() - LOST_ANSWER_MS).toISOString(),
      ),
    db(c).prepare('UPDATE refresh_tokens SET revoked = 1, revoked_at = ? WHERE id = ? AND revoked = 0').bind(now(), old.id),
  ])
  if (added.meta.changes !== 1) return null
  return { accessToken: t.access, refreshToken: t.refresh, expiresAt: t.accessExp }
}

/** The tenant a new session starts in: the oldest membership, active tenants first. */
export async function defaultTenant(c: Ctx, userId: string): Promise<{ tenantId: string; role: string }> {
  const r = await db(c)
    .prepare(
      `SELECT m.tenant_id, m.role FROM tenant_members m JOIN tenants t ON t.id = m.tenant_id
       WHERE m.user_id = ? ORDER BY (t.status = 'active') DESC, m.joined_at ASC LIMIT 1`,
    )
    .bind(userId)
    .first<{ tenant_id: string; role: string }>()
  return { tenantId: r?.tenant_id ?? '', role: r?.role ?? '' }
}

// ==================== Users ====================

export interface UserRow {
  id: string
  email: string
  first_name: string | null
  last_name: string | null
  avatar_url: string | null
  status: string
  email_verified: number
  last_login_at: string | null
  created_at: string
  updated_at: string
  is_platform_admin: number
  mfa_enabled: number
}

export const userSelect = `SELECT u.id, u.email, u.first_name, u.last_name, u.avatar_url, u.status, u.email_verified,
  u.last_login_at, u.created_at, u.updated_at, u.is_platform_admin,
  EXISTS (SELECT 1 FROM mfa_secrets s WHERE s.user_id = u.id AND s.verified = 1) AS mfa_enabled
  FROM users u`

export function userJSON(u: UserRow, tenantId: string, role: string) {
  return {
    id: u.id,
    email: u.email,
    name: [u.first_name, u.last_name].filter(Boolean).join(' '),
    avatarUrl: u.avatar_url ?? undefined,
    role: u.is_platform_admin ? 'super_admin' : role || 'member',
    status: u.status,
    tenantId,
    mfaEnabled: u.mfa_enabled === 1,
    emailVerified: u.email_verified === 1,
    lastLoginAt: u.last_login_at ?? undefined,
    createdAt: u.created_at,
    updatedAt: u.updated_at,
  }
}

export async function loadUser(c: Ctx, userId: string, tenantId: string, role: string) {
  const u = await db(c).prepare(`${userSelect} WHERE u.id = ?`).bind(userId).first<UserRow>()
  if (!u) fail(404, 'NOT_FOUND', 'user not found')
  return userJSON(u!, tenantId, role)
}

// ==================== Audit ====================

export function auditStmt(
  c: Ctx,
  tenantId: string,
  userId: string,
  action: string,
  resource: string,
  resourceId: string,
  newValues?: unknown,
): D1PreparedStatement {
  return db(c)
    .prepare(
      `INSERT INTO audit_logs (id, tenant_id, user_id, action, resource, resource_id, new_values, ip_address, user_agent, created_at)
       VALUES (?, NULLIF(?, ''), NULLIF(?, ''), ?, ?, ?, ?, ?, ?, ?)`,
    )
    .bind(
      crypto.randomUUID(),
      tenantId,
      userId,
      action,
      resource,
      resourceId,
      newValues === undefined ? null : JSON.stringify(newValues),
      clientIP(c.req),
      userAgent(c),
      now(),
    )
}

export async function audit(...args: Parameters<typeof auditStmt>): Promise<void> {
  try {
    await auditStmt(...args).run()
  } catch (e) {
    console.warn('audit insert failed', e)
  }
}
