<script setup lang="ts">
import { ref, reactive, onMounted } from 'vue'
import { useAuthStore } from '@/stores/auth'
import { authApi } from '@/api/auth'
import { useNotification } from '@/composables/useNotification'
import {
  User,
  Shield,
  Bell,
  AlertTriangle,
  Save,
  Key,
  Smartphone,
  Trash2,
  Camera,
} from 'lucide-vue-next'

const authStore = useAuthStore()
const { success, error: showError } = useNotification()

const activeTab = ref<'profile' | 'security' | 'notifications' | 'danger'>('profile')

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

// Notification preferences
const notificationPrefs = reactive({
  emailInvoice: true,
  emailUsageAlert: true,
  emailNewMember: true,
  emailSecurityAlert: true,
  emailProductUpdates: false,
  emailWeeklyDigest: true,
  emailMarketingTips: false,
})
const notificationsLoading = ref(false)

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
  } catch {
    showError('Update failed', 'Could not save your profile. Please try again.')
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
    await authApi.changePassword(passwordForm.currentPassword, passwordForm.newPassword)
    success('Password changed', 'Your password has been updated successfully.')
    passwordForm.currentPassword = ''
    passwordForm.newPassword = ''
    passwordForm.confirmPassword = ''
  } catch {
    showError('Password change failed', 'Could not update your password. Check your current password.')
  } finally {
    passwordLoading.value = false
  }
}

async function toggleMFA() {
  mfaLoading.value = true
  try {
    if (mfaEnabled.value) {
      const code = prompt('Enter your MFA code to disable two-factor authentication:')
      if (!code) { mfaLoading.value = false; return }
      await authApi.disableMFA(code)
      mfaEnabled.value = false
      mfaSetupData.value = null
      success('MFA disabled', 'Two-factor authentication has been disabled.')
    } else {
      const data = await authApi.setupMFA()
      mfaSetupData.value = data
    }
  } catch {
    showError('MFA error', 'Could not update two-factor authentication.')
  } finally {
    mfaLoading.value = false
  }
}

async function verifyMFA() {
  mfaLoading.value = true
  try {
    await authApi.verifyMFA(mfaCode.value)
    mfaEnabled.value = true
    mfaSetupData.value = null
    mfaCode.value = ''
    success('MFA enabled', 'Two-factor authentication is now active.')
  } catch {
    showError('Verification failed', 'Invalid code. Please try again.')
  } finally {
    mfaLoading.value = false
  }
}

async function saveNotificationPrefs() {
  notificationsLoading.value = true
  try {
    // In a real app, this would call an API endpoint
    await new Promise((resolve) => setTimeout(resolve, 500))
    success('Preferences saved', 'Your notification preferences have been updated.')
  } catch {
    showError('Save failed', 'Could not save notification preferences.')
  } finally {
    notificationsLoading.value = false
  }
}

async function deleteAccount() {
  if (deleteConfirmText.value !== 'delete my account') return
  deleteLoading.value = true
  try {
    await authApi.deleteAccount()
    await authStore.logout()
  } catch {
    showError('Deletion failed', 'Could not delete your account. Please contact support.')
  } finally {
    deleteLoading.value = false
  }
}

const tabs = [
  { id: 'profile' as const, label: 'Profile', icon: User },
  { id: 'security' as const, label: 'Security', icon: Shield },
  { id: 'notifications' as const, label: 'Notifications', icon: Bell },
  { id: 'danger' as const, label: 'Danger Zone', icon: AlertTriangle },
]

const notificationOptions = [
  { key: 'emailInvoice' as const, label: 'Invoice receipts', description: 'Receive an email when a new invoice is generated or payment is processed.' },
  { key: 'emailUsageAlert' as const, label: 'Usage alerts', description: 'Get notified when you are approaching your plan limits.' },
  { key: 'emailNewMember' as const, label: 'New team members', description: 'Receive an email when someone joins or is invited to your workspace.' },
  { key: 'emailSecurityAlert' as const, label: 'Security alerts', description: 'Important notifications about suspicious login attempts or password changes.' },
  { key: 'emailProductUpdates' as const, label: 'Product updates', description: 'Stay informed about new features, improvements, and platform changes.' },
  { key: 'emailWeeklyDigest' as const, label: 'Weekly digest', description: 'A weekly summary of workspace activity, usage stats, and highlights.' },
  { key: 'emailMarketingTips' as const, label: 'Tips and best practices', description: 'Occasional emails with advice on getting the most from CloudHive.' },
]
</script>

