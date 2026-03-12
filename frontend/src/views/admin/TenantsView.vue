<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { tenantsApi } from '@/api/tenants'
import { useNotification } from '@/composables/useNotification'
import DataTable from '@/components/DataTable.vue'
import type { Tenant, PaginatedResponse } from '@/types'
import {
  Search,
  Filter,
  Building2,
  MoreVertical,
  Ban,
  CheckCircle,
  LogIn,
  Eye,
} from 'lucide-vue-next'

const { success, error: showError } = useNotification()

const loading = ref(true)
const tenants = ref<Tenant[]>([])
const totalTenants = ref(0)
const currentPage = ref(1)
const pageSize = ref(20)
const searchQuery = ref('')
const statusFilter = ref<string>('all')
const planFilter = ref<string>('all')
const actionMenuOpen = ref<string | null>(null)

const filteredTenants = computed(() => {
  let result = tenants.value
  if (searchQuery.value) {
    const q = searchQuery.value.toLowerCase()
    result = result.filter((t) => t.name.toLowerCase().includes(q) || t.slug.toLowerCase().includes(q))
  }
  if (statusFilter.value !== 'all') {
    result = result.filter((t) => t.status === statusFilter.value)
  }
  if (planFilter.value !== 'all') {
    result = result.filter((t) => t.plan === planFilter.value)
  }
  return result
})

const totalPages = computed(() => Math.ceil(totalTenants.value / pageSize.value))

onMounted(async () => {
  await fetchTenants()
})

async function fetchTenants() {
  loading.value = true
  try {
    const response: PaginatedResponse<Tenant> = await tenantsApi.list({
      page: currentPage.value,
      pageSize: pageSize.value,
      search: searchQuery.value,
    })
    tenants.value = response.data
    totalTenants.value = response.total
  } catch {
    // Use mock data on error
    tenants.value = [
      { id: '1', name: 'Acme Corporation', slug: 'acme-corp', plan: 'enterprise', status: 'active', ownerId: 'u1', userCount: 145, createdAt: '2025-06-15T00:00:00Z', updatedAt: '2026-03-10T00:00:00Z', settings: {} },
      { id: '2', name: 'TechStart Inc', slug: 'techstart', plan: 'professional', status: 'active', ownerId: 'u2', userCount: 32, createdAt: '2025-09-20T00:00:00Z', updatedAt: '2026-03-11T00:00:00Z', settings: {} },
      { id: '3', name: 'GreenLeaf Labs', slug: 'greenleaf', plan: 'starter', status: 'trial', ownerId: 'u3', userCount: 8, createdAt: '2026-02-28T00:00:00Z', updatedAt: '2026-03-12T00:00:00Z', settings: {} },
      { id: '4', name: 'DataFlow Systems', slug: 'dataflow', plan: 'professional', status: 'active', ownerId: 'u4', userCount: 67, createdAt: '2025-11-05T00:00:00Z', updatedAt: '2026-03-09T00:00:00Z', settings: {} },
      { id: '5', name: 'Sunset Media', slug: 'sunset-media', plan: 'starter', status: 'suspended', ownerId: 'u5', userCount: 12, createdAt: '2025-08-12T00:00:00Z', updatedAt: '2026-03-01T00:00:00Z', settings: {} },
      { id: '6', name: 'Nova Analytics', slug: 'nova-analytics', plan: 'enterprise', status: 'active', ownerId: 'u6', userCount: 89, createdAt: '2025-07-03T00:00:00Z', updatedAt: '2026-03-12T00:00:00Z', settings: {} },
      { id: '7', name: 'PixelPerfect Design', slug: 'pixelperfect', plan: 'free', status: 'active', ownerId: 'u7', userCount: 3, createdAt: '2026-01-10T00:00:00Z', updatedAt: '2026-03-05T00:00:00Z', settings: {} },
    ]
    totalTenants.value = tenants.value.length
  } finally {
    loading.value = false
  }
}

