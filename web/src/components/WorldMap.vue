<script setup lang="ts">
import { computed, ref } from 'vue'
import type { MetricValue } from '../api/types'
import {
  WORLD_MAP_ISLANDS,
  WORLD_MAP_PATHS,
  WORLD_MAP_SEA_LINE,
  WORLD_MAP_VIEWBOX,
} from '../assets/world-map'
import { t } from '../i18n'
import { countryLabel, isCountryCode } from '../lib/countries'
import { formatNumber } from '../lib/format'
import type { MapSelection } from '../lib/map'
import { CHINA_GROUP, CHINA_REGIONS, chinaNote } from '../lib/map'

const props = withDefaults(
  defineProps<{
    /** `country` metric values: value is the ISO alpha-2 code. */
    values: MetricValue[]
    loading?: boolean
    error?: string | null
  }>(),
  { loading: false, error: null },
)

const emit = defineEmits<{
  (e: 'select', selection: MapSelection): void
  (e: 'retry'): void
}>()

interface HoverInfo {
  name: string
  visitors: number
  pageviews: number
  hasData: boolean
  /** China is drawn with Taiwan, Hong Kong and Macao, which the tooltip notes. */
  isChina?: boolean
  x: number
  y: number
}

const CHINA_CODE = 'CN'

const [VIEW_X, VIEW_Y, VIEW_WIDTH, VIEW_HEIGHT] = WORLD_MAP_VIEWBOX.split(' ').map(Number)
const MIN_ZOOM = 1
const MAX_ZOOM = 8
const ZOOM_STEP = 1.25

const root = ref<HTMLElement | null>(null)
const svgEl = ref<SVGSVGElement | null>(null)
const hovered = ref<HoverInfo | null>(null)
const zoom = ref(1)
const panX = ref(0)
const panY = ref(0)
const dragging = ref(false)

const shapes = (() => {
  const entries = Object.entries(WORLD_MAP_PATHS).sort(([a], [b]) => a.localeCompare(b))
  const merged: { code: string; path: string }[] = []
  for (const [code, path] of entries) {
    if (code === CHINA_CODE) {
      const regional = CHINA_REGIONS.map((region) => WORLD_MAP_PATHS[region] ?? '').join('')
      merged.push({ code, path: path + regional })
      continue
    }
    if ((CHINA_REGIONS as readonly string[]).includes(code)) continue
    merged.push({ code, path })
  }
  return merged
})()

const metrics = computed(() => {
  const map = new Map<string, MetricValue>()
  for (const value of props.values) {
    let code = value.value.trim().toUpperCase()
    if (!isCountryCode(code)) continue
    if ((CHINA_REGIONS as readonly string[]).includes(code)) code = CHINA_CODE

    const existing = map.get(code)
    if (!existing) {
      map.set(code, { ...value, value: code })
      continue
    }
    map.set(code, {
      value: code,
      count: existing.count + value.count,
      visitors: existing.visitors + value.visitors,
    })
  }
  return map
})

/** Visitors are the primary number, matching the ranking tables. */
function weight(value: MetricValue): number {
  return value.visitors > 0 ? value.visitors : value.count
}

const maxWeight = computed(() => {
  let max = 0
  for (const value of metrics.value.values()) max = Math.max(max, weight(value))
  return max
})

/** Square-root scale: a dominant country does not flatten everything else. */
function fillOpacity(code: string): number {
  const value = metrics.value.get(code)
  if (!value || maxWeight.value <= 0) return 0.18
  const ratio = Math.sqrt(weight(value) / maxWeight.value)
  return Math.round((0.18 + ratio * 0.82) * 100) / 100
}

const unmappedVisitors = computed(() => {
  let total = 0
  for (const value of props.values) {
    if (!isCountryCode(value.value.trim().toUpperCase())) total += value.visitors
  }
  return total
})

const hasData = computed(() => metrics.value.size > 0)

function hasValue(code: string): boolean {
  return metrics.value.has(code)
}

