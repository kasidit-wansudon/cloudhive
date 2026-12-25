// Runs the real Worker with `wrangler dev` on a new local D1 database and calls it over HTTP.
// cmd/api/v1_test.go checks the same rules on the Go server.

import assert from 'node:assert/strict'
import { execFileSync, spawn } from 'node:child_process'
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

/** Adds a registered user to the owner's organization. */
async function join_(owner, user, role) {
  const r = await call('POST', `/tenants/${owner.tenant}/members/invite`, { token: owner.token, body: { email: user.email, role } })
  assert.equal(r.status, 201, JSON.stringify(r.body))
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
  const invite = (i) => call('POST', `/tenants/${owner.tenant}/members/invite`, { token: owner.token, body: { email: `seat${i}-${owner.slug}@example.com` } })
  for (let i = 1; i <= 4; i++) assert.equal((await invite(i)).status, 201)
  expectError(await invite(5), 402, 'SEAT_LIMIT')
  const sub = await call('POST', '/billing/subscribe', { token: owner.token, body: { planId: 'starter', billingCycle: 'yearly' } })
  assert.equal(sub.body.planId, 'starter')
  assert.equal((await invite(5)).status, 201)
  assert.equal((await call('POST', '/billing/subscription/cancel', { token: owner.token })).body.cancelAtPeriodEnd, true)
  assert.equal((await call('POST', '/billing/subscription/resume', { token: owner.token })).body.cancelAtPeriodEnd, false)
})

test('an invited address becomes a member after registering', async () => {
  const owner = await register()
  const email = 'invited@example.com'
  await join_(owner, { email }, 'member')
  expectError(await call('POST', '/auth/login', { body: { email, password: PASSWORD } }), 401, 'INVALID_CREDENTIALS')
  const u = await register(email)
  const list = await call('GET', '/tenants', { token: u.token })
  assert.deepEqual(new Set(list.body.data.map((t) => t.id)), new Set([owner.tenant, u.tenant]))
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
