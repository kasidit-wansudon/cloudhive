// Invitations: a link with a secret token that the inviting person passes on.
// The token is answered once, when the link is made; the database holds only its SHA-256.
// Whoever opens the link first joins with the account of their choice. The address is only a note
// for the team: nothing proves that an account's address belongs to the person who registered it.

import { body, fail, json, noContent, now, randomHex, sha256, str, validEmail, validation } from './lib'
import { type Ctx, auditStmt, db, memberRole } from './core'
import { findPlan, settlePlans } from './billing'
import { ROLES, tenantAccess } from './tenants'

const TTL = 7 * 24 * 3600 * 1000

/** Links and, with the status 'invited', the invitations made before there were links. */
const invitationSelect = `SELECT id, tenant_id, email, role, expires_at, created_at FROM invitations
  UNION ALL
  SELECT u.id, m.tenant_id, u.email, m.role, NULL, m.joined_at
  FROM tenant_members m JOIN users u ON u.id = m.user_id WHERE u.status = 'invited'`

interface InvitationRow {
  id: string
  tenant_id: string
  email: string
  role: string
  expires_at: string | null
  created_at: string
}

const maxUsers = (plan: string): number => findPlan(plan)?.limits.maxUsers ?? -1

export async function inviteMember(c: Ctx) {
  const { id } = await tenantAccess(c, 'owner', 'admin')
  const b = await body<Record<string, unknown>>(c.req)
  const email = str(b.email).trim().toLowerCase()
  const role = str(b.role) || 'member'
  const errs: Record<string, string[]> = {}
  if (!validEmail(email)) errs.email = ['a valid email is required']
  if (!ROLES.has(role) || role === 'owner') errs.role = ['role must be admin, member or viewer']
  if (Object.keys(errs).length) validation(errs)

  await settlePlans(c, id)
  const ts = now()
  const t = await db(c)
    .prepare(
      `SELECT plan,
         EXISTS (SELECT 1 FROM current_members m JOIN users u ON u.id = m.user_id WHERE m.tenant_id = ?1 AND u.email = ?2) AS member,
         (SELECT COUNT(*) FROM current_members WHERE tenant_id = ?1)
           + (SELECT COUNT(*) FROM invitations WHERE tenant_id = ?1 AND email <> ?2 AND expires_at > ?3) AS seats
       FROM tenants WHERE id = ?1`,
    )
    .bind(id, email, ts)
    .first<{ plan: string; member: number; seats: number }>()
  if (!t) fail(404, 'NOT_FOUND', 'tenant not found')
  if (t!.member) fail(409, 'ALREADY_MEMBER', 'this user is already a member')
  // Open links hold a seat.
  const max = maxUsers(t!.plan)
  if (max > 0 && t!.seats >= max) fail(402, 'SEAT_LIMIT', "your plan's member limit is reached; upgrade to add more")

  // One invitation per address: a new link replaces the one before.
  const invitationId = crypto.randomUUID()
  const token = randomHex(32)
  const expiresAt = new Date(Date.now() + TTL).toISOString()
  await db(c).batch([
    db(c)
      .prepare(`DELETE FROM tenant_members WHERE tenant_id = ? AND user_id IN (SELECT id FROM users WHERE email = ? AND status = 'invited')`)
      .bind(id, email),
    db(c)
      .prepare(
        `INSERT INTO invitations (id, tenant_id, email, role, invited_by, token_hash, expires_at, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
         ON CONFLICT (tenant_id, email) DO UPDATE SET id = excluded.id, role = excluded.role, invited_by = excluded.invited_by,
           token_hash = excluded.token_hash, expires_at = excluded.expires_at, created_at = excluded.created_at`,
      )
      .bind(invitationId, id, email, role, c.p.userId, await sha256(token), expiresAt, ts),
    auditStmt(c, id, c.p.userId, 'member.invited', 'invitation', invitationId, { email, role }),
  ])
  return json({ id: invitationId, email, role, token, expiresAt }, 201)
}

export async function listInvitations(c: Ctx) {
  const { id } = await tenantAccess(c, 'owner', 'admin')
  const rows = await db(c)
    .prepare(`SELECT * FROM (${invitationSelect}) WHERE tenant_id = ? ORDER BY created_at`)
    .bind(id)
    .all<InvitationRow>()
  const ts = now()
  return json(
    rows.results.map((i) => ({
      id: i.id,
      email: i.email,
      role: i.role,
      status: !i.expires_at ? 'no_link' : i.expires_at > ts ? 'open' : 'expired',
      expiresAt: i.expires_at ?? undefined,
      createdAt: i.created_at,
    })),
  )
}

export async function withdrawInvitation(c: Ctx) {
  const { id } = await tenantAccess(c, 'owner', 'admin')
  const i = await db(c)
    .prepare(`SELECT * FROM (${invitationSelect}) WHERE tenant_id = ? AND id = ?`)
    .bind(id, c.params.invitationID)
    .first<InvitationRow>()
  if (!i) fail(404, 'NOT_FOUND', 'invitation not found')
  await db(c).batch([
    db(c).prepare('DELETE FROM invitations WHERE tenant_id = ? AND id = ?').bind(id, i!.id),
    db(c)
      .prepare(`DELETE FROM tenant_members WHERE tenant_id = ? AND user_id IN (SELECT id FROM users WHERE id = ? AND status = 'invited')`)
      .bind(id, i!.id),
    auditStmt(c, id, c.p.userId, 'invitation.withdrawn', 'invitation', i!.id, { email: i!.email }),
  ])
  return noContent()
}

