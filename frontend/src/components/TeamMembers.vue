<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useAuthStore } from '@/stores/auth'
import { useTenantStore } from '@/stores/tenant'
import { useTenant } from '@/composables/useTenant'
import { useNotification } from '@/composables/useNotification'
import { invitationURL } from '@/lib/invitation'
import TryAgain from '@/components/TryAgain.vue'
import type { Invitation, NewInvitation, Role, TenantMember } from '@/types'
import { Copy, Link, Trash2 } from 'lucide-vue-next'

const authStore = useAuthStore()
const store = useTenantStore()
const { inviteMember, removeMember } = useTenant()
const { success, error: showError } = useNotification()

const form = reactive({ email: '', role: 'member' })
const busy = ref(false)
const made = ref<NewInvitation | null>(null) // its link can be shown only now

const myRole = computed<Role | undefined>(() =>
  authStore.isAdmin ? 'owner' : store.members.find((m) => m.userId === authStore.user?.id)?.role,
)
const canManage = computed(() => myRole.value === 'owner' || myRole.value === 'admin')

// Same rules as the API: only owners may change or remove an owner.
const canEdit = (m: TenantMember) => canManage.value && (m.role !== 'owner' || myRole.value === 'owner')
const roles = computed(() => (myRole.value === 'owner' ? ['owner', 'admin', 'member', 'viewer'] : ['admin', 'member', 'viewer']))

async function load() {
  await store.fetchMembers()
  if (!canManage.value) return
  await store.fetchInvitations().catch((err: unknown) => showError('Invitations not loaded', (err as { message?: string }).message))
}

onMounted(load)

const formatDate = (date: string) => new Date(date).toLocaleDateString('en-US', { month: 'short', day: 'numeric', year: 'numeric' })

const statusText = (i: Invitation) =>
  i.status === 'open' ? `Link works until ${formatDate(i.expiresAt!)}`
  : i.status === 'expired' ? 'Link expired: create a new link'
  : 'No working link: create a new link'

async function makeLink(email: string, role: string) {
  busy.value = true
  try {
    made.value = (await inviteMember(email, role)) ?? null
    return true
  } catch {
    return false // the message is shown by inviteMember
  } finally {
    busy.value = false
  }
}

async function invite() {
  if (await makeLink(form.email, form.role)) form.email = ''
}

async function newLink(i: Invitation) {
  if (i.status === 'open' && !confirm(`Create a new link for ${i.email}? The link you passed on stops working.`)) return
  await makeLink(i.email, i.role)
}

async function copyLink() {
  if (!made.value) return
  try {
    await navigator.clipboard.writeText(invitationURL(made.value.token))
    success('Link copied')
  } catch {
    showError('Not copied', 'Select the link and copy it by hand.')
  }
}

async function withdraw(i: Invitation) {
  if (!confirm(`Withdraw the invitation for ${i.email}?`)) return
  try {
    await store.withdrawInvitation(i.id)
    if (made.value?.id === i.id) made.value = null
    success('Invitation withdrawn', `The link for ${i.email} no longer works.`)
  } catch (err: unknown) {
    showError('Not withdrawn', (err as { message?: string }).message)
  }
}

async function changeRole(m: TenantMember, event: Event) {
  const select = event.target as HTMLSelectElement
  try {
    await store.updateMemberRole(m.userId, select.value)
    success('Role changed', `${m.user.name || m.user.email} is now ${select.value}.`)
  } catch (err: unknown) {
    select.value = m.role
    showError('Role not changed', (err as { message?: string }).message)
  }
}

async function remove(m: TenantMember) {
  const name = m.user.name || m.user.email
  if (!confirm(`Remove ${name} from ${store.currentTenant?.name}?`)) return
  await removeMember(m.userId, name).catch(() => {}) // the message is shown by removeMember
}
</script>

