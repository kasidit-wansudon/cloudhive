<script setup lang="ts">
import { Eye, EyeOff } from 'lucide-vue-next'

const shown = defineModel<boolean>({ required: true })
</script>

<template>
  <button
    type="button"
    class="absolute right-1.5 top-1/2 -translate-y-1/2 rounded p-1.5 text-gray-500 hover:text-gray-700 focus:outline-none focus:ring-2 focus:ring-brand-500"
    :aria-label="shown ? 'Hide password' : 'Show password'"
    @click="shown = !shown"
  >
    <EyeOff v-if="shown" class="h-4 w-4" />
    <Eye v-else class="h-4 w-4" />
  </button>
</template>
