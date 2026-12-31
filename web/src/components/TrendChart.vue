<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import type { Annotation, SeriesPoint } from '../api/types'
import { t } from '../i18n'
import { bucketZoom, isZoomableGranularity } from '../lib/chart'
import type { ChartZoomPayload } from '../lib/chart'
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
    /** Comparison window label: previous period or same period last year. */
    compareMode?: 'prev' | 'yoy'
    /** Timeline annotations to mark on the chart. */
    annotations?: Annotation[]
    /** End of the active range; the last bucket ends here when zooming. */
    rangeEndAt?: number
  }>(),
  {
    height: 300,
    comparison: () => [],
    compareMode: 'prev',
    annotations: () => [],
    rangeEndAt: 0,
  },
)

const emit = defineEmits<{ (e: 'zoom', payload: ChartZoomPayload): void }>()

const comparisonLabels = computed(() =>
  props.compareMode === 'yoy'
    ? {
        visitors: t('components.chart.previousYearVisitors'),
        pageviews: t('components.chart.previousYearPageviews'),
      }
    : {
        visitors: t('components.chart.previousVisitors'),
        pageviews: t('components.chart.previousPageviews'),
      },
)

/** SVG padding: room for the y axis labels and the x axis labels. */
const PAD = { top: 16, right: 8, bottom: 30, left: 44 }
const TOOLTIP_WIDTH = 170

const container = ref<HTMLDivElement | null>(null)
const svg = ref<SVGSVGElement | null>(null)
const tooltip = ref<HTMLDivElement | null>(null)
const width = ref(760)
const hoverIndex = ref<number | null>(null)
/** Bucket pinned by a click/tap/Enter; pointer moves do not change it. */
const pinnedIndex = ref<number | null>(null)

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
  document.addEventListener('pointerdown', onDocumentPointerDown)
  document.addEventListener('keydown', onDocumentKeydown)
  if (typeof ResizeObserver !== 'undefined' && container.value) {
    observer = new ResizeObserver(() => measure())
    observer.observe(container.value)
    return
  }
  resizeHandler = measure
  window.addEventListener('resize', resizeHandler)
})