<template>
  <p v-if="!store.currentTenant" class="card text-sm text-gray-600">You do not belong to an organization.</p>
  <TryAgain
    v-else-if="store.error && !store.members.length"
    title="Could not load the team"
    :message="store.error"
    :busy="store.membersLoading"
    @retry="load"
  />
  <div v-else class="card">
    <h2 class="text-lg font-semibold text-gray-900">Team of {{ store.currentTenant?.name }}</h2>
    <p v-if="canManage" class="mt-1 text-sm text-gray-500">
      Create a link and pass it on yourself, no e-mail is sent. It is valid for 7 days and lets in the first person who uses it.
    </p>

    <form v-if="canManage" class="mt-6 flex flex-col gap-3 sm:flex-row" @submit.prevent="invite">
      <input v-model.trim="form.email" type="email" required placeholder="name@company.com" aria-label="Email address" class="input-field sm:flex-1" />
      <select v-model="form.role" aria-label="Role" class="input-field sm:w-36">
        <option value="admin">Admin</option>
        <option value="member">Member</option>
        <option value="viewer">Viewer</option>
      </select>
      <button type="submit" :disabled="busy" class="btn-primary gap-2">
        <Link class="h-4 w-4" /> Create link
      </button>
    </form>

    <div v-if="made" class="mt-4 rounded-lg border border-brand-200 bg-brand-50 p-4">
      <label for="invitation-link" class="block break-words text-sm font-medium text-brand-900">Invitation link for {{ made.email }}</label>
      <div class="mt-2 flex gap-2">
        <input
          id="invitation-link"
          :value="invitationURL(made.token)"
          readonly
          class="input-field min-w-0 flex-1"
          @focus="($event.target as HTMLInputElement).select()"
        />
        <button type="button" class="btn-secondary gap-2" @click="copyLink"><Copy class="h-4 w-4" /> Copy</button>
      </div>
      <p class="mt-2 text-xs text-brand-900">Copy it now: it is shown only this once.</p>
    </div>

    <ul class="mt-6 divide-y divide-gray-100">
      <li v-for="m in store.members" :key="m.userId" class="flex flex-wrap items-center gap-3 py-4">
        <div class="min-w-0 flex-1">
          <p class="truncate text-sm font-medium text-gray-900">
            {{ m.user.name || m.user.email }}
            <span v-if="m.userId === authStore.user?.id" class="text-gray-500">(you)</span>
          </p>
          <p class="truncate text-xs text-gray-500">{{ m.user.email }}</p>
        </div>
        <select
          v-if="canEdit(m)"
          :value="m.role"
          :aria-label="`Role of ${m.user.name || m.user.email}`"
          class="input-field w-32 capitalize"
          @change="changeRole(m, $event)"
        >
          <option v-for="r in roles" :key="r" :value="r">{{ r }}</option>
        </select>
        <span v-else class="rounded-full bg-gray-100 px-2.5 py-0.5 text-xs font-medium capitalize text-gray-700">{{ m.role }}</span>
        <button
          v-if="canEdit(m) && m.userId !== authStore.user?.id"
          class="flex h-9 w-9 items-center justify-center rounded-lg text-gray-400 hover:bg-red-50 hover:text-red-600"
          :aria-label="`Remove ${m.user.name || m.user.email}`"
          @click="remove(m)"
        >
          <Trash2 class="h-4 w-4" />
        </button>
      </li>
    </ul>

    <template v-if="canManage && store.invitations.length">
      <h3 class="mt-6 text-sm font-semibold text-gray-900">Open invitations</h3>
      <ul class="mt-2 divide-y divide-gray-100">
        <li v-for="i in store.invitations" :key="i.id" class="flex flex-wrap items-center gap-3 py-4">
          <div class="min-w-0 flex-1 basis-48">
            <p class="truncate text-sm font-medium text-gray-900">{{ i.email }}</p>
            <p class="text-xs" :class="i.status === 'open' ? 'text-gray-500' : 'text-amber-700'">{{ statusText(i) }}</p>
          </div>
          <span class="rounded-full bg-gray-100 px-2.5 py-0.5 text-xs font-medium capitalize text-gray-700">{{ i.role }}</span>
          <button class="btn-secondary px-3 py-1.5 text-xs" :disabled="busy" :aria-label="`New link for ${i.email}`" @click="newLink(i)">New link</button>
          <button
            class="flex h-9 w-9 items-center justify-center rounded-lg text-gray-400 hover:bg-red-50 hover:text-red-600"
            :aria-label="`Withdraw the invitation for ${i.email}`"
            @click="withdraw(i)"
          >
            <Trash2 class="h-4 w-4" />
          </button>
        </li>
      </ul>
    </template>
  </div>
</template>
