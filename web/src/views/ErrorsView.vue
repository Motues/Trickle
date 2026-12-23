<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { api } from '../api/client'
import type {
  AnalyticsQuery,
  ErrorDetailResponse,
  ErrorDimension,
  ErrorsResponse,
  MetricValue,
} from '../api/types'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import MetricList from '../components/MetricList.vue'
import { t } from '../i18n'
import { errorMessage } from '../lib/errors'
import { formatBucketLabel, formatDateTime, formatNumber } from '../lib/format'
import { currentRange } from '../lib/range'
import { useSite } from '../lib/useSite'
import { websites } from '../stores/websites'

interface ActiveFilter {
  field: 'fingerprint' | 'release' | 'page' | 'browser'
  value: string
  label: string
}

const { id, timezone, detailError: siteError } = useSite()

const loading = ref(true)
const loadError = ref<string | null>(null)
const data = ref<ErrorsResponse | null>(null)
const filters = reactive({
  fingerprint: '',
  release: '',
  page: '',
  browser: '',
})
const selectedFingerprint = ref('')
const detail = ref<ErrorDetailResponse | null>(null)
const detailLoading = ref(false)
const detailError = ref<string | null>(null)
let requestId = 0
let detailRequestId = 0

const activeFilters = computed<ActiveFilter[]>(() => {
  const out: ActiveFilter[] = []
  if (filters.fingerprint) {
    out.push({
      field: 'fingerprint',
      value: filters.fingerprint,
      label: t('errorsView.filterFingerprint'),
    })
  }
  if (filters.release) {
    out.push({ field: 'release', value: filters.release, label: t('errorsView.filterRelease') })
  }
  if (filters.page) {
    out.push({ field: 'page', value: filters.page, label: t('errorsView.filterPage') })
  }
  if (filters.browser) {
    out.push({ field: 'browser', value: filters.browser, label: t('errorsView.filterBrowser') })
  }
  return out
})

const maxSeries = computed(() => {
  const series = data.value?.series ?? []
  return Math.max(1, ...series.map((point) => point.count))
})

const seriesPoints = computed(() => {
  const current = data.value
  if (!current) return []
  return current.series.map((point) => ({
    ...point,
    percent: Math.round((point.count / maxSeries.value) * 100),
    label: formatBucketLabel(point.t, current.range.unit, timezone.value, true),
  }))
})

function query(): AnalyticsQuery & {
  fingerprint?: string
  release?: string
  page?: string
  browser?: string
} {
  const range = currentRange.value
  return {
    startAt: range.startAt,
    endAt: range.endAt,
    fingerprint: filters.fingerprint || undefined,
    release: filters.release || undefined,
    page: filters.page || undefined,
    browser: filters.browser || undefined,
  }
}

async function load(): Promise<void> {
  const siteId = id.value
  if (!siteId) return
  const current = ++requestId
  loading.value = true
  loadError.value = null
  try {
    const response = await api.errors(siteId, query())
    if (current !== requestId) return
    data.value = response
  } catch (error) {
    if (current === requestId) loadError.value = errorMessage(error, 'errorsView.loadFailed')
  } finally {
    if (current === requestId) loading.value = false
  }
}

async function loadDetail(): Promise<void> {
  const siteId = id.value
  const fingerprint = selectedFingerprint.value
  if (!siteId || !fingerprint) {
    detail.value = null
    detailError.value = null
    return
  }
  const current = ++detailRequestId
  detailLoading.value = true
  detailError.value = null
  const range = currentRange.value
  try {
    const response = await api.errorDetail(siteId, fingerprint, {
      startAt: range.startAt,
      endAt: range.endAt,
    })
    if (current !== detailRequestId) return
    detail.value = response
  } catch (error) {
    if (current === detailRequestId) {
      detailError.value = errorMessage(error, 'errorsView.detailLoadFailed')
    }
  } finally {
    if (current === detailRequestId) detailLoading.value = false
  }
}

function setFilter(field: ActiveFilter['field'], value: string): void {
  if (!value) return
  if (filters[field] === value) {
    filters[field] = ''
  } else {
    filters[field] = value
  }
  if (field === 'fingerprint') {
    selectedFingerprint.value = filters.fingerprint
  }
  void load()
  if (field === 'fingerprint' && selectedFingerprint.value) void loadDetail()
}

function removeFilter(filter: ActiveFilter): void {
  filters[filter.field] = ''
  if (filter.field === 'fingerprint') {
    selectedFingerprint.value = ''
    detail.value = null
  }
  void load()
}

function clearFilters(): void {
  if (activeFilters.value.length === 0) return
  filters.fingerprint = ''
  filters.release = ''
  filters.page = ''
  filters.browser = ''
  selectedFingerprint.value = ''
  detail.value = null
  void load()
}

function openGroup(fingerprint: string): void {
  selectedFingerprint.value = fingerprint
  filters.fingerprint = fingerprint
  void load()
  void loadDetail()
}

