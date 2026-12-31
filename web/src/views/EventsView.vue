<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { api } from '../api/client'
import type { EventRecord, Filter, FilterMatch, PropertyKey } from '../api/types'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import FilterBuilder from '../components/FilterBuilder.vue'
import OverlayPanel from '../components/OverlayPanel.vue'
import PaginationBar from '../components/PaginationBar.vue'
import PropertyAnalysisPanel from '../components/PropertyAnalysisPanel.vue'
import SegmentBar from '../components/SegmentBar.vue'
import { t } from '../i18n'
import { errorMessage } from '../lib/errors'
import { formatDateTime, formatDateTimeShort, formatEventTime, formatNumber } from '../lib/format'
import { currentRange } from '../lib/range'
import { useSite } from '../lib/useSite'
import { formatVitalValue } from '../lib/vitals'
import { useSiteFilters, useSiteMatch } from '../stores/siteFilters'
import { websites } from '../stores/websites'

const { id, timezone, detailError } = useSite()
const filters = useSiteFilters(id)
const matchMode = useSiteMatch(id)

const searchInput = ref('')
const eventInput = ref('')
const appliedSearch = ref('')
const appliedEvent = ref('')
const propertyKeys = ref<PropertyKey[]>([])
const propertyEvent = ref('')
const propertyLoading = ref(false)
const propertyError = ref<string | null>(null)
let propertyRequestId = 0
const page = ref(1)
const pageSize = ref(50)
const cursors = ref<string[]>([])
const rows = ref<EventRecord[]>([])
const total = ref(0)
const loading = ref(true)
const error = ref<string | null>(null)
const selected = ref<EventRecord | null>(null)
const analysisKey = ref<string | null>(null)

let requestId = 0
let debounceTimer: number | null = null

function applySearch(): void {
  if (debounceTimer !== null) {
    window.clearTimeout(debounceTimer)
    debounceTimer = null
  }
  appliedSearch.value = searchInput.value.trim()
  const eventChanged = appliedEvent.value !== eventInput.value.trim()
  appliedEvent.value = eventInput.value.trim()
  if (eventChanged) filters.value = filters.value.filter((item) => !item.field.startsWith('prop.'))
  page.value = 1
  cursors.value = []
  void load()
  syncProperties()
}

async function loadProperties(eventName: string): Promise<void> {
  const siteId = id.value
  if (!siteId || !eventName) {
    propertyKeys.value = []
    propertyError.value = null
    propertyLoading.value = false
    return
  }
  const current = ++propertyRequestId
  propertyLoading.value = true
  propertyError.value = null
  const range = currentRange.value
  try {
    const response = await api.eventProperties(siteId, {
      startAt: range.startAt,
      endAt: range.endAt,
      event: eventName,
      limit: 20,
    })
    if (current !== propertyRequestId) return
    propertyEvent.value = response.event
    propertyKeys.value = response.keys
  } catch (err) {
    if (current === propertyRequestId) {
      propertyError.value = errorMessage(err, 'events.properties.loadFailed')
    }
  } finally {
    if (current === propertyRequestId) propertyLoading.value = false
  }
}

function syncProperties(): void {
  if (appliedEvent.value) {
    void loadProperties(appliedEvent.value)
  } else {
    propertyRequestId++
    propertyKeys.value = []
    propertyEvent.value = ''
    propertyError.value = null
    propertyLoading.value = false
  }
}

function applyPropValue(key: string, value: string): void {
  const field = `prop.${key}` as const
  const index = filters.value.findIndex(
    (item) => item.field === field && item.op === 'eq' && item.value === value,
  )
  filters.value =
    index >= 0
      ? filters.value.filter((_, position) => position !== index)
      : [...filters.value, { field, op: 'eq', value }]
  page.value = 1
  cursors.value = []
  void load()
}

function isPropValueActive(key: string, value: string): boolean {
  const field = `prop.${key}`
  return filters.value.some(
    (item) => item.field === field && item.op === 'eq' && item.value === value,
  )
}

