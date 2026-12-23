import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { locale } from '../i18n'
import { formatBucketLabel } from './format'
import {
  addMonths,
  addMonthsClamped,
  calendarDate,
  combineDayAndMinutes,
  dateFieldValue,
  dateKey,
  dateTimeFieldValue,
  minutesOfDay,
  monthMatrix,
  monthTitle,
  parseDateKey,
  parseTimeInput,
  shiftDay,
  startOfDay,
  startOfMonth,
  timeFieldValue,
  weekdayLabels,
  zonedCalendarDate,
  zonedDateKey,
} from './date-picker'

beforeEach(() => {
  locale.value = 'en'
})

afterEach(() => {
  vi.useRealTimers()
  locale.value = 'en'
})

describe('site date and time field values', () => {
  // Fixed UTC instants plus explicit IANA zones keep these assertions
  // independent of the runner's local timezone.
  const instant = Date.UTC(2026, 11, 13, 9, 5, 0)
  const boundary = Date.UTC(2026, 11, 13, 2, 0, 0)

  it('formats date, time, and combined field values in the site timezone', () => {
    expect(dateKey(calendarDate(2026, 11, 13))).toBe('2026-12-13')
    expect(parseDateKey('2026-12-13')).toEqual(calendarDate(2026, 11, 13))

    expect(dateFieldValue(instant, 'UTC')).toBe('2026-12-13')
    expect(timeFieldValue(instant, 'UTC')).toBe('09:05')
    expect(dateTimeFieldValue(instant, 'UTC')).toBe('2026-12-13 09:05')

    expect(dateFieldValue(instant, 'Asia/Shanghai')).toBe('2026-12-13')
    expect(timeFieldValue(instant, 'Asia/Shanghai')).toBe('17:05')
    expect(dateTimeFieldValue(instant, 'Asia/Shanghai')).toBe('2026-12-13 17:05')

    expect(dateFieldValue(instant, 'America/New_York')).toBe('2026-12-13')
    expect(timeFieldValue(instant, 'America/New_York')).toBe('04:05')
    expect(dateTimeFieldValue(instant, 'America/New_York')).toBe('2026-12-13 04:05')
  })

  it('uses the site calendar day even when it differs from the browser day', () => {
    // 2026-12-13 02:00 UTC is still Dec 12 in New York but already Dec 13 in
    // Shanghai and UTC.
    expect(zonedDateKey(boundary, 'Asia/Shanghai')).toBe('2026-12-13')
    expect(timeFieldValue(boundary, 'Asia/Shanghai')).toBe('10:00')
    expect(zonedDateKey(boundary, 'America/New_York')).toBe('2026-12-12')
    expect(timeFieldValue(boundary, 'America/New_York')).toBe('21:00')
    expect(zonedCalendarDate(boundary, 'America/New_York')).toEqual(calendarDate(2026, 11, 12))
  })

  it('pads single-digit months, days, hours, and minutes', () => {
    const early = Date.UTC(2026, 0, 2, 3, 4, 0)
    expect(dateFieldValue(early, 'UTC')).toBe('2026-01-02')
    expect(timeFieldValue(early, 'UTC')).toBe('03:04')
  })

  it('returns minutes since the site-local midnight', () => {
    expect(minutesOfDay(instant, 'UTC')).toBe(9 * 60 + 5)
    expect(minutesOfDay(instant, 'Asia/Shanghai')).toBe(17 * 60 + 5)
    expect(minutesOfDay(instant, 'America/New_York')).toBe(4 * 60 + 5)
    expect(minutesOfDay(Date.UTC(2026, 0, 1, 0, 0), 'UTC')).toBe(0)
    expect(minutesOfDay(Date.UTC(2026, 0, 1, 23, 59), 'UTC')).toBe(23 * 60 + 59)
  })
})

describe('parseTimeInput', () => {
  it.each([
    ['9:05', 545],
    ['09:05', 545],
    ['9：05', 545],
    ['0905', 545],
    ['23:59', 1439],
    ['0000', 0],
    [' 7:30 ', 450],
  ])('parses %j', (input, expected) => {
    expect(parseTimeInput(input)).toBe(expected)
  })

  it.each(['', '  ', 'abc', '24:00', '12:60', '2400', '1260', '123', '1:2:3', '-1:00', '12:5x'])(
    'rejects %j',
    (input) => {
      expect(parseTimeInput(input)).toBeNull()
    },
  )
})

