<script setup lang="ts">
import { computed, ref } from 'vue'
import { useTenantStore } from '@/stores/tenant'
import { useNotification } from '@/composables/useNotification'
import { Ban } from 'lucide-vue-next'

const store = useTenantStore()
const { success, info } = useNotification()
const checking = ref(false)
const others = computed(() => store.tenants.filter((t) => t.status !== 'suspended'))

async function checkAgain() {
  checking.value = true
  const name = store.currentTenant?.name
  await store.fetchTenants()
  checking.value = false
  if (store.closed) info('Still suspended', `${name} cannot be opened yet.`)
  else success('Open again', `${name} is no longer suspended.`)
}
</script>

<template>
  <div class="card mx-auto max-w-xl text-center">
    <div class="mx-auto flex h-12 w-12 items-center justify-center rounded-full bg-red-50 text-red-600">
      <Ban class="h-6 w-6" />
    </div>
    <h1 class="mt-4 break-words text-xl font-bold text-gray-900">{{ store.currentTenant?.name }} is suspended</h1>
    <p class="mt-2 text-sm text-gray-600">
      A platform administrator has suspended this organization. Its members, data and billing are closed until the
      suspension is lifted. Nothing was deleted, and your own account keeps working.
    </p>
    <div class="mt-6 flex flex-wrap justify-center gap-3">
      <button class="btn-primary" :disabled="checking" @click="checkAgain">{{ checking ? 'Checking...' : 'Check again' }}</button>
      <button v-for="t in others" :key="t.id" class="btn-secondary" @click="store.switchTenant(t.id)">Open {{ t.name }}</button>
    </div>
  </div>
</template>
