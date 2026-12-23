import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { locale } from '../i18n'
import { calendarDate, combineDayAndMinutes } from './date-picker'
import { formatBucketLabel, formatDateTime } from './format'
import {
  currentRange,
  customRange,
  rangePreset,
  rangePresets,
  rangeTimezone,
  refreshRange,
  setCustomRange,
  setRangePreset,
  setRangeTimezone,
} from './range'

const HOUR = 60 * 60 * 1000
const DAY = 24 * HOUR
const MAX_RANGE = 5 * 365 * DAY

// Fixed UTC instants: assertions always use explicit IANA zones and UTC
// timestamps, so the suite is independent of the runner's local timezone.
const NOW = Date.UTC(2026, 5, 15, 12, 30, 0)

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(NOW)
  locale.value = 'en'
  setRangePreset('24h')
  setRangeTimezone('UTC')
  refreshRange()
})

afterEach(() => {
  vi.useRealTimers()
  locale.value = 'en'
})

describe('relative range presets', () => {
  it.each([
    ['24h', NOW - DAY],
    ['7d', NOW - 7 * DAY],
    ['30d', NOW - 30 * DAY],
  ] as const)('anchors %s on the current time', (preset, expectedStart) => {
    setRangePreset(preset)
    refreshRange()

    expect(currentRange.value).toEqual({
      startAt: expectedStart,
      endAt: NOW,
      preset,
    })
  })

  it.each([
    ['UTC', Date.UTC(2026, 5, 15, 0, 0)],
    ['Asia/Shanghai', Date.UTC(2026, 5, 14, 16, 0)],
    ['America/New_York', Date.UTC(2026, 5, 15, 4, 0)],
  ] as const)('uses %s midnight for today', (timeZone, startAt) => {
    setRangeTimezone(timeZone)
    setRangePreset('today')
    refreshRange()

    expect(currentRange.value).toEqual({
      startAt,
      endAt: NOW,
      preset: 'today',
    })
    // The request starts at local midnight and ends at "now", in the site zone.
    expect(formatDateTime(currentRange.value.startAt, timeZone)).toBe('2026-06-15 00:00:00')
    expect(formatDateTime(currentRange.value.endAt, timeZone)).not.toBe('2026-06-15 00:00:00')
  })

  it.each([
    ['UTC', Date.UTC(2026, 5, 1, 0, 0)],
    ['Asia/Shanghai', Date.UTC(2026, 4, 31, 16, 0)],
    ['America/New_York', Date.UTC(2026, 5, 1, 4, 0)],
  ] as const)('uses %s first of month for this month', (timeZone, startAt) => {
    setRangeTimezone(timeZone)
    setRangePreset('month')
    refreshRange()

    expect(currentRange.value).toEqual({
      startAt,
      endAt: NOW,
      preset: 'month',
    })
  })

  it('picks the site-local month at a year boundary', () => {
    const boundaryNow = Date.UTC(2026, 11, 31, 16, 30)
    vi.setSystemTime(boundaryNow)
    setRangeTimezone('Asia/Shanghai')
    setRangePreset('month')
    refreshRange()

    expect(currentRange.value).toEqual({
      startAt: Date.UTC(2026, 11, 31, 16, 0),
      endAt: boundaryNow,
      preset: 'month',
    })

    setRangeTimezone('America/New_York')
    refreshRange()
    expect(currentRange.value).toEqual({
      startAt: Date.UTC(2026, 11, 1, 5, 0),
      endAt: boundaryNow,
      preset: 'month',
    })
  })

  it('re-anchors relative presets on refreshRange()', () => {
    setRangePreset('7d')
    refreshRange()
    expect(currentRange.value.startAt).toBe(NOW - 7 * DAY)

    const later = NOW + 3 * HOUR
    vi.setSystemTime(later)
    refreshRange()

    expect(currentRange.value).toEqual({
      startAt: later - 7 * DAY,
      endAt: later,
      preset: '7d',
    })
  })
})

