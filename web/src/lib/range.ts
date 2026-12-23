import { computed, reactive, ref } from 'vue'
import type { MessageKey } from '../i18n'
import { t } from '../i18n'
import { startOfZonedDay, startOfZonedMonth } from './timezone'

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

/**
 * IANA zone used for calendar boundaries ("今日"/"本月"). Site pages sync it
 * from `useSite().timezone`; the default only covers callers before a site is
 * resolved.
 */
const activeTimezone = ref('UTC')

/** The site timezone currently driving calendar-based presets. */
export const rangeTimezone = computed(() => activeTimezone.value)

/**
 * Points the shared range at the active site's IANA timezone. Relative presets
 * re-anchor on the current clock; absolute custom ranges keep their instants.
 */
export function setRangeTimezone(timezone: string): void {
  const next = timezone.trim() || 'UTC'
  if (next === activeTimezone.value) return
  activeTimezone.value = next
  nowTick.value = Date.now()
}

/**
 * The active range in unix milliseconds. "今日" and "本月" use the site
 * timezone's local midnight and month start, matching the chart and table
 * labels; the backend receives plain UTC millisecond boundaries.
 *
 * `now` is re-read on every recomputation so switching presets after the page
 * has been open for a while still anchors on the real current time.
 */
export const currentRange = computed<ResolvedRange>(() => {
  const now = Math.max(nowTick.value, Date.now())
  const timezone = activeTimezone.value
  switch (state.preset) {
    case 'today':
      return { startAt: startOfZonedDay(now, timezone), endAt: now, preset: state.preset }
    case '7d':
      return { startAt: now - 7 * DAY, endAt: now, preset: state.preset }
    case '30d':
      return { startAt: now - 30 * DAY, endAt: now, preset: state.preset }
    case 'month':
      return { startAt: startOfZonedMonth(now, timezone), endAt: now, preset: state.preset }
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
  // A custom range is a pair of absolute instants; refreshing it would only
  // trigger a redundant refetch of the same query.
  if (state.preset === 'custom') return
  nowTick.value = Date.now()
}

/** How often visible pages re-anchor relative presets. */
export const RANGE_REFRESH_INTERVAL = 60_000

let stopAutoRefresh: (() => void) | null = null

/**
 * Keeps relative presets (24h/7d/30d/today/month) moving with the clock while
 * the page is visible. Hidden tabs stop the timer so they do not issue
 * background queries; becoming visible or focused re-anchors immediately.
 * Custom ranges are never touched. Returns an idempotent stop function.
 */
export function startRangeAutoRefresh(): () => void {
  if (stopAutoRefresh) return stopAutoRefresh

  let timer: ReturnType<typeof setInterval> | null = null
  const hasDOM = typeof document !== 'undefined'
  const isHidden = (): boolean => hasDOM && document.visibilityState === 'hidden'

  const clear = (): void => {
    if (timer !== null) {
      clearInterval(timer)
      timer = null
    }
  }
  const arm = (): void => {
    clear()
    if (isHidden()) return
    timer = setInterval(() => {
      if (!isHidden()) refreshRange()
    }, RANGE_REFRESH_INTERVAL)
  }
  const onVisibilityChange = (): void => {
    if (isHidden()) {
      clear()
      return
    }
    refreshRange()
    arm()
  }
  const onFocus = (): void => {
    if (isHidden()) return
    refreshRange()
    arm()
  }

  if (hasDOM) document.addEventListener('visibilitychange', onVisibilityChange)
  if (typeof window !== 'undefined') window.addEventListener('focus', onFocus)
  refreshRange()
  arm()

  const stop = (): void => {
    clear()
    if (hasDOM) document.removeEventListener('visibilitychange', onVisibilityChange)
    if (typeof window !== 'undefined') window.removeEventListener('focus', onFocus)
    if (stopAutoRefresh === stop) stopAutoRefresh = null
  }
  stopAutoRefresh = stop
  return stop
}
