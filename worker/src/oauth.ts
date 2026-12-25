// Social sign-in (OAuth 2.0 authorization code flow) for Google, GitHub and Microsoft.
// A provider is enabled when both <PROVIDER>_CLIENT_ID and <PROVIDER>_CLIENT_SECRET are set.
// Callback URL to register with each provider: https://<host>/api/v1/auth/oauth/<provider>/callback

import { type JWTPayload, createRemoteJWKSet, jwtVerify } from 'jose'
import { type Env, b64urlDecode, body, cutName, fail, json, now, randomHex, safeEqual, splitName, str } from './lib'
import { type Ctx, audit, db, defaultTenant, issueTokens, loadUser } from './core'
import { mayLink } from './link'
import { enabledMfa, useSecondFactor } from './mfa'

interface Profile {
  id: string
  email: string
  emailVerified: boolean // only verified emails may be linked to an existing account
  name: string
}

interface Provider {
  authorize: string
  token: string
  scope: string
  creds: (env: Env) => [string | undefined, string | undefined]
  profile: (accessToken: string, idToken?: string) => Promise<Profile>
}

const UA = 'CloudHive'

async function getJSON<T>(url: string, token: string): Promise<T> {
  const r = await fetch(url, { headers: { Authorization: `Bearer ${token}`, Accept: 'application/json', 'User-Agent': UA } })
  if (!r.ok) throw new Error(`profile fetch failed: ${r.status}`)
  return r.json() as Promise<T>
}

const MSA_CONSUMERS_TENANT = '9188040d-6c67-4c5b-b112-36a304b66dad'

/** Reads the tid claim of an id_token received directly from the token endpoint over TLS. */
function idTokenTenant(idToken?: string): string {
  try {
    return String(JSON.parse(new TextDecoder().decode(b64urlDecode(idToken!.split('.')[1]))).tid ?? '')
  } catch {
    return ''
  }
}

const PROVIDERS: Record<string, Provider> = {
  google: {
    authorize: 'https://accounts.google.com/o/oauth2/v2/auth',
    token: 'https://oauth2.googleapis.com/token',
    scope: 'openid email profile',
    creds: (e) => [e.GOOGLE_CLIENT_ID, e.GOOGLE_CLIENT_SECRET],
    async profile(t) {
      const u = await getJSON<{ sub: string; email?: string; email_verified?: boolean; name?: string }>(
        'https://openidconnect.googleapis.com/v1/userinfo', t)
      return { id: u.sub, email: u.email ?? '', emailVerified: u.email_verified === true, name: u.name ?? '' }
    },
  },
  github: {
    authorize: 'https://github.com/login/oauth/authorize',
    token: 'https://github.com/login/oauth/access_token',
    scope: 'read:user user:email',
    creds: (e) => [e.GITHUB_CLIENT_ID, e.GITHUB_CLIENT_SECRET],
    async profile(t) {
      const u = await getJSON<{ id: number; login: string; name: string | null }>('https://api.github.com/user', t)
      const emails = await getJSON<{ email: string; primary: boolean; verified: boolean }[]>('https://api.github.com/user/emails', t)
      const e = emails.find((x) => x.primary && x.verified) ?? emails.find((x) => x.verified)
      return { id: String(u.id), email: e?.email ?? '', emailVerified: !!e, name: u.name || u.login }
    },
  },
  microsoft: {
    authorize: 'https://login.microsoftonline.com/common/oauth2/v2.0/authorize',
    token: 'https://login.microsoftonline.com/common/oauth2/v2.0/token',
    scope: 'openid email profile User.Read',
    creds: (e) => [e.MICROSOFT_CLIENT_ID, e.MICROSOFT_CLIENT_SECRET],
    async profile(t, idToken) {
      const u = await getJSON<{ sub: string; email?: string; name?: string }>('https://graph.microsoft.com/oidc/userinfo', t)
      let email = u.email ?? ''
      if (!email) {
        // Some accounts omit the email claim; fall back to the Graph profile.
        const me = await getJSON<{ mail: string | null; userPrincipalName?: string }>('https://graph.microsoft.com/v1.0/me', t)
        email = me.mail || (me.userPrincipalName?.includes('@') ? me.userPrincipalName : '') || ''
      }
      // Work/school tenants let admins set any email, so those are never linked by email.
      // Personal Microsoft accounts (consumers tenant) must verify their email with Microsoft.
      return { id: u.sub, email, emailVerified: idTokenTenant(idToken) === MSA_CONSUMERS_TENANT, name: u.name ?? '' }
    },
  },
}

const findProvider = (name: string): Provider | undefined => (Object.hasOwn(PROVIDERS, name) ? PROVIDERS[name] : undefined)

const STATE_COOKIE = 'ch_oauth_state'
const COOKIE_PATH = '/api/v1/auth/oauth'

class OAuthFail extends Error {}

const redirect = (location: string, cookie?: string): Response => {
  const h = new Headers({ Location: location, 'Cache-Control': 'no-store' })
  if (cookie) h.append('Set-Cookie', cookie)
  return new Response(null, { status: 302, headers: h })
}

