<script setup lang="ts">
import { computed } from 'vue'
import type { PropertySeriesPoint, Unit } from '../api/types'
import { t } from '../i18n'
import { formatBucketLabel, formatCompact, formatNumber } from '../lib/format'
import type { Granularity } from '../lib/format'

const props = withDefaults(
  defineProps<{
    points: PropertySeriesPoint[]
    unit: Unit
    timezone: string
    height?: number
  }>(),
  { height: 180 },
)

const WIDTH = 760
const PAD = { top: 14, right: 8, bottom: 26, left: 42 }

const hasData = computed(() => props.points.some((point) => point.count > 0))

const scale = computed(() => {
  let max = 0
  for (const point of props.points) max = Math.max(max, point.count)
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
  const barWidth = Math.min(22, Math.max(1.5, band * 0.65))
  const bars = props.points.map((point, index) => {
    const height = (point.count / scale.value.max) * innerH
    return {
      index,
      point,
      x: PAD.left + index * band + (band - barWidth) / 2,
      y: baseY - height,
      width: barWidth,
      height,
    }
  })
  const ticks = Array.from(
    { length: Math.floor(scale.value.max / scale.value.step) + 1 },
    (_, i) => {
      const value = i * scale.value.step
      return { value, y: baseY - (value / scale.value.max) * innerH }
    },
  )
  const labelStep = Math.max(1, Math.ceil(total / 6))
  const labels = props.points
    .map((point, index) => ({ point, index }))
    .filter((item) => item.index % labelStep === 0)
    .map((item) => ({
      index: item.index,
      text: formatBucketLabel(
        item.point.t,
        props.unit as Granularity,
        props.timezone,
        props.unit === 'hour',
      ),
      x: PAD.left + item.index * band + band / 2,
    }))
  return { innerW, innerH, baseY, band, barWidth, bars, ticks, labels }
})

const ariaLabel = computed(() => t('events.analysis.trendAria', { points: props.points.length }))
</script>

<template>
  <div class="prop-chart">
    <p v-if="!hasData" class="chart-empty">{{ t('events.analysis.trendEmpty') }}</p>
    <svg
      v-else
      class="prop-chart-svg"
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
      </g>
      <g class="chart-axis">
        <text
          v-for="tick in plot.ticks"
          :key="`y-${tick.value}`"
          :x="PAD.left - 6"
          :y="tick.y + 4"
          text-anchor="end"
        >
          {{ formatCompact(tick.value) }}
        </text>
        <text
          v-for="label in plot.labels"
          :key="`x-${label.index}`"
          :x="label.x"
          :y="height - 8"
          text-anchor="middle"
        >
          {{ label.text }}
        </text>
      </g>
      <g class="chart-bars">
        <rect
          v-for="bar in plot.bars"
          :key="bar.index"
          :x="bar.x"
          :y="bar.y"
          :width="bar.width"
          :height="Math.max(0, bar.height)"
          rx="1.5"
        >
          <title>
            {{ formatBucketLabel(bar.point.t, unit as Granularity, timezone, true) }} ·
            {{ formatNumber(bar.point.count) }}
          </title>
        </rect>
      </g>
    </svg>
  </div>
</template>

<style scoped>
.prop-chart {
  width: 100%;
  min-height: 120px;
}

.prop-chart-svg {
  width: 100%;
  display: block;
  overflow: visible;
}

.chart-grid line {
  stroke: var(--border, #e5e7eb);
  stroke-width: 1;
}

.chart-axis text {
  fill: var(--text-muted, #6b7280);
  font-size: 11px;
}

.chart-bars rect {
  fill: var(--primary, #2563eb);
  opacity: 0.85;
}

.chart-bars rect:hover {
  opacity: 1;
}

.chart-empty {
  margin: 0;
  padding: 28px 0;
  text-align: center;
  font-size: 13px;
  color: var(--text-muted, #6b7280);
}
</style>
