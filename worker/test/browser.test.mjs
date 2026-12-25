// Uses the built site in a headless Chromium, on the real Worker and a new local database.
// `npm run test:browser` builds first. The browser: `npx playwright install chromium`.

import assert from 'node:assert/strict'
import { createHmac } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { after, before, test } from 'node:test'
import { chromium } from 'playwright'
import { startWorker } from './server.mjs'

const axe = readFileSync(createRequire(import.meta.url).resolve('axe-core/axe.min.js'), 'utf8')
const PASSWORD = 'Correct horse 1'

let worker
let browser
before(async () => {
  worker = await startWorker({ config: 'test/wrangler.browser.jsonc', port: Number(process.env.TEST_PORT ?? 8797) })
  browser = await chromium.launch()
})
after(async () => {
  await browser?.close()
  await worker?.stop()
})

async function call(method, path, { token, tenant, body } = {}) {
  const headers = { 'Content-Type': 'application/json' }
  if (token) headers.Authorization = `Bearer ${token}`
  if (tenant) headers['X-Tenant-ID'] = tenant
  const r = await fetch(`${worker.url}/api/v1${path}`, { method, headers, body: body && JSON.stringify(body) })
  const text = await r.text()
  return { status: r.status, body: text ? JSON.parse(text) : null }
}

let n = 0
async function register(name = `User ${++n}`, tenantName = `Org ${++n}`) {
  const email = `user${++n}@example.com`
  const r = await call('POST', '/auth/register', { body: { name, email, password: PASSWORD, tenantName, tenantSlug: `org-${n}` } })
  assert.equal(r.status, 201, JSON.stringify(r.body))
  return { id: r.body.user.id, name, email, tenant: r.body.user.tenantId, tenantName, tokens: r.body.tokens }
}

/** What is left of a session after 15 minutes: the access token is refused, the refresh token still works. */
const expired = (tokens) => ({ ...tokens, accessToken: `${tokens.accessToken}x` })
const dead = (tokens) => ({ ...expired(tokens), refreshToken: `${tokens.refreshToken}x` })

/** Runs the steps in a browser of their own that holds the given tokens; script errors fail the test. */
async function inBrowser(tokens, steps, options = {}) {
  const context = await browser.newContext({ baseURL: worker.url, viewport: { width: 1280, height: 800 }, locale: 'en-US', ...options })
  context.setDefaultTimeout(8000)
  await context.route(/fonts\.(googleapis|gstatic)\.com/, (route) => route.abort())
  const errors = []
  context.on('weberror', (e) => errors.push(e.error().message))
  const page = await context.newPage()
  try {
    if (tokens) {
      await page.goto('/robots.txt')
      await page.evaluate((t) => localStorage.setItem('cloudhive_tokens', JSON.stringify(t)), tokens)
    }
    await steps(page, context)
    assert.deepEqual(errors, [])
  } finally {
    await context.close()
  }
}

const sees = (page, text) => page.getByText(text).first().waitFor()
const stored = (page) => page.evaluate(() => JSON.parse(localStorage.getItem('cloudhive_tokens')))
const path = (page) => new URL(page.url()).pathname + new URL(page.url()).search

test('a lost network or a server error does not end the session', async () => {
  const u = await register()
  for (const [api, answer] of [
    ['**/api/v1/auth/me', (route) => route.abort()],
    ['**/api/v1/auth/me', (route) => route.fulfill({ status: 503, body: 'busy' })],
    ['**/api/v1/auth/refresh', (route) => route.abort()],
  ]) {
    await inBrowser(api.endsWith('refresh') ? expired(u.tokens) : u.tokens, async (page) => {
      await page.route(api, answer)
      await page.goto('/billing')
      await sees(page, 'Could not reach the server')
      assert.ok(await stored(page), 'the tokens are kept')
      await page.getByRole('button', { name: 'Try again' }).click()
      await sees(page, 'Could not reach the server')
      await page.unroute(api)
      await page.getByRole('button', { name: 'Try again' }).click()
      await sees(page, 'Current Plan')
      assert.equal(path(page), '/billing')
      Object.assign(u.tokens, await stored(page))
    })
  }
})

