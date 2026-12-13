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
import { useSite } from '../lib/useSite'

const POLL_INTERVAL = 5000

const { id, timezone, detailError } = useSite()

const data = ref<RealtimeResponse | null>(null)
const loading = ref(true)
const error = ref<string | null>(null)
const updatedAt = ref(0)
const paused = ref(false)
const nowTick = ref(Date.now())

let pollTimer: number | null = null
let clockTimer: number | null = null

async function load(silent = false): Promise<void> {
  const siteId = id.value
  if (!siteId) return
  if (!silent) loading.value = true
  try {
    data.value = await api.realtime(siteId, 5)
    updatedAt.value = Date.now()
    error.value = null
  } catch (err) {
    error.value = errorMessage(err, 'realtime.loadFailed')
  } finally {
    loading.value = false
    nowTick.value = Date.now()
  }
}

function stopPolling(): void {
  if (pollTimer !== null) {
    window.clearInterval(pollTimer)
    pollTimer = null
  }
}

function startPolling(): void {
  stopPolling()
  paused.value = document.visibilityState !== 'visible'
  if (paused.value) return
  pollTimer = window.setInterval(() => {
    void load(true)
  }, POLL_INTERVAL)
}

function onVisibilityChange(): void {
  if (document.visibilityState === 'visible') {
    paused.value = false
    void load(true)
    startPolling()
    return
  }
  stopPolling()
  paused.value = true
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
  void load()
  startPolling()
  clockTimer = window.setInterval(() => {
    nowTick.value = Date.now()
  }, 1000)
  document.addEventListener('visibilitychange', onVisibilityChange)
})

onBeforeUnmount(() => {
  stopPolling()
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
      @retry="load()"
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
            {{ error }}{{
              paused ? t('realtime.retryWhenVisible') : t('realtime.retryEvery5s')
            }}
          </p>
        </div>
        <button class="btn btn-sm" type="button" @click="load()">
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