describe('combineDayAndMinutes', () => {
  it('applies a site-local time of day to the given calendar day', () => {
    const day = calendarDate(2026, 11, 13)

    expect(combineDayAndMinutes(day, 9 * 60 + 5, 'UTC')).toBe(Date.UTC(2026, 11, 13, 9, 5))
    expect(combineDayAndMinutes(day, 9 * 60 + 5, 'Asia/Shanghai')).toBe(
      Date.UTC(2026, 11, 13, 1, 5),
    )
    expect(combineDayAndMinutes(day, 9 * 60 + 5, 'America/New_York')).toBe(
      Date.UTC(2026, 11, 13, 14, 5),
    )
    expect(combineDayAndMinutes(day, 23 * 60 + 59, 'Asia/Shanghai')).toBe(
      Date.UTC(2026, 11, 13, 15, 59),
    )
    expect(combineDayAndMinutes(day, 0, 'Asia/Shanghai')).toBe(Date.UTC(2026, 11, 12, 16, 0))
  })

  it('handles the DST day boundaries and chart day labels consistently', () => {
    const zone = 'America/New_York'

    // Fall back: 2026-11-01 has 25 local hours; the picker's whole-day range
    // still formats as that single site-local day in chart labels.
    const fallDay = calendarDate(2026, 10, 1)
    const fallStart = combineDayAndMinutes(fallDay, 0, zone)
    const fallEnd = combineDayAndMinutes(fallDay, 23 * 60 + 59, zone)
    expect(fallStart).toBe(Date.UTC(2026, 10, 1, 4, 0))
    expect(fallEnd).toBe(Date.UTC(2026, 10, 2, 4, 59))
    expect(formatBucketLabel(fallStart, 'day', zone, true)).toBe('2026-11-01')
    expect(formatBucketLabel(fallEnd, 'day', zone, true)).toBe('2026-11-01')

    // Spring forward: 2026-03-08 has 23 local hours.
    const springDay = calendarDate(2026, 2, 8)
    const springStart = combineDayAndMinutes(springDay, 0, zone)
    const springEnd = combineDayAndMinutes(springDay, 23 * 60 + 59, zone)
    expect(springStart).toBe(Date.UTC(2026, 2, 8, 5, 0))
    expect(springEnd).toBe(Date.UTC(2026, 2, 9, 3, 59))
    expect(formatBucketLabel(springStart, 'day', zone, true)).toBe('2026-03-08')
    expect(formatBucketLabel(springEnd, 'day', zone, true)).toBe('2026-03-08')
  })
})

describe('site calendar boundaries', () => {
  const value = Date.UTC(2026, 11, 13, 15, 30, 45, 123)

  it('computes the start of the site-local day', () => {
    expect(startOfDay(value, 'UTC')).toBe(Date.UTC(2026, 11, 13, 0, 0))
    expect(startOfDay(value, 'Asia/Shanghai')).toBe(Date.UTC(2026, 11, 12, 16, 0))
    expect(startOfDay(value, 'America/New_York')).toBe(Date.UTC(2026, 11, 13, 5, 0))
  })

  it('computes the site-local month start as a calendar day', () => {
    expect(startOfMonth(Date.UTC(2026, 11, 13, 15, 30), 'Asia/Shanghai')).toEqual(
      calendarDate(2026, 11, 1),
    )
    expect(startOfMonth(Date.UTC(2026, 11, 31, 16, 30), 'Asia/Shanghai')).toEqual(
      calendarDate(2027, 0, 1),
    )
    expect(startOfMonth(Date.UTC(2026, 11, 31, 16, 30), 'America/New_York')).toEqual(
      calendarDate(2026, 11, 1),
    )
  })

  it('adds months to the first of the month', () => {
    expect(addMonths(calendarDate(2026, 0, 31), 1)).toEqual(calendarDate(2026, 1, 1))
    expect(addMonths(calendarDate(2026, 11, 1), 1)).toEqual(calendarDate(2027, 0, 1))
    expect(addMonths(calendarDate(2026, 0, 15), -1)).toEqual(calendarDate(2025, 11, 1))
  })

  it('adds months while clamping the day', () => {
    expect(addMonthsClamped(calendarDate(2026, 0, 31), 1)).toEqual(calendarDate(2026, 1, 28))
    expect(addMonthsClamped(calendarDate(2024, 0, 31), 1)).toEqual(calendarDate(2024, 1, 29))
    expect(addMonthsClamped(calendarDate(2026, 2, 31), -1)).toEqual(calendarDate(2026, 1, 28))
    expect(addMonthsClamped(calendarDate(2026, 11, 31), 2)).toEqual(calendarDate(2027, 1, 28))
    expect(addMonthsClamped(calendarDate(2026, 4, 31), 1)).toEqual(calendarDate(2026, 5, 30))
    expect(addMonthsClamped(calendarDate(2026, 1, 15), 1)).toEqual(calendarDate(2026, 2, 15))
  })

  it('shifts days across month and year boundaries', () => {
    expect(shiftDay(calendarDate(2026, 11, 31), 1)).toEqual(calendarDate(2027, 0, 1))
    expect(shiftDay(calendarDate(2024, 2, 1), -1)).toEqual(calendarDate(2024, 1, 29))
    expect(shiftDay(calendarDate(2026, 0, 1), -1)).toEqual(calendarDate(2025, 11, 31))
  })
})

