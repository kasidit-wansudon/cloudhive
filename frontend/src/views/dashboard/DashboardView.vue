<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { useAuthStore } from '@/stores/auth'
import { useTenantStore } from '@/stores/tenant'
import StatCard from '@/components/StatCard.vue'
import type { ActivityItem, DashboardStats } from '@/types'
import {
  Users,
  DollarSign,
  Building2,
  TrendingUp,
  UserPlus,
  CreditCard,
  Settings,
  ArrowRight,
  Clock,
} from 'lucide-vue-next'

const authStore = useAuthStore()
const tenantStore = useTenantStore()

const loading = ref(true)
const stats = ref<DashboardStats>({
  totalUsers: 0,
  activeUsers: 0,
  totalTenants: 0,
  activeTenants: 0,
  mrr: 0,
  mrrGrowth: 0,
  totalRevenue: 0,
  churnRate: 0,
})

const recentActivity = ref<ActivityItem[]>([])

const quickActions = [
  { label: 'Invite Team Member', icon: UserPlus, route: '/settings', color: 'bg-blue-50 text-blue-600' },
  { label: 'Manage Billing', icon: CreditCard, route: '/billing', color: 'bg-green-50 text-green-600' },
  { label: 'Workspace Settings', icon: Settings, route: '/settings', color: 'bg-purple-50 text-purple-600' },
  { label: 'View Analytics', icon: TrendingUp, route: '/dashboard', color: 'bg-amber-50 text-amber-600' },
]

onMounted(async () => {
  try {
    await tenantStore.fetchTenants()
    // In a real app, these would come from an API call
    stats.value = {
      totalUsers: 1284,
      activeUsers: 943,
      totalTenants: 156,
      activeTenants: 142,
      mrr: 48750,
      mrrGrowth: 12.5,
      totalRevenue: 584200,
      churnRate: 2.3,
    }
    recentActivity.value = [
      { id: '1', type: 'member_invited', description: 'Invited sarah@example.com to the team', actor: 'John Doe', timestamp: '2026-03-12T10:30:00Z' },
      { id: '2', type: 'plan_upgraded', description: 'Upgraded from Starter to Professional plan', actor: 'System', timestamp: '2026-03-12T09:15:00Z' },
      { id: '3', type: 'invoice_paid', description: 'Invoice #INV-2024-0342 paid successfully', actor: 'Billing', timestamp: '2026-03-11T16:45:00Z' },
      { id: '4', type: 'user_joined', description: 'Mike Chen accepted the team invitation', actor: 'Mike Chen', timestamp: '2026-03-11T14:20:00Z' },
      { id: '5', type: 'settings_changed', description: 'Updated workspace notification preferences', actor: 'Jane Smith', timestamp: '2026-03-11T11:00:00Z' },
    ]
  } finally {
    loading.value = false
  }
})

function formatTime(timestamp: string): string {
  const date = new Date(timestamp)
  const now = new Date()
  const diffMs = now.getTime() - date.getTime()
  const diffHours = Math.floor(diffMs / (1000 * 60 * 60))
  if (diffHours < 1) return 'Just now'
  if (diffHours < 24) return `${diffHours}h ago`
  const diffDays = Math.floor(diffHours / 24)
  return `${diffDays}d ago`
}

function getActivityIcon(type: ActivityItem['type']) {
  switch (type) {
    case 'user_joined': return UserPlus
    case 'plan_upgraded': return TrendingUp
    case 'invoice_paid': return CreditCard
    case 'member_invited': return UserPlus
    case 'settings_changed': return Settings
    default: return Clock
  }
}

function getActivityColor(type: ActivityItem['type']): string {
  switch (type) {
    case 'user_joined': return 'bg-blue-100 text-blue-600'
    case 'plan_upgraded': return 'bg-purple-100 text-purple-600'
    case 'invoice_paid': return 'bg-green-100 text-green-600'
    case 'member_invited': return 'bg-indigo-100 text-indigo-600'
    case 'settings_changed': return 'bg-gray-100 text-gray-600'
    default: return 'bg-gray-100 text-gray-600'
  }
}
</script>

