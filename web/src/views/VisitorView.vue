<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { api } from '../api/client'
import type { Filter, FilterMatch, VisitorProfile } from '../api/types'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import FilterBuilder from '../components/FilterBuilder.vue'
import PaginationBar from '../components/PaginationBar.vue'
import SegmentBar from '../components/SegmentBar.vue'
import { t } from '../i18n'
import { countryLabel } from '../lib/countries'
import { errorMessage } from '../lib/errors'
import { formatDateTime, formatDateTimeShort, formatEventTime, formatNumber } from '../lib/format'
import { currentRange } from '../lib/range'
import { useSite } from '../lib/useSite'
import { navigate, useRoute } from '../router'
import { useSiteFilters, useSiteMatch } from '../stores/siteFilters'
import { websites } from '../stores/websites'

const { id, timezone, detailError } = useSite()
const route = useRoute()
const filters = useSiteFilters(id)
const matchMode = useSiteMatch(id)

/** The visitor is addressed by the URL so a profile can be linked directly. */
const distinctId = computed(() => (route.value.query.distinctId ?? '').trim())

const profile = ref<VisitorProfile | null>(null)
const loading = ref(false)
const error = ref<string | null>(null)
const sessionPage = ref(1)
const sessionPageSize = ref(20)
const timelinePage = ref(1)
const timelinePageSize = ref(20)
let requestId = 0

const totals = computed(() => {
  const value = profile.value?.totals
  if (!value) return []
  return [
    { label: t('visitors.totalSessions'), value: formatNumber(value.sessions) },
    { label: t('visitors.totalVisits'), value: formatNumber(value.visits) },
    { label: t('visitors.totalPageviews'), value: formatNumber(value.pageviews) },
    { label: t('visitors.totalEvents'), value: formatNumber(value.events) },
    {
      label: t('visitors.firstSeen'),
      value: formatDateTime(value.firstSeen * 1000, timezone.value),
    },
    { label: t('visitors.lastSeen'), value: formatDateTime(value.lastSeen * 1000, timezone.value) },
  ]
})

function clientLabel(row: VisitorProfile['sessions'][number]): string {
  return [row.browser, row.os, row.device].filter(Boolean).join(' · ') || '—'
}

function locationLabel(row: VisitorProfile['sessions'][number]): string {
  return (
    [row.city, row.region, row.country ? countryLabel(row.country) : '']
      .filter(Boolean)
      .join(', ') || '—'
  )
}

async function load(): Promise<void> {
  const siteId = id.value
  const visitor = distinctId.value
  if (!siteId || !visitor) {
    profile.value = null
    loading.value = false
    error.value = null
    return
  }
  const current = ++requestId
  loading.value = true
  error.value = null
  const range = currentRange.value
  try {
    const response = await api.visitorProfile(siteId, {
      startAt: range.startAt,
      endAt: range.endAt,
      distinctId: visitor,
      page: sessionPage.value,
      pageSize: sessionPageSize.value,
      timelinePage: timelinePage.value,
      timelinePageSize: timelinePageSize.value,
      filters: filters.value,
      match: matchMode.value,
    })
    if (current !== requestId) return
    profile.value = response
    const lastPage = Math.max(1, Math.ceil(response.sessionTotal / sessionPageSize.value))
    if (sessionPage.value > lastPage) {
      sessionPage.value = lastPage
      if (response.sessionTotal > 0) void load()
    }
  } catch (err) {
    if (current === requestId) error.value = errorMessage(err, 'visitors.loadFailed')
  } finally {
    if (current === requestId) loading.value = false
  }
}

function reloadFromFirstPage(): void {
  sessionPage.value = 1
  timelinePage.value = 1
  void load()
}

function updateFilters(next: Filter[]): void {
  filters.value = next
  reloadFromFirstPage()
}

function updateMatch(next: FilterMatch): void {
  matchMode.value = next
  reloadFromFirstPage()
}

function applySegment(next: Filter[], nextMatch: FilterMatch): void {
  filters.value = [...next]
  matchMode.value = nextMatch
  reloadFromFirstPage()
}

function changeSessionPage(value: number): void {
  sessionPage.value = value
  void load()
}

function changeSessionPageSize(value: number): void {
  sessionPageSize.value = value
  sessionPage.value = 1
  void load()
}

