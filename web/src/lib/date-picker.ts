/** Site-timezone helpers for the custom date range picker. */

import { locale, localeTag } from '../i18n'
import { startOfZonedDay, zonedParts, zonedTimeToUtc } from './timezone'

export interface CalendarCell {
  /** Calendar day stored as UTC midnight of that date (no instant semantics). */
  date: Date
  key: string
  day: number
  inCurrentMonth: boolean
  isToday: boolean
}

function pad(value: number): string {
  return String(value).padStart(2, '0')
}

/** Builds a timezone-independent calendar day; monthIndex is 0-based. */
export function calendarDate(year: number, monthIndex: number, day: number): Date {
  const date = new Date(0)
  date.setUTCHours(0, 0, 0, 0)
  date.setUTCFullYear(year, monthIndex, day)
  return date
}

function calendarYear(date: Date): number {
  return date.getUTCFullYear()
}

function calendarMonth(date: Date): number {
  return date.getUTCMonth()
}

function calendarDay(date: Date): number {
  return date.getUTCDate()
}

/** "2026-12-13" for a calendar day. */
export function dateKey(date: Date): string {
  return `${String(calendarYear(date)).padStart(4, '0')}-${pad(calendarMonth(date) + 1)}-${pad(
    calendarDay(date),
  )}`
}

/** Parses "2026-12-13" back into a calendar day. */
export function parseDateKey(key: string): Date {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(key)
  if (!match) return calendarDate(1970, 0, 1)
  return calendarDate(Number(match[1]), Number(match[2]) - 1, Number(match[3]))
}

/** The site-local calendar day containing an instant. */
export function zonedCalendarDate(milliseconds: number, timeZone: string): Date {
  const parts = zonedParts(milliseconds, timeZone)
  return calendarDate(parts.year, parts.month - 1, parts.day)
}

/** "2026-12-13" in the site time zone. */
export function zonedDateKey(milliseconds: number, timeZone: string): string {
  return dateKey(zonedCalendarDate(milliseconds, timeZone))
}

/** "2026-12-13" in the site time zone. */
export function dateFieldValue(milliseconds: number, timeZone: string): string {
  return zonedDateKey(milliseconds, timeZone)
}

/** "09:05" in the site time zone. */
export function timeFieldValue(milliseconds: number, timeZone: string): string {
  const parts = zonedParts(milliseconds, timeZone)
  return `${pad(parts.hour)}:${pad(parts.minute)}`
}

/** "2026-12-13 09:05" in the site time zone. */
export function dateTimeFieldValue(milliseconds: number, timeZone: string): string {
  return `${dateFieldValue(milliseconds, timeZone)} ${timeFieldValue(milliseconds, timeZone)}`
}

export function minutesOfDay(milliseconds: number, timeZone: string): number {
  const parts = zonedParts(milliseconds, timeZone)
  return parts.hour * 60 + parts.minute
}

/**
 * Accepts "9:05", "09:05", "9：05", or "0905". Returns minutes since midnight,
 * or null for an invalid time.
 */
export function parseTimeInput(value: string): number | null {
  const normalized = value.trim().replace('：', ':')
  let hours: number
  let minutes: number

  const withColon = /^(\d{1,2}):(\d{1,2})$/.exec(normalized)
  if (withColon) {
    hours = Number(withColon[1])
    minutes = Number(withColon[2])
  } else {
    const compact = /^(\d{2})(\d{2})$/.exec(normalized)
    if (!compact) return null
    hours = Number(compact[1])
    minutes = Number(compact[2])
  }

  if (hours > 23 || minutes > 59) return null
  return hours * 60 + minutes
}

/** Applies a time of day to a calendar day in the site time zone. */
export function combineDayAndMinutes(day: Date, minutes: number, timeZone: string): number {
  return zonedTimeToUtc(
    {
      year: calendarYear(day),
      month: calendarMonth(day) + 1,
      day: calendarDay(day),
      hour: Math.floor(minutes / 60),
      minute: minutes % 60,
    },
    timeZone,
  )
}

/** First instant of a day in the site time zone. */
export function startOfDay(milliseconds: number, timeZone: string): number {
  return startOfZonedDay(milliseconds, timeZone)
}

/** Calendar day of the site-local month start containing the instant. */
export function startOfMonth(milliseconds: number, timeZone: string): Date {
  const parts = zonedParts(milliseconds, timeZone)
  return calendarDate(parts.year, parts.month - 1, 1)
}

export function addMonths(date: Date, amount: number): Date {
  return calendarDate(calendarYear(date), calendarMonth(date) + amount, 1)
}

/** Shifts by whole months while clamping the day (Jan 31 + 1 month = Feb 28). */
export function addMonthsClamped(date: Date, amount: number): Date {
  const target = addMonths(date, amount)
  const lastDay = calendarDay(calendarDate(calendarYear(target), calendarMonth(target) + 1, 0))
  return calendarDate(
    calendarYear(target),
    calendarMonth(target),
    Math.min(calendarDay(date), lastDay),
  )
}

export function shiftDay(date: Date, days: number): Date {
  return calendarDate(calendarYear(date), calendarMonth(date), calendarDay(date) + days)
}

/** Six full weeks (Monday first) for a stable calendar height. */
export function monthMatrix(month: Date, timeZone: string): CalendarCell[] {
  const year = calendarYear(month)
  const monthIndex = calendarMonth(month)
  const first = calendarDate(year, monthIndex, 1)
  const offset = (first.getUTCDay() + 6) % 7
  const today = zonedDateKey(Date.now(), timeZone)

  return Array.from({ length: 42 }, (_, index) => {
    const date = calendarDate(year, monthIndex, 1 - offset + index)
    const key = dateKey(date)
    return {
      date,
      key,
      day: calendarDay(date),
      inCurrentMonth: calendarMonth(date) === monthIndex,
      isToday: key === today,
    }
  })
}

export function monthTitle(date: Date): string {
  try {
    return new Intl.DateTimeFormat(localeTag(), {
      year: 'numeric',
      month: 'long',
      timeZone: 'UTC',
    }).format(date)
  } catch {
    return `${calendarYear(date)}-${calendarMonth(date) + 1}`
  }
}

/** Monday-first weekday headings for the calendar grid. */
export function weekdayLabels(): readonly string[] {
  return locale.value === 'en'
    ? ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun']
    : ['一', '二', '三', '四', '五', '六', '日']
}
