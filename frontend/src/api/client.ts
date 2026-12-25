import axios, { type AxiosError, type AxiosInstance, type InternalAxiosRequestConfig } from 'axios'
import type { ApiError, AuthTokens } from '@/types'

const TOKEN_KEY = 'cloudhive_tokens'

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

let isRefreshing = false
let failedQueue: Array<{
  resolve: (token: string) => void
  reject: (error: unknown) => void
}> = []

function processQueue(error: unknown, token: string | null) {
  failedQueue.forEach((prom) => {
    if (error) {
      prom.reject(error)
    } else {
      prom.resolve(token!)
    }
  })
  failedQueue = []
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
      config.headers.Authorization = `Bearer ${tokens.accessToken}`
    }
    if (requestTenant && /^\/(dashboard|billing)/.test(config.url ?? '')) {
      config.headers['X-Tenant-ID'] = requestTenant
    }
    return config
  },
  (error) => Promise.reject(error),
)

apiClient.interceptors.response.use(
  (response) => response,
  async (error: AxiosError<{ message?: string; code?: string; details?: Record<string, string[]> }>) => {
    const originalRequest = error.config as InternalAxiosRequestConfig & { _retry?: boolean }

    // A 401 from the auth endpoints themselves (bad password, MFA needed) is not an expired session.
    const isAuthEndpoint = /\/auth\/(login|register|refresh|firebase)$/.test(originalRequest?.url ?? '')

    if (error.response?.status === 401 && !originalRequest._retry && !isAuthEndpoint) {
      if (isRefreshing) {
        return new Promise((resolve, reject) => {
          failedQueue.push({
            resolve: (token: string) => {
              originalRequest.headers.Authorization = `Bearer ${token}`
              resolve(apiClient(originalRequest))
            },
            reject,
          })
        })
      }

      originalRequest._retry = true
      isRefreshing = true

      try {
        const tokens = getStoredTokens()
        if (!tokens?.refreshToken) {
          throw new Error('No refresh token')
        }

        const { data } = await axios.post<AuthTokens>('/api/v1/auth/refresh', {
          refreshToken: tokens.refreshToken,
        })

        storeTokens(data)
        processQueue(null, data.accessToken)
        originalRequest.headers.Authorization = `Bearer ${data.accessToken}`
        return apiClient(originalRequest)
      } catch (refreshError) {
        processQueue(refreshError, null)
        clearTokens()
        window.location.href = '/login'
        return Promise.reject(refreshError)
      } finally {
        isRefreshing = false
      }
    }

    const apiError: ApiError = {
      message: error.response?.data?.message || error.message || 'An unexpected error occurred',
      code: error.response?.data?.code || 'UNKNOWN_ERROR',
      status: error.response?.status || 500,
      details: error.response?.data?.details,
    }

    if (apiError.code === 'TENANT_SUSPENDED') {
      // The organization this request was for: another one may be chosen by now.
      const id = originalRequest.headers['X-Tenant-ID'] ?? originalRequest.url?.match(/^\/tenants\/([^/]+)/)?.[1]
      if (id) tenantSuspended(String(id))
    }

    return Promise.reject(apiError)
  },
)

export default apiClient
