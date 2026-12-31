/** Locale-aware formatting helpers. */

import { locale, localeTag } from '../i18n'
import { timeFormat } from './timeFormat'
import { zonedParts } from './timezone'

const numberFormatters = new Map<string, Intl.NumberFormat>()
const compactFormatters = new Map<string, Intl.NumberFormat>()

function numberFormatter(): Intl.NumberFormat {
  const tag = localeTag()
  let formatter = numberFormatters.get(tag)
  if (!formatter) {
    formatter = new Intl.NumberFormat(tag)
    numberFormatters.set(tag, formatter)
  }
  return formatter
}

function compactFormatter(): Intl.NumberFormat {
  const tag = localeTag()
  let formatter = compactFormatters.get(tag)
  if (!formatter) {
    formatter = new Intl.NumberFormat(tag, { notation: 'compact', maximumFractionDigits: 1 })
    compactFormatters.set(tag, formatter)
  }
  return formatter
}

export function formatNumber(value: number | null | undefined): string {
  if (value === null || value === undefined || !Number.isFinite(value)) return '—'
  return numberFormatter().format(value)
}

/** Short form for chart axes, e.g. 12000 -> 1.2万 (zh) / 12K (en). */
export function formatCompact(value: number): string {
  if (!Number.isFinite(value)) return '0'
  return compactFormatter().format(value)
}

/** Bytes -> "820 B" / "59 MB" / "1.2 GB". */
export function formatBytes(bytes: number | null | undefined): string {
  if (bytes === null || bytes === undefined || !Number.isFinite(bytes) || bytes <= 0) return '—'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let value = bytes
  let unit = 0
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024
    unit += 1
  }
  return `${value >= 10 || unit === 0 ? Math.round(value) : value.toFixed(1)} ${units[unit]}`
}

/** Seconds -> "45s" / "1m 23s" / "2h 5m". */
export function formatDuration(seconds: number | null | undefined): string {
  if (seconds === null || seconds === undefined || !Number.isFinite(seconds)) return '—'
  const total = Math.max(0, Math.round(seconds))
  if (total < 60) return `${total}s`
  if (total < 3600) {
    const minutes = Math.floor(total / 60)
    const rest = total % 60
    return rest === 0 ? `${minutes}m` : `${minutes}m ${rest}s`
  }
  const hours = Math.floor(total / 3600)
  const minutes = Math.floor((total % 3600) / 60)
  return minutes === 0 ? `${hours}h` : `${hours}h ${minutes}m`
}

/** Ratio in [0, 1] -> "12.3%". Null/NaN -> "—". */
export function formatRatio(ratio: number | null | undefined): string {
  if (ratio === null || ratio === undefined || !Number.isFinite(ratio)) return '—'
  return `${(ratio * 100).toFixed(1)}%`
}

export type DeltaDirection = -1 | 0 | 1

export interface Delta {
  /** e.g. "+12.3%" / "-4.0%" / "0.0%" */
  text: string
  direction: DeltaDirection
  percent: number
}

/**
 * Percentage change against the previous period. Returns null when there is no
 * usable baseline (previous <= 0), so the KPI card omits the comparison line.
 */
export function computeDelta(current: number, previous: number | null | undefined): Delta | null {
  if (previous === null || previous === undefined || !Number.isFinite(previous)) return null
  if (previous <= 0 || !Number.isFinite(current)) return null
  const ratio = (current - previous) / previous
  if (!Number.isFinite(ratio)) return null
  const percent = Math.abs(ratio) * 100
  const direction: DeltaDirection = ratio > 0.0005 ? 1 : ratio < -0.0005 ? -1 : 0
  const sign = direction > 0 ? '+' : direction < 0 ? '-' : ''
  return { text: `${sign}${percent.toFixed(1)}%`, direction, percent }
}

export type Granularity = 'minute' | 'hour' | 'day' | 'week' | 'month'

interface DateParts {
  year: string
  month: string
  day: string
  hour: string
  minute: string
  second: string
}

function pad(value: number, width = 2): string {
  return String(value).padStart(width, '0')
}

function partsOf(milliseconds: number, timeZone: string): DateParts {
  const parts = zonedParts(milliseconds, timeZone)
  return {
    year: String(parts.year),
    month: pad(parts.month),
    day: pad(parts.day),
    hour: pad(parts.hour),
    minute: pad(parts.minute),
    second: pad(parts.second),
  }
}

type Meridiem = 'am' | 'pm'

