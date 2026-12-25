<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import AppSidebar from '@/components/AppSidebar.vue'
import AppHeader from '@/components/AppHeader.vue'
import SuspendedNotice from '@/components/SuspendedNotice.vue'
import ToastList from '@/components/ToastList.vue'
import TryAgain from '@/components/TryAgain.vue'
import { TOKEN_KEY, onSessionEnded, storedUser } from '@/api/client'
import { useNotification } from '@/composables/useNotification'
import { pageFailed } from '@/router'
import { useTenantStore } from '@/stores/tenant'

const route = useRoute()
const router = useRouter()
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

onSessionEnded(() => {
  if (!authStore.user) return // the check at the start: public pages need no session, the router sees to the others
  authStore.endSession()
  useNotification().info('Please sign in again', 'Your session has ended.')
  if (route.meta.requiresAuth) void router.push({ name: 'login', query: { redirect: route.fullPath } })
})

// Another tab signed out or signed in with another account: show what is true now.
function onStorage(e: StorageEvent) {
  if (e.key !== null && e.key !== TOKEN_KEY) return
  if (authStore.user && storedUser() !== authStore.user.id) window.location.reload()
}
onMounted(() => window.addEventListener('storage', onStorage))
onUnmounted(() => window.removeEventListener('storage', onStorage))

const retrying = ref(false)

async function askAgain() {
  retrying.value = true
  await router.replace({ path: route.path, query: route.query, hash: route.hash, force: true })
  retrying.value = false
}

const reload = () => window.location.reload()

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
    <div v-if="pageFailed" class="p-4 pt-24">
      <TryAgain title="Could not load this page" message="Please check your connection and try again." @retry="reload" />
    </div>

    <div v-else-if="authStore.unreachable && route.meta.requiresAuth" class="p-4 pt-24">
      <TryAgain
        title="Could not reach the server"
        message="You are still signed in. Please check your connection and try again."
        :busy="retrying"
        @retry="askAgain"
      />
    </div>

    <!-- Dashboard layout with sidebar -->
    <div v-else-if="showDashboardLayout" class="flex h-screen overflow-hidden">
      <div v-if="menuOpen" class="fixed inset-0 z-30 bg-black/50 lg:hidden" @click="menuOpen = false" />
      <!-- Closed, the menu is off the screen on a phone: invisible keeps the keyboard out of it too. -->
      <AppSidebar :class="menuOpen ? 'translate-x-0' : 'invisible -translate-x-full lg:visible'" />
      <div class="flex min-w-0 flex-1 flex-col overflow-hidden">
        <AppHeader @menu="menuOpen = true" />
        <main class="flex-1 overflow-y-auto bg-gray-50 p-4 sm:p-6">
          <template v-if="tenantStore.loaded">
            <SuspendedNotice v-if="tenantStore.closed && !route.meta.account" />
            <TryAgain
              v-else-if="tenantStore.failed && !route.meta.account"
              title="Could not load your organizations"
              :message="tenantStore.failed"
              :busy="tenantStore.loading"
              @retry="tenantStore.fetchTenants()"
            />
            <!-- A new key reloads the page's data for the chosen organization. -->
            <RouterView v-else :key="tenantStore.currentTenantId ?? ''" />
          </template>
        </main>
      </div>
    </div>

    <!-- Public layout (no sidebar). A page that needs a session is about to be left when there is none. -->
    <div v-else-if="authStore.isAuthenticated || !route.meta.requiresAuth">
      <RouterView />
    </div>

    <ToastList />
  </div>
</template>