function closeDetail(): void {
  selectedFingerprint.value = ''
  filters.fingerprint = ''
  detail.value = null
  detailError.value = null
  void load()
}

function dimensionValues(values: ErrorDimension[]): MetricValue[] {
  return values.map((item) => ({
    value: item.value,
    count: item.count,
    visitors: item.sessions,
  }))
}

function displayValue(filter: ActiveFilter): string {
  if (filter.field === 'fingerprint') return filter.value.slice(0, 12) + '…'
  return filter.value || '—'
}

function retrySite(): void {
  if (id.value) void websites.ensure(id.value)
}

watch(currentRange, () => {
  void load()
  if (selectedFingerprint.value) void loadDetail()
})

watch(id, (value) => {
  if (!value) return
  filters.fingerprint = ''
  filters.release = ''
  filters.page = ''
  filters.browser = ''
  selectedFingerprint.value = ''
  detail.value = null
  void load()
})

onMounted(() => {
  if (id.value) void load()
})

onBeforeUnmount(() => {
  requestId++
  detailRequestId++
})
</script>

<template>
  <div class="page errors-view">
    <ErrorState
      v-if="siteError && !data && !loading"
      :title="t('sites.loadTitle')"
      :message="siteError"
      @retry="retrySite"
    />

    <template v-else>
      <div v-if="activeFilters.length" class="filter-bar">
        <span class="filter-label">{{ t('errorsView.filtersLabel') }}</span>
        <ul class="chip-list">
          <li v-for="filter in activeFilters" :key="`${filter.field}:${filter.value}`" class="chip">
            <span class="chip-field">{{ filter.label }}</span>
            <span class="chip-value">{{ displayValue(filter) }}</span>
            <button
              class="chip-remove"
              type="button"
              :aria-label="t('errorsView.filterRemove', { value: filter.value })"
              @click="removeFilter(filter)"
            >
              ×
            </button>
          </li>
        </ul>
        <button class="btn btn-ghost btn-sm" type="button" @click="clearFilters">
          {{ t('errorsView.clearFilters') }}
        </button>
      </div>

      <ErrorState v-if="loadError && !data" :message="loadError" @retry="load" />

      <EmptyState
        v-else-if="data && data.total === 0 && activeFilters.length === 0"
        :title="t('errorsView.emptyTitle')"
        :description="t('errorsView.emptyDescription')"
      />

      <template v-else-if="data">
        <section class="kpi-grid errors-kpis" :aria-label="t('errorsView.total')">
          <div class="kpi">
            <p class="kpi-label">{{ t('errorsView.total') }}</p>
            <p class="kpi-value num">{{ formatNumber(data.total) }}</p>
          </div>
          <div class="kpi">
            <p class="kpi-label">{{ t('errorsView.sessions') }}</p>
            <p class="kpi-value num">{{ formatNumber(data.sessions) }}</p>
          </div>
        </section>

        <section class="chart-section">
          <div class="section-head">
            <h2 class="section-title">{{ t('errorsView.trendTitle') }}</h2>
          </div>
          <div
            v-if="seriesPoints.length"
            class="error-trend"
            role="img"
            :aria-label="t('errorsView.chartAria', { count: seriesPoints.length })"
          >
            <div
              v-for="point in seriesPoints"
              :key="point.t"
              class="error-trend-col"
              :title="`${point.label}: ${t('errorsView.countValue', { count: point.count })}`"
            >
              <div class="error-trend-bar" :style="{ height: `${point.percent}%` }" />
            </div>
          </div>
        </section>

        <section class="list-section errors-groups">
          <header class="list-header">
            <h2 class="section-title">{{ t('errorsView.groupsTitle') }}</h2>
            <span class="section-meta">
              {{ t('errorsView.groupsMeta', { count: data.groups.length }) }}
            </span>
          </header>
          <p v-if="data.groups.length === 0" class="field-hint">
            {{ t('errorsView.groupsEmpty') }}
          </p>
          <div v-else class="table-scroll">
            <table class="data-table">
              <thead>
                <tr>
                  <th>{{ t('errorsView.colFingerprint') }}</th>
                  <th>{{ t('errorsView.colMessage') }}</th>
                  <th>{{ t('errorsView.colCount') }}</th>
                  <th>{{ t('errorsView.colSessions') }}</th>
                  <th>{{ t('errorsView.colLastSeen') }}</th>
                </tr>
              </thead>
              <tbody>
                <tr
                  v-for="group in data.groups"
                  :key="group.fingerprint"
                  class="clickable-row"
                  :class="{ 'is-selected': selectedFingerprint === group.fingerprint }"
                  tabindex="0"
                  role="button"
                  @click="openGroup(group.fingerprint)"
                  @keydown.enter.prevent="openGroup(group.fingerprint)"
                  @keydown.space.prevent="openGroup(group.fingerprint)"
                >
                  <td>
                    <code class="mono">{{ group.fingerprint.slice(0, 12) }}</code>
                  </td>
                  <td>
                    <span class="error-group-name">{{ group.name }}</span>
                    <span class="error-group-message">{{ group.message }}</span>
                    <span v-if="group.release" class="error-group-release">
                      {{ group.release }}
                    </span>
                  </td>
                  <td class="num">{{ formatNumber(group.count) }}</td>
                  <td class="num">{{ formatNumber(group.sessions) }}</td>
                  <td class="num">{{ formatDateTime(group.lastSeen, timezone) }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </section>

        <section
          v-if="selectedFingerprint"
          class="settings-section errors-detail"
          :aria-label="t('errorsView.detailTitle')"
        >
          <header class="settings-head">
            <div>
              <h2 class="section-title">{{ t('errorsView.detailTitle') }}</h2>
              <p class="field-hint">
                {{ t('errorsView.detailFingerprint') }}:
                <code class="mono">{{ selectedFingerprint }}</code>
              </p>
            </div>
            <button class="btn btn-sm" type="button" @click="closeDetail">
              {{ t('errorsView.detailClose') }}
            </button>
          </header>
          <div class="settings-body">
            <div v-if="detailLoading && !detail" class="settings-loading">
              <div class="skeleton chart-skeleton" />
            </div>
            <ErrorState
              v-else-if="detailError && !detail"
              :message="detailError"
              @retry="loadDetail"
            />
            <template v-else-if="detail">
              <dl class="errors-detail-meta">
                <dt>{{ t('errorsView.colCount') }}</dt>
                <dd class="num">{{ formatNumber(detail.group.count) }}</dd>
                <dt>{{ t('errorsView.colSessions') }}</dt>
                <dd class="num">{{ formatNumber(detail.group.sessions) }}</dd>
                <dt>{{ t('errorsView.detailFirstSeen') }}</dt>
                <dd>{{ formatDateTime(detail.group.firstSeen, timezone) }}</dd>
                <dt>{{ t('errorsView.detailLastSeen') }}</dt>
                <dd>{{ formatDateTime(detail.group.lastSeen, timezone) }}</dd>
                <dt>{{ t('errorsView.detailMessage') }}</dt>
                <dd>{{ detail.group.message || '—' }}</dd>
              </dl>
              <h3 class="field-label">{{ t('errorsView.detailOccurrences') }}</h3>
              <p v-if="detail.occurrences.length === 0" class="field-hint">
                {{ t('errorsView.detailNoOccurrences') }}
              </p>
              <ul v-else class="error-occurrence-list">
                <li
                  v-for="occurrence in detail.occurrences"
                  :key="occurrence.id"
                  class="error-occurrence"
                >
                  <div class="error-occurrence-head">
                    <strong class="num">{{
                      formatDateTime(occurrence.createdAt, timezone)
                    }}</strong>
                    <span class="badge badge-muted">
                      {{
                        occurrence.handled
                          ? t('errorsView.detailHandled')
                          : t('errorsView.detailUnhandled')
                      }}
                    </span>
                    <code v-if="occurrence.page">{{ occurrence.page }}</code>
                    <span v-if="occurrence.release">{{ occurrence.release }}</span>
                  </div>
                  <p class="error-occurrence-message">{{ occurrence.message }}</p>
                  <p class="field-hint error-occurrence-meta">
                    <span v-if="occurrence.browser">{{ occurrence.browser }}</span>
                    <span v-if="occurrence.os">{{ occurrence.os }}</span>
                    <span v-if="occurrence.device">{{ occurrence.device }}</span>
                    <span v-if="occurrence.country">{{ occurrence.country }}</span>
                    <span v-if="occurrence.environment">{{ occurrence.environment }}</span>
                  </p>
                  <details v-if="occurrence.stack">
                    <summary>{{ t('errorsView.detailStack') }}</summary>
                    <pre class="code-block error-stack">{{ occurrence.stack }}</pre>
                  </details>
                  <p v-if="occurrence.tags && occurrence.tags !== '{}'" class="field-hint">
                    {{ t('errorsView.detailTags') }}:
                    <code class="mono">{{ occurrence.tags }}</code>
                  </p>
                </li>
              </ul>
            </template>
          </div>
        </section>

        <section class="metric-grid metric-grid-3" :aria-label="t('errorsView.groupsTitle')">
          <MetricList
            :title="t('errorsView.releasesTitle')"
            :values="dimensionValues(data.releases)"
            :loading="loading"
            @select="setFilter('release', $event)"
          />
          <MetricList
            :title="t('errorsView.pagesTitle')"
            :values="dimensionValues(data.pages)"
            :loading="loading"
            @select="setFilter('page', $event)"
          />
          <MetricList
            :title="t('errorsView.browsersTitle')"
            :values="dimensionValues(data.browsers)"
            :loading="loading"
            @select="setFilter('browser', $event)"
          />
        </section>
      </template>
    </template>
  </div>
</template>