function describe(code: string): string {
  const value = metrics.value.get(code)
  if (!value) return t('components.map.noVisitors', { country: countryLabel(code) })
  return t('components.map.visitorsDetail', {
    country: countryLabel(code),
    visitors: formatNumber(value.visitors),
    pageviews: formatNumber(value.count),
  })
}

function describeAria(code: string): string {
  return t('components.map.countryAria', { summary: describe(code) })
}

const zoomPercent = computed(() => Math.round(zoom.value * 100))
const transform = computed(
  () => `translate(${panX.value.toFixed(3)} ${panY.value.toFixed(3)}) scale(${zoom.value.toFixed(4)})`,
)

function pointFrom(event: MouseEvent): { x: number; y: number } {
  const rect = root.value?.getBoundingClientRect()
  if (!rect) return { x: 0, y: 0 }
  return { x: event.clientX - rect.left, y: event.clientY - rect.top }
}

/** Pointer position in viewBox coordinates, used as the zoom anchor. */
function viewBoxPoint(event: MouseEvent): { x: number; y: number } {
  const rect = svgEl.value?.getBoundingClientRect()
  if (!rect || rect.width === 0 || rect.height === 0) {
    return { x: VIEW_X + VIEW_WIDTH / 2, y: VIEW_Y + VIEW_HEIGHT / 2 }
  }
  return {
    x: VIEW_X + ((event.clientX - rect.left) / rect.width) * VIEW_WIDTH,
    y: VIEW_Y + ((event.clientY - rect.top) / rect.height) * VIEW_HEIGHT,
  }
}

function clampZoom(value: number): number {
  return Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, value))
}

/** Keep the scaled map covering the viewport instead of letting it drift away. */
function clampPan(x: number, y: number, scale: number): [number, number] {
  const leftLimit = VIEW_X * (1 - scale)
  const topLimit = VIEW_Y * (1 - scale)
  const rightLimit = (VIEW_X + VIEW_WIDTH) * (1 - scale)
  const bottomLimit = (VIEW_Y + VIEW_HEIGHT) * (1 - scale)
  return [
    Math.min(leftLimit, Math.max(rightLimit, x)),
    Math.min(topLimit, Math.max(bottomLimit, y)),
  ]
}

function applyZoom(next: number, anchorX: number, anchorY: number): void {
  const target = clampZoom(next)
  if (target === zoom.value) return

  const ratio = target / zoom.value
  const nextX = anchorX - (anchorX - panX.value) * ratio
  const nextY = anchorY - (anchorY - panY.value) * ratio
  ;[panX.value, panY.value] = clampPan(nextX, nextY, target)
  zoom.value = target
}

function zoomBy(factor: number): void {
  applyZoom(zoom.value * factor, VIEW_X + VIEW_WIDTH / 2, VIEW_Y + VIEW_HEIGHT / 2)
}

function resetZoom(): void {
  zoom.value = 1
  panX.value = 0
  panY.value = 0
}

function onWheel(event: WheelEvent): void {
  const point = viewBoxPoint(event)
  const factor = event.deltaY > 0 ? 1 / ZOOM_STEP : ZOOM_STEP
  applyZoom(zoom.value * factor, point.x, point.y)
}

let activePointer: number | null = null
let dragStart = { x: 0, y: 0, panX: 0, panY: 0 }
let dragMoved = false
let pressedCountry: string | null = null
let suppressClick = false

function onPointerDown(event: PointerEvent): void {
  if (event.button !== 0) return
  activePointer = event.pointerId
  dragStart = { x: event.clientX, y: event.clientY, panX: panX.value, panY: panY.value }
  dragMoved = false
  const target = event.target
  pressedCountry =
    target instanceof Element
      ? (target.closest<SVGElement>('[data-country]')?.dataset.country ?? null)
      : null
  svgEl.value?.setPointerCapture?.(event.pointerId)
}

