<script setup lang="ts">
import { useNotification, type Notification } from '@/composables/useNotification'
import { AlertCircle, CheckCircle, Info, X } from 'lucide-vue-next'

const { notifications, dismiss } = useNotification()

const icons = { success: CheckCircle, error: AlertCircle, info: Info, warning: AlertCircle }
const colors: Record<Notification['type'], string> = {
  success: 'text-green-500',
  error: 'text-red-500',
  info: 'text-brand-500',
  warning: 'text-amber-500',
}
</script>

<template>
  <div class="pointer-events-none fixed inset-x-4 bottom-4 z-[60] flex flex-col items-end gap-2 sm:left-auto sm:w-96" role="status" aria-live="polite">
    <div
      v-for="n in notifications"
      :key="n.id"
      class="pointer-events-auto flex w-full items-start gap-3 rounded-xl border border-gray-200 bg-white p-4 shadow-lg"
    >
      <component :is="icons[n.type]" class="mt-0.5 h-5 w-5 flex-shrink-0" :class="colors[n.type]" />
      <div class="min-w-0 flex-1">
        <p class="text-sm font-medium text-gray-900">{{ n.title }}</p>
        <p v-if="n.message" class="mt-0.5 break-words text-sm text-gray-500">{{ n.message }}</p>
      </div>
      <button class="text-gray-400 hover:text-gray-600" aria-label="Close message" @click="dismiss(n.id)">
        <X class="h-4 w-4" />
      </button>
    </div>
  </div>
</template>
