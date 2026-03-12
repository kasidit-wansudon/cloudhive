<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { Search, Bell, ChevronRight, User, Settings, LogOut } from 'lucide-vue-next'

const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()

const showDropdown = ref(false)
const searchQuery = ref('')
const notificationCount = ref(3)

const breadcrumbs = computed(() => {
  const parts = route.path.split('/').filter(Boolean)
  return parts.map((part, index) => ({
    label: part.charAt(0).toUpperCase() + part.slice(1).replace(/-/g, ' '),
    path: '/' + parts.slice(0, index + 1).join('/'),
    isLast: index === parts.length - 1,
  }))
})

function handleSignOut() {
  showDropdown.value = false
  authStore.logout()
  router.push('/login')
}

function closeDropdown(e: MouseEvent) {
  const target = e.target as HTMLElement
  if (!target.closest('[data-user-menu]')) {
    showDropdown.value = false
  }
}

onMounted(() => document.addEventListener('click', closeDropdown))
onUnmounted(() => document.removeEventListener('click', closeDropdown))
</script>

<template>
  <header class="flex h-16 items-center justify-between border-b border-gray-200 bg-white px-6">
    <!-- Breadcrumbs -->
    <nav class="flex items-center gap-1.5 text-sm">
      <template v-for="(crumb, i) in breadcrumbs" :key="crumb.path">
        <ChevronRight v-if="i > 0" class="h-3.5 w-3.5 text-gray-300" />
        <RouterLink
          v-if="!crumb.isLast"
          :to="crumb.path"
          class="text-gray-500 transition-colors hover:text-gray-700"
        >
          {{ crumb.label }}
        </RouterLink>
        <span v-else class="font-medium text-gray-900">{{ crumb.label }}</span>
      </template>
    </nav>

    <!-- Right Actions -->
    <div class="flex items-center gap-3">
      <!-- Search -->
      <div class="relative">
        <Search class="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400" />
        <input
          v-model="searchQuery"
          type="text"
          placeholder="Search..."
          class="w-56 rounded-lg border border-gray-200 bg-gray-50 py-2 pl-9 pr-10 text-sm text-gray-700 placeholder:text-gray-400 focus:border-brand-500 focus:bg-white focus:outline-none focus:ring-1 focus:ring-brand-500"
        />
        <kbd class="absolute right-3 top-1/2 -translate-y-1/2 rounded border border-gray-200 bg-gray-100 px-1.5 py-0.5 text-[10px] font-medium text-gray-400">/</kbd>
      </div>

      <!-- Notifications -->
      <button class="relative flex h-9 w-9 items-center justify-center rounded-lg text-gray-500 transition-colors hover:bg-gray-100 hover:text-gray-700">
        <Bell class="h-5 w-5" />
        <span
          v-if="notificationCount > 0"
          class="absolute -right-0.5 -top-0.5 flex h-4 w-4 items-center justify-center rounded-full bg-red-500 text-[10px] font-bold text-white"
        >
          {{ notificationCount }}
        </span>
      </button>

      <!-- User Dropdown -->
      <div class="relative" data-user-menu>
        <button
          class="flex items-center gap-2 rounded-lg p-1 transition-colors hover:bg-gray-50"
          @click.stop="showDropdown = !showDropdown"
        >
          <div v-if="authStore.user?.avatarUrl" class="h-8 w-8 overflow-hidden rounded-full">
            <img :src="authStore.user.avatarUrl" :alt="authStore.user.name" class="h-full w-full object-cover" />
          </div>
          <div v-else class="flex h-8 w-8 items-center justify-center rounded-full bg-brand-100 text-sm font-semibold text-brand-700">
            {{ authStore.userInitials }}
          </div>
        </button>

        <Transition
          enter-active-class="transition duration-100 ease-out"
          enter-from-class="scale-95 opacity-0"
          enter-to-class="scale-100 opacity-100"
          leave-active-class="transition duration-75 ease-in"
          leave-from-class="scale-100 opacity-100"
          leave-to-class="scale-95 opacity-0"
        >
          <div v-if="showDropdown" class="absolute right-0 z-50 mt-2 w-56 origin-top-right rounded-xl border border-gray-200 bg-white py-1 shadow-lg">
            <div class="border-b border-gray-100 px-4 py-3">
              <p class="text-sm font-medium text-gray-900">{{ authStore.user?.name }}</p>
              <p class="truncate text-xs text-gray-500">{{ authStore.user?.email }}</p>
            </div>
            <RouterLink to="/settings" class="flex items-center gap-2.5 px-4 py-2 text-sm text-gray-700 transition-colors hover:bg-gray-50" @click="showDropdown = false">
              <User class="h-4 w-4 text-gray-400" /> Profile
            </RouterLink>
            <RouterLink to="/settings" class="flex items-center gap-2.5 px-4 py-2 text-sm text-gray-700 transition-colors hover:bg-gray-50" @click="showDropdown = false">
              <Settings class="h-4 w-4 text-gray-400" /> Settings
            </RouterLink>
            <div class="border-t border-gray-100">
              <button class="flex w-full items-center gap-2.5 px-4 py-2 text-sm text-red-600 transition-colors hover:bg-red-50" @click="handleSignOut">
                <LogOut class="h-4 w-4" /> Sign out
              </button>
            </div>
          </div>
        </Transition>
      </div>
    </div>
  </header>
</template>
