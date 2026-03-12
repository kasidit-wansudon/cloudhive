<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import type { User } from '@/types'
import {
  Search,
  Filter,
  UserPlus,
  MoreHorizontal,
  Mail,
  Shield,
  Ban,
  RefreshCw,
  ChevronDown,
} from 'lucide-vue-next'

const loading = ref(true)
const users = ref<User[]>([])
const searchQuery = ref('')
const roleFilter = ref('all')
const statusFilter = ref('all')
const currentPage = ref(1)
const pageSize = ref(20)
const showInviteModal = ref(false)

const roleOptions = [
  { value: 'all', label: 'All Roles' },
  { value: 'super_admin', label: 'Super Admin' },
  { value: 'admin', label: 'Admin' },
  { value: 'member', label: 'Member' },
  { value: 'viewer', label: 'Viewer' },
]

const statusOptions = [
  { value: 'all', label: 'All Statuses' },
  { value: 'active', label: 'Active' },
  { value: 'inactive', label: 'Inactive' },
  { value: 'suspended', label: 'Suspended' },
]

const filteredUsers = computed(() => {
  let result = users.value
  if (searchQuery.value) {
    const q = searchQuery.value.toLowerCase()
    result = result.filter(
      (u) =>
        u.name.toLowerCase().includes(q) ||
        u.email.toLowerCase().includes(q),
    )
  }
  if (roleFilter.value !== 'all') {
    result = result.filter((u) => u.role === roleFilter.value)
  }
  if (statusFilter.value !== 'all') {
    result = result.filter((u) => u.status === statusFilter.value)
  }
  return result
})

const paginatedUsers = computed(() => {
  const start = (currentPage.value - 1) * pageSize.value
  return filteredUsers.value.slice(start, start + pageSize.value)
})

const totalPages = computed(() => Math.ceil(filteredUsers.value.length / pageSize.value))

function roleBadgeClass(role: string): string {
  switch (role) {
    case 'super_admin': return 'bg-purple-100 text-purple-700'
    case 'admin': return 'bg-blue-100 text-blue-700'
    case 'member': return 'bg-green-100 text-green-700'
    case 'viewer': return 'bg-gray-100 text-gray-700'
    default: return 'bg-gray-100 text-gray-600'
  }
}

function statusBadgeClass(status: string): string {
  switch (status) {
    case 'active': return 'bg-green-100 text-green-700'
    case 'inactive': return 'bg-gray-100 text-gray-600'
    case 'suspended': return 'bg-red-100 text-red-700'
    default: return 'bg-gray-100 text-gray-600'
  }
}

function formatDate(date: string): string {
  return new Date(date).toLocaleDateString('en-US', {
    month: 'short',
    day: 'numeric',
    year: 'numeric',
  })
}

function resetFilters() {
  searchQuery.value = ''
  roleFilter.value = 'all'
  statusFilter.value = 'all'
  currentPage.value = 1
}

onMounted(async () => {
  try {
    users.value = [
      { id: '1', name: 'John Doe', email: 'john@acme.com', role: 'admin', status: 'active', avatarUrl: '', tenantId: 't-001', mfaEnabled: true, createdAt: '2025-11-15T08:00:00Z', lastLoginAt: '2026-03-12T10:30:00Z' },
      { id: '2', name: 'Jane Smith', email: 'jane@acme.com', role: 'member', status: 'active', avatarUrl: '', tenantId: 't-001', mfaEnabled: false, createdAt: '2025-12-01T10:00:00Z', lastLoginAt: '2026-03-12T09:15:00Z' },
      { id: '3', name: 'Mike Chen', email: 'mike@techstart.io', role: 'admin', status: 'active', avatarUrl: '', tenantId: 't-002', mfaEnabled: true, createdAt: '2026-01-10T14:00:00Z', lastLoginAt: '2026-03-10T15:45:00Z' },
      { id: '4', name: 'Sarah Kim', email: 'sarah@techstart.io', role: 'member', status: 'inactive', avatarUrl: '', tenantId: 't-002', mfaEnabled: false, createdAt: '2026-01-20T09:00:00Z', lastLoginAt: '2026-02-28T11:00:00Z' },
      { id: '5', name: 'Admin User', email: 'admin@cloudhive.io', role: 'super_admin', status: 'active', avatarUrl: '', tenantId: 't-000', mfaEnabled: true, createdAt: '2025-10-01T00:00:00Z', lastLoginAt: '2026-03-12T08:00:00Z' },
      { id: '6', name: 'Bob Wilson', email: 'bob@acme.com', role: 'viewer', status: 'active', avatarUrl: '', tenantId: 't-001', mfaEnabled: false, createdAt: '2026-02-14T16:00:00Z', lastLoginAt: '2026-03-11T14:20:00Z' },
      { id: '7', name: 'Alice Brown', email: 'alice@newco.io', role: 'admin', status: 'suspended', avatarUrl: '', tenantId: 't-003', mfaEnabled: true, createdAt: '2026-01-05T12:00:00Z', lastLoginAt: '2026-02-15T10:00:00Z' },
      { id: '8', name: 'Tom Baker', email: 'tom@acme.com', role: 'member', status: 'active', avatarUrl: '', tenantId: 't-001', mfaEnabled: false, createdAt: '2026-03-01T08:00:00Z', lastLoginAt: '2026-03-11T17:30:00Z' },
    ]
  } finally {
    loading.value = false
  }
})
</script>

