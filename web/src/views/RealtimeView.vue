<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { api } from '../api/client'
import type { RealtimeResponse } from '../api/types'
import ErrorState from '../components/ErrorState.vue'
import MetricList from '../components/MetricList.vue'
import TrendChart from '../components/TrendChart.vue'
import { t } from '../i18n'
import { countryLabel } from '../lib/countries'
import { errorMessage } from '../lib/errors'
import { formatNumber, formatTime } from '../lib/format'
import { createPoller } from '../lib/polling'
import { openRealtimeStream } from '../lib/realtime-stream'
import { useSite } from '../lib/useSite'

const POLL_INTERVAL = 5000
const MAX_BACKOFF = 30_000

const { id, timezone, detailError } = useSite()

const data = ref<RealtimeResponse | null>(null)
const loading = ref(true)
const error = ref<string | null>(null)
const updatedAt = ref(0)
const paused = ref(false)
const nowTick = ref(Date.now())

let clockTimer: number | null = null
let started = false
let streamActive = false
let stopStream: (() => void) | null = null
let pollingActive = false

function applyRealtime(result: RealtimeResponse): void {
  data.value = result
  updatedAt.value = Date.now()
  error.value = null
  loading.value = false
  nowTick.value = Date.now()
}

async function load(signal: AbortSignal): Promise<void> {
  const siteId = id.value
  if (!siteId) return
  try {
    const result = await api.realtime(siteId, 5, signal)
    if (signal.aborted) return
    data.value = result
    updatedAt.value = Date.now()
    error.value = null
  } finally {
    loading.value = false
    nowTick.value = Date.now()
  }
}

const poller = createPoller({
  intervalMs: POLL_INTERVAL,
  maxBackoffMs: MAX_BACKOFF,
  run: load,
  onError: (err) => {
    error.value = errorMessage(err, 'realtime.loadFailed')
    nowTick.value = Date.now()
  },
})

function startPolling(): void {
  if (pollingActive) return
  pollingActive = true
  poller.start()
  if (document.visibilityState !== 'visible') {
    paused.value = true
    poller.pause()
  }
}

function closeStream(): void {
  stopStream?.()
  stopStream = null
  streamActive = false
}

function openStream(): void {
  const siteId = id.value
  if (!siteId || streamActive) return
  streamActive = true
  paused.value = false
  stopStream = openRealtimeStream(
    `/api/websites/${encodeURIComponent(siteId)}/realtime/stream?minutes=5`,
    {
      onData: (payload) => applyRealtime(payload as RealtimeResponse),
      onFallback: () => {
        stopStream = null
        streamActive = false
        startPolling()
      },
    },
  )
}

function retryNow(): void {
  if (!data.value) loading.value = true
  if (pollingActive) {
    void poller.refresh()
    return
  }
  closeStream()
  if (document.visibilityState === 'visible') openStream()
}

function onVisibilityChange(): void {
  if (document.visibilityState === 'visible') {
    paused.value = false
    if (pollingActive) {
      poller.resume()
      return
    }
    if (!started) {
      started = true
      openStream()
      return
    }
    if (!streamActive) openStream()
    return
  }
  paused.value = true
  if (pollingActive) {
    poller.pause()
    return
  }
  closeStream()
}

const updatedRelative = computed(() => {
  if (!updatedAt.value) return t('realtime.waitingFirst')
  const seconds = Math.max(0, Math.round((nowTick.value - updatedAt.value) / 1000))
  if (seconds < 5) return t('realtime.updatedJustNow')
  if (seconds < 60) return t('realtime.updatedSeconds', { seconds })
  return t('realtime.updatedMinutes', { minutes: Math.floor(seconds / 60) })
})

const updatedClock = computed(() =>
  updatedAt.value ? formatTime(updatedAt.value, timezone.value) : '',
)

onMounted(() => {
  started = true
  if (document.visibilityState === 'visible') openStream()
  else paused.value = true
  clockTimer = window.setInterval(() => {
    nowTick.value = Date.now()
  }, 1000)
  document.addEventListener('visibilitychange', onVisibilityChange)
})

onBeforeUnmount(() => {
  closeStream()
  poller.stop()
  if (clockTimer !== null) {
    window.clearInterval(clockTimer)
    clockTimer = null
  }
  document.removeEventListener('visibilitychange', onVisibilityChange)
})
</script>

<template>
  <div class="page">
    <ErrorState
      v-if="detailError && !data && error"
      :title="t('sites.loadTitle')"
      :message="detailError"
      @retry="retryNow"
    />

    <template v-else>
      <div class="realtime-statusbar">
        <p class="realtime-status">
          <span class="live-dot" :class="{ 'is-paused': paused }" aria-hidden="true" />
          <template v-if="paused">{{ t('realtime.paused') }}</template>
          <template v-else>
            {{ updatedRelative }}
            <span v-if="updatedClock" class="num">· {{ updatedClock }}</span>
          </template>
        </p>
        <p class="realtime-window">{{ t('realtime.window') }}</p>
      </div>

      <div v-if="error" class="notice notice-warn" role="alert">
        <div>
          <p class="notice-title">{{ t('realtime.refreshFailed') }}</p>
          <p class="notice-text">
            {{ error }}{{ paused ? t('realtime.retryWhenVisible') : t('realtime.retryAutomatic') }}
          </p>
        </div>
        <button class="btn btn-sm" type="button" @click="retryNow">
          {{ t('realtime.retryNow') }}
        </button>
      </div>

      <section class="realtime-stats">
        <div class="stat-card">
          <p class="stat-label">{{ t('realtime.visitorsNow') }}</p>
          <div v-if="loading && !data" class="skeleton stat-skeleton" />
          <p v-else class="stat-value num">{{ formatNumber(data?.visitors ?? 0) }}</p>
        </div>
        <div class="stat-card">
          <p class="stat-label">{{ t('realtime.pageviews5m') }}</p>
          <div v-if="loading && !data" class="skeleton stat-skeleton" />
          <p v-else class="stat-value num">{{ formatNumber(data?.pageviews ?? 0) }}</p>
        </div>
      </section>

      <section class="chart-section">
        <div class="section-head">
          <h2 class="section-title">{{ t('realtime.last30m') }}</h2>
          <span class="section-meta">{{ t('realtime.byMinute') }}</span>
        </div>
        <div class="chart-body">
          <div v-if="loading && !data" class="skeleton chart-skeleton" />
          <TrendChart
            v-else
            :points="data?.series ?? []"
            granularity="minute"
            :timezone="timezone"
            :height="240"
          />
        </div>
      </section>

      <section class="metric-grid metric-grid-3" :aria-label="t('realtime.rankingsAria')">
        <MetricList
          :title="t('realtime.topPages')"
          :values="data?.pages ?? []"
          :loading="loading && !data"
          :filterable="false"
        />
        <MetricList
          :title="t('metrics.referrer')"
          :values="data?.referrers ?? []"
          :loading="loading && !data"
          :filterable="false"
        />
        <MetricList
          :title="t('metrics.country')"
          :values="data?.countries ?? []"
          :loading="loading && !data"
          :filterable="false"
          :value-label="countryLabel"
        />
      </section>
    </template>
  </div>
</template>
