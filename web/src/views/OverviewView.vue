<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { api } from '../api/client'
import type { Annotation, Filter, OverviewQuery } from '../api/types'
import { t } from '../i18n'
import { isCountryCode, countryLabel } from '../lib/countries'
import type { Delta } from '../lib/format'
import { computeDelta, formatDuration, formatNumber, formatRatio } from '../lib/format'
import type { MapSelection } from '../lib/map'
import { CHINA_REGIONS } from '../lib/map'
import { overviewMetrics } from '../lib/metrics'
import type { OverviewMetric } from '../lib/metrics'
import {
  cancelOverview,
  createOverviewState,
  loadOverview,
  overviewErrors,
  overviewMetricValues,
} from '../lib/overview'
import type { OverviewState } from '../lib/overview'
import { currentRange } from '../lib/range'
import { useSite } from '../lib/useSite'
import { useSiteFilters } from '../stores/siteFilters'
import { websites } from '../stores/websites'
import ErrorState from '../components/ErrorState.vue'
import AnnotationsPanel from '../components/AnnotationsPanel.vue'
import FilterChips from '../components/FilterChips.vue'
import KpiCard from '../components/KpiCard.vue'
import MetricList from '../components/MetricList.vue'
import SegmentBar from '../components/SegmentBar.vue'
import TrendChart from '../components/TrendChart.vue'
import WorldMap from '../components/WorldMap.vue'

interface KpiItem {
  label: string
  value: string
  delta: Delta | null
  goodWhen: 'up' | 'down'
}

const { id, website, timezone, detailError } = useSite()

/**
 * The whole overview is one request. Every section derives its loading, error
 * and data from this shared state, so a failure still renders an error with a
 * retry action inside each section instead of blanking the page.
 */
const overviewState = reactive<OverviewState>(createOverviewState())
const blockErrors = computed(() => overviewErrors(overviewState.error))

const statsState = computed(() => ({
  loading: overviewState.loading,
  error: blockErrors.value.stats,
  data: overviewState.data?.stats ?? null,
}))
const seriesState = computed(() => ({
  loading: overviewState.loading,
  error: blockErrors.value.trend,
  data: overviewState.data?.pageviews ?? null,
}))
/** Every country, not just the ten shown in the ranking card, so the map is complete. */
const mapState = computed(() => ({
  loading: overviewState.loading,
  error: blockErrors.value.map,
  values: overviewState.data?.countries ?? [],
}))

/** Ranking titles follow the active language, so they are rebuilt on a switch. */
const metrics = computed<readonly OverviewMetric[]>(() => overviewMetrics())

/** The country card slices its top ten from the same list that feeds the map. */
const metricCards = computed(() =>
  metrics.value.map((metric) => ({
    metric,
    loading: overviewState.loading,
    error: blockErrors.value.metric,
    values: overviewMetricValues(overviewState.data, metric.type),
  })),
)

const filters = useSiteFilters(id)
const annotations = ref<Annotation[]>([])
const showComparison = ref(true)
const range = computed(() => currentRange.value)

function fetchOverview(siteId: string, query: OverviewQuery) {
  return api.overview(siteId, query)
}

function overviewQuery(): OverviewQuery {
  const range = currentRange.value
  return {
    startAt: range.startAt,
    endAt: range.endAt,
    filters: filters.value,
    compare: true,
  }
}

async function load(): Promise<void> {
  const siteId = id.value
  if (!siteId) return
  await loadOverview(overviewState, fetchOverview, siteId, overviewQuery())
}

const kpis = computed<KpiItem[]>(() => {
  const data = statsState.value.data
  if (!data) return []
  const previous = data.comparison

  const bounceRate = data.visits > 0 ? data.bounces / data.visits : 0
  const previousBounceRate =
    previous && previous.visits > 0 ? previous.bounces / previous.visits : null
  const averageDuration = data.visits > 0 ? data.totaltime / data.visits : 0
  const previousAverageDuration =
    previous && previous.visits > 0 ? previous.totaltime / previous.visits : null

  return [
    {
      label: t('overview.kpi.pageviews'),
      value: formatNumber(data.pageviews),
      delta: previous ? computeDelta(data.pageviews, previous.pageviews) : null,
      goodWhen: 'up',
    },
    {
      label: t('overview.kpi.visitors'),
      value: formatNumber(data.visitors),
      delta: previous ? computeDelta(data.visitors, previous.visitors) : null,
      goodWhen: 'up',
    },
    {
      label: t('overview.kpi.visits'),
      value: formatNumber(data.visits),
      delta: previous ? computeDelta(data.visits, previous.visits) : null,
      goodWhen: 'up',
    },
    {
      label: t('overview.kpi.bounceRate'),
      value: data.visits > 0 ? formatRatio(bounceRate) : '—',
      delta: previousBounceRate !== null ? computeDelta(bounceRate, previousBounceRate) : null,
      goodWhen: 'down',
    },
    {
      label: t('overview.kpi.avgDuration'),
      value: formatDuration(averageDuration),
      delta:
        previousAverageDuration !== null
          ? computeDelta(averageDuration, previousAverageDuration)
          : null,
      goodWhen: 'up',
    },
  ]
})

const kpiLoading = computed(() => statsState.value.loading && !statsState.value.data)
const showEmptyHint = computed(
  () =>
    statsState.value.data !== null &&
    statsState.value.data.pageviews === 0 &&
    filters.value.length === 0,
)

function countryMetric(): OverviewMetric | undefined {
  return metrics.value.find((metric) => metric.type === 'country')
}