test('two tabs that renew the session at once stay signed in', async () => {
  const u = await register()
  await inBrowser(expired(u.tokens), async (page, context) => {
    await context.route('**/api/v1/auth/refresh', async (route) => {
      await new Promise((r) => setTimeout(r, 150))
      await route.continue()
    })
    let renewals = 0
    context.on('request', (r) => r.url().endsWith('/auth/refresh') && renewals++)
    const other = await context.newPage()
    await Promise.all([page.goto('/dashboard'), other.goto('/billing')])
    await Promise.all([sees(page, 'Team Members'), sees(other, 'Current Plan')])
    assert.equal(renewals, 1, 'the second tab takes the tokens of the first')
  })
})

test('a reload while the session is renewed keeps it', async () => {
  const u = await register()
  await inBrowser(expired(u.tokens), async (page, context) => {
    let first = true
    const renewed = Promise.withResolvers()
    await context.route('**/api/v1/auth/refresh', async (route) => {
      if (!first) return route.continue()
      first = false
      await route.fetch() // the server has changed the token, the browser never hears of it
      renewed.resolve()
    })
    await page.goto('/dashboard', { waitUntil: 'commit' })
    await renewed.promise
    await page.goto('/dashboard')
    await sees(page, 'Team Members')
  })
})

test('a session that is over: public pages stay, an invitation is kept, other pages ask to sign in', async () => {
  const owner = await register(undefined, 'Bakery')
  const u = await register()
  const made = await call('POST', `/tenants/${owner.tenant}/members/invite`, { token: owner.tokens.accessToken, body: { email: u.email } })
  await inBrowser(dead(u.tokens), async (page) => {
    await page.goto('/')
    await sees(page, 'multi-tenant SaaS')
    assert.equal(path(page), '/')
  })
  await inBrowser(dead(u.tokens), async (page) => {
    await page.goto('/billing')
    await sees(page, 'Welcome back')
    assert.equal(path(page), '/login?redirect=/billing')
  })
  await inBrowser(dead(u.tokens), async (page) => {
    await page.goto(`/invite#${made.body.token}`)
    await sees(page, 'Join Bakery')
    await page.getByRole('link', { name: 'Sign in to join' }).click()
    await page.getByLabel('Email address').fill(u.email)
    await page.getByLabel('Password', { exact: true }).fill(PASSWORD)
    await page.getByRole('button', { name: 'Sign in', exact: true }).click()
    await page.getByRole('button', { name: `Join as ${u.email}` }).click()
    await sees(page, "what's happening with Bakery")
  })
  // While a page is open: back to the same page after signing in.
  await inBrowser(u.tokens, async (page) => {
    await page.goto('/dashboard')
    await sees(page, 'Team Members')
    await page.evaluate((t) => localStorage.setItem('cloudhive_tokens', JSON.stringify(t)), dead(u.tokens))
    await page.getByRole('link', { name: 'Billing', exact: true }).click()
    await sees(page, 'Your session has ended.')
    await sees(page, 'Welcome back')
    assert.equal(path(page), '/login?redirect=/billing')
  })
})

test('a tab never acts for an account that signed in in another tab', async () => {
  const [anna, zoe] = [await register('Anna A'), await register('Zoe Z')]
  await inBrowser(anna.tokens, async (page, context) => {
    await page.goto('/settings')
    await sees(page, 'Anna A')
    const other = await context.newPage()
    await other.goto('/robots.txt')
    await other.evaluate((t) => localStorage.setItem('cloudhive_tokens', JSON.stringify(t)), zoe.tokens)
    await sees(page, 'Zoe Z')
    await other.evaluate(() => localStorage.removeItem('cloudhive_tokens'))
    await sees(page, 'Welcome back')
  })
  // Also when the tab was not told, for example because it was asleep.
  await inBrowser(anna.tokens, async (page) => {
    await page.goto('/settings')
    await page.getByRole('button', { name: 'Danger Zone' }).click()
    await page.getByPlaceholder('delete my account').fill('delete my account')
    await page.evaluate((t) => localStorage.setItem('cloudhive_tokens', JSON.stringify(t)), zoe.tokens)
    await page.getByRole('button', { name: 'Permanently Delete Account' }).click()
    await sees(page, 'Zoe Z')
  })
  for (const u of [anna, zoe]) {
    assert.equal((await call('POST', '/auth/login', { body: { email: u.email, password: PASSWORD } })).status, 200, `${u.name} still has an account`)
  }
})

