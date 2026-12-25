<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useAuthStore } from '@/stores/auth'
import { useTenantStore } from '@/stores/tenant'
import { useTenant } from '@/composables/useTenant'
import { useNotification } from '@/composables/useNotification'
import type { Role, TenantMember } from '@/types'
import { Trash2, UserPlus } from 'lucide-vue-next'

const authStore = useAuthStore()
const store = useTenantStore()
const { inviteMember, removeMember } = useTenant()
const { success, error: showError } = useNotification()

const form = reactive({ email: '', role: 'member' })
const busy = ref(false)

const myRole = computed<Role | undefined>(() =>
  authStore.isAdmin ? 'owner' : store.members.find((m) => m.userId === authStore.user?.id)?.role,
)
const canManage = computed(() => myRole.value === 'owner' || myRole.value === 'admin')

// Same rules as the API: only owners may change or remove an owner.
const canEdit = (m: TenantMember) => canManage.value && (m.role !== 'owner' || myRole.value === 'owner')
const roles = computed(() => (myRole.value === 'owner' ? ['owner', 'admin', 'member', 'viewer'] : ['admin', 'member', 'viewer']))

onMounted(store.fetchMembers)

async function invite() {
  busy.value = true
  try {
    await inviteMember(form.email, form.role)
    form.email = ''
  } catch {
    // the message is shown by inviteMember
  } finally {
    busy.value = false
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
  <div class="card">
    <h2 class="text-lg font-semibold text-gray-900">Team of {{ store.currentTenant?.name }}</h2>
    <p class="mt-1 text-sm text-gray-500">
      No e-mail is sent: tell people to register with the address you add here. They join as soon as they do.
    </p>

    <form v-if="canManage" class="mt-6 flex flex-col gap-3 sm:flex-row" @submit.prevent="invite">
      <input v-model.trim="form.email" type="email" required placeholder="name@company.com" aria-label="Email address" class="input-field sm:flex-1" />
      <select v-model="form.role" aria-label="Role" class="input-field sm:w-36">
        <option value="admin">Admin</option>
        <option value="member">Member</option>
        <option value="viewer">Viewer</option>
      </select>
      <button type="submit" :disabled="busy" class="btn-primary gap-2">
        <UserPlus class="h-4 w-4" /> Add
      </button>
    </form>

    <ul class="mt-6 divide-y divide-gray-100">
      <li v-for="m in store.members" :key="m.userId" class="flex flex-wrap items-center gap-3 py-4">
        <div class="min-w-0 flex-1">
          <p class="truncate text-sm font-medium text-gray-900">
            {{ m.user.name || m.user.email }}
            <span v-if="m.userId === authStore.user?.id" class="text-gray-400">(you)</span>
          </p>
          <p class="truncate text-xs text-gray-500">{{ m.user.status === 'invited' ? 'Not registered yet' : m.user.email }}</p>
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
  </div>
</template>
