<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api } from '../api/client'
import type { Filter, FilterMatch, PropertyAnalysisResponse } from '../api/types'
import { t } from '../i18n'
import { errorMessage } from '../lib/errors'
import { formatNumber, formatRatio } from '../lib/format'
import { isFilterableValue } from '../lib/metrics'
import EmptyState from './EmptyState.vue'
import ErrorState from './ErrorState.vue'
import PropertyTrendChart from './PropertyTrendChart.vue'

const props = withDefaults(
  defineProps<{
    websiteId: string
    eventName: string
    propKey: string
    startAt: number
    endAt: number
    timezone: string
    filters?: Filter[]
    match?: FilterMatch
  }>(),
  { filters: () => [], match: 'all' },
)

const emit = defineEmits<{
  (e: 'filter', key: string, value: string): void
}>()

const data = ref<PropertyAnalysisResponse | null>(null)
const loading = ref(false)
const error = ref<string | null>(null)
let requestId = 0

async function load(): Promise<void> {
  const siteId = props.websiteId
  if (!siteId || !props.eventName || !props.propKey) {
    data.value = null
    loading.value = false
    return
  }
  const current = ++requestId
  loading.value = true
  error.value = null
  try {
    const response = await api.propertyAnalysis(siteId, {
      startAt: props.startAt,
      endAt: props.endAt,
      event: props.eventName,
      key: props.propKey,
      filters: props.filters,
      match: props.match,
      limit: 100,
    })
    if (current !== requestId) return
    data.value = response
  } catch (err) {
    if (current === requestId) error.value = errorMessage(err, 'events.analysis.loadFailed')
  } finally {
    if (current === requestId) loading.value = false
  }
}

watch(
  () =>
    [
      props.websiteId,
      props.eventName,
      props.propKey,
      props.startAt,
      props.endAt,
      props.match,
      props.filters,
    ] as const,
  () => {
    void load()
  },
  { immediate: true, deep: true },
)

const typeLabel = computed(() => {
  switch (data.value?.type) {
    case 'string':
      return t('events.analysis.type.string')
    case 'number':
      return t('events.analysis.type.number')
    case 'boolean':
      return t('events.analysis.type.boolean')
    case 'date':
      return t('events.analysis.type.date')
    case 'array':
      return t('events.analysis.type.array')
    case 'object':
      return t('events.analysis.type.object')
    case 'mixed':
      return t('events.analysis.type.mixed')
    default:
      return t('events.analysis.type.unknown')
  }
})

const numeric = computed(() => data.value?.numeric ?? null)

function share(count: number): number {
  const total = data.value?.count ?? 0
  return total > 0 ? count / total : 0
}

function barWidth(count: number): string {
  return `${Math.max(0, Math.min(1, share(count)) * 100)}%`
}

function displayValue(value: string): string {
  if (data.value?.type === 'boolean') {
    if (value === '1') return 'true'
    if (value === '0') return 'false'
  }
  return value
}

function isActive(value: string): boolean {
  return props.filters.some(
    (item) => item.field === `prop.${props.propKey}` && item.op === 'eq' && item.value === value,
  )
}

function filterable(value: string): boolean {
  return isFilterableValue(value)
}

function retry(): void {
  void load()
}
</script>

