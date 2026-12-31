<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { api } from '../api/client'
import type {
  EventRecord,
  Filter,
  FilterMatch,
  SessionDetail,
  SessionRow,
  VisitRecord,
} from '../api/types'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import FilterBuilder from '../components/FilterBuilder.vue'
import OverlayPanel from '../components/OverlayPanel.vue'
import PaginationBar from '../components/PaginationBar.vue'
import SegmentBar from '../components/SegmentBar.vue'
import { t } from '../i18n'
import { countryLabel } from '../lib/countries'
import { errorMessage } from '../lib/errors'
import {
  formatDateTime,
  formatDateTimeShort,
  formatDuration,
  formatEventTime,
  formatNumber,
} from '../lib/format'
import { currentRange } from '../lib/range'
import { toast } from '../lib/toast'
import { useSite } from '../lib/useSite'
import { navigate, useRoute } from '../router'
import { useSiteFilters, useSiteMatch } from '../stores/siteFilters'
import { websites } from '../stores/websites'

const { id, timezone, detailError } = useSite()
const route = useRoute()
const filters = useSiteFilters(id)
const matchMode = useSiteMatch(id)

/** Session opened through `?session=<id>` deep links. */
const linkedSessionId = computed(() => (route.value.query.session ?? '').trim())

const searchInput = ref('')
const appliedSearch = ref('')
const page = ref(1)
const pageSize = ref(20)
const cursors = ref<string[]>([])
const rows = ref<SessionRow[]>([])
const total = ref(0)
const loading = ref(true)
const error = ref<string | null>(null)

const selected = ref<SessionRow | null>(null)
/** True while a deep-linked session is fetched and only a stub row exists. */
const placeholderSelected = ref(false)
/** Whether the open drawer is driven by the URL query. */
const linkedToQuery = ref(false)
const detailState = reactive<{
  loading: boolean
  error: string | null
  data: SessionDetail | null
}>({ loading: false, error: null, data: null })
/** Delete confirmation dialog and its in-flight request. */
const deleteOpen = ref(false)
const deleting = ref(false)

let requestId = 0
let detailRequestId = 0
let debounceTimer: number | null = null

function applySearch(): void {
  if (debounceTimer !== null) {
    window.clearTimeout(debounceTimer)
    debounceTimer = null
  }
  appliedSearch.value = searchInput.value.trim()
  page.value = 1
  cursors.value = []
  void load()
}

function scheduleSearch(): void {
  if (debounceTimer !== null) window.clearTimeout(debounceTimer)
  debounceTimer = window.setTimeout(applySearch, 300)
}