test('sign-in with GitHub works, but a link made by somebody else signs nobody in', async () => {
  const [me, other] = [await register('Me Myself'), await register('Some Stranger')]
  const link = `/oauth/callback#${new URLSearchParams(other.tokens)}`
  await inBrowser(me.tokens, async (page) => {
    await page.goto(link)
    await sees(page, 'Welcome back, Me')
    assert.equal((await stored(page)).refreshToken, me.tokens.refreshToken)
  })
  await inBrowser(null, async (page, context) => {
    await page.goto(link)
    await sees(page, 'Sign-in expired. Please try again.')
    assert.equal(await stored(page), null)

    // GitHub sends the browser back at once; test/worker.ts answers for its API.
    await context.route('**/api/v1/auth/oauth/github', async (route) => {
      const { location, 'set-cookie': cookie } = (await route.fetch({ maxRedirects: 0 })).headers()
      const q = new URL(location).searchParams
      const back = `${q.get('redirect_uri')}?code=octo%40example.com&state=${q.get('state')}`
      await route.fulfill({ headers: { 'Content-Type': 'text/html', 'Set-Cookie': cookie }, body: `<script>location.href = ${JSON.stringify(back)}</script>` })
    })
    await page.getByRole('button', { name: 'GitHub' }).click()
    await sees(page, 'Welcome back, Test')
    assert.equal(path(page), '/dashboard')
  })
})

test('an unknown address says so', async () => {
  const u = await register()
  await inBrowser(null, async (page) => {
    await page.goto('/nothing/here')
    await sees(page, 'This page does not exist')
    assert.equal(await page.title(), 'Page not found')
    await page.getByRole('link', { name: 'Go to the home page' }).click()
    await sees(page, 'multi-tenant SaaS')
  })
  await inBrowser(u.tokens, async (page) => {
    await page.goto('/admin/nope')
    await page.getByRole('link', { name: 'Go to the dashboard' }).click()
    await sees(page, 'Team Members')
  })
})

test('a page whose files are gone after a new version loads the new version', async () => {
  const u = await register()
  const chunk = /\/assets\/BillingView.*\.js/
  const homePage = (route) => route.fulfill({ contentType: 'text/html', body: '<!DOCTYPE html>' })
  await inBrowser(u.tokens, async (page) => {
    await page.goto('/dashboard')
    await sees(page, 'Team Members')
    await page.route(chunk, homePage, { times: 1 })
    await page.getByRole('link', { name: 'Billing', exact: true }).click()
    await sees(page, 'Current Plan')
    assert.equal(path(page), '/billing')
  })
  await inBrowser(u.tokens, async (page, context) => {
    await page.goto('/dashboard')
    await sees(page, 'Team Members')
    await page.route(chunk, homePage)
    await page.getByRole('link', { name: 'Billing', exact: true }).click()
    await sees(page, 'Could not load this page') // once, without going round in circles
    await page.unroute(chunk)
    await page.getByRole('button', { name: 'Try again' }).click()
    await sees(page, 'Current Plan')

    // Without a network the open page stays.
    await context.setOffline(true)
    await page.getByRole('link', { name: 'Settings', exact: true }).click()
    await sees(page, 'Could not load this page')
    await sees(page, 'Current Plan')
  })
})

test('billing and team say when they could not be loaded', async () => {
  const u = await register()
  await call('POST', '/billing/subscribe', { token: u.tokens.accessToken, body: { planId: 'enterprise' } })
  await inBrowser(u.tokens, async (page) => {
    const api = '**/api/v1/billing/subscription'
    const go = Promise.withResolvers()
    await page.route(api, async (route) => {
      await go.promise
      await route.fulfill({ status: 500, contentType: 'application/json', body: '{"code":"INTERNAL","message":"internal server error"}' })
    })
    await page.goto('/billing')
    await page.getByRole('status', { name: 'Loading' }).waitFor()
    assert.equal(await page.getByText('No active subscription').count(), 0)
    go.resolve()
    await sees(page, 'Could not load your billing')
    assert.equal(await page.getByText('No active subscription').count(), 0)
    await page.unroute(api)
    await page.getByRole('button', { name: 'Try again' }).click()
    await sees(page, 'Renews on')

    const members = '**/api/v1/tenants/*/members'
    await page.route(members, (route) => route.abort())
    await page.goto('/settings?tab=team')
    await sees(page, 'Could not load the team')
    await page.unroute(members)
    await page.getByRole('button', { name: 'Try again' }).click()
    await sees(page, `${u.name} (you)`)
    await page.getByRole('button', { name: 'Create link' }).waitFor()
  })
})

