import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import type { AuthTokens, LoginRequest, RegisterRequest, User } from '@/types'
import { authApi } from '@/api/auth'
import { storeTokens, getStoredTokens, clearTokens } from '@/api/client'

export const useAuthStore = defineStore('auth', () => {
  const user = ref<User | null>(null)
  const tokens = ref<AuthTokens | null>(null)
  const loading = ref(false)
  const initialized = ref(false)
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

  async function initialize() {
    if (initialized.value) return

    const stored = getStoredTokens()
    if (stored?.accessToken) {
      tokens.value = stored
      try {
        user.value = await authApi.me()
      } catch {
        clearTokens()
        tokens.value = null
        user.value = null
      }
    }
    initialized.value = true
  }

  async function login(credentials: LoginRequest) {
    loading.value = true
    error.value = null
    try {
      const response = await authApi.login(credentials)
      tokens.value = response.tokens
      user.value = response.user
      storeTokens(response.tokens)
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
      storeTokens(response.tokens)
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
    storeTokens(t)
    tokens.value = t
    try {
      user.value = await authApi.me()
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

  async function refreshToken() {
    if (!tokens.value?.refreshToken) return
    try {
      const newTokens = await authApi.refresh(tokens.value.refreshToken)
      tokens.value = newTokens
      storeTokens(newTokens)
    } catch {
      await logout()
    }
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
    refreshToken,
    updateProfile,
  }
})