function clearSearch(): void {
  searchInput.value = ''
  applySearch()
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
    const response = await api.sessions(siteId, {
      startAt: range.startAt,
      endAt: range.endAt,
      page: page.value,
      pageSize: pageSize.value,
      cursor,
      search: appliedSearch.value || undefined,
      filters: filters.value,
      match: matchMode.value,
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
    if (current === requestId) error.value = errorMessage(err, 'sessions.listLoadFailed')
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

/** Builds the list summary for a session that is not on the current page. */
function rowFromDetail(detail: SessionDetail): SessionRow {
  const session = detail.session
  const createdAt = session.createdAt
  const lastAt = detail.events.length
    ? Math.max(...detail.events.map((event) => event.createdAt))
    : createdAt
  let pageviews = 0
  let events = 0
  for (const event of detail.events) {
    if (event.eventType === 2 || event.eventType === 5) events++
    else pageviews++
  }
  return {
    id: session.id,
    browser: session.browser,
    os: session.os,
    device: session.device,
    screen: session.screen,
    language: session.language,
    country: session.country,
    region: session.region,
    city: session.city,
    distinctId: session.distinctId,
    props: session.props,
    createdAt,
    lastAt,
    pageviews,
    events,
    visits: detail.visits.length,
    duration: Math.max(0, lastAt - createdAt),
  }
}

function placeholderRow(sessionId: string): SessionRow {
  return {
    id: sessionId,
    browser: '',
    os: '',
    device: '',
    screen: '',
    language: '',
    country: '',
    region: '',
    city: '',
    distinctId: '',
    props: '',
    createdAt: 0,
    lastAt: 0,
    pageviews: 0,
    events: 0,
    visits: 0,
    duration: 0,
  }
}

function isCurrentDetail(request: number, siteId: string, sessionId: string): boolean {
  return request === detailRequestId && id.value === siteId && selected.value?.id === sessionId
}

async function openSession(row: SessionRow, fromLink = false): Promise<void> {
  const siteId = id.value
  if (!siteId) return
  const request = ++detailRequestId
  linkedToQuery.value = fromLink
  placeholderSelected.value = false
  selected.value = row
  detailState.loading = true
  detailState.error = null
  detailState.data = null
  try {
    const detail = await api.sessionDetail(siteId, row.id)
    if (!isCurrentDetail(request, siteId, row.id)) return
    detailState.data = detail
  } catch (err) {
    if (!isCurrentDetail(request, siteId, row.id)) return
    detailState.error = errorMessage(err, 'sessions.detailLoadFailed')
  } finally {
    if (isCurrentDetail(request, siteId, row.id)) detailState.loading = false
  }
}

/** Opens the session referenced by `?session=`, fetching it when off-page. */
async function openLinkedSession(sessionId: string): Promise<void> {
  const siteId = id.value
  if (!siteId || !sessionId) return
  linkedToQuery.value = true
  if (selected.value?.id === sessionId) {
    if (detailState.loading) return
    if (detailState.data && !placeholderSelected.value) return
  }

  const row = rows.value.find((item) => item.id === sessionId)
  if (row) {
    await openSession(row, true)
    return
  }

  const request = ++detailRequestId
  placeholderSelected.value = true
  selected.value = placeholderRow(sessionId)
  detailState.loading = true
  detailState.error = null
  detailState.data = null
  try {
    const detail = await api.sessionDetail(siteId, sessionId)
    if (!isCurrentDetail(request, siteId, sessionId)) return
    detailState.data = detail
    selected.value = rowFromDetail(detail)
    placeholderSelected.value = false
    detailState.loading = false
  } catch (err) {
    if (!isCurrentDetail(request, siteId, sessionId)) return
    detailState.loading = false
    detailState.error = errorMessage(err, 'sessions.detailLoadFailed')
  }
}

function retrySelected(): void {
  const row = selected.value
  if (!row) return
  if (placeholderSelected.value) {
    void openLinkedSession(row.id)
    return
  }
  void openSession(row, linkedToQuery.value)
}

function resetDrawer(): void {
  detailRequestId++
  selected.value = null
  placeholderSelected.value = false
  linkedToQuery.value = false
  detailState.loading = false
  detailState.error = null
  detailState.data = null
  deleteOpen.value = false
  deleting.value = false
}

function closeDrawer(): void {
  resetDrawer()
  if (route.value.query.session !== undefined) {
    navigate(route.value.path, { replace: true })
  }
}

function openDeleteConfirm(): void {
  if (!selected.value) return
  deleteOpen.value = true
}

function cancelDelete(): void {
  if (deleting.value) return
  deleteOpen.value = false
}

async function confirmDelete(): Promise<void> {
  const siteId = id.value
  const row = selected.value
  if (!siteId || !row || deleting.value) return
  deleting.value = true
  try {
    await api.deleteSession(siteId, row.id)
    toast.success(t('sessions.deleteSuccess'))
    closeDrawer()
    void load()
  } catch (err) {
    toast.error(errorMessage(err, 'sessions.deleteFailed'))
  } finally {
    deleting.value = false
  }
}

function openVisitor(visitorId: string): void {
  if (!id.value || !visitorId) return
  navigate(
    `/websites/${encodeURIComponent(id.value)}/visitors?distinctId=${encodeURIComponent(visitorId)}`,
  )
}

function clientLabel(row: SessionRow): string {
  return [row.browser, row.os, row.device].filter(Boolean).join(' · ') || '—'
}

function locationLabel(row: SessionRow): string {
  return (
    [row.city, row.region, row.country ? countryLabel(row.country) : '']
      .filter(Boolean)
      .join(', ') || '—'
  )
}

function prettyProps(raw: string | undefined): string {
  if (!raw) return '{}'
  try {
    return JSON.stringify(JSON.parse(raw), null, 2)
  } catch {
    return raw
  }
}

interface TimelineGroup {
  key: string
  index: number
  visit: VisitRecord
  events: EventRecord[]
}

/** Groups the session's events by visit, both levels ascending by time. */
const timeline = computed<TimelineGroup[]>(() => {
  const detail = detailState.data
  if (!detail) return []
  const eventsByVisit = new Map<string, EventRecord[]>()
  for (const event of detail.events) {
    const list = eventsByVisit.get(event.visitId)
    if (list) list.push(event)
    else eventsByVisit.set(event.visitId, [event])
  }
  const groups = detail.visits.map((visit) => ({
    key: visit.id,
    visit,
    events: (eventsByVisit.get(visit.id) ?? []).slice().sort((a, b) => a.createdAt - b.createdAt),
  }))
  groups.sort((a, b) => a.visit.startAt - b.visit.startAt)
  return groups.map((group, index) => ({ ...group, index: index + 1 }))
})

const sessionMeta = computed(() => {
  const session = detailState.data?.session
  if (!session) return []
  return [
    { label: t('sessions.browser'), value: session.browser || '—' },
    { label: t('sessions.os'), value: session.os || '—' },
    { label: t('sessions.device'), value: session.device || '—' },
    { label: t('sessions.screen'), value: session.screen || '—' },
    { label: t('sessions.language'), value: session.language || '—' },
    {
      label: t('sessions.region'),
      value:
        [session.city, session.region, session.country ? countryLabel(session.country) : '']
          .filter(Boolean)
          .join(', ') || '—',
    },
    { label: t('sessions.distinctId'), value: session.distinctId || '—' },
    {
      label: t('sessions.createdAt'),
      value: formatDateTime(session.createdAt * 1000, timezone.value),
    },
  ]
})

watch(searchInput, scheduleSearch)
watch(currentRange, () => {
  page.value = 1
  cursors.value = []
  void load()
})
watch(id, (value) => {
  if (value) {
    page.value = 1
    cursors.value = []
    resetDrawer()
    void load()
  }
})
watch([linkedSessionId, id], ([sessionId, siteId]) => {
  if (!siteId) return
  if (!sessionId) {
    if (linkedToQuery.value && selected.value) resetDrawer()
    return
  }
  void openLinkedSession(sessionId)
})

onMounted(() => {
  if (id.value) void load()
  if (linkedSessionId.value) void openLinkedSession(linkedSessionId.value)
})

onBeforeUnmount(() => {
  requestId++
  detailRequestId++
  if (debounceTimer !== null) window.clearTimeout(debounceTimer)
})
</script>

<template>
  <div class="page">
    <ErrorState
      v-if="detailError && !loading && rows.length === 0"
      :title="t('sessions.siteLoadFailed')"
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
          <span class="sr-only">{{ t('sessions.searchAria') }}</span>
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
            :placeholder="t('sessions.searchPlaceholder')"
            @keydown.enter.prevent="applySearch"
          />
        </label>
        <button class="btn" type="button" @click="applySearch">
          {{ t('sessions.searchAction') }}
        </button>
        <button v-if="appliedSearch" class="btn btn-ghost" type="button" @click="clearSearch">
          {{ t('common.clear') }}
        </button>
      </div>

      <section class="list-section">
        <header class="list-header">
          <h2 class="section-title">{{ t('sessions.title') }}</h2>
          <span class="section-meta num">
            {{ t('sessions.total', { count: formatNumber(total) }) }}
          </span>
        </header>

        <div v-if="loading && rows.length === 0" class="table-skeleton">
          <div v-for="index in 8" :key="index" class="skeleton skeleton-row" />
        </div>

        <ErrorState v-else-if="error && rows.length === 0" :message="error" @retry="load" />

        <EmptyState
          v-else-if="rows.length === 0"
          :title="t('sessions.emptyTitle')"
          :description="t('sessions.emptyDescription')"
        />

        <template v-else>
          <div class="table-scroll">
            <table class="data-table">
              <thead>
                <tr>
                  <th>{{ t('sessions.colFirstVisit') }}</th>
                  <th>{{ t('sessions.colDuration') }}</th>
                  <th>{{ t('sessions.colPages') }}</th>
                  <th>{{ t('sessions.colEvents') }}</th>
                  <th>{{ t('sessions.colVisits') }}</th>
                  <th>{{ t('sessions.colLocation') }}</th>
                  <th>{{ t('sessions.colClient') }}</th>
                  <th class="col-session">{{ t('sessions.colSession') }}</th>
                </tr>
              </thead>
              <tbody>
                <tr
                  v-for="row in rows"
                  :key="row.id"
                  class="clickable-row"
                  tabindex="0"
                  role="button"
                  :title="t('sessions.rowAction')"
                  @click="openSession(row)"
                  @keydown.enter.prevent="openSession(row)"
                  @keydown.space.prevent="openSession(row)"
                >
                  <td class="num nowrap">
                    {{ formatDateTimeShort(row.createdAt * 1000, timezone) }}
                  </td>
                  <td class="num">{{ formatDuration(row.duration) }}</td>
                  <td class="num">{{ formatNumber(row.pageviews) }}</td>
                  <td class="num">{{ formatNumber(row.events) }}</td>
                  <td class="num">{{ formatNumber(row.visits) }}</td>
                  <td>{{ locationLabel(row) }}</td>
                  <td>{{ clientLabel(row) }}</td>
                  <td class="mono nowrap">{{ row.id.slice(0, 8) }}</td>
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
            :page-sizes="[20, 50, 100]"
            @update:page="gotoPage"
            @update:page-size="changePageSize"
          />
        </template>
      </section>

      <OverlayPanel
        :open="selected !== null"
        variant="drawer"
        :title="
          selected
            ? t('sessions.drawerTitle', { id: selected.id.slice(0, 8) })
            : t('sessions.drawerFallbackTitle')
        "
        @close="closeDrawer"
      >
        <div v-if="selected" class="drawer-content">
          <section v-if="placeholderSelected && !detailState.data" class="detail-section">
            <h3 class="detail-heading">{{ t('sessions.timelineHeading') }}</h3>
            <div v-if="detailState.loading" class="timeline-skeleton">
              <div v-for="index in 4" :key="index" class="skeleton skeleton-row" />
            </div>
            <div v-else-if="detailState.error" class="detail-error">
              <p>{{ detailState.error }}</p>
              <button class="btn btn-sm" type="button" @click="retrySelected">
                {{ t('common.retry') }}
              </button>
            </div>
          </section>

          <template v-else>
            <section class="detail-section">
              <h3 class="detail-heading">{{ t('sessions.overviewHeading') }}</h3>
              <dl class="detail-grid detail-grid-compact">
                <div>
                  <dt>{{ t('sessions.colFirstVisit') }}</dt>
                  <dd class="num">{{ formatDateTime(selected.createdAt * 1000, timezone) }}</dd>
                </div>
                <div>
                  <dt>{{ t('sessions.lastActivity') }}</dt>
                  <dd class="num">{{ formatDateTime(selected.lastAt * 1000, timezone) }}</dd>
                </div>
                <div>
                  <dt>{{ t('sessions.durationLabel') }}</dt>
                  <dd class="num">{{ formatDuration(selected.duration) }}</dd>
                </div>
                <div>
                  <dt>{{ t('sessions.visitsLabel') }}</dt>
                  <dd class="num">{{ formatNumber(selected.visits) }}</dd>
                </div>
                <div>
                  <dt>{{ t('sessions.pagesLabel') }}</dt>
                  <dd class="num">{{ formatNumber(selected.pageviews) }}</dd>
                </div>
                <div>
                  <dt>{{ t('sessions.eventsLabel') }}</dt>
                  <dd class="num">{{ formatNumber(selected.events) }}</dd>
                </div>
                <div class="detail-wide">
                  <dt>{{ t('sessions.sessionId') }}</dt>
                  <dd class="mono">{{ selected.id }}</dd>
                </div>
              </dl>
            </section>

            <section v-if="sessionMeta.length" class="detail-section">
              <h3 class="detail-heading">{{ t('sessions.environmentHeading') }}</h3>
              <dl class="detail-grid detail-grid-compact">
                <div v-for="field in sessionMeta" :key="field.label">
                  <dt>{{ field.label }}</dt>
                  <dd>{{ field.value }}</dd>
                </div>
              </dl>
            </section>

            <section v-if="selected.distinctId" class="detail-section">
              <button class="btn" type="button" @click="openVisitor(selected.distinctId)">
                {{ t('sessions.viewVisitor') }}
              </button>
            </section>

            <section class="detail-section">
              <h3 class="detail-heading">{{ t('sessions.propsHeading') }}</h3>
              <pre class="code-block">{{ prettyProps(detailState.data?.session.props) }}</pre>
            </section>

            <section class="detail-section">
              <h3 class="detail-heading">{{ t('sessions.timelineHeading') }}</h3>

              <div v-if="detailState.loading" class="timeline-skeleton">
                <div v-for="index in 4" :key="index" class="skeleton skeleton-row" />
              </div>

              <div v-else-if="detailState.error" class="detail-error">
                <p>{{ detailState.error }}</p>
                <button class="btn btn-sm" type="button" @click="retrySelected">
                  {{ t('common.retry') }}
                </button>
              </div>

              <EmptyState
                v-else-if="timeline.length === 0"
                :title="t('sessions.timelineEmptyTitle')"
                :description="t('sessions.timelineEmptyDescription')"
              />

              <ol v-else class="visit-list">
                <li v-for="group in timeline" :key="group.key" class="visit-group">
                  <header class="visit-head">
                    <span class="visit-index">
                      {{ t('sessions.visitIndex', { index: group.index }) }}
                    </span>
                    <span class="visit-time num">
                      {{ formatEventTime(group.visit.startAt, timezone) }} –
                      {{ formatEventTime(group.visit.endAt, timezone) }}
                    </span>
                    <span class="visit-meta num">
                      {{
                        t('sessions.visitMeta', {
                          pageviews: group.visit.pageviews,
                          events: group.visit.events,
                        })
                      }}
                    </span>
                  </header>
                  <p class="visit-pages">
                    {{ t('sessions.entry') }} <code>{{ group.visit.entry || '—' }}</code>
                    <span class="visit-arrow" aria-hidden="true">→</span>
                    {{ t('sessions.exit') }} <code>{{ group.visit.exit || '—' }}</code>
                  </p>

                  <ol class="timeline">
                    <li v-for="event in group.events" :key="event.id" class="timeline-item">
                      <span class="timeline-dot" aria-hidden="true" />
                      <div class="timeline-body">
                        <p class="timeline-main">
                          <span class="timeline-time num">
                            {{ formatEventTime(event.createdAt, timezone) }}
                          </span>
                          <span class="mono">{{ event.urlPath || '/' }}</span>
                          <span v-if="event.eventName" class="badge">{{ event.eventName }}</span>
                          <span v-if="event.tag" class="badge badge-muted">{{ event.tag }}</span>
                        </p>
                        <p v-if="event.pageTitle" class="timeline-sub">{{ event.pageTitle }}</p>
                      </div>
                    </li>
                  </ol>
                </li>
              </ol>
            </section>

            <p class="drawer-footnote">{{ t('sessions.timelineNote') }}</p>
          </template>

          <section class="detail-section session-danger">
            <h3 class="detail-heading">{{ t('sessions.dangerHeading') }}</h3>
            <p class="session-danger-note">{{ t('sessions.deleteNote') }}</p>
            <button
              class="btn btn-danger-outline session-delete"
              type="button"
              @click="openDeleteConfirm"
            >
              {{ t('sessions.deleteAction') }}
            </button>
          </section>
        </div>
      </OverlayPanel>

      <OverlayPanel :open="deleteOpen" :title="t('sessions.deleteTitle')" @close="cancelDelete">
        <p class="delete-confirm">
          {{ t('sessions.deleteConfirm', { id: selected?.id ?? '' }) }}
        </p>
        <template #footer>
          <button class="btn" type="button" :disabled="deleting" @click="cancelDelete">
            {{ t('common.cancel') }}
          </button>
          <button
            class="btn btn-danger delete-confirm-action"
            type="button"
            :disabled="deleting"
            :aria-busy="deleting"
            @click="confirmDelete"
          >
            {{ deleting ? t('sessions.deleting') : t('sessions.deleteConfirmAction') }}
          </button>
        </template>
      </OverlayPanel>
    </template>
  </div>
</template>

<style scoped>
.session-danger {
  margin-top: 8px;
  padding-top: 16px;
  border-top: 1px solid var(--danger-border);
}

.session-danger-note {
  margin: 0 0 10px;
  color: var(--text-muted);
  font-size: 13px;
  line-height: 1.5;
}

.delete-confirm {
  margin: 0;
  color: var(--text);
  font-size: 14px;
  line-height: 1.6;
}
</style>