const clearCookie = `${STATE_COOKIE}=; Path=${COOKIE_PATH}; Max-Age=0; HttpOnly; Secure; SameSite=Lax`
const toLogin = (code: string) => redirect(`/login?oauth_error=${encodeURIComponent(code)}`, clearCookie)

const callbackURL = (c: Ctx, provider: string) => `${c.url.origin}/api/v1/auth/oauth/${provider}/callback`

function cookie(req: Request, name: string): string {
  for (const part of (req.headers.get('Cookie') ?? '').split(';')) {
    const [k, ...v] = part.trim().split('=')
    if (k === name) return v.join('=')
  }
  return ''
}

/** GET /auth/oauth/{provider}: sends the browser to the provider's consent screen. */
export async function oauthStart(c: Ctx): Promise<Response> {
  const p = findProvider(c.params.provider)
  if (!p) return toLogin('unknown_provider')
  const [id, secret] = p.creds(c.env)
  if (!id || !secret) return toLogin('not_configured')
  const state = randomHex(16)
  const u = new URL(p.authorize)
  u.searchParams.set('client_id', id)
  u.searchParams.set('redirect_uri', callbackURL(c, c.params.provider))
  u.searchParams.set('response_type', 'code')
  u.searchParams.set('scope', p.scope)
  u.searchParams.set('state', state)
  return redirect(u.toString(), `${STATE_COOKIE}=${state}; Path=${COOKIE_PATH}; Max-Age=600; HttpOnly; Secure; SameSite=Lax`)
}

/** GET /auth/oauth/{provider}/callback: signs the user in (creating the account if needed). */
export async function oauthCallback(c: Ctx): Promise<Response> {
  const provider = c.params.provider
  const p = findProvider(provider)
  if (!p) return toLogin('unknown_provider')
  const [id, secret] = p.creds(c.env)
  if (!id || !secret) return toLogin('not_configured')
  if (c.url.searchParams.get('error')) return toLogin('denied')

  const state = c.url.searchParams.get('state') ?? ''
  const expected = cookie(c.req, STATE_COOKIE)
  if (!state || !expected || !safeEqual(state, expected)) return toLogin('invalid_state')
  const code = c.url.searchParams.get('code')
  if (!code) return toLogin('denied')

  try {
    const tr = await fetch(p.token, {
      method: 'POST',
      headers: { 'Content-Type': 'application/x-www-form-urlencoded', Accept: 'application/json', 'User-Agent': UA },
      body: new URLSearchParams({
        client_id: id,
        client_secret: secret,
        code,
        grant_type: 'authorization_code',
        redirect_uri: callbackURL(c, provider),
      }),
    })
    const tj = (await tr.json()) as { access_token?: string; id_token?: string; error?: string; error_description?: string }
    if (!tr.ok || !tj.access_token) {
      console.warn('oauth token exchange failed', provider, tr.status, tj.error, tj.error_description?.split('\n')[0])
      // Microsoft's AADSTS code (no secrets) makes misconfiguration diagnosable from the URL.
      const aad = tj.error_description?.match(/AADSTS\d+/)?.[0]
      throw new OAuthFail(aad ? `token_exchange:${aad}` : 'token_exchange')
    }
    const prof = await p.profile(tj.access_token, tj.id_token)
    if (!prof.id) throw new OAuthFail('no_profile')

    const userId = await resolveUser(c, provider, prof)
    const u = await db(c).prepare('SELECT status FROM users WHERE id = ?').bind(userId).first<{ status: string }>()
    if (u?.status !== 'active') throw new OAuthFail('account_disabled')
    // Social sign-in must not bypass a second factor.
    const mfa = await db(c).prepare('SELECT 1 AS x FROM mfa_secrets WHERE user_id = ? AND verified = 1').bind(userId).first()
    if (mfa) throw new OAuthFail('mfa_required')

    await db(c).prepare('UPDATE users SET last_login_at = ? WHERE id = ?').bind(now(), userId).run()
    const { tenantId } = await defaultTenant(c, userId)
    const t = await issueTokens(c, userId, tenantId)
    await audit(c, tenantId, userId, 'user.login', 'user', userId, { provider })
    // Tokens travel in the fragment, which browsers never send to a server.
    const frag = new URLSearchParams({ accessToken: t.accessToken, refreshToken: t.refreshToken, expiresAt: String(t.expiresAt) })
    return redirect(`/oauth/callback#${frag}`, clearCookie)
  } catch (e) {
    if (e instanceof OAuthFail) return toLogin(e.message)
    console.error('oauth callback failed', provider, e)
    return toLogin('failed')
  }
}

