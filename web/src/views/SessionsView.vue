<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { api } from '../api/client'
import type { EventRecord, SessionDetail, SessionRow, VisitRecord } from '../api/types'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import OverlayPanel from '../components/OverlayPanel.vue'
import PaginationBar from '../components/PaginationBar.vue'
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
import { useSite } from '../lib/useSite'
import { websites } from '../stores/websites'

const { id, timezone, detailError } = useSite()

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
const detailState = reactive<{
  loading: boolean
  error: string | null
  data: SessionDetail | null
}>({ loading: false, error: null, data: null })

let requestId = 0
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

async function openSession(row: SessionRow): Promise<void> {
  selected.value = row
  detailState.loading = true
  detailState.error = null
  detailState.data = null
  try {
    const detail = await api.sessionDetail(id.value, row.id)
    if (selected.value?.id !== row.id) return
    detailState.data = detail
  } catch (err) {
    if (selected.value?.id === row.id) {
      detailState.error = errorMessage(err, 'sessions.detailLoadFailed')
    }
  } finally {
    if (selected.value?.id === row.id) detailState.loading = false
  }
}

function closeDrawer(): void {
  selected.value = null
  detailState.loading = false
  detailState.error = null
  detailState.data = null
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
    void load()
  }
})

onMounted(() => {
  if (id.value) void load()
})

onBeforeUnmount(() => {
  requestId++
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
              <button class="btn btn-sm" type="button" @click="openSession(selected)">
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
        </div>
      </OverlayPanel>
    </template>
  </div>
</template>
