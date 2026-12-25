<script setup lang="ts">
import { WifiOff } from 'lucide-vue-next'

defineProps<{ title: string; message?: string; busy?: boolean }>()
defineEmits<{ retry: [] }>()
</script>

<template>
  <div class="card mx-auto max-w-xl text-center" role="alert">
    <div class="mx-auto flex h-12 w-12 items-center justify-center rounded-full bg-red-50 text-red-600">
      <WifiOff class="h-6 w-6" />
    </div>
    <h1 class="mt-4 text-xl font-bold text-gray-900">{{ title }}</h1>
    <p v-if="message" class="mt-2 text-sm text-gray-600">{{ message }}</p>
    <button class="btn-primary mt-6" :disabled="busy" @click="$emit('retry')">{{ busy ? 'Trying...' : 'Try again' }}</button>
  </div>
</template>
