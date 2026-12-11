<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { api } from '../api/client'
import type { EventRecord } from '../api/types'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import OverlayPanel from '../components/OverlayPanel.vue'
import PaginationBar from '../components/PaginationBar.vue'
import { errorMessage } from '../lib/errors'
import { formatDateTime, formatDateTimeShort, formatEventTime, formatNumber } from '../lib/format'
import { currentRange } from '../lib/range'
import { useSite } from '../lib/useSite'
import { websites } from '../stores/websites'

const { id, timezone, detailError } = useSite()

const searchInput = ref('')
const eventInput = ref('')
const appliedSearch = ref('')
const appliedEvent = ref('')
const page = ref(1)
const pageSize = ref(50)
const rows = ref<EventRecord[]>([])
const total = ref(0)
const loading = ref(true)
const error = ref<string | null>(null)
const selected = ref<EventRecord | null>(null)

let requestId = 0
let debounceTimer: number | null = null

function applySearch(): void {
  if (debounceTimer !== null) {
    window.clearTimeout(debounceTimer)
    debounceTimer = null
  }
  appliedSearch.value = searchInput.value.trim()
  appliedEvent.value = eventInput.value.trim()
  page.value = 1
  void load()
}

function scheduleSearch(): void {
  if (debounceTimer !== null) window.clearTimeout(debounceTimer)
  debounceTimer = window.setTimeout(applySearch, 300)
}