<template>
  <div class="analysis-panel">
    <div v-if="loading && !data" class="analysis-skeleton">
      <div v-for="index in 4" :key="index" class="skeleton skeleton-row" />
    </div>

    <ErrorState v-else-if="error && !data" :message="error" @retry="retry" />

    <template v-else-if="data">
      <div v-if="error" class="inline-error" role="alert">
        {{ error }}
        <button class="btn btn-sm" type="button" @click="load">{{ t('common.retry') }}</button>
      </div>

      <dl class="analysis-summary">
        <div>
          <dt>{{ t('events.analysis.typeLabel') }}</dt>
          <dd>
            <span class="badge">{{ typeLabel }}</span>
          </dd>
        </div>
        <div>
          <dt>{{ t('events.analysis.countLabel') }}</dt>
          <dd class="num">{{ formatNumber(data.count) }}</dd>
        </div>
        <div>
          <dt>{{ t('events.analysis.visitorsLabel') }}</dt>
          <dd class="num">{{ formatNumber(data.visitors) }}</dd>
        </div>
      </dl>

      <EmptyState
        v-if="data.count === 0"
        :title="t('events.analysis.emptyTitle')"
        :description="t('events.analysis.emptyDescription')"
      />

      <template v-else>
        <section v-if="numeric" class="analysis-section">
          <h3 class="detail-heading">{{ t('events.analysis.numericHeading') }}</h3>
          <dl class="analysis-numeric">
            <div>
              <dt>{{ t('events.analysis.numericMin') }}</dt>
              <dd class="num">{{ formatNumber(numeric.min) }}</dd>
            </div>
            <div>
              <dt>{{ t('events.analysis.numericMax') }}</dt>
              <dd class="num">{{ formatNumber(numeric.max) }}</dd>
            </div>
            <div>
              <dt>{{ t('events.analysis.numericAvg') }}</dt>
              <dd class="num">{{ formatNumber(numeric.avg) }}</dd>
            </div>
            <div>
              <dt>{{ t('events.analysis.numericSum') }}</dt>
              <dd class="num">{{ formatNumber(numeric.sum) }}</dd>
            </div>
            <div>
              <dt>{{ t('events.analysis.numericSamples') }}</dt>
              <dd class="num">{{ formatNumber(numeric.samples) }}</dd>
            </div>
            <div>
              <dt>{{ t('events.analysis.numericNonNumeric') }}</dt>
              <dd class="num">{{ formatNumber(numeric.nonNumeric) }}</dd>
            </div>
          </dl>
        </section>

        <section class="analysis-section">
          <h3 class="detail-heading">{{ t('events.analysis.valuesHeading') }}</h3>
          <ul class="analysis-values">
            <li v-for="val in data.values" :key="val.value">
              <button
                type="button"
                class="analysis-value"
                :class="{ active: isActive(val.value) }"
                :disabled="!filterable(val.value)"
                :aria-label="t('events.properties.filterAria', { key: propKey, value: val.value })"
                :title="val.value"
                @click="emit('filter', propKey, val.value)"
              >
                <span class="value-head">
                  <span class="value-text mono">{{ displayValue(val.value) }}</span>
                  <span class="value-share num">{{ formatRatio(share(val.count)) }}</span>
                </span>
                <span class="value-meta num">
                  {{
                    t('events.analysis.valueMeta', {
                      count: formatNumber(val.count),
                      visitors: formatNumber(val.visitors),
                    })
                  }}
                </span>
                <span class="value-bar" aria-hidden="true">
                  <span :style="{ width: barWidth(val.count) }" />
                </span>
              </button>
            </li>
            <li v-if="data.other.count > 0" class="analysis-other">
              <span class="value-head">
                <span class="value-text">{{ t('events.analysis.other') }}</span>
                <span class="value-share num">{{ formatRatio(share(data.other.count)) }}</span>
              </span>
              <span class="value-meta num">
                {{
                  t('events.analysis.valueMeta', {
                    count: formatNumber(data.other.count),
                    visitors: formatNumber(data.other.visitors),
                  })
                }}
                · {{ t('events.analysis.otherHint') }}
              </span>
              <span class="value-bar" aria-hidden="true">
                <span :style="{ width: barWidth(data.other.count) }" />
              </span>
            </li>
          </ul>
        </section>

        <section class="analysis-section">
          <h3 class="detail-heading">{{ t('events.analysis.trendHeading') }}</h3>
          <PropertyTrendChart :points="data.series" :unit="data.unit" :timezone="timezone" />
        </section>
      </template>
    </template>
  </div>
</template>

<style scoped>
.analysis-panel {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.analysis-skeleton {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.analysis-summary {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
  margin: 0;
}

.analysis-summary dt,
.analysis-numeric dt {
  margin: 0 0 4px;
  font-size: 12px;
  color: var(--text-muted, #6b7280);
}

.analysis-summary dd,
.analysis-numeric dd {
  margin: 0;
  font-size: 16px;
  font-weight: 600;
}

.analysis-section {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.analysis-numeric {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px 16px;
  margin: 0;
}

.analysis-values {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.analysis-value,
.analysis-other {
  display: flex;
  flex-direction: column;
  gap: 4px;
  width: 100%;
  padding: 8px 10px;
  border: 1px solid var(--border, #e5e7eb);
  border-radius: 8px;
  background: transparent;
  color: var(--text, inherit);
  font: inherit;
  text-align: left;
}

.analysis-value {
  cursor: pointer;
}

.analysis-value:disabled {
  cursor: default;
  opacity: 0.75;
}

.analysis-value:hover,
.analysis-value.active {
  border-color: var(--primary, #2563eb);
  background: var(--primary-soft, rgba(37, 99, 235, 0.08));
}

.analysis-other {
  border-style: dashed;
}

.value-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 8px;
}

.value-text {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 13px;
}

.value-share {
  flex: none;
  font-size: 12px;
  color: var(--text-muted, #6b7280);
}

.value-meta {
  font-size: 12px;
  color: var(--text-muted, #6b7280);
}

.value-bar {
  display: block;
  height: 4px;
  border-radius: 2px;
  background: var(--border, #e5e7eb);
  overflow: hidden;
}

.value-bar > span {
  display: block;
  height: 100%;
  border-radius: 2px;
  background: var(--primary, #2563eb);
}
</style>
