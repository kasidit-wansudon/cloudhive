<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import AppSidebar from '@/components/AppSidebar.vue'
import AppHeader from '@/components/AppHeader.vue'
import SuspendedNotice from '@/components/SuspendedNotice.vue'
import ToastList from '@/components/ToastList.vue'
import { useTenantStore } from '@/stores/tenant'

const route = useRoute()
const authStore = useAuthStore()
const tenantStore = useTenantStore()
const menuOpen = ref(false) // sidebar on small screens

watch(() => route.path, () => (menuOpen.value = false))

watch(
  () => authStore.user?.id,
  (id, before) => {
    if (before) tenantStore.reset()
    if (id) void tenantStore.fetchTenants()
  },
  { immediate: true },
)

const isPublicRoute = computed(() => {
  const publicRoutes = ['/', '/login', '/register', '/invite']
  return publicRoutes.includes(route.path)
})

const showDashboardLayout = computed(() => {
  return authStore.isAuthenticated && !isPublicRoute.value
})
</script>

<template>
  <div class="min-h-screen">
    <!-- Dashboard layout with sidebar -->
    <div v-if="showDashboardLayout" class="flex h-screen overflow-hidden">
      <div v-if="menuOpen" class="fixed inset-0 z-30 bg-black/50 lg:hidden" @click="menuOpen = false" />
      <AppSidebar :class="menuOpen ? 'translate-x-0' : '-translate-x-full'" />
      <div class="flex min-w-0 flex-1 flex-col overflow-hidden">
        <AppHeader @menu="menuOpen = true" />
        <main class="flex-1 overflow-y-auto bg-gray-50 p-4 sm:p-6">
          <template v-if="tenantStore.loaded">
            <SuspendedNotice v-if="tenantStore.closed && !route.meta.account" />
            <!-- A new key reloads the page's data for the chosen organization. -->
            <RouterView v-else :key="tenantStore.currentTenantId ?? ''" />
          </template>
        </main>
      </div>
    </div>

    <!-- Public layout (no sidebar) -->
    <div v-else>
      <RouterView />
    </div>

    <ToastList />
  </div>
</template>
