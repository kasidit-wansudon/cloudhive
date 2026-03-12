<script setup lang="ts">
import { ref, computed } from 'vue'
import { ChevronUp, ChevronDown, ChevronsUpDown, ChevronLeft, ChevronRight, Inbox } from 'lucide-vue-next'

export interface ColumnDef {
  key: string
  label: string
  sortable?: boolean
}

const props = withDefaults(defineProps<{
  columns: ColumnDef[]
  data: Record<string, unknown>[]
  loading?: boolean
  emptyMessage?: string
  page?: number
  pageSize?: number
  total?: number
}>(), {
  loading: false,
  emptyMessage: 'No data available',
  page: 1,
  pageSize: 10,
  total: 0,
})

const emit = defineEmits<{
  sort: [key: string, direction: 'asc' | 'desc']
  'update:page': [page: number]
}>()

const sortKey = ref<string>('')
const sortDirection = ref<'asc' | 'desc'>('asc')

const totalPages = computed(() => Math.max(1, Math.ceil(props.total / props.pageSize)))
const startRow = computed(() => (props.page - 1) * props.pageSize + 1)
const endRow = computed(() => Math.min(props.page * props.pageSize, props.total))

function handleSort(column: ColumnDef) {
  if (!column.sortable) return
  if (sortKey.value === column.key) {
    sortDirection.value = sortDirection.value === 'asc' ? 'desc' : 'asc'
  } else {
    sortKey.value = column.key
    sortDirection.value = 'asc'
  }
  emit('sort', sortKey.value, sortDirection.value)
}

function prevPage() {
  if (props.page > 1) emit('update:page', props.page - 1)
}

function nextPage() {
  if (props.page < totalPages.value) emit('update:page', props.page + 1)
}
</script>

<template>
  <div class="overflow-hidden rounded-xl border border-gray-200 bg-white shadow-sm">
    <div class="overflow-x-auto">
      <table class="min-w-full divide-y divide-gray-200">
        <thead class="bg-gray-50">
          <tr>
            <th
              v-for="col in columns"
              :key="col.key"
              class="px-4 py-3 text-left text-xs font-semibold uppercase tracking-wider text-gray-500"
              :class="{ 'cursor-pointer select-none hover:bg-gray-100': col.sortable }"
              @click="handleSort(col)"
            >
              <div class="flex items-center gap-1.5">
                <span>{{ col.label }}</span>
                <template v-if="col.sortable">
                  <ChevronUp v-if="sortKey === col.key && sortDirection === 'asc'" class="h-3.5 w-3.5 text-brand-600" />
                  <ChevronDown v-else-if="sortKey === col.key && sortDirection === 'desc'" class="h-3.5 w-3.5 text-brand-600" />
                  <ChevronsUpDown v-else class="h-3.5 w-3.5 text-gray-300" />
                </template>
              </div>
            </th>
          </tr>
        </thead>
        <tbody class="divide-y divide-gray-100">
          <!-- Loading skeleton -->
          <template v-if="loading">
            <tr v-for="row in pageSize" :key="row">
              <td v-for="col in columns" :key="col.key" class="px-4 py-3">
                <div class="h-4 w-3/4 animate-pulse rounded bg-gray-200" />
              </td>
            </tr>
          </template>

          <!-- Empty state -->
          <tr v-else-if="data.length === 0">
            <td :colspan="columns.length" class="px-4 py-12 text-center">
              <Inbox class="mx-auto h-10 w-10 text-gray-300" />
              <p class="mt-2 text-sm text-gray-500">{{ emptyMessage }}</p>
            </td>
          </tr>

          <!-- Data rows -->
          <template v-else>
            <tr
              v-for="(row, index) in data"
              :key="index"
              class="transition-colors hover:bg-gray-50"
            >
              <td v-for="col in columns" :key="col.key" class="whitespace-nowrap px-4 py-3 text-sm text-gray-700">
                <slot :name="`cell-${col.key}`" :row="row" :value="row[col.key]">
                  {{ row[col.key] }}
                </slot>
              </td>
            </tr>
          </template>
        </tbody>
      </table>
    </div>

    <!-- Pagination Footer -->
    <div v-if="total > 0" class="flex items-center justify-between border-t border-gray-200 bg-white px-4 py-3">
      <p class="text-sm text-gray-500">
        Showing <span class="font-medium text-gray-700">{{ startRow }}</span> to
        <span class="font-medium text-gray-700">{{ endRow }}</span> of
        <span class="font-medium text-gray-700">{{ total }}</span> results
      </p>
      <div class="flex items-center gap-2">
        <button
          class="inline-flex items-center gap-1 rounded-lg border border-gray-300 bg-white px-3 py-1.5 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-50 disabled:cursor-not-allowed disabled:opacity-50"
          :disabled="page <= 1"
          @click="prevPage"
        >
          <ChevronLeft class="h-4 w-4" />
          Prev
        </button>
        <span class="text-sm text-gray-500">Page {{ page }} of {{ totalPages }}</span>
        <button
          class="inline-flex items-center gap-1 rounded-lg border border-gray-300 bg-white px-3 py-1.5 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-50 disabled:cursor-not-allowed disabled:opacity-50"
          :disabled="page >= totalPages"
          @click="nextPage"
        >
          Next
          <ChevronRight class="h-4 w-4" />
        </button>
      </div>
    </div>
  </div>
</template>
