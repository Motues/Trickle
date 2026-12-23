/** IANA time zone helpers shared by range, picker, and display formatting. */

export interface ZonedParts {
  year: number
  /** 1-12. */
  month: number
  day: number
  hour: number
  minute: number
  second: number
}

export interface WallTime {
  year: number
  /** 1-12. */
  month: number
  day: number
  hour?: number
  minute?: number
  second?: number
  millisecond?: number
}

const DAY = 24 * 60 * 60 * 1000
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

/** Calendar and clock fields of an instant in the given IANA time zone. */
export function zonedParts(milliseconds: number, timeZone: string): ZonedParts {
  const result: ZonedParts = { year: 1970, month: 1, day: 1, hour: 0, minute: 0, second: 0 }
  for (const part of formatterFor(timeZone).formatToParts(milliseconds)) {
    switch (part.type) {
      case 'year':
        result.year = Number(part.value)
        break
      case 'month':
        result.month = Number(part.value)
        break
      case 'day':
        result.day = Number(part.value)
        break
      case 'hour':
        result.hour = Number(part.value)
        break
      case 'minute':
        result.minute = Number(part.value)
        break
      case 'second':
        result.second = Number(part.value)
        break
      default:
        break
    }
  }
  return result
}

/** UTC milliseconds for calendar/clock components, without local-time coercion. */
function utcMilliseconds(
  year: number,
  month: number,
  day: number,
  hour: number,
  minute: number,
  second: number,
  millisecond: number,
): number {
  const date = new Date(0)
  date.setUTCHours(hour, minute, second, millisecond)
  date.setUTCFullYear(year, month - 1, day)
  return date.getTime()
}

/** Offset in milliseconds such that instant + offset reads as wall time. */
function offsetAt(milliseconds: number, timeZone: string): number {
  const parts = zonedParts(milliseconds, timeZone)
  const wall = utcMilliseconds(
    parts.year,
    parts.month,
    parts.day,
    parts.hour,
    parts.minute,
    parts.second,
    0,
  )
  return wall - Math.floor(milliseconds / 1000) * 1000
}

/**
 * Converts a wall-clock time in an IANA zone to UTC milliseconds.
 *
 * The offset is resolved around the target instant so DST transitions work.
 * For ambiguous fall-back times the earlier instant is chosen; for
 * nonexistent spring-forward times the result shifts forward by the gap (the
 * same disambiguation Temporal calls "compatible"). This also makes a day
 * whose local midnight is skipped start at its first real instant.
 */
export function zonedTimeToUtc(wall: WallTime, timeZone: string): number {
  const hour = wall.hour ?? 0
  const minute = wall.minute ?? 0
  const second = wall.second ?? 0
  const millisecond = wall.millisecond ?? 0
  const target = utcMilliseconds(wall.year, wall.month, wall.day, hour, minute, second, millisecond)

  const offsets = new Set<number>()
  for (const probe of [target - DAY, target, target + DAY]) {
    offsets.add(offsetAt(probe, timeZone))
  }

  let exact: number | null = null
  let forward: { time: number; delta: number } | null = null
  let nearest: { time: number; delta: number } | null = null

  for (const offset of offsets) {
    const candidate = target - offset
    const parts = zonedParts(candidate, timeZone)
    const actual = utcMilliseconds(
      parts.year,
      parts.month,
      parts.day,
      parts.hour,
      parts.minute,
      parts.second,
      millisecond,
    )
    const delta = actual - target
    if (delta === 0) {
      if (exact === null || candidate < exact) exact = candidate
      continue
    }
    if (
      delta > 0 &&
      (forward === null ||
        delta < forward.delta ||
        (delta === forward.delta && candidate < forward.time))
    ) {
      forward = { time: candidate, delta }
    }
    if (nearest === null || Math.abs(delta) < Math.abs(nearest.delta)) {
      nearest = { time: candidate, delta }
    }
  }

  if (exact !== null) return exact
  if (forward !== null) return forward.time
  return nearest?.time ?? target - offsetAt(target, timeZone)
}

/** First instant of the calendar day containing `milliseconds` in `timeZone`. */
export function startOfZonedDay(milliseconds: number, timeZone: string): number {
  const parts = zonedParts(milliseconds, timeZone)
  return zonedTimeToUtc({ year: parts.year, month: parts.month, day: parts.day }, timeZone)
}

/** First instant of the calendar month containing `milliseconds` in `timeZone`. */
export function startOfZonedMonth(milliseconds: number, timeZone: string): number {
  const parts = zonedParts(milliseconds, timeZone)
  return zonedTimeToUtc({ year: parts.year, month: parts.month, day: 1 }, timeZone)
}
