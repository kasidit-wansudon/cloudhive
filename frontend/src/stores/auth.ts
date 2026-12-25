import { defineStore } from 'pinia'
import { ref, computed, watch } from 'vue'
import type { ApiError, AuthTokens, LoginRequest, RegisterRequest, User } from '@/types'
import { authApi } from '@/api/auth'
import { storeTokens, getStoredTokens, clearTokens, setSessionUser } from '@/api/client'

export const useAuthStore = defineStore('auth', () => {
  const user = ref<User | null>(null)
  const tokens = ref<AuthTokens | null>(null)
  const loading = ref(false)
  const initialized = ref(false)
  const unreachable = ref(false) // there is a session, but the server did not say whose it is
  const error = ref<string | null>(null)

  const isAuthenticated = computed(() => !!tokens.value?.accessToken && !!user.value)
  const isAdmin = computed(() => user.value?.role === 'super_admin') // platform admin, not the admin of an organization
  const isOwner = computed(() => user.value?.role === 'owner' || user.value?.role === 'super_admin')
  const userInitials = computed(() => {
    if (!user.value?.name) return '?'
    return user.value.name
      .split(' ')
      .map((n) => n[0])
      .join('')
      .toUpperCase()
      .slice(0, 2)
  })

  watch(user, (u) => setSessionUser(u?.id ?? ''), { flush: 'sync' })

  /** Asks whose session this browser has. Without an answer the tokens stay, and the next call asks again. */
  async function initialize() {
    if (initialized.value) return
    unreachable.value = false

    const stored = getStoredTokens()
    if (stored?.accessToken) {
      tokens.value = stored
      try {
        user.value = await authApi.me()
      } catch (err: unknown) {
        tokens.value = null
        if ((err as ApiError).status !== 401) {
          unreachable.value = true
          return
        }
        clearTokens()
      }
    }
    initialized.value = true
  }

  function started(newTokens: AuthTokens) {
    storeTokens(newTokens)
    unreachable.value = false
    initialized.value = true
  }

  async function login(credentials: LoginRequest) {
    loading.value = true
    error.value = null
    try {
      const response = await authApi.login(credentials)
      tokens.value = response.tokens
      user.value = response.user
      started(response.tokens)
    } catch (err: unknown) {
      const apiErr = err as { message?: string }
      error.value = apiErr.message || 'Login failed'
      throw err
    } finally {
      loading.value = false
    }
  }

  async function register(payload: RegisterRequest) {
    loading.value = true
    error.value = null
    try {
      const response = await authApi.register(payload)
      tokens.value = response.tokens
      user.value = response.user
      started(response.tokens)
    } catch (err: unknown) {
      const apiErr = err as { message?: string }
      error.value = apiErr.message || 'Registration failed'
      throw err
    } finally {
      loading.value = false
    }
  }

  /** Signs in with tokens obtained elsewhere (social sign-in callback). */
  async function loginWithTokens(t: AuthTokens) {
    user.value = null
    storeTokens(t)
    tokens.value = t
    try {
      user.value = await authApi.me()
      started(getStoredTokens() ?? t)
    } catch (err) {
      clearTokens()
      tokens.value = null
      user.value = null
      throw err
    }
  }

  async function logout() {
    try {
      await authApi.logout()
    } catch {
      // Proceed with local logout even if API call fails
    } finally {
      endSession()
    }
  }

  /** Forgets the session in this browser only. */
  function endSession() {
    user.value = null
    tokens.value = null
    clearTokens()
  }

  /** All other sessions end; this one goes on with new tokens. */
  async function changePassword(currentPassword: string, newPassword: string) {
    const newTokens = await authApi.changePassword(currentPassword, newPassword)
    tokens.value = newTokens
    storeTokens(newTokens)
  }

  async function updateProfile(payload: { name?: string; email?: string }) {
    const updated = await authApi.updateProfile(payload)
    user.value = updated
  }

  return {
    user,
    tokens,
    loading,
    initialized,
    unreachable,
    error,
    isAuthenticated,
    isAdmin,
    isOwner,
    userInitials,
    initialize,
    login,
    register,
    loginWithTokens,
    logout,
    endSession,
    changePassword,
    updateProfile,
  }
})
