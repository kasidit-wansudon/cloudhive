<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { RouterLink, useRoute } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { useAuth } from '@/composables/useAuth'
import { ChevronRight, Menu, User, Settings, LogOut } from 'lucide-vue-next'

const emit = defineEmits<{ menu: [] }>()

const route = useRoute()
const { logout } = useAuth()
const authStore = useAuthStore()

const showDropdown = ref(false)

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
  void logout()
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
  <header class="flex h-16 items-center justify-between border-b border-gray-200 bg-white px-4 sm:px-6">
    <!-- Breadcrumbs -->
    <nav class="flex items-center gap-1.5 text-sm">
      <button class="-ml-1 mr-1 flex h-9 w-9 items-center justify-center rounded-lg text-gray-500 hover:bg-gray-100 lg:hidden" aria-label="Open menu" @click="emit('menu')">
        <Menu class="h-5 w-5" />
      </button>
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
      <!-- User Dropdown -->
      <div class="relative" data-user-menu>
        <button
          class="flex items-center gap-2 rounded-lg p-1 transition-colors hover:bg-gray-50"
          :aria-label="`${authStore.userInitials} Account menu`"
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
