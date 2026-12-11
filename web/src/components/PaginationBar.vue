<script setup lang="ts">
import { computed } from 'vue'
import SelectMenu from './SelectMenu.vue'

const props = withDefaults(
  defineProps<{
    page: number
    pageSize: number
    total: number
    pageSizes?: number[]
  }>(),
  { pageSizes: () => [25, 50, 100] },
)

const emit = defineEmits<{
  (e: 'update:page', value: number): void
  (e: 'update:pageSize', value: number): void
}>()

const pageCount = computed(() => Math.max(1, Math.ceil(props.total / Math.max(1, props.pageSize))))
const from = computed(() =>
  props.total === 0 ? 0 : Math.min(props.total, (props.page - 1) * props.pageSize + 1),
)
const to = computed(() => Math.min(props.total, props.page * props.pageSize))

const pageSizeOptions = computed(() =>
  props.pageSizes.map((size) => ({ value: size, label: String(size) })),
)

function onSizeChange(value: number): void {
  if (!Number.isFinite(value) || value <= 0) return
  emit('update:pageSize', value)
}
</script>

<template>
  <div class="pagination">
    <p class="pagination-info">
      共 {{ total }} 条<template v-if="total > 0"> · 第 {{ from }}–{{ to }} 条</template>
    </p>
    <div class="pagination-controls">
      <span class="page-size">
        每页
        <SelectMenu
          size="sm"
          :model-value="pageSize"
          :options="pageSizeOptions"
          :menu-width="72"
          aria-label="每页条数"
          @update:model-value="onSizeChange"
        />
      </span>
      <button
        class="btn btn-sm"
        type="button"
        :disabled="page <= 1"
        @click="emit('update:page', page - 1)"
      >
        上一页
      </button>
      <span class="page-indicator num">{{ page }} / {{ pageCount }}</span>
      <button
        class="btn btn-sm"
        type="button"
        :disabled="page >= pageCount"
        @click="emit('update:page', page + 1)"
      >
        下一页
      </button>
    </div>
  </div>
</template>
