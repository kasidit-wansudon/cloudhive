import { computed } from 'vue'
import { useRouter } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { useNotification } from '@/composables/useNotification'
import { afterSignIn } from '@/lib/invitation'
import type { LoginRequest, RegisterRequest } from '@/types'

export function useAuth() {
  const store = useAuthStore()
  const router = useRouter()
  const { success, error: showError } = useNotification()

  const user = computed(() => store.user)
  const isAuthenticated = computed(() => store.isAuthenticated)
  const isAdmin = computed(() => store.isAdmin)
  const loading = computed(() => store.loading)

  async function login(credentials: LoginRequest) {
    try {
      await store.login(credentials)
      success('Welcome back!', `Signed in as ${store.user?.email}`)
      await router.push(afterSignIn(router.currentRoute.value.query.redirect))
    } catch (err: unknown) {
      const apiErr = err as { message?: string; code?: string }
      // Asking for the second factor is a step, not a failure.
      if (apiErr.code !== 'MFA_REQUIRED') showError('Login failed', apiErr.message || 'Invalid email or password')
      throw err
    }
  }

  async function register(payload: RegisterRequest) {
    try {
      await store.register(payload)
      success('Account created!', 'Welcome to CloudHive')
      await router.push(afterSignIn())
    } catch (err: unknown) {
      const apiErr = err as { message?: string }
      showError('Registration failed', apiErr.message || 'Could not create your account')
      throw err
    }
  }

  async function logout() {
    await store.logout()
    success('Signed out', 'You have been logged out successfully')
    await router.push('/login')
  }

  return {
    user,
    isAuthenticated,
    isAdmin,
    loading,
    login,
    register,
    logout,
  }
}
