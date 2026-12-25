<script setup lang="ts">
import { ref, reactive, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { useTenantStore } from '@/stores/tenant'
import { authApi } from '@/api/auth'
import { useNotification } from '@/composables/useNotification'
import TeamMembers from '@/components/TeamMembers.vue'
import SuspendedNotice from '@/components/SuspendedNotice.vue'
import type { ApiError } from '@/types'
import {
  User,
  Shield,
  Users,
  AlertTriangle,
  Save,
  Key,
  Smartphone,
  Trash2,
} from 'lucide-vue-next'

const authStore = useAuthStore()
const tenantStore = useTenantStore()
const router = useRouter()
const { success, error: showError } = useNotification()

const activeTab = ref<'profile' | 'team' | 'security' | 'danger'>(useRoute().query.tab === 'team' ? 'team' : 'profile')

// Profile form
const profileForm = reactive({
  name: '',
  email: '',
})
const profileLoading = ref(false)

// Password form
const passwordForm = reactive({
  currentPassword: '',
  newPassword: '',
  confirmPassword: '',
})
const passwordLoading = ref(false)
const passwordErrors = reactive({ current: '', new: '', confirm: '' })

// MFA state
const mfaEnabled = ref(false)
const mfaLoading = ref(false)
const mfaSetupData = ref<{ qrCodeUrl: string; secret: string; recoveryCodes: string[] } | null>(null)
const mfaCode = ref('')

// Delete account
const deleteConfirmText = ref('')
const deleteLoading = ref(false)

onMounted(() => {
  if (authStore.user) {
    profileForm.name = authStore.user.name
    profileForm.email = authStore.user.email
    mfaEnabled.value = authStore.user.mfaEnabled
  }
})

async function saveProfile() {
  profileLoading.value = true
  try {
    await authStore.updateProfile({ name: profileForm.name, email: profileForm.email })
    success('Profile updated', 'Your profile has been saved successfully.')
  } catch (err: unknown) {
    showError('Update failed', (err as { message?: string }).message || 'Could not save your profile. Please try again.')
  } finally {
    profileLoading.value = false
  }
}

async function changePassword() {
  passwordErrors.current = ''
  passwordErrors.new = ''
  passwordErrors.confirm = ''

  if (!passwordForm.currentPassword) passwordErrors.current = 'Current password is required'
  if (passwordForm.newPassword.length < 8) passwordErrors.new = 'Password must be at least 8 characters'
  if (passwordForm.newPassword !== passwordForm.confirmPassword) passwordErrors.confirm = 'Passwords do not match'

  if (passwordErrors.current || passwordErrors.new || passwordErrors.confirm) return

  passwordLoading.value = true
  try {
    await authStore.changePassword(passwordForm.currentPassword, passwordForm.newPassword)
    success('Password changed', 'All other devices have been signed out.')
    passwordForm.currentPassword = ''
    passwordForm.newPassword = ''
    passwordForm.confirmPassword = ''
  } catch (err: unknown) {
    const { code, message } = err as ApiError
    if (code === 'INVALID_PASSWORD') passwordErrors.current = 'This is not your current password'
    else showError('Password change failed', message)
  } finally {
    passwordLoading.value = false
  }
}

async function toggleMFA() {
  mfaLoading.value = true
  try {
    if (mfaEnabled.value) {
      const code = prompt('Enter a code from your authenticator app or a recovery code to disable two-factor authentication:')
      if (!code) { mfaLoading.value = false; return }
      await authApi.disableMFA(code.trim())
      mfaEnabled.value = false
      if (authStore.user) authStore.user.mfaEnabled = false
      mfaSetupData.value = null
      success('MFA disabled', 'Two-factor authentication has been disabled.')
    } else {
      const data = await authApi.setupMFA()
      mfaSetupData.value = data
    }
  } catch (err: unknown) {
    const { code, message } = err as ApiError
    showError('Two-factor authentication not changed', code === 'MFA_INVALID' ? 'This code is wrong or was already used.' : message)
  } finally {
    mfaLoading.value = false
  }
}

async function verifyMFA() {
  mfaLoading.value = true
  try {
    await authApi.verifyMFA(mfaCode.value)
    mfaEnabled.value = true
    if (authStore.user) authStore.user.mfaEnabled = true
    mfaSetupData.value = null
    mfaCode.value = ''
    success('MFA enabled', 'Two-factor authentication is now active.')
  } catch (err: unknown) {
    const { code, message } = err as ApiError
    showError('Verification failed', code === 'MFA_INVALID' ? 'Invalid code. Please try again.' : message)
  } finally {
    mfaLoading.value = false
  }
}

async function deleteAccount() {
  if (deleteConfirmText.value !== 'delete my account') return
  deleteLoading.value = true
  try {
    await authApi.deleteAccount()
    authStore.endSession() // the API no longer knows this user, so there is nothing to sign out of
    await router.push('/')
    success('Account deleted')
  } catch (err: unknown) {
    showError('Deletion failed', (err as { message?: string }).message || 'Could not delete your account.')
  } finally {
    deleteLoading.value = false
  }
}

const tabs = [
  { id: 'profile' as const, label: 'Profile', icon: User },
  { id: 'team' as const, label: 'Team', icon: Users },
  { id: 'security' as const, label: 'Security', icon: Shield },
  { id: 'danger' as const, label: 'Danger Zone', icon: AlertTriangle },
]
</script>

<template>
  <div>
    <div class="mb-8">
      <h1 class="text-2xl font-bold text-gray-900">Settings</h1>
      <p class="mt-1 text-sm text-gray-500">Manage your account settings and preferences.</p>
    </div>

    <!-- Tabs -->
    <div class="mb-6 flex gap-1 overflow-x-auto border-b border-gray-200">
      <button
        v-for="tab in tabs"
        :key="tab.id"
        class="flex flex-shrink-0 items-center gap-2 border-b-2 px-4 py-3 text-sm font-medium transition-colors"
        :class="activeTab === tab.id ? 'border-brand-600 text-brand-600' : 'border-transparent text-gray-500 hover:border-gray-300 hover:text-gray-700'"
        @click="activeTab = tab.id"
      >
        <component :is="tab.icon" class="h-4 w-4" />
        {{ tab.label }}
      </button>
    </div>

    <!-- Profile Tab -->
    <div v-if="activeTab === 'profile'" class="max-w-2xl">
      <div class="card">
        <h2 class="text-lg font-semibold text-gray-900">Profile Information</h2>
        <p class="mt-1 text-sm text-gray-500">Update your personal information.</p>

        <div class="mt-6 flex items-center gap-6">
          <div class="relative">
            <div v-if="authStore.user?.avatarUrl" class="h-20 w-20 overflow-hidden rounded-full">
              <img :src="authStore.user.avatarUrl" :alt="authStore.user.name" class="h-full w-full object-cover" />
            </div>
            <div v-else class="flex h-20 w-20 items-center justify-center rounded-full bg-brand-100 text-2xl font-bold text-brand-600">
              {{ authStore.userInitials }}
            </div>
          </div>
        </div>

        <form @submit.prevent="saveProfile" class="mt-6 space-y-4">
          <div>
            <label for="settings-name" class="mb-1.5 block text-sm font-medium text-gray-700">Full name</label>
            <input id="settings-name" v-model="profileForm.name" type="text" class="input-field" />
          </div>
          <div>
            <label for="settings-email" class="mb-1.5 block text-sm font-medium text-gray-700">Email address</label>
            <input id="settings-email" v-model="profileForm.email" type="email" class="input-field" />
          </div>
          <div class="flex justify-end">
            <button type="submit" :disabled="profileLoading" class="btn-primary gap-2">
              <Save class="h-4 w-4" />
              {{ profileLoading ? 'Saving...' : 'Save Changes' }}
            </button>
          </div>
        </form>
      </div>
    </div>

    <!-- Security Tab -->
    <div v-if="activeTab === 'security'" class="max-w-2xl space-y-6">
      <div class="card">
        <div class="flex items-center gap-2">
          <Key class="h-5 w-5 text-gray-400" />
          <h2 class="text-lg font-semibold text-gray-900">Change Password</h2>
        </div>
        <form @submit.prevent="changePassword" class="mt-4 space-y-4">
          <div>
            <label for="current-password" class="mb-1.5 block text-sm font-medium text-gray-700">Current password</label>
            <input id="current-password" v-model="passwordForm.currentPassword" type="password" autocomplete="current-password" class="input-field" :class="{ 'border-red-500': passwordErrors.current }" />
            <p v-if="passwordErrors.current" class="mt-1 text-xs text-red-600">{{ passwordErrors.current }}</p>
          </div>
          <div>
            <label for="new-password" class="mb-1.5 block text-sm font-medium text-gray-700">New password</label>
            <input id="new-password" v-model="passwordForm.newPassword" type="password" autocomplete="new-password" class="input-field" :class="{ 'border-red-500': passwordErrors.new }" />
            <p v-if="passwordErrors.new" class="mt-1 text-xs text-red-600">{{ passwordErrors.new }}</p>
          </div>
          <div>
            <label for="confirm-new-password" class="mb-1.5 block text-sm font-medium text-gray-700">Confirm new password</label>
            <input id="confirm-new-password" v-model="passwordForm.confirmPassword" type="password" autocomplete="new-password" class="input-field" :class="{ 'border-red-500': passwordErrors.confirm }" />
            <p v-if="passwordErrors.confirm" class="mt-1 text-xs text-red-600">{{ passwordErrors.confirm }}</p>
          </div>
          <div class="flex justify-end">
            <button type="submit" :disabled="passwordLoading" class="btn-primary">
              {{ passwordLoading ? 'Updating...' : 'Update Password' }}
            </button>
          </div>
        </form>
      </div>

      <div class="card">
        <div class="flex items-center gap-2">
          <Smartphone class="h-5 w-5 text-gray-400" />
          <h2 class="text-lg font-semibold text-gray-900">Two-Factor Authentication</h2>
        </div>
        <p class="mt-1 text-sm text-gray-500">Add an extra layer of security to your account using a TOTP authenticator app.</p>

        <div v-if="mfaSetupData" class="mt-4 rounded-lg border border-brand-200 bg-brand-50 p-4">
          <p class="text-sm font-medium text-brand-900">Scan this QR code with your authenticator app:</p>
          <div class="my-4 flex justify-center">
            <img :src="mfaSetupData.qrCodeUrl" alt="MFA QR Code" class="h-48 w-48 rounded-lg" />
          </div>
          <p class="text-xs text-brand-700">Manual entry key: <code class="rounded bg-brand-100 px-1.5 py-0.5 font-mono">{{ mfaSetupData.secret }}</code></p>
          <div class="mt-4 text-sm text-brand-900">
            <p class="font-medium">Save these recovery codes. Each one signs you in once if you lose your phone, and they are shown only now:</p>
            <ul class="mt-2 grid grid-cols-2 gap-1 font-mono text-xs">
              <li v-for="code in mfaSetupData.recoveryCodes" :key="code">{{ code }}</li>
            </ul>
          </div>
          <div class="mt-4">
            <label for="setup-code" class="mb-1.5 block text-sm font-medium text-brand-900">Enter the 6-digit code from your app:</label>
            <div class="flex gap-3">
              <input id="setup-code" v-model="mfaCode" type="text" inputmode="numeric" autocomplete="one-time-code" maxlength="6" class="input-field w-40 font-mono tracking-widest" placeholder="000000" />
              <button :disabled="mfaLoading || mfaCode.length !== 6" class="btn-primary" @click="verifyMFA">Verify</button>
            </div>
          </div>
        </div>

        <div v-else class="mt-4 flex items-center justify-between rounded-lg border border-gray-200 p-4">
          <div>
            <p class="text-sm font-medium text-gray-900">{{ mfaEnabled ? 'Enabled' : 'Disabled' }}</p>
            <p class="text-xs text-gray-500">{{ mfaEnabled ? 'Your account is protected with 2FA' : 'Add an authenticator app for enhanced security' }}</p>
          </div>
          <button
            :disabled="mfaLoading"
            class="relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-brand-500 focus:ring-offset-2"
            :class="mfaEnabled ? 'bg-brand-600' : 'bg-gray-200'"
            role="switch"
            aria-label="Two-factor authentication"
            :aria-checked="mfaEnabled"
            @click="toggleMFA"
          >
            <span
              class="pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out"
              :class="mfaEnabled ? 'translate-x-5' : 'translate-x-0'"
            />
          </button>
        </div>
      </div>
    </div>

    <!-- Team Tab -->
    <div v-if="activeTab === 'team'" class="max-w-2xl">
      <SuspendedNotice v-if="tenantStore.closed" />
      <TeamMembers v-else />
    </div>

    <!-- Danger Zone Tab -->
    <div v-if="activeTab === 'danger'" class="max-w-2xl">
      <div class="rounded-xl border-2 border-red-200 bg-red-50 p-6">
        <div class="flex items-center gap-2">
          <Trash2 class="h-5 w-5 text-red-600" />
          <h2 class="text-lg font-semibold text-red-900">Delete Account</h2>
        </div>
        <p class="mt-2 text-sm text-red-700">
          Once you delete your account, all of your data will be permanently removed. This action cannot be undone.
          Workspaces where you are the only member are deleted with it. If you are the only owner of a workspace with
          other members, make one of them an owner first.
        </p>
        <div class="mt-4">
          <label for="delete-confirm" class="mb-1.5 block text-sm font-medium text-red-800">
            Type <strong>delete my account</strong> to confirm:
          </label>
          <input id="delete-confirm" v-model="deleteConfirmText" type="text" class="input-field border-red-300 focus:border-red-500 focus:ring-red-500/20" placeholder="delete my account" />
        </div>
        <button
          :disabled="deleteConfirmText !== 'delete my account' || deleteLoading"
          class="btn-danger mt-4 gap-2"
          @click="deleteAccount"
        >
          <Trash2 class="h-4 w-4" />
          {{ deleteLoading ? 'Deleting...' : 'Permanently Delete Account' }}
        </button>
      </div>
    </div>
  </div>
</template>
