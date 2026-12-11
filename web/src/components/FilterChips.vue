<script setup lang="ts">
import type { Filter } from '../api/types'
import { FILTER_FIELD_LABELS } from '../lib/metrics'

defineProps<{ filters: Filter[] }>()

const emit = defineEmits<{
  (e: 'remove', index: number): void
  (e: 'clear'): void
}>()
</script>

<template>
  <div v-if="filters.length" class="filter-bar">
    <span class="filter-label">筛选</span>
    <ul class="chip-list">
      <li v-for="(filter, index) in filters" :key="`${filter.field}:${filter.value}`" class="chip">
        <span class="chip-field">{{ FILTER_FIELD_LABELS[filter.field] }}</span>
        <span class="chip-value">{{ filter.value }}</span>
        <button
          class="chip-remove"
          type="button"
          :aria-label="`移除筛选 ${filter.value}`"
          @click="emit('remove', index)"
        >
          ×
        </button>
      </li>
    </ul>
    <button class="btn btn-ghost btn-sm" type="button" @click="emit('clear')">清除全部</button>
  </div>
</template>
