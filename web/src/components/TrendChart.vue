<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import type { Annotation, SeriesPoint } from '../api/types'
import { t } from '../i18n'
import { formatBucketLabel, formatCompact, formatNumber } from '../lib/format'
import type { Granularity } from '../lib/format'

const props = withDefaults(
  defineProps<{
    points: SeriesPoint[]
    granularity: Granularity
    timezone: string
    height?: number
    /** Previous equal-length period, aligned bucket by bucket with points. */
    comparison?: SeriesPoint[]
    /** Timeline annotations to mark on the chart. */
    annotations?: Annotation[]
  }>(),
  { height: 300, comparison: () => [], annotations: () => [] },
)

/** SVG padding: room for the y axis labels and the x axis labels. */
const PAD = { top: 16, right: 8, bottom: 30, left: 44 }
const TOOLTIP_WIDTH = 158

const container = ref<HTMLDivElement | null>(null)
const svg = ref<SVGSVGElement | null>(null)
const width = ref(760)
const hoverIndex = ref<number | null>(null)

let observer: ResizeObserver | null = null
let resizeHandler: (() => void) | null = null

function measure(): void {
  const element = container.value
  if (!element) return
  const next = element.clientWidth
  if (next > 0) width.value = next
}

onMounted(() => {
  measure()
  if (typeof ResizeObserver !== 'undefined' && container.value) {
    observer = new ResizeObserver(() => measure())
    observer.observe(container.value)
    return
  }
  resizeHandler = measure
  window.addEventListener('resize', resizeHandler)
})

onBeforeUnmount(() => {
  observer?.disconnect()
  observer = null
  if (resizeHandler) {
    window.removeEventListener('resize', resizeHandler)
    resizeHandler = null
  }
})

const count = computed(() => props.points.length)

/** A bucket series of only zeros is treated as "no data" rather than plotted. */
const hasData = computed(
  () =>
    props.points.some((point) => point.pageviews > 0 || point.sessions > 0) ||
    props.comparison.some((point) => point.pageviews > 0 || point.sessions > 0),
)

/** Rounds the y axis up to a "nice" step so grid labels stay readable. */
const scale = computed(() => {
  let rawMax = 0
  for (const point of props.points) rawMax = Math.max(rawMax, point.pageviews, point.sessions)
  for (const point of props.comparison) rawMax = Math.max(rawMax, point.pageviews, point.sessions)
  const safeMax = Math.max(rawMax, 1)
  const rough = safeMax / 4
  const magnitude = Math.pow(10, Math.floor(Math.log10(rough)))
  const residual = rough / magnitude
  const step = (residual <= 1 ? 1 : residual <= 2 ? 2 : residual <= 5 ? 5 : 10) * magnitude
  const max = Math.max(step, Math.ceil(safeMax / step) * step)
  return { max, step }
})

const plot = computed(() => {
  const innerW = Math.max(10, width.value - PAD.left - PAD.right)
  const innerH = Math.max(10, props.height - PAD.top - PAD.bottom)
  const baseY = PAD.top + innerH
  const max = scale.value.max
  const total = count.value
  const band = total > 0 ? innerW / total : innerW
  const barWidth = Math.min(26, Math.max(2, band * 0.62))

  const y = (value: number): number => PAD.top + innerH - (value / max) * innerH
  const x = (index: number): number => PAD.left + index * band + (band - barWidth) / 2

  const bars = props.points.map((point, index) => {
    const sessions = Math.max(0, Math.min(point.sessions, point.pageviews))
    const views = Math.max(0, point.pageviews - sessions)
    const sessionsHeight = (sessions / max) * innerH
    const viewsHeight = (views / max) * innerH
    return {
      index,
      x: x(index),
      sessionsY: baseY - sessionsHeight,
      sessionsHeight,
      viewsY: baseY - sessionsHeight - viewsHeight,
      viewsHeight,
    }
  })

  const ticks = Array.from({ length: Math.floor(max / scale.value.step) + 1 }, (_, index) => {
    const value = index * scale.value.step
    return { value, y: y(value) }
  })

  return {
    innerW,
    innerH,
    baseY,
    band,
    barWidth,
    x,
    y,
    bars,
    ticks,
  }
})

/** Bucket-center x for index in the current series. */
function centerX(index: number): number {
  return plot.value.x(index) + plot.value.barWidth / 2
}

const hasComparison = computed(() =>
  props.comparison.some((point) => point.pageviews > 0 || point.sessions > 0),
)