async function handleSuspend(tenant: Tenant) {
  try {
    await tenantsApi.suspend(tenant.id)
    tenant.status = 'suspended'
    success('Tenant suspended', `${tenant.name} has been suspended.`)
  } catch {
    showError('Action failed', `Could not suspend ${tenant.name}.`)
  }
  actionMenuOpen.value = null
}

async function handleActivate(tenant: Tenant) {
  try {
    await tenantsApi.activate(tenant.id)
    tenant.status = 'active'
    success('Tenant activated', `${tenant.name} has been activated.`)
  } catch {
    showError('Action failed', `Could not activate ${tenant.name}.`)
  }
  actionMenuOpen.value = null
}

function handleImpersonate(tenant: Tenant) {
  // In a real app, this would switch context to the tenant
  success('Impersonating', `Now viewing as ${tenant.name}`)
  actionMenuOpen.value = null
}

function toggleActionMenu(tenantId: string) {
  actionMenuOpen.value = actionMenuOpen.value === tenantId ? null : tenantId
}

function formatDate(date: string): string {
  return new Date(date).toLocaleDateString('en-US', { month: 'short', day: 'numeric', year: 'numeric' })
}

function statusBadge(status: string): string {
  switch (status) {
    case 'active': return 'bg-green-100 text-green-700'
    case 'trial': return 'bg-blue-100 text-blue-700'
    case 'suspended': return 'bg-red-100 text-red-700'
    case 'cancelled': return 'bg-gray-100 text-gray-600'
    default: return 'bg-gray-100 text-gray-600'
  }
}
</script>

