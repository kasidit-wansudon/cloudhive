// Runs the real Worker with `wrangler dev` on a new local D1 database and calls it over HTTP.
// cmd/api/v1_test.go checks the same rules on the Go server.

import assert from 'node:assert/strict'
import { execFileSync, spawn } from 'node:child_process'
import { createHmac, generateKeyPairSync, randomUUID, sign } from 'node:crypto'
import { mkdtempSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { after, before, test } from 'node:test'
import { mayLink } from '../src/link.ts'
import { addMonths } from '../src/months.ts'
import { network } from '../src/network.ts'

const PORT = Number(process.env.TEST_PORT ?? 8799)
const BASE = `http://127.0.0.1:${PORT}`
const root = join(import.meta.dirname, '..')
const wrangler = join(root, 'node_modules/wrangler/bin/wrangler.js')
const state = mkdtempSync(join(tmpdir(), 'cloudhive-test-'))
const common = ['--config', 'test/wrangler.jsonc', '--persist-to', state]
const env = { ...process.env, CI: '1', WRANGLER_SEND_METRICS: 'false' }

const google = generateKeyPairSync('rsa', { modulusLength: 2048 })
const googleKey = btoa(JSON.stringify({ ...google.publicKey.export({ format: 'jwk' }), kid: 'test', alg: 'RS256', use: 'sig' }))

let server
let output = ''

const d1 = (...args) => execFileSync(process.execPath, [wrangler, 'd1', ...args, '--local', ...common], { cwd: root, env, stdio: 'pipe' })

before(async () => {
  d1('migrations', 'apply', 'DB')
  server = spawn(process.execPath, [wrangler, 'dev', ...common, '--ip', '127.0.0.1', '--port', String(PORT), '--inspector-port', String(PORT + 1), '--var', `TEST_GOOGLE_KEY:${googleKey}`], { cwd: root, env })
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

async function call(method, path, { token, tenant, body, slow } = {}) {
  const headers = { 'Content-Type': 'application/json' }
  if (token) headers.Authorization = `Bearer ${token}`
  if (tenant) headers['X-Tenant-ID'] = tenant
  if (slow) headers['X-Test-Slow'] = '1'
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

const refresh = (refreshToken, slow) => call('POST', '/auth/refresh', { body: { refreshToken }, slow })

test('a refresh token works once; using it again later ends the session', async () => {
  const u = await register()
  const first = await refresh(u.refresh)
  assert.equal(first.status, 200)
  sql(`UPDATE refresh_tokens SET revoked_at = '${new Date(Date.now() - 20_000).toISOString()}' WHERE user_id = '${u.id}' AND revoked = 1`)
  expectError(await refresh(u.refresh), 401, 'UNAUTHORIZED')
  expectError(await refresh(first.body.refreshToken), 401, 'UNAUTHORIZED')
})

test('a refresh whose answer got lost can be repeated at once, but not after signing out', async () => {
  const u = await register()
  // Also when the second request arrives while the first is still at work.
  const answers = await Promise.all([1, 2, 3].map(() => refresh(u.refresh, true)))
  assert.deepEqual(answers.map((r) => r.status), [200, 200, 200])
  for (const { body } of answers) assert.equal((await refresh(body.refreshToken)).status, 200)
  assert.equal((await call('POST', '/auth/logout', { token: answers[0].body.accessToken })).status, 204)
  expectError(await refresh(u.refresh), 401, 'UNAUTHORIZED')
  expectError(await refresh(answers[1].body.refreshToken), 401, 'UNAUTHORIZED')
})

const login = (u, mfaCode, password = PASSWORD) => call('POST', '/auth/login', { body: { email: u.email, password, mfaCode } })
const forgetAttempts = () => sql(`UPDATE attempts SET expires_at = '2020-01-01T00:00:00.000Z'`)

test('after ten wrong passwords the right one has to wait, for this address only', async () => {
  const u = await register()
  for (let i = 0; i < 4; i++) expectError(await login(u, undefined, 'wrong password'), 401, 'INVALID_CREDENTIALS')
  assert.equal((await login(u)).status, 200, 'a right password starts the count again')
  const answers = await Promise.all(Array.from({ length: 14 }, () => login(u, undefined, 'wrong password')))
  assert.deepEqual(answers.map((r) => r.status).sort(), [...Array(10).fill(401), ...Array(4).fill(429)])
  expectError(await login(u), 429, 'TOO_MANY_ATTEMPTS')
  assert.equal((await login(await register())).status, 200)
  forgetAttempts()
  assert.equal((await login(u)).status, 200)

  assert.equal(network('203.0.113.7'), '203.0.113.7')
  assert.equal(network('2001:db8:1:2:3:4:5:6'), network('2001:db8:1:2::9'), 'an IPv6 customer has a whole /64')
  assert.equal(network('2001:db8::1'), '2001:db8:0:0')
})

/** The code of an authenticator app, `ahead` steps of 30 seconds from now. */
function appCode(secret, ahead = 0) {
  const bits = [...secret].map((c) => 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'.indexOf(c).toString(2).padStart(5, '0')).join('')
  const key = Buffer.from(bits.match(/.{8}/g).map((b) => parseInt(b, 2)))
  const step = Buffer.alloc(8)
  step.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30_000) + ahead))
  const h = createHmac('sha1', key).update(step).digest()
  return String((h.readUInt32BE(h[19] & 15) & 0x7fffffff) % 1_000_000).padStart(6, '0')
}

async function enableMfa(token) {
  const { secret, recoveryCodes } = (await call('POST', '/auth/mfa/setup', { token })).body
  assert.equal((await call('POST', '/auth/mfa/verify', { token, body: { code: appCode(secret) } })).status, 200)
  return { secret, recoveryCodes }
}

test('a two-factor code works once and cannot be guessed; recovery codes also switch it off', async () => {
  const u = await register()
  const { secret, recoveryCodes } = await enableMfa(u.token)
  expectError(await login(u), 401, 'MFA_REQUIRED')
  const code = appCode(secret)
  assert.equal((await login(u, code)).status, 200)
  expectError(await login(u, code), 401, 'MFA_INVALID')
  assert.equal((await login(u, recoveryCodes[0])).status, 200)
  expectError(await login(u, recoveryCodes[0]), 401, 'MFA_INVALID')

  const answers = await Promise.all(Array.from({ length: 12 }, () => login(u, 'no code')))
  assert.equal(answers.filter((r) => r.status === 401).length, 9, 'one wrong code was counted before')
  expectError(await login(u, recoveryCodes[1]), 429, 'TOO_MANY_ATTEMPTS')
  forgetAttempts()

  const disable = (c) => call('POST', '/auth/mfa/disable', { token: u.token, body: { code: c } })
  expectError(await disable(recoveryCodes[0]), 400, 'MFA_INVALID')
  assert.equal((await disable(recoveryCodes[1])).status, 204)
  assert.equal((await login(u)).status, 200)
})

test('Google sign-in takes a recovery code; its account has no password to change', async () => {
  const b64 = (v) => Buffer.from(JSON.stringify(v)).toString('base64url')
  const now = Math.floor(Date.now() / 1000)
  const claims = {
    iss: 'https://securetoken.google.com/test-project', aud: 'test-project', sub: 'g1', iat: now, exp: now + 600,
    email: 'google1@example.com', email_verified: true, name: `Very ${'long '.repeat(60)}name`, firebase: { sign_in_provider: 'google.com' },
  }
  const signed = `${b64({ alg: 'RS256', kid: 'test' })}.${b64(claims)}`
  const idToken = `${signed}.${sign('sha256', Buffer.from(signed), google.privateKey).toString('base64url')}`
  const signIn = (mfaCode) => call('POST', '/auth/firebase', { body: { idToken, mfaCode } })

  const first = await signIn()
  assert.equal(first.status, 200, JSON.stringify(first.body))
  assert.ok(first.body.user.name.length <= 100)
  const token = first.body.tokens.accessToken
  expectError(await call('PUT', '/auth/password', { token, body: { currentPassword: 'x', newPassword: PASSWORD } }), 400, 'NO_PASSWORD')
  const { recoveryCodes } = await enableMfa(token)
  expectError(await signIn(), 401, 'MFA_REQUIRED')
  assert.equal((await signIn(recoveryCodes[0])).status, 200)
  expectError(await signIn(recoveryCodes[0]), 401, 'MFA_INVALID')
})

test('changing the password ends every other session at once and goes on in this one', async () => {
  const u = await register()
  const elsewhere = (await login(u)).body.tokens
  const change = (currentPassword) => call('PUT', '/auth/password', { token: u.token, body: { currentPassword, newPassword: 'another good password' } })
  expectError(await change('wrong password'), 400, 'INVALID_PASSWORD')
  const changed = await change(PASSWORD)
  assert.equal(changed.status, 200)
  for (const token of [u.token, elsewhere.accessToken]) expectError(await call('GET', '/auth/me', { token }), 401, 'UNAUTHORIZED')
  for (const token of [u.refresh, elsewhere.refreshToken]) expectError(await refresh(token), 401, 'UNAUTHORIZED')
  assert.equal((await call('GET', '/auth/me', { token: changed.body.accessToken })).status, 200)
  assert.equal((await refresh(changed.body.refreshToken)).status, 200)
  assert.equal((await login(u, undefined, 'another good password')).status, 200)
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

test('of two owners who leave at the same moment, one stays', async () => {
  const steps = [
    (u, org) => ['PUT', `${org}/members/${u.id}`, { role: 'member' }],
    (u, org) => ['DELETE', `${org}/members/${u.id}`],
    () => ['DELETE', '/auth/account'],
  ]
  for (const step of steps) {
    for (let i = 0; i < 4; i++) {
      const pair = [await register(), await register()]
      const guest = await register()
      await join_(pair[0], pair[1], 'admin')
      await join_(pair[0], guest, 'member')
      const org = `/tenants/${pair[0].tenant}`
      assert.equal((await call('PUT', `${org}/members/${pair[1].id}`, { token: pair[0].token, body: { role: 'owner' } })).status, 204)
      const answers = await Promise.all(pair.map((u) => {
        const [method, path, body] = step(u, org)
        return call(method, path, { token: u.token, body, slow: true })
      }))
      assert.deepEqual(answers.map((r) => r.status).sort(), [204, 409])
      const members = (await call('GET', `${org}/members`, { token: guest.token })).body
      assert.equal(members.filter((m) => m.role === 'owner').length, 1)
    }
  }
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

test('a canceled plan ends with its period, the others renew', async () => {
  const owner = await register()
  const get = async (path) => (await call('GET', path, { token: owner.token })).body
  const over = (extra) => sql(`UPDATE subscriptions SET created_at = '2026-01-31T10:00:00.000Z', current_period_start = '2026-01-31T10:00:00.000Z',
    current_period_end = '2026-02-28T10:00:00.000Z' ${extra} WHERE tenant_id = '${owner.tenant}'`)
  await call('POST', '/billing/subscribe', { token: owner.token, body: { planId: 'pro' } })

  over('')
  const sub = await get('/billing/subscription')
  assert.equal(sub.planId, 'pro')
  const [start, end] = [Date.parse(sub.currentPeriodStart), Date.parse(sub.currentPeriodEnd)]
  assert.ok(start <= Date.now() && Date.now() < end, `${sub.currentPeriodStart} - ${sub.currentPeriodEnd}`)

  for (let i = 1; i <= 5; i++) await join_(owner, await register(), 'member')
  over(', cancel_at_period_end = 1')
  expectError(await invite(owner, 'late-guest@example.com'), 402, 'SEAT_LIMIT')
  assert.equal(await get('/billing/subscription'), null)
  const dash = await get('/dashboard')
  assert.deepEqual([dash.plan.id, dash.monthlyCost, dash.members], ['free', 0, 6])
  assert.equal((await get('/tenants')).data[0].plan, 'free')
  expectError(await call('POST', '/billing/subscription/resume', { token: owner.token }), 404, 'NO_SUBSCRIPTION')

  const day = (from, n) => addMonths(new Date(`${from}T10:00:00Z`), n).toISOString().slice(0, 10)
  assert.deepEqual([day('2026-01-31', 1), day('2026-01-31', 2), day('2026-12-15', 1), day('2028-02-29', 12)], ['2026-02-28', '2026-03-31', '2027-01-15', '2029-02-28'])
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

test('names, settings and the audit log have a limit', async () => {
  const u = await register()
  const name = 'ก'.repeat(101)
  const invalid = async (field, r) => {
    expectError(await r, 422, 'VALIDATION_ERROR')
    assert.ok((await r).body.details[field], JSON.stringify((await r).body))
  }
  const put = (body) => call('PUT', `/tenants/${u.tenant}`, { token: u.token, body })
  await invalid('name', call('PUT', '/auth/profile', { token: u.token, body: { name } }))
  await invalid('name', call('POST', '/tenants', { token: u.token, body: { name, slug: 'long-name' } }))
  await invalid('tenantName', call('POST', '/auth/register', { body: { name: 'X', email: 'long@example.com', password: PASSWORD, tenantName: name, tenantSlug: 'long-name' } }))
  await invalid('name', put({ name }))
  await invalid('settings', put({ settings: { text: 'x'.repeat(5000) } }))
  await invalid('settings', put({ settings: Object.fromEntries(Array.from({ length: 900 }, (_, i) => [`key${i}`, null])) }))
  await invalid('logoUrl', put({ logoUrl: 'javascript:alert(1)' }))
  assert.equal((await put({ settings: { text: 'x'.repeat(3000) } })).status, 200)
  await invalid('settings', put({ settings: { more: 'x'.repeat(3000) } }))

  assert.equal((await put({ name: 'ก'.repeat(100), logoUrl: 'https://example.com/logo.png', junk: 'secret junk' })).status, 200)
  sql(`UPDATE users SET is_platform_admin = 1 WHERE id = '${u.id}'`)
  const [entry] = (await call('GET', '/admin/audit', { token: u.token })).body
  assert.deepEqual(entry.details, { name: 'ก'.repeat(100), settings: { logoUrl: 'https://example.com/logo.png' } })
})

test('the list of organizations: search, status and plan', async () => {
  const boss = await register()
  const other = await register()
  sql(`UPDATE users SET is_platform_admin = 1 WHERE id = '${boss.id}'`)
  const name = `บริษัท 100%_${'ก'.repeat(80)}`
  assert.equal((await call('PUT', `/tenants/${other.tenant}`, { token: other.token, body: { name } })).status, 200)
  await call('POST', '/billing/subscribe', { token: other.token, body: { planId: 'enterprise' } })
  const list = async (query) => {
    const r = await call('GET', `/tenants?${new URLSearchParams(query)}`, { token: boss.token })
    assert.equal(r.status, 200, JSON.stringify(r.body))
    return r.body.data.map((t) => t.id)
  }
  assert.deepEqual(await list({ search: name }), [other.tenant])
  assert.deepEqual(await list({ search: '100%_' }), [other.tenant])
  assert.deepEqual(await list({ plan: 'enterprise' }), [other.tenant])
  assert.deepEqual(await list({ plan: 'enterprise', status: 'suspended' }), [])
  assert.deepEqual(await list({ page: '99999999999999999999' }), [])
  assert.ok((await list({ status: 'active' })).includes(other.tenant))
})

test('broken requests get a clear answer, never a crash', async () => {
  const u = await register()
  expectError(await call('GET', '/tenants/%E0%A4', { token: u.token }), 400, 'BAD_REQUEST')
  expectError(await call('GET', '/tenants/not-an-id', { token: u.token }), 404, 'NOT_FOUND')
  expectError(await call('GET', '/nothing-here'), 404, 'NOT_FOUND')
  expectError(await call('PATCH', '/tenants'), 405, 'METHOD_NOT_ALLOWED')
  const r = await fetch(`${BASE}/api/v1/auth/login`, { method: 'POST', body: '{not json' })
  assert.equal(r.status, 400)
  assert.equal(r.headers.get('X-Content-Type-Options'), 'nosniff')
  for (const path of ['constructor', 'constructor/callback', 'nobody']) {
    const start = await fetch(`${BASE}/api/v1/auth/oauth/${path}`, { redirect: 'manual' })
    assert.deepEqual([start.status, start.headers.get('Location')], [302, '/login?oauth_error=unknown_provider'])
  }
})
