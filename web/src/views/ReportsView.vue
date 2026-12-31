<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { api } from '../api/client'
import type { Filter, FilterMatch, MetricValue } from '../api/types'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import ExportCsvLink from '../components/ExportCsvLink.vue'
import FilterBuilder from '../components/FilterBuilder.vue'
import SegmentBar from '../components/SegmentBar.vue'
import { t } from '../i18n'
import { errorMessage } from '../lib/errors'
import { formatNumber } from '../lib/format'
import { isFilterableValue } from '../lib/metrics'
import { currentRange } from '../lib/range'
import {
  REPORT_PAGE_SIZE,
  applyReportDeepLinkFilters,
  findReportDimension,
  parseReportType,
  parseReportsQuery,
  reportHasNext,
  reportOffset,
  reportRowFiltered,
  reportsDimensions,
  reportsPath,
  toggleReportFilter,
} from '../lib/reports'
import type { ReportType } from '../lib/reports'
import { useSite } from '../lib/useSite'
import { navigate, useRoute } from '../router'
import { useSiteFilters, useSiteMatch } from '../stores/siteFilters'
import { websites } from '../stores/websites'

const route = useRoute()
const { id, detailError } = useSite()
/** The same filter set the overview uses, so a row filter survives the jump. */
const filters = useSiteFilters(id)
const matchMode = useSiteMatch(id)

const tabs = computed(() => reportsDimensions())
const initialQuery = parseReportsQuery(route.value.query)
const activeType = ref<ReportType>(initialQuery.type)
const dimension = computed(() => findReportDimension(activeType.value))
const dimensionLabel = computed(() => t(dimension.value.labelKey))
const searchPlaceholder = computed(() =>
  t('reports.searchPlaceholder', { dimension: dimensionLabel.value }),
)
const searchAria = computed(() => t('reports.searchAria', { dimension: dimensionLabel.value }))

// `?filter=field:op:value` is applied to the shared filters when the page opens.
const appliedFilterParam = ref(route.value.query.filter ?? '')
if (initialQuery.filters.length > 0) {
  filters.value = applyReportDeepLinkFilters(filters.value, initialQuery.filters)
}

const searchInput = ref('')
const appliedSearch = ref('')
const page = ref(1)
const rows = ref<MetricValue[]>([])
const loading = ref(true)
const error = ref<string | null>(null)

let requestId = 0
let debounceTimer: number | null = null

const hasNext = computed(() => reportHasNext(rows.value.length, REPORT_PAGE_SIZE))
const hasActiveQuery = computed(() => filters.value.length > 0 || appliedSearch.value !== '')
const exportHref = computed(() => {
  const siteId = id.value
  if (!siteId) return ''
  const range = currentRange.value
  return api.aggregateExportPath(siteId, {
    report: 'metrics',
    type: activeType.value,
    startAt: range.startAt,
    endAt: range.endAt,
    filters: filters.value,
    match: matchMode.value,
    search: appliedSearch.value || undefined,
  })
})
const emptyTitle = computed(() =>
  hasActiveQuery.value ? t('reports.empty.filteredTitle') : t('reports.empty.title'),
)
const emptyDescription = computed(() =>
  hasActiveQuery.value ? t('reports.empty.filteredDescription') : t('reports.empty.description'),
)

function cancelDebounce(): void {
  if (debounceTimer !== null) {
    window.clearTimeout(debounceTimer)
    debounceTimer = null
  }
}

async function load(): Promise<void> {
  const siteId = id.value
  if (!siteId) return
  const current = ++requestId
  loading.value = true
  error.value = null
  rows.value = []
  const range = currentRange.value
  const target = dimension.value
  try {
    const response = await api.metrics(siteId, target.type, {
      startAt: range.startAt,
      endAt: range.endAt,
      filters: filters.value,
      match: matchMode.value,
      limit: REPORT_PAGE_SIZE,
      offset: reportOffset(page.value, REPORT_PAGE_SIZE),
      search: appliedSearch.value || undefined,
    })
    if (current !== requestId) return
    const values = Array.isArray(response.values) ? response.values : []
    if (values.length === 0 && page.value > 1) {
      // The metrics response has no total. When a full page was actually the
      // last one, step back instead of stranding the user on an empty table.
      page.value -= 1
      void load()
      return
    }
    rows.value = values
  } catch (err) {
    if (current !== requestId) return
    error.value = errorMessage(err, 'reports.loadFailed')
  } finally {
    if (current === requestId) loading.value = false
  }
}

function resetSearch(): void {
  cancelDebounce()
  appliedSearch.value = ''
  searchInput.value = ''
}

function applySearch(): void {
  cancelDebounce()
  const next = searchInput.value.trim()
  if (next === appliedSearch.value && page.value === 1) return
  appliedSearch.value = next
  page.value = 1
  void load()
}

function scheduleSearch(): void {
  if (searchInput.value.trim() === appliedSearch.value) return
  cancelDebounce()
  debounceTimer = window.setTimeout(applySearch, 300)
}