function splitHour12(hour: number): { hour: number; meridiem: Meridiem } {
  const meridiem: Meridiem = hour < 12 ? 'am' : 'pm'
  const hour12 = hour % 12 === 0 ? 12 : hour % 12
  return { hour: hour12, meridiem }
}

function meridiemLabel(meridiem: Meridiem): string {
  if (locale.value === 'zh-CN') return meridiem === 'am' ? '上午' : '下午'
  return meridiem === 'am' ? 'AM' : 'PM'
}

/**
 * Clock text for one zoned timestamp. The 24-hour form is `HH:mm[:ss]`; the
 * 12-hour form localizes the meridiem (上午/下午 or AM/PM) and places it before
 * the clock in Chinese and after it in English.
 */
function timeText(p: DateParts, withSeconds: boolean): string {
  const seconds = withSeconds ? `:${p.second}` : ''
  if (timeFormat.value === '12h') {
    const { hour, meridiem } = splitHour12(Number(p.hour))
    const clock = `${hour}:${p.minute}${seconds}`
    const label = meridiemLabel(meridiem)
    return locale.value === 'zh-CN' ? `${label} ${clock}` : `${clock} ${label}`
  }
  return `${p.hour}:${p.minute}${seconds}`
}

/** "2026-12-11 12:30:45" in the site timezone. */
export function formatDateTime(milliseconds: number, timeZone: string): string {
  if (!Number.isFinite(milliseconds)) return '—'
  const p = partsOf(milliseconds, timeZone)
  return `${p.year}-${p.month}-${p.day} ${timeText(p, true)}`
}

/** "12-11 12:30:45" — compact table timestamp. */
export function formatDateTimeShort(milliseconds: number, timeZone: string): string {
  if (!Number.isFinite(milliseconds)) return '—'
  const p = partsOf(milliseconds, timeZone)
  return `${p.month}-${p.day} ${timeText(p, true)}`
}

/** "2026-12-11". */
export function formatDate(milliseconds: number, timeZone: string): string {
  if (!Number.isFinite(milliseconds)) return '—'
  const p = partsOf(milliseconds, timeZone)
  return `${p.year}-${p.month}-${p.day}`
}

/** "12:30:45". */
export function formatTime(milliseconds: number, timeZone: string): string {
  if (!Number.isFinite(milliseconds)) return '—'
  const p = partsOf(milliseconds, timeZone)
  return timeText(p, true)
}

/** "12-11 12:30" — range summary. */
export function formatDateTimeMinute(milliseconds: number, timeZone: string): string {
  if (!Number.isFinite(milliseconds)) return '—'
  const p = partsOf(milliseconds, timeZone)
  return `${p.month}-${p.day} ${timeText(p, false)}`
}

/** "12-11 12:30 – 12-12 12:30" — shared picker and export range label. */
export function formatRangeLabel(startAt: number, endAt: number, timeZone: string): string {
  return `${formatDateTimeMinute(startAt, timeZone)} – ${formatDateTimeMinute(endAt, timeZone)}`
}

/** Axis label for a series bucket. `long` includes the date for hour buckets. */
export function formatBucketLabel(
  milliseconds: number,
  granularity: Granularity,
  timeZone: string,
  long = false,
): string {
  const p = partsOf(milliseconds, timeZone)
  switch (granularity) {
    case 'minute':
      return timeText(p, false)
    case 'hour':
      return long ? `${p.month}-${p.day} ${timeText(p, false)}` : timeText(p, false)
    case 'day':
      return long ? `${p.year}-${p.month}-${p.day}` : `${p.month}-${p.day}`
    case 'week':
      return long ? `${p.year}-${p.month}-${p.day}` : `${p.month}-${p.day}`
    case 'month':
      return formatMonthLabel(p.year, p.month, long)
    default:
      return p.month + '-' + p.day
  }
}

/** "12月" / "2026年12月" or "Dec" / "Dec 2026" in the active language. */
function formatMonthLabel(year: string, month: string, long: boolean): string {
  const date = new Date(Date.UTC(Number(year), Number(month) - 1, 1))
  const options: Intl.DateTimeFormatOptions = long
    ? { year: 'numeric', month: 'short', timeZone: 'UTC' }
    : { month: 'short', timeZone: 'UTC' }
  try {
    return new Intl.DateTimeFormat(localeTag(), options).format(date)
  } catch {
    return long ? `${year}-${month}` : month
  }
}

/** Formats an event's unix-seconds timestamp in the site timezone. */
export function formatEventTime(seconds: number, timeZone: string): string {
  return formatDateTimeShort(seconds * 1000, timeZone)
}
