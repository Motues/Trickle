<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { ApiError, api } from '../api/client'
import type {
  Annotation,
  FilterOp,
  MetricType,
  MetricValue,
  PageviewsResponse,
  PublicShareMeta,
  StatsResponse,
} from '../api/types'
import BrandMark from '../components/BrandMark.vue'
import DateRangePicker from '../components/DateRangePicker.vue'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import KpiCard from '../components/KpiCard.vue'
import LocaleToggle from '../components/LocaleToggle.vue'
import MetricList from '../components/MetricList.vue'
import ThemeToggle from '../components/ThemeToggle.vue'
import TrendChart from '../components/TrendChart.vue'
import { t } from '../i18n'
import { annotationCategoryLabel } from '../lib/annotations'
import { countryLabel } from '../lib/countries'
import { errorMessage } from '../lib/errors'
import type { ChartZoomPayload } from '../lib/chart'
import type { Delta } from '../lib/format'
import {
  computeDelta,
  formatDateTime,
  formatDuration,
  formatNumber,
  formatRatio,
} from '../lib/format'
import { filterFieldLabel, overviewMetrics } from '../lib/metrics'
import { currentRange, setCustomRange, setRangeTimezone } from '../lib/range'
import { parseShareFilters, sharePublicErrorKind } from '../lib/share'
import type { SharePublicError } from '../lib/share'
import { toast } from '../lib/toast'

const props = defineProps<{ token: string }>()

type Phase = 'loading' | 'password' | 'ready' | 'not_found' | 'unavailable' | 'error'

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

/** Aggregate dimensions shown on the public page; event names are omitted. */
const PUBLIC_METRIC_TYPES: readonly MetricType[] = [
  'path',
  'referrer',
  'channel',
  'browser',
  'os',
  'device',
  'country',
  'region',
  'city',
]

const phase = ref<Phase>('loading')
const meta = ref<PublicShareMeta | null>(null)
const grant = ref('')
const password = ref('')
const passwordError = ref<string | null>(null)
const unlocking = ref(false)
const sessionExpired = ref(false)
const errorText = ref<string | null>(null)

const statsState = reactive<Loadable<StatsResponse>>({ loading: true, error: null, data: null })
const seriesState = reactive<Loadable<PageviewsResponse>>({
  loading: true,
  error: null,
  data: null,
})
const metricStates = reactive<Record<string, MetricState>>({})
const annotations = ref<Annotation[]>([])
const annotationsError = ref<string | null>(null)

let metaSeq = 0
let dataSeq = 0

const publicMetrics = computed(() =>
  overviewMetrics().filter((metric) => PUBLIC_METRIC_TYPES.includes(metric.type)),
)

const filters = computed(() => parseShareFilters(meta.value?.filters ?? []))

function metricState(type: string): MetricState {
  let state = metricStates[type]
  if (!state) {
    state = { loading: true, error: null, values: [] }
    metricStates[type] = state
  }
  return state
}

function opLabel(op: FilterOp): string {
  switch (op) {
    case 'eq':
      return t('share.op.eq')
    case 'neq':
      return t('share.op.neq')
    case 'contains':
      return t('share.op.contains')
    case 'not_contains':
      return t('share.op.not_contains')
    case 'in':
      return t('share.op.in')
  }
}

function resetData(): void {
  statsState.loading = true
  statsState.error = null
  statsState.data = null
  seriesState.loading = true
  seriesState.error = null
  seriesState.data = null
  for (const key of Object.keys(metricStates)) delete metricStates[key]
  annotations.value = []
  annotationsError.value = null
}

/** Switches to the password/error state for share-level failures. */
function handleAccessError(error: unknown): boolean {
  const kind: SharePublicError = sharePublicErrorKind(error)
  if (kind === 'password_required') {
    sessionExpired.value = meta.value !== null
    grant.value = ''
    password.value = ''
    passwordError.value = null
    phase.value = 'password'
    return true
  }
  if (kind === 'not_found') {
    meta.value = null
    grant.value = ''
    phase.value = 'not_found'
    return true
  }
  if (kind === 'unavailable') {
    meta.value = null
    grant.value = ''
    phase.value = 'unavailable'
    return true
  }
  return false
}

async function loadMeta(): Promise<void> {
  if (!props.token) {
    phase.value = 'not_found'
    return
  }
  const seq = ++metaSeq
  dataSeq++
  phase.value = 'loading'
  errorText.value = null
  meta.value = null
  resetData()
  try {
    const result = await api.shareMeta(props.token, grant.value || undefined)
    if (seq !== metaSeq) return
    meta.value = result
    setRangeTimezone(result.timezone)
    phase.value = 'ready'
    await loadData()
  } catch (error) {
    if (seq !== metaSeq) return
    if (handleAccessError(error)) return
    errorText.value = errorMessage(error, 'share.public.loadFailed')
    phase.value = 'error'
  }
}

