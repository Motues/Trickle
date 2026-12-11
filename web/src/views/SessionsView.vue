<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { api } from '../api/client'
import type { EventRecord, SessionDetail, SessionRow, VisitRecord } from '../api/types'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import OverlayPanel from '../components/OverlayPanel.vue'
import PaginationBar from '../components/PaginationBar.vue'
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
  try {
    const response = await api.sessions(siteId, {
      startAt: range.startAt,
      endAt: range.endAt,
      page: page.value,
      pageSize: pageSize.value,
      search: appliedSearch.value || undefined,
    })
    if (current !== requestId) return
    rows.value = response.data
    total.value = response.total
    const lastPage = Math.max(1, Math.ceil(response.total / pageSize.value))
    if (page.value > lastPage) {
      page.value = lastPage
      if (response.total > 0) void load()
    }
  } catch (err) {
    if (current === requestId) error.value = errorMessage(err, '会话加载失败')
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
    if (selected.value?.id === row.id) detailState.error = errorMessage(err, '会话详情加载失败')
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
  return [row.city, row.region, row.country ? countryLabel(row.country) : '']
    .filter(Boolean)
    .join(', ') || '—'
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
    { label: '浏览器', value: session.browser || '—' },
    { label: '操作系统', value: session.os || '—' },
    { label: '设备', value: session.device || '—' },
    { label: '屏幕', value: session.screen || '—' },
    { label: '语言', value: session.language || '—' },
    {
      label: '地区',
      value:
        [session.city, session.region, session.country ? countryLabel(session.country) : '']
          .filter(Boolean)
          .join(', ') || '—',
    },
    { label: '标识 ID', value: session.distinctId || '—' },
    { label: '创建时间', value: formatDateTime(session.createdAt * 1000, timezone.value) },
  ]
})

