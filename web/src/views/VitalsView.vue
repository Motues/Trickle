<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, watch } from 'vue'
import { api } from '../api/client'
import type {
  Filter,
  FilterField,
  FilterMatch,
  VitalGroup,
  VitalMetric,
  VitalRating,
  VitalStat,
  VitalsResponse,
} from '../api/types'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import FilterBuilder from '../components/FilterBuilder.vue'
import SegmentBar from '../components/SegmentBar.vue'
import { t } from '../i18n'
import { errorMessage } from '../lib/errors'
import { formatNumber } from '../lib/format'
import { isFilterableValue } from '../lib/metrics'
import { currentRange } from '../lib/range'
import { useSite } from '../lib/useSite'
import { useSiteFilters, useSiteMatch } from '../stores/siteFilters'
import {
  SMALL_SAMPLE_THRESHOLD,
  VITAL_METRICS,
  formatVitalValue,
  isSmallSample,
  vitalMetricLabel,
  vitalMetricName,
  vitalRatingLabel,
  vitalThresholdHint,
} from '../lib/vitals'
import { websites } from '../stores/websites'

interface VitalsState {
  loading: boolean
  error: string | null
  data: VitalsResponse | null
}

interface VitalCard {
  metric: VitalMetric
  label: string
  name: string
  stat: VitalStat
  value: string
  rating: VitalRating | null
  ratingLabel: string
  threshold: string
  small: boolean
}

interface VitalTable {
  key: string
  title: string
  column: string
  meta: string
  rows: VitalGroup[]
  empty: string
  field: 'path' | 'device' | 'browser'
}

const EMPTY_STAT: VitalStat = { p75: null, samples: 0, rating: null }

const { id, detailError } = useSite()

const state = reactive<VitalsState>({ loading: true, error: null, data: null })
const filters = useSiteFilters(id)
const matchMode = useSiteMatch(id)
let requestId = 0

const cards = computed<VitalCard[]>(() => {
  const overall = state.data?.overall
  return VITAL_METRICS.map((metric) => {
    const stat = overall ? overall[metric] : EMPTY_STAT
    return {
      metric,
      label: vitalMetricLabel(metric),
      name: vitalMetricName(metric),
      stat,
      value: formatVitalValue(metric, stat.p75),
      rating: stat.rating,
      ratingLabel: vitalRatingLabel(stat.rating),
      threshold: vitalThresholdHint(metric),
      small: isSmallSample(stat.samples),
    }
  })
})

const hasAnySamples = computed(() => {
  const overall = state.data?.overall
  if (!overall) return false
  return VITAL_METRICS.some((metric) => overall[metric].samples > 0)
})

const hasSmallSample = computed(() => {
  const overall = state.data?.overall
  if (!overall) return false
  return VITAL_METRICS.some((metric) => isSmallSample(overall[metric].samples))
})

const tables = computed<VitalTable[]>(() => {
  const data = state.data
  const pages = data?.pages ?? []
  const devices = data?.devices ?? []
  const browsers = data?.browsers ?? []
  return [
    {
      key: 'pages',
      title: t('vitals.pages.title'),
      column: t('vitals.col.page'),
      meta: pages.length
        ? t('vitals.pages.meta', { count: pages.length, min: SMALL_SAMPLE_THRESHOLD })
        : '',
      rows: pages,
      empty: t('vitals.pages.empty', { min: SMALL_SAMPLE_THRESHOLD }),
      field: 'path',
    },
    {
      key: 'devices',
      title: t('vitals.devices.title'),
      column: t('vitals.col.device'),
      meta: devices.length ? t('vitals.devices.meta') : '',
      rows: devices,
      empty: t('vitals.devices.empty'),
      field: 'device',
    },
    {
      key: 'browsers',
      title: t('vitals.browsers.title'),
      column: t('vitals.col.browser'),
      meta: browsers.length ? t('vitals.browsers.meta') : '',
      rows: browsers,
      empty: t('vitals.browsers.empty'),
      field: 'browser',
    },
  ]
})