function clearSearch(): void {
  cancelDebounce()
  if (searchInput.value === '' && appliedSearch.value === '') return
  searchInput.value = ''
  if (appliedSearch.value === '') return
  appliedSearch.value = ''
  page.value = 1
  void load()
}

function selectDimension(type: ReportType): void {
  if (type === activeType.value) return
  const filterParam = route.value.query.filter
  activeType.value = type
  resetSearch()
  page.value = 1
  if (id.value) {
    // Replace so toggling dimensions does not flood the browser history; the
    // deep-linked filter parameter is carried across.
    navigate(reportsPath(id.value, type, filterParam), { replace: true })
  }
  void load()
}

function previousPage(): void {
  if (page.value <= 1) return
  page.value -= 1
  void load()
}

function nextPage(): void {
  if (!hasNext.value) return
  page.value += 1
  void load()
}

function rowFilterable(value: string): boolean {
  return isFilterableValue(value)
}

function isFilteredRow(value: string): boolean {
  return reportRowFiltered(filters.value, dimension.value, value)
}

function rowTitle(row: MetricValue): string {
  if (!rowFilterable(row.value)) {
    return t('components.metric.valueMeta', {
      value: row.value,
      count: row.count,
      visitors: row.visitors,
    })
  }
  return isFilteredRow(row.value)
    ? t('reports.removeFilter', { value: row.value })
    : t('reports.filterBy', { value: row.value })
}

function toggleRow(value: string): void {
  if (!rowFilterable(value)) return
  filters.value = toggleReportFilter(filters.value, dimension.value, value)
  page.value = 1
  void load()
}

function updateFilters(next: Filter[]): void {
  filters.value = next
  page.value = 1
  void load()
}

function updateMatch(next: FilterMatch): void {
  matchMode.value = next
  page.value = 1
  void load()
}

function applySegment(next: Filter[], nextMatch: FilterMatch): void {
  filters.value = [...next]
  matchMode.value = nextMatch
  page.value = 1
  void load()
}

function clearAllQuery(): void {
  cancelDebounce()
  appliedSearch.value = ''
  searchInput.value = ''
  filters.value = []
  page.value = 1
  // Drop a stale deep-link filter so a reload does not bring cleared filters back.
  if (id.value && route.value.query.filter !== undefined) {
    navigate(reportsPath(id.value, activeType.value), { replace: true })
  }
  void load()
}

function retrySite(): void {
  if (!id.value) return
  void websites.ensure(id.value).then(() => load())
}

watch(searchInput, scheduleSearch)

watch(currentRange, () => {
  page.value = 1
  void load()
})

watch(id, (value) => {
  if (!value) return
  const nextQuery = parseReportsQuery(route.value.query)
  activeType.value = nextQuery.type
  appliedFilterParam.value = route.value.query.filter ?? ''
  if (nextQuery.filters.length > 0) {
    filters.value = applyReportDeepLinkFilters(filters.value, nextQuery.filters)
  }
  resetSearch()
  page.value = 1
  void load()
})

// An edited address bar or a link opened while this page is already mounted
// updates the dimension without remounting the view.
watch(
  () => route.value.query.type,
  (raw) => {
    const next = parseReportType(raw)
    if (next === activeType.value) return
    activeType.value = next
    resetSearch()
    page.value = 1
    void load()
  },
)

watch(
  () => route.value.query.filter,
  (raw) => {
    const next = raw ?? ''
    if (next === appliedFilterParam.value) return
    appliedFilterParam.value = next
    if (!next) return
    const parsed = parseReportsQuery({ filter: next }).filters
    if (parsed.length === 0) return
    filters.value = applyReportDeepLinkFilters(filters.value, parsed)
    page.value = 1
    void load()
  },
)

onMounted(() => {
  if (id.value) void load()
})

onBeforeUnmount(() => {
  requestId++
  cancelDebounce()
})
</script>