<template>
  <div>
    <div class="mb-8">
      <h1 class="text-2xl font-bold text-gray-900">Settings</h1>
      <p class="mt-1 text-sm text-gray-500">Manage your account settings and preferences.</p>
    </div>

    <!-- Tabs -->
    <div class="mb-6 flex gap-1 border-b border-gray-200">
      <button
        v-for="tab in tabs"
        :key="tab.id"
        class="flex items-center gap-2 border-b-2 px-4 py-3 text-sm font-medium transition-colors"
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
        <p class="mt-1 text-sm text-gray-500">Update your personal information and photo.</p>

        <div class="mt-6 flex items-center gap-6">
          <div class="relative">
            <div v-if="authStore.user?.avatarUrl" class="h-20 w-20 overflow-hidden rounded-full">
              <img :src="authStore.user.avatarUrl" :alt="authStore.user.name" class="h-full w-full object-cover" />
            </div>
            <div v-else class="flex h-20 w-20 items-center justify-center rounded-full bg-brand-100 text-2xl font-bold text-brand-600">
              {{ authStore.userInitials }}
            </div>
            <button class="absolute -bottom-1 -right-1 flex h-8 w-8 items-center justify-center rounded-full border-2 border-white bg-brand-600 text-white shadow-sm hover:bg-brand-700">
              <Camera class="h-3.5 w-3.5" />
            </button>
          </div>
          <div>
            <p class="text-sm font-medium text-gray-900">Profile photo</p>
            <p class="text-xs text-gray-500">JPG, PNG or GIF. Max 2MB.</p>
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
            <label class="mb-1.5 block text-sm font-medium text-gray-700">Current password</label>
            <input v-model="passwordForm.currentPassword" type="password" class="input-field" :class="{ 'border-red-500': passwordErrors.current }" />
            <p v-if="passwordErrors.current" class="mt-1 text-xs text-red-600">{{ passwordErrors.current }}</p>
          </div>
          <div>
            <label class="mb-1.5 block text-sm font-medium text-gray-700">New password</label>
            <input v-model="passwordForm.newPassword" type="password" class="input-field" :class="{ 'border-red-500': passwordErrors.new }" />
            <p v-if="passwordErrors.new" class="mt-1 text-xs text-red-600">{{ passwordErrors.new }}</p>
          </div>
          <div>
            <label class="mb-1.5 block text-sm font-medium text-gray-700">Confirm new password</label>
            <input v-model="passwordForm.confirmPassword" type="password" class="input-field" :class="{ 'border-red-500': passwordErrors.confirm }" />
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
          <div class="mt-4">
            <label class="mb-1.5 block text-sm font-medium text-brand-900">Enter the 6-digit code from your app:</label>
            <div class="flex gap-3">
              <input v-model="mfaCode" type="text" maxlength="6" class="input-field w-40 font-mono tracking-widest" placeholder="000000" />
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

    <!-- Notifications Tab -->
    <div v-if="activeTab === 'notifications'" class="max-w-2xl">
      <div class="card">
        <h2 class="text-lg font-semibold text-gray-900">Email Notifications</h2>
        <p class="mt-1 text-sm text-gray-500">Choose which email notifications you would like to receive.</p>

        <div class="mt-6 divide-y divide-gray-100">
          <div v-for="option in notificationOptions" :key="option.key" class="flex items-center justify-between py-4">
            <div class="flex-1 pr-4">
              <p class="text-sm font-medium text-gray-900">{{ option.label }}</p>
              <p class="mt-0.5 text-xs text-gray-500">{{ option.description }}</p>
            </div>
            <button
              class="relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-brand-500 focus:ring-offset-2"
              :class="notificationPrefs[option.key] ? 'bg-brand-600' : 'bg-gray-200'"
              role="switch"
              :aria-checked="notificationPrefs[option.key]"
              @click="notificationPrefs[option.key] = !notificationPrefs[option.key]"
            >
              <span
                class="pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out"
                :class="notificationPrefs[option.key] ? 'translate-x-5' : 'translate-x-0'"
              />
            </button>
          </div>
        </div>

        <div class="mt-6 flex justify-end border-t border-gray-200 pt-4">
          <button :disabled="notificationsLoading" class="btn-primary gap-2" @click="saveNotificationPrefs">
            <Save class="h-4 w-4" />
            {{ notificationsLoading ? 'Saving...' : 'Save Preferences' }}
          </button>
        </div>
      </div>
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
          If you are the owner of a workspace, it will also be deleted along with all members' data.
        </p>
        <div class="mt-4">
          <label class="mb-1.5 block text-sm font-medium text-red-800">
            Type <strong>delete my account</strong> to confirm:
          </label>
          <input v-model="deleteConfirmText" type="text" class="input-field border-red-300 focus:border-red-500 focus:ring-red-500/20" placeholder="delete my account" />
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
