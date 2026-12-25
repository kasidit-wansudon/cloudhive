// Runs the real Worker with `wrangler dev` on a new local D1 database and calls it over HTTP.
// cmd/api/v1_test.go checks the same rules on the Go server.

import assert from 'node:assert/strict'
import { execFileSync, spawn } from 'node:child_process'
import { randomUUID } from 'node:crypto'
import { mkdtempSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { after, before, test } from 'node:test'
import { mayLink } from '../src/link.ts'

const PORT = Number(process.env.TEST_PORT ?? 8799)
const BASE = `http://127.0.0.1:${PORT}`
const root = join(import.meta.dirname, '..')
const wrangler = join(root, 'node_modules/wrangler/bin/wrangler.js')
const state = mkdtempSync(join(tmpdir(), 'cloudhive-test-'))
const common = ['--config', 'test/wrangler.jsonc', '--persist-to', state]
const env = { ...process.env, CI: '1', WRANGLER_SEND_METRICS: 'false' }

let server
let output = ''

const d1 = (...args) => execFileSync(process.execPath, [wrangler, 'd1', ...args, '--local', ...common], { cwd: root, env, stdio: 'pipe' })

before(async () => {
  d1('migrations', 'apply', 'DB')
  server = spawn(process.execPath, [wrangler, 'dev', ...common, '--ip', '127.0.0.1', '--port', String(PORT), '--inspector-port', String(PORT + 1)], { cwd: root, env })
  server.stdout.on('data', (d) => (output += d))
  server.stderr.on('data', (d) => (output += d))
  for (let i = 0; i < 120; i++) {
    if (server.exitCode !== null) break
    if (await fetch(`${BASE}/health`).then((r) => r.ok, () => false)) return
    await new Promise((r) => setTimeout(r, 250))
  }
  throw new Error(`wrangler dev did not start:\n${output}`)
})

after(async () => {
  if (server && server.exitCode === null) {
    const gone = new Promise((r) => server.once('exit', r))
    server.kill('SIGTERM')
    await gone
  }
  rmSync(state, { recursive: true, force: true })
})

async function call(method, path, { token, tenant, body } = {}) {
  const headers = { 'Content-Type': 'application/json' }
  if (token) headers.Authorization = `Bearer ${token}`
  if (tenant) headers['X-Tenant-ID'] = tenant
  const r = await fetch(`${BASE}/api/v1${path}`, { method, headers, body: body && JSON.stringify(body) })
  const text = await r.text()
  return { status: r.status, body: text ? JSON.parse(text) : null }
}

const PASSWORD = 'correct horse battery'
let n = 0

async function register(email = `user${++n}@example.com`) {
  const slug = `org-${++n}`
  const r = await call('POST', '/auth/register', { body: { name: 'Test User', email, password: PASSWORD, tenantName: slug, tenantSlug: slug } })
  assert.equal(r.status, 201, JSON.stringify(r.body))
  return { id: r.body.user.id, email, slug, tenant: r.body.user.tenantId, token: r.body.tokens.accessToken, refresh: r.body.tokens.refreshToken }
}

const invite = (owner, email, role = 'member') =>
  call('POST', `/tenants/${owner.tenant}/members/invite`, { token: owner.token, body: { email, role } })

/** Makes an invitation link and returns its secret token. */
async function link(owner, email, role) {
  const r = await invite(owner, email, role)
  assert.equal(r.status, 201, JSON.stringify(r.body))
  return r.body.token
}

const accept = (user, token) => call('POST', '/invitations/accept', { token: user.token, body: { token } })
const lookup = (token) => call('POST', '/invitations/lookup', { body: { token } })
const invitations = async (owner) => (await call('GET', `/tenants/${owner.tenant}/invitations`, { token: owner.token })).body
const sql = (command) => d1('execute', 'DB', '--command', command)

/** An invitation as it was before the links: a membership of an account that nobody has registered. */
function oldInvitation(owner, email, role) {
  const id = randomUUID()
  sql(`INSERT INTO users (id, email, status) VALUES ('${id}', '${email}', 'invited');
       INSERT INTO tenant_members (tenant_id, user_id, role, invited_by) VALUES ('${owner.tenant}', '${id}', '${role}', '${owner.id}')`)
  return id
}

/** Brings a registered user into the owner's organization. */
async function join_(owner, user, role) {
  const r = await accept(user, await link(owner, user.email, role))
  assert.equal(r.status, 200, JSON.stringify(r.body))
}

const expectError = (r, status, code) => assert.deepEqual([r.status, r.body?.code], [status, code])

test('register, sign in, wrong password, taken address', async () => {
  const u = await register()
  const ok = await call('POST', '/auth/login', { body: { email: u.email.toUpperCase(), password: PASSWORD } })
  assert.equal(ok.status, 200)
  assert.equal(ok.body.user.role, 'owner')
  expectError(await call('POST', '/auth/login', { body: { email: u.email, password: 'wrong password' } }), 401, 'INVALID_CREDENTIALS')
  expectError(await call('POST', '/auth/login', { body: { email: 'nobody@example.com', password: PASSWORD } }), 401, 'INVALID_CREDENTIALS')
  const again = { name: 'X', email: u.email, password: PASSWORD, tenantName: 'X', tenantSlug: 'another-org' }
  expectError(await call('POST', '/auth/register', { body: again }), 409, 'EMAIL_TAKEN')
  const slug = await call('POST', '/auth/register', { body: { ...again, email: 'new@example.com', tenantSlug: u.slug } })
  expectError(slug, 422, 'VALIDATION_ERROR')
  assert.ok(slug.body.details.tenantSlug)
})

test('routes need a valid token', async () => {
  expectError(await call('GET', '/auth/me'), 401, 'UNAUTHORIZED')
  expectError(await call('GET', '/auth/me', { token: 'x.y.z' }), 401, 'UNAUTHORIZED')
  const u = await register()
  expectError(await call('GET', '/auth/me', { token: u.refresh }), 401, 'UNAUTHORIZED')
})

test('a refresh token works once; using it again ends the session', async () => {
  const u = await register()
  const first = await call('POST', '/auth/refresh', { body: { refreshToken: u.refresh } })
  assert.equal(first.status, 200)
  expectError(await call('POST', '/auth/refresh', { body: { refreshToken: u.refresh } }), 401, 'UNAUTHORIZED')
  expectError(await call('POST', '/auth/refresh', { body: { refreshToken: first.body.refreshToken } }), 401, 'UNAUTHORIZED')
})

test('signing out ends the session', async () => {
  const u = await register()
  assert.equal((await call('POST', '/auth/logout', { token: u.token })).status, 204)
  expectError(await call('GET', '/auth/me', { token: u.token }), 401, 'UNAUTHORIZED')
  expectError(await call('POST', '/auth/refresh', { body: { refreshToken: u.refresh } }), 401, 'UNAUTHORIZED')
})

test('an organization is invisible to outsiders', async () => {
  const a = await register()
  const b = await register()
  for (const [method, path, body] of [
    ['GET', `/tenants/${a.tenant}`],
    ['GET', `/tenants/${a.tenant}/members`],
    ['PUT', `/tenants/${a.tenant}`, { name: 'taken over' }],
    ['DELETE', `/tenants/${a.tenant}`],
    ['POST', `/tenants/${a.tenant}/members/invite`, { email: b.email, role: 'admin' }],
    ['DELETE', `/tenants/${a.tenant}/members/${a.id}`],
  ]) {
    expectError(await call(method, path, { token: b.token, body }), 404, 'NOT_FOUND')
  }
  expectError(await call('GET', '/dashboard', { token: b.token, tenant: a.tenant }), 403, 'FORBIDDEN')
  const list = await call('GET', '/tenants', { token: b.token })
  assert.deepEqual(list.body.data.map((t) => t.id), [b.tenant])
})

test('what each role may do', async () => {
  const owner = await register()
  const admin = await register()
  const viewer = await register()
  await join_(owner, admin, 'admin')
  await join_(owner, viewer, 'viewer')
  const members = `/tenants/${owner.tenant}/members`

  assert.equal((await call('GET', `/tenants/${owner.tenant}`, { token: viewer.token })).status, 200)
  expectError(await call('PUT', `/tenants/${owner.tenant}`, { token: viewer.token, body: { name: 'x' } }), 403, 'FORBIDDEN')
  expectError(await call('POST', `${members}/invite`, { token: viewer.token, body: { email: 'x@example.com' } }), 403, 'FORBIDDEN')
  expectError(await call('PUT', `${members}/${viewer.id}`, { token: viewer.token, body: { role: 'admin' } }), 403, 'FORBIDDEN')
  expectError(await call('POST', '/billing/subscribe', { token: viewer.token, tenant: owner.tenant, body: { planId: 'pro' } }), 403, 'FORBIDDEN')

  expectError(await call('PUT', `${members}/${admin.id}`, { token: admin.token, body: { role: 'owner' } }), 403, 'FORBIDDEN')
  expectError(await call('DELETE', `${members}/${owner.id}`, { token: admin.token }), 403, 'FORBIDDEN')
  expectError(await call('DELETE', `/tenants/${owner.tenant}`, { token: admin.token }), 403, 'FORBIDDEN')
  assert.equal((await call('PUT', `${members}/${viewer.id}`, { token: admin.token, body: { role: 'member' } })).status, 204)
  assert.equal((await call('DELETE', `${members}/${viewer.id}`, { token: viewer.token })).status, 204, 'members may leave')
})

test('an organization keeps at least one owner', async () => {
  const owner = await register()
  const other = await register()
  await join_(owner, other, 'member')
  const members = `/tenants/${owner.tenant}/members`
  expectError(await call('PUT', `${members}/${owner.id}`, { token: owner.token, body: { role: 'member' } }), 409, 'LAST_OWNER')
  expectError(await call('DELETE', `${members}/${owner.id}`, { token: owner.token }), 409, 'LAST_OWNER')
  expectError(await call('DELETE', '/auth/account', { token: owner.token }), 409, 'OWNER_REQUIRED')
  assert.equal((await call('PUT', `${members}/${other.id}`, { token: owner.token, body: { role: 'owner' } })).status, 204)
  assert.equal((await call('DELETE', '/auth/account', { token: owner.token })).status, 204)
})

test('the dashboard follows the chosen organization', async () => {
  const owner = await register()
  const guest = await register()
  await join_(owner, guest, 'member')
  const own = await call('GET', '/dashboard', { token: guest.token })
  assert.deepEqual([own.body.members, own.body.activeMembers], [1, 1], 'a new user counts as active')
  const other = await call('GET', '/dashboard', { token: guest.token, tenant: owner.tenant })
  assert.deepEqual([other.body.members, other.body.activeMembers], [2, 2])
})

test('the free plan stops at 5 members, a paid plan lifts the limit', async () => {
  const owner = await register()
  const seat = (i) => invite(owner, `seat${i}@example.com`)
  const tokens = []
  for (let i = 1; i <= 4; i++) tokens.push((await seat(i)).body.token)
  expectError(await seat(5), 402, 'SEAT_LIMIT')
  assert.equal((await seat(4)).status, 201, 'a new link for the same address takes no other seat')
  const sub = await call('POST', '/billing/subscribe', { token: owner.token, body: { planId: 'starter', billingCycle: 'yearly' } })
  assert.equal(sub.body.planId, 'starter')
  tokens.push((await seat(5)).body.token)
  assert.equal(tokens.filter(Boolean).length, 5)
  assert.equal((await call('POST', '/billing/subscription/cancel', { token: owner.token })).body.cancelAtPeriodEnd, true)
  assert.equal((await call('POST', '/billing/subscription/resume', { token: owner.token })).body.cancelAtPeriodEnd, false)

  // Links made on the paid plan do not get more people in than the free plan allows.
  tokens[3] = (await seat(4)).body.token
  assert.equal((await call('POST', '/billing/subscribe', { token: owner.token, body: { planId: 'free' } })).status, 200)
  for (let i = 0; i < 4; i++) assert.equal((await accept(await register(), tokens[i])).status, 200)
  expectError(await accept(await register(), tokens[4]), 402, 'SEAT_LIMIT')
})

test('an invitation is a link that works once', async () => {
  const owner = await register()
  const made = await invite(owner, 'Invited@Example.com', 'viewer')
  const { token, expiresAt } = made.body
  assert.match(token, /^[0-9a-f]{64}$/)
  const days = (Date.parse(expiresAt) - Date.now()) / 86_400_000
  assert.ok(days > 6.9 && days <= 7, `valid for ${days} days`)

  const list = await invitations(owner)
  assert.deepEqual(list.map((i) => [i.email, i.role, i.status]), [['invited@example.com', 'viewer', 'open']])
  assert.ok(!JSON.stringify(list).includes(token), 'the token is shown only once')
  assert.equal((await call('GET', `/tenants/${owner.tenant}/members`, { token: owner.token })).body.length, 1, 'an invitation is no member')

  const seen = await lookup(token)
  assert.deepEqual([seen.status, seen.body.tenantName, seen.body.role], [200, owner.slug, 'viewer'])
  expectError(await call('POST', '/invitations/accept', { body: { token } }), 401, 'UNAUTHORIZED')
  expectError(await accept(owner, token), 409, 'ALREADY_MEMBER')

  const guest = await register()
  assert.deepEqual((await accept(guest, token)).body, { tenantId: owner.tenant, role: 'viewer' })
  assert.equal((await call('GET', `/tenants/${owner.tenant}`, { token: guest.token })).body.userCount, 2)
  expectError(await accept(await register(), token), 404, 'INVITATION_INVALID')
  expectError(await lookup(token), 404, 'INVITATION_INVALID')
  assert.deepEqual(await invitations(owner), [])
  expectError(await invite(owner, guest.email), 409, 'ALREADY_MEMBER')
})

test('two people with the same link: only one gets in', async () => {
  const owner = await register()
  const token = await link(owner, 'race@example.com')
  const people = await Promise.all(Array.from({ length: 6 }, () => register()))
  const results = await Promise.all(people.map((p) => accept(p, token)))
  assert.deepEqual(results.map((r) => r.status).sort(), [200, 404, 404, 404, 404, 404])
  assert.equal((await call('GET', `/tenants/${owner.tenant}/members`, { token: owner.token })).body.length, 2)
})

test('knowing the invited address is not enough', async () => {
  const owner = await register()
  await link(owner, 'boss@example.com', 'admin')
  const stranger = await register('boss@example.com')
  expectError(await call('GET', `/tenants/${owner.tenant}`, { token: stranger.token }), 404, 'NOT_FOUND')
  for (const token of ['', 'boss@example.com', '0'.repeat(64)]) {
    expectError(await accept(stranger, token), 404, 'INVITATION_INVALID')
    expectError(await lookup(token), 404, 'INVITATION_INVALID')
  }
  expectError(await call('POST', '/invitations/accept', { token: stranger.token }), 404, 'INVITATION_INVALID')
})

test('expired, replaced and withdrawn links do not work', async () => {
  const owner = await register()
  const guest = await register()
  const first = await link(owner, 'late@example.com')
  const second = await link(owner, 'late@example.com', 'admin')
  expectError(await accept(guest, first), 404, 'INVITATION_INVALID')
  assert.deepEqual((await invitations(owner)).map((i) => i.role), ['admin'])

  sql(`UPDATE invitations SET expires_at = '2020-01-01T00:00:00.000Z' WHERE tenant_id = '${owner.tenant}'`)
  expectError(await accept(guest, second), 410, 'INVITATION_EXPIRED')
  expectError(await lookup(second), 410, 'INVITATION_EXPIRED')
  assert.deepEqual((await invitations(owner)).map((i) => i.status), ['expired'])

  const third = await link(owner, 'late@example.com')
  const [i] = await invitations(owner)
  const path = `/tenants/${owner.tenant}/invitations/${i.id}`
  expectError(await call('DELETE', path, { token: guest.token }), 404, 'NOT_FOUND')
  assert.equal((await call('DELETE', path, { token: owner.token })).status, 204)
  expectError(await call('DELETE', path, { token: owner.token }), 404, 'NOT_FOUND')
  expectError(await accept(guest, third), 404, 'INVITATION_INVALID')
})

test('only owners and admins see and make invitations; their links end with their role', async () => {
  const owner = await register()
  const admin = await register()
  const viewer = await register()
  await join_(owner, admin, 'admin')
  await join_(owner, viewer, 'viewer')
  await link(owner, 'secret@example.com')
  expectError(await call('GET', `/tenants/${owner.tenant}/invitations`, { token: viewer.token }), 403, 'FORBIDDEN')

  const members = `/tenants/${owner.tenant}/members`
  const made = await call('POST', `${members}/invite`, { token: admin.token, body: { email: 'friend@example.com', role: 'admin' } })
  assert.equal(made.status, 201)
  assert.equal((await call('DELETE', `${members}/${admin.id}`, { token: owner.token })).status, 204)
  expectError(await accept(admin, made.body.token), 404, 'INVITATION_INVALID')
  assert.deepEqual((await invitations(owner)).map((i) => [i.email, i.status]), [['secret@example.com', 'open'], ['friend@example.com', 'no_link']])
})

test('an invitation from before the links needs a new link', async () => {
  const owner = await register()
  oldInvitation(owner, 'old1@example.com', 'admin')
  const old2 = oldInvitation(owner, 'old2@example.com', 'member')
  const state = async () => (await invitations(owner)).map((i) => [i.email, i.role, i.status]).sort()
  const open = [['old1@example.com', 'admin', 'no_link'], ['old2@example.com', 'member', 'no_link']]
  assert.deepEqual(await state(), open)
  assert.equal((await call('GET', `/tenants/${owner.tenant}/members`, { token: owner.token })).body.length, 1)
  assert.equal((await call('GET', '/dashboard', { token: owner.token })).body.pendingInvites, 2)

  // Registering with the address works, but gives no role; the team still sees the invitation.
  const stranger = await register('old1@example.com')
  expectError(await call('GET', `/tenants/${owner.tenant}`, { token: stranger.token }), 404, 'NOT_FOUND')
  assert.deepEqual(await state(), open)

  assert.equal((await accept(stranger, await link(owner, 'old1@example.com', 'viewer'))).body.role, 'viewer')
  assert.deepEqual(await state(), open.slice(1))
  assert.equal((await call('DELETE', `/tenants/${owner.tenant}/invitations/${old2}`, { token: owner.token })).status, 204)
  assert.deepEqual(await state(), [])
})

test('a suspended organization is closed to its members until a platform admin lifts it', async () => {
  const owner = await register()
  const guest = await register()
  await join_(owner, guest, 'admin')
  const token = await link(owner, 'later@example.com')
  const boss = await register()
  sql(`UPDATE users SET is_platform_admin = 1 WHERE id = '${boss.id}'`)
  const org = `/tenants/${owner.tenant}`
  const routes = [
    ['GET', org],
    ['PUT', org, { name: 'renamed' }],
    ['DELETE', org],
    ['GET', `${org}/members`],
    ['POST', `${org}/members/invite`, { email: 'x@example.com' }],
    ['PUT', `${org}/members/${guest.id}`, { role: 'viewer' }],
    ['DELETE', `${org}/members/${guest.id}`],
    ['GET', `${org}/invitations`],
    ['GET', '/dashboard'],
    ['GET', '/billing/subscription'],
    ['POST', '/billing/subscribe', { planId: 'pro' }],
    ['PUT', '/billing/subscription', { planId: 'pro' }],
    ['POST', '/billing/subscription/cancel'],
    ['POST', '/billing/subscription/resume'],
    ['GET', '/billing/invoices'],
    ['GET', '/billing/usage'],
  ]
  assert.equal((await call('POST', `${org}/suspend`, { token: boss.token })).status, 204)
  for (const user of [owner, guest]) {
    for (const [method, path, body] of routes) {
      const r = await call(method, path, { token: user.token, tenant: owner.tenant, body })
      assert.deepEqual([method, path, r.status, r.body?.code], [method, path, 403, 'TENANT_SUSPENDED'])
    }
    expectError(await call('POST', `${org}/activate`, { token: user.token }), 403, 'FORBIDDEN')
  }
  expectError(await call('GET', '/dashboard', { token: owner.token }), 403, 'TENANT_SUSPENDED') // without the header too
  expectError(await lookup(token), 403, 'TENANT_SUSPENDED')
  expectError(await accept(await register(), token), 403, 'TENANT_SUSPENDED')

  // The account and the other organizations keep working; the list names the suspended one, no more.
  assert.equal((await call('GET', '/auth/me', { token: guest.token })).status, 200)
  assert.equal((await call('GET', '/dashboard', { token: guest.token })).status, 200)
  const shown = (await call('GET', '/tenants', { token: guest.token })).body.data.find((t) => t.id === owner.tenant)
  assert.deepEqual([shown.status, shown.name, shown.userCount, shown.ownerId], ['suspended', owner.slug, 0, ''])

  // The platform admin still sees everything and lifts it.
  assert.equal((await call('GET', `${org}/members`, { token: boss.token })).body.length, 2)
  assert.equal((await call('POST', `${org}/activate`, { token: boss.token })).status, 204)
  assert.equal((await call('GET', org, { token: owner.token })).body.name, owner.slug)
  assert.equal((await call('GET', '/dashboard', { token: guest.token, tenant: owner.tenant })).status, 200)
  assert.equal((await accept(await register(), token)).status, 200)
})

test('signing in with GitHub: new account, invited address, address of somebody else', async () => {
  const signIn = async (email) => {
    const state = 'state-of-the-test'
    const r = await fetch(`${BASE}/api/v1/auth/oauth/github/callback?code=${encodeURIComponent(email)}&state=${state}`, {
      redirect: 'manual', headers: { Cookie: `ch_oauth_state=${state}` },
    })
    const to = new URL(r.headers.get('Location'), BASE)
    return { error: to.searchParams.get('oauth_error'), token: new URLSearchParams(to.hash.slice(1)).get('accessToken') }
  }
  const orgs = async (user) => (await call('GET', '/tenants', { token: user.token })).body.data.map((t) => t.id)

  const fresh = await signIn('github1@example.com')
  assert.equal((await orgs(fresh)).length, 1, 'a new account has its own organization')
  assert.deepEqual(await orgs(await signIn('github1@example.com')), await orgs(fresh))

  // GitHub has proven the address, so an invitation from before the links still works this way.
  const owner = await register()
  oldInvitation(owner, 'github2@example.com', 'member')
  const invited = await signIn('github2@example.com')
  const seen = await orgs(invited)
  assert.deepEqual([seen.length, seen.includes(owner.tenant)], [2, true])
  assert.deepEqual(await invitations(owner), [])

  // A link counts whatever the way of signing in; without the link the address gives nothing.
  const token = await link(owner, 'github3@example.com')
  const third = await signIn('github3@example.com')
  assert.equal((await orgs(third)).length, 1)
  assert.equal((await accept(third, token)).status, 200)

  const { email } = await register()
  assert.equal((await signIn(email)).error, 'email_in_use')
})

test('a social sign-in never opens an account with an unproven address', () => {
  assert.equal(mayLink({ status: 'active', email_verified: 0 }, true), false, 'registered with a password by anyone')
  assert.equal(mayLink({ status: 'active', email_verified: 1 }, true), true)
  assert.equal(mayLink({ status: 'active', email_verified: 1 }, false), false)
  assert.equal(mayLink({ status: 'invited', email_verified: 0 }, true), true)
  assert.equal(mayLink({ status: 'invited', email_verified: 0 }, false), false)
})

test('the admin area is for platform admins only', async () => {
  const u = await register()
  const other = await register()
  for (const path of ['/admin/stats', '/admin/users', '/admin/audit']) {
    expectError(await call('GET', path, { token: u.token }), 403, 'FORBIDDEN')
  }
  expectError(await call('POST', `/tenants/${u.tenant}/suspend`, { token: u.token }), 403, 'FORBIDDEN')

  d1('execute', 'DB', '--command', `UPDATE users SET is_platform_admin = 1 WHERE id = '${u.id}'`)
  assert.equal((await call('GET', '/admin/stats', { token: u.token })).status, 200)
  assert.equal((await call('POST', `/tenants/${other.tenant}/suspend`, { token: u.token })).status, 204)
  assert.equal((await call('GET', `/tenants/${other.tenant}`, { token: u.token })).body.status, 'suspended')
})

test('broken requests get a clear answer, never a crash', async () => {
  const u = await register()
  expectError(await call('GET', '/tenants/%E0%A4', { token: u.token }), 400, 'BAD_REQUEST')
  expectError(await call('GET', '/tenants/not-an-id', { token: u.token }), 404, 'NOT_FOUND')
  expectError(await call('GET', '/nothing-here'), 404, 'NOT_FOUND')
  expectError(await call('PATCH', '/tenants'), 405, 'METHOD_NOT_ALLOWED')
  const r = await fetch(`${BASE}/api/v1/auth/login`, { method: 'POST', body: '{not json' })
  assert.equal(r.status, 400)
})