test('registering an organization with a long, a Thai and a taken name', async () => {
  const taken = 'The International Association of Very Friendly Coffee Roasters'
  for (const [name, result] of [
    [taken, 'Welcome back'],
    ['บริษัท กาแฟดี จำกัด', 'Welcome back'],
    [taken, 'This organization name is already taken'],
    ['x'.repeat(101), 'organization name must be at most 100 characters'],
  ]) {
    await inBrowser(null, async (page) => {
      await page.goto('/register')
      await page.getByLabel('Full name').fill('Jane Doe')
      await page.getByLabel('Work email').fill(`jane${++n}@example.com`)
      await page.getByLabel('Password', { exact: true }).fill(PASSWORD)
      await page.getByLabel('Confirm password').fill(PASSWORD)
      await page.getByLabel('Organization name').fill(name)
      await page.getByRole('button', { name: 'Create account' }).click()
      await sees(page, result)
    })
  }
})

test('sign out and register a second organization with a Thai name, without a reload', async () => {
  await inBrowser(null, async (page) => {
    const refused = []
    page.on('response', (r) => r.status() >= 400 && refused.push(`${r.status()} ${r.url()}`))
    await page.goto('/register')
    for (const name of ['ร้านกาแฟ', 'ร้านขนมปัง']) {
      await page.getByLabel('Full name').fill('Jane Doe')
      await page.getByLabel('Work email').fill(`jane${++n}@example.com`)
      await page.getByLabel('Password', { exact: true }).fill(PASSWORD)
      await page.getByLabel('Confirm password').fill(PASSWORD)
      await page.getByLabel('Organization name').fill(name)
      await page.getByRole('button', { name: 'Create account' }).click()
      await sees(page, 'Welcome back, Jane')
      await page.locator('aside').getByRole('link', { name: 'Billing' }).click()
      await sees(page, 'Current Plan')
      await page.getByRole('button', { name: 'Sign out' }).click()
      await page.waitForURL('**/login')
      await page.getByRole('link', { name: 'Create one now' }).click()
    }
    assert.deepEqual(refused, [], 'nothing is asked for after signing out')
  })
})

test('forms name the real problem', async () => {
  const u = await register()
  await inBrowser(null, async (page) => {
    const signIn = async (password) => {
      await page.getByLabel('Email address').fill(u.email)
      await page.getByLabel('Password', { exact: true }).fill(password)
      await page.getByRole('button', { name: 'Sign in', exact: true }).click()
    }
    await page.goto('/login')
    await signIn('Wrong password 1')
    await page.getByRole('alert').getByText('Invalid email or password').waitFor()
    await page.route('**/api/**', (route) => route.abort())
    await signIn(PASSWORD)
    await page.getByRole('alert').getByText('Could not reach the server').waitFor()
  })
  await inBrowser(u.tokens, async (page) => {
    await page.goto('/settings')
    await page.getByLabel('Full name').fill('')
    await page.getByRole('button', { name: 'Save Changes' }).click()
    await sees(page, 'name is required')

    await page.getByRole('button', { name: 'Security' }).click()
    const change = async (current) => {
      await page.getByLabel('Current password').fill(current)
      await page.getByLabel('New password', { exact: true }).fill('Another password 2')
      await page.getByLabel('Confirm new password').fill('Another password 2')
      await page.getByRole('button', { name: 'Update Password' }).click()
    }
    await change('Wrong password 1')
    await sees(page, 'This is not your current password')
    await page.route('**/api/**', (route) => route.abort())
    await change(PASSWORD)
    await sees(page, 'Could not reach the server')
    await page.unroute('**/api/**')
    await change(PASSWORD)
    await sees(page, 'All other devices have been signed out.')
    await page.getByRole('link', { name: 'Billing', exact: true }).click()
    await sees(page, 'Current Plan') // still signed in
  })
})