<template>
  <div>
    <div class="mb-8 flex items-center justify-between">
      <div>
        <h1 class="text-2xl font-bold text-gray-900">Tenants</h1>
        <p class="mt-1 text-sm text-gray-500">Manage all tenants on the platform. {{ totalTenants }} total tenants.</p>
      </div>
    </div>

    <!-- Filters -->
    <div class="card mb-6">
      <div class="flex flex-col gap-4 sm:flex-row sm:items-center">
        <div class="relative flex-1">
          <Search class="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400" />
          <input v-model="searchQuery" type="text" placeholder="Search by name or slug..." class="input-field pl-10" />
        </div>
        <div class="flex gap-3">
          <div class="flex items-center gap-2">
            <Filter class="h-4 w-4 text-gray-400" />
            <select v-model="statusFilter" class="input-field w-36">
              <option value="all">All Statuses</option>
              <option value="active">Active</option>
              <option value="trial">Trial</option>
              <option value="suspended">Suspended</option>
              <option value="cancelled">Cancelled</option>
            </select>
          </div>
          <select v-model="planFilter" class="input-field w-36">
            <option value="all">All Plans</option>
            <option value="free">Free</option>
            <option value="starter">Starter</option>
            <option value="professional">Professional</option>
            <option value="enterprise">Enterprise</option>
          </select>
        </div>
      </div>
    </div>

    <!-- Tenants Table -->
    <div class="card overflow-hidden p-0">
      <div class="overflow-x-auto">
        <table class="w-full text-left text-sm">
          <thead class="border-b border-gray-200 bg-gray-50">
            <tr>
              <th class="px-6 py-3 font-medium text-gray-500">Tenant</th>
              <th class="px-6 py-3 font-medium text-gray-500">Plan</th>
              <th class="px-6 py-3 font-medium text-gray-500">Status</th>
              <th class="px-6 py-3 font-medium text-gray-500">Users</th>
              <th class="px-6 py-3 font-medium text-gray-500">Created</th>
              <th class="px-6 py-3 font-medium text-gray-500">Actions</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100">
            <tr v-if="loading" v-for="i in 5" :key="i" class="animate-pulse">
              <td class="px-6 py-4"><div class="h-4 w-32 rounded bg-gray-200" /></td>
              <td class="px-6 py-4"><div class="h-4 w-20 rounded bg-gray-200" /></td>
              <td class="px-6 py-4"><div class="h-4 w-16 rounded bg-gray-200" /></td>
              <td class="px-6 py-4"><div class="h-4 w-8 rounded bg-gray-200" /></td>
              <td class="px-6 py-4"><div class="h-4 w-24 rounded bg-gray-200" /></td>
              <td class="px-6 py-4"><div class="h-4 w-8 rounded bg-gray-200" /></td>
            </tr>
            <tr v-else v-for="tenant in filteredTenants" :key="tenant.id" class="hover:bg-gray-50">
              <td class="px-6 py-4">
                <div class="flex items-center gap-3">
                  <div class="flex h-10 w-10 items-center justify-center rounded-lg bg-brand-50 text-brand-600">
                    <Building2 class="h-5 w-5" />
                  </div>
                  <div>
                    <p class="font-medium text-gray-900">{{ tenant.name }}</p>
                    <p class="text-xs text-gray-500">{{ tenant.slug }}</p>
                  </div>
                </div>
              </td>
              <td class="px-6 py-4">
                <span class="rounded-full bg-brand-50 px-2.5 py-0.5 text-xs font-medium capitalize text-brand-700">{{ tenant.plan }}</span>
              </td>
              <td class="px-6 py-4">
                <span class="inline-flex rounded-full px-2.5 py-0.5 text-xs font-medium capitalize" :class="statusBadge(tenant.status)">{{ tenant.status }}</span>
              </td>
              <td class="px-6 py-4 text-gray-600">{{ tenant.userCount }}</td>
              <td class="px-6 py-4 text-gray-500">{{ formatDate(tenant.createdAt) }}</td>
              <td class="relative px-6 py-4">
                <button class="rounded-lg p-1 text-gray-400 hover:bg-gray-100 hover:text-gray-600" @click="toggleActionMenu(tenant.id)">
                  <MoreVertical class="h-4 w-4" />
                </button>
                <div
                  v-if="actionMenuOpen === tenant.id"
                  class="absolute right-6 z-10 mt-1 w-48 rounded-lg border border-gray-200 bg-white py-1 shadow-lg"
                >
                  <button class="flex w-full items-center gap-2 px-4 py-2 text-sm text-gray-700 hover:bg-gray-50" @click="handleImpersonate(tenant)">
                    <LogIn class="h-4 w-4" /> Impersonate
                  </button>
                  <button class="flex w-full items-center gap-2 px-4 py-2 text-sm text-gray-700 hover:bg-gray-50">
                    <Eye class="h-4 w-4" /> View Details
                  </button>
                  <hr class="my-1 border-gray-100" />
                  <button v-if="tenant.status === 'active' || tenant.status === 'trial'" class="flex w-full items-center gap-2 px-4 py-2 text-sm text-red-600 hover:bg-red-50" @click="handleSuspend(tenant)">
                    <Ban class="h-4 w-4" /> Suspend
                  </button>
                  <button v-if="tenant.status === 'suspended'" class="flex w-full items-center gap-2 px-4 py-2 text-sm text-green-600 hover:bg-green-50" @click="handleActivate(tenant)">
                    <CheckCircle class="h-4 w-4" /> Activate
                  </button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <!-- Pagination -->
      <div class="flex items-center justify-between border-t border-gray-200 bg-gray-50 px-6 py-3">
        <p class="text-sm text-gray-500">
          Showing {{ filteredTenants.length }} of {{ totalTenants }} tenants
        </p>
        <div class="flex gap-2">
          <button
            class="btn-secondary px-3 py-1.5 text-xs"
            :disabled="currentPage <= 1"
            @click="currentPage--; fetchTenants()"
          >Previous</button>
          <button
            class="btn-secondary px-3 py-1.5 text-xs"
            :disabled="currentPage >= totalPages"
            @click="currentPage++; fetchTenants()"
          >Next</button>
        </div>
      </div>
    </div>
  </div>
</template>