<template>
  <div>
    <!-- Welcome Header -->
    <div class="mb-8">
      <h1 class="text-2xl font-bold text-gray-900">
        Welcome back, {{ authStore.user?.name?.split(' ')[0] || 'there' }}
      </h1>
      <p class="mt-1 text-sm text-gray-500">
        Here's what's happening with {{ tenantStore.currentTenant?.name || 'your workspace' }} today.
      </p>
    </div>

    <!-- Loading State -->
    <div v-if="loading" class="grid gap-6 sm:grid-cols-2 lg:grid-cols-4">
      <div v-for="i in 4" :key="i" class="card animate-pulse">
        <div class="h-4 w-24 rounded bg-gray-200" />
        <div class="mt-3 h-8 w-16 rounded bg-gray-200" />
        <div class="mt-2 h-3 w-20 rounded bg-gray-200" />
      </div>
    </div>

    <!-- Stats Grid -->
    <div v-else class="grid gap-6 sm:grid-cols-2 lg:grid-cols-4">
      <StatCard
        label="Total Users"
        :value="stats.totalUsers.toLocaleString()"
        :trend="8.2"
        trend-label="vs last month"
      >
        <template #icon>
          <Users class="h-5 w-5" />
        </template>
      </StatCard>

      <StatCard
        label="Monthly Revenue"
        :value="`$${(stats.mrr / 100).toLocaleString()}`"
        :trend="stats.mrrGrowth"
        trend-label="vs last month"
      >
        <template #icon>
          <DollarSign class="h-5 w-5" />
        </template>
      </StatCard>

      <StatCard
        label="Active Tenants"
        :value="stats.activeTenants.toString()"
        :trend="5.1"
        trend-label="vs last month"
      >
        <template #icon>
          <Building2 class="h-5 w-5" />
        </template>
      </StatCard>

      <StatCard
        label="Churn Rate"
        :value="`${stats.churnRate}%`"
        :trend="-0.4"
        trend-label="vs last month"
      >
        <template #icon>
          <TrendingUp class="h-5 w-5" />
        </template>
      </StatCard>
    </div>

    <!-- Main Content Grid -->
    <div class="mt-8 grid gap-6 lg:grid-cols-3">
      <!-- Recent Activity -->
      <div class="card lg:col-span-2">
        <div class="mb-4 flex items-center justify-between">
          <h2 class="text-lg font-semibold text-gray-900">Recent Activity</h2>
          <button class="flex items-center gap-1 text-sm font-medium text-brand-600 hover:text-brand-700">
            View all <ArrowRight class="h-3.5 w-3.5" />
          </button>
        </div>
        <div class="space-y-4">
          <div
            v-for="activity in recentActivity"
            :key="activity.id"
            class="flex items-start gap-3 rounded-lg p-3 transition-colors hover:bg-gray-50"
          >
            <div class="flex h-9 w-9 flex-shrink-0 items-center justify-center rounded-full" :class="getActivityColor(activity.type)">
              <component :is="getActivityIcon(activity.type)" class="h-4 w-4" />
            </div>
            <div class="min-w-0 flex-1">
              <p class="text-sm text-gray-900">{{ activity.description }}</p>
              <p class="mt-0.5 text-xs text-gray-500">{{ activity.actor }} -- {{ formatTime(activity.timestamp) }}</p>
            </div>
          </div>
        </div>
      </div>

      <!-- Quick Actions -->
      <div class="card">
        <h2 class="mb-4 text-lg font-semibold text-gray-900">Quick Actions</h2>
        <div class="space-y-3">
          <RouterLink
            v-for="action in quickActions"
            :key="action.label"
            :to="action.route"
            class="flex items-center gap-3 rounded-lg border border-gray-100 p-3 transition-colors hover:border-gray-200 hover:bg-gray-50"
          >
            <div class="flex h-10 w-10 items-center justify-center rounded-lg" :class="action.color">
              <component :is="action.icon" class="h-5 w-5" />
            </div>
            <span class="text-sm font-medium text-gray-700">{{ action.label }}</span>
            <ArrowRight class="ml-auto h-4 w-4 text-gray-400" />
          </RouterLink>
        </div>

        <!-- Tenant Info -->
        <div v-if="tenantStore.currentTenant" class="mt-6 rounded-lg bg-brand-50 p-4">
          <p class="text-sm font-medium text-brand-900">Current Workspace</p>
          <p class="mt-1 text-lg font-semibold text-brand-700">{{ tenantStore.currentTenant.name }}</p>
          <div class="mt-2 flex items-center gap-2">
            <span class="inline-flex items-center rounded-full px-2 py-0.5 text-xs font-medium capitalize" :class="{
              'bg-green-100 text-green-700': tenantStore.currentTenant.status === 'active',
              'bg-yellow-100 text-yellow-700': tenantStore.currentTenant.status === 'trial',
              'bg-red-100 text-red-700': tenantStore.currentTenant.status === 'suspended',
            }">
              {{ tenantStore.currentTenant.status }}
            </span>
            <span class="text-xs text-brand-600">{{ tenantStore.currentTenant.plan }} plan</span>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
