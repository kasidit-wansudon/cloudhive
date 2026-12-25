<script setup lang="ts">
import { RouterLink } from 'vue-router'
import { useAuthStore } from '@/stores/auth'

const authStore = useAuthStore()
</script>

<template>
  <div class="flex min-h-[60vh] flex-col items-center justify-center px-4 py-12 text-center">
    <p class="text-sm font-semibold text-brand-600">404</p>
    <h1 class="mt-2 text-2xl font-bold text-gray-900">This page does not exist</h1>
    <p class="mt-2 text-sm text-gray-600">The address may be mistyped, or the page has moved.</p>
    <RouterLink v-if="authStore.isAuthenticated" to="/dashboard" class="btn-primary mt-6">Go to the dashboard</RouterLink>
    <RouterLink v-else to="/" class="btn-primary mt-6">Go to the home page</RouterLink>
  </div>
</template>