watch(searchInput, scheduleSearch)
watch(currentRange, () => {
  page.value = 1
  void load()
})
watch(id, (value) => {
  if (value) {
    page.value = 1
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
      title="站点加载失败"
      :message="detailError"
      @retry="retrySite"
    />

    <template v-else>
      <div class="list-toolbar">
        <label class="search-field">
          <span class="sr-only">搜索会话</span>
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
            placeholder="搜索浏览器、地区或会话 ID"
            @keydown.enter.prevent="applySearch"
          />
        </label>
        <button class="btn" type="button" @click="applySearch">查询</button>
        <button
          v-if="appliedSearch"
          class="btn btn-ghost"
          type="button"
          @click="clearSearch"
        >
          清除
        </button>
      </div>

      <section class="list-section">
        <header class="list-header">
          <h2 class="section-title">会话</h2>
          <span class="section-meta num">{{ formatNumber(total) }} 条</span>
        </header>

        <div v-if="loading && rows.length === 0" class="table-skeleton">
          <div v-for="index in 8" :key="index" class="skeleton skeleton-row" />
        </div>

        <ErrorState v-else-if="error && rows.length === 0" :message="error" @retry="load" />

        <EmptyState
          v-else-if="rows.length === 0"
          title="没有匹配的会话"
          description="换个时间范围，或清除搜索条件后重试。"
        />

        <template v-else>
          <div class="table-scroll">
            <table class="data-table">
              <thead>
                <tr>
                  <th>首次访问</th>
                  <th class="align-end">时长</th>
                  <th class="align-end">页面</th>
                  <th class="align-end">事件</th>
                  <th class="align-end">访问</th>
                  <th>地区</th>
                  <th>客户端</th>
                  <th class="col-session">会话</th>
                </tr>
              </thead>
              <tbody>
                <tr
                  v-for="row in rows"
                  :key="row.id"
                  class="clickable-row"
                  tabindex="0"
                  role="button"
                  title="查看会话详情"
                  @click="openSession(row)"
                  @keydown.enter.prevent="openSession(row)"
                  @keydown.space.prevent="openSession(row)"
                >
                  <td class="num nowrap">
                    {{ formatDateTimeShort(row.createdAt * 1000, timezone) }}
                  </td>
                  <td class="num align-end">{{ formatDuration(row.duration) }}</td>
                  <td class="num align-end">{{ formatNumber(row.pageviews) }}</td>
                  <td class="num align-end">{{ formatNumber(row.events) }}</td>
                  <td class="num align-end">{{ formatNumber(row.visits) }}</td>
                  <td>{{ locationLabel(row) }}</td>
                  <td>{{ clientLabel(row) }}</td>
                  <td class="mono nowrap">{{ row.id.slice(0, 8) }}</td>
                </tr>
              </tbody>
            </table>
          </div>

          <div v-if="error" class="inline-error" role="alert">
            {{ error }}
            <button class="btn btn-sm" type="button" @click="load">重试</button>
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
        :title="selected ? `会话 ${selected.id.slice(0, 8)}` : '会话详情'"
        @close="closeDrawer"
      >
        <div v-if="selected" class="drawer-content">
          <section class="detail-section">
            <h3 class="detail-heading">概览</h3>
            <dl class="detail-grid detail-grid-compact">
              <div>
                <dt>首次访问</dt>
                <dd class="num">{{ formatDateTime(selected.createdAt * 1000, timezone) }}</dd>
              </div>
              <div>
                <dt>最后活动</dt>
                <dd class="num">{{ formatDateTime(selected.lastAt * 1000, timezone) }}</dd>
              </div>
              <div>
                <dt>停留时长</dt>
                <dd class="num">{{ formatDuration(selected.duration) }}</dd>
              </div>
              <div>
                <dt>访问次数</dt>
                <dd class="num">{{ formatNumber(selected.visits) }}</dd>
              </div>
              <div>
                <dt>页面数</dt>
                <dd class="num">{{ formatNumber(selected.pageviews) }}</dd>
              </div>
              <div>
                <dt>事件数</dt>
                <dd class="num">{{ formatNumber(selected.events) }}</dd>
              </div>
              <div class="detail-wide">
                <dt>会话 ID</dt>
                <dd class="mono">{{ selected.id }}</dd>
              </div>
            </dl>
          </section>

          <section v-if="sessionMeta.length" class="detail-section">
            <h3 class="detail-heading">访客环境</h3>
            <dl class="detail-grid detail-grid-compact">
              <div v-for="field in sessionMeta" :key="field.label">
                <dt>{{ field.label }}</dt>
                <dd>{{ field.value }}</dd>
              </div>
            </dl>
          </section>

          <section class="detail-section">
            <h3 class="detail-heading">会话属性</h3>
            <pre class="code-block">{{ prettyProps(detailState.data?.session.props) }}</pre>
          </section>

          <section class="detail-section">
            <h3 class="detail-heading">访问时间线</h3>

            <div v-if="detailState.loading" class="timeline-skeleton">
              <div v-for="index in 4" :key="index" class="skeleton skeleton-row" />
            </div>

            <div v-else-if="detailState.error" class="detail-error">
              <p>{{ detailState.error }}</p>
              <button class="btn btn-sm" type="button" @click="openSession(selected)">重试</button>
            </div>

            <EmptyState
              v-else-if="timeline.length === 0"
              title="该会话没有可展示的事件"
              description="事件可能已超出当前时间范围。"
            />

            <ol v-else class="visit-list">
              <li v-for="group in timeline" :key="group.key" class="visit-group">
                <header class="visit-head">
                  <span class="visit-index">访问 {{ group.index }}</span>
                  <span class="visit-time num">
                    {{ formatEventTime(group.visit.startAt, timezone) }} –
                    {{ formatEventTime(group.visit.endAt, timezone) }}
                  </span>
                  <span class="visit-meta num">
                    {{ group.visit.pageviews }} 页面 · {{ group.visit.events }} 事件
                  </span>
                </header>
                <p class="visit-pages">
                  入口 <code>{{ group.visit.entry || '—' }}</code>
                  <span class="visit-arrow" aria-hidden="true">→</span>
                  退出 <code>{{ group.visit.exit || '—' }}</code>
                </p>

                <ol class="timeline">
                  <li
                    v-for="event in group.events"
                    :key="event.id"
                    class="timeline-item"
                  >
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

          <p class="drawer-footnote">时间线按访问分组，组内事件按时间升序排列。</p>
        </div>
      </OverlayPanel>
    </template>
  </div>
</template>