function changeTimelinePage(value: number): void {
  timelinePage.value = value
  void load()
}

function changeTimelinePageSize(value: number): void {
  timelinePageSize.value = value
  timelinePage.value = 1
  void load()
}

function openSession(sessionId: string): void {
  if (!id.value) return
  navigate(
    `/websites/${encodeURIComponent(id.value)}/sessions?session=${encodeURIComponent(sessionId)}`,
  )
}

function retrySite(): void {
  if (!id.value) return
  void websites.ensure(id.value).then(() => load())
}

watch(currentRange, () => reloadFromFirstPage())
watch([id, distinctId], () => reloadFromFirstPage())

onMounted(() => {
  if (distinctId.value) void load()
})

onBeforeUnmount(() => {
  requestId++
})
</script>

<template>
  <div class="page">
    <ErrorState
      v-if="detailError && !profile && !loading"
      :title="t('sessions.siteLoadFailed')"
      :message="detailError"
      @retry="retrySite"
    />

    <EmptyState
      v-else-if="!distinctId"
      :title="t('visitors.missingTitle')"
      :description="t('visitors.missingDescription')"
    >
      <button
        class="btn"
        type="button"
        @click="navigate(`/websites/${encodeURIComponent(id)}/sessions`)"
      >
        {{ t('visitors.backToSessions') }}
      </button>
    </EmptyState>

    <template v-else>
      <div class="visitor-head">
        <div>
          <p class="eyebrow">{{ t('visitors.eyebrow') }}</p>
          <h2 class="visitor-title">
            {{ t('visitors.title', { id: distinctId }) }}
          </h2>
        </div>
        <button
          class="btn"
          type="button"
          @click="navigate(`/websites/${encodeURIComponent(id)}/sessions`)"
        >
          {{ t('visitors.backToSessions') }}
        </button>
      </div>

      <SegmentBar :website-id="id" :filters="filters" :match="matchMode" @apply="applySegment" />
      <FilterBuilder
        :filters="filters"
        :match="matchMode"
        @update:filters="updateFilters"
        @update:match="updateMatch"
      />

      <ErrorState v-if="error && !profile" :message="error" @retry="load" />

      <div v-else-if="loading && !profile" class="visitor-card skeleton visitor-summary-skeleton" />

      <template v-else-if="profile">
        <section class="visitor-card">
          <dl class="visitor-summary">
            <div v-for="item in totals" :key="item.label" class="visitor-stat">
              <dt>{{ item.label }}</dt>
              <dd class="num">{{ item.value }}</dd>
            </div>
          </dl>
        </section>

        <div v-if="error" class="inline-error" role="alert">
          {{ error }}
          <button class="btn btn-sm" type="button" @click="load">{{ t('common.retry') }}</button>
        </div>

        <section class="visitor-section">
          <header class="list-header">
            <h2 class="section-title">{{ t('visitors.sessionsHeading') }}</h2>
            <span class="section-meta num">
              {{ t('sessions.total', { count: formatNumber(profile.sessionTotal) }) }}
            </span>
          </header>

          <EmptyState
            v-if="profile.sessions.length === 0"
            :title="t('visitors.sessionsEmptyTitle')"
            :description="t('visitors.sessionsEmptyDescription')"
          />

          <template v-else>
            <div class="table-scroll">
              <table class="data-table">
                <thead>
                  <tr>
                    <th>{{ t('visitors.sessionColFirst') }}</th>
                    <th>{{ t('visitors.sessionColLast') }}</th>
                    <th>{{ t('visitors.sessionColPages') }}</th>
                    <th>{{ t('visitors.sessionColEvents') }}</th>
                    <th>{{ t('visitors.sessionColVisits') }}</th>
                    <th>{{ t('visitors.sessionColLocation') }}</th>
                    <th>{{ t('visitors.sessionColClient') }}</th>
                    <th class="col-session">{{ t('visitors.sessionColSession') }}</th>
                  </tr>
                </thead>
                <tbody>
                  <tr
                    v-for="row in profile.sessions"
                    :key="row.id"
                    class="clickable-row"
                    tabindex="0"
                    role="button"
                    :title="t('visitors.sessionRowAction')"
                    @click="openSession(row.id)"
                    @keydown.enter.prevent="openSession(row.id)"
                    @keydown.space.prevent="openSession(row.id)"
                  >
                    <td class="num nowrap">
                      {{ formatDateTimeShort(row.createdAt * 1000, timezone) }}
                    </td>
                    <td class="num nowrap">
                      {{ formatDateTimeShort(row.lastAt * 1000, timezone) }}
                    </td>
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
            <PaginationBar
              :page="sessionPage"
              :page-size="sessionPageSize"
              :total="profile.sessionTotal"
              :page-sizes="[20, 50, 100]"
              @update:page="changeSessionPage"
              @update:page-size="changeSessionPageSize"
            />
          </template>
        </section>

        <section class="visitor-section">
          <header class="list-header">
            <h2 class="section-title">{{ t('visitors.timelineHeading') }}</h2>
            <span class="section-meta num">
              {{ t('sessions.total', { count: formatNumber(profile.timelineTotal) }) }}
            </span>
          </header>

          <EmptyState
            v-if="profile.timeline.length === 0"
            :title="t('visitors.timelineEmptyTitle')"
            :description="t('visitors.timelineEmptyDescription')"
          />

          <template v-else>
            <ol class="visitor-timeline">
              <li v-for="event in profile.timeline" :key="event.id" class="visitor-event">
                <span class="timeline-dot" aria-hidden="true" />
                <div class="timeline-body">
                  <p class="timeline-main">
                    <span class="timeline-time num">
                      {{ formatEventTime(event.createdAt, timezone) }}
                    </span>
                    <span class="mono">{{ event.urlPath || '/' }}</span>
                    <span v-if="event.eventType === 2" class="badge">
                      {{ event.eventName || t('visitors.timelineEvent') }}
                    </span>
                    <span v-if="event.tag" class="badge badge-muted">{{ event.tag }}</span>
                    <button
                      class="session-link mono"
                      type="button"
                      @click="openSession(event.sessionId)"
                    >
                      {{ t('visitors.timelineSession', { id: event.sessionId.slice(0, 8) }) }}
                    </button>
                  </p>
                  <p v-if="event.pageTitle" class="timeline-sub">{{ event.pageTitle }}</p>
                </div>
              </li>
            </ol>
            <PaginationBar
              :page="timelinePage"
              :page-size="timelinePageSize"
              :total="profile.timelineTotal"
              :page-sizes="[20, 50, 100]"
              @update:page="changeTimelinePage"
              @update:page-size="changeTimelinePageSize"
            />
          </template>
        </section>
      </template>
    </template>
  </div>
