<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { api } from '../api/client'
import type {
  ErrorDetailResponse,
  ErrorDimension,
  ErrorStatus,
  ErrorsQuery,
  ErrorsResponse,
  MetricValue,
} from '../api/types'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import MetricList from '../components/MetricList.vue'
import { t } from '../i18n'
import { errorMessage } from '../lib/errors'
import { errorStatusActions, errorStatusLabel, errorStatusTabs } from '../lib/error-status'
import type { ErrorStatusFilter } from '../lib/error-status'
import { formatBucketLabel, formatDateTime, formatNumber } from '../lib/format'
import { currentRange } from '../lib/range'
import { toast } from '../lib/toast'
import { useSite } from '../lib/useSite'
import { navigate } from '../router'
import { websites } from '../stores/websites'

type DimensionFilterField = 'fingerprint' | 'release' | 'page' | 'browser' | 'environment'
type ActiveFilterField = DimensionFilterField | 'status' | 'search'

interface ActiveFilter {
  field: ActiveFilterField
  value: string
  label: string
}

/** The errors API pages fingerprint groups with limit/offset. */
const PAGE_SIZE = 20

const { id, timezone, detailError: siteError } = useSite()

const loading = ref(true)
const loadError = ref<string | null>(null)
const data = ref<ErrorsResponse | null>(null)
const filters = reactive<Record<DimensionFilterField, string>>({
  fingerprint: '',
  release: '',
  page: '',
  browser: '',
  environment: '',
})
const statusFilter = ref<ErrorStatusFilter>('')
const searchInput = ref('')
const appliedSearch = ref('')
const page = ref(1)
const selectedFingerprint = ref('')
const detail = ref<ErrorDetailResponse | null>(null)
const detailLoading = ref(false)
const detailError = ref<string | null>(null)
const pendingStatuses = reactive<Record<string, boolean>>({})
const statusActionError = ref<string | null>(null)
let requestId = 0
let detailRequestId = 0
let debounceTimer: number | null = null

const statusTabs = computed(() => errorStatusTabs())