describe('site timezone changes', () => {
  it('tracks the active site timezone', () => {
    setRangeTimezone('Asia/Tokyo')
    expect(rangeTimezone.value).toBe('Asia/Tokyo')

    setRangeTimezone('')
    expect(rangeTimezone.value).toBe('UTC')
  })

  it('recomputes today when the site timezone changes', () => {
    setRangeTimezone('Asia/Shanghai')
    setRangePreset('today')
    refreshRange()
    expect(currentRange.value.startAt).toBe(Date.UTC(2026, 5, 14, 16, 0))

    setRangeTimezone('America/New_York')
    expect(currentRange.value).toEqual({
      startAt: Date.UTC(2026, 5, 15, 4, 0),
      endAt: NOW,
      preset: 'today',
    })
  })

  it('re-anchors relative presets when the timezone changes', () => {
    setRangePreset('7d')
    refreshRange()
    expect(currentRange.value.startAt).toBe(NOW - 7 * DAY)

    const later = NOW + 5 * HOUR
    vi.setSystemTime(later)
    setRangeTimezone('Asia/Shanghai')

    expect(currentRange.value).toEqual({
      startAt: later - 7 * DAY,
      endAt: later,
      preset: '7d',
    })
  })

  it('keeps custom range instants untouched when the timezone changes', () => {
    const startAt = NOW - 3 * DAY
    const endAt = NOW - DAY
    expect(setCustomRange(startAt, endAt)).toBeNull()

    setRangeTimezone('Asia/Shanghai')
    setRangeTimezone('America/New_York')

    expect(rangePreset.value).toBe('custom')
    expect(customRange.value).toEqual({ startAt, endAt })
    expect(currentRange.value).toEqual({ startAt, endAt, preset: 'custom' })
  })
})

describe('custom range', () => {
  it('applies a valid custom range and makes it active', () => {
    const startAt = NOW - 3 * DAY
    const endAt = NOW - DAY

    expect(setCustomRange(startAt, endAt)).toBeNull()
    expect(rangePreset.value).toBe('custom')
    expect(customRange.value).toEqual({ startAt, endAt })
    expect(currentRange.value).toEqual({ startAt, endAt, preset: 'custom' })
  })

  it('rejects invalid order or non-finite values without changing state', () => {
    const startAt = NOW - 2 * DAY
    const endAt = NOW - DAY
    expect(setCustomRange(startAt, endAt)).toBeNull()

    expect(setCustomRange(NOW, NOW)).toBe('order')
    expect(setCustomRange(NOW, NOW - DAY)).toBe('order')
    expect(setCustomRange(Number.NaN, endAt)).toBe('order')
    expect(setCustomRange(startAt, Number.POSITIVE_INFINITY)).toBe('order')

    expect(rangePreset.value).toBe('custom')
    expect(customRange.value).toEqual({ startAt, endAt })
  })

  it('accepts exactly five years but rejects anything longer', () => {
    expect(setCustomRange(NOW - MAX_RANGE, NOW)).toBeNull()
    expect(rangePreset.value).toBe('custom')

    expect(setCustomRange(NOW - MAX_RANGE - 1, NOW)).toBe('span')
  })

  it('is not moved by refreshRange() or later clocks', () => {
    const startAt = NOW - 2 * DAY
    const endAt = NOW - DAY
    expect(setCustomRange(startAt, endAt)).toBeNull()

    vi.setSystemTime(NOW + 5 * HOUR)
    refreshRange()

    expect(currentRange.value).toEqual({ startAt, endAt, preset: 'custom' })
    expect(customRange.value).toEqual({ startAt, endAt })
  })

  it('seeds the custom inputs from the current range when switching', () => {
    setRangePreset('30d')
    refreshRange()

    setRangePreset('custom')

    expect(customRange.value).toEqual({ startAt: NOW - 30 * DAY, endAt: NOW })
    expect(currentRange.value).toEqual({
      startAt: NOW - 30 * DAY,
      endAt: NOW,
      preset: 'custom',
    })
  })

  it('keeps custom DST-day boundaries aligned with chart day labels', () => {
    const zone = 'America/New_York'
    const day = calendarDate(2026, 10, 1)
    const startAt = combineDayAndMinutes(day, 0, zone)
    const endAt = combineDayAndMinutes(day, 23 * 60 + 59, zone)

    setRangeTimezone(zone)
    expect(setCustomRange(startAt, endAt)).toBeNull()

    expect(currentRange.value).toEqual({ startAt, endAt, preset: 'custom' })
    expect(formatBucketLabel(startAt, 'day', zone, true)).toBe('2026-11-01')
    expect(formatBucketLabel(endAt, 'day', zone, true)).toBe('2026-11-01')
  })
})

describe('range presets', () => {
  it('lists every preset in display order', () => {
    expect(rangePresets().map((preset) => preset.value)).toEqual([
      'today',
      '24h',
      '7d',
      '30d',
      'month',
      'custom',
    ])
  })

  it('follows the active language for labels', () => {
    locale.value = 'en'
    expect(rangePresets().map((preset) => preset.label)).toEqual([
      'Today',
      'Last 24 hours',
      'Last 7 days',
      'Last 30 days',
      'This month',
      'Custom',
    ])

    locale.value = 'zh-CN'
    expect(rangePresets().map((preset) => preset.label)).toEqual([
      '今日',
      '最近 24 小时',
      '最近 7 天',
      '最近 30 天',
      '本月',
      '自定义',
    ])
  })
})