function updateFilters(next: Filter[]): void {
  filters.value = next
  page.value = 1
  cursors.value = []
  void load()
}

function updateMatch(next: FilterMatch): void {
  matchMode.value = next
  page.value = 1
  cursors.value = []
  void load()
}

function applySegment(next: Filter[], nextMatch: FilterMatch): void {
  filters.value = [...next]
  matchMode.value = nextMatch
  page.value = 1
  cursors.value = []
  void load()
}

function scheduleSearch(): void {
  if (debounceTimer !== null) window.clearTimeout(debounceTimer)
  debounceTimer = window.setTimeout(applySearch, 300)
}

function resetAll(): void {
  searchInput.value = ''
  eventInput.value = ''
  filters.value = []
  matchMode.value = 'all'
  propertyKeys.value = []
  propertyError.value = null
  applySearch()
}

function openAnalysis(key: string): void {
  analysisKey.value = key
}

function closeAnalysis(): void {
  analysisKey.value = null
}

async function load(): Promise<void> {
  const siteId = id.value
  if (!siteId) return
  const current = ++requestId
  loading.value = true
  error.value = null
  const range = currentRange.value
  const cursor = page.value > 1 ? cursors.value[page.value - 1] || undefined : undefined
  try {
    const response = await api.events(siteId, {
      startAt: range.startAt,
      endAt: range.endAt,
      page: page.value,
      pageSize: pageSize.value,
      cursor,
      filters: filters.value,
      match: matchMode.value,
      search: appliedSearch.value || undefined,
      event: appliedEvent.value || undefined,
    })
    if (current !== requestId) return
    rows.value = response.data
    total.value = response.total
    cursors.value[page.value] = response.nextCursor ?? ''
    const lastPage = Math.max(1, Math.ceil(response.total / pageSize.value))
    if (page.value > lastPage) {
      page.value = lastPage
      if (response.total > 0) void load()
    }
  } catch (err) {
    if (current === requestId) error.value = errorMessage(err, 'events.loadFailed')
  } finally {
    if (current === requestId) loading.value = false
  }
}

function gotoPage(value: number): void {
  page.value = value
  void load()
}

function changePageSize(value: number): void {
  pageSize.value = value
  page.value = 1
  cursors.value = []
  void load()
}

function retrySite(): void {
  if (!id.value) return
  void websites.ensure(id.value).then(() => load())
}

function eventTypeLabel(type: number): string {
  if (type === 1) return t('events.typePageview')
  if (type === 2) return t('events.typeCustom')
  if (type === 5) return t('events.typePerformance')
  return t('events.typeOther', { type })
}

function prettyProps(raw: string): string {
  if (!raw) return '{}'
  try {
    return JSON.stringify(JSON.parse(raw), null, 2)
  } catch {
    return raw
  }
}

const hasFilters = computed(
  () =>
    appliedSearch.value !== '' ||
    appliedEvent.value !== '' ||
    filters.value.length > 0 ||
    matchMode.value !== 'all',
)

const range = computed(() => currentRange.value)

const analysisTitle = computed(() =>
  t('events.analysis.drawerTitle', {
    event: propertyEvent.value || appliedEvent.value,
    key: analysisKey.value ?? '',
  }),
)

const eventUtm = computed(() => {
  const event = selected.value
  if (!event) return []
  const fields = [
    { label: t('events.utmSource'), value: event.utmSource || '—' },
    { label: t('events.utmMedium'), value: event.utmMedium || '—' },
    { label: t('events.utmCampaign'), value: event.utmCampaign || '—' },
    { label: t('events.utmContent'), value: event.utmContent || '—' },
    { label: t('events.utmTerm'), value: event.utmTerm || '—' },
  ]
  // Click IDs are optional attribution hints, so only list the ones present.
  const clickIds = [
    { label: t('events.gclid'), value: event.gclid },
    { label: t('events.fbclid'), value: event.fbclid },
    { label: t('events.msclkid'), value: event.msclkid },
    { label: t('events.ttclid'), value: event.ttclid },
    { label: t('events.li_fat_id'), value: event.li_fat_id },
    { label: t('events.twclid'), value: event.twclid },
  ].filter((field) => Boolean(field.value))
  return [...fields, ...clickIds]
})

