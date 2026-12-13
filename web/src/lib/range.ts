import { computed, reactive, ref } from 'vue'
import type { MessageKey } from '../i18n'
import { t } from '../i18n'

export type RangePreset = 'today' | '24h' | '7d' | '30d' | 'month' | 'custom'

export interface ResolvedRange {
  startAt: number
  endAt: number
  preset: RangePreset
}

export interface RangePresetOption {
  value: RangePreset
  label: string
}

const PRESET_LABEL_KEYS: readonly { value: RangePreset; labelKey: MessageKey }[] = [
  { value: 'today', labelKey: 'dateRange.preset.today' },
  { value: '24h', labelKey: 'dateRange.preset.24h' },
  { value: '7d', labelKey: 'dateRange.preset.7d' },
  { value: '30d', labelKey: 'dateRange.preset.30d' },
  { value: 'month', labelKey: 'dateRange.preset.month' },
  { value: 'custom', labelKey: 'dateRange.preset.custom' },
]

/** Built lazily so preset labels follow the active language. */
export function rangePresets(): readonly RangePresetOption[] {
  return PRESET_LABEL_KEYS.map((item) => ({ value: item.value, label: t(item.labelKey) }))
}

const HOUR = 60 * 60 * 1000
const DAY = 24 * HOUR
/** docs/api.md §3: the backend rejects ranges longer than five years. */
const MAX_RANGE = 5 * 365 * DAY

interface RangeState {
  preset: RangePreset
  customStartAt: number
  customEndAt: number
}

const initial = Date.now()
const state = reactive<RangeState>({
  preset: '24h',
  customStartAt: initial - DAY,
  customEndAt: initial,
})

/** Bumped by `refreshRange()`; the computed below reads it for invalidation. */
const nowTick = ref(Date.now())

function startOfDay(milliseconds: number): number {
  const date = new Date(milliseconds)
  date.setHours(0, 0, 0, 0)
  return date.getTime()
}

function startOfMonth(milliseconds: number): number {
  const date = new Date(milliseconds)
  date.setDate(1)
  date.setHours(0, 0, 0, 0)
  return date.getTime()
}

/**
 * The active range in unix milliseconds. "今日" uses the browser's local
 * midnight (the backend buckets by site timezone, so no conversion is needed).
 *
 * `now` is re-read on every recomputation so switching presets after the page
 * has been open for a while still anchors on the real current time.
 */
export const currentRange = computed<ResolvedRange>(() => {
  const now = Math.max(nowTick.value, Date.now())
  switch (state.preset) {
    case 'today':
      return { startAt: startOfDay(now), endAt: now, preset: state.preset }
    case '7d':
      return { startAt: now - 7 * DAY, endAt: now, preset: state.preset }
    case '30d':
      return { startAt: now - 30 * DAY, endAt: now, preset: state.preset }
    case 'month':
      return { startAt: startOfMonth(now), endAt: now, preset: state.preset }
    case 'custom':
      return { startAt: state.customStartAt, endAt: state.customEndAt, preset: state.preset }
    case '24h':
    default:
      return { startAt: now - DAY, endAt: now, preset: state.preset }
  }
})

export const rangePreset = computed<RangePreset>(() => state.preset)

export const customRange = computed<{ startAt: number; endAt: number }>(() => ({
  startAt: state.customStartAt,
  endAt: state.customEndAt,
}))

export function setRangePreset(preset: RangePreset): void {
  if (preset === 'custom') {
    // Seed the custom inputs with the range the user is currently looking at.
    state.customStartAt = currentRange.value.startAt
    state.customEndAt = currentRange.value.endAt
  }
  state.preset = preset
}

export type CustomRangeError = 'order' | 'span' | null

/** Applies a custom range. Returns an error code instead of throwing. */
export function setCustomRange(startAt: number, endAt: number): CustomRangeError {
  if (!Number.isFinite(startAt) || !Number.isFinite(endAt) || endAt <= startAt) return 'order'
  if (endAt - startAt > MAX_RANGE) return 'span'
  state.customStartAt = startAt
  state.customEndAt = endAt
  state.preset = 'custom'
  return null
}

/** Re-anchors relative presets ("最近 24 小时" etc.) on the current time. */
export function refreshRange(): void {
  nowTick.value = Date.now()
}
