<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { api } from '../api/client'
import type { AIBreakdown, AITrafficResponse, Filter, FilterField, FilterMatch } from '../api/types'
import AiBreakdownTable from '../components/AiBreakdownTable.vue'
import AiTrendChart from '../components/AiTrendChart.vue'
import ErrorState from '../components/ErrorState.vue'
import FilterBuilder from '../components/FilterBuilder.vue'
import KpiCard from '../components/KpiCard.vue'
import SegmentBar from '../components/SegmentBar.vue'
import { t } from '../i18n'
import { errorMessage } from '../lib/errors'
import { formatDuration, formatNumber, formatRatio } from '../lib/format'
import { currentRange } from '../lib/range'
import { useSite } from '../lib/useSite'
import { useSiteFilters, useSiteMatch } from '../stores/siteFilters'
import { websites } from '../stores/websites'

const { id, timezone, detailError } = useSite()
const filters = useSiteFilters(id)
const matchMode = useSiteMatch(id)

const loading = ref(true)
const error = ref<string | null>(null)
const data = ref<AITrafficResponse | null>(null)
const requestId = ref(0)

async function load(): Promise<void> {
  const siteId = id.value
  if (!siteId) return
  const current = ++requestId.value
  loading.value = true
  error.value = null
  const range = currentRange.value
  try {
    const response = await api.aiTraffic(siteId, {
      startAt: range.startAt,
      endAt: range.endAt,
      filters: filters.value,
      match: matchMode.value,
    })
    if (current !== requestId.value) return
    data.value = response
  } catch (err) {
    if (current !== requestId.value) return
    error.value = errorMessage(err, 'ai.loadFailed')
  } finally {
    if (current === requestId.value) loading.value = false
  }
}

const totals = computed(() => data.value?.totals ?? null)

const kpis = computed(() => {
  const value = totals.value
  if (!value) return []
  return [
    { label: t('ai.kpi.aiVisitors'), value: formatNumber(value.aiVisitors) },
    { label: t('ai.kpi.aiVisits'), value: formatNumber(value.aiVisits) },
    { label: t('ai.kpi.shareOfVisits'), value: formatRatio(value.shareOfVisits) },
    {
      label: t('ai.kpi.bounceRate'),
      value: value.aiVisits > 0 ? formatRatio(value.bounceRate) : '—',
    },
    {
      label: t('ai.kpi.avgDuration'),
      value: value.aiVisits > 0 ? formatDuration(value.avgDuration) : '—',
    },
  ]
})

const channelLabels = computed<Record<string, string>>(() => ({
  'AI assistant': t('ai.channel.assistant'),
  'AI search': t('ai.channel.search'),
  'Paid AI': t('ai.channel.paid'),
}))

const detectionLabels = computed<Record<string, string>>(() => ({
  referrer: t('ai.detection.referrer'),
  utm_source: t('ai.detection.utm_source'),
  referrer_utm: t('ai.detection.referrer_utm'),
  conflicting_utm: t('ai.detection.conflicting_utm'),
  google_tag: t('ai.detection.google_tag'),
  ad_reference: t('ai.detection.ad_reference'),
}))

interface BreakdownSection {
  key: 'providers' | 'entryPages' | 'channels' | 'detections'
  title: string
  field: FilterField
  labels?: Record<string, string>
  rows: AIBreakdown[]
}

const breakdowns = computed<BreakdownSection[]>(() => {
  const value = data.value
  if (!value) return []
  return [
    {
      key: 'providers',
      title: t('ai.breakdown.providers'),
      field: 'ai_provider',
      rows: value.providers,
    },
    {
      key: 'entryPages',
      title: t('ai.breakdown.entryPages'),
      field: 'path',
      rows: value.entryPages,
    },
    {
      key: 'channels',
      title: t('ai.breakdown.channels'),
      field: 'ai_channel',
      labels: channelLabels.value,
      rows: value.channels,
    },
    {
      key: 'detections',
      title: t('ai.breakdown.detections'),
      field: 'ai_detection',
      labels: detectionLabels.value,
      rows: value.detections,
    },
  ]
})

function updateFilters(next: Filter[]): void {
  filters.value = next
  void load()
}

function updateMatch(next: FilterMatch): void {
  matchMode.value = next
  void load()
}

function applySegment(next: Filter[], nextMatch: FilterMatch): void {
  filters.value = [...next]
  matchMode.value = nextMatch
  void load()
}

function toggleBreakdownFilter(section: BreakdownSection, value: string): void {
  const index = filters.value.findIndex(
    (item) => item.field === section.field && item.op === 'eq' && item.value === value,
  )
  filters.value =
    index >= 0
      ? filters.value.filter((_, position) => position !== index)
      : [...filters.value, { field: section.field, op: 'eq', value }]
  void load()
}

function retrySite(): void {
  if (!id.value) return
  void websites.ensure(id.value).then(() => load())
}

watch(currentRange, () => {
  void load()
})

watch(id, (value) => {
  if (!value) return
  data.value = null
  void load()
})

onMounted(() => {
  if (id.value) void load()
})

onBeforeUnmount(() => {
  requestId.value++
})
</script>

<template>
  <div class="page ai-page">
    <ErrorState
      v-if="detailError && !data && !loading"
      :title="t('ai.siteLoadFailed')"
      :message="detailError"
      @retry="retrySite"
    />

    <template v-else>
      <header class="ai-head">
        <h2 class="section-title">{{ t('ai.title') }}</h2>
        <p class="ai-description">{{ t('ai.description') }}</p>
      </header>

      <SegmentBar :website-id="id" :filters="filters" :match="matchMode" @apply="applySegment" />
      <FilterBuilder
        :filters="filters"
        :match="matchMode"
        @update:filters="updateFilters"
        @update:match="updateMatch"
      />

      <ErrorState v-if="error && !data" :message="error" @retry="load" />

      <template v-else>
        <section class="kpi-grid ai-kpi-grid" :aria-label="t('ai.kpiAria')">
          <template v-if="loading && !data">
            <KpiCard v-for="index in 5" :key="`ai-kpi-${index}`" label="" value="" loading />
          </template>
          <template v-else>
            <KpiCard v-for="kpi in kpis" :key="kpi.label" :label="kpi.label" :value="kpi.value" />
          </template>
        </section>

        <section class="chart-section ai-trend-section">
          <div class="section-head">
            <h2 class="section-title">{{ t('ai.trend.title') }}</h2>
          </div>
          <div v-if="loading && !data" class="skeleton chart-skeleton" />
          <AiTrendChart
            v-else-if="data"
            :points="data.series"
            :unit="data.range.unit"
            :timezone="timezone"
          />
        </section>

        <div v-if="data" class="ai-breakdown-grid">
          <AiBreakdownTable
            v-for="section in breakdowns"
            :key="section.key"
            :title="section.title"
            :rows="section.rows"
            :labels="section.labels"
            @select="toggleBreakdownFilter(section, $event)"
          />
        </div>
      </template>
    </template>
  </div>
</template>

<style scoped>
.ai-head {
  padding: 4px 0 14px;
}

.ai-description {
  max-width: 760px;
  margin: 4px 0 0;
  color: var(--text-muted);
  font-size: 13px;
}

.ai-breakdown-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0 24px;
  padding-top: 8px;
}

@media (max-width: 860px) {
  .ai-breakdown-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