test('an invitation that could not be loaded can be tried again', async () => {
  const [owner, guest] = [await register(undefined, 'Library'), await register()]
  const made = await call('POST', `/tenants/${owner.tenant}/members/invite`, { token: owner.tokens.accessToken, body: { email: guest.email } })
  await inBrowser(guest.tokens, async (page) => {
    await page.route('**/api/**', (route) => route.abort())
    await page.goto(`/invite#${made.body.token}`)
    await sees(page, 'Could not reach the server')
    assert.equal(await page.getByText('Ask the person who invited you').count(), 0)
    await page.unroute('**/api/**')
    await page.getByRole('button', { name: 'Try again' }).click()
    await sees(page, 'Join Library')
    await page.getByRole('button', { name: `Join as ${guest.email}` }).waitFor()
  })
})

/** The code of an authenticator app. */
function appCode(secret) {
  const bits = [...secret].map((c) => 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'.indexOf(c).toString(2).padStart(5, '0')).join('')
  const step = Buffer.alloc(8)
  step.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30_000)))
  const h = createHmac('sha1', Buffer.from(bits.match(/.{8}/g).map((b) => parseInt(b, 2)))).update(step).digest()
  return String((h.readUInt32BE(h[19] & 15) & 0x7fffffff) % 1_000_000).padStart(6, '0')
}

test('without the phone: sign in and switch two-factor off with recovery codes', async () => {
  const u = await register()
  const { secret, recoveryCodes } = (await call('POST', '/auth/mfa/setup', { token: u.tokens.accessToken })).body
  assert.equal((await call('POST', '/auth/mfa/verify', { token: u.tokens.accessToken, body: { code: appCode(secret) } })).status, 200)
  await inBrowser(null, async (page) => {
    await page.goto('/login?redirect=/settings')
    await page.getByLabel('Email address').fill(u.email)
    await page.getByLabel('Password', { exact: true }).fill(PASSWORD)
    await page.getByRole('button', { name: 'Sign in', exact: true }).click()
    await page.getByLabel('Authentication code').fill(recoveryCodes[0])
    assert.equal(await page.getByText('Login failed').count(), 0, 'asking for the code is no failure')
    await page.getByRole('button', { name: 'Sign in', exact: true }).click()
    await page.getByRole('button', { name: 'Security' }).click()
    page.once('dialog', (d) => d.accept(recoveryCodes[1]))
    await page.getByRole('switch', { name: 'Two-factor authentication' }).click()
    await sees(page, 'Two-factor authentication has been disabled.')
  })
})

test('admin lists: search everywhere, filters start at page 1, today is today', async () => {
  const boss = await register('Big Boss', 'Head office')
  const old = await register('Zelda Oldest', 'Zebra crossing')
  worker.sql(`UPDATE users SET is_platform_admin = 1 WHERE id = '${boss.id}';
    UPDATE users SET created_at = '2020-01-01T00:00:00.000Z' WHERE id = '${old.id}';
    UPDATE tenants SET created_at = '2020-01-01T00:00:00.000Z', plan = 'pro' WHERE id = '${old.tenant}';
    WITH RECURSIVE k(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM k WHERE i < 45)
      INSERT INTO tenants (id, name, slug) SELECT 'filler-' || i, 'Filler ' || i, 'filler-' || i FROM k;
    WITH RECURSIVE k(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM k WHERE i < 45)
      INSERT INTO users (id, email, first_name) SELECT 'filler-' || i, 'filler' || i || '@example.com', 'Filler ' || i FROM k;
    DELETE FROM audit_logs;
    WITH RECURSIVE k(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM k WHERE i < 60)
      INSERT INTO audit_logs (id, user_id, action, resource, created_at) SELECT 'log-' || i, '${boss.id}', 'user.login', 'user', '2026-06-11T02:00:00.000Z' FROM k;
    INSERT INTO audit_logs (id, user_id, action, resource, created_at) VALUES ('log-old', '${old.id}', 'user.registered', 'user', '2026-06-09T12:00:00.000Z')`)
  const rows = (page) => page.locator('tbody tr:not(.animate-pulse)')
  const count = async (page, want) => {
    for (let i = 0; i < 40 && (await rows(page).count()) !== want; i++) await page.waitForTimeout(100)
    assert.equal(await rows(page).count(), want)
  }
  await inBrowser(boss.tokens, async (page) => {
    await page.goto('/admin/tenants')
    await count(page, 20)
    await page.getByRole('button', { name: 'Next' }).click()
    await sees(page, 'Showing 21-40')
    await page.getByLabel('Search by name or slug').fill('zebra')
    await count(page, 1)
    await sees(page, 'Showing 1-1 of 1')
    await page.getByLabel('Search by name or slug').fill('')
    await count(page, 20)
    await page.getByLabel('Plan').selectOption('pro')
    await count(page, 1)
    await page.getByLabel('Status').selectOption('suspended')
    await sees(page, 'No tenants found')

    await page.goto('/admin/users')
    await count(page, 20)
    await page.getByRole('button', { name: 'Next' }).click()
    await page.getByLabel('Search').fill('zelda')
    await count(page, 1)
    await sees(page, 'Page 1 of 1')

    // In Mexico City all of the 60 entries are from the evening of 10 June.
    await page.goto('/admin/audit')
    await count(page, 25)
    await page.getByRole('button', { name: 'Next' }).click()
    await page.getByLabel('Search').fill('zelda')
    await count(page, 1)
    await page.getByRole('button', { name: 'Reset filters' }).click()
    await page.getByLabel('From').fill('2026-06-10')
    await page.getByLabel('To', { exact: true }).fill('2026-06-10')
    await sees(page, 'of 60 entries')
  }, { timezoneId: 'America/Mexico_City' })
})