async function load(): Promise<void> {
  const siteId = id.value
  if (!siteId) return
  const current = ++requestId
  state.loading = true
  state.error = null
  const range = currentRange.value
  try {
    const response = await api.vitals(siteId, {
      startAt: range.startAt,
      endAt: range.endAt,
      filters: filters.value,
      match: matchMode.value,
    })
    if (current !== requestId) return
    state.data = response
  } catch (error) {
    if (current === requestId) state.error = errorMessage(error, 'vitals.loadFailed')
  } finally {
    if (current === requestId) state.loading = false
  }
}

function rowFilterable(value: string): boolean {
  return isFilterableValue(value)
}

function addFilter(field: FilterField, value: string): void {
  if (!isFilterableValue(value)) return
  const exists = filters.value.some((item) => item.field === field && item.value === value)
  if (exists) return
  filters.value = [...filters.value, { field, op: 'eq', value }]
  void load()
}

function updateFilters(next: Filter[]): void {
  filters.value = next
  void load()
}

function updateMatch(next: FilterMatch): void {
  matchMode.value = next
  void load()
}

function clearFilters(): void {
  if (filters.value.length === 0) return
  filters.value = []
  void load()
}

function applySegment(next: Filter[], nextMatch: FilterMatch): void {
  filters.value = [...next]
  matchMode.value = nextMatch
  void load()
}

function sampleTitle(samples: number): string | undefined {
  return isSmallSample(samples)
    ? t('vitals.smallSampleHint', { min: SMALL_SAMPLE_THRESHOLD })
    : undefined
}

function retrySite(): void {
  if (!id.value) return
  void websites.ensure(id.value).then(() => load())
}

watch(currentRange, () => {
  void load()
})

watch(id, (value) => {
  if (value) {
    void load()
  }
})

onMounted(() => {
  if (id.value) void load()
})

onBeforeUnmount(() => {
  requestId++
})
</script>

