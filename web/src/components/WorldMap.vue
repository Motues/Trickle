<script setup lang="ts">
import { computed, ref } from 'vue'
import type { MetricValue } from '../api/types'
import { WORLD_MAP_PATHS, WORLD_MAP_VIEWBOX } from '../assets/world-map'
import { countryLabel, isCountryCode } from '../lib/countries'
import { formatNumber } from '../lib/format'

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
  (e: 'select', country: string): void
  (e: 'retry'): void
}>()

interface HoverInfo {
  name: string
  visitors: number
  pageviews: number
  hasData: boolean
  x: number
  y: number
}

const root = ref<HTMLElement | null>(null)
const hovered = ref<HoverInfo | null>(null)

const shapes = Object.entries(WORLD_MAP_PATHS)
  .map(([code, path]) => ({ code, path }))
  .sort((a, b) => a.code.localeCompare(b.code))

const metrics = computed(() => {
  const map = new Map<string, MetricValue>()
  for (const value of props.values) {
    const code = value.value.trim().toUpperCase()
    if (isCountryCode(code)) map.set(code, value)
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
  if (!value) return `${countryLabel(code)}：暂无访客`
  return `${countryLabel(code)}：访客 ${formatNumber(value.visitors)}，浏览量 ${formatNumber(value.count)}`
}

function pointFrom(event: MouseEvent): { x: number; y: number } {
  const rect = root.value?.getBoundingClientRect()
  if (!rect) return { x: 0, y: 0 }
  return { x: event.clientX - rect.left, y: event.clientY - rect.top }
}

function setHover(code: string, event: MouseEvent): void {
  const value = metrics.value.get(code)
  const point = pointFrom(event)
  hovered.value = {
    name: countryLabel(code),
    visitors: value?.visitors ?? 0,
    pageviews: value?.count ?? 0,
    hasData: value !== undefined,
    x: point.x,
    y: point.y,
  }
}

function moveHover(event: MouseEvent): void {
  if (!hovered.value) return
  const point = pointFrom(event)
  hovered.value = { ...hovered.value, x: point.x, y: point.y }
}

function select(code: string): void {
  if (!hasValue(code)) return
  emit('select', code)
}
</script>

<template>
  <div ref="root" class="world-map" :class="{ 'is-loading': loading && values.length > 0 }">
    <div v-if="loading && values.length === 0" class="skeleton world-map-skeleton" />

    <div v-else-if="error && values.length === 0" class="world-map-state">
      <p class="small">{{ error }}</p>
      <button class="btn btn-sm" type="button" @click="emit('retry')">重试</button>
    </div>

    <template v-else>
      <svg
        class="world-map-svg"
        :viewBox="WORLD_MAP_VIEWBOX"
        role="img"
        aria-label="按国家/地区着色的访客分布地图"
        @mouseleave="hovered = null"
      >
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
          :aria-label="hasValue(shape.code) ? `${describe(shape.code)}，点击按国家筛选` : undefined"
          @mouseenter="setHover(shape.code, $event)"
          @mousemove="moveHover"
          @click="select(shape.code)"
          @keydown.enter.prevent="select(shape.code)"
          @keydown.space.prevent="select(shape.code)"
        />
      </svg>

      <div
        v-if="hovered"
        class="world-map-tooltip"
        :style="{ left: `${hovered.x}px`, top: `${hovered.y}px` }"
        role="status"
      >
        <span class="world-map-tooltip-name">{{ hovered.name }}</span>
        <template v-if="hovered.hasData">
          <span class="world-map-tooltip-row">
            访客<span class="num">{{ formatNumber(hovered.visitors) }}</span>
          </span>
          <span class="world-map-tooltip-row">
            浏览量<span class="num">{{ formatNumber(hovered.pageviews) }}</span>
          </span>
        </template>
        <span v-else class="world-map-tooltip-row muted">暂无访客</span>
      </div>

      <div class="world-map-footer">
        <div class="world-map-legend" aria-hidden="true">
          <span class="small muted">少</span>
          <span class="world-map-scale">
            <i
              v-for="step in 5"
              :key="step"
              :style="{ opacity: 0.18 + step * 0.164 }"
            />
          </span>
          <span class="small muted">多</span>
        </div>
        <p v-if="!hasData" class="world-map-note muted small">
          所选时间范围内还没有国家/地区数据。内网或本地访问无法解析地理位置。
        </p>
        <p v-else-if="unmappedVisitors > 0" class="world-map-note muted small">
          另有 {{ formatNumber(unmappedVisitors) }} 位访客的国家未知（未收录的 IP 或内网访问）。
        </p>
        <p v-else class="world-map-note muted small">点击国家/地区可按国家筛选。</p>
      </div>
    </template>
  </div>
</template>
