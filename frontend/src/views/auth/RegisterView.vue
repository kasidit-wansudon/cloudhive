<script setup lang="ts">
import { ref, reactive, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { useAuth } from '@/composables/useAuth'
import { UserPlus, Mail, Lock, User, Building2, Eye, EyeOff } from 'lucide-vue-next'

const { register, loading } = useAuth()

const showPassword = ref(false)
const showConfirmPassword = ref(false)
const form = reactive({
  name: '',
  email: '',
  password: '',
  confirmPassword: '',
  tenantName: '',
  tenantSlug: '',
  agreeToTerms: false,
})
const errors = reactive({
  name: '',
  email: '',
  password: '',
  confirmPassword: '',
  tenantName: '',
  agreeToTerms: '',
  general: '',
})

function slugify(text: string): string {
  return text
    .toLowerCase()
    .trim()
    .replace(/[^\w\s-]/g, '')
    .replace(/[\s_]+/g, '-')
    .replace(/-+/g, '-')
    .replace(/^-|-$/g, '')
}

watch(() => form.tenantName, (val) => {
  form.tenantSlug = slugify(val)
})

function validate(): boolean {
  errors.name = ''
  errors.email = ''
  errors.password = ''
  errors.confirmPassword = ''
  errors.tenantName = ''
  errors.agreeToTerms = ''
  errors.general = ''

  if (!form.name.trim()) errors.name = 'Name is required'
  if (!form.email) {
    errors.email = 'Email is required'
  } else if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(form.email)) {
    errors.email = 'Please enter a valid email address'
  }
  if (!form.password) {
    errors.password = 'Password is required'
  } else if (form.password.length < 8) {
    errors.password = 'Password must be at least 8 characters'
  } else if (!/(?=.*[a-z])(?=.*[A-Z])(?=.*\d)/.test(form.password)) {
    errors.password = 'Password must include uppercase, lowercase, and a number'
  }
  if (form.password !== form.confirmPassword) {
    errors.confirmPassword = 'Passwords do not match'
  }
  if (!form.tenantName.trim()) errors.tenantName = 'Organization name is required'
  if (!form.agreeToTerms) errors.agreeToTerms = 'You must agree to the terms'

  return !errors.name && !errors.email && !errors.password && !errors.confirmPassword && !errors.tenantName && !errors.agreeToTerms
}

async function handleSubmit() {
  if (!validate()) return
  try {
    await register({
      name: form.name,
      email: form.email,
      password: form.password,
      tenantName: form.tenantName,
      tenantSlug: form.tenantSlug,
    })
  } catch {
    errors.general = 'Registration failed. Please try again.'
  }
}

const passwordStrength = ref(0)
watch(() => form.password, (val) => {
  let score = 0
  if (val.length >= 8) score++
  if (/[A-Z]/.test(val)) score++
  if (/[a-z]/.test(val)) score++
  if (/\d/.test(val)) score++
  if (/[^A-Za-z0-9]/.test(val)) score++
  passwordStrength.value = score
})
</script>

