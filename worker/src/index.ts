// CloudHive on Cloudflare: serves the Vue SPA (static assets) and the /api/v1 JSON API (D1).

import { type Env, HttpError, json } from './lib'
import { type Ctx, authenticate } from './core'
import * as auth from './auth'
import * as tenants from './tenants'
import * as invitations from './invitations'
import * as billing from './billing'
import * as admin from './admin'
import * as oauth from './oauth'

type Handler = (c: Ctx) => Promise<Response> | Response

interface Route {
  method: string
  re: RegExp
  keys: string[]
  authed: boolean
  h: Handler
}

const routes: Route[] = []

function route(method: string, path: string, h: Handler, authed = true) {
  const keys: string[] = []
  const re = new RegExp(
    '^' + path.replace(/\{(\w+)\}/g, (_, k) => (keys.push(k), '([^/]+)')) + '$',
  )
  routes.push({ method, re, keys, authed, h })
}

// Auth
route('POST', '/auth/register', auth.register, false)
route('POST', '/auth/login', auth.login, false)
route('POST', '/auth/refresh', auth.refresh, false)
route('POST', '/auth/firebase', oauth.firebaseLogin, false)
route('GET', '/auth/oauth/{provider}', oauth.oauthStart, false)
route('GET', '/auth/oauth/{provider}/callback', oauth.oauthCallback, false)
route('POST', '/auth/logout', auth.logout)
route('GET', '/auth/me', auth.me)
route('PUT', '/auth/profile', auth.updateProfile)
route('PUT', '/auth/password', auth.changePassword)
route('DELETE', '/auth/account', auth.deleteAccount)
route('POST', '/auth/mfa/setup', auth.mfaSetup)
route('POST', '/auth/mfa/verify', auth.mfaVerify)
route('POST', '/auth/mfa/disable', auth.mfaDisable)

// Tenants
route('GET', '/tenants', tenants.listTenants)
route('POST', '/tenants', tenants.createTenant)
route('GET', '/tenants/{id}', tenants.getTenant)
route('PUT', '/tenants/{id}', tenants.updateTenant)
route('DELETE', '/tenants/{id}', tenants.deleteTenant)
route('GET', '/tenants/{id}/members', tenants.listMembers)
route('POST', '/tenants/{id}/members/invite', invitations.inviteMember)
route('PUT', '/tenants/{id}/members/{userID}', tenants.updateMemberRole)
route('DELETE', '/tenants/{id}/members/{userID}', tenants.removeMember)
route('GET', '/tenants/{id}/invitations', invitations.listInvitations)
route('DELETE', '/tenants/{id}/invitations/{invitationID}', invitations.withdrawInvitation)
route('POST', '/tenants/{id}/suspend', tenants.suspendTenant)
route('POST', '/tenants/{id}/activate', tenants.activateTenant)

// Invitation links. The token travels in the body, so it never shows up in a log of addresses.
route('POST', '/invitations/lookup', invitations.lookupInvitation, false)
route('POST', '/invitations/accept', invitations.acceptInvitation)

// Billing
route('GET', '/billing/plans', billing.listPlans, false)
route('GET', '/billing/subscription', billing.getSubscription)
route('POST', '/billing/subscribe', billing.subscribe)
route('PUT', '/billing/subscription', billing.subscribe)
route('POST', '/billing/subscription/cancel', billing.cancelSubscription)
route('POST', '/billing/subscription/resume', billing.resumeSubscription)
route('GET', '/billing/invoices', billing.listInvoices)
route('GET', '/billing/payment-methods', () => json([])) // no payment provider: nothing on file
route('GET', '/billing/usage', billing.getUsage)

// Dashboards
route('GET', '/dashboard', admin.tenantDashboard)
route('GET', '/admin/stats', admin.adminStats)
route('GET', '/admin/users', admin.adminUsers)
route('GET', '/admin/audit', admin.adminAudit)

async function handleApi(req: Request, env: Env, url: URL): Promise<Response> {
  const path = url.pathname.slice('/api/v1'.length) || '/'
  let methodMatched = false
  for (const r of routes) {
    const m = r.re.exec(path)
    if (!m) continue
    methodMatched = true
    if (r.method !== req.method) continue
    const params: Record<string, string> = {}
    try {
      r.keys.forEach((k, i) => (params[k] = decodeURIComponent(m[i + 1])))
    } catch {
      return json({ code: 'BAD_REQUEST', message: 'invalid address' }, 400)
    }
    const c = { req, env, url, params } as Ctx
    try {
      if (r.authed) await authenticate(c)
      return await r.h(c)
    } catch (e) {
      if (e instanceof HttpError) {
        return json({ code: e.code, message: e.message, ...(e.details ? { details: e.details } : {}) }, e.status)
      }
      console.error('request failed', req.method, path, e)
      return json({ code: 'INTERNAL', message: 'internal server error' }, 500)
    }
  }
  return methodMatched
    ? json({ code: 'METHOD_NOT_ALLOWED', message: 'method not allowed' }, 405)
    : json({ code: 'NOT_FOUND', message: 'route not found' }, 404)
}

export default {
  async fetch(req: Request, env: Env): Promise<Response> {
    const url = new URL(req.url)
    if (url.pathname === '/health') return json({ status: 'ok' })
    if (url.pathname.startsWith('/api/v1/') || url.pathname === '/api/v1') {
      if (!env.JWT_ACCESS_SECRET || !env.JWT_REFRESH_SECRET) {
        return json({ code: 'MISCONFIGURED', message: 'server secrets are not set' }, 500)
      }
      const res = await handleApi(req, env, url)
      res.headers.set('X-Content-Type-Options', 'nosniff') // pages and files have theirs in frontend/public/_headers
      return res
    }
    return env.ASSETS.fetch(req)
  },
} satisfies ExportedHandler<Env>
