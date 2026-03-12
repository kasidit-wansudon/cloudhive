<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import AppSidebar from '@/components/AppSidebar.vue'
import AppHeader from '@/components/AppHeader.vue'

const route = useRoute()
const authStore = useAuthStore()

const isPublicRoute = computed(() => {
  const publicRoutes = ['/', '/login', '/register']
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
      <AppSidebar />
      <div class="flex flex-1 flex-col overflow-hidden">
        <AppHeader />
        <main class="flex-1 overflow-y-auto bg-gray-50 p-6">
          <RouterView />
        </main>
      </div>
    </div>

    <!-- Public layout (no sidebar) -->
    <div v-else>
      <RouterView />
    </div>
  </div>
</template>
