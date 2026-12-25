<script setup lang="ts">
import { computed } from 'vue'
import { RouterLink, useRoute } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { useTenant } from '@/composables/useTenant'
import { useAuth } from '@/composables/useAuth'
import {
  LayoutDashboard,
  CreditCard,
  Settings,
  Shield,
  Users,
  ScrollText,
  Building2,
  LogOut,
  ChevronDown,
} from 'lucide-vue-next'

const route = useRoute()
const authStore = useAuthStore()
const { currentTenant, tenants, switchTenant } = useTenant()
const { logout } = useAuth()

interface NavItem {
  label: string
  to: string
  icon: typeof LayoutDashboard
}

const mainNav: NavItem[] = [
  { label: 'Dashboard', to: '/dashboard', icon: LayoutDashboard },
  { label: 'Billing', to: '/billing', icon: CreditCard },
  { label: 'Settings', to: '/settings', icon: Settings },
]

const adminNav: NavItem[] = [
  { label: 'Admin Overview', to: '/admin', icon: Shield },
  { label: 'Tenants', to: '/admin/tenants', icon: Building2 },
  { label: 'Users', to: '/admin/users', icon: Users },
  { label: 'Audit Log', to: '/admin/audit', icon: ScrollText },
]

const showAdmin = computed(() => authStore.isAdmin)

function isActive(to: string): boolean {
  return route.path === to
}

function handleTenantSwitch(event: Event) {
  const target = event.target as HTMLSelectElement
  switchTenant(target.value)
}
</script>

<template>
  <aside class="fixed inset-y-0 left-0 z-40 flex w-64 flex-shrink-0 flex-col border-r border-gray-200 bg-white transition-[transform,visibility] lg:static lg:translate-x-0">
    <!-- Logo -->
    <div class="flex h-16 items-center gap-2.5 border-b border-gray-200 px-5">
      <div class="flex h-8 w-8 items-center justify-center rounded-lg bg-brand-600 text-white">
        <span class="text-sm font-bold">C</span>
      </div>
      <span class="text-lg font-bold text-gray-900">CloudHive</span>
    </div>

    <!-- Navigation -->
    <nav class="flex-1 overflow-y-auto px-3 py-4">
      <ul class="space-y-1">
        <li v-for="item in mainNav" :key="item.to">
          <RouterLink
            :to="item.to"
            class="flex items-center gap-3 rounded-lg px-3 py-2 text-sm font-medium transition-colors"
            :class="isActive(item.to)
              ? 'bg-brand-50 text-brand-700'
              : 'text-gray-600 hover:bg-gray-50 hover:text-gray-900'"
          >
            <component :is="item.icon" class="h-5 w-5 flex-shrink-0" />
            {{ item.label }}
          </RouterLink>
        </li>
      </ul>

      <!-- Admin Section -->
      <div v-if="showAdmin" class="mt-6">
        <p class="mb-2 px-3 text-xs font-semibold uppercase tracking-wider text-gray-500">
          Administration
        </p>
        <ul class="space-y-1">
          <li v-for="item in adminNav" :key="item.to">
            <RouterLink
              :to="item.to"
              class="flex items-center gap-3 rounded-lg px-3 py-2 text-sm font-medium transition-colors"
              :class="isActive(item.to)
                ? 'bg-brand-50 text-brand-700'
                : 'text-gray-600 hover:bg-gray-50 hover:text-gray-900'"
            >
              <component :is="item.icon" class="h-5 w-5 flex-shrink-0" />
              {{ item.label }}
            </RouterLink>
          </li>
        </ul>
      </div>
    </nav>

    <!-- Tenant Switcher -->
    <div v-if="tenants.length > 1" class="border-t border-gray-200 px-3 py-3">
      <label for="workspace" class="mb-1 block text-xs font-medium text-gray-500">Workspace</label>
      <div class="relative">
        <select
          id="workspace"
          :value="currentTenant?.id"
          class="w-full appearance-none rounded-lg border border-gray-200 bg-gray-50 py-2 pl-3 pr-8 text-sm font-medium text-gray-700 focus:border-brand-500 focus:outline-none focus:ring-1 focus:ring-brand-500"
          @change="handleTenantSwitch"
        >
          <option v-for="t in tenants" :key="t.id" :value="t.id">{{ t.name }}</option>
        </select>
        <ChevronDown class="pointer-events-none absolute right-2 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400" />
      </div>
    </div>

    <!-- User Info -->
    <div class="border-t border-gray-200 px-3 py-3">
      <div class="flex items-center gap-3">
        <div v-if="authStore.user?.avatarUrl" class="h-9 w-9 flex-shrink-0 overflow-hidden rounded-full">
          <img :src="authStore.user.avatarUrl" :alt="authStore.user.name" class="h-full w-full object-cover" />
        </div>
        <div v-else class="flex h-9 w-9 flex-shrink-0 items-center justify-center rounded-full bg-brand-100 text-sm font-semibold text-brand-700">
          {{ authStore.userInitials }}
        </div>
        <div class="min-w-0 flex-1">
          <p class="truncate text-sm font-medium text-gray-900">{{ authStore.user?.name }}</p>
          <p class="truncate text-xs text-gray-500">{{ authStore.user?.email }}</p>
        </div>
        <button
          class="flex h-8 w-8 flex-shrink-0 items-center justify-center rounded-lg text-gray-400 transition-colors hover:bg-gray-100 hover:text-gray-600"
          title="Sign out"
          aria-label="Sign out"
          @click="logout"
        >
          <LogOut class="h-4 w-4" />
        </button>
      </div>
    </div>
  </aside>
</template>
