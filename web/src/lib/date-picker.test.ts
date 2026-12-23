import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { locale } from '../i18n'
import {
  addMonths,
  addMonthsClamped,
  combineDayAndMinutes,
  dateFieldValue,
  dateKey,
  dateTimeFieldValue,
  minutesOfDay,
  monthMatrix,
  monthTitle,
  parseTimeInput,
  shiftDay,
  startOfDay,
  startOfMonth,
  timeFieldValue,
  weekdayLabels,
} from './date-picker'

beforeEach(() => {
  locale.value = 'en'
})

afterEach(() => {
  vi.useRealTimers()
  locale.value = 'en'
})

describe('local date and time field values', () => {
  // Build the fixture with the Date constructor (local time) so the expected
  // strings do not depend on the runner's timezone.
  const local = new Date(2026, 11, 13, 9, 5, 0)

  it('formats date, time, and combined field values', () => {
    expect(dateKey(local)).toBe('2026-12-13')
    expect(dateFieldValue(local.getTime())).toBe('2026-12-13')
    expect(timeFieldValue(local.getTime())).toBe('09:05')
    expect(dateTimeFieldValue(local.getTime())).toBe('2026-12-13 09:05')
  })

  it('pads single-digit months, days, hours, and minutes', () => {
    const early = new Date(2026, 0, 2, 3, 4, 0)
    expect(dateKey(early)).toBe('2026-01-02')
    expect(timeFieldValue(early.getTime())).toBe('03:04')
  })

  it('returns minutes since local midnight', () => {
    expect(minutesOfDay(local.getTime())).toBe(9 * 60 + 5)
    expect(minutesOfDay(new Date(2026, 0, 1, 0, 0).getTime())).toBe(0)
    expect(minutesOfDay(new Date(2026, 0, 1, 23, 59).getTime())).toBe(23 * 60 + 59)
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
  it('applies a local time of day to the given calendar day', () => {
    const day = new Date(2026, 11, 13, 15, 30, 0)

    const morning = combineDayAndMinutes(day, 9 * 60 + 5)
    expect(new Date(morning)).toEqual(new Date(2026, 11, 13, 9, 5, 0, 0))
    expect(new Date(morning).getSeconds()).toBe(0)
    expect(new Date(morning).getMilliseconds()).toBe(0)

    const lastMinute = combineDayAndMinutes(day, 23 * 60 + 59)
    expect(new Date(lastMinute)).toEqual(new Date(2026, 11, 13, 23, 59, 0, 0))

    const midnight = combineDayAndMinutes(day, 0)
    expect(new Date(midnight)).toEqual(new Date(2026, 11, 13, 0, 0, 0, 0))
  })
})

describe('local calendar boundaries', () => {
  it('computes local start of day', () => {
    const value = new Date(2026, 11, 13, 15, 30, 45, 123).getTime()
    expect(startOfDay(value)).toBe(new Date(2026, 11, 13, 0, 0, 0, 0).getTime())
  })

  it('computes local start of month', () => {
    const value = new Date(2026, 11, 13, 15, 30).getTime()
    expect(startOfMonth(value)).toEqual(new Date(2026, 11, 1, 0, 0, 0, 0))
  })

  it('adds months to the first of the month', () => {
    expect(addMonths(new Date(2026, 0, 31), 1)).toEqual(new Date(2026, 1, 1))
    expect(addMonths(new Date(2026, 11, 1), 1)).toEqual(new Date(2027, 0, 1))
    expect(addMonths(new Date(2026, 0, 15), -1)).toEqual(new Date(2025, 11, 1))
  })

  it('adds months while clamping the day', () => {
    expect(addMonthsClamped(new Date(2026, 0, 31), 1)).toEqual(new Date(2026, 1, 28))
    expect(addMonthsClamped(new Date(2024, 0, 31), 1)).toEqual(new Date(2024, 1, 29))
    expect(addMonthsClamped(new Date(2026, 2, 31), -1)).toEqual(new Date(2026, 1, 28))
    expect(addMonthsClamped(new Date(2026, 11, 31), 2)).toEqual(new Date(2027, 1, 28))
    expect(addMonthsClamped(new Date(2026, 4, 31), 1)).toEqual(new Date(2026, 5, 30))
    expect(addMonthsClamped(new Date(2026, 1, 15), 1)).toEqual(new Date(2026, 2, 15))
  })

  it('shifts days across month and year boundaries', () => {
    expect(shiftDay(new Date(2026, 11, 31), 1)).toEqual(new Date(2027, 0, 1))
    expect(shiftDay(new Date(2024, 2, 1), -1)).toEqual(new Date(2024, 1, 29))
    expect(shiftDay(new Date(2026, 0, 1), -1)).toEqual(new Date(2025, 11, 31))
  })
})

describe('monthMatrix', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date(2026, 11, 15, 12, 0, 0))
  })

  it('returns six Monday-first weeks around December 2026', () => {
    const cells = monthMatrix(new Date(2026, 11, 1))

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

  it('marks only the local today cell', () => {
    const cells = monthMatrix(new Date(2026, 11, 1))
    const todayCells = cells.filter((cell) => cell.isToday)

    expect(todayCells).toHaveLength(1)
    expect(todayCells[0].key).toBe('2026-12-15')
  })

  it('marks no cell when today is in another month', () => {
    const cells = monthMatrix(new Date(2026, 9, 1))
    expect(cells.some((cell) => cell.isToday)).toBe(false)
  })
})

describe('localized labels', () => {
  it('formats the month title in the active language', () => {
    const january = new Date(2026, 0, 15, 12, 0, 0)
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