const performanceFields = computed(() => {
  const event = selected.value
  if (!event) return []
  return [
    { label: 'LCP', value: formatVitalValue('lcp', event.lcp) },
    { label: 'INP', value: formatVitalValue('inp', event.inp) },
    { label: 'CLS', value: formatVitalValue('cls', event.cls) },
    { label: 'FCP', value: formatVitalValue('fcp', event.fcp) },
    { label: 'TTFB', value: formatVitalValue('ttfb', event.ttfb) },
  ]
})

watch([searchInput, eventInput], scheduleSearch)

watch(appliedEvent, () => {
  analysisKey.value = null
})

watch(currentRange, () => {
  page.value = 1
  cursors.value = []
  void load()
  syncProperties()
})

watch(id, (value) => {
  if (value) {
    page.value = 1
    cursors.value = []
    propertyKeys.value = []
    analysisKey.value = null
    void load()
    syncProperties()
  }
})

onMounted(() => {
  if (id.value) void load()
})

onBeforeUnmount(() => {
  requestId++
  propertyRequestId++
  if (debounceTimer !== null) window.clearTimeout(debounceTimer)
})
</script>

<template>
  <div class="page">
    <ErrorState
      v-if="detailError && !loading && rows.length === 0"
      :title="t('events.siteLoadFailed')"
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

      <div class="list-toolbar">
        <label class="search-field">
          <span class="sr-only">{{ t('common.search') }}</span>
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
            :placeholder="t('events.searchPlaceholder')"
            @keydown.enter.prevent="applySearch"
          />
        </label>

        <label class="filter-field">
          <span class="field-inline-label">{{ t('events.eventNameFilter') }}</span>
          <input
            v-model="eventInput"
            class="input"
            type="text"
            :placeholder="t('events.eventNamePlaceholder')"
            spellcheck="false"
            @keydown.enter.prevent="applySearch"
          />
        </label>

        <button class="btn" type="button" @click="applySearch">
          {{ t('events.searchAction') }}
        </button>
        <button v-if="hasFilters" class="btn btn-ghost" type="button" @click="resetAll">
          {{ t('events.clearFilters') }}
        </button>
      </div>

      <section v-if="appliedEvent" class="list-section property-browser">
        <header class="list-header">
          <h2 class="section-title">
            {{ t('events.properties.title', { event: propertyEvent || appliedEvent }) }}
          </h2>
        </header>
        <div v-if="propertyLoading && propertyKeys.length === 0" class="table-skeleton">
          <div v-for="index in 2" :key="index" class="skeleton skeleton-row" />
        </div>
        <ErrorState
          v-else-if="propertyError"
          :message="propertyError"
          @retry="loadProperties(appliedEvent)"
        />
        <EmptyState
          v-else-if="propertyKeys.length === 0"
          :title="t('events.properties.emptyTitle')"
          :description="t('events.properties.emptyDescription')"
        />
        <div v-else class="property-grid">
          <article v-for="prop in propertyKeys" :key="prop.key" class="property-card">
            <header>
              <strong class="mono">{{ prop.key }}</strong>
              <span class="field-hint num">
                {{
                  t('events.properties.usage', {
                    count: formatNumber(prop.count),
                    visitors: formatNumber(prop.visitors),
                  })
                }}
              </span>
              <button
                class="btn btn-sm property-analyze"
                type="button"
                :aria-label="t('events.properties.analyzeAria', { key: prop.key })"
                @click="openAnalysis(prop.key)"
              >
                {{ t('events.properties.analyze') }}
              </button>
            </header>
            <ul class="property-values">
              <li v-for="val in prop.values" :key="val.value">
                <button
                  class="property-value"
                  :class="{
                    active: isPropValueActive(prop.key, val.value),
                  }"
                  type="button"
                  :aria-label="
                    t('events.properties.filterAria', { key: prop.key, value: val.value })
                  "
                  @click="applyPropValue(prop.key, val.value)"
                >
                  <span class="truncate">{{ val.value }}</span>
                  <span class="num">{{ formatNumber(val.count) }}</span>
                </button>
              </li>
            </ul>
          </article>
        </div>
      </section>

      <section class="list-section">
        <header class="list-header">
          <h2 class="section-title">{{ t('events.title') }}</h2>
          <span class="section-meta num">
            {{ t('events.total', { count: formatNumber(total) }) }}
          </span>
        </header>

        <div v-if="loading && rows.length === 0" class="table-skeleton">
          <div v-for="index in 8" :key="index" class="skeleton skeleton-row" />
        </div>

        <ErrorState v-else-if="error && rows.length === 0" :message="error" @retry="load" />

        <EmptyState
          v-else-if="rows.length === 0"
          :title="t('events.emptyTitle')"
          :description="t('events.emptyDescription')"
        />

        <template v-else>
          <div class="table-scroll">
            <table class="data-table">
              <thead>
                <tr>
                  <th class="col-time">{{ t('events.colTime') }}</th>
                  <th>{{ t('events.colPath') }}</th>
                  <th>{{ t('events.colTitle') }}</th>
                  <th>{{ t('events.colEventTag') }}</th>
                  <th>{{ t('events.colReferrer') }}</th>
                  <th class="col-session">{{ t('events.colSession') }}</th>
                </tr>
              </thead>
              <tbody>
                <tr
                  v-for="event in rows"
                  :key="event.id"
                  class="clickable-row"
                  tabindex="0"
                  role="button"
                  :title="t('events.rowAction')"
                  @click="selected = event"
                  @keydown.enter.prevent="selected = event"
                  @keydown.space.prevent="selected = event"
                >
                  <td class="num nowrap">
                    {{ formatDateTimeShort(event.createdAt * 1000, timezone) }}
                  </td>
                  <td class="cell-path">
                    <span class="mono">{{ event.urlPath || '/' }}</span>
                    <span v-if="event.urlQuery" class="muted">?{{ event.urlQuery }}</span>
                  </td>
                  <td class="cell-title">{{ event.pageTitle || '—' }}</td>
                  <td>
                    <span v-if="event.eventName" class="badge">{{ event.eventName }}</span>
                    <span v-if="event.tag" class="badge badge-muted">{{ event.tag }}</span>
                    <span v-if="!event.eventName && !event.tag" class="muted">—</span>
                  </td>
                  <td class="cell-referrer">{{ event.referrerDomain || '(direct)' }}</td>
                  <td class="mono nowrap">{{ event.sessionId.slice(0, 8) }}</td>
                </tr>
              </tbody>
            </table>
          </div>

          <div v-if="error" class="inline-error" role="alert">
            {{ error }}
            <button class="btn btn-sm" type="button" @click="load">
              {{ t('common.retry') }}
            </button>
          </div>

          <PaginationBar
            :page="page"
            :page-size="pageSize"
            :total="total"
            :page-sizes="[25, 50, 100, 200]"
            @update:page="gotoPage"
            @update:page-size="changePageSize"
          />
        </template>
      </section>

      <OverlayPanel
        :open="analysisKey !== null"
        variant="drawer"
        :title="analysisTitle"
        @close="closeAnalysis"
      >
        <div v-if="analysisKey && appliedEvent" class="drawer-content">
          <PropertyAnalysisPanel
            :website-id="id"
            :event-name="propertyEvent || appliedEvent"
            :prop-key="analysisKey"
            :start-at="range.startAt"
            :end-at="range.endAt"
            :timezone="timezone"
            :filters="filters"
            :match="matchMode"
            @filter="applyPropValue"
          />
        </div>
      </OverlayPanel>

      <OverlayPanel
        :open="selected !== null"
        variant="drawer"
        :title="
          selected ? t('events.drawerTitle', { id: selected.id }) : t('events.drawerFallbackTitle')
        "
        @close="selected = null"
      >
        <div v-if="selected" class="drawer-content">
          <section class="detail-section">
            <h3 class="detail-heading">{{ t('events.sectionBasics') }}</h3>
            <dl class="detail-grid">
              <div>
                <dt>{{ t('events.fieldTime') }}</dt>
                <dd class="num">{{ formatDateTime(selected.createdAt * 1000, timezone) }}</dd>
              </div>
              <div>
                <dt>{{ t('events.fieldEventType') }}</dt>
                <dd>{{ eventTypeLabel(selected.eventType) }}</dd>
              </div>
              <div>
                <dt>{{ t('events.fieldEventName') }}</dt>
                <dd>{{ selected.eventName || '—' }}</dd>
              </div>
              <div>
                <dt>{{ t('events.fieldTag') }}</dt>
                <dd>{{ selected.tag || '—' }}</dd>
              </div>
              <div class="detail-wide">
                <dt>{{ t('events.fieldSessionId') }}</dt>
                <dd class="mono">{{ selected.sessionId }}</dd>
              </div>
              <div class="detail-wide">
                <dt>{{ t('events.fieldVisitId') }}</dt>
                <dd class="mono">{{ selected.visitId }}</dd>
              </div>
            </dl>
          </section>

          <section class="detail-section">
            <h3 class="detail-heading">{{ t('events.sectionPage') }}</h3>
            <dl class="detail-grid">
              <div class="detail-wide">
                <dt>{{ t('events.fieldPath') }}</dt>
                <dd class="mono">{{ selected.urlPath || '/' }}</dd>
              </div>
              <div class="detail-wide">
                <dt>{{ t('events.fieldQuery') }}</dt>
                <dd class="mono">{{ selected.urlQuery || '—' }}</dd>
              </div>
              <div class="detail-wide">
                <dt>{{ t('events.fieldTitle') }}</dt>
                <dd>{{ selected.pageTitle || '—' }}</dd>
              </div>
              <div class="detail-wide">
                <dt>{{ t('events.fieldHostname') }}</dt>
                <dd class="mono">{{ selected.hostname || '—' }}</dd>
              </div>
            </dl>
          </section>

          <section class="detail-section">
            <h3 class="detail-heading">{{ t('events.sectionReferrer') }}</h3>
            <dl class="detail-grid">
              <div>
                <dt>{{ t('events.fieldReferrerDomain') }}</dt>
                <dd>{{ selected.referrerDomain || '(direct)' }}</dd>
              </div>
              <div>
                <dt>{{ t('events.fieldReferrerPath') }}</dt>
                <dd class="mono">{{ selected.referrerPath || '—' }}</dd>
              </div>
              <div v-for="field in eventUtm" :key="field.label">
                <dt>{{ field.label }}</dt>
                <dd>{{ field.value }}</dd>
              </div>
            </dl>
          </section>

          <section class="detail-section">
            <h3 class="detail-heading">{{ t('events.sectionProps') }}</h3>
            <pre class="code-block">{{ prettyProps(selected.props) }}</pre>
          </section>

          <section class="detail-section">
            <h3 class="detail-heading">{{ t('events.sectionPerformance') }}</h3>
            <dl class="detail-grid detail-grid-compact">
              <div v-for="field in performanceFields" :key="field.label">
                <dt>{{ field.label }}</dt>
                <dd class="num">{{ field.value }}</dd>
              </div>
            </dl>
          </section>

          <p class="drawer-footnote">
            {{
              t('events.drawerFootnote', {
                id: selected.id,
                site: selected.websiteId,
                time: formatEventTime(selected.createdAt, timezone),
              })
            }}
          </p>
        </div>
      </OverlayPanel>
    </template>
  </div>
</template>

<style scoped>
.property-analyze {
  align-self: flex-start;
  margin-top: 4px;
}
</style>
