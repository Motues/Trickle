/** Locale-aware formatting helpers. All values are Simplified Chinese. */

const numberFormatter = new Intl.NumberFormat('zh-CN')
const compactFormatter = new Intl.NumberFormat('zh-CN', {
  notation: 'compact',
  maximumFractionDigits: 1,
})

export function formatNumber(value: number | null | undefined): string {
  if (value === null || value === undefined || !Number.isFinite(value)) return '—'
  return numberFormatter.format(value)
}

/** Short form for chart axes, e.g. 12000 -> 1.2万. */
export function formatCompact(value: number): string {
  if (!Number.isFinite(value)) return '0'
  return compactFormatter.format(value)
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
 * usable baseline (previous <= 0), which the KPI card renders as "暂无对比".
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

const formatterCache = new Map<string, Intl.DateTimeFormat>()

function formatterFor(timeZone: string): Intl.DateTimeFormat {
  const cached = formatterCache.get(timeZone)
  if (cached) return cached
  const options: Intl.DateTimeFormatOptions = {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hourCycle: 'h23',
  }
  let formatter: Intl.DateTimeFormat
  try {
    formatter = new Intl.DateTimeFormat('en-US', { ...options, timeZone })
  } catch {
    // Invalid / missing IANA zone: fall back to the browser's zone so the UI
    // still renders instead of throwing inside a computed property.
    formatter = new Intl.DateTimeFormat('en-US', options)
  }
  formatterCache.set(timeZone, formatter)
  return formatter
}

function partsOf(milliseconds: number, timeZone: string): DateParts {
  const result: DateParts = {
    year: '1970',
    month: '01',
    day: '01',
    hour: '00',
    minute: '00',
    second: '00',
  }
  for (const part of formatterFor(timeZone).formatToParts(milliseconds)) {
    switch (part.type) {
      case 'year':
        result.year = part.value
        break
      case 'month':
        result.month = part.value
        break
      case 'day':
        result.day = part.value
        break
      case 'hour':
        result.hour = part.value
        break
      case 'minute':
        result.minute = part.value
        break
      case 'second':
        result.second = part.value
        break
      default:
        break
    }
  }
  return result
}

/** "2026-12-11 12:30:45" in the site timezone. */
export function formatDateTime(milliseconds: number, timeZone: string): string {
  if (!Number.isFinite(milliseconds)) return '—'
  const p = partsOf(milliseconds, timeZone)
  return `${p.year}-${p.month}-${p.day} ${p.hour}:${p.minute}:${p.second}`
}

/** "12-11 12:30:45" — compact table timestamp. */
export function formatDateTimeShort(milliseconds: number, timeZone: string): string {
  if (!Number.isFinite(milliseconds)) return '—'
  const p = partsOf(milliseconds, timeZone)
  return `${p.month}-${p.day} ${p.hour}:${p.minute}:${p.second}`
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
  return `${p.hour}:${p.minute}:${p.second}`
}

/** "12-11 12:30" — range summary. */
export function formatDateTimeMinute(milliseconds: number, timeZone: string): string {
  if (!Number.isFinite(milliseconds)) return '—'
  const p = partsOf(milliseconds, timeZone)
  return `${p.month}-${p.day} ${p.hour}:${p.minute}`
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
      return `${p.hour}:${p.minute}`
    case 'hour':
      return long ? `${p.month}-${p.day} ${p.hour}:${p.minute}` : `${p.hour}:${p.minute}`
    case 'day':
      return long ? `${p.year}-${p.month}-${p.day}` : `${p.month}-${p.day}`
    case 'week':
      return long ? `${p.year}-${p.month}-${p.day}` : `${p.month}-${p.day}`
    case 'month':
      return long ? `${p.year}年${p.month}月` : `${p.month}月`
    default:
      return p.month + '-' + p.day
  }
}

/** Formats an event's unix-seconds timestamp in the site timezone. */
export function formatEventTime(seconds: number, timeZone: string): string {
  return formatDateTimeShort(seconds * 1000, timeZone)
}

/** Converts unix milliseconds to a `datetime-local` input value (browser zone). */
export function toDatetimeLocal(milliseconds: number): string {
  const date = new Date(milliseconds)
  const pad = (value: number) => String(value).padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(
    date.getHours(),
  )}:${pad(date.getMinutes())}`
}

/** Parses a `datetime-local` value as browser-local time. */
export function fromDatetimeLocal(value: string): number | null {
  if (!value) return null
  const parsed = new Date(value).getTime()
  return Number.isFinite(parsed) ? parsed : null
}
