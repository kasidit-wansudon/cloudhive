<script setup lang="ts">
import { ref, onMounted, computed } from 'vue'
import { RouterLink } from 'vue-router'
import StatCard from '@/components/StatCard.vue'
import type { Tenant } from '@/types'
import { adminApi, type PlatformStats } from '@/api/admin'
import {
  Users,
  Building2,
  DollarSign,
  TrendingDown,
  ArrowRight,
  Search,
  Activity,
  Server,
  Database,
  Shield,
  CheckCircle,
  AlertCircle,
  XCircle,
} from 'lucide-vue-next'

const loading = ref(true)
const searchQuery = ref('')

const stats = ref<PlatformStats | null>(null)
const loadError = ref('')

const recentTenants = ref<Tenant[]>([])

const healthIcons: Record<string, typeof Server> = {
  'API Server': Server,
  PostgreSQL: Database,
  Redis: Shield,
  NATS: Activity,
}

const healthIndicators = computed(() =>
  (stats.value?.health ?? []).map((h) => ({
    name: h.name,
    status: h.status,
    latency: h.status === 'down' ? (h.error || 'unreachable') : `${h.latencyMs}ms`,
    icon: healthIcons[h.name] ?? Activity,
  })),
)

const filteredTenants = computed(() => {
  if (!searchQuery.value) return recentTenants.value
  const q = searchQuery.value.toLowerCase()
  return recentTenants.value.filter(
    (t) => t.name.toLowerCase().includes(q) || t.slug.toLowerCase().includes(q),
  )
})

function statusIcon(status: string) {
  switch (status) {
    case 'healthy': return CheckCircle
    case 'degraded': return AlertCircle
    case 'down': return XCircle
    default: return Activity
  }
}

function statusColor(status: string): string {
  switch (status) {
    case 'healthy': return 'text-green-700'
    case 'degraded': return 'text-yellow-700'
    case 'down': return 'text-red-600'
    default: return 'text-gray-500'
  }
}

function tenantStatusBadge(status: string): string {
  switch (status) {
    case 'active': return 'bg-green-100 text-green-700'
    case 'trial': return 'bg-blue-100 text-blue-700'
    case 'suspended': return 'bg-red-100 text-red-700'
    case 'cancelled': return 'bg-gray-100 text-gray-600'
    default: return 'bg-gray-100 text-gray-600'
  }
}

function formatDate(date: string): string {
  return new Date(date).toLocaleDateString('en-US', { month: 'short', day: 'numeric', year: 'numeric' })
}

onMounted(async () => {
  try {
    stats.value = await adminApi.stats()
    recentTenants.value = stats.value.recentTenants
  } catch (err: unknown) {
    loadError.value = (err as { message?: string }).message || 'Could not load platform stats'
  } finally {
    loading.value = false
  }
})
</script>