onBeforeUnmount(() => {
  document.removeEventListener('pointerdown', onDocumentPointerDown)
  document.removeEventListener('keydown', onDocumentKeydown)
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

/** The bucket currently shown in the tooltip: pinned wins over hover. */
const activeIndex = computed(() => pinnedIndex.value ?? hoverIndex.value)

const activePoint = computed<SeriesPoint | null>(() => {
  if (activeIndex.value === null) return null
  return props.points[activeIndex.value] ?? null
})

const activeComparison = computed<SeriesPoint | null>(() => {
  if (activeIndex.value === null || !hasComparison.value) return null
  return props.comparison[activeIndex.value] ?? null
})

const activeX = computed(() =>
  activeIndex.value === null ? 0 : plot.value.x(activeIndex.value) + plot.value.barWidth / 2,
)

const activeBandX = computed(() =>
  activeIndex.value === null ? 0 : PAD.left + activeIndex.value * plot.value.band,
)

const activeLabel = computed(() =>
  activePoint.value
    ? formatBucketLabel(activePoint.value.t, props.granularity, props.timezone, true)
    : '',
)

const tooltipStyle = computed(() => {
  if (activeIndex.value === null) return { left: '0px', top: '0px' }
  const left = Math.min(
    Math.max(activeX.value + 12, 8),
    Math.max(8, width.value - TOOLTIP_WIDTH - 8),
  )
  return { left: `${left}px`, top: `${PAD.top + 4}px` }
})

const ariaLabel = computed(() => {
  const total = props.points.reduce((sum, point) => sum + point.pageviews, 0)
  return t('components.chart.aria', { points: props.points.length, views: total })
})

/** Only day/week/month charts can be zoomed into a bucket. */
const zoomable = computed(() => isZoomableGranularity(props.granularity))

const activeZoom = computed<ChartZoomPayload | null>(() => {
  if (!zoomable.value || activeIndex.value === null) return null
  return bucketZoom(props.points, activeIndex.value, props.rangeEndAt)
})

/** Resolves the bucket under a pointer event, clamping outside the plot. */
function indexFromEvent(event: MouseEvent | PointerEvent): number | null {
  const element = svg.value
  if (!element || count.value === 0) return null
  const rect = element.getBoundingClientRect()
  const scaleX = width.value / Math.max(rect.width, 1)
  const localX = (event.clientX - rect.left) * scaleX
  const ratio = (localX - PAD.left) / Math.max(plot.value.band * count.value, 1)
  const index = Math.floor(ratio * count.value)
  return Math.min(Math.max(index, 0), count.value - 1)
}

function handlePointer(event: PointerEvent): void {
  // A pinned tooltip ignores pointer movement; clicking another bucket moves it.
  if (pinnedIndex.value !== null) return
  const index = indexFromEvent(event)
  if (index === null) return
  hoverIndex.value = index
}

/** Single click/tap pins the tooltip to the bucket under the pointer. */
function handleClick(event: MouseEvent): void {
  const index = indexFromEvent(event)
  if (index === null) return
  pinnedIndex.value = index
  hoverIndex.value = index
}

function zoomInto(payload: ChartZoomPayload | null): void {
  if (!payload) return
  emit('zoom', payload)
  pinnedIndex.value = null
  hoverIndex.value = null
}

/** Double click zooms on day/week/month charts; hour/minute only pins. */
function handleDoubleClick(event: MouseEvent): void {
  if (!zoomable.value) return
  const index = indexFromEvent(event)
  if (index === null) return
  zoomInto(bucketZoom(props.points, index, props.rangeEndAt))
}

function zoomActive(): void {
  zoomInto(activeZoom.value)
}

/** Leaving the chart clears hover unless the tooltip is pinned or entered. */
function handleLeave(event: PointerEvent): void {
  if (pinnedIndex.value !== null) return
  const related = event.relatedTarget
  if (related instanceof Node && tooltip.value?.contains(related)) return
  hoverIndex.value = null
}

function handleTooltipLeave(): void {
  if (pinnedIndex.value === null) hoverIndex.value = null
}

function stepHover(direction: number): void {
  if (count.value === 0) return
  const current = activeIndex.value ?? (direction > 0 ? -1 : count.value)
  const next = Math.min(Math.max(current + direction, 0), count.value - 1)
  hoverIndex.value = next
  if (pinnedIndex.value !== null) pinnedIndex.value = next
}

/** Enter toggles whether the active bucket stays pinned. */
function togglePin(): void {
  if (count.value === 0) return
  if (pinnedIndex.value !== null) {
    pinnedIndex.value = null
    hoverIndex.value = null
    return
  }
  if (hoverIndex.value === null) hoverIndex.value = 0
  pinnedIndex.value = hoverIndex.value
}

function clearHover(): void {
  hoverIndex.value = null
}

/** Escape or a click outside the chart clears both hover and pin. */
function clearPinned(): void {
  pinnedIndex.value = null
  hoverIndex.value = null
}

function onDocumentPointerDown(event: PointerEvent): void {
  if (pinnedIndex.value === null) return
  const target = event.target
  if (target instanceof Node && container.value?.contains(target)) return
  clearPinned()
}

function onDocumentKeydown(event: KeyboardEvent): void {
  if (event.key === 'Escape' && pinnedIndex.value !== null) clearPinned()
}

watch(
  () => props.points,
  () => {
    pinnedIndex.value = null
    hoverIndex.value = null
  },
)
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
      @pointerleave="handleLeave"
      @click="handleClick"
      @dblclick="handleDoubleClick"
      @blur="clearHover"
      @keydown.left.prevent="stepHover(-1)"
      @keydown.right.prevent="stepHover(1)"
      @keydown.enter.prevent="togglePin"
      @keydown.space.prevent="togglePin"
      @keydown.esc="clearPinned"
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
        v-if="activeIndex !== null"
        class="chart-hover-band"
        :class="{ 'is-pinned': pinnedIndex !== null }"
        :x="activeBandX"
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

    <div
      v-if="activePoint"
      ref="tooltip"
      class="chart-tooltip"
      :class="{ 'is-pinned': pinnedIndex !== null }"
      :style="tooltipStyle"
      @pointerleave="handleTooltipLeave"
    >
      <p class="chart-tooltip-time num">{{ activeLabel }}</p>
      <p class="chart-tooltip-row">
        <span class="chart-swatch chart-swatch-session" aria-hidden="true" />
        <span>{{ t('components.metric.visitors') }}</span>
        <strong class="num">{{ formatNumber(activePoint.sessions) }}</strong>
      </p>
      <p class="chart-tooltip-row">
        <span class="chart-swatch chart-swatch-pv" aria-hidden="true" />
        <span>{{ t('components.metric.pageviews') }}</span>
        <strong class="num">{{ formatNumber(activePoint.pageviews) }}</strong>
      </p>
      <template v-if="activeComparison">
        <p class="chart-tooltip-row">
          <span class="chart-swatch chart-swatch-compare-session" aria-hidden="true" />
          <span>{{ comparisonLabels.visitors }}</span>
          <strong class="num">{{ formatNumber(activeComparison.sessions) }}</strong>
        </p>
        <p class="chart-tooltip-row">
          <span class="chart-swatch chart-swatch-compare-pv" aria-hidden="true" />
          <span>{{ comparisonLabels.pageviews }}</span>
          <strong class="num">{{ formatNumber(activeComparison.pageviews) }}</strong>
        </p>
      </template>
      <button
        v-if="activeZoom"
        class="btn btn-sm chart-tooltip-zoom"
        type="button"
        :title="t('components.chart.zoomAria')"
        :aria-label="t('components.chart.zoomAria')"
        @click="zoomActive"
      >
        {{ t('components.chart.zoom') }}
      </button>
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
          {{ comparisonLabels.visitors }}
        </span>
        <span class="legend-item">
          <span class="legend-swatch legend-compare-pv" />
          {{ comparisonLabels.pageviews }}
        </span>
      </template>
    </div>
  </div>
</template>