function resetAll(): void {
  searchInput.value = ''
  eventInput.value = ''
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
    const response = await api.events(siteId, {
      startAt: range.startAt,
      endAt: range.endAt,
      page: page.value,
      pageSize: pageSize.value,
      search: appliedSearch.value || undefined,
      event: appliedEvent.value || undefined,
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
    if (current === requestId) error.value = errorMessage(err, '事件加载失败')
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

function eventTypeLabel(type: number): string {
  if (type === 1) return '页面浏览'
  if (type === 2) return '自定义事件'
  if (type === 5) return '性能'
  return `类型 ${type}`
}

function prettyProps(raw: string): string {
  if (!raw) return '{}'
  try {
    return JSON.stringify(JSON.parse(raw), null, 2)
  } catch {
    return raw
  }
}

const hasFilters = computed(() => appliedSearch.value !== '' || appliedEvent.value !== '')

const eventUtm = computed(() => {
  const event = selected.value
  if (!event) return []
  return [
    { label: 'UTM 来源', value: event.utmSource || '—' },
    { label: 'UTM 媒介', value: event.utmMedium || '—' },
    { label: 'UTM 活动', value: event.utmCampaign || '—' },
    { label: 'UTM 内容', value: event.utmContent || '—' },
    { label: 'UTM 关键词', value: event.utmTerm || '—' },
  ]
})

const performanceFields = computed(() => {
  const event = selected.value
  if (!event) return []
  const format = (value: number | null, unit: string): string =>
    value === null || !Number.isFinite(value) ? '—' : `${value}${unit}`
  return [
    { label: 'LCP', value: format(event.lcp, ' s') },
    { label: 'INP', value: format(event.inp, ' ms') },
    { label: 'CLS', value: event.cls === null ? '—' : String(event.cls) },
    { label: 'FCP', value: format(event.fcp, ' s') },
    { label: 'TTFB', value: format(event.ttfb, ' s') },
  ]
})

watch([searchInput, eventInput], scheduleSearch)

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
          <span class="sr-only">搜索</span>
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
            placeholder="搜索路径、标题、事件名或来源"
            @keydown.enter.prevent="applySearch"
          />
        </label>

        <label class="filter-field">
          <span class="field-inline-label">事件名</span>
          <input
            v-model="eventInput"
            class="input"
            type="text"
            placeholder="精确匹配，例如 signup"
            spellcheck="false"
            @keydown.enter.prevent="applySearch"
          />
        </label>

        <button class="btn" type="button" @click="applySearch">查询</button>
        <button v-if="hasFilters" class="btn btn-ghost" type="button" @click="resetAll">
          清除筛选
        </button>
      </div>

      <section class="list-section">
        <header class="list-header">
          <h2 class="section-title">事件</h2>
          <span class="section-meta num">{{ formatNumber(total) }} 条</span>
        </header>

        <div v-if="loading && rows.length === 0" class="table-skeleton">
          <div v-for="index in 8" :key="index" class="skeleton skeleton-row" />
        </div>

        <ErrorState v-else-if="error && rows.length === 0" :message="error" @retry="load" />

        <EmptyState
          v-else-if="rows.length === 0"
          title="没有匹配的事件"
          description="换个时间范围，或清除搜索条件后重试。"
        />

        <template v-else>
          <div class="table-scroll">
            <table class="data-table">
              <thead>
                <tr>
                  <th class="col-time">时间</th>
                  <th>路径</th>
                  <th>标题</th>
                  <th>事件 / 标签</th>
                  <th>来源</th>
                  <th class="col-session">会话</th>
                </tr>
              </thead>
              <tbody>
                <tr
                  v-for="event in rows"
                  :key="event.id"
                  class="clickable-row"
                  tabindex="0"
                  role="button"
                  title="查看事件详情"
                  @click="selected = event"
                  @keydown.enter.prevent="selected = event"
                  @keydown.space.prevent="selected = event"
                >
                  <td class="num nowrap">{{ formatDateTimeShort(event.createdAt * 1000, timezone) }}</td>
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
            <button class="btn btn-sm" type="button" @click="load">重试</button>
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
        :open="selected !== null"
        variant="drawer"
        :title="selected ? `事件 #${selected.id}` : '事件详情'"
        @close="selected = null"
      >
        <div v-if="selected" class="drawer-content">
          <section class="detail-section">
            <h3 class="detail-heading">基本信息</h3>
            <dl class="detail-grid">
              <div>
                <dt>时间</dt>
                <dd class="num">{{ formatDateTime(selected.createdAt * 1000, timezone) }}</dd>
              </div>
              <div>
                <dt>事件类型</dt>
                <dd>{{ eventTypeLabel(selected.eventType) }}</dd>
              </div>
              <div>
                <dt>事件名</dt>
                <dd>{{ selected.eventName || '—' }}</dd>
              </div>
              <div>
                <dt>标签</dt>
                <dd>{{ selected.tag || '—' }}</dd>
              </div>
              <div class="detail-wide">
                <dt>会话 ID</dt>
                <dd class="mono">{{ selected.sessionId }}</dd>
              </div>
              <div class="detail-wide">
                <dt>访问 ID</dt>
                <dd class="mono">{{ selected.visitId }}</dd>
              </div>
            </dl>
          </section>

          <section class="detail-section">
            <h3 class="detail-heading">页面</h3>
            <dl class="detail-grid">
              <div class="detail-wide">
                <dt>路径</dt>
                <dd class="mono">{{ selected.urlPath || '/' }}</dd>
              </div>
              <div class="detail-wide">
                <dt>查询参数</dt>
                <dd class="mono">{{ selected.urlQuery || '—' }}</dd>
              </div>
              <div class="detail-wide">
                <dt>标题</dt>
                <dd>{{ selected.pageTitle || '—' }}</dd>
              </div>
              <div class="detail-wide">
                <dt>主机名</dt>
                <dd class="mono">{{ selected.hostname || '—' }}</dd>
              </div>
            </dl>
          </section>

          <section class="detail-section">
            <h3 class="detail-heading">来源</h3>
            <dl class="detail-grid">
              <div>
                <dt>来源域名</dt>
                <dd>{{ selected.referrerDomain || '(direct)' }}</dd>
              </div>
              <div>
                <dt>来源路径</dt>
                <dd class="mono">{{ selected.referrerPath || '—' }}</dd>
              </div>
              <div v-for="field in eventUtm" :key="field.label">
                <dt>{{ field.label }}</dt>
                <dd>{{ field.value }}</dd>
              </div>
            </dl>
          </section>

          <section class="detail-section">
            <h3 class="detail-heading">属性（props）</h3>
            <pre class="code-block">{{ prettyProps(selected.props) }}</pre>
          </section>

          <section class="detail-section">
            <h3 class="detail-heading">性能指标</h3>
            <dl class="detail-grid detail-grid-compact">
              <div v-for="field in performanceFields" :key="field.label">
                <dt>{{ field.label }}</dt>
                <dd class="num">{{ field.value }}</dd>
              </div>
            </dl>
          </section>

          <p class="drawer-footnote">
            事件 #{{ selected.id }} · 站点 {{ selected.websiteId }} · 采集时间
            {{ formatEventTime(selected.createdAt, timezone) }}
          </p>
        </div>
      </OverlayPanel>
    </template>
  </div>
</template>