function onPointerMove(event: PointerEvent): void {
  if (activePointer === null || event.pointerId !== activePointer) return
  const rect = svgEl.value?.getBoundingClientRect()
  if (!rect || rect.width === 0) return

  const dx = event.clientX - dragStart.x
  const dy = event.clientY - dragStart.y
  if (Math.abs(dx) + Math.abs(dy) > 3) dragMoved = true
  if (!dragMoved) return

  const scaleX = VIEW_WIDTH / rect.width
  const scaleY = VIEW_HEIGHT / rect.height
  const [x, y] = clampPan(
    dragStart.panX + dx * scaleX,
    dragStart.panY + dy * scaleY,
    zoom.value,
  )
  panX.value = x
  panY.value = y
  dragging.value = true
  hovered.value = null
}

function onPointerUp(event: PointerEvent): void {
  if (activePointer === null || event.pointerId !== activePointer) return
  activePointer = null
  dragging.value = false
  // Pointer capture retargets the native click to the <svg>, so selection is
  // resolved from the element that received pointerdown instead.
  if (!dragMoved && pressedCountry) select(pressedCountry)
  if (dragMoved) {
    // A drag still emits a click on some browsers; swallow that one without
    // suppressing the next deliberate click.
    suppressClick = true
    window.setTimeout(() => {
      suppressClick = false
    }, 0)
  }
  dragMoved = false
  pressedCountry = null
  if (svgEl.value?.hasPointerCapture?.(event.pointerId)) {
    svgEl.value.releasePointerCapture(event.pointerId)
  }
}

function onPointerCancel(event: PointerEvent): void {
  if (activePointer === null || event.pointerId !== activePointer) return
  activePointer = null
  dragging.value = false
  dragMoved = false
  pressedCountry = null
  if (svgEl.value?.hasPointerCapture?.(event.pointerId)) {
    svgEl.value.releasePointerCapture(event.pointerId)
  }
}

function setHover(code: string, event: MouseEvent): void {
  if (dragging.value) return
  const value = metrics.value.get(code)
  const point = pointFrom(event)
  hovered.value = {
    name: countryLabel(code),
    visitors: value?.visitors ?? 0,
    pageviews: value?.count ?? 0,
    hasData: value !== undefined,
    isChina: code === CHINA_CODE,
    x: point.x,
    y: point.y,
  }
}

function moveHover(event: MouseEvent): void {
  if (!hovered.value || dragging.value) return
  const point = pointFrom(event)
  hovered.value = { ...hovered.value, x: point.x, y: point.y }
}

function select(code: string): void {
  if (suppressClick) return
  if (!hasValue(code)) return
  if (code === CHINA_CODE) {
    emit('select', { value: CHINA_CODE, op: 'in', values: CHINA_GROUP })
    return
  }
  emit('select', { value: code, op: 'eq' })
}
</script>

