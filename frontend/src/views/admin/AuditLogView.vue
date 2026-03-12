<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import type { AuditEntry } from '@/types'
import {
  Search,
  Filter,
  Download,
  Calendar,
  Clock,
  User,
  Shield,
  Settings,
  LogIn,
  UserPlus,
  Trash2,
  RefreshCw,
} from 'lucide-vue-next'

const loading = ref(true)
const entries = ref<AuditEntry[]>([])
const searchQuery = ref('')
const actionFilter = ref('all')
const dateFrom = ref('')
const dateTo = ref('')
const currentPage = ref(1)
const pageSize = ref(25)

const actionTypes = [
  { value: 'all', label: 'All Actions' },
  { value: 'auth.login', label: 'Login' },
  { value: 'auth.logout', label: 'Logout' },
  { value: 'user.create', label: 'User Created' },
  { value: 'user.update', label: 'User Updated' },
  { value: 'user.delete', label: 'User Deleted' },
  { value: 'tenant.create', label: 'Tenant Created' },
  { value: 'tenant.update', label: 'Tenant Updated' },
  { value: 'billing.subscribe', label: 'Subscription' },
  { value: 'settings.update', label: 'Settings Changed' },
]

const filteredEntries = computed(() => {
  let result = entries.value
  if (searchQuery.value) {
    const q = searchQuery.value.toLowerCase()
    result = result.filter(
      (e) =>
        e.actor.toLowerCase().includes(q) ||
        e.actorEmail.toLowerCase().includes(q) ||
        e.action.toLowerCase().includes(q) ||
        e.resource.toLowerCase().includes(q),
    )
  }
  if (actionFilter.value !== 'all') {
    result = result.filter((e) => e.action === actionFilter.value)
  }
  if (dateFrom.value) {
    const from = new Date(dateFrom.value)
    result = result.filter((e) => new Date(e.timestamp) >= from)
  }
  if (dateTo.value) {
    const to = new Date(dateTo.value)
    to.setHours(23, 59, 59)
    result = result.filter((e) => new Date(e.timestamp) <= to)
  }
  return result
})

const paginatedEntries = computed(() => {
  const start = (currentPage.value - 1) * pageSize.value
  return filteredEntries.value.slice(start, start + pageSize.value)
})

const totalPages = computed(() => Math.ceil(filteredEntries.value.length / pageSize.value))

function actionIcon(action: string) {
  if (action.startsWith('auth.login')) return LogIn
  if (action.startsWith('auth')) return Shield
  if (action.startsWith('user.create') || action.startsWith('user.invite')) return UserPlus
  if (action.startsWith('user.delete')) return Trash2
  if (action.startsWith('user')) return User
  if (action.startsWith('settings')) return Settings
  return Clock
}

function actionColor(action: string): string {
  if (action.includes('delete') || action.includes('suspend')) return 'bg-red-100 text-red-600'
  if (action.includes('create') || action.includes('invite')) return 'bg-green-100 text-green-600'
  if (action.includes('login') || action.includes('auth')) return 'bg-blue-100 text-blue-600'
  if (action.includes('update') || action.includes('settings')) return 'bg-amber-100 text-amber-600'
  return 'bg-gray-100 text-gray-600'
}

function formatTimestamp(ts: string): string {
  return new Date(ts).toLocaleString('en-US', {
    month: 'short',
    day: 'numeric',
    year: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  })
}

