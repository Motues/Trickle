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
import { useSite } from '../lib/useSite'
import {
  UTM_PAGE_SIZE,
  UTM_DIMENSIONS,
  findUtmDimension,
  utmDimensions,
  utmFilter,
  utmHasNext,
  utmOffset,
} from '../lib/utm'
import type { UtmType } from '../lib/utm'
import { navigate } from '../router'
import { useSiteFilters, useSiteMatch } from '../stores/siteFilters'
import { websites } from '../stores/websites'

const { id, detailError } = useSite()
/** The same filter set the overview uses, so a row filter survives the jump. */
const filters = useSiteFilters(id)
const matchMode = useSiteMatch(id)

const tabs = computed(() => utmDimensions())
const activeType = ref<UtmType>(UTM_DIMENSIONS[0].type)
const dimension = computed(() => findUtmDimension(activeType.value))
const dimensionLabel = computed(() => t(dimension.value.labelKey))
const searchPlaceholder = computed(() =>
  t('utm.searchPlaceholder', { dimension: dimensionLabel.value }),
)
const searchAria = computed(() => t('utm.searchAria', { dimension: dimensionLabel.value }))

const searchInput = ref('')
const appliedSearch = ref('')
const page = ref(1)
const rows = ref<MetricValue[]>([])
const loading = ref(true)
const error = ref<string | null>(null)

let requestId = 0
let debounceTimer: number | null = null

const hasNext = computed(() => utmHasNext(rows.value.length, UTM_PAGE_SIZE))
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
  hasActiveQuery.value ? t('utm.empty.filteredTitle') : t('utm.empty.title'),
)
const emptyDescription = computed(() =>
  hasActiveQuery.value ? t('utm.empty.filteredDescription') : t('utm.empty.description'),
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
      limit: UTM_PAGE_SIZE,
      offset: utmOffset(page.value, UTM_PAGE_SIZE),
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
    error.value = errorMessage(err, 'utm.loadFailed')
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

function selectDimension(type: UtmType): void {
  if (type === activeType.value) return
  activeType.value = type
  resetSearch()
  page.value = 1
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
  return filters.value.some(
    (filter) =>
      filter.field === dimension.value.filterField && filter.op === 'eq' && filter.value === value,
  )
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
    ? t('utm.removeFilter', { value: row.value })
    : t('utm.filterBy', { value: row.value })
}

function toggleRow(value: string): void {
  if (!rowFilterable(value)) return
  const target = dimension.value
  const current = filters.value
  const active = isFilteredRow(value)
  filters.value = active
    ? current.filter(
        (filter) =>
          !(filter.field === target.filterField && filter.op === 'eq' && filter.value === value),
      )
    : [...current, utmFilter(target, value)]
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
  void load()
}

function openOverview(): void {
  if (!id.value) return
  // The shared store keeps the active filters for the same site.
  navigate(`/websites/${id.value}`)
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
  resetSearch()
  page.value = 1
  void load()
})

onMounted(() => {
  if (id.value) void load()
})

onBeforeUnmount(() => {
  requestId++
  cancelDebounce()
})
</script>