<template>
  <div>
    <div class="mb-8">
      <h1 class="text-2xl font-bold text-gray-900">Admin Dashboard</h1>
      <p class="mt-1 text-sm text-gray-500">Platform overview and system health monitoring.</p>
    </div>

    <div v-if="loadError" class="card mb-6 text-sm text-red-600">{{ loadError }}</div>

    <!-- System Stats -->
    <div v-if="stats" class="grid gap-6 sm:grid-cols-2 lg:grid-cols-4">
      <StatCard label="Total Users" :value="stats.totalUsers.toLocaleString()" :trend="stats.userGrowth" :trend-label="`${stats.activeUsers.toLocaleString()} active in 30 days`">
        <template #icon><Users class="h-5 w-5" /></template>
      </StatCard>
      <StatCard label="Active Tenants" :value="stats.activeTenants.toLocaleString()" :trend="stats.tenantGrowth" :trend-label="`of ${stats.totalTenants.toLocaleString()} total`">
        <template #icon><Building2 class="h-5 w-5" /></template>
      </StatCard>
      <StatCard label="MRR" :value="`$${(stats.mrr / 100).toLocaleString()}`" :trend="stats.mrrGrowth" trend-label="vs 30 days ago">
        <template #icon><DollarSign class="h-5 w-5" /></template>
      </StatCard>
      <StatCard label="Churn Rate" :value="`${stats.churnRate}%`" trend-label="paying tenants lost, 30 days">
        <template #icon><TrendingDown class="h-5 w-5" /></template>
      </StatCard>
    </div>

    <!-- Health + Tenant Grid -->
    <div class="mt-8 grid gap-6 lg:grid-cols-3">
      <!-- Health Indicators -->
      <div class="card">
        <h2 class="mb-4 text-lg font-semibold text-gray-900">System Health</h2>
        <div class="space-y-3">
          <div v-for="indicator in healthIndicators" :key="indicator.name" class="flex items-center justify-between rounded-lg border border-gray-100 p-3">
            <div class="flex items-center gap-3">
              <component :is="indicator.icon" class="h-5 w-5 text-gray-400" />
              <div>
                <p class="text-sm font-medium text-gray-900">{{ indicator.name }}</p>
                <p class="text-xs text-gray-500">{{ indicator.latency }}</p>
              </div>
            </div>
            <div class="flex items-center gap-1.5">
              <component :is="statusIcon(indicator.status)" class="h-4 w-4" :class="statusColor(indicator.status)" />
              <span class="text-xs font-medium capitalize" :class="statusColor(indicator.status)">{{ indicator.status }}</span>
            </div>
          </div>
        </div>

        <!-- Quick Admin Links -->
        <div class="mt-6 space-y-2">
          <RouterLink to="/admin/tenants" class="flex items-center justify-between rounded-lg border border-gray-100 p-3 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-50">
            Manage Tenants <ArrowRight class="h-4 w-4 text-gray-400" />
          </RouterLink>
          <RouterLink to="/admin/users" class="flex items-center justify-between rounded-lg border border-gray-100 p-3 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-50">
            Manage Users <ArrowRight class="h-4 w-4 text-gray-400" />
          </RouterLink>
          <RouterLink to="/admin/audit" class="flex items-center justify-between rounded-lg border border-gray-100 p-3 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-50">
            Audit Logs <ArrowRight class="h-4 w-4 text-gray-400" />
          </RouterLink>
        </div>
      </div>

      <!-- Tenants Table -->
      <div class="card lg:col-span-2">
        <div class="mb-4 flex items-center justify-between">
          <h2 class="text-lg font-semibold text-gray-900">Recent Tenants</h2>
          <RouterLink to="/admin/tenants" class="flex items-center gap-1 text-sm font-medium text-brand-600 hover:text-brand-700">
            View all <ArrowRight class="h-3.5 w-3.5" />
          </RouterLink>
        </div>

        <div class="relative mb-4">
          <Search class="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400" />
          <input v-model="searchQuery" type="text" placeholder="Search tenants..." aria-label="Search tenants" class="input-field pl-10" />
        </div>

        <div class="overflow-x-auto" tabindex="0" role="region" aria-label="Recent tenants">
          <table class="w-full text-left text-sm">
            <thead>
              <tr class="border-b border-gray-200">
                <th class="pb-3 font-medium text-gray-500">Tenant</th>
                <th class="pb-3 font-medium text-gray-500">Plan</th>
                <th class="pb-3 font-medium text-gray-500">Status</th>
                <th class="pb-3 font-medium text-gray-500">Users</th>
                <th class="pb-3 font-medium text-gray-500">Created</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-gray-100">
              <tr v-for="tenant in filteredTenants" :key="tenant.id" class="hover:bg-gray-50">
                <td class="py-3">
                  <div>
                    <p class="font-medium text-gray-900">{{ tenant.name }}</p>
                    <p class="text-xs text-gray-500">{{ tenant.slug }}</p>
                  </div>
                </td>
                <td class="py-3">
                  <span class="rounded-full bg-brand-50 px-2 py-0.5 text-xs font-medium capitalize text-brand-700">{{ tenant.plan }}</span>
                </td>
                <td class="py-3">
                  <span class="inline-flex rounded-full px-2 py-0.5 text-xs font-medium capitalize" :class="tenantStatusBadge(tenant.status)">{{ tenant.status }}</span>
                </td>
                <td class="py-3 text-gray-600">{{ tenant.userCount }}</td>
                <td class="py-3 text-gray-500">{{ formatDate(tenant.createdAt) }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </div>
  </div>
</template>
