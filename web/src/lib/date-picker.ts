/** Local-time helpers for the custom date range picker. */

import { locale, localeTag } from '../i18n'

export interface CalendarCell {
  date: Date
  key: string
  day: number
  inCurrentMonth: boolean
  isToday: boolean
}

function pad(value: number): string {
  return String(value).padStart(2, '0')
}

export function dateKey(date: Date): string {
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`
}

/** "2026-12-13" in the browser's local time zone. */
export function dateFieldValue(milliseconds: number): string {
  return dateKey(new Date(milliseconds))
}

/** "09:05" in the browser's local time zone. */
export function timeFieldValue(milliseconds: number): string {
  const date = new Date(milliseconds)
  return `${pad(date.getHours())}:${pad(date.getMinutes())}`
}

/** "2026-12-13 09:05" in the browser's local time zone. */
export function dateTimeFieldValue(milliseconds: number): string {
  return `${dateFieldValue(milliseconds)} ${timeFieldValue(milliseconds)}`
}

export function minutesOfDay(milliseconds: number): number {
  const date = new Date(milliseconds)
  return date.getHours() * 60 + date.getMinutes()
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

/** Applies a time of day to a calendar day in the browser's local time zone. */
export function combineDayAndMinutes(day: Date, minutes: number): number {
  return new Date(
    day.getFullYear(),
    day.getMonth(),
    day.getDate(),
    Math.floor(minutes / 60),
    minutes % 60,
    0,
    0,
  ).getTime()
}

export function startOfDay(milliseconds: number): number {
  const date = new Date(milliseconds)
  return new Date(date.getFullYear(), date.getMonth(), date.getDate()).getTime()
}

export function startOfMonth(milliseconds: number): Date {
  const date = new Date(milliseconds)
  return new Date(date.getFullYear(), date.getMonth(), 1)
}

export function addMonths(date: Date, amount: number): Date {
  return new Date(date.getFullYear(), date.getMonth() + amount, 1)
}

/** Shifts by whole months while clamping the day (Jan 31 + 1 month = Feb 28). */
export function addMonthsClamped(date: Date, amount: number): Date {
  const target = new Date(date.getFullYear(), date.getMonth() + amount, 1)
  const lastDay = new Date(target.getFullYear(), target.getMonth() + 1, 0).getDate()
  target.setDate(Math.min(date.getDate(), lastDay))
  return target
}

export function shiftDay(date: Date, days: number): Date {
  return new Date(date.getFullYear(), date.getMonth(), date.getDate() + days)
}

/** Six full weeks (Monday first) for a stable calendar height. */
export function monthMatrix(month: Date): CalendarCell[] {
  const year = month.getFullYear()
  const monthIndex = month.getMonth()
  const first = new Date(year, monthIndex, 1)
  const offset = (first.getDay() + 6) % 7
  const today = dateKey(new Date())

  return Array.from({ length: 42 }, (_, index) => {
    const date = new Date(year, monthIndex, 1 - offset + index)
    const key = dateKey(date)
    return {
      date,
      key,
      day: date.getDate(),
      inCurrentMonth: date.getMonth() === monthIndex,
      isToday: key === today,
    }
  })
}

export function monthTitle(date: Date): string {
  try {
    return new Intl.DateTimeFormat(localeTag(), { year: 'numeric', month: 'long' }).format(date)
  } catch {
    return `${date.getFullYear()}-${date.getMonth() + 1}`
  }
}

/** Monday-first weekday headings for the calendar grid. */
export function weekdayLabels(): readonly string[] {
  return locale.value === 'en'
    ? ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun']
    : ['一', '二', '三', '四', '五', '六', '日']
}
