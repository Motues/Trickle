<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { api } from '../api/client'
import type {
  Filter,
  MetricValue,
  PageviewsResponse,
  StatsResponse,
} from '../api/types'
import { isCountryCode, countryLabel } from '../lib/countries'
import { errorMessage } from '../lib/errors'
import type { Delta } from '../lib/format'
import { computeDelta, formatDuration, formatNumber, formatRatio } from '../lib/format'
import type { MapSelection } from '../lib/map'
import { CHINA_REGIONS } from '../lib/map'
import { OVERVIEW_METRICS } from '../lib/metrics'
import type { OverviewMetric } from '../lib/metrics'
import { currentRange } from '../lib/range'
import { useSite } from '../lib/useSite'
import { websites } from '../stores/websites'
import ErrorState from '../components/ErrorState.vue'
import FilterChips from '../components/FilterChips.vue'
import KpiCard from '../components/KpiCard.vue'
import MetricList from '../components/MetricList.vue'
import TrendChart from '../components/TrendChart.vue'
import WorldMap from '../components/WorldMap.vue'

interface Loadable<T> {
  loading: boolean
  error: string | null
  data: T | null
}

interface MetricState {
  loading: boolean
  error: string | null
  values: MetricValue[]
}

interface KpiItem {
  label: string
  value: string
  delta: Delta | null
  goodWhen: 'up' | 'down'
}

const { id, website, timezone, detailError } = useSite()

const statsState = reactive<Loadable<StatsResponse>>({ loading: true, error: null, data: null })
const seriesState = reactive<Loadable<PageviewsResponse>>({ loading: true, error: null, data: null })
/** Every country, not just the ten shown in the ranking card, so the map is complete. */
const mapState = reactive<MetricState>({ loading: true, error: null, values: [] })
const metricStates = reactive<Record<string, MetricState>>({})
for (const metric of OVERVIEW_METRICS) {
  metricStates[metric.type] = { loading: true, error: null, values: [] }
}

const filters = ref<Filter[]>([])
let requestId = 0

function queryArgs() {
  const range = currentRange.value
  return { startAt: range.startAt, endAt: range.endAt, filters: filters.value }
}

async function load(): Promise<void> {
  const siteId = id.value
  if (!siteId) return
  const current = ++requestId
  const args = queryArgs()

  statsState.loading = true
  statsState.error = null
  seriesState.loading = true
  seriesState.error = null
  mapState.loading = true
  mapState.error = null
  for (const metric of OVERVIEW_METRICS) {
    const state = metricStates[metric.type]
    state.loading = true
    state.error = null
  }

  const statsPromise = api.stats(siteId, { ...args, compare: true })
  const seriesPromise = api.pageviews(siteId, args)
  const mapPromise = (async () => {
    try {
      // The metrics endpoint caps a single page at 100 rows, which covers every
      // country a personal site realistically sees.
      const response = await api.metrics(siteId, 'country', { ...args, limit: 100 })
      if (current !== requestId) return
      mapState.values = response.values
    } catch (error) {
      if (current !== requestId) return
      mapState.error = errorMessage(error, '地图数据加载失败')
    } finally {
      if (current === requestId) mapState.loading = false
    }
  })()
  const metricPromises = OVERVIEW_METRICS.map(async (metric) => {
    const state = metricStates[metric.type]
    try {
      const response = await api.metrics(siteId, metric.type, { ...args, limit: 10 })
      if (current !== requestId) return
      state.values = response.values
    } catch (error) {
      if (current !== requestId) return
      state.error = errorMessage(error, '加载失败')
    } finally {
      if (current === requestId) state.loading = false
    }
  })

  try {
    statsState.data = await statsPromise
  } catch (error) {
    if (current === requestId) statsState.error = errorMessage(error, '指标加载失败')
  } finally {
    if (current === requestId) statsState.loading = false
  }

  try {
    seriesState.data = await seriesPromise
  } catch (error) {
    if (current === requestId) seriesState.error = errorMessage(error, '趋势加载失败')
  } finally {
    if (current === requestId) seriesState.loading = false
  }

  await Promise.all([...metricPromises, mapPromise])
}