<template>
  <div>
    <div class="mb-8 flex items-center justify-between">
      <div>
        <h1 class="text-2xl font-bold text-gray-900">Users</h1>
        <p class="mt-1 text-sm text-gray-500">Manage platform users across all tenants.</p>
      </div>
      <button class="btn-primary gap-2" @click="showInviteModal = true">
        <UserPlus class="h-4 w-4" />
        Invite User
      </button>
    </div>

    <!-- Stats -->
    <div class="mb-6 grid grid-cols-1 gap-4 sm:grid-cols-4">
      <div class="card">
        <p class="text-sm font-medium text-gray-500">Total Users</p>
        <p class="mt-1 text-2xl font-bold text-gray-900">{{ users.length }}</p>
      </div>
      <div class="card">
        <p class="text-sm font-medium text-gray-500">Active</p>
        <p class="mt-1 text-2xl font-bold text-green-600">{{ users.filter(u => u.status === 'active').length }}</p>
      </div>
      <div class="card">
        <p class="text-sm font-medium text-gray-500">MFA Enabled</p>
        <p class="mt-1 text-2xl font-bold text-blue-600">{{ users.filter(u => u.mfaEnabled).length }}</p>
      </div>
      <div class="card">
        <p class="text-sm font-medium text-gray-500">Suspended</p>
        <p class="mt-1 text-2xl font-bold text-red-600">{{ users.filter(u => u.status === 'suspended').length }}</p>
      </div>
    </div>

    <!-- Filters -->
    <div class="card mb-6">
      <div class="flex flex-col gap-4 lg:flex-row lg:items-end">
        <div class="flex-1">
          <label class="mb-1.5 block text-xs font-medium text-gray-500">Search</label>
          <div class="relative">
            <Search class="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400" />
            <input v-model="searchQuery" type="text" placeholder="Search by name or email..." class="input-field pl-10" />
          </div>
        </div>
        <div class="w-44">
          <label class="mb-1.5 block text-xs font-medium text-gray-500">Role</label>
          <div class="relative">
            <Filter class="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400" />
            <select v-model="roleFilter" class="input-field pl-10">
              <option v-for="opt in roleOptions" :key="opt.value" :value="opt.value">{{ opt.label }}</option>
            </select>
          </div>
        </div>
        <div class="w-44">
          <label class="mb-1.5 block text-xs font-medium text-gray-500">Status</label>
          <div class="relative">
            <ChevronDown class="absolute right-3 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400 pointer-events-none" />
            <select v-model="statusFilter" class="input-field pr-10">
              <option v-for="opt in statusOptions" :key="opt.value" :value="opt.value">{{ opt.label }}</option>
            </select>
          </div>
        </div>
        <button class="btn-secondary gap-1 px-3" @click="resetFilters" title="Reset filters">
          <RefreshCw class="h-4 w-4" />
        </button>
      </div>
    </div>

    <!-- Users Table -->
    <div class="card overflow-hidden p-0">
      <div class="overflow-x-auto">
        <table class="w-full text-left text-sm">
          <thead class="border-b border-gray-200 bg-gray-50">
            <tr>
              <th class="px-6 py-3 font-medium text-gray-500">User</th>
              <th class="px-6 py-3 font-medium text-gray-500">Role</th>
              <th class="px-6 py-3 font-medium text-gray-500">Status</th>
              <th class="px-6 py-3 font-medium text-gray-500">MFA</th>
              <th class="px-6 py-3 font-medium text-gray-500">Created</th>
              <th class="px-6 py-3 font-medium text-gray-500">Last Login</th>
              <th class="px-6 py-3 font-medium text-gray-500"></th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100">
            <tr v-if="loading" v-for="i in 5" :key="i" class="animate-pulse">
              <td class="px-6 py-4"><div class="h-4 w-40 rounded bg-gray-200" /></td>
              <td class="px-6 py-4"><div class="h-4 w-20 rounded bg-gray-200" /></td>
              <td class="px-6 py-4"><div class="h-4 w-16 rounded bg-gray-200" /></td>
              <td class="px-6 py-4"><div class="h-4 w-12 rounded bg-gray-200" /></td>
              <td class="px-6 py-4"><div class="h-4 w-24 rounded bg-gray-200" /></td>
              <td class="px-6 py-4"><div class="h-4 w-24 rounded bg-gray-200" /></td>
              <td class="px-6 py-4"><div class="h-4 w-6 rounded bg-gray-200" /></td>
            </tr>
            <tr v-else v-for="user in paginatedUsers" :key="user.id" class="hover:bg-gray-50">
              <td class="px-6 py-4">
                <div class="flex items-center gap-3">
                  <div class="flex h-9 w-9 flex-shrink-0 items-center justify-center rounded-full bg-brand-100 text-sm font-semibold text-brand-700">
                    {{ user.name.split(' ').map(n => n[0]).join('') }}
                  </div>
                  <div>
                    <p class="font-medium text-gray-900">{{ user.name }}</p>
                    <p class="text-xs text-gray-500">{{ user.email }}</p>
                  </div>
                </div>
              </td>
              <td class="px-6 py-4">
                <span class="inline-flex items-center rounded-full px-2.5 py-0.5 text-xs font-medium" :class="roleBadgeClass(user.role)">
                  {{ user.role.replace('_', ' ') }}
                </span>
              </td>
              <td class="px-6 py-4">
                <span class="inline-flex items-center gap-1 rounded-full px-2.5 py-0.5 text-xs font-medium" :class="statusBadgeClass(user.status)">
                  <span class="h-1.5 w-1.5 rounded-full" :class="user.status === 'active' ? 'bg-green-500' : user.status === 'suspended' ? 'bg-red-500' : 'bg-gray-400'" />
                  {{ user.status }}
                </span>
              </td>
              <td class="px-6 py-4">
                <Shield v-if="user.mfaEnabled" class="h-4 w-4 text-green-500" />
                <span v-else class="text-xs text-gray-400">Off</span>
              </td>
              <td class="whitespace-nowrap px-6 py-4 text-gray-500">{{ formatDate(user.createdAt) }}</td>
              <td class="whitespace-nowrap px-6 py-4 text-gray-500">{{ user.lastLoginAt ? formatDate(user.lastLoginAt) : 'Never' }}</td>
              <td class="px-6 py-4">
                <button class="flex h-8 w-8 items-center justify-center rounded-lg text-gray-400 hover:bg-gray-100 hover:text-gray-600">
                  <MoreHorizontal class="h-4 w-4" />
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <!-- Empty state -->
      <div v-if="!loading && filteredUsers.length === 0" class="py-12 text-center">
        <Search class="mx-auto h-8 w-8 text-gray-300" />
        <p class="mt-2 text-sm text-gray-500">No users found matching your filters.</p>
        <button class="mt-2 text-sm font-medium text-brand-600 hover:text-brand-700" @click="resetFilters">Clear filters</button>
      </div>

      <!-- Pagination -->
      <div v-if="filteredUsers.length > 0" class="flex items-center justify-between border-t border-gray-200 bg-gray-50 px-6 py-3">
        <p class="text-sm text-gray-500">
          Showing {{ (currentPage - 1) * pageSize + 1 }}-{{ Math.min(currentPage * pageSize, filteredUsers.length) }} of {{ filteredUsers.length }} users
        </p>
        <div class="flex items-center gap-2">
          <button class="btn-secondary px-3 py-1.5 text-xs" :disabled="currentPage <= 1" @click="currentPage--">Previous</button>
          <span class="text-sm text-gray-600">Page {{ currentPage }} of {{ totalPages }}</span>
          <button class="btn-secondary px-3 py-1.5 text-xs" :disabled="currentPage >= totalPages" @click="currentPage++">Next</button>
        </div>
      </div>
    </div>
  </div>
</template>