const activeFilters = computed<ActiveFilter[]>(() => {
  const out: ActiveFilter[] = []
  if (statusFilter.value) {
    out.push({
      field: 'status',
      value: statusFilter.value,
      label: t('errorsView.filterStatus'),
    })
  }
  if (appliedSearch.value) {
    out.push({ field: 'search', value: appliedSearch.value, label: t('errorsView.filterSearch') })
  }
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
  if (filters.environment) {
    out.push({
      field: 'environment',
      value: filters.environment,
      label: t('errorsView.filterEnvironment'),
    })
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

const hasNextGroups = computed(() => (data.value?.groups.length ?? 0) >= PAGE_SIZE)

function query(): ErrorsQuery {
  const range = currentRange.value
  return {
    startAt: range.startAt,
    endAt: range.endAt,
    fingerprint: filters.fingerprint || undefined,
    release: filters.release || undefined,
    page: filters.page || undefined,
    browser: filters.browser || undefined,
    environment: filters.environment || undefined,
    status: statusFilter.value || undefined,
    search: appliedSearch.value || undefined,
    limit: PAGE_SIZE,
    offset: (page.value - 1) * PAGE_SIZE,
  }
}

function cancelSearchDebounce(): void {
  if (debounceTimer !== null) {
    window.clearTimeout(debounceTimer)
    debounceTimer = null
  }
}

function applySearch(): void {
  cancelSearchDebounce()
  const next = searchInput.value.trim()
  if (next === appliedSearch.value) return
  appliedSearch.value = next
  page.value = 1
  void load()
}

function scheduleSearch(): void {
  cancelSearchDebounce()
  if (searchInput.value.trim() === appliedSearch.value) return
  debounceTimer = window.setTimeout(applySearch, 300)
}

function clearSearch(): void {
  cancelSearchDebounce()
  searchInput.value = ''
  if (!appliedSearch.value) return
  appliedSearch.value = ''
  page.value = 1
  void load()
}

function setStatus(value: ErrorStatusFilter): void {
  if (statusFilter.value === value) return
  statusFilter.value = value
  page.value = 1
  void load()
}

async function load(): Promise<void> {
  const siteId = id.value
  if (!siteId) return
  const current = ++requestId
  loading.value = true
  loadError.value = null
  statusActionError.value = null
  try {
    const response = await api.errors(siteId, query())
    if (current !== requestId) return
    if (response.groups.length === 0 && page.value > 1) {
      // The current page emptied (e.g. a status change removed its last group).
      page.value = Math.max(1, page.value - 1)
      void load()
      return
    }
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
      detail.value = null
      detailError.value = errorMessage(error, 'errorsView.detailLoadFailed')
    }
  } finally {
    if (current === detailRequestId) detailLoading.value = false
  }
}

function clearDetailSelection(): void {
  detailRequestId++
  selectedFingerprint.value = ''
  detail.value = null
  detailError.value = null
  detailLoading.value = false
}

function setFilter(field: DimensionFilterField, value: string): void {
  if (!value) return
  if (filters[field] === value) {
    filters[field] = ''
  } else {
    filters[field] = value
  }
  if (field === 'fingerprint') {
    selectedFingerprint.value = filters.fingerprint
    if (!selectedFingerprint.value) {
      detail.value = null
      detailError.value = null
      detailRequestId++
    }
  }
  page.value = 1
  void load()
  if (field === 'fingerprint' && selectedFingerprint.value) void loadDetail()
}

function removeFilter(filter: ActiveFilter): void {
  if (filter.field === 'status') {
    statusFilter.value = ''
  } else if (filter.field === 'search') {
    cancelSearchDebounce()
    searchInput.value = ''
    appliedSearch.value = ''
  } else if (filter.field === 'fingerprint') {
    filters.fingerprint = ''
    clearDetailSelection()
  } else {
    filters[filter.field] = ''
  }
  page.value = 1
  void load()
}

function clearFilters(): void {
  if (activeFilters.value.length === 0) return
  cancelSearchDebounce()
  filters.fingerprint = ''
  filters.release = ''
  filters.page = ''
  filters.browser = ''
  filters.environment = ''
  statusFilter.value = ''
  searchInput.value = ''
  appliedSearch.value = ''
  clearDetailSelection()
  page.value = 1
  void load()
}

function resetForSite(): void {
  cancelSearchDebounce()
  filters.fingerprint = ''
  filters.release = ''
  filters.page = ''
  filters.browser = ''
  filters.environment = ''
  statusFilter.value = ''
  searchInput.value = ''
  appliedSearch.value = ''
  clearDetailSelection()
  page.value = 1
}

function openGroup(fingerprint: string): void {
  selectedFingerprint.value = fingerprint
  filters.fingerprint = fingerprint
  page.value = 1
  void load()
  void loadDetail()
}

function closeDetail(): void {
  filters.fingerprint = ''
  clearDetailSelection()
  page.value = 1
  void load()
}

function isUpdating(fingerprint: string): boolean {
  return pendingStatuses[fingerprint] === true
}

function applyStatusLocally(fingerprint: string, status: ErrorStatus): void {
  const current = data.value
  if (current) {
    const group = current.groups.find((item) => item.fingerprint === fingerprint)
    if (group) group.status = status
  }
  if (detail.value && detail.value.group.fingerprint === fingerprint) {
    detail.value.group.status = status
  }
}

async function updateStatus(fingerprint: string, status: ErrorStatus): Promise<void> {
  const siteId = id.value
  if (!siteId || isUpdating(fingerprint)) return
  pendingStatuses[fingerprint] = true
  statusActionError.value = null
  try {
    const result = await api.updateErrorStatus(siteId, fingerprint, status)
    if (id.value !== siteId) return
    applyStatusLocally(fingerprint, result.status)
    toast.success(t('errorsView.statusUpdated', { status: errorStatusLabel(result.status) }))
    // Reload with the current filters and offset so a group that no longer
    // matches the active status filter disappears naturally.
    await load()
    if (selectedFingerprint.value === fingerprint) await loadDetail()
  } catch (error) {
    if (id.value !== siteId) return
    const message = errorMessage(error, 'errorsView.statusUpdateFailed')
    statusActionError.value = message
    toast.error(message)
  } finally {
    pendingStatuses[fingerprint] = false
  }
}

function openOccurrenceSession(sessionId: string): void {
  if (!sessionId || !id.value) return
  navigate(`/websites/${id.value}/sessions?session=${encodeURIComponent(sessionId)}`)
}

/** Keeps row buttons from triggering the row-level detail handler. */
function stopBubble(event: Event): void {
  event.stopPropagation()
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
  if (filter.field === 'status') return errorStatusLabel(filter.value as ErrorStatus)
  return filter.value || '—'
}

function previousPage(): void {
  if (page.value <= 1) return
  page.value -= 1
  void load()
}

function nextPage(): void {
  if (!hasNextGroups.value) return
  page.value += 1
  void load()
}

function retrySite(): void {
  if (id.value) void websites.ensure(id.value)
}

watch(searchInput, scheduleSearch)

watch(currentRange, () => {
  page.value = 1
  void load()
  if (selectedFingerprint.value) void loadDetail()
})

watch(id, (value) => {
  if (!value) return
  resetForSite()
  void load()
})

onMounted(() => {
  if (id.value) void load()
})

onBeforeUnmount(() => {
  requestId++
  detailRequestId++
  cancelSearchDebounce()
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
      <div class="list-toolbar errors-toolbar">
        <label class="search-field">
          <span class="sr-only">{{ t('errorsView.searchAria') }}</span>
          <svg
            class="search-icon"
            viewBox="0 0 24 24"
            width="15"
            height="15"
            fill="none"
            stroke="currentColor"
            stroke-width="1.8"
            stroke-linecap="round"
            aria-hidden="true"
          >
            <circle cx="11" cy="11" r="6.5" />
            <path d="M16 16l4.5 4.5" />
          </svg>
          <input
            v-model="searchInput"
            class="input search-input"
            type="search"
            :placeholder="t('errorsView.searchPlaceholder')"
            :aria-label="t('errorsView.searchAria')"
            @keydown.enter.prevent="applySearch"
          />
        </label>
        <div
          class="errors-status-tabs"
          role="tablist"
          :aria-label="t('errorsView.statusFilterAria')"
        >
          <button
            v-for="tab in statusTabs"
            :key="tab.value || 'all'"
            class="errors-status-tab"
            type="button"
            role="tab"
            :aria-selected="statusFilter === tab.value"
            @click="setStatus(tab.value)"
          >
            {{ tab.label }}
          </button>
        </div>
        <button
          v-if="searchInput || appliedSearch"
          class="btn btn-ghost"
          type="button"
          @click="clearSearch"
        >
          {{ t('common.clear') }}
        </button>
      </div>

      <div v-if="activeFilters.length" class="filter-bar">
        <span class="filter-label">{{ t('errorsView.filtersLabel') }}</span>
        <ul class="chip-list">
          <li v-for="filter in activeFilters" :key="`${filter.field}:${filter.value}`" class="chip">
            <span class="chip-field">{{ filter.label }}</span>
            <span class="chip-value">{{ displayValue(filter) }}</span>
            <button
              class="chip-remove"
              type="button"
              :aria-label="t('errorsView.filterRemove', { value: displayValue(filter) })"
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

      <div v-if="statusActionError" class="inline-error" role="alert">
        {{ statusActionError }}
      </div>

      <div v-if="loadError && data" class="inline-error" role="alert">
        {{ loadError }}
        <button class="btn btn-sm" type="button" @click="load">
          {{ t('common.retry') }}
        </button>
      </div>

      <div v-if="loading && !data" class="table-skeleton" aria-hidden="true">
        <div v-for="index in 5" :key="index" class="skeleton skeleton-row" />
      </div>

      <ErrorState v-else-if="loadError && !data" :message="loadError" @retry="load" />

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
                  <th>{{ t('errorsView.colStatus') }}</th>
                  <th>{{ t('errorsView.colActions') }}</th>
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
                  <td>
                    <span class="badge error-status" :class="`error-status--${group.status}`">
                      {{ errorStatusLabel(group.status) }}
                    </span>
                  </td>
                  <td>
                    <div class="error-row-actions" @click="stopBubble" @keydown="stopBubble">
                      <button
                        v-for="action in errorStatusActions(group.status)"
                        :key="action.status"
                        class="btn btn-sm error-action"
                        type="button"
                        :disabled="isUpdating(group.fingerprint)"
                        @click.stop="updateStatus(group.fingerprint, action.status)"
                      >
                        {{ t(action.labelKey) }}
                      </button>
                      <span
                        v-if="isUpdating(group.fingerprint)"
                        class="error-action-busy"
                        role="status"
                      >
                        {{ t('errorsView.statusUpdating') }}
                      </span>
                    </div>
                  </td>
                  <td class="num">{{ formatNumber(group.count) }}</td>
                  <td class="num">{{ formatNumber(group.sessions) }}</td>
                  <td class="num">{{ formatDateTime(group.lastSeen, timezone) }}</td>
                </tr>
              </tbody>
            </table>
          </div>
          <div v-if="page > 1 || hasNextGroups" class="pagination errors-pagination">
            <p class="pagination-info">{{ t('errorsView.pageIndicator', { page }) }}</p>
            <div class="pagination-controls">
              <button
                class="btn btn-sm"
                type="button"
                :disabled="loading || page <= 1"
                @click="previousPage"
              >
                {{ t('components.pagination.prev') }}
              </button>
              <button
                class="btn btn-sm"
                type="button"
                :disabled="loading || !hasNextGroups"
                @click="nextPage"
              >
                {{ t('components.pagination.next') }}
              </button>
            </div>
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
                <dt>{{ t('errorsView.colStatus') }}</dt>
                <dd class="errors-detail-status">
                  <span class="badge error-status" :class="`error-status--${detail.group.status}`">
                    {{ errorStatusLabel(detail.group.status) }}
                  </span>
                  <span
                    v-if="isUpdating(detail.group.fingerprint)"
                    class="error-action-busy"
                    role="status"
                  >
                    {{ t('errorsView.statusUpdating') }}
                  </span>
                </dd>
                <dt>{{ t('errorsView.colActions') }}</dt>
                <dd class="errors-detail-actions">
                  <button
                    v-for="action in errorStatusActions(detail.group.status)"
                    :key="action.status"
                    class="btn btn-sm error-action"
                    type="button"
                    :disabled="isUpdating(detail.group.fingerprint)"
                    @click="updateStatus(detail.group.fingerprint, action.status)"
                  >
                    {{ t(action.labelKey) }}
                  </button>
                </dd>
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
                    <button
                      v-if="occurrence.sessionId"
                      class="btn btn-sm error-occurrence-session"
                      type="button"
                      @click="openOccurrenceSession(occurrence.sessionId)"
                    >
                      {{ t('errorsView.viewSession') }}
                    </button>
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

        <section class="metric-grid errors-metrics" :aria-label="t('errorsView.groupsTitle')">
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
          <MetricList
            :title="t('errorsView.environmentsTitle')"
            :values="dimensionValues(data.environments)"
            :loading="loading"
            @select="setFilter('environment', $event)"
          />
        </section>
      </template>
    </template>
  </div>
</template>

<style scoped>
.errors-toolbar {
  padding-bottom: 10px;
}

.errors-status-tabs {
  display: inline-flex;
  flex-wrap: wrap;
  gap: 2px;
  padding: 2px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--base100);
}

.errors-status-tab {
  padding: 5px 12px;
  border: 0;
  border-radius: 3px;
  background: transparent;
  color: var(--text-muted);
  font-size: 13px;
  font-weight: 600;
  line-height: 1.4;
  cursor: pointer;
  transition:
    background 0.15s ease,
    color 0.15s ease,
    box-shadow 0.15s ease;
}

.errors-status-tab:hover {
  color: var(--text);
}

.errors-status-tab[aria-selected='true'] {
  background: var(--surface);
  color: var(--text);
  box-shadow: 0 1px 2px rgba(0, 0, 0, 0.08);
}

.error-status--unresolved {
  background: var(--danger-soft);
  color: var(--danger);
}

.error-status--resolved {
  background: var(--success-soft);
  color: var(--success);
}

.error-status--ignored {
  background: var(--base100);
  color: var(--text-muted);
}

.error-row-actions,
.errors-detail-actions,
.errors-detail-status {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.error-action {
  height: 26px;
  padding: 0 8px;
  font-size: 12px;
}

.error-action-busy {
  color: var(--text-muted);
  font-size: 12px;
}

.error-occurrence-session {
  margin-left: auto;
}

.errors-pagination {
  padding-top: 12px;
}

.errors-metrics {
  grid-template-columns: repeat(4, minmax(0, 1fr));
}

.errors-metrics :deep(.metric-card:nth-child(n)) {
  grid-column: span 1;
  border-top: 0;
  border-left: 1px solid var(--border);
}

.errors-metrics :deep(.metric-card:nth-child(4n + 1)) {
  border-left: 0;
}

@media (max-width: 900px) {
  .errors-metrics {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .errors-metrics :deep(.metric-card:nth-child(n)) {
    grid-column: span 1;
    border-top: 0;
    border-left: 1px solid var(--border);
  }

  .errors-metrics :deep(.metric-card:nth-child(2n + 1)) {
    border-left: 0;
  }

  .errors-metrics :deep(.metric-card:nth-child(n + 3)) {
    border-top: 1px solid var(--border);
  }
}

@media (max-width: 640px) {
  .errors-metrics {
    grid-template-columns: minmax(0, 1fr);
  }

  .errors-metrics :deep(.metric-card:nth-child(n)) {
    grid-column: span 1;
    border-left: 0;
  }

  .errors-metrics :deep(.metric-card:nth-child(n + 2)) {
    border-top: 1px solid var(--border);
  }
}
</style>