<template>
  <div class="flex min-h-screen">
    <!-- Left: Illustration -->
    <div class="hidden bg-gradient-to-br from-brand-600 via-brand-700 to-accent-800 lg:flex lg:w-1/2 lg:flex-col lg:items-center lg:justify-center lg:p-12">
      <div class="max-w-lg text-center">
        <div class="mx-auto mb-8 flex h-20 w-20 items-center justify-center rounded-2xl bg-white/10 backdrop-blur-sm">
          <Building2 class="h-10 w-10 text-white" />
        </div>
        <h2 class="text-3xl font-bold text-white">Start building today</h2>
        <p class="mt-4 text-lg text-brand-100">Create your workspace and invite your team. Get started with our free plan -- no credit card required.</p>
        <div class="mt-8 grid grid-cols-3 gap-4">
          <div class="rounded-lg bg-white/10 p-4 backdrop-blur-sm">
            <p class="text-2xl font-bold text-white">5K+</p>
            <p class="text-sm text-brand-200">Teams</p>
          </div>
          <div class="rounded-lg bg-white/10 p-4 backdrop-blur-sm">
            <p class="text-2xl font-bold text-white">99.9%</p>
            <p class="text-sm text-brand-200">Uptime</p>
          </div>
          <div class="rounded-lg bg-white/10 p-4 backdrop-blur-sm">
            <p class="text-2xl font-bold text-white">24/7</p>
            <p class="text-sm text-brand-200">Support</p>
          </div>
        </div>
      </div>
    </div>

    <!-- Right: Form -->
    <div class="flex w-full flex-col justify-center px-8 lg:w-1/2 lg:px-16 xl:px-24">
      <div class="mx-auto w-full max-w-md">
        <RouterLink to="/" class="mb-8 flex items-center gap-2 text-2xl font-bold text-brand-600">
          <div class="flex h-9 w-9 items-center justify-center rounded-lg bg-brand-600 text-white">
            <span class="text-lg font-bold">C</span>
          </div>
          CloudHive
        </RouterLink>

        <h1 class="text-3xl font-bold tracking-tight text-gray-900">Create your account</h1>
        <p class="mt-2 text-sm text-gray-600">Get started with a free plan. No credit card required.</p>

        <form @submit.prevent="handleSubmit" class="mt-8 space-y-4">
          <div v-if="errors.general" class="rounded-lg border border-red-200 bg-red-50 p-3 text-sm text-red-700">
            {{ errors.general }}
          </div>

          <div>
            <label for="name" class="mb-1.5 block text-sm font-medium text-gray-700">Full name</label>
            <div class="relative">
              <User class="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400" />
              <input id="name" v-model="form.name" type="text" placeholder="Jane Doe" class="input-field pl-10" :class="{ 'border-red-500': errors.name }" />
            </div>
            <p v-if="errors.name" class="mt-1 text-xs text-red-600">{{ errors.name }}</p>
          </div>

          <div>
            <label for="reg-email" class="mb-1.5 block text-sm font-medium text-gray-700">Work email</label>
            <div class="relative">
              <Mail class="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400" />
              <input id="reg-email" v-model="form.email" type="email" placeholder="jane@company.com" class="input-field pl-10" :class="{ 'border-red-500': errors.email }" />
            </div>
            <p v-if="errors.email" class="mt-1 text-xs text-red-600">{{ errors.email }}</p>
          </div>

          <div>
            <label for="reg-password" class="mb-1.5 block text-sm font-medium text-gray-700">Password</label>
            <div class="relative">
              <Lock class="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400" />
              <input id="reg-password" v-model="form.password" :type="showPassword ? 'text' : 'password'" placeholder="Create a strong password" class="input-field pl-10 pr-10" :class="{ 'border-red-500': errors.password }" />
              <button type="button" class="absolute right-3 top-1/2 -translate-y-1/2 text-gray-400 hover:text-gray-600" @click="showPassword = !showPassword">
                <EyeOff v-if="showPassword" class="h-4 w-4" />
                <Eye v-else class="h-4 w-4" />
              </button>
            </div>
            <div v-if="form.password" class="mt-2 flex gap-1">
              <div v-for="i in 5" :key="i" class="h-1.5 flex-1 rounded-full" :class="i <= passwordStrength ? (passwordStrength <= 2 ? 'bg-red-400' : passwordStrength <= 3 ? 'bg-yellow-400' : 'bg-green-400') : 'bg-gray-200'" />
            </div>
            <p v-if="errors.password" class="mt-1 text-xs text-red-600">{{ errors.password }}</p>
          </div>

          <div>
            <label for="confirm-password" class="mb-1.5 block text-sm font-medium text-gray-700">Confirm password</label>
            <div class="relative">
              <Lock class="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400" />
              <input id="confirm-password" v-model="form.confirmPassword" :type="showConfirmPassword ? 'text' : 'password'" placeholder="Confirm your password" class="input-field pl-10 pr-10" :class="{ 'border-red-500': errors.confirmPassword }" />
              <button type="button" class="absolute right-3 top-1/2 -translate-y-1/2 text-gray-400 hover:text-gray-600" @click="showConfirmPassword = !showConfirmPassword">
                <EyeOff v-if="showConfirmPassword" class="h-4 w-4" />
                <Eye v-else class="h-4 w-4" />
              </button>
            </div>
            <p v-if="errors.confirmPassword" class="mt-1 text-xs text-red-600">{{ errors.confirmPassword }}</p>
          </div>

          <div>
            <label for="tenant-name" class="mb-1.5 block text-sm font-medium text-gray-700">Organization name</label>
            <div class="relative">
              <Building2 class="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400" />
              <input id="tenant-name" v-model="form.tenantName" type="text" placeholder="Acme Inc" class="input-field pl-10" :class="{ 'border-red-500': errors.tenantName }" />
            </div>
            <p v-if="form.tenantSlug" class="mt-1 text-xs text-gray-500">Your workspace URL: cloudhive.io/{{ form.tenantSlug }}</p>
            <p v-if="errors.tenantName" class="mt-1 text-xs text-red-600">{{ errors.tenantName }}</p>
          </div>

          <label class="flex items-start gap-2">
            <input v-model="form.agreeToTerms" type="checkbox" class="mt-0.5 h-4 w-4 rounded border-gray-300 text-brand-600 focus:ring-brand-500" />
            <span class="text-sm text-gray-600">
              I agree to the <a href="#" class="text-brand-600 hover:underline">Terms of Service</a> and
              <a href="#" class="text-brand-600 hover:underline">Privacy Policy</a>
            </span>
          </label>
          <p v-if="errors.agreeToTerms" class="text-xs text-red-600">{{ errors.agreeToTerms }}</p>

          <button type="submit" :disabled="loading" class="btn-primary w-full gap-2">
            <UserPlus class="h-4 w-4" />
            {{ loading ? 'Creating account...' : 'Create account' }}
          </button>
        </form>

        <p class="mt-6 text-center text-sm text-gray-600">
          Already have an account?
          <RouterLink to="/login" class="font-semibold text-brand-600 hover:text-brand-500">Sign in</RouterLink>
        </p>
      </div>
    </div>
  </div>
</template>