function exportCSV() {
  const headers = ['Timestamp', 'Actor', 'Email', 'Action', 'Resource', 'Resource ID', 'IP Address']
  const rows = filteredEntries.value.map((e) => [
    e.timestamp,
    e.actor,
    e.actorEmail,
    e.action,
    e.resource,
    e.resourceId,
    e.ipAddress,
  ])
  const csv = [headers, ...rows].map((row) => row.map((cell) => `"${cell}"`).join(',')).join('\n')
  const blob = new Blob([csv], { type: 'text/csv' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `audit-log-${new Date().toISOString().split('T')[0]}.csv`
  a.click()
  URL.revokeObjectURL(url)
}

function resetFilters() {
  searchQuery.value = ''
  actionFilter.value = 'all'
  dateFrom.value = ''
  dateTo.value = ''
  currentPage.value = 1
}

onMounted(async () => {
  try {
    entries.value = [
      { id: '1', actor: 'John Doe', actorEmail: 'john@acme.com', action: 'auth.login', resource: 'session', resourceId: 's-001', details: {}, ipAddress: '192.168.1.10', userAgent: 'Chrome/122', timestamp: '2026-03-12T10:30:00Z' },
      { id: '2', actor: 'Jane Smith', actorEmail: 'jane@acme.com', action: 'user.create', resource: 'user', resourceId: 'u-045', details: { email: 'new@acme.com' }, ipAddress: '10.0.0.5', userAgent: 'Firefox/124', timestamp: '2026-03-12T09:15:00Z' },
      { id: '3', actor: 'System', actorEmail: 'system@cloudhive.io', action: 'billing.subscribe', resource: 'subscription', resourceId: 'sub-012', details: { plan: 'professional' }, ipAddress: '127.0.0.1', userAgent: 'Internal', timestamp: '2026-03-11T16:45:00Z' },
      { id: '4', actor: 'Admin User', actorEmail: 'admin@cloudhive.io', action: 'tenant.update', resource: 'tenant', resourceId: 't-003', details: { field: 'status', value: 'suspended' }, ipAddress: '10.0.0.1', userAgent: 'Chrome/122', timestamp: '2026-03-11T14:20:00Z' },
      { id: '5', actor: 'Jane Smith', actorEmail: 'jane@acme.com', action: 'settings.update', resource: 'tenant_settings', resourceId: 't-001', details: { setting: 'notifications' }, ipAddress: '10.0.0.5', userAgent: 'Firefox/124', timestamp: '2026-03-11T11:00:00Z' },
      { id: '6', actor: 'John Doe', actorEmail: 'john@acme.com', action: 'user.delete', resource: 'user', resourceId: 'u-023', details: {}, ipAddress: '192.168.1.10', userAgent: 'Chrome/122', timestamp: '2026-03-10T17:30:00Z' },
      { id: '7', actor: 'Mike Chen', actorEmail: 'mike@techstart.io', action: 'auth.login', resource: 'session', resourceId: 's-002', details: {}, ipAddress: '172.16.0.20', userAgent: 'Safari/17', timestamp: '2026-03-10T15:45:00Z' },
      { id: '8', actor: 'Admin User', actorEmail: 'admin@cloudhive.io', action: 'tenant.create', resource: 'tenant', resourceId: 't-008', details: { name: 'NewCo Labs' }, ipAddress: '10.0.0.1', userAgent: 'Chrome/122', timestamp: '2026-03-10T10:00:00Z' },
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
        <h1 class="text-2xl font-bold text-gray-900">Audit Log</h1>
        <p class="mt-1 text-sm text-gray-500">Track all actions and changes across the platform.</p>
      </div>
      <button class="btn-secondary gap-2" @click="exportCSV">
        <Download class="h-4 w-4" />
        Export CSV
      </button>
    </div>

    <!-- Filters -->
    <div class="card mb-6">
      <div class="flex flex-col gap-4 lg:flex-row lg:items-end">
        <div class="flex-1">
          <label class="mb-1.5 block text-xs font-medium text-gray-500">Search</label>
          <div class="relative">
            <Search class="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400" />
            <input v-model="searchQuery" type="text" placeholder="Search by actor, email, action, or resource..." class="input-field pl-10" />
          </div>
        </div>
        <div class="w-48">
          <label class="mb-1.5 block text-xs font-medium text-gray-500">Action</label>
          <div class="relative">
            <Filter class="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400" />
            <select v-model="actionFilter" class="input-field pl-10">
              <option v-for="opt in actionTypes" :key="opt.value" :value="opt.value">{{ opt.label }}</option>
            </select>
          </div>
        </div>
        <div class="w-44">
          <label class="mb-1.5 block text-xs font-medium text-gray-500">From</label>
          <div class="relative">
            <Calendar class="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400" />
            <input v-model="dateFrom" type="date" class="input-field pl-10" />
          </div>
        </div>
        <div class="w-44">
          <label class="mb-1.5 block text-xs font-medium text-gray-500">To</label>
          <div class="relative">
            <Calendar class="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400" />
            <input v-model="dateTo" type="date" class="input-field pl-10" />
          </div>
        </div>
        <button class="btn-secondary gap-1 px-3" @click="resetFilters" title="Reset filters">
          <RefreshCw class="h-4 w-4" />
        </button>
      </div>
    </div>

    <!-- Audit Log Table -->
    <div class="card overflow-hidden p-0">
      <div class="overflow-x-auto">
        <table class="w-full text-left text-sm">
          <thead class="border-b border-gray-200 bg-gray-50">
            <tr>
              <th class="px-6 py-3 font-medium text-gray-500">Timestamp</th>
              <th class="px-6 py-3 font-medium text-gray-500">Actor</th>
              <th class="px-6 py-3 font-medium text-gray-500">Action</th>
              <th class="px-6 py-3 font-medium text-gray-500">Resource</th>
              <th class="px-6 py-3 font-medium text-gray-500">IP Address</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100">
            <tr v-if="loading" v-for="i in 5" :key="i" class="animate-pulse">
              <td class="px-6 py-4"><div class="h-4 w-40 rounded bg-gray-200" /></td>
              <td class="px-6 py-4"><div class="h-4 w-24 rounded bg-gray-200" /></td>
              <td class="px-6 py-4"><div class="h-4 w-20 rounded bg-gray-200" /></td>
              <td class="px-6 py-4"><div class="h-4 w-16 rounded bg-gray-200" /></td>
              <td class="px-6 py-4"><div class="h-4 w-24 rounded bg-gray-200" /></td>
            </tr>
            <tr v-else v-for="entry in paginatedEntries" :key="entry.id" class="hover:bg-gray-50">
              <td class="whitespace-nowrap px-6 py-4 text-gray-500">
                <div class="flex items-center gap-2">
                  <Clock class="h-3.5 w-3.5 text-gray-400" />
                  {{ formatTimestamp(entry.timestamp) }}
                </div>
              </td>
              <td class="px-6 py-4">
                <div>
                  <p class="font-medium text-gray-900">{{ entry.actor }}</p>
                  <p class="text-xs text-gray-500">{{ entry.actorEmail }}</p>
                </div>
              </td>
              <td class="px-6 py-4">
                <span class="inline-flex items-center gap-1.5 rounded-full px-2.5 py-0.5 text-xs font-medium" :class="actionColor(entry.action)">
                  <component :is="actionIcon(entry.action)" class="h-3 w-3" />
                  {{ entry.action }}
                </span>
              </td>
              <td class="px-6 py-4">
                <p class="text-gray-900">{{ entry.resource }}</p>
                <p class="font-mono text-xs text-gray-400">{{ entry.resourceId }}</p>
              </td>
              <td class="whitespace-nowrap px-6 py-4 font-mono text-xs text-gray-500">{{ entry.ipAddress }}</td>
            </tr>
          </tbody>
        </table>
      </div>

      <!-- Empty state -->
      <div v-if="!loading && filteredEntries.length === 0" class="py-12 text-center">
        <Shield class="mx-auto h-8 w-8 text-gray-300" />
        <p class="mt-2 text-sm text-gray-500">No audit entries found matching your filters.</p>
        <button class="mt-2 text-sm font-medium text-brand-600 hover:text-brand-700" @click="resetFilters">Clear filters</button>
      </div>

      <!-- Pagination -->
      <div v-if="filteredEntries.length > 0" class="flex items-center justify-between border-t border-gray-200 bg-gray-50 px-6 py-3">
        <p class="text-sm text-gray-500">
          Showing {{ (currentPage - 1) * pageSize + 1 }}-{{ Math.min(currentPage * pageSize, filteredEntries.length) }} of {{ filteredEntries.length }} entries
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