/** Polyline paths for the previous period, aligned by bucket index. */
const compareGeometry = computed(() => {
  if (!hasComparison.value || props.points.length === 0) return null
  const total = Math.min(props.points.length, props.comparison.length)
  if (total === 0) return null
  const views: string[] = []
  const sessions: string[] = []
  for (let index = 0; index < total; index++) {
    const point = props.comparison[index]
    const x = centerX(index)
    views.push(
      `${index === 0 ? 'M' : 'L'}${x.toFixed(1)} ${plot.value.y(point.pageviews).toFixed(1)}`,
    )
    sessions.push(
      `${index === 0 ? 'M' : 'L'}${x.toFixed(1)} ${plot.value.y(Math.min(point.sessions, point.pageviews)).toFixed(1)}`,
    )
  }
  return { views: views.join(' '), sessions: sessions.join(' ') }
})

/** Resolves each annotation to the bucket that contains its timestamp. */
const annotationMarkers = computed(() => {
  const points = props.points
  const annotations = props.annotations ?? []
  if (points.length === 0 || annotations.length === 0) return []
  const markers: { id: string; x: number; category: string; title: string; label: string }[] = []
  for (const annotation of annotations) {
    if (annotation.at < points[0].t) continue
    let low = 0
    let high = points.length - 1
    while (low < high) {
      const mid = Math.floor((low + high + 1) / 2)
      if (points[mid].t <= annotation.at) low = mid
      else high = mid - 1
    }
    markers.push({
      id: annotation.id,
      x: centerX(low),
      category: annotation.category,
      title: annotation.title,
      label: annotation.title,
    })
  }
  return markers
})

const labels = computed(() => {
  const total = count.value
  if (total === 0) return []
  const target = width.value < 560 ? 3 : 6
  const labelCount = Math.min(target, total)
  const indices: number[] = []
  if (labelCount <= 1) {
    indices.push(0)
  } else {
    for (let index = 0; index < labelCount; index++) {
      indices.push(Math.round((index * (total - 1)) / (labelCount - 1)))
    }
  }
  const long = total > 48
  return indices.map((index, position) => ({
    index,
    x: plot.value.x(index) + plot.value.barWidth / 2,
    anchor: position === 0 ? 'start' : position === indices.length - 1 ? 'end' : 'middle',
    text: formatBucketLabel(props.points[index].t, props.granularity, props.timezone, long),
  }))
})

const hoverPoint = computed<SeriesPoint | null>(() => {
  if (hoverIndex.value === null) return null
  return props.points[hoverIndex.value] ?? null
})

const hoverComparison = computed<SeriesPoint | null>(() => {
  if (hoverIndex.value === null || !hasComparison.value) return null
  return props.comparison[hoverIndex.value] ?? null
})

const hoverX = computed(() =>
  hoverIndex.value === null ? 0 : plot.value.x(hoverIndex.value) + plot.value.barWidth / 2,
)

const hoverBandX = computed(() =>
  hoverIndex.value === null ? 0 : PAD.left + hoverIndex.value * plot.value.band,
)

const hoverLabel = computed(() =>
  hoverPoint.value
    ? formatBucketLabel(hoverPoint.value.t, props.granularity, props.timezone, true)
    : '',
)

const tooltipStyle = computed(() => {
  if (hoverIndex.value === null) return { left: '0px', top: '0px' }
  const left = Math.min(
    Math.max(hoverX.value + 12, 8),
    Math.max(8, width.value - TOOLTIP_WIDTH - 8),
  )
  return { left: `${left}px`, top: `${PAD.top + 4}px` }
})

const ariaLabel = computed(() => {
  const total = props.points.reduce((sum, point) => sum + point.pageviews, 0)
  return t('components.chart.aria', { points: props.points.length, views: total })
})

function handlePointer(event: PointerEvent): void {
  const element = svg.value
  if (!element || count.value === 0) return
  const rect = element.getBoundingClientRect()
  const scaleX = width.value / Math.max(rect.width, 1)
  const localX = (event.clientX - rect.left) * scaleX
  const ratio = (localX - PAD.left) / Math.max(plot.value.band * count.value, 1)
  const index = Math.floor(ratio * count.value)
  hoverIndex.value = Math.min(Math.max(index, 0), count.value - 1)
}

function stepHover(direction: number): void {
  if (count.value === 0) return
  const current = hoverIndex.value ?? (direction > 0 ? -1 : count.value)
  hoverIndex.value = Math.min(Math.max(current + direction, 0), count.value - 1)
}

function clearHover(): void {
  hoverIndex.value = null
}
</script>

