<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { tenantsApi } from '@/api/tenants'
import { useAuthStore } from '@/stores/auth'
import { useTenantStore } from '@/stores/tenant'
import { useNotification } from '@/composables/useNotification'
import { forgetInvitation, keepInvitation, pendingInvitation } from '@/lib/invitation'
import type { ApiError, InvitationPreview } from '@/types'

const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()
const tenantStore = useTenantStore()
const { success } = useNotification()

const invitation = ref<InvitationPreview | null>(null)
const problem = ref('')
const dead = ref(false) // the link will never work again
const busy = ref(true)

const messages: Record<string, string> = {
  INVITATION_INVALID: 'This invitation link does not work. It was already used, withdrawn or replaced by a newer one.',
  INVITATION_EXPIRED: 'This invitation link has expired.',
  TENANT_SUSPENDED: 'The organization behind this invitation is suspended.',
  ALREADY_MEMBER: 'You are already a member of this organization.',
  SEAT_LIMIT: 'This organization has no free seat. Its owner can upgrade the plan; the link keeps working.',
}

function explain(err: unknown) {
  const { code, message } = err as ApiError
  problem.value = messages[code] ?? message
  dead.value = code === 'INVITATION_INVALID' || code === 'INVITATION_EXPIRED'
  // Nothing is left to join or to keep.
  if (dead.value) {
    invitation.value = null
    forgetInvitation()
  }
}

const otherAddress = computed(() => authStore.isAuthenticated && invitation.value?.email !== authStore.user?.email)

async function load() {
  busy.value = true
  problem.value = ''
  invitation.value = null
  try {
    await authStore.initialize() // asks again when the server did not answer before
    invitation.value = await tenantsApi.lookupInvitation(pendingInvitation())
  } catch (err: unknown) {
    explain(err)
  } finally {
    busy.value = false
  }
}

// Also when another link is pasted into the same tab: then only the fragment changes.
watch(
  () => route.hash,
  (hash) => {
    if (route.name !== 'invite') return
    if (!hash) return void load()
    keepInvitation(hash.slice(1))
    void router.replace({ name: 'invite' }) // drops the token from the address bar
  },
  { immediate: true },
)

async function accept() {
  busy.value = true
  problem.value = ''
  try {
    const { tenantId } = await tenantsApi.acceptInvitation(pendingInvitation())
    forgetInvitation()
    await tenantStore.fetchTenants()
    await tenantStore.switchTenant(tenantId)
    success('Welcome to the team', `You joined ${invitation.value?.tenantName}.`)
    await router.push('/dashboard')
  } catch (err: unknown) {
    explain(err)
  } finally {
    busy.value = false
  }
}

async function leave() {
  forgetInvitation()
  await router.push(authStore.isAuthenticated ? '/dashboard' : '/')
}
</script>

<template>
  <div class="flex min-h-screen items-center justify-center px-4 py-12">
    <div class="card w-full max-w-md">
      <RouterLink to="/" class="flex items-center gap-2 text-xl font-bold text-brand-600">
        <div class="flex h-8 w-8 items-center justify-center rounded-lg bg-brand-600 text-white">
          <span class="text-sm font-bold">C</span>
        </div>
        CloudHive
      </RouterLink>

      <div v-if="busy && !invitation" class="mt-6 h-24 animate-pulse rounded-lg bg-gray-100" />

      <template v-else-if="invitation">
        <h1 class="mt-6 break-words text-2xl font-bold text-gray-900">Join {{ invitation.tenantName }}</h1>
        <p class="mt-2 break-words text-sm text-gray-600">
          You are invited as <span class="font-medium text-gray-900">{{ invitation.role }}</span
          >. The link was made for {{ invitation.email }} and works once, until
          {{ new Date(invitation.expiresAt).toLocaleString('en-US', { dateStyle: 'medium', timeStyle: 'short' }) }}.
        </p>
        <div v-if="problem" class="mt-4 rounded-lg border border-red-200 bg-red-50 p-3 text-sm text-red-700" role="alert">{{ problem }}</div>

        <template v-if="authStore.isAuthenticated">
          <p v-if="otherAddress" class="mt-4 break-words rounded-lg bg-amber-50 p-3 text-sm text-amber-800">
            You are signed in as {{ authStore.user?.email }}. This account will join.
          </p>
          <button class="btn-primary mt-6 w-full" :disabled="busy" @click="accept">
            <span class="truncate">{{ busy ? 'Joining...' : `Join as ${authStore.user?.email}` }}</span>
          </button>
          <button class="btn-secondary mt-3 w-full" :disabled="busy" @click="authStore.logout()">Use another account</button>
        </template>
        <template v-else>
          <RouterLink to="/login" class="btn-primary mt-6 w-full">Sign in to join</RouterLink>
          <RouterLink to="/register" class="btn-secondary mt-3 w-full">Create an account</RouterLink>
        </template>
        <button class="mt-4 w-full text-center text-sm text-gray-500 hover:text-gray-700" @click="leave">Not now</button>
      </template>

      <template v-else>
        <h1 class="mt-6 text-2xl font-bold text-gray-900">Invitation not available</h1>
        <p class="mt-2 text-sm text-gray-600" role="alert">{{ problem }}{{ dead ? ' Ask the person who invited you for a new link.' : '' }}</p>
        <button v-if="!dead" class="btn-primary mt-6 w-full" @click="load">Try again</button>
        <button class="mt-6 w-full" :class="dead ? 'btn-primary' : 'btn-secondary'" @click="leave">{{ authStore.isAuthenticated ? 'Go to the dashboard' : 'Go to the home page' }}</button>
      </template>
    </div>
  </div>
</template>
