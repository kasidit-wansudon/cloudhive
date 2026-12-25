import { renderSVG } from 'uqr'
import {
  backupCodes, body, fail, hashPassword, isUniqueViolation, json, noContent, now, otpauthURL,
  randomBase32, sha256, slugRe, splitName, str, validEmail, validateTOTP, validation, verifyJWT, verifyPassword,
} from './lib'
import {
  type Ctx, audit, auditStmt, db, defaultTenant, issueTokens, loadUser, memberRole,
} from './core'
import { disableLinks, keepAsInvitations } from './invitations'

const bumpTokenVersion = (c: Ctx, userId: string) =>
  db(c).prepare('UPDATE users SET token_version = token_version + 1 WHERE id = ?').bind(userId)

const revokeAllRefresh = (c: Ctx, userId: string) =>
  db(c).prepare('UPDATE refresh_tokens SET revoked = 1, revoked_at = ? WHERE user_id = ? AND revoked = 0').bind(now(), userId)

// ==================== Register / Login / Refresh / Logout ====================

export async function register(c: Ctx) {
  const b = await body<Record<string, unknown>>(c.req)
  const name = str(b.name).trim()
  const email = str(b.email).trim().toLowerCase()
  const password = str(b.password)
  const tenantName = str(b.tenantName).trim()
  const tenantSlug = str(b.tenantSlug).trim().toLowerCase()

  const errs: Record<string, string[]> = {}
  if (!name) errs.name = ['name is required']
  if (!validEmail(email)) errs.email = ['a valid email is required']
  if (password.length < 8 || password.length > 128) errs.password = ['password must be 8-128 characters']
  if (!tenantName) errs.tenantName = ['organization name is required']
  if (!slugRe.test(tenantSlug)) errs.tenantSlug = ['slug must be 3-50 chars: lowercase letters, digits, dashes']
  if (Object.keys(errs).length) validation(errs)

  const existing = await db(c)
    .prepare('SELECT id, status, password_hash FROM users WHERE email = ?')
    .bind(email)
    .first<{ id: string; status: string; password_hash: string | null }>()
  // Old invitations made an account without a password. A new account takes its place, without its roles.
  const placeholder = existing && existing.status === 'invited' && !existing.password_hash
  if (existing && !placeholder) fail(409, 'EMAIL_TAKEN', 'an account with this email already exists')

  const userId = crypto.randomUUID()
  const tenantId = crypto.randomUUID()
  const hash = await hashPassword(password)
  const [first, last] = splitName(name)
  const ts = now()

  try {
    await db(c).batch([
      ...(placeholder
        ? [keepAsInvitations(c, existing!.id), db(c).prepare(`DELETE FROM users WHERE id = ? AND status = 'invited'`).bind(existing!.id)]
        : []),
      db(c)
        .prepare(`INSERT INTO users (id, email, password_hash, first_name, last_name, last_login_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
        .bind(userId, email, hash, first, last, ts, ts, ts),
      db(c).prepare('INSERT INTO tenants (id, name, slug, created_at, updated_at) VALUES (?, ?, ?, ?, ?)').bind(tenantId, tenantName, tenantSlug, ts, ts),
      db(c).prepare(`INSERT INTO tenant_members (tenant_id, user_id, role, joined_at) VALUES (?, ?, 'owner', ?)`).bind(tenantId, userId, ts),
    ])
  } catch (e) {
    if (isUniqueViolation(e) && String(e).includes('tenants.slug')) validation({ tenantSlug: ['this slug is already taken'] })
    if (isUniqueViolation(e)) fail(409, 'EMAIL_TAKEN', 'an account with this email already exists')
    throw e
  }

  const tokens = await issueTokens(c, userId, tenantId)
  const user = await loadUser(c, userId, tenantId, 'owner')
  await audit(c, tenantId, userId, 'user.registered', 'user', userId, { tenant: tenantSlug })
  return json({ tokens, user }, 201)
}

export async function login(c: Ctx) {
  const b = await body<Record<string, unknown>>(c.req)
  const email = str(b.email).trim().toLowerCase()
  const password = str(b.password)

  const u = await db(c)
    .prepare('SELECT id, password_hash, status FROM users WHERE email = ?')
    .bind(email)
    .first<{ id: string; password_hash: string | null; status: string }>()
  const ok = await verifyPassword(password, u?.password_hash ?? null)
  if (!u || !ok) fail(401, 'INVALID_CREDENTIALS', 'invalid email or password')
  if (u!.status !== 'active') fail(403, 'ACCOUNT_DISABLED', `this account is ${u!.status}`)

  // Second factor.
  const mfa = await db(c)
    .prepare('SELECT secret, backup_codes FROM mfa_secrets WHERE user_id = ? AND verified = 1')
    .bind(u!.id)
    .first<{ secret: string; backup_codes: string }>()
  if (mfa) {
    const code = str(b.mfaCode).trim()
    if (!code) fail(401, 'MFA_REQUIRED', 'enter the code from your authenticator app')
    if (!(await validateTOTP(mfa.secret, code)) && !(await consumeBackupCode(c, u!.id, mfa.backup_codes, code))) {
      fail(401, 'MFA_INVALID', 'invalid authentication code')
    }
  }

  await db(c).prepare('UPDATE users SET last_login_at = ? WHERE id = ?').bind(now(), u!.id).run()

  const { tenantId, role } = await defaultTenant(c, u!.id)
  const tokens = await issueTokens(c, u!.id, tenantId)
  const user = await loadUser(c, u!.id, tenantId, role)
  await audit(c, tenantId, u!.id, 'user.login', 'user', u!.id)
  return json({ tokens, user })
}

async function consumeBackupCode(c: Ctx, userId: string, stored: string, code: string): Promise<boolean> {
  const list: string[] = JSON.parse(stored || '[]')
  const h = await sha256(code.toUpperCase())
  const i = list.indexOf(h)
  if (i < 0) return false
  list.splice(i, 1)
  // Guard against two logins racing on the same code.
  const r = await db(c)
    .prepare('UPDATE mfa_secrets SET backup_codes = ? WHERE user_id = ? AND backup_codes = ?')
    .bind(JSON.stringify(list), userId, stored)
    .run()
  return r.meta.changes === 1
}

export async function refresh(c: Ctx) {
  const b = await body<Record<string, unknown>>(c.req)
  const token = str(b.refreshToken)
  const claims = await verifyJWT(token, c.env.JWT_REFRESH_SECRET, 'refresh')
  if (!claims) fail(401, 'UNAUTHORIZED', 'invalid refresh token')

  const row = await db(c)
    .prepare('SELECT id, family_id, revoked FROM refresh_tokens WHERE token_hash = ?')
    .bind(await sha256(token))
    .first<{ id: string; family_id: string; revoked: number }>()
  if (!row) fail(401, 'UNAUTHORIZED', 'invalid refresh token')
  const rotated = await db(c)
    .prepare('UPDATE refresh_tokens SET revoked = 1, revoked_at = ? WHERE id = ? AND revoked = 0')
    .bind(now(), row!.id)
    .run()
  if (row!.revoked || rotated.meta.changes !== 1) {
    // Reuse of a rotated token: assume theft and kill the whole family.
    await db(c).prepare('UPDATE refresh_tokens SET revoked = 1, revoked_at = ? WHERE family_id = ?').bind(now(), row!.family_id).run()
    fail(401, 'UNAUTHORIZED', 'refresh token reuse detected')
  }

  const u = await db(c)
    .prepare('SELECT status, token_version FROM users WHERE id = ?')
    .bind(claims!.sub)
    .first<{ status: string; token_version: number }>()
  if (!u || u.status !== 'active' || u.token_version !== claims!.ver) fail(401, 'UNAUTHORIZED', 'session is no longer valid')

  // Membership may have changed since the token was issued.
  let tenantId = claims!.tid
  if (tenantId && !(await memberRole(c, tenantId, claims!.sub))) tenantId = (await defaultTenant(c, claims!.sub)).tenantId
  return json(await issueTokens(c, claims!.sub, tenantId, row!.family_id))
}

export async function logout(c: Ctx) {
  // End every session of this user: refresh tokens revoked, access tokens invalidated.
  await db(c).batch([revokeAllRefresh(c, c.p.userId), bumpTokenVersion(c, c.p.userId)])
  return noContent()
}

// ==================== Profile ====================

export async function me(c: Ctx) {
  return json(await loadUser(c, c.p.userId, c.p.tenantId, c.p.tenantRole))
}

export async function updateProfile(c: Ctx) {
  const b = await body<Record<string, unknown>>(c.req)
  const stmts: D1PreparedStatement[] = []
  if (b.name !== undefined) {
    const name = str(b.name).trim()
    if (!name) validation({ name: ['name is required'] })
    const [first, last] = splitName(name)
    stmts.push(db(c).prepare('UPDATE users SET first_name = ?, last_name = ?, updated_at = ? WHERE id = ?').bind(first, last, now(), c.p.userId))
  }
  if (b.email !== undefined) {
    const email = str(b.email).trim().toLowerCase()
    if (!validEmail(email)) validation({ email: ['a valid email is required'] })
    if (email !== c.p.email) {
      stmts.push(db(c).prepare('UPDATE users SET email = ?, email_verified = 0, updated_at = ? WHERE id = ?').bind(email, now(), c.p.userId))
    }
  }
  if (stmts.length) {
    try {
      await db(c).batch(stmts)
    } catch (e) {
      if (isUniqueViolation(e)) fail(409, 'EMAIL_TAKEN', 'an account with this email already exists')
      throw e
    }
  }
  return me(c)
}

export async function changePassword(c: Ctx) {
  const b = await body<Record<string, unknown>>(c.req)
  const next = str(b.newPassword)
  if (next.length < 8 || next.length > 128) validation({ newPassword: ['password must be 8-128 characters'] })
  const u = await db(c).prepare('SELECT password_hash FROM users WHERE id = ?').bind(c.p.userId).first<{ password_hash: string | null }>()
  if (!u?.password_hash || !(await verifyPassword(str(b.currentPassword), u.password_hash))) {
    fail(400, 'INVALID_PASSWORD', 'current password is incorrect')
  }
  // Other sessions can no longer refresh; this one keeps working until its access token expires.
  await db(c).batch([
    db(c).prepare('UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?').bind(await hashPassword(next), now(), c.p.userId),
    revokeAllRefresh(c, c.p.userId),
    auditStmt(c, c.p.tenantId, c.p.userId, 'user.password_changed', 'user', c.p.userId),
  ])
  return noContent()
}

export async function deleteAccount(c: Ctx) {
  const id = c.p.userId
  // Refuse if the user is the only owner of a tenant that still has other members.
  const blocking = await db(c)
    .prepare(
      `SELECT COUNT(*) AS n FROM tenant_members m
       WHERE m.user_id = ?1 AND m.role = 'owner'
         AND NOT EXISTS (SELECT 1 FROM current_members o WHERE o.tenant_id = m.tenant_id AND o.role = 'owner' AND o.user_id <> ?1)
         AND EXISTS (SELECT 1 FROM current_members x WHERE x.tenant_id = m.tenant_id AND x.user_id <> ?1)`,
    )
    .bind(id)
    .first<{ n: number }>()
  if ((blocking?.n ?? 0) > 0) fail(409, 'OWNER_REQUIRED', 'transfer ownership of your organizations before deleting your account')
  await db(c).batch([
    // Tenants where this user is the only member go with the account.
    db(c)
      .prepare(
        `DELETE FROM tenants WHERE id IN (SELECT tenant_id FROM tenant_members WHERE user_id = ?1)
           AND NOT EXISTS (SELECT 1 FROM current_members m WHERE m.tenant_id = tenants.id AND m.user_id <> ?1)`,
      )
      .bind(id),
    disableLinks(c, id),
    db(c).prepare('DELETE FROM users WHERE id = ?').bind(id),
  ])
  return noContent()
}

// ==================== MFA ====================

export async function mfaSetup(c: Ctx) {
  const existing = await db(c).prepare('SELECT verified FROM mfa_secrets WHERE user_id = ?').bind(c.p.userId).first<{ verified: number }>()
  if (existing?.verified) fail(409, 'MFA_ALREADY_ENABLED', 'two-factor authentication is already enabled')
  const secret = randomBase32()
  const codes = backupCodes()
  const hashed = await Promise.all(codes.map((x) => sha256(x)))
  await db(c)
    .prepare(
      `INSERT INTO mfa_secrets (user_id, secret, backup_codes, verified) VALUES (?, ?, ?, 0)
       ON CONFLICT (user_id) DO UPDATE SET secret = excluded.secret, backup_codes = excluded.backup_codes, verified = 0, enabled_at = NULL`,
    )
    .bind(c.p.userId, secret, JSON.stringify(hashed))
    .run()
  const url = otpauthURL(secret, c.p.email)
  const svg = renderSVG(url, { border: 2 })
  return json({
    secret,
    otpauthUrl: url,
    qrCodeUrl: `data:image/svg+xml;base64,${btoa(svg)}`,
    recoveryCodes: codes,
  })
}

export async function mfaVerify(c: Ctx) {
  const b = await body<Record<string, unknown>>(c.req)
  const row = await db(c).prepare('SELECT secret FROM mfa_secrets WHERE user_id = ? AND verified = 0').bind(c.p.userId).first<{ secret: string }>()
  if (!row) fail(400, 'MFA_NOT_PENDING', 'start MFA setup first')
  if (!(await validateTOTP(row!.secret, str(b.code).trim()))) fail(400, 'MFA_INVALID', 'invalid authentication code')
  await db(c).batch([
    db(c).prepare('UPDATE mfa_secrets SET verified = 1, enabled_at = ? WHERE user_id = ?').bind(now(), c.p.userId),
    auditStmt(c, c.p.tenantId, c.p.userId, 'user.mfa_enabled', 'user', c.p.userId),
  ])
  return json({ verified: true })
}

export async function mfaDisable(c: Ctx) {
  const b = await body<Record<string, unknown>>(c.req)
  const row = await db(c).prepare('SELECT secret FROM mfa_secrets WHERE user_id = ? AND verified = 1').bind(c.p.userId).first<{ secret: string }>()
  if (!row) fail(400, 'MFA_NOT_ENABLED', 'two-factor authentication is not enabled')
  if (!(await validateTOTP(row!.secret, str(b.code).trim()))) fail(400, 'MFA_INVALID', 'invalid authentication code')
  await db(c).batch([
    db(c).prepare('DELETE FROM mfa_secrets WHERE user_id = ?').bind(c.p.userId),
    auditStmt(c, c.p.tenantId, c.p.userId, 'user.mfa_disabled', 'user', c.p.userId),
  ])
  return noContent()
}
