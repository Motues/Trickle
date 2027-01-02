<script setup lang="ts">
import { computed } from 'vue'
import type { Filter } from '../api/types'
import { t } from '../i18n'
import { countryFilterLabel } from '../lib/countries'
import { filterFieldLabel } from '../lib/metrics'

const props = withDefaults(
  defineProps<{
    filters: Filter[]
    segmentName?: string
  }>(),
  { segmentName: '' },
)

const hasActive = computed(() => props.filters.length > 0 || props.segmentName !== '')

const emit = defineEmits<{
  (e: 'remove', index: number): void
  (e: 'clear'): void
}>()

/** Country values arrive as ISO codes; show the same label as the map. */
function valueLabel(filter: Filter): string {
  return filter.field === 'country' ? countryFilterLabel(filter.value) : filter.value
}

function opLabel(filter: Filter): string {
  return t(`components.filters.op.${filter.op}`)
}
</script>

<template>
  <div v-if="hasActive" class="filter-bar">
    <span class="filter-label">{{ t('components.filters.activeLabel') }}</span>
    <ul class="chip-list">
      <li v-if="segmentName" class="chip chip-segment">
        <span class="chip-field">{{ t('segments.chipLabel') }}</span>
        <span class="chip-value">{{ segmentName }}</span>
      </li>
      <li
        v-for="(filter, index) in filters"
        :key="`${filter.field}:${filter.op}:${filter.value}:${index}`"
        class="chip"
      >
        <span class="chip-field">{{ filterFieldLabel(filter.field) }}</span>
        <span class="chip-op">{{ opLabel(filter) }}</span>
        <span class="chip-value">{{ valueLabel(filter) }}</span>
        <button
          class="chip-remove"
          type="button"
          :aria-label="t('components.filters.remove', { value: valueLabel(filter) })"
          @click="emit('remove', index)"
        >
          ×
        </button>
      </li>
    </ul>
    <button class="btn btn-ghost btn-sm" type="button" @click="emit('clear')">
      {{ t('common.clearAll') }}
    </button>
  </div>
</template>