const kpis = computed<KpiItem[]>(() => {
  const data = statsState.data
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
      label: '页面浏览量',
      value: formatNumber(data.pageviews),
      delta: previous ? computeDelta(data.pageviews, previous.pageviews) : null,
      goodWhen: 'up',
    },
    {
      label: '访客数',
      value: formatNumber(data.visitors),
      delta: previous ? computeDelta(data.visitors, previous.visitors) : null,
      goodWhen: 'up',
    },
    {
      label: '访问次数',
      value: formatNumber(data.visits),
      delta: previous ? computeDelta(data.visits, previous.visits) : null,
      goodWhen: 'up',
    },
    {
      label: '跳出率',
      value: data.visits > 0 ? formatRatio(bounceRate) : '—',
      delta: previousBounceRate !== null ? computeDelta(bounceRate, previousBounceRate) : null,
      goodWhen: 'down',
    },
    {
      label: '平均停留时长',
      value: formatDuration(averageDuration),
      delta:
        previousAverageDuration !== null
          ? computeDelta(averageDuration, previousAverageDuration)
          : null,
      goodWhen: 'up',
    },
  ]
})

const kpiLoading = computed(() => statsState.loading && !statsState.data)
const showEmptyHint = computed(
  () => statsState.data !== null && statsState.data.pageviews === 0 && filters.value.length === 0,
)

const countryMetric = OVERVIEW_METRICS.find((metric) => metric.type === 'country')
const mapCountries = computed(() => {
  const codes = new Set<string>()
  for (const value of mapState.values) {
    const code = value.value.trim().toUpperCase()
    if (!isCountryCode(code)) continue
    codes.add((CHINA_REGIONS as readonly string[]).includes(code) ? 'CN' : code)
  }
  return codes.size
})
const mapMeta = computed(() => {
  if (mapState.loading && mapState.values.length === 0) return '加载中…'
  if (mapState.error && mapState.values.length === 0) return '加载失败'
  if (mapCountries.value === 0) return '暂无国家/地区数据'
  return `${mapCountries.value} 个国家/地区 · 点击可筛选`
})

function onMapSelect(selection: MapSelection): void {
  if (!countryMetric) return
  const value =
    selection.op === 'in'
      ? (selection.values ?? [selection.value]).join(',')
      : selection.value
  const exists = filters.value.some(
    (filter) => filter.field === countryMetric.filterField && filter.value === value,
  )
  if (exists) return
  filters.value = [
    ...filters.value,
    { field: countryMetric.filterField, op: selection.op, value },
  ]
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
  requestId++
})
</script>

<template>
  <div class="page">
    <ErrorState
      v-if="detailError && !website"
      title="站点加载失败"
      :message="detailError"
      @retry="retryWebsite"
    />

    <template v-else>
      <div v-if="showEmptyHint" class="notice">
        <div>
          <p class="notice-title">所选时间范围内还没有数据</p>
          <p class="notice-text">请确认跟踪代码已安装到站点页面，或切换到其他时间范围。</p>
        </div>
        <a class="btn btn-sm" :href="`#/websites/${id}/settings`">查看跟踪代码</a>
      </div>

      <FilterChips :filters="filters" @remove="removeFilter" @clear="clearFilters" />

      <ErrorState
        v-if="statsState.error && !statsState.data"
        :message="statsState.error"
        @retry="load"
      />
      <section v-else class="kpi-grid" aria-label="关键指标">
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
        />
      </section>

      <section class="map-section">
        <div class="section-head">
          <h2 class="section-title">访客分布</h2>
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

      <section class="metric-grid" aria-label="维度明细">
        <MetricList
          v-for="metric in OVERVIEW_METRICS"
          :key="metric.type"
          :title="metric.title"
          :values="metricStates[metric.type].values"
          :loading="metricStates[metric.type].loading"
          :error="metricStates[metric.type].error"
          :value-label="metric.type === 'country' ? countryLabel : undefined"
          @select="onMetricSelect(metric, $event)"
          @retry="load"
        />
      </section>
    </template>
  </div>
</template>
