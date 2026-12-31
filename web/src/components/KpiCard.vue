<script setup lang="ts">
import { computed } from 'vue'
import { t } from '../i18n'
import type { Delta } from '../lib/format'
import { sparklineGeometry } from '../lib/sparkline'

const props = withDefaults(
  defineProps<{
    label: string
    value: string
    delta?: Delta | null
    /** Which direction is considered an improvement. */
    goodWhen?: 'up' | 'down'
    loading?: boolean
    /** Label after the delta, e.g. comparison period description. */
    compareLabel?: string
    /** Bucketed metric values for the inline trend sparkline. */
    sparkline?: number[]
  }>(),
  { delta: null, goodWhen: 'up', loading: false, compareLabel: '', sparkline: () => [] },
)

const tone = computed(() => {
  const delta = props.delta
  if (!delta || delta.direction === 0) return 'flat'
  const improved = props.goodWhen === 'up' ? delta.direction > 0 : delta.direction < 0
  return improved ? 'good' : 'bad'
})

const arrow = computed(() => {
  if (!props.delta || props.delta.direction === 0) return '→'
  return props.delta.direction > 0 ? '↑' : '↓'
})

const sparkline = computed(() => sparklineGeometry(props.sparkline))
const sparklineLabel = computed(() =>
  t('components.kpi.sparklineAria', { label: props.label }),
)
</script>

<template>
  <div class="kpi">
    <p class="kpi-label">{{ label }}</p>
    <template v-if="loading">
      <div class="skeleton kpi-skeleton-value" />
      <div class="skeleton kpi-skeleton-delta" />
    </template>
    <template v-else>
      <p class="kpi-value num">{{ value }}</p>
      <div class="kpi-delta">
        <span v-if="delta" class="delta-pill" :data-tone="tone">
          <span class="kpi-arrow" aria-hidden="true">{{ arrow }}</span>
          <span class="num">{{ delta.text }}</span>
        </span>
        <span v-if="delta" class="kpi-vs">{{
          compareLabel || t('components.kpi.vsPrevious')
        }}</span>
      </div>
      <div v-if="sparkline" class="kpi-sparkline">
        <svg
          class="kpi-sparkline-svg"
          viewBox="0 0 100 30"
          preserveAspectRatio="none"
          role="img"
          :aria-label="sparklineLabel"
        >
          <path class="kpi-sparkline-area" :d="sparkline.area" />
          <path class="kpi-sparkline-line" :d="sparkline.line" />
        </svg>
      </div>
    </template>
  </div>
</template>