test('screen readers and keyboards: no serious axe finding, the closed menu is out of the way', async () => {
  const u = await register()
  worker.sql(`UPDATE users SET is_platform_admin = 1 WHERE id = '${u.id}'`)
  const all = []
  const check = async (page, where) => {
    await page.evaluate(axe)
    const found = await page.evaluate(async () => {
      const { violations } = await window.axe.run(document, { runOnly: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'] })
      return violations.filter((v) => ['critical', 'serious'].includes(v.impact)).map((v) => `${v.id}: ${v.nodes.map((x) => x.target).join(', ')}`)
    })
    all.push(...found.map((f) => `${where}: ${f}`))
  }
  const quiet = { reducedMotion: 'reduce' }
  for (const viewport of [{ width: 390, height: 800 }, { width: 1280, height: 800 }]) {
    await inBrowser(null, async (page) => {
      for (const address of ['/', '/login', '/register', '/invite', '/nothing-here']) {
        await page.goto(address, { waitUntil: 'networkidle' })
        await check(page, `${address} ${viewport.width}`)
      }
    }, { viewport, ...quiet })
    await inBrowser(u.tokens, async (page) => {
      for (const address of ['/dashboard', '/billing', '/settings', '/settings?tab=team', '/admin', '/admin/tenants', '/admin/users', '/admin/audit']) {
        await page.goto(address, { waitUntil: 'networkidle' })
        await check(page, `${address} ${viewport.width}`)
      }
      await page.goto('/settings', { waitUntil: 'networkidle' })
      for (const tab of ['Security', 'Danger Zone']) {
        await page.getByRole('button', { name: tab }).click()
        await check(page, `${tab} ${viewport.width}`)
      }
    }, { viewport, ...quiet })
  }
  assert.deepEqual(all, [])
  await inBrowser(u.tokens, async (page) => {
    await page.goto('/dashboard', { waitUntil: 'networkidle' })
    await page.keyboard.press('Tab')
    assert.equal(await page.evaluate(() => document.activeElement.getAttribute('aria-label')), 'Open menu')
    await page.keyboard.press('Enter')
    await page.getByRole('link', { name: 'Billing', exact: true }).click()
    await sees(page, 'Current Plan')
  }, { viewport: { width: 390, height: 800 } })
})

test('headers, robots.txt, sitemap and the picture of a shared link', async () => {
  const get = (p) => fetch(`${worker.url}${p}`)
  for (const p of ['/', '/login', '/nothing-here', '/api/v1/billing/plans']) assert.equal((await get(p)).headers.get('X-Content-Type-Options'), 'nosniff', p)
  const home = await get('/')
  assert.equal(home.headers.get('X-Frame-Options'), 'DENY')
  assert.match(home.headers.get('Content-Security-Policy'), /frame-ancestors 'none'/)
  assert.ok(home.headers.get('Referrer-Policy'))
  assert.match((await get('/robots.txt')).headers.get('Content-Type'), /^text\/plain/)
  assert.match((await get('/sitemap.xml')).headers.get('Content-Type'), /xml/)
  const html = await home.text()
  const picture = html.match(/property="og:image" content="https:\/\/cloudhive\.kasion\.dev([^"]+)"/)[1]
  assert.match((await get(picture)).headers.get('Content-Type'), /^image\//)
})