<template>
  <div class="page utm-page">
    <ErrorState
      v-if="detailError && !loading && rows.length === 0 && !error"
      :title="t('utm.siteLoadFailed')"
      :message="detailError"
      @retry="retrySite"
    />

    <template v-else>
      <header class="utm-head">
        <div class="utm-head-text">
          <h2 class="section-title">{{ t('utm.title') }}</h2>
          <p class="utm-description">{{ t('utm.description') }}</p>
        </div>
        <div class="utm-head-actions">
          <ExportCsvLink :href="exportHref" />
          <button
            class="btn btn-sm utm-overview-link"
            type="button"
            :title="t('utm.viewInOverviewHint')"
            @click="openOverview"
          >
            {{ t('utm.viewInOverview') }}
          </button>
        </div>
      </header>

      <SegmentBar :website-id="id" :filters="filters" :match="matchMode" @apply="applySegment" />
      <FilterBuilder
        :filters="filters"
        :match="matchMode"
        @update:filters="updateFilters"
        @update:match="updateMatch"
      />

      <div class="utm-tabs" role="tablist" :aria-label="t('utm.tabsAria')">
        <button
          v-for="tab in tabs"
          :key="tab.type"
          class="utm-tab"
          type="button"
          role="tab"
          :class="{ 'is-active': tab.type === activeType, 'utm-tab-click': tab.group === 'click' }"
          :aria-selected="tab.type === activeType"
          :data-type="tab.type"
          :data-group="tab.group"
          @click="selectDimension(tab.type)"
        >
          {{ tab.label }}
        </button>
      </div>

      <div class="list-toolbar utm-toolbar">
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
            class="input search-input utm-search"
            type="search"
            :placeholder="searchPlaceholder"
            :aria-label="searchAria"
            @keydown.enter.prevent="applySearch"
          />
        </label>
        <button
          v-if="searchInput || appliedSearch"
          class="btn btn-ghost utm-clear-search"
          type="button"
          :aria-label="t('utm.clearSearch')"
          @click="clearSearch"
        >
          {{ t('common.clear') }}
        </button>
      </div>

      <section class="list-section utm-section">
        <header class="list-header">
          <h2 class="section-title">{{ dimensionLabel }}</h2>
          <span class="section-meta">{{ t('utm.sortedByPageviews') }}</span>
        </header>

        <div v-if="loading" class="table-skeleton utm-skeleton" aria-hidden="true">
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
            class="btn btn-sm utm-empty-clear"
            type="button"
            @click="clearAllQuery"
          >
            {{ t('utm.empty.clearFilters') }}
          </button>
        </EmptyState>

        <template v-else>
          <div class="table-scroll">
            <table class="data-table utm-table">
              <thead>
                <tr>
                  <th>{{ t('utm.col.value') }}</th>
                  <th class="utm-col-number">{{ t('components.metric.pageviews') }}</th>
                  <th class="utm-col-number">{{ t('components.metric.visitors') }}</th>
                </tr>
              </thead>
              <tbody>
                <tr
                  v-for="row in rows"
                  :key="row.value"
                  class="utm-row"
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
                  <td class="utm-cell-value">
                    <span class="utm-value">{{ row.value }}</span>
                  </td>
                  <td class="num utm-cell-pageviews">{{ formatNumber(row.count) }}</td>
                  <td class="num utm-cell-visitors">{{ formatNumber(row.visitors) }}</td>
                </tr>
              </tbody>
            </table>
          </div>

          <div class="pagination utm-pagination">
            <p class="pagination-info">{{ t('utm.pageIndicator', { page }) }}</p>
            <div class="pagination-controls">
              <button
                class="btn btn-sm utm-prev"
                type="button"
                :disabled="page <= 1"
                @click="previousPage"
              >
                {{ t('components.pagination.prev') }}
              </button>
              <button
                class="btn btn-sm utm-next"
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
.utm-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  padding: 4px 0 14px;
}

.utm-head-text {
  min-width: 0;
}

.utm-head-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.utm-description {
  max-width: 720px;
  margin: 4px 0 0;
  color: var(--text-muted);
  font-size: 13px;
}

.utm-tabs {
  display: inline-flex;
  flex-wrap: wrap;
  gap: 2px;
  margin: 2px 0 12px;
  padding: 2px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--base100);
}

.utm-tab {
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

.utm-tab:hover {
  color: var(--text);
}

.utm-tab[aria-selected='true'] {
  background: var(--surface);
  color: var(--text);
  box-shadow: 0 1px 2px rgba(0, 0, 0, 0.08);
}

.utm-tab-click {
  color: var(--text-subtle);
}

.utm-tab[data-type='gclid'] {
  position: relative;
  margin-left: 8px;
}

.utm-tab[data-type='gclid']::before {
  position: absolute;
  top: 20%;
  bottom: 20%;
  left: -5px;
  width: 1px;
  background: var(--border);
  content: '';
}

.utm-toolbar {
  padding-top: 0;
}

.utm-col-number {
  width: 140px;
}

.utm-cell-value {
  max-width: 620px;
  word-break: break-word;
}

.utm-row.is-filtered td {
  background: var(--primary-soft);
}

.utm-row.is-filtered:hover td {
  background: var(--primary-soft);
}

.utm-pagination {
  justify-content: flex-end;
}

@media (max-width: 640px) {
  .utm-col-number {
    width: 100px;
  }

  .utm-description {
    font-size: 12px;
  }
}
</style>