</template>

<style scoped>
.visitor-head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}

.eyebrow {
  margin: 0 0 4px;
  font-size: 12px;
  letter-spacing: 0.06em;
  text-transform: uppercase;
  color: var(--text-muted, #6b7280);
}

.visitor-title {
  margin: 0;
  font-size: 22px;
  font-weight: 600;
  word-break: break-all;
}

.visitor-card {
  border: 1px solid var(--border, #e5e7eb);
  border-radius: 10px;
  padding: 16px;
  background: var(--surface, transparent);
}

.visitor-summary {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(150px, 1fr));
  gap: 14px 20px;
  margin: 0;
}

.visitor-stat dt {
  margin: 0 0 4px;
  font-size: 12px;
  color: var(--text-muted, #6b7280);
}

.visitor-stat dd {
  margin: 0;
  font-size: 18px;
  font-weight: 600;
}

.visitor-summary-skeleton {
  min-height: 112px;
}

.visitor-section {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.visitor-timeline {
  list-style: none;
  margin: 0;
  padding: 4px 0 0;
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.visitor-event {
  position: relative;
  display: flex;
  gap: 12px;
  padding-left: 4px;
}

.visitor-event .timeline-dot {
  margin-top: 6px;
  flex: none;
}

.timeline-main {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin: 0;
}

.timeline-time {
  font-size: 12px;
  color: var(--text-muted, #6b7280);
}

.timeline-sub {
  margin: 2px 0 0;
  font-size: 13px;
  color: var(--text-muted, #6b7280);
}

.session-link {
  border: none;
  background: none;
  padding: 0;
  font-size: 12px;
  color: var(--primary, #2563eb);
  cursor: pointer;
  text-decoration: underline;
}
</style>