<template>
  <div
    ref="root"
    class="world-map"
    :class="{ 'is-loading': loading && values.length > 0, 'is-dragging': dragging }"
  >
    <div v-if="loading && values.length === 0" class="skeleton world-map-skeleton" />

    <div v-else-if="error && values.length === 0" class="world-map-state">
      <p class="small">{{ error }}</p>
      <button class="btn btn-sm" type="button" @click="emit('retry')">
        {{ t('common.retry') }}
      </button>
    </div>

    <template v-else>
      <div class="world-map-canvas">
        <svg
          ref="svgEl"
          class="world-map-svg"
          :viewBox="WORLD_MAP_VIEWBOX"
          role="img"
          :aria-label="t('components.map.aria')"
          :data-zoom="zoomPercent"
          @wheel.prevent="onWheel"
          @pointerdown="onPointerDown"
          @pointermove="onPointerMove"
          @pointerup="onPointerUp"
          @pointercancel="onPointerCancel"
          @mouseleave="hovered = null"
        >
          <g :transform="transform">
            <path
              v-for="shape in shapes"
              :key="shape.code"
              :d="shape.path"
              :data-country="shape.code"
              class="world-map-country"
              :class="{ 'has-data': hasValue(shape.code) }"
              :fill-opacity="hasValue(shape.code) ? fillOpacity(shape.code) : undefined"
              :tabindex="hasValue(shape.code) ? 0 : undefined"
              :role="hasValue(shape.code) ? 'button' : undefined"
              :aria-label="hasValue(shape.code) ? describeAria(shape.code) : undefined"
              @mouseenter="setHover(shape.code, $event)"
              @mousemove="moveHover"
              @click="select(shape.code)"
              @keydown.enter.prevent="select(shape.code)"
              @keydown.space.prevent="select(shape.code)"
            />
            <!--
              The nine-dash line and the South China Sea islets are part of the
              map's completeness, not a data layer: they never take hover or
              clicks away from the country fills underneath.
            -->
            <path class="world-map-sea-line" :d="WORLD_MAP_SEA_LINE" aria-hidden="true" />
            <circle
              v-for="island in WORLD_MAP_ISLANDS"
              :key="island.label"
              class="world-map-island"
              :cx="island.x"
              :cy="island.y"
              :r="island.r / zoom"
              aria-hidden="true"
            />
          </g>
        </svg>

        <div class="world-map-controls" role="group" :aria-label="t('components.map.zoomGroup')">
          <button
            class="world-map-control"
            type="button"
            :title="t('components.map.zoomIn')"
            :aria-label="t('components.map.zoomInAria')"
            :disabled="zoom >= MAX_ZOOM"
            @click="zoomBy(ZOOM_STEP)"
          >
            +
          </button>
          <button
            class="world-map-control"
            type="button"
            :title="t('components.map.zoomOut')"
            :aria-label="t('components.map.zoomOutAria')"
            :disabled="zoom <= MIN_ZOOM"
            @click="zoomBy(1 / ZOOM_STEP)"
          >
            −
          </button>
          <button
            class="world-map-control world-map-control-reset"
            type="button"
            :title="t('components.map.reset')"
            :aria-label="t('components.map.resetAria')"
            :disabled="zoom === 1 && panX === 0 && panY === 0"
            @click="resetZoom"
          >
            {{ t('components.map.resetShort') }}
          </button>
          <span class="world-map-zoom-label num">{{ zoomPercent }}%</span>
        </div>
      </div>

      <div
        v-if="hovered"
        class="world-map-tooltip"
        :style="{ left: `${hovered.x}px`, top: `${hovered.y}px` }"
        role="status"
      >
        <span class="world-map-tooltip-name">{{ hovered.name }}</span>
        <template v-if="hovered.hasData">
          <span class="world-map-tooltip-row">
            {{ t('components.metric.visitors')
            }}<span class="num">{{ formatNumber(hovered.visitors) }}</span>
          </span>
          <span class="world-map-tooltip-row">
            {{ t('components.metric.pageviews')
            }}<span class="num">{{ formatNumber(hovered.pageviews) }}</span>
          </span>
          <span v-if="hovered.isChina" class="world-map-tooltip-note">{{ chinaNote() }}</span>
        </template>
        <span v-else class="world-map-tooltip-row muted">{{
          t('components.metric.noVisitors')
        }}</span>
      </div>

      <div class="world-map-footer">
        <div class="world-map-legend" aria-hidden="true">
          <span class="small muted">{{ t('components.map.legendLow') }}</span>
          <span class="world-map-scale">
            <i
              v-for="step in 5"
              :key="step"
              :style="{ opacity: 0.18 + step * 0.164 }"
            />
          </span>
          <span class="small muted">{{ t('components.map.legendHigh') }}</span>
        </div>
        <p v-if="!hasData" class="world-map-note muted small">
          {{ t('components.map.emptyNote') }}
        </p>
        <p v-else-if="unmappedVisitors > 0" class="world-map-note muted small">
          {{ t('components.map.unmappedNote', { count: formatNumber(unmappedVisitors) }) }}
        </p>
        <p v-else class="world-map-note muted small">
          {{ t('components.map.hintNote') }}
        </p>
      </div>
    </template>
  </div>
</template>