<template>
  <div class="page">
    <ErrorState
      v-if="detailError && !state.data && !state.loading"
      :title="t('vitals.siteLoadFailed')"
      :message="detailError"
      @retry="retrySite"
    />

    <template v-else>
      <SegmentBar :website-id="id" :filters="filters" :match="matchMode" @apply="applySegment" />
      <FilterBuilder
        :filters="filters"
        :match="matchMode"
        @update:filters="updateFilters"
        @update:match="updateMatch"
      />

      <div v-if="state.error && state.data" class="notice notice-warn" role="alert">
        <div>
          <p class="notice-title">{{ t('vitals.refreshFailed') }}</p>
          <p class="notice-text">{{ state.error }}</p>
        </div>
        <button class="btn btn-sm" type="button" @click="load">
          {{ t('common.retry') }}
        </button>
      </div>

      <div v-if="state.loading && !state.data" class="vitals-grid" aria-hidden="true">
        <div v-for="index in 5" :key="index" class="vital-card">
          <div class="skeleton vital-skeleton-label" />
          <div class="skeleton vital-skeleton-value" />
          <div class="skeleton vital-skeleton-meta" />
        </div>
      </div>

      <ErrorState v-else-if="state.error && !state.data" :message="state.error" @retry="load" />

      <template v-else-if="state.data">
        <EmptyState
          v-if="!hasAnySamples && filters.length === 0"
          :title="t('vitals.empty.title')"
          :description="t('vitals.empty.description')"
        >
          <div class="vitals-empty">
            <pre class="code-block vitals-snippet"><code>&lt;script defer
  src="https://analytics.example.com/script.js"
  data-performance="true"&gt;&lt;/script&gt;</code></pre>
            <a class="btn btn-sm" :href="'#/websites/' + id + '/settings'">
              {{ t('vitals.empty.settings') }}
            </a>
          </div>
        </EmptyState>

        <EmptyState
          v-else-if="!hasAnySamples"
          :title="t('vitals.empty.filteredTitle')"
          :description="t('vitals.empty.filteredDescription')"
        >
          <button class="btn btn-sm" type="button" @click="clearFilters">
            {{ t('vitals.empty.clearFilters') }}
          </button>
        </EmptyState>

        <template v-else>
          <div v-if="hasSmallSample" class="notice notice-warn" role="status">
            <div>
              <p class="notice-title">{{ t('vitals.smallSampleNoticeTitle') }}</p>
              <p class="notice-text">
                {{ t('vitals.smallSampleNotice', { min: SMALL_SAMPLE_THRESHOLD }) }}
              </p>
            </div>
          </div>

          <section class="vitals-overall">
            <div class="section-head">
              <h2 class="section-title">{{ t('vitals.sectionOverall') }}</h2>
              <span class="section-meta">{{ t('vitals.legend') }}</span>
            </div>

            <div class="vitals-grid" :aria-label="t('vitals.overallAria')">
              <article
                v-for="card in cards"
                :key="card.metric"
                class="vital-card"
                :data-metric="card.metric"
              >
                <header class="vital-head">
                  <h3 class="vital-label">{{ card.label }}</h3>
                  <span class="vital-name">{{ card.name }}</span>
                </header>
                <p class="vital-value num" :data-rating="card.rating ?? undefined">
                  {{ card.value }}
                </p>
                <div class="vital-meta">
                  <span
                    v-if="card.rating"
                    class="vital-rating"
                    :data-rating="card.rating"
                    :title="card.threshold"
                  >
                    {{ card.ratingLabel }}
                  </span>
                  <span
                    class="vital-samples num"
                    :class="{ 'is-small': card.small }"
                    :title="sampleTitle(card.stat.samples)"
                  >
                    {{ t('vitals.samples', { count: formatNumber(card.stat.samples) }) }}
                  </span>
                  <span v-if="card.small" class="vital-small-flag">
                    {{ t('vitals.smallSample') }}
                  </span>
                </div>
                <p class="vital-threshold">{{ card.threshold }}</p>
              </article>
            </div>
          </section>

          <section
            v-for="table in tables"
            :key="table.key"
            class="list-section vitals-table-section"
          >
            <header class="list-header">
              <h2 class="section-title">{{ table.title }}</h2>
              <span v-if="table.meta" class="section-meta">{{ table.meta }}</span>
            </header>

            <p v-if="table.rows.length === 0" class="vitals-table-empty small muted">
              {{ table.empty }}
            </p>

            <div v-else class="table-scroll">
              <table class="data-table vitals-table">
                <thead>
                  <tr>
                    <th>{{ table.column }}</th>
                    <th class="vital-col-samples">{{ t('vitals.col.samples') }}</th>
                    <th
                      v-for="metric in VITAL_METRICS"
                      :key="metric"
                      class="vital-col-metric"
                      :title="vitalMetricName(metric)"
                    >
                      {{ vitalMetricLabel(metric) }}
                    </th>
                  </tr>
                </thead>
                <tbody>
                  <tr
                    v-for="row in table.rows"
                    :key="row.value"
                    :class="{ 'clickable-row': rowFilterable(row.value) }"
                    :tabindex="rowFilterable(row.value) ? 0 : undefined"
                    :role="rowFilterable(row.value) ? 'button' : undefined"
                    :title="
                      rowFilterable(row.value)
                        ? t('vitals.filterBy', { value: row.value })
                        : undefined
                    "
                    @click="addFilter(table.field, row.value)"
                    @keydown.enter.prevent="addFilter(table.field, row.value)"
                    @keydown.space.prevent="addFilter(table.field, row.value)"
                  >
                    <td class="vital-dim">
                      <span :class="{ mono: table.field === 'path' }">{{ row.value }}</span>
                    </td>
                    <td class="num vital-row-samples">{{ formatNumber(row.samples) }}</td>
                    <td v-for="metric in VITAL_METRICS" :key="metric" class="vital-cell">
                      <span
                        class="vital-cell-value num"
                        :data-rating="row.metrics[metric].rating ?? undefined"
                      >
                        {{ formatVitalValue(metric, row.metrics[metric].p75) }}
                      </span>
                      <span class="vital-cell-meta">
                        <span
                          v-if="row.metrics[metric].rating"
                          class="vital-rating"
                          :data-rating="row.metrics[metric].rating"
                          :title="vitalThresholdHint(metric)"
                        >
                          {{ vitalRatingLabel(row.metrics[metric].rating) }}
                        </span>
                        <span
                          class="vital-samples num"
                          :class="{ 'is-small': isSmallSample(row.metrics[metric].samples) }"
                          :title="sampleTitle(row.metrics[metric].samples)"
                        >
                          n={{ formatNumber(row.metrics[metric].samples) }}
                        </span>
                      </span>
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
          </section>
        </template>
      </template>
    </template>
  </div>
</template>
