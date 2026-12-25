import axios, { type AxiosError, type AxiosInstance, type InternalAxiosRequestConfig } from 'axios'
import type { ApiError, AuthTokens } from '@/types'

export const TOKEN_KEY = 'cloudhive_tokens'

// Dashboard and billing answer for one organization: the one chosen in the sidebar.
let requestTenant = ''

export function setRequestTenant(tenantId: string): void {
  requestTenant = tenantId
}

let tenantSuspended = (_tenantId: string) => {}

/** Calls the handler when the API answers that an organization is suspended. */
export function onTenantSuspended(handler: (tenantId: string) => void): void {
  tenantSuspended = handler
}

let sessionEnded = () => {}

/** Calls the handler when the API no longer accepts the session of this browser. */
export function onSessionEnded(handler: () => void): void {
  sessionEnded = handler
}

// The user this tab shows. The tokens are shared by all tabs, so another tab can put in those of somebody else.
let sessionUser = ''

export function setSessionUser(userId: string): void {
  sessionUser = userId
}

export function getStoredTokens(): AuthTokens | null {
  try {
    const raw = localStorage.getItem(TOKEN_KEY)
    return raw ? JSON.parse(raw) : null
  } catch {
    return null
  }
}

export function storeTokens(tokens: AuthTokens): void {
  localStorage.setItem(TOKEN_KEY, JSON.stringify(tokens))
}

export function clearTokens(): void {
  localStorage.removeItem(TOKEN_KEY)
}

/** The user the stored tokens belong to, or ''. */
export function storedUser(): string {
  try {
    const payload = getStoredTokens()!.accessToken.split('.')[1]
    return JSON.parse(atob(payload.replace(/-/g, '+').replace(/_/g, '/'))).sub ?? ''
  } catch {
    return ''
  }
}

const apiClient: AxiosInstance = axios.create({
  baseURL: '/api/v1',
  timeout: 15000,
  headers: {
    'Content-Type': 'application/json',
  },
})

apiClient.interceptors.request.use(
  (config: InternalAxiosRequestConfig) => {
    const tokens = getStoredTokens()
    if (tokens?.accessToken) {
      if (sessionUser && storedUser() !== sessionUser) {
        // Never act for another account than the one on the page.
        window.location.reload()
        throw new axios.AxiosError('Another account signed in in a different tab.', 'SESSION_REPLACED', config)
      }
      config.headers.Authorization = `Bearer ${tokens.accessToken}`
    }
    if (requestTenant && /^\/(dashboard|billing)/.test(config.url ?? '')) {
      config.headers['X-Tenant-ID'] = requestTenant
    }
    return config
  },
  (error) => Promise.reject(error),
)

let renewing: Promise<AuthTokens | null> | null = null

/**
 * Tokens that work after the given access token was refused; null when the session is over.
 * A refresh token works once, so only one tab at a time may use it: the others wait and take the result.
 */
function renewTokens(refused: string): Promise<AuthTokens | null> {
  const renew = async (): Promise<AuthTokens | null> => {
    const stored = getStoredTokens()
    if (!stored?.refreshToken) return null
    if (stored.accessToken !== refused) return stored
    let data: AuthTokens | null = null
    try {
      data = (await axios.post<AuthTokens>('/api/v1/auth/refresh', { refreshToken: stored.refreshToken }, { timeout: 15000 })).data
    } catch (err) {
      if ((err as AxiosError).response?.status !== 401) throw err // no answer about the session: keep it
    }
    // Signed out or signed in again meanwhile: leave that alone.
    if (getStoredTokens()?.refreshToken !== stored.refreshToken) return getStoredTokens()
    if (data) storeTokens(data)
    else clearTokens()
    return data
  }
  const alone = async () => (navigator.locks ? await navigator.locks.request('cloudhive_refresh', renew) : renew())
  return (renewing ??= alone().finally(() => (renewing = null)))
}

type ErrorBody = { message?: string; code?: string; details?: Record<string, string[]> }

function toApiError(error: AxiosError<ErrorBody>): ApiError {
  const { response } = error
  if (!response) {
    if (error.code === 'SESSION_REPLACED') return { message: error.message, code: error.code, status: 0 }
    return { message: 'Could not reach the server. Please check your connection and try again.', code: 'NETWORK_ERROR', status: 0 }
  }
  const { code = 'UNKNOWN_ERROR', message, details } = response.data ?? {}
  return {
    message:
      (details && Object.values(details)[0]?.[0]) ||
      (code !== 'INTERNAL' && message) ||
      'The server has a problem. Please try again in a moment.',
    code,
    status: response.status,
    details,
  }
}

apiClient.interceptors.response.use(
  (response) => response,
  async (error: AxiosError<ErrorBody>) => {
    const originalRequest = error.config as InternalAxiosRequestConfig & { _retry?: boolean }

    // A 401 from the auth endpoints themselves (bad password, MFA needed) is not an expired session.
    const isAuthEndpoint = /\/auth\/(login|register|refresh|firebase)$/.test(originalRequest?.url ?? '')

    if (error.response?.status === 401 && !originalRequest._retry && !isAuthEndpoint) {
      originalRequest._retry = true
      let tokens: AuthTokens | null
      try {
        tokens = await renewTokens(String(originalRequest.headers.Authorization ?? '').replace('Bearer ', ''))
      } catch (refreshError) {
        return Promise.reject(toApiError(refreshError as AxiosError<ErrorBody>))
      }
      if (tokens) return apiClient(originalRequest)
      if (!originalRequest.url?.endsWith('/auth/logout')) sessionEnded()
    }

    const apiError = toApiError(error)

    if (apiError.code === 'TENANT_SUSPENDED') {
      // The organization this request was for: another one may be chosen by now.
      const id = originalRequest.headers['X-Tenant-ID'] ?? originalRequest.url?.match(/^\/tenants\/([^/]+)/)?.[1]
      if (id) tenantSuspended(String(id))
    }

    return Promise.reject(apiError)
  },
)

export default apiClient