/** Finds the invitation of the token in the request body, or answers why the link does not work. */
async function openInvitation(c: Ctx) {
  const b = await body<Record<string, unknown>>(c.req)
  const tokenHash = await sha256(str(b.token))
  const i = await db(c)
    .prepare(
      `SELECT i.tenant_id, i.email, i.role, i.expires_at, t.name AS tenant_name, t.status AS tenant_status, t.plan,
         (SELECT COUNT(*) FROM current_members m WHERE m.tenant_id = t.id) AS members
       FROM invitations i JOIN tenants t ON t.id = i.tenant_id WHERE i.token_hash = ?`,
    )
    .bind(tokenHash)
    .first<{
      tenant_id: string; email: string; role: string; expires_at: string
      tenant_name: string; tenant_status: string; plan: string; members: number
    }>()
  if (!i) fail(404, 'INVITATION_INVALID', 'this invitation was used, withdrawn or replaced by a newer link')
  if (i!.expires_at <= now()) fail(410, 'INVITATION_EXPIRED', 'this invitation has expired')
  if (i!.tenant_status === 'suspended') fail(403, 'TENANT_SUSPENDED', 'this organization is suspended')
  return { ...i!, tokenHash }
}

/** POST /invitations/lookup {token}: what the link is for. Needs no sign-in. */
export async function lookupInvitation(c: Ctx) {
  const i = await openInvitation(c)
  return json({ tenantName: i.tenant_name, email: i.email, role: i.role, expiresAt: i.expires_at })
}

/** POST /invitations/accept {token}: the signed-in user joins; the link stops working. */
export async function acceptInvitation(c: Ctx) {
  await settlePlans(c)
  const i = await openInvitation(c)
  if (await memberRole(c, i.tenant_id, c.p.userId)) fail(409, 'ALREADY_MEMBER', 'you are already a member of this organization')
  const max = maxUsers(i.plan)
  if (max > 0 && i.members >= max) fail(402, 'SEAT_LIMIT', 'this organization has no free seat; ask its owner to upgrade the plan')

  // One transaction that checks everything again: of two people with the same link only one gets in.
  const ts = now()
  const [joined] = await db(c).batch([
    db(c)
      .prepare(
        `INSERT INTO tenant_members (tenant_id, user_id, role, invited_by, joined_at)
         SELECT i.tenant_id, ?2, i.role, i.invited_by, ?3 FROM invitations i JOIN tenants t ON t.id = i.tenant_id
         WHERE i.token_hash = ?1 AND i.expires_at > ?3 AND t.status <> 'suspended'
           AND (?4 < 0 OR (SELECT COUNT(*) FROM current_members m WHERE m.tenant_id = i.tenant_id) < ?4)`,
      )
      .bind(i.tokenHash, c.p.userId, ts, max),
    db(c)
      .prepare(
        `DELETE FROM invitations WHERE token_hash = ?1
           AND EXISTS (SELECT 1 FROM tenant_members m WHERE m.tenant_id = invitations.tenant_id AND m.user_id = ?2)`,
      )
      .bind(i.tokenHash, c.p.userId),
  ])
  if (joined.meta.changes !== 1) fail(404, 'INVITATION_INVALID', 'this invitation was used, withdrawn or replaced by a newer link')
  await auditStmt(c, i.tenant_id, c.p.userId, 'member.joined', 'tenant_member', c.p.userId, { email: i.email, role: i.role }).run()
  return json({ tenantId: i.tenant_id, role: i.role })
}

/** Links made by somebody who is no owner or admin any more stop working; the team sees that they need a new one. */
export const disableLinks = (c: Ctx, userId: string, tenantId: string): D1PreparedStatement =>
  db(c)
    .prepare(
      `UPDATE invitations SET token_hash = NULL, expires_at = NULL WHERE invited_by = ?1 AND tenant_id = ?2
         AND NOT EXISTS (SELECT 1 FROM tenant_members m WHERE m.tenant_id = ?2 AND m.user_id = ?1 AND m.role IN ('owner', 'admin'))`,
    )
    .bind(userId, tenantId)

/**
 * Turns the memberships of an account made by an old invitation into invitations without a link.
 * Registering with a password proves nothing about the address, so it must not give the role.
 */
export const keepAsInvitations = (c: Ctx, userId: string): D1PreparedStatement =>
  db(c)
    .prepare(
      `INSERT OR IGNORE INTO invitations (id, tenant_id, email, role, invited_by, created_at)
       SELECT lower(hex(randomblob(16))), m.tenant_id, u.email, m.role, m.invited_by, m.joined_at
       FROM tenant_members m JOIN users u ON u.id = m.user_id WHERE u.id = ? AND u.status = 'invited'`,
    )
    .bind(userId)