/** Finds the user for a provider identity, linking by verified email or creating a new account. */
async function resolveUser(c: Ctx, provider: string, prof: Profile): Promise<string> {
  const linked = await db(c)
    .prepare('SELECT user_id FROM oauth_accounts WHERE provider = ? AND provider_user_id = ?')
    .bind(provider, prof.id)
    .first<{ user_id: string }>()
  if (linked) return linked.user_id

  const email = prof.email.trim().toLowerCase()
  if (!email) throw new OAuthFail('no_email')
  const ts = now()
  const link = (userId: string) =>
    db(c).prepare('INSERT INTO oauth_accounts (provider, provider_user_id, user_id, email, created_at) VALUES (?, ?, ?, ?, ?)')
      .bind(provider, prof.id, userId, email, ts)
  const [first, last] = splitName(cutName(prof.name || email.split('@')[0]))

  const existing = await db(c)
    .prepare('SELECT id, status, email_verified FROM users WHERE email = ?')
    .bind(email)
    .first<{ id: string; status: string; email_verified: number }>()
  if (existing) {
    if (!mayLink(existing, prof.emailVerified)) throw new OAuthFail('email_in_use')
    if (existing.status !== 'invited') {
      await link(existing.id).run()
      return existing.id
    }
  }

  // New account with its own workspace, like email sign-up. An account made by an old invitation
  // (status 'invited') also keeps its roles: here the provider has proven the address.
  const userId = existing?.id ?? crypto.randomUUID()
  const tenantId = crypto.randomUUID()
  const base = email.split('@')[0].toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 40) || 'team'
  const slug = `${base.length < 3 ? base + '-ws' : base}-${randomHex(3)}`
  await db(c).batch([
    existing
      ? db(c)
          .prepare(`UPDATE users SET status = 'active', email_verified = 1, first_name = ?, last_name = ?, updated_at = ? WHERE id = ?`)
          .bind(first, last, ts, userId)
      : db(c)
          .prepare('INSERT INTO users (id, email, first_name, last_name, email_verified, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)')
          .bind(userId, email, first, last, prof.emailVerified ? 1 : 0, ts, ts),
    link(userId),
    db(c).prepare('INSERT INTO tenants (id, name, slug, created_at, updated_at) VALUES (?, ?, ?, ?, ?)')
      .bind(tenantId, `${cutName(first || 'My', 80)}'s workspace`, slug, ts, ts),
    db(c).prepare(`INSERT INTO tenant_members (tenant_id, user_id, role, joined_at) VALUES (?, ?, 'owner', ?)`).bind(tenantId, userId, ts),
  ])
  await audit(c, tenantId, userId, 'user.registered', 'user', userId, { provider })
  return userId
}

// ==================== Google via Firebase Auth ====================
// The SPA signs in with Firebase (project FIREBASE_PROJECT_ID) and posts the Firebase ID token here.

const FIREBASE_JWKS = createRemoteJWKSet(new URL('https://www.googleapis.com/service_accounts/v1/jwk/securetoken@system.gserviceaccount.com'))

/** POST /auth/firebase {idToken, mfaCode?}: exchanges a Firebase Google sign-in for CloudHive tokens. */
export async function firebaseLogin(c: Ctx): Promise<Response> {
  const project = c.env.FIREBASE_PROJECT_ID
  if (!project) fail(501, 'NOT_CONFIGURED', 'Google sign-in is not set up')
  const b = await body<Record<string, unknown>>(c.req)
  let payload: JWTPayload
  try {
    ;({ payload } = await jwtVerify(str(b.idToken), FIREBASE_JWKS, {
      issuer: `https://securetoken.google.com/${project}`,
      audience: project,
      algorithms: ['RS256'],
    }))
  } catch {
    return fail(401, 'INVALID_TOKEN', 'invalid Google sign-in token')
  }
  const fb = (payload.firebase ?? {}) as { sign_in_provider?: string }
  if (typeof payload.sub !== 'string' || fb.sign_in_provider !== 'google.com') fail(401, 'INVALID_TOKEN', 'not a Google sign-in')

  let userId: string
  try {
    userId = await resolveUser(c, 'google', {
      id: payload.sub!,
      email: typeof payload.email === 'string' ? payload.email : '',
      emailVerified: payload.email_verified === true,
      name: typeof payload.name === 'string' ? payload.name : '',
    })
  } catch (e) {
    if (e instanceof OAuthFail && e.message === 'email_in_use') fail(409, 'EMAIL_IN_USE', 'an account with this email already exists')
    if (e instanceof OAuthFail && e.message === 'no_email') fail(400, 'NO_EMAIL', 'your Google account did not share an email')
    throw e
  }
  const u = await db(c).prepare('SELECT status FROM users WHERE id = ?').bind(userId!).first<{ status: string }>()
  if (u?.status !== 'active') fail(403, 'ACCOUNT_DISABLED', 'this account is disabled')
  // Same second factor as password login.
  const mfa = await enabledMfa(c, userId!)
  if (mfa) {
    const code = str(b.mfaCode).trim()
    if (!code) fail(401, 'MFA_REQUIRED', 'enter the code from your authenticator app')
    await useSecondFactor(c, userId!, mfa, code, 401)
  }

  await db(c).prepare('UPDATE users SET last_login_at = ? WHERE id = ?').bind(now(), userId!).run()
  const { tenantId, role } = await defaultTenant(c, userId!)
  const tokens = await issueTokens(c, userId!, tenantId)
  await audit(c, tenantId, userId!, 'user.login', 'user', userId!, { provider: 'google' })
  return json({ tokens, user: await loadUser(c, userId!, tenantId, role) })
}