describe('monthMatrix', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(Date.UTC(2026, 11, 15, 12, 0, 0))
  })

  it('returns six Monday-first weeks around December 2026', () => {
    const cells = monthMatrix(calendarDate(2026, 11, 1), 'UTC')

    expect(cells).toHaveLength(42)
    expect(new Set(cells.map((cell) => cell.key)).size).toBe(42)

    expect(cells[0].key).toBe('2026-11-30')
    expect(cells[0].day).toBe(30)
    expect(cells[0].inCurrentMonth).toBe(false)

    expect(cells[1].key).toBe('2026-12-01')
    expect(cells[1].day).toBe(1)
    expect(cells[1].inCurrentMonth).toBe(true)

    expect(cells[31].key).toBe('2026-12-31')
    expect(cells[31].inCurrentMonth).toBe(true)

    expect(cells[32].key).toBe('2027-01-01')
    expect(cells[32].inCurrentMonth).toBe(false)
    expect(cells[41].key).toBe('2027-01-10')
    expect(cells[41].inCurrentMonth).toBe(false)
  })

  it('marks only the site-local today cell', () => {
    const cells = monthMatrix(calendarDate(2026, 11, 1), 'Asia/Shanghai')
    const todayCells = cells.filter((cell) => cell.isToday)

    expect(todayCells).toHaveLength(1)
    expect(todayCells[0].key).toBe('2026-12-15')
  })

  it('highlights a different day when the site timezone crosses midnight first', () => {
    // 2026-12-15 23:30 UTC is Dec 16 07:30 in Shanghai but Dec 15 18:30 in
    // New York, so the same instant highlights different cells per site.
    vi.setSystemTime(Date.UTC(2026, 11, 15, 23, 30, 0))

    const shanghai = monthMatrix(calendarDate(2026, 11, 1), 'Asia/Shanghai')
    const newYork = monthMatrix(calendarDate(2026, 11, 1), 'America/New_York')

    expect(shanghai.filter((cell) => cell.isToday).map((cell) => cell.key)).toEqual(['2026-12-16'])
    expect(newYork.filter((cell) => cell.isToday).map((cell) => cell.key)).toEqual(['2026-12-15'])
  })

  it('marks no cell when today is in another month', () => {
    const cells = monthMatrix(calendarDate(2026, 9, 1), 'UTC')
    expect(cells.some((cell) => cell.isToday)).toBe(false)
  })
})

describe('localized labels', () => {
  it('formats the month title in the active language', () => {
    const january = calendarDate(2026, 0, 15)
    expect(monthTitle(january)).toBe('January 2026')

    locale.value = 'zh-CN'
    expect(monthTitle(january)).toBe('2026年1月')
  })

  it('returns Monday-first weekday headings in the active language', () => {
    expect(weekdayLabels()).toEqual(['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'])

    locale.value = 'zh-CN'
    expect(weekdayLabels()).toEqual(['一', '二', '三', '四', '五', '六', '日'])
  })
})
