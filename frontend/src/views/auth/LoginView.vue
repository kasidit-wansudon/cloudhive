<script setup lang="ts">
import { ref, reactive } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { useAuth } from '@/composables/useAuth'
import { useAuthStore } from '@/stores/auth'
import { authApi } from '@/api/auth'
import { firebaseConfigured, googleIdToken } from '@/lib/firebase'
import { LogIn, Mail, Lock, Eye, EyeOff } from 'lucide-vue-next'

const { login, loading } = useAuth()

const showPassword = ref(false)
const mfaRequired = ref(false)
const googleToken = ref('') // pending Google sign-in waiting for an MFA code
const googleBusy = ref(false)
const authStore = useAuthStore()
const router = useRouter()
const form = reactive({
  email: '',
  password: '',
  mfaCode: '',
  rememberMe: false,
})
const errors = reactive({
  email: '',
  password: '',
  general: '',
})

// Set by the worker when a social sign-in fails.
const oauthMessages: Record<string, string> = {
  not_configured: 'This sign-in option is not set up yet. Please use email and password.',
  denied: 'Sign-in was cancelled.',
  invalid_state: 'Sign-in expired. Please try again.',
  email_in_use: 'An account with this email already exists. Sign in with your password.',
  mfa_required: 'Your account uses two-factor authentication. Sign in with email, password and your code.',
  account_disabled: 'This account is disabled.',
  no_email: 'Your account did not share an email address.',
}
const oauthError = useRoute().query.oauth_error
if (typeof oauthError === 'string') {
  errors.general = oauthMessages[oauthError] ?? 'Social sign-in failed. Please try again.'
}

function validate(): boolean {
  errors.email = ''
  errors.password = ''
  errors.general = ''

  if (!form.email) {
    errors.email = 'Email is required'
  } else if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(form.email)) {
    errors.email = 'Please enter a valid email address'
  }
  if (!form.password) {
    errors.password = 'Password is required'
  } else if (form.password.length < 8) {
    errors.password = 'Password must be at least 8 characters'
  }
  return !errors.email && !errors.password
}

async function handleSubmit() {
  if (googleToken.value) return finishGoogle()
  if (!validate()) return
  try {
    await login({
      email: form.email,
      password: form.password,
      mfaCode: mfaRequired.value ? form.mfaCode : undefined,
      rememberMe: form.rememberMe,
    })
  } catch (err: unknown) {
    const code = (err as { code?: string }).code
    if (code === 'MFA_REQUIRED') {
      mfaRequired.value = true
      errors.general = ''
    } else if (code === 'MFA_INVALID') {
      errors.general = 'Invalid authentication code. Please try again.'
    } else if (code === 'ACCOUNT_DISABLED') {
      errors.general = 'This account is disabled.'
    } else {
      errors.general = 'Invalid email or password. Please try again.'
    }
  }
}

function handleOAuth(provider: 'google' | 'github' | 'microsoft') {
  if (provider === 'google' && firebaseConfigured) return startGoogle()
  window.location.href = `/api/v1/auth/oauth/${provider}`
}

async function startGoogle() {
  errors.general = ''
  googleBusy.value = true
  try {
    googleToken.value = await googleIdToken()
  } catch (err: unknown) {
    const code = (err as { code?: string }).code ?? ''
    if (code !== 'auth/popup-closed-by-user' && code !== 'auth/cancelled-popup-request') {
      errors.general = code === 'auth/unauthorized-domain'
        ? 'Google sign-in is not enabled for this domain yet.'
        : 'Google sign-in failed. Please try again.'
    }
    googleBusy.value = false
    return
  }
  await finishGoogle()
}

async function finishGoogle() {
  googleBusy.value = true
  try {
    const res = await authApi.firebase(googleToken.value, mfaRequired.value ? form.mfaCode : undefined)
    await authStore.loginWithTokens(res.tokens)
    googleToken.value = ''
    const redirect = (router.currentRoute.value.query.redirect as string) || '/dashboard'
    await router.push(redirect)
  } catch (err: unknown) {
    const code = (err as { code?: string }).code
    if (code === 'MFA_REQUIRED') {
      mfaRequired.value = true
      errors.general = 'Enter the code from your authenticator app to finish signing in with Google.'
      return
    }
    googleToken.value = ''
    errors.general =
      code === 'MFA_INVALID' ? 'Invalid authentication code. Please sign in with Google again.'
      : code === 'EMAIL_IN_USE' ? 'An account with this email already exists. Sign in with your password.'
      : code === 'ACCOUNT_DISABLED' ? 'This account is disabled.'
      : 'Google sign-in failed. Please try again.'
    mfaRequired.value = false
  } finally {
    googleBusy.value = false
  }
}
</script>