<template>
  <div ref="container" class="chart">
    <svg
      v-if="hasData"
      ref="svg"
      class="chart-svg"
      :viewBox="`0 0 ${width} ${height}`"
      :style="{ height: `${height}px` }"
      role="img"
      :aria-label="ariaLabel"
      tabindex="0"
      @pointermove="handlePointer"
      @pointerdown="handlePointer"
      @pointerleave="clearHover"
      @blur="clearHover"
      @keydown.left.prevent="stepHover(-1)"
      @keydown.right.prevent="stepHover(1)"
      @keydown.esc="clearHover"
    >
      <g class="chart-grid">
        <line
          v-for="tick in plot.ticks"
          :key="`grid-${tick.value}`"
          :x1="PAD.left"
          :x2="width - PAD.right"
          :y1="tick.y"
          :y2="tick.y"
        />
        <text
          v-for="tick in plot.ticks"
          :key="`grid-label-${tick.value}`"
          :x="PAD.left - 10"
          :y="tick.y + 3.5"
          text-anchor="end"
          class="chart-axis-text"
        >
          {{ formatCompact(tick.value) }}
        </text>
      </g>

      <rect
        v-if="hoverIndex !== null"
        class="chart-hover-band"
        :x="hoverBandX"
        :y="PAD.top"
        :width="plot.band"
        :height="plot.innerH"
      />

      <g class="chart-bars">
        <template v-for="bar in plot.bars" :key="`bar-${bar.index}`">
          <rect
            v-if="bar.sessionsHeight > 0"
            class="chart-bar chart-bar-sessions"
            :x="bar.x"
            :y="bar.sessionsY"
            :width="plot.barWidth"
            :height="bar.sessionsHeight"
          />
          <rect
            v-if="bar.viewsHeight > 0"
            class="chart-bar chart-bar-views"
            :x="bar.x"
            :y="bar.viewsY"
            :width="plot.barWidth"
            :height="bar.viewsHeight"
          />
        </template>
      </g>

      <g v-if="compareGeometry" class="chart-compare" aria-hidden="true">
        <path class="chart-compare-line chart-compare-views" :d="compareGeometry.views" />
        <path class="chart-compare-line chart-compare-sessions" :d="compareGeometry.sessions" />
      </g>

      <g v-if="annotationMarkers.length" class="chart-annotations">
        <g
          v-for="marker in annotationMarkers"
          :key="marker.id"
          class="chart-annotation"
          :data-category="marker.category"
        >
          <title>{{ t('annotations.chartLabel', { title: marker.title }) }}</title>
          <line
            class="chart-annotation-line"
            :x1="marker.x"
            :x2="marker.x"
            :y1="PAD.top"
            :y2="plot.baseY"
          />
          <circle class="chart-annotation-dot" :cx="marker.x" :cy="PAD.top" r="3.5" />
        </g>
      </g>

      <g class="chart-axis">
        <text
          v-for="label in labels"
          :key="`x-${label.index}`"
          :x="label.x"
          :y="height - 9"
          :text-anchor="label.anchor"
          class="chart-axis-text"
        >
          {{ label.text }}
        </text>
      </g>
    </svg>

    <div v-else class="chart-empty">
      <p>{{ t('components.chart.empty') }}</p>
      <p class="small">{{ t('components.chart.emptyHint') }}</p>
    </div>

    <div v-if="hoverPoint" class="chart-tooltip" :style="tooltipStyle">
      <p class="chart-tooltip-time num">{{ hoverLabel }}</p>
      <p class="chart-tooltip-row">
        <span class="chart-swatch chart-swatch-session" aria-hidden="true" />
        <span>{{ t('components.metric.visitors') }}</span>
        <strong class="num">{{ formatNumber(hoverPoint.sessions) }}</strong>
      </p>
      <p class="chart-tooltip-row">
        <span class="chart-swatch chart-swatch-pv" aria-hidden="true" />
        <span>{{ t('components.metric.pageviews') }}</span>
        <strong class="num">{{ formatNumber(hoverPoint.pageviews) }}</strong>
      </p>
      <template v-if="hoverComparison">
        <p class="chart-tooltip-row">
          <span class="chart-swatch chart-swatch-compare-session" aria-hidden="true" />
          <span>{{ t('components.chart.previousVisitors') }}</span>
          <strong class="num">{{ formatNumber(hoverComparison.sessions) }}</strong>
        </p>
        <p class="chart-tooltip-row">
          <span class="chart-swatch chart-swatch-compare-pv" aria-hidden="true" />
          <span>{{ t('components.chart.previousPageviews') }}</span>
          <strong class="num">{{ formatNumber(hoverComparison.pageviews) }}</strong>
        </p>
      </template>
    </div>

    <div v-if="hasData" class="chart-legend" aria-hidden="true">
      <span class="legend-item">
        <span class="legend-swatch legend-session" />
        {{ t('components.metric.visitors') }}
      </span>
      <span class="legend-item">
        <span class="legend-swatch legend-pv" />
        {{ t('components.metric.pageviews') }}
      </span>
      <template v-if="hasComparison">
        <span class="legend-item">
          <span class="legend-swatch legend-compare-session" />
          {{ t('components.chart.previousVisitors') }}
        </span>
        <span class="legend-item">
          <span class="legend-swatch legend-compare-pv" />
          {{ t('components.chart.previousPageviews') }}
        </span>
      </template>
    </div>
  </div>
</template>
