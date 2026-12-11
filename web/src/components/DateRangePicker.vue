<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { formatDateTimeMinute, fromDatetimeLocal, toDatetimeLocal } from '../lib/format'
import type { RangePreset } from '../lib/range'
import {
  RANGE_PRESETS,
  currentRange,
  customRange,
  rangePreset,
  setCustomRange,
  setRangePreset,
} from '../lib/range'
import SelectMenu from './SelectMenu.vue'

const browserZone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'

const startInput = ref(toDatetimeLocal(customRange.value.startAt))
const endInput = ref(toDatetimeLocal(customRange.value.endAt))
const customError = ref<string | null>(null)

watch(customRange, (value) => {
  startInput.value = toDatetimeLocal(value.startAt)
  endInput.value = toDatetimeLocal(value.endAt)
})

const summary = computed(
  () =>
    `${formatDateTimeMinute(currentRange.value.startAt, browserZone)} – ${formatDateTimeMinute(
      currentRange.value.endAt,
      browserZone,
    )}`,
)

function onPresetChange(value: RangePreset): void {
  customError.value = null
  setRangePreset(value)
}

function applyCustom(): void {
  const startAt = fromDatetimeLocal(startInput.value)
  const endAt = fromDatetimeLocal(endInput.value)
  if (startAt === null || endAt === null) {
    customError.value = '请选择完整的开始与结束时间'
    return
  }
  const error = setCustomRange(startAt, endAt)
  if (error === 'order') {
    customError.value = '结束时间必须晚于开始时间'
    return
  }
  if (error === 'span') {
    customError.value = '时间范围不能超过 5 年'
    return
  }
  customError.value = null
}
</script>

<template>
  <div class="range-picker">
    <label class="sr-only" for="range-preset">时间范围</label>
    <span class="range-icon" aria-hidden="true">
      <svg
        viewBox="0 0 24 24"
        width="15"
        height="15"
        fill="none"
        stroke="currentColor"
        stroke-width="1.8"
        stroke-linecap="round"
      >
        <rect x="3.5" y="5" width="17" height="15.5" rx="2.5" />
        <path d="M3.5 9.5h17M8 3v4M16 3v4" />
      </svg>
    </span>
    <SelectMenu
      id="range-preset"
      class="range-select"
      size="sm"
      :model-value="rangePreset"
      :options="RANGE_PRESETS"
      :menu-width="168"
      aria-label="时间范围"
      @update:model-value="onPresetChange"
    />

    <template v-if="rangePreset === 'custom'">
      <input
        v-model="startInput"
        class="input range-input"
        type="datetime-local"
        aria-label="开始时间"
        @change="applyCustom"
        @keydown.enter.prevent="applyCustom"
      />
      <span class="range-sep" aria-hidden="true">至</span>
      <input
        v-model="endInput"
        class="input range-input"
        type="datetime-local"
        aria-label="结束时间"
        @change="applyCustom"
        @keydown.enter.prevent="applyCustom"
      />
    </template>
    <span v-else class="range-summary num">{{ summary }}</span>

    <p v-if="customError" class="range-error" role="alert">{{ customError }}</p>
  </div>
</template>
