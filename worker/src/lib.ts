// Shared helpers: HTTP responses, crypto (JWT, password hashing, TOTP), validation.

export interface Env {
  DB: D1Database
  ASSETS: Fetcher
  JWT_ACCESS_SECRET: string
  JWT_REFRESH_SECRET: string
  FIREBASE_PROJECT_ID?: string // Google sign-in through Firebase Auth
  GOOGLE_CLIENT_ID?: string
  GOOGLE_CLIENT_SECRET?: string
  GITHUB_CLIENT_ID?: string
  GITHUB_CLIENT_SECRET?: string
  MICROSOFT_CLIENT_ID?: string
  MICROSOFT_CLIENT_SECRET?: string
  BILLING_PROVIDER?: string // "local" activates paid plans without a charge (demo)
}

// ==================== HTTP ====================

export class HttpError extends Error {
  constructor(
    public status: number,
    public code: string,
    message: string,
    public details?: Record<string, string[]>,
  ) {
    super(message)
  }
}

export const json = (data: unknown, status = 200): Response =>
  new Response(JSON.stringify(data), {
    status,
    headers: { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' },
  })

export const noContent = (): Response => new Response(null, { status: 204 })

export const fail = (status: number, code: string, message: string): never => {
  throw new HttpError(status, code, message)
}

export const validation = (details: Record<string, string[]>): never => {
  throw new HttpError(422, 'VALIDATION_ERROR', 'validation failed', details)
}

export async function body<T>(req: Request): Promise<T> {
  const text = await req.text()
  if (text.length > 1 << 20) fail(413, 'TOO_LARGE', 'request body too large')
  if (!text) return {} as T
  try {
    const v = JSON.parse(text)
    if (v === null || typeof v !== 'object' || Array.isArray(v)) throw new Error()
    return v as T
  } catch {
    return fail(400, 'BAD_REQUEST', 'invalid JSON body')
  }
}

export const str = (v: unknown): string => (typeof v === 'string' ? v : '')

export const now = (): string => new Date().toISOString()

export const isUniqueViolation = (e: unknown): boolean =>
  e instanceof Error && e.message.includes('UNIQUE constraint failed')

const uuidRe = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i
export const isUUID = (s: string): boolean => uuidRe.test(s)

export const slugRe = /^[a-z0-9](?:[a-z0-9-]{1,48}[a-z0-9])$/
export const emailRe = /^[^\s@<>()]+@[^\s@<>()]+\.[^\s@<>()]+$/
export const validEmail = (s: string): boolean => s.length <= 254 && emailRe.test(s)

export function splitName(name: string): [string, string] {
  const n = name.trim()
  const i = n.lastIndexOf(' ')
  return i > 0 ? [n.slice(0, i).trim(), n.slice(i + 1).trim()] : [n, '']
}

export function pageParams(url: URL): { page: number; size: number } {
  let page = parseInt(url.searchParams.get('page') ?? '', 10)
  let size = parseInt(url.searchParams.get('pageSize') ?? '', 10)
  if (!(page >= 1)) page = 1
  page = Math.min(page, 1_000_000)
  if (!(size >= 1 && size <= 100)) size = 20
  return { page, size }
}

export function paginated<T>(data: T[], total: number, page: number, size: number) {
  const totalPages = Math.ceil(total / size)
  return { data, total, page, pageSize: size, totalPages, hasMore: page < totalPages }
}

/** People and organizations. */
const MAX_NAME = 100
export const cutName = (s: string, max = MAX_NAME): string => [...s].slice(0, max).join('')

/** What is wrong with a name, or null. */
export function nameProblem(name: string, what = 'name'): string[] | null {
  if (!name) return [`${what} is required`]
  return [...name].length > MAX_NAME ? [`${what} must be at most ${MAX_NAME} characters`] : null
}

export const clientIP = (req: Request): string | null => req.headers.get('CF-Connecting-IP')

// ==================== Encoding ====================

const enc = new TextEncoder()

export function b64url(bytes: ArrayBuffer | Uint8Array): string {
  const b = bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes)
  let s = ''
  for (const x of b) s += String.fromCharCode(x)
  return btoa(s).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

export function b64urlDecode(s: string): Uint8Array {
  const pad = s.replace(/-/g, '+').replace(/_/g, '/') + '==='.slice((s.length + 3) % 4)
  const bin = atob(pad)
  return Uint8Array.from(bin, (c) => c.charCodeAt(0))
}

const hex = (b: ArrayBuffer): string => [...new Uint8Array(b)].map((x) => x.toString(16).padStart(2, '0')).join('')

export async function sha256(s: string): Promise<string> {
  return hex(await crypto.subtle.digest('SHA-256', enc.encode(s)))
}

/** Constant-time comparison of two equal-purpose strings. */
export function safeEqual(a: string, b: string): boolean {
  const x = enc.encode(a)
  const y = enc.encode(b)
  if (x.length !== y.length) return false
  let d = 0
  for (let i = 0; i < x.length; i++) d |= x[i] ^ y[i]
  return d === 0
}

export const randomHex = (n: number): string => hex(crypto.getRandomValues(new Uint8Array(n)).buffer)

// ==================== Passwords (PBKDF2-SHA256) ====================

const PBKDF2_ITERATIONS = 100_000 // Workers caps PBKDF2 at 100k iterations

async function pbkdf2(password: string, salt: Uint8Array, iterations: number): Promise<Uint8Array> {
  const key = await crypto.subtle.importKey('raw', enc.encode(password), 'PBKDF2', false, ['deriveBits'])
  const bits = await crypto.subtle.deriveBits({ name: 'PBKDF2', hash: 'SHA-256', salt, iterations }, key, 256)
  return new Uint8Array(bits)
}

export async function hashPassword(password: string): Promise<string> {
  const salt = crypto.getRandomValues(new Uint8Array(16))
  const dk = await pbkdf2(password, salt, PBKDF2_ITERATIONS)
  return `pbkdf2-sha256$${PBKDF2_ITERATIONS}$${b64url(salt)}$${b64url(dk)}`
}

const DUMMY_HASH = `pbkdf2-sha256$${PBKDF2_ITERATIONS}$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA`

/** Verifies a password; pass null to spend the same time when the user does not exist. */
export async function verifyPassword(password: string, stored: string | null): Promise<boolean> {
  const [alg, iter, salt, hash] = (stored ?? DUMMY_HASH).split('$')
  if (alg !== 'pbkdf2-sha256' || !iter || !salt || !hash) return false
  const dk = await pbkdf2(password, b64urlDecode(salt), parseInt(iter, 10))
  return safeEqual(b64url(dk), hash) && stored !== null
}

// ==================== JWT (HS256) ====================

export interface Claims {
  sub: string // user id
  tid: string // current tenant id ('' if none)
  typ: 'access' | 'refresh'
  ver: number // users.token_version at issue time
  jti: string
  iat: number
  exp: number
}

const ACCESS_TTL = 15 * 60
const REFRESH_TTL = 7 * 24 * 3600

async function hmacKey(secret: string, usage: ('sign' | 'verify')[]): Promise<CryptoKey> {
  return crypto.subtle.importKey('raw', enc.encode(secret), { name: 'HMAC', hash: 'SHA-256' }, false, usage)
}

async function signJWT(claims: Claims, secret: string): Promise<string> {
  const head = b64url(enc.encode(JSON.stringify({ alg: 'HS256', typ: 'JWT' })))
  const payload = b64url(enc.encode(JSON.stringify(claims)))
  const sig = await crypto.subtle.sign('HMAC', await hmacKey(secret, ['sign']), enc.encode(`${head}.${payload}`))
  return `${head}.${payload}.${b64url(sig)}`
}

export async function verifyJWT(token: string, secret: string, typ: Claims['typ']): Promise<Claims | null> {
  const parts = token.split('.')
  if (parts.length !== 3) return null
  try {
    const header = JSON.parse(new TextDecoder().decode(b64urlDecode(parts[0])))
    if (header.alg !== 'HS256') return null
    const ok = await crypto.subtle.verify(
      'HMAC',
      await hmacKey(secret, ['verify']),
      b64urlDecode(parts[2]),
      enc.encode(`${parts[0]}.${parts[1]}`),
    )
    if (!ok) return null
    const c = JSON.parse(new TextDecoder().decode(b64urlDecode(parts[1]))) as Claims
    if (c.typ !== typ || typeof c.exp !== 'number' || c.exp < Date.now() / 1000) return null
    return c
  } catch {
    return null
  }
}

export async function signTokenPair(env: Env, userId: string, tenantId: string, ver: number) {
  const iat = Math.floor(Date.now() / 1000)
  const access = await signJWT(
    { sub: userId, tid: tenantId, typ: 'access', ver, jti: crypto.randomUUID(), iat, exp: iat + ACCESS_TTL },
    env.JWT_ACCESS_SECRET,
  )
  const refreshExp = iat + REFRESH_TTL
  const refresh = await signJWT(
    { sub: userId, tid: tenantId, typ: 'refresh', ver, jti: crypto.randomUUID(), iat, exp: refreshExp },
    env.JWT_REFRESH_SECRET,
  )
  return { access, refresh, accessExp: (iat + ACCESS_TTL) * 1000, refreshExp: new Date(refreshExp * 1000).toISOString() }
}

// ==================== TOTP (RFC 6238, SHA-1, 6 digits, 30 s) ====================

const B32 = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'

export function randomBase32(bytes = 20): string {
  const b = crypto.getRandomValues(new Uint8Array(bytes))
  let bits = 0
  let value = 0
  let out = ''
  for (const x of b) {
    value = (value << 8) | x
    bits += 8
    while (bits >= 5) {
      out += B32[(value >>> (bits - 5)) & 31]
      bits -= 5
    }
  }
  if (bits > 0) out += B32[(value << (5 - bits)) & 31]
  return out
}

function base32Decode(s: string): Uint8Array {
  const clean = s.toUpperCase().replace(/=+$/, '')
  let bits = 0
  let value = 0
  const out: number[] = []
  for (const ch of clean) {
    const idx = B32.indexOf(ch)
    if (idx < 0) continue
    value = (value << 5) | idx
    bits += 5
    if (bits >= 8) {
      out.push((value >>> (bits - 8)) & 255)
      bits -= 8
    }
  }
  return new Uint8Array(out)
}

async function totpAt(secret: string, counter: number): Promise<string> {
  const msg = new Uint8Array(8)
  new DataView(msg.buffer).setBigUint64(0, BigInt(counter))
  const key = await crypto.subtle.importKey('raw', base32Decode(secret), { name: 'HMAC', hash: 'SHA-1' }, false, ['sign'])
  const h = new Uint8Array(await crypto.subtle.sign('HMAC', key, msg))
  const o = h[h.length - 1] & 15
  const code = (((h[o] & 0x7f) << 24) | (h[o + 1] << 16) | (h[o + 2] << 8) | h[o + 3]) % 1_000_000
  return code.toString().padStart(6, '0')
}

/** The time step a code belongs to, or null when it is wrong. */
export async function totpStep(secret: string, code: string): Promise<number | null> {
  if (!/^\d{6}$/.test(code)) return null
  const step = Math.floor(Date.now() / 30000)
  for (const d of [1, 0, -1]) {
    if (safeEqual(await totpAt(secret, step + d), code)) return step + d
  }
  return null
}

export function otpauthURL(secret: string, account: string, issuer = 'CloudHive'): string {
  const label = encodeURIComponent(`${issuer}:${account}`)
  return `otpauth://totp/${label}?secret=${secret}&issuer=${encodeURIComponent(issuer)}&algorithm=SHA1&digits=6&period=30`
}

export const backupCodes = (n = 10): string[] => Array.from({ length: n }, () => randomHex(4).toUpperCase())
