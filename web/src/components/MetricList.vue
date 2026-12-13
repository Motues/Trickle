<script setup lang="ts">
import { computed } from 'vue'
import type { MetricValue } from '../api/types'
import { t } from '../i18n'
import { formatNumber } from '../lib/format'
import { isFilterableValue } from '../lib/metrics'

const props = withDefaults(
  defineProps<{
    title: string
    values: MetricValue[]
    loading?: boolean
    error?: string | null
    /** When false, rows are not clickable (e.g. the realtime page). */
    filterable?: boolean
    /** Optional human-readable rendering of a raw metric value (e.g. country codes). */
    valueLabel?: (value: string) => string
  }>(),
  { loading: false, error: null, filterable: true, valueLabel: undefined },
)

const emit = defineEmits<{
  (e: 'select', value: string): void
  (e: 'retry'): void
}>()

const totalVisitors = computed(() => props.values.reduce((sum, item) => sum + item.visitors, 0))
const totalCount = computed(() => props.values.reduce((sum, item) => sum + item.count, 0))

/** Visitors are the primary number, matching Umami's ranking tables. */
function metricValue(item: MetricValue): number {
  return totalVisitors.value > 0 ? item.visitors : item.count
}

const total = computed(() => (totalVisitors.value > 0 ? totalVisitors.value : totalCount.value))

function percentValue(item: MetricValue): number {
  if (total.value <= 0) return 0
  return Math.round((metricValue(item) / total.value) * 100)
}

function barWidth(item: MetricValue): string {
  return `${Math.max(1, percentValue(item))}%`
}

function canSelect(value: string): boolean {
  return props.filterable && isFilterableValue(value)
}

function displayValue(value: string): string {
  return props.valueLabel ? props.valueLabel(value) : value
}

function select(value: string): void {
  if (canSelect(value)) emit('select', value)
}

/** Row tooltip: the exact numbers behind the bar, or why the row is static. */
function rowTitle(item: MetricValue): string {
  const params = { value: displayValue(item.value), count: item.count, visitors: item.visitors }
  return canSelect(item.value)
    ? t('components.metric.filterBy', params)
    : t('components.metric.valueMeta', params)
}
</script>

<template>
  <section class="metric-card">
    <header class="metric-header">
      <h2 class="metric-title">{{ title }}</h2>
      <span class="metric-unit">{{ t('components.metric.visitors') }}</span>
    </header>

    <div v-if="loading" class="metric-body">
      <div v-for="index in 5" :key="index" class="metric-skeleton-row">
        <span class="skeleton metric-skeleton-value" />
        <span class="skeleton metric-skeleton-count" />
        <span class="skeleton metric-skeleton-count" />
      </div>
    </div>

    <div v-else-if="error" class="metric-body metric-error">
      <p class="small">{{ error }}</p>
      <button class="btn btn-sm" type="button" @click="emit('retry')">
        {{ t('common.retry') }}
      </button>
    </div>

    <div v-else-if="values.length === 0" class="metric-body metric-empty">
      <p class="small">{{ t('common.noData') }}</p>
    </div>

    <ul v-else class="metric-body metric-list">
      <li v-for="item in values" :key="item.value">
        <button
          class="metric-row"
          type="button"
          :class="{ 'is-static': !canSelect(item.value) }"
          :title="rowTitle(item)"
          @click="select(item.value)"
        >
          <span class="metric-bar" aria-hidden="true">
            <span class="metric-bar-fill" :style="{ width: barWidth(item) }" />
          </span>
          <span class="metric-value">{{ displayValue(item.value) }}</span>
          <span class="metric-count num">{{ formatNumber(metricValue(item)) }}</span>
          <span class="metric-percent num">{{ percentValue(item) }}%</span>
        </button>
      </li>
    </ul>
  </section>
</template>