const mapCountries = computed(() => {
  const codes = new Set<string>()
  for (const value of mapState.value.values) {
    const code = value.value.trim().toUpperCase()
    if (!isCountryCode(code)) continue
    codes.add((CHINA_REGIONS as readonly string[]).includes(code) ? 'CN' : code)
  }
  return codes.size
})
const mapMeta = computed(() => {
  const state = mapState.value
  if (state.loading && state.values.length === 0) return t('overview.map.loading')
  if (state.error && state.values.length === 0) return t('overview.map.failed')
  if (mapCountries.value === 0) return t('overview.map.empty')
  return t('overview.map.count', { count: mapCountries.value })
})

function onMapSelect(selection: MapSelection): void {
  const metric = countryMetric()
  if (!metric) return
  const value =
    selection.op === 'in' ? (selection.values ?? [selection.value]).join(',') : selection.value
  const exists = filters.value.some(
    (filter) => filter.field === metric.filterField && filter.value === value,
  )
  if (exists) return
  filters.value = [...filters.value, { field: metric.filterField, op: selection.op, value }]
  void load()
}

function onMetricSelect(metric: OverviewMetric, value: string): void {
  const exists = filters.value.some(
    (filter) => filter.field === metric.filterField && filter.value === value,
  )
  if (exists) return
  filters.value = [...filters.value, { field: metric.filterField, op: 'eq', value }]
  void load()
}

function removeFilter(index: number): void {
  filters.value = filters.value.filter((_, position) => position !== index)
  void load()
}

function clearFilters(): void {
  if (filters.value.length === 0) return
  filters.value = []
  void load()
}

function applySegment(next: Filter[]): void {
  filters.value = [...next]
  void load()
}

function retryWebsite(): void {
  if (id.value) void websites.ensure(id.value)
}

watch(currentRange, () => {
  void load()
})

watch(id, (value) => {
  if (value) {
    filters.value = []
    void load()
  }
})

onMounted(() => {
  if (id.value) void load()
})

onBeforeUnmount(() => {
  cancelOverview(overviewState)
})
</script>

<template>
  <div class="page">
    <ErrorState
      v-if="detailError && !website"
      :title="t('sites.loadTitle')"
      :message="detailError"
      @retry="retryWebsite"
    />

    <template v-else>
      <div v-if="showEmptyHint" class="notice">
        <div>
          <p class="notice-title">{{ t('overview.empty.title') }}</p>
          <p class="notice-text">{{ t('overview.empty.description') }}</p>
        </div>
        <a class="btn btn-sm" :href="`#/websites/${id}/settings`">
          {{ t('overview.empty.viewSnippet') }}
        </a>
      </div>

      <SegmentBar :website-id="id" :filters="filters" @apply="applySegment" />
      <FilterChips :filters="filters" @remove="removeFilter" @clear="clearFilters" />

      <ErrorState
        v-if="statsState.error && !statsState.data"
        :message="statsState.error"
        @retry="load"
      />
      <section v-else class="kpi-grid" :aria-label="t('overview.kpiAria')">
        <template v-if="kpiLoading">
          <KpiCard v-for="index in 5" :key="`kpi-${index}`" label="" value="" loading />
        </template>
        <template v-else>
          <KpiCard
            v-for="kpi in kpis"
            :key="kpi.label"
            :label="kpi.label"
            :value="kpi.value"
            :delta="kpi.delta"
            :good-when="kpi.goodWhen"
          />
        </template>
      </section>

      <section class="chart-section">
        <div class="section-head">
          <h2 class="section-title">{{ t('overview.trend.title') }}</h2>
          <button
            class="btn btn-sm"
            :class="{ 'btn-primary': showComparison }"
            type="button"
            :aria-pressed="showComparison"
            @click="showComparison = !showComparison"
          >
            {{ t('components.chart.showCompare') }}
          </button>
        </div>
        <div v-if="seriesState.loading && !seriesState.data" class="skeleton chart-skeleton" />
        <ErrorState
          v-else-if="seriesState.error && !seriesState.data"
          :message="seriesState.error"
          @retry="load"
        />
        <TrendChart
          v-else
          :points="seriesState.data?.series ?? []"
          :granularity="seriesState.data?.unit ?? 'hour'"
          :timezone="timezone"
          :height="300"
          :comparison="showComparison ? (seriesState.data?.comparison?.series ?? []) : []"
          :annotations="annotations"
        />
      </section>

      <AnnotationsPanel
        :website-id="id"
        :timezone="timezone"
        :start-at="range.startAt"
        :end-at="range.endAt"
        @change="annotations = $event"
      />

      <section class="map-section">
        <div class="section-head">
          <h2 class="section-title">{{ t('overview.map.title') }}</h2>
          <span class="section-meta">{{ mapMeta }}</span>
        </div>
        <WorldMap
          :values="mapState.values"
          :loading="mapState.loading"
          :error="mapState.error"
          @select="onMapSelect"
          @retry="load"
        />
      </section>

      <section class="metric-grid" :aria-label="t('overview.breakdownAria')">
        <MetricList
          v-for="card in metricCards"
          :key="card.metric.type"
          :title="card.metric.title"
          :values="card.values"
          :loading="card.loading"
          :error="card.error"
          :value-label="card.metric.type === 'country' ? countryLabel : undefined"
          @select="onMetricSelect(card.metric, $event)"
          @retry="load"
        />
      </section>
    </template>
  </div>
</template>
