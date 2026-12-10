<script setup lang="ts">
import { computed } from 'vue'
import { TrendingUp, TrendingDown } from 'lucide-vue-next'

const props = defineProps<{
  label: string
  value: string
  trend?: number | null // null/undefined: no trend arrow (e.g. no data to compare)
  trendLabel?: string
}>()

const trendIsPositive = computed(() => (props.trend ?? 0) >= 0)
const formattedTrend = computed(() => {
  if (props.trend == null) return ''
  const abs = Math.abs(props.trend)
  return `${abs.toFixed(1)}%`
})
</script>

<template>
  <div class="card flex flex-col gap-3">
    <div class="flex items-center justify-between">
      <span class="text-sm font-medium text-gray-500">{{ label }}</span>
      <div class="flex h-9 w-9 items-center justify-center rounded-lg bg-brand-50 text-brand-600">
        <slot name="icon" />
      </div>
    </div>
    <div>
      <p class="text-2xl font-bold text-gray-900">{{ value }}</p>
      <div v-if="trend != null || trendLabel" class="mt-1 flex items-center gap-1">
        <span
          v-if="trend != null"
          class="inline-flex items-center gap-0.5 text-xs font-medium"
          :class="trendIsPositive ? 'text-green-600' : 'text-red-600'"
        >
          <TrendingUp v-if="trendIsPositive" class="h-3.5 w-3.5" />
          <TrendingDown v-else class="h-3.5 w-3.5" />
          {{ formattedTrend }}
        </span>
        <span v-if="trendLabel" class="text-xs text-gray-400">{{ trendLabel }}</span>
      </div>
    </div>
  </div>
</template>
