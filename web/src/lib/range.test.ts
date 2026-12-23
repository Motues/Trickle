import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { locale } from '../i18n'
import {
  currentRange,
  customRange,
  rangePreset,
  rangePresets,
  refreshRange,
  setCustomRange,
  setRangePreset,
} from './range'

const HOUR = 60 * 60 * 1000
const DAY = 24 * HOUR
const MAX_RANGE = 5 * 365 * DAY

// Constructed in local time on purpose: the range helpers use the browser's
// local calendar. Assertions compare against locally constructed dates, so the
// suite passes in whatever timezone the runner happens to use.
const NOW = new Date(2026, 5, 15, 12, 30, 0).getTime()

function localStartOfDay(milliseconds: number): number {
  const date = new Date(milliseconds)
  date.setHours(0, 0, 0, 0)
  return date.getTime()
}

function localStartOfMonth(milliseconds: number): number {
  const date = new Date(milliseconds)
  date.setDate(1)
  date.setHours(0, 0, 0, 0)
  return date.getTime()
}

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(NOW)
  locale.value = 'en'
  setRangePreset('24h')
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

  it('uses local midnight for today', () => {
    setRangePreset('today')
    refreshRange()

    expect(currentRange.value).toEqual({
      startAt: localStartOfDay(NOW),
      endAt: NOW,
      preset: 'today',
    })
  })

  it('uses the first of the local month for this month', () => {
    setRangePreset('month')
    refreshRange()

    expect(currentRange.value).toEqual({
      startAt: localStartOfMonth(NOW),
      endAt: NOW,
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
