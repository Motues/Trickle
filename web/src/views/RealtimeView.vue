<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { api } from '../api/client'
import type { RealtimeResponse } from '../api/types'
import ErrorState from '../components/ErrorState.vue'
import MetricList from '../components/MetricList.vue'
import TrendChart from '../components/TrendChart.vue'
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
    error.value = errorMessage(err, '实时数据加载失败')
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
  if (!updatedAt.value) return '等待首次数据'
  const seconds = Math.max(0, Math.round((nowTick.value - updatedAt.value) / 1000))
  if (seconds < 5) return '刚刚更新'
  if (seconds < 60) return `${seconds} 秒前更新`
  return `${Math.floor(seconds / 60)} 分钟前更新`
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
      title="站点加载失败"
      :message="detailError"
      @retry="load()"
    />

    <template v-else>
      <div class="realtime-statusbar">
        <p class="realtime-status">
          <span class="live-dot" :class="{ 'is-paused': paused }" aria-hidden="true" />
          <template v-if="paused">页面不可见，已暂停自动刷新</template>
          <template v-else>
            {{ updatedRelative }}
            <span v-if="updatedClock" class="num">· {{ updatedClock }}</span>
          </template>
        </p>
        <p class="realtime-window">统计窗口：最近 5 分钟 · 每 5 秒自动刷新</p>
      </div>

      <div v-if="error" class="notice notice-warn" role="alert">
        <div>
          <p class="notice-title">刷新失败</p>
          <p class="notice-text">
            {{ error }}{{ paused ? '（页面恢复可见后会自动重试）' : '（将按 5 秒间隔重试）' }}
          </p>
        </div>
        <button class="btn btn-sm" type="button" @click="load()">立即重试</button>
      </div>

      <section class="realtime-stats">
        <div class="stat-card">
          <p class="stat-label">当前访客</p>
          <div v-if="loading && !data" class="skeleton stat-skeleton" />
          <p v-else class="stat-value num">{{ formatNumber(data?.visitors ?? 0) }}</p>
        </div>
        <div class="stat-card">
          <p class="stat-label">最近 5 分钟浏览量</p>
          <div v-if="loading && !data" class="skeleton stat-skeleton" />
          <p v-else class="stat-value num">{{ formatNumber(data?.pageviews ?? 0) }}</p>
        </div>
      </section>

      <section class="chart-section">
        <div class="section-head">
          <h2 class="section-title">最近 30 分钟</h2>
          <span class="section-meta">按分钟统计</span>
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

      <section class="metric-grid metric-grid-3" aria-label="实时排行">
        <MetricList
          title="热门页面"
          :values="data?.pages ?? []"
          :loading="loading && !data"
          :filterable="false"
        />
        <MetricList
          title="来源"
          :values="data?.referrers ?? []"
          :loading="loading && !data"
          :filterable="false"
        />
        <MetricList
          title="国家/地区"
          :values="data?.countries ?? []"
          :loading="loading && !data"
          :filterable="false"
          :value-label="countryLabel"
        />
      </section>
    </template>
  </div>
</template>