async function loadData(): Promise<void> {
  const currentMeta = meta.value
  if (!currentMeta || phase.value !== 'ready') return
  const seq = ++dataSeq
  const range = currentRange.value
  const grantValue = grant.value || undefined
  const metrics = publicMetrics.value

  const fail = (error: unknown): boolean => {
    if (seq !== dataSeq) return true
    return handleAccessError(error)
  }

  statsState.loading = true
  statsState.error = null
  seriesState.loading = true
  seriesState.error = null
  for (const metric of metrics) {
    const state = metricState(metric.type)
    state.loading = true
    state.error = null
  }

  const statsPromise = api.shareStats(
    props.token,
    { startAt: range.startAt, endAt: range.endAt, compare: 'prev' },
    grantValue,
  )
  const seriesPromise = api.sharePageviews(
    props.token,
    { startAt: range.startAt, endAt: range.endAt, compare: 'prev' },
    grantValue,
  )
  const annotationsPromise = currentMeta.includeAnnotations
    ? api.shareAnnotations(props.token, { startAt: range.startAt, endAt: range.endAt }, grantValue)
    : Promise.resolve<Annotation[]>([])
  const metricPromises = metrics.map(async (metric) => {
    const state = metricState(metric.type)
    try {
      const response = await api.shareMetrics(
        props.token,
        metric.type,
        { startAt: range.startAt, endAt: range.endAt, limit: 10 },
        grantValue,
      )
      if (seq !== dataSeq) return
      state.values = response.values
    } catch (error) {
      if (fail(error)) return
      state.error = errorMessage(error, 'overview.metricLoadFailed')
    } finally {
      if (seq === dataSeq) state.loading = false
    }
  })

  try {
    const stats = await statsPromise
    if (seq === dataSeq) statsState.data = stats
  } catch (error) {
    if (!fail(error)) statsState.error = errorMessage(error, 'overview.statsLoadFailed')
  } finally {
    if (seq === dataSeq) statsState.loading = false
  }

  try {
    const series = await seriesPromise
    if (seq === dataSeq) seriesState.data = series
  } catch (error) {
    if (!fail(error)) seriesState.error = errorMessage(error, 'overview.trendLoadFailed')
  } finally {
    if (seq === dataSeq) seriesState.loading = false
  }

  await Promise.all(metricPromises)

  try {
    const result = await annotationsPromise
    if (seq === dataSeq) annotations.value = result
  } catch (error) {
    if (!fail(error)) annotationsError.value = errorMessage(error, 'annotations.loadFailed')
  }
}

