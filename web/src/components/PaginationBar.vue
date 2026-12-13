<script setup lang="ts">
import { computed } from 'vue'
import { t } from '../i18n'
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

const infoText = computed(() => {
  const totalText = t('components.pagination.total', { total: props.total })
  if (props.total === 0) return totalText
  const rangeText = t('components.pagination.range', { from: from.value, to: to.value })
  return `${totalText} · ${rangeText}`
})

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
    <p class="pagination-info">{{ infoText }}</p>
    <div class="pagination-controls">
      <span class="page-size">
        {{ t('components.pagination.pageSize') }}
        <SelectMenu
          size="sm"
          :model-value="pageSize"
          :options="pageSizeOptions"
          :menu-width="72"
          :aria-label="t('components.pagination.pageSizeAria')"
          @update:model-value="onSizeChange"
        />
      </span>
      <button
        class="btn btn-sm"
        type="button"
        :disabled="page <= 1"
        @click="emit('update:page', page - 1)"
      >
        {{ t('components.pagination.prev') }}
      </button>
      <span class="page-indicator num">{{
        t('components.pagination.pageOf', { page, pageCount })
      }}</span>
      <button
        class="btn btn-sm"
        type="button"
        :disabled="page >= pageCount"
        @click="emit('update:page', page + 1)"
      >
        {{ t('components.pagination.next') }}
      </button>
    </div>
  </div>
</template>
