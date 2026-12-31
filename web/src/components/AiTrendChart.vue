<script setup lang="ts">
import { computed } from 'vue'
import type { AISeriesPoint, Unit } from '../api/types'
import { t } from '../i18n'
import { formatBucketLabel, formatCompact, formatNumber } from '../lib/format'
import type { Granularity } from '../lib/format'

const props = withDefaults(
  defineProps<{
    points: AISeriesPoint[]
    unit: Unit
    timezone: string
    height?: number
  }>(),
  { height: 220 },
)

const WIDTH = 760
const PAD = { top: 14, right: 8, bottom: 28, left: 42 }

const hasData = computed(() => props.points.some((p) => p.allVisits > 0 || p.visits > 0))

const scale = computed(() => {
  let max = 0
  for (const point of props.points) max = Math.max(max, point.allVisits, point.visits)
  const safeMax = Math.max(max, 1)
  const rough = safeMax / 4
  const magnitude = Math.pow(10, Math.floor(Math.log10(rough)))
  const residual = rough / magnitude
  const step = (residual <= 1 ? 1 : residual <= 2 ? 2 : residual <= 5 ? 5 : 10) * magnitude
  return { max: Math.max(step, Math.ceil(safeMax / step) * step), step }
})

const plot = computed(() => {
  const innerW = WIDTH - PAD.left - PAD.right
  const innerH = props.height - PAD.top - PAD.bottom
  const baseY = PAD.top + innerH
  const total = props.points.length
  const band = total > 0 ? innerW / total : innerW
  const barW = Math.min(28, Math.max(2, band * 0.62))
  const y = (value: number): number => PAD.top + innerH - (value / scale.value.max) * innerH
  const bars = props.points.map((point, index) => {
    const x = PAD.left + index * band + (band - barW) / 2
    return {
      index,
      x,
      center: x + barW / 2,
      allHeight: (point.allVisits / scale.value.max) * innerH,
      aiHeight: (point.visits / scale.value.max) * innerH,
      point,
    }
  })
  const ticks = Array.from(
    { length: Math.floor(scale.value.max / scale.value.step) + 1 },
    (_, i) => ({
      value: i * scale.value.step,
      y: y(i * scale.value.step),
    }),
  )
  return { innerW, innerH, baseY, band, barW, bars, ticks, y }
})

const labels = computed(() => {
  const total = props.points.length
  if (total === 0) return []
  const target = WIDTH < 560 ? 3 : 6
  const count = Math.min(target, total)
  const indices: number[] = []
  if (count <= 1) indices.push(0)
  else for (let i = 0; i < count; i++) indices.push(Math.round((i * (total - 1)) / (count - 1)))
  const long = total > 48
  return indices.map((index, position) => ({
    index,
    x: plot.value.bars[index].center,
    anchor: position === 0 ? 'start' : position === indices.length - 1 ? 'end' : 'middle',
    text: formatBucketLabel(props.points[index].t, props.unit as Granularity, props.timezone, long),
  }))
})

const ariaLabel = computed(() => t('ai.trend.aria', { points: props.points.length }))
</script>

<template>
  <div class="ai-chart">
    <svg
      v-if="hasData"
      class="ai-chart-svg"
      :viewBox="`0 0 ${WIDTH} ${height}`"
      :style="{ height: `${height}px` }"
      role="img"
      :aria-label="ariaLabel"
    >
      <g class="chart-grid">
        <line
          v-for="tick in plot.ticks"
          :key="`grid-${tick.value}`"
          :x1="PAD.left"
          :x2="WIDTH - PAD.right"
          :y1="tick.y"
          :y2="tick.y"
        />
        <text
          v-for="tick in plot.ticks"
          :key="`tick-${tick.value}`"
          :x="PAD.left - 8"
          :y="tick.y + 3.5"
          text-anchor="end"
          class="chart-axis-text"
        >
          {{ formatCompact(tick.value) }}
        </text>
      </g>
      <g>
        <g v-for="bar in plot.bars" :key="`bar-${bar.index}`">
          <title>
            {{ formatBucketLabel(bar.point.t, unit as Granularity, timezone, true) }} ·
            {{ t('ai.trend.aiVisits') }} {{ formatNumber(bar.point.visits) }} ·
            {{ t('ai.trend.allVisits') }} {{ formatNumber(bar.point.allVisits) }}
          </title>
          <rect
            v-if="bar.allHeight > 0"
            class="ai-bar-all"
            :x="bar.x"
            :y="plot.baseY - bar.allHeight"
            :width="plot.barW"
            :height="bar.allHeight"
          />
          <rect
            v-if="bar.aiHeight > 0"
            class="ai-bar-ai"
            :x="bar.x"
            :y="plot.baseY - bar.aiHeight"
            :width="plot.barW"
            :height="bar.aiHeight"
          />
        </g>
      </g>
      <g class="chart-axis">
        <text
          v-for="label in labels"
          :key="`x-${label.index}`"
          :x="label.x"
          :y="height - 8"
          :text-anchor="label.anchor"
          class="chart-axis-text"
        >
          {{ label.text }}
        </text>
      </g>
    </svg>
    <p v-else class="ai-chart-empty">{{ t('ai.trend.empty') }}</p>
    <div v-if="hasData" class="ai-chart-legend" aria-hidden="true">
      <span class="legend-item"
        ><span class="legend-swatch ai-legend-all" />{{ t('ai.trend.allVisits') }}</span
      >
      <span class="legend-item"
        ><span class="legend-swatch ai-legend-ai" />{{ t('ai.trend.aiVisits') }}</span
      >
    </div>
  </div>
</template>

<style scoped>
.ai-chart-svg {
  display: block;
  width: 100%;
  overflow: visible;
}

.ai-bar-all {
  fill: var(--base300, #e5e7eb);
}

.ai-bar-ai {
  fill: var(--primary, #2563eb);
}

.ai-chart-empty {
  display: flex;
  align-items: center;
  justify-content: center;
  min-height: 160px;
  color: var(--text-muted);
  font-size: 13px;
}

.ai-chart-legend {
  display: flex;
  gap: 14px;
  padding-top: 8px;
  color: var(--text-muted);
  font-size: 12px;
}

.legend-item {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.legend-swatch {
  width: 10px;
  height: 10px;
  border-radius: 2px;
}

.ai-legend-all {
  background: var(--base300, #e5e7eb);
}

.ai-legend-ai {
  background: var(--primary, #2563eb);
}
</style>