<template>
  <div class="page reports-page">
    <ErrorState
      v-if="detailError && !loading && rows.length === 0 && !error"
      :title="t('reports.siteLoadFailed')"
      :message="detailError"
      @retry="retrySite"
    />

    <template v-else>
      <header class="reports-head">
        <div class="reports-head-text">
          <h2 class="section-title">{{ t('reports.title') }}</h2>
          <p class="reports-description">{{ t('reports.description') }}</p>
        </div>
        <div class="reports-head-actions">
          <ExportCsvLink :href="exportHref" />
        </div>
      </header>

      <div class="reports-tabs" role="tablist" :aria-label="t('reports.tabsAria')">
        <button
          v-for="tab in tabs"
          :key="tab.type"
          class="reports-tab"
          type="button"
          role="tab"
          :class="{ 'is-active': tab.type === activeType }"
          :aria-selected="tab.type === activeType"
          :data-type="tab.type"
          @click="selectDimension(tab.type)"
        >
          {{ tab.label }}
        </button>
      </div>

      <SegmentBar :website-id="id" :filters="filters" :match="matchMode" @apply="applySegment" />
      <FilterBuilder
        :filters="filters"
        :match="matchMode"
        @update:filters="updateFilters"
        @update:match="updateMatch"
      />

      <div class="list-toolbar reports-toolbar">
        <label class="search-field">
          <span class="sr-only">{{ searchAria }}</span>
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
            class="input search-input reports-search"
            type="search"
            :placeholder="searchPlaceholder"
            :aria-label="searchAria"
            @keydown.enter.prevent="applySearch"
          />
        </label>
        <button
          v-if="searchInput || appliedSearch"
          class="btn btn-ghost reports-clear-search"
          type="button"
          :aria-label="t('reports.clearSearch')"
          @click="clearSearch"
        >
          {{ t('common.clear') }}
        </button>
        <button
          v-if="filters.length > 0"
          class="btn btn-ghost reports-clear-all"
          type="button"
          @click="clearAllQuery"
        >
          {{ t('reports.clearAll') }}
        </button>
      </div>

      <section class="list-section reports-section">
        <header class="list-header">
          <h2 class="section-title">{{ dimensionLabel }}</h2>
          <span class="section-meta">{{ t('reports.sortedByPageviews') }}</span>
        </header>

        <div v-if="loading" class="table-skeleton reports-skeleton" aria-hidden="true">
          <div v-for="index in 6" :key="index" class="skeleton skeleton-row" />
        </div>

        <ErrorState v-else-if="error" :message="error" @retry="load" />

        <EmptyState
          v-else-if="rows.length === 0"
          :title="emptyTitle"
          :description="emptyDescription"
        >
          <button
            v-if="hasActiveQuery"
            class="btn btn-sm reports-empty-clear"
            type="button"
            @click="clearAllQuery"
          >
            {{ t('reports.empty.clearFilters') }}
          </button>
        </EmptyState>

        <template v-else>
          <div class="table-scroll">
            <table class="data-table reports-table">
              <thead>
                <tr>
                  <th>{{ t('reports.col.value') }}</th>
                  <th class="reports-col-number">{{ t('components.metric.pageviews') }}</th>
                  <th class="reports-col-number">{{ t('components.metric.visitors') }}</th>
                </tr>
              </thead>
              <tbody>
                <tr
                  v-for="row in rows"
                  :key="row.value"
                  class="reports-row"
                  :class="{
                    'clickable-row': rowFilterable(row.value),
                    'is-filtered': isFilteredRow(row.value),
                  }"
                  :data-value="row.value"
                  :data-filterable="rowFilterable(row.value) ? 'true' : 'false'"
                  :tabindex="rowFilterable(row.value) ? 0 : undefined"
                  :role="rowFilterable(row.value) ? 'button' : undefined"
                  :title="rowTitle(row)"
                  @click="toggleRow(row.value)"
                  @keydown.enter.prevent="toggleRow(row.value)"
                  @keydown.space.prevent="toggleRow(row.value)"
                >
                  <td class="reports-cell-value">
                    <span class="reports-value">{{ row.value }}</span>
                  </td>
                  <td class="num reports-cell-pageviews">{{ formatNumber(row.count) }}</td>
                  <td class="num reports-cell-visitors">{{ formatNumber(row.visitors) }}</td>
                </tr>
              </tbody>
            </table>
          </div>

          <div class="pagination reports-pagination">
            <p class="pagination-info">{{ t('reports.pageIndicator', { page }) }}</p>
            <div class="pagination-controls">
              <button
                class="btn btn-sm reports-prev"
                type="button"
                :disabled="page <= 1"
                @click="previousPage"
              >
                {{ t('components.pagination.prev') }}
              </button>
              <button
                class="btn btn-sm reports-next"
                type="button"
                :disabled="!hasNext"
                @click="nextPage"
              >
                {{ t('components.pagination.next') }}
              </button>
            </div>
          </div>
        </template>
      </section>
    </template>
  </div>
</template>

<style scoped>
.reports-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  padding: 4px 0 14px;
}

.reports-head-text {
  min-width: 0;
}

.reports-head-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.reports-description {
  max-width: 720px;
  margin: 4px 0 0;
  color: var(--text-muted);
  font-size: 13px;
}

.reports-tabs {
  display: inline-flex;
  flex-wrap: wrap;
  gap: 2px;
  margin: 0 0 12px;
  padding: 2px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--base100);
}

.reports-tab {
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

.reports-tab:hover {
  color: var(--text);
}

.reports-tab[aria-selected='true'] {
  background: var(--surface);
  color: var(--text);
  box-shadow: 0 1px 2px rgba(0, 0, 0, 0.08);
}

.reports-toolbar {
  padding-top: 0;
}

.reports-col-number {
  width: 140px;
}

.reports-cell-value {
  max-width: 620px;
  word-break: break-word;
}

.reports-row.is-filtered td {
  background: var(--primary-soft);
}

.reports-row.is-filtered:hover td {
  background: var(--primary-soft);
}

.reports-pagination {
  justify-content: flex-end;
}

@media (max-width: 640px) {
  .reports-col-number {
    width: 100px;
  }

  .reports-description {
    font-size: 12px;
  }
}
</style>