<template>
  <div class="flex min-h-screen">
    <!-- Left: Form -->
    <div class="flex w-full flex-col justify-center px-8 lg:w-1/2 lg:px-16 xl:px-24">
      <div class="mx-auto w-full max-w-md">
        <RouterLink to="/" class="mb-8 flex items-center gap-2 text-2xl font-bold text-brand-600">
          <div class="flex h-9 w-9 items-center justify-center rounded-lg bg-brand-600 text-white">
            <span class="text-lg font-bold">C</span>
          </div>
          CloudHive
        </RouterLink>

        <h1 class="text-3xl font-bold tracking-tight text-gray-900">Welcome back</h1>
        <p class="mt-2 text-sm text-gray-600">Sign in to your account to continue</p>

        <!-- OAuth Buttons -->
        <div class="mt-8 grid grid-cols-3 gap-3">
          <button
            type="button"
            class="btn-secondary flex items-center justify-center gap-2 px-3 py-2.5 text-xs"
            @click="handleOAuth('google')"
          >
            <svg class="h-4 w-4" viewBox="0 0 24 24"><path d="M22.56 12.25c0-.78-.07-1.53-.2-2.25H12v4.26h5.92a5.06 5.06 0 01-2.2 3.32v2.77h3.57c2.08-1.92 3.28-4.74 3.28-8.1z" fill="#4285F4"/><path d="M12 23c2.97 0 5.46-.98 7.28-2.66l-3.57-2.77c-.98.66-2.23 1.06-3.71 1.06-2.86 0-5.29-1.93-6.16-4.53H2.18v2.84C3.99 20.53 7.7 23 12 23z" fill="#34A853"/><path d="M5.84 14.09c-.22-.66-.35-1.36-.35-2.09s.13-1.43.35-2.09V7.07H2.18C1.43 8.55 1 10.22 1 12s.43 3.45 1.18 4.93l2.85-2.22.81-.62z" fill="#FBBC05"/><path d="M12 5.38c1.62 0 3.06.56 4.21 1.64l3.15-3.15C17.45 2.09 14.97 1 12 1 7.7 1 3.99 3.47 2.18 7.07l3.66 2.84c.87-2.6 3.3-4.53 6.16-4.53z" fill="#EA4335"/></svg>
            Google
          </button>
          <button
            type="button"
            class="btn-secondary flex items-center justify-center gap-2 px-3 py-2.5 text-xs"
            @click="handleOAuth('github')"
          >
            <svg class="h-4 w-4" viewBox="0 0 24 24" fill="currentColor"><path d="M12 0C5.37 0 0 5.37 0 12c0 5.31 3.435 9.795 8.205 11.385.6.105.825-.255.825-.57 0-.285-.015-1.23-.015-2.235-3.015.555-3.795-.735-4.035-1.41-.135-.345-.72-1.41-1.23-1.695-.42-.225-1.02-.78-.015-.795.945-.015 1.62.87 1.845 1.23 1.08 1.815 2.805 1.305 3.495.99.105-.78.42-1.305.765-1.605-2.67-.3-5.46-1.335-5.46-5.925 0-1.305.465-2.385 1.23-3.225-.12-.3-.54-1.53.12-3.18 0 0 1.005-.315 3.3 1.23.96-.27 1.98-.405 3-.405s2.04.135 3 .405c2.295-1.56 3.3-1.23 3.3-1.23.66 1.65.24 2.88.12 3.18.765.84 1.23 1.905 1.23 3.225 0 4.605-2.805 5.625-5.475 5.925.435.375.81 1.095.81 2.22 0 1.605-.015 2.895-.015 3.3 0 .315.225.69.825.57A12.02 12.02 0 0024 12c0-6.63-5.37-12-12-12z"/></svg>
            GitHub
          </button>
          <button
            type="button"
            class="btn-secondary flex items-center justify-center gap-2 px-3 py-2.5 text-xs"
            @click="handleOAuth('microsoft')"
          >
            <svg class="h-4 w-4" viewBox="0 0 24 24"><rect x="1" y="1" width="10" height="10" fill="#F25022"/><rect x="13" y="1" width="10" height="10" fill="#7FBA00"/><rect x="1" y="13" width="10" height="10" fill="#00A4EF"/><rect x="13" y="13" width="10" height="10" fill="#FFB900"/></svg>
            Microsoft
          </button>
        </div>

        <div class="relative my-6">
          <div class="absolute inset-0 flex items-center"><div class="w-full border-t border-gray-200" /></div>
          <div class="relative flex justify-center text-sm"><span class="bg-white px-4 text-gray-500">or continue with email</span></div>
        </div>

        <!-- Login Form -->
        <form @submit.prevent="handleSubmit" class="space-y-5">
          <div v-if="errors.general" class="rounded-lg border border-red-200 bg-red-50 p-3 text-sm text-red-700">
            {{ errors.general }}
          </div>

          <div>
            <label for="email" class="mb-1.5 block text-sm font-medium text-gray-700">Email address</label>
            <div class="relative">
              <Mail class="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400" />
              <input
                id="email"
                v-model="form.email"
                type="email"
                autocomplete="email"
                placeholder="you@company.com"
                class="input-field pl-10"
                :class="{ 'border-red-500 focus:border-red-500 focus:ring-red-500/20': errors.email }"
              />
            </div>
            <p v-if="errors.email" class="mt-1 text-xs text-red-600">{{ errors.email }}</p>
          </div>

          <div>
            <label for="password" class="mb-1.5 block text-sm font-medium text-gray-700">Password</label>
            <div class="relative">
              <Lock class="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400" />
              <input
                id="password"
                v-model="form.password"
                :type="showPassword ? 'text' : 'password'"
                autocomplete="current-password"
                placeholder="Enter your password"
                class="input-field pl-10 pr-10"
                :class="{ 'border-red-500 focus:border-red-500 focus:ring-red-500/20': errors.password }"
              />
              <button type="button" class="absolute right-3 top-1/2 -translate-y-1/2 text-gray-400 hover:text-gray-600" @click="showPassword = !showPassword">
                <EyeOff v-if="showPassword" class="h-4 w-4" />
                <Eye v-else class="h-4 w-4" />
              </button>
            </div>
            <p v-if="errors.password" class="mt-1 text-xs text-red-600">{{ errors.password }}</p>
          </div>

          <div v-if="mfaRequired">
            <label for="mfaCode" class="mb-1.5 block text-sm font-medium text-gray-700">Authentication code</label>
            <input
              id="mfaCode"
              v-model="form.mfaCode"
              type="text"
              inputmode="numeric"
              autocomplete="one-time-code"
              placeholder="6-digit code or recovery code"
              class="input-field"
              autofocus
            />
          </div>

          <div class="flex items-center justify-between">
            <label class="flex items-center gap-2">
              <input v-model="form.rememberMe" type="checkbox" class="h-4 w-4 rounded border-gray-300 text-brand-600 focus:ring-brand-500" />
              <span class="text-sm text-gray-600">Remember me</span>
            </label>
            <a href="#" class="text-sm font-medium text-brand-600 hover:text-brand-500">Forgot password?</a>
          </div>

          <button type="submit" :disabled="loading || googleBusy" class="btn-primary w-full gap-2">
            <LogIn class="h-4 w-4" />
            {{ loading ? 'Signing in...' : 'Sign in' }}
          </button>
        </form>

        <p class="mt-6 text-center text-sm text-gray-600">
          Don't have an account?
          <RouterLink to="/register" class="font-semibold text-brand-600 hover:text-brand-500">Create one now</RouterLink>
        </p>
      </div>
    </div>

    <!-- Right: Illustration Panel -->
    <div class="hidden bg-gradient-to-br from-brand-600 via-brand-700 to-accent-800 lg:flex lg:w-1/2 lg:flex-col lg:items-center lg:justify-center lg:p-12">
      <div class="max-w-lg text-center">
        <div class="mx-auto mb-8 flex h-20 w-20 items-center justify-center rounded-2xl bg-white/10 backdrop-blur-sm">
          <span class="text-4xl font-bold text-white">C</span>
        </div>
        <h2 class="text-3xl font-bold text-white">Manage your SaaS with confidence</h2>
        <p class="mt-4 text-lg text-brand-100">Multi-tenant management, billing, and analytics -- all in one place. Built for teams that scale.</p>
      </div>
    </div>
  </div>
</template>