async function unlock(): Promise<void> {
  if (unlocking.value) return
  const value = password.value
  if (!value) {
    passwordError.value = t('share.public.passwordRequired')
    return
  }
  unlocking.value = true
  passwordError.value = null
  try {
    const result = await api.unlockShare(props.token, value)
    grant.value = result.grant
    password.value = ''
    sessionExpired.value = false
    await loadMeta()
  } catch (error) {
    const kind = sharePublicErrorKind(error)
    if (handleAccessError(error)) return
    if (kind === 'rate_limited') {
      let message = errorMessage(error, 'errors.shareTooManyAttempts')
      if (error instanceof ApiError && error.retryAfter !== null) {
        message += ` ${t('share.public.retryAfter', { seconds: error.retryAfter })}`
      }
      passwordError.value = message
      return
    }
    if (kind === 'invalid_password') {
      passwordError.value = errorMessage(error, 'errors.shareInvalidPassword')
      return
    }
    passwordError.value = errorMessage(error, 'share.public.loadFailed')
  } finally {
    unlocking.value = false
  }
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

const showEmptyHint = computed(() => statsState.data !== null && statsState.data.pageviews === 0)

watch(
  () => props.token,
  () => {
    grant.value = ''
    password.value = ''
    passwordError.value = null
    sessionExpired.value = false
    void loadMeta()
  },
  { immediate: true },
)

watch(currentRange, () => {
  if (phase.value === 'ready') void loadData()
})

/** Public pages can zoom into a bucket just like the overview chart. */
function onZoom(payload: ChartZoomPayload): void {
  const result = setCustomRange(payload.startAt, payload.endAt)
  if (result === 'order') {
    toast.error(t('dateRange.error.order'))
    return
  }
  if (result === 'span') {
    toast.error(t('dateRange.error.span'))
  }
}

onBeforeUnmount(() => {
  metaSeq++
  dataSeq++
})
</script>

<template>
  <div class="share-page">
    <header class="share-topnav">
      <div class="share-brand">
        <BrandMark class="logo" :size="26" />
        <span class="topnav-brand-name">Trickle</span>
        <span class="badge badge-muted">{{ t('share.public.readOnly') }}</span>
      </div>
      <div class="topnav-actions">
        <LocaleToggle />
        <ThemeToggle />
      </div>
    </header>

    <main class="share-main">
      <div class="container">
        <div v-if="phase === 'loading'" class="share-loading" role="status">
          <span class="skeleton share-loading-title" />
          <span class="skeleton share-loading-bar" />
          <p class="field-hint">{{ t('share.public.loading') }}</p>
        </div>

        <section v-else-if="phase === 'password'" class="share-lock">
          <h1 class="share-lock-title">{{ t('share.public.passwordTitle') }}</h1>
          <p class="field-hint">{{ t('share.public.passwordHint') }}</p>
          <p v-if="sessionExpired" class="notice notice-warn share-lock-notice" role="status">
            {{ t('share.public.sessionExpired') }}
          </p>
          <form class="share-password-form" @submit.prevent="unlock">
            <label class="field">
              <span class="field-label">{{ t('share.public.passwordLabel') }}</span>
              <input
                v-model="password"
                class="input"
                type="password"
                autocomplete="off"
                autofocus
                :disabled="unlocking"
              />
            </label>
            <p v-if="passwordError" class="form-error" role="alert">{{ passwordError }}</p>
            <div class="form-actions">
              <button class="btn btn-primary" type="submit" :disabled="unlocking">
                {{ unlocking ? t('share.public.unlocking') : t('share.public.unlock') }}
              </button>
            </div>
          </form>
        </section>

        <EmptyState
          v-else-if="phase === 'not_found'"
          :title="t('share.public.invalidTitle')"
          :description="t('share.public.invalidDescription')"
        />

        <EmptyState
          v-else-if="phase === 'unavailable'"
          :title="t('share.public.unavailableTitle')"
          :description="t('share.public.unavailableDescription')"
        />

        <ErrorState
          v-else-if="phase === 'error'"
          :title="t('share.public.loadFailed')"
          :message="errorText || t('share.public.loadFailed')"
          @retry="loadMeta"
        />

        <template v-else-if="meta">
          <header class="share-head">
            <div class="share-head-main">
              <h1 class="share-title">{{ meta.websiteName }}</h1>
              <p class="field-hint">{{ t('share.public.title') }} · {{ meta.timezone }}</p>
            </div>
            <div class="share-head-actions">
              <DateRangePicker :timezone="meta.timezone" />
            </div>
          </header>

          <div v-if="filters.length" class="filter-bar share-filters">
            <span class="filter-label">
              {{ t('share.public.filtersLabel') }} ·
              {{ meta.match === 'any' ? t('share.list.matchAny') : t('share.list.matchAll') }}
            </span>
            <ul class="chip-list">
              <li
                v-for="(filter, index) in filters"
                :key="`${filter.field}:${filter.op}:${filter.value}:${index}`"
                class="chip"
              >
                <span class="chip-field">
                  {{ filterFieldLabel(filter.field) }} · {{ opLabel(filter.op) }}
                </span>
                <span class="chip-value">{{ filter.value || '—' }}</span>
              </li>
            </ul>
          </div>

          <div v-if="showEmptyHint" class="notice share-empty-notice">
            <div>
              <p class="notice-title">{{ t('share.public.emptyTitle') }}</p>
              <p class="notice-text">{{ t('share.public.emptyDescription') }}</p>
            </div>
          </div>

          <ErrorState
            v-if="statsState.error && !statsState.data"
            :message="statsState.error"
            @retry="loadData"
          />
          <section v-else class="kpi-grid" :aria-label="t('overview.kpiAria')">
            <template v-if="statsState.loading && !statsState.data">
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
              @retry="loadData"
            />
            <TrendChart
              v-else
              :points="seriesState.data?.series ?? []"
              :granularity="seriesState.data?.unit ?? 'hour'"
              :timezone="meta.timezone"
              :height="300"
              :comparison="seriesState.data?.comparison?.series ?? []"
              :annotations="annotations"
              :range-end-at="seriesState.data?.range.endAt ?? 0"
              @zoom="onZoom"
            />
          </section>

          <section v-if="meta.includeAnnotations && annotations.length" class="share-annotations">
            <div class="section-head">
              <h2 class="section-title">{{ t('share.public.annotationsLabel') }}</h2>
            </div>
            <ul class="annotation-list">
              <li v-for="annotation in annotations" :key="annotation.id" class="annotation-item">
                <div class="annotation-main">
                  <span class="annotation-category" :data-category="annotation.category">
                    {{ annotationCategoryLabel(annotation.category) }}
                  </span>
                  <strong class="annotation-title">{{ annotation.title }}</strong>
                  <span class="annotation-time num">
                    {{ formatDateTime(annotation.at, meta.timezone) }}
                  </span>
                </div>
                <p v-if="annotation.description" class="annotation-desc">
                  {{ annotation.description }}
                </p>
              </li>
            </ul>
          </section>

          <section
            class="metric-grid metric-grid-3 share-metric-grid"
            :aria-label="t('overview.breakdownAria')"
          >
            <MetricList
              v-for="metric in publicMetrics"
              :key="metric.type"
              :title="metric.title"
              :values="metricState(metric.type).values"
              :loading="metricState(metric.type).loading"
              :error="metricState(metric.type).error"
              :filterable="false"
              :value-label="metric.type === 'country' ? countryLabel : undefined"
              @retry="loadData"
            />
          </section>

          <p class="share-scope-note field-hint">{{ t('share.public.scopeNote') }}</p>
        </template>
      </div>
    </main>
  </div>
</template>
