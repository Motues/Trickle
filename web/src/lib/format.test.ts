import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { locale } from '../i18n'
import { timeFormat } from './timeFormat'
import {
  computeDelta,
  formatBucketLabel,
  formatBytes,
  formatCompact,
  formatDate,
  formatDateTime,
  formatDateTimeMinute,
  formatDateTimeShort,
  formatDuration,
  formatEventTime,
  formatNumber,
  formatRangeLabel,
  formatRatio,
  formatTime,
} from './format'

beforeEach(() => {
  locale.value = 'en'
  timeFormat.value = '24h'
})

afterEach(() => {
  locale.value = 'en'
  timeFormat.value = '24h'
})

describe('formatNumber', () => {
  it('formats finite numbers and replaces missing values with an em dash', () => {
    expect(formatNumber(0)).toBe('0')
    expect(formatNumber(1234.5)).toBe('1,234.5')
    expect(formatNumber(1234567.89)).toBe('1,234,567.89')
    expect(formatNumber(-1234.5)).toBe('-1,234.5')
    expect(formatNumber(null)).toBe('—')
    expect(formatNumber(undefined)).toBe('—')
    expect(formatNumber(Number.NaN)).toBe('—')
    expect(formatNumber(Number.POSITIVE_INFINITY)).toBe('—')
  })

  it('uses the active locale for grouping', () => {
    locale.value = 'zh-CN'
    expect(formatNumber(1234567.89)).toBe('1,234,567.89')
  })
})

describe('formatCompact', () => {
  it('uses the active locale compact notation', () => {
    expect(formatCompact(12000)).toBe('12K')
    expect(formatCompact(999)).toBe('999')
    expect(formatCompact(Number.NaN)).toBe('0')
    expect(formatCompact(Number.POSITIVE_INFINITY)).toBe('0')

    locale.value = 'zh-CN'
    expect(formatCompact(12000)).toBe('1.2万')
  })
})

describe('formatBytes', () => {
  it('scales binary units with one decimal below ten', () => {
    expect(formatBytes(1)).toBe('1 B')
    expect(formatBytes(1023)).toBe('1023 B')
    expect(formatBytes(1024)).toBe('1.0 KB')
    expect(formatBytes(1536)).toBe('1.5 KB')
    expect(formatBytes(10 * 1024)).toBe('10 KB')
    expect(formatBytes(59 * 1024 * 1024)).toBe('59 MB')
    expect(formatBytes(1.2 * 1024 ** 3)).toBe('1.2 GB')
    expect(formatBytes(1024 ** 4)).toBe('1.0 TB')
    expect(formatBytes(1024 ** 5)).toBe('1024 TB')
  })

  it('returns an em dash for missing or non-positive sizes', () => {
    expect(formatBytes(null)).toBe('—')
    expect(formatBytes(undefined)).toBe('—')
    expect(formatBytes(0)).toBe('—')
    expect(formatBytes(-1024)).toBe('—')
    expect(formatBytes(Number.NaN)).toBe('—')
  })
})

describe('formatDuration', () => {
  it('formats seconds, minutes, and hours', () => {
    expect(formatDuration(0)).toBe('0s')
    expect(formatDuration(45)).toBe('45s')
    expect(formatDuration(59.6)).toBe('1m')
    expect(formatDuration(60)).toBe('1m')
    expect(formatDuration(83)).toBe('1m 23s')
    expect(formatDuration(120)).toBe('2m')
    expect(formatDuration(3599)).toBe('59m 59s')
    expect(formatDuration(3600)).toBe('1h')
    expect(formatDuration(3660)).toBe('1h 1m')
    expect(formatDuration(7200)).toBe('2h')
    expect(formatDuration(-5)).toBe('0s')
  })

  it('returns an em dash for missing or invalid durations', () => {
    expect(formatDuration(null)).toBe('—')
    expect(formatDuration(undefined)).toBe('—')
    expect(formatDuration(Number.NaN)).toBe('—')
    expect(formatDuration(Number.POSITIVE_INFINITY)).toBe('—')
  })
})

describe('formatRatio', () => {
  it('renders a ratio as a one-decimal percentage', () => {
    expect(formatRatio(0)).toBe('0.0%')
    expect(formatRatio(0.1234)).toBe('12.3%')
    expect(formatRatio(1)).toBe('100.0%')
    expect(formatRatio(-0.05)).toBe('-5.0%')
    expect(formatRatio(null)).toBe('—')
    expect(formatRatio(undefined)).toBe('—')
    expect(formatRatio(Number.NaN)).toBe('—')
  })
})

describe('computeDelta', () => {
  it('reports positive, negative, and flat changes', () => {
    const up = computeDelta(110, 100)
    expect(up).not.toBeNull()
    expect(up?.text).toBe('+10.0%')
    expect(up?.direction).toBe(1)
    expect(up?.percent).toBeCloseTo(10, 10)

    const down = computeDelta(90, 100)
    expect(down?.text).toBe('-10.0%')
    expect(down?.direction).toBe(-1)
    expect(down?.percent).toBeCloseTo(10, 10)

    const flat = computeDelta(100, 100)
    expect(flat).toEqual({ text: '0.0%', direction: 0, percent: 0 })
  })

  it('treats changes within 0.05% as flat', () => {
    expect(computeDelta(100.04, 100)?.direction).toBe(0)
    expect(computeDelta(100.04, 100)?.text).toBe('0.0%')
    expect(computeDelta(99.96, 100)?.direction).toBe(0)
    expect(computeDelta(99.96, 100)?.text).toBe('0.0%')

    expect(computeDelta(100.07, 100)?.direction).toBe(1)
    expect(computeDelta(99.93, 100)?.direction).toBe(-1)
  })

  it('returns null without a usable baseline', () => {
    expect(computeDelta(110, null)).toBeNull()
    expect(computeDelta(110, undefined)).toBeNull()
    expect(computeDelta(110, 0)).toBeNull()
    expect(computeDelta(110, -10)).toBeNull()
    expect(computeDelta(110, Number.NaN)).toBeNull()
    expect(computeDelta(Number.NaN, 100)).toBeNull()
  })
})

// Display timestamps use the site's IANA timezone passed by the caller, so
// these assertions are independent of the machine running the tests.
describe('timezone-aware date formatting', () => {
  const winter = Date.UTC(2026, 11, 11, 4, 30, 45)
  const summer = Date.UTC(2026, 6, 11, 4, 30, 45)

  it('formats a timestamp in the requested timezone', () => {
    expect(formatDateTime(winter, 'UTC')).toBe('2026-12-11 04:30:45')
    expect(formatDateTime(winter, 'Asia/Shanghai')).toBe('2026-12-11 12:30:45')
    expect(formatDateTime(winter, 'Asia/Kolkata')).toBe('2026-12-11 10:00:45')
    expect(formatDateTime(winter, 'America/New_York')).toBe('2026-12-10 23:30:45')
    expect(formatDateTime(summer, 'America/New_York')).toBe('2026-07-11 00:30:45')
  })

  it('handles daylight-saving transitions in the site timezone', () => {
    // 2026-03-08: New York springs forward from 02:00 EST to 03:00 EDT.
    expect(formatDateTime(Date.UTC(2026, 2, 8, 6, 30), 'America/New_York')).toBe(
      '2026-03-08 01:30:00',
    )
    expect(formatDateTime(Date.UTC(2026, 2, 8, 7, 30), 'America/New_York')).toBe(
      '2026-03-08 03:30:00',
    )

    // 2026-11-01: New York falls back from 02:00 EDT to 01:00 EST, so 01:30
    // occurs twice; both instants read 01:30 in the local clock.
    expect(formatDateTime(Date.UTC(2026, 10, 1, 5, 30), 'America/New_York')).toBe(
      '2026-11-01 01:30:00',
    )
    expect(formatDateTime(Date.UTC(2026, 10, 1, 6, 30), 'America/New_York')).toBe(
      '2026-11-01 01:30:00',
    )
    expect(formatDateTime(Date.UTC(2026, 10, 1, 7, 30), 'America/New_York')).toBe(
      '2026-11-01 02:30:00',
    )
  })

  it('formats short, date, time, and minute variants', () => {
    expect(formatDateTimeShort(winter, 'Asia/Shanghai')).toBe('12-11 12:30:45')
    expect(formatDate(winter, 'America/New_York')).toBe('2026-12-10')
    expect(formatTime(winter, 'Asia/Kolkata')).toBe('10:00:45')
    expect(formatDateTimeMinute(winter, 'Asia/Shanghai')).toBe('12-11 12:30')
  })

  it('formats event timestamps from unix seconds', () => {
    expect(formatEventTime(winter / 1000, 'Asia/Shanghai')).toBe('12-11 12:30:45')
    expect(formatEventTime(summer / 1000, 'America/New_York')).toBe('07-11 00:30:45')
  })

  it('formats the shared picker/export range label in the site timezone', () => {
    // 2026-12-12 16:05 UTC is Dec 13 00:05 in Shanghai and Dec 12 11:05 in
    // New York; the same helper feeds the range picker and export label.
    const startAt = Date.UTC(2026, 11, 12, 16, 5)
    const endAt = Date.UTC(2026, 11, 13, 15, 30)

    expect(formatRangeLabel(startAt, endAt, 'Asia/Shanghai')).toBe('12-13 00:05 – 12-13 23:30')
    expect(formatRangeLabel(startAt, endAt, 'America/New_York')).toBe('12-12 11:05 – 12-13 10:30')
    expect(formatRangeLabel(startAt, endAt, 'Asia/Shanghai')).toBe(
      `${formatDateTimeMinute(startAt, 'Asia/Shanghai')} – ${formatDateTimeMinute(
        endAt,
        'Asia/Shanghai',
      )}`,
    )
    expect(formatRangeLabel(Number.NaN, endAt, 'UTC')).toBe('— – 12-13 15:30')
  })

  it('returns an em dash for non-finite milliseconds', () => {
    expect(formatDateTime(Number.NaN, 'UTC')).toBe('—')
    expect(formatDateTimeShort(Number.NaN, 'UTC')).toBe('—')
    expect(formatDate(Number.POSITIVE_INFINITY, 'UTC')).toBe('—')
    expect(formatTime(Number.NaN, 'UTC')).toBe('—')
    expect(formatDateTimeMinute(Number.NaN, 'UTC')).toBe('—')
    expect(formatEventTime(Number.NaN, 'UTC')).toBe('—')
  })
})

describe('formatBucketLabel', () => {
  const winter = Date.UTC(2026, 11, 11, 4, 30, 45)

  it('formats each granularity with and without the long form', () => {
    const zone = 'Asia/Shanghai'
    expect(formatBucketLabel(winter, 'minute', zone)).toBe('12:30')
    expect(formatBucketLabel(winter, 'hour', zone)).toBe('12:30')
    expect(formatBucketLabel(winter, 'hour', zone, true)).toBe('12-11 12:30')
    expect(formatBucketLabel(winter, 'day', zone)).toBe('12-11')
    expect(formatBucketLabel(winter, 'day', zone, true)).toBe('2026-12-11')
    expect(formatBucketLabel(winter, 'week', zone)).toBe('12-11')
    expect(formatBucketLabel(winter, 'week', zone, true)).toBe('2026-12-11')
    expect(formatBucketLabel(winter, 'month', zone)).toBe('Dec')
    expect(formatBucketLabel(winter, 'month', zone, true)).toBe('Dec 2026')
  })

  it('uses the site timezone for day and month boundaries', () => {
    // 2026-12-31 16:30 UTC is still Dec 31 in New York but already Jan 1 2027
    // in Shanghai.
    const instant = Date.UTC(2026, 11, 31, 16, 30)

    expect(formatBucketLabel(instant, 'day', 'America/New_York', true)).toBe('2026-12-31')
    expect(formatBucketLabel(instant, 'month', 'America/New_York')).toBe('Dec')
    expect(formatBucketLabel(instant, 'month', 'America/New_York', true)).toBe('Dec 2026')

    expect(formatBucketLabel(instant, 'hour', 'Asia/Shanghai', true)).toBe('01-01 00:30')
    expect(formatBucketLabel(instant, 'day', 'Asia/Shanghai')).toBe('01-01')
    expect(formatBucketLabel(instant, 'day', 'Asia/Shanghai', true)).toBe('2027-01-01')
    expect(formatBucketLabel(instant, 'week', 'Asia/Shanghai', true)).toBe('2027-01-01')
    expect(formatBucketLabel(instant, 'month', 'Asia/Shanghai')).toBe('Jan')
    expect(formatBucketLabel(instant, 'month', 'Asia/Shanghai', true)).toBe('Jan 2027')
  })

  it('formats month labels in the active language', () => {
    locale.value = 'zh-CN'
    expect(formatBucketLabel(winter, 'month', 'Asia/Shanghai')).toBe('12月')
    expect(formatBucketLabel(winter, 'month', 'Asia/Shanghai', true)).toBe('2026年12月')
    expect(formatBucketLabel(Date.UTC(2026, 11, 31, 16, 30), 'month', 'Asia/Shanghai')).toBe('1月')
  })
})

describe('12-hour clock preference', () => {
  const winter = Date.UTC(2026, 11, 11, 4, 30, 45)
  const summer = Date.UTC(2026, 6, 11, 4, 30, 45)

  it('keeps the default 24-hour output until the preference changes', () => {
    expect(timeFormat.value).toBe('24h')
    expect(formatDateTime(winter, 'Asia/Shanghai')).toBe('2026-12-11 12:30:45')
  })

  it('formats every time helper with a localized English AM/PM suffix', () => {
    timeFormat.value = '12h'

    expect(formatDateTime(winter, 'UTC')).toBe('2026-12-11 4:30:45 AM')
    expect(formatDateTime(winter, 'Asia/Shanghai')).toBe('2026-12-11 12:30:45 PM')
    expect(formatDateTime(winter, 'America/New_York')).toBe('2026-12-10 11:30:45 PM')
    expect(formatDateTime(summer, 'America/New_York')).toBe('2026-07-11 12:30:45 AM')
    expect(formatDateTimeShort(winter, 'Asia/Shanghai')).toBe('12-11 12:30:45 PM')
    expect(formatTime(winter, 'Asia/Kolkata')).toBe('10:00:45 AM')
    expect(formatDateTimeMinute(winter, 'Asia/Shanghai')).toBe('12-11 12:30 PM')
    expect(formatEventTime(winter / 1000, 'Asia/Shanghai')).toBe('12-11 12:30:45 PM')

    const startAt = Date.UTC(2026, 11, 12, 16, 5)
    const endAt = Date.UTC(2026, 11, 13, 15, 30)
    expect(formatRangeLabel(startAt, endAt, 'Asia/Shanghai')).toBe(
      '12-13 12:05 AM – 12-13 11:30 PM',
    )

    expect(formatBucketLabel(winter, 'minute', 'Asia/Shanghai')).toBe('12:30 PM')
    expect(formatBucketLabel(winter, 'hour', 'Asia/Shanghai')).toBe('12:30 PM')
    expect(formatBucketLabel(winter, 'hour', 'Asia/Shanghai', true)).toBe('12-11 12:30 PM')
    // Calendar labels do not depend on the clock preference.
    expect(formatBucketLabel(winter, 'day', 'Asia/Shanghai')).toBe('12-11')
    expect(formatBucketLabel(winter, 'day', 'Asia/Shanghai', true)).toBe('2026-12-11')
    expect(formatBucketLabel(winter, 'month', 'Asia/Shanghai')).toBe('Dec')
  })

  it('uses 上午/下午 in Chinese and keeps calendar labels unchanged', () => {
    locale.value = 'zh-CN'
    timeFormat.value = '12h'

    expect(formatDateTime(winter, 'Asia/Shanghai')).toBe('2026-12-11 下午 12:30:45')
    expect(formatDateTime(winter, 'UTC')).toBe('2026-12-11 上午 4:30:45')
    expect(formatTime(winter, 'Asia/Kolkata')).toBe('上午 10:00:45')
    expect(formatDateTimeMinute(winter, 'America/New_York')).toBe('12-10 下午 11:30')
    expect(formatBucketLabel(winter, 'hour', 'Asia/Shanghai')).toBe('下午 12:30')
    expect(formatBucketLabel(winter, 'hour', 'Asia/Shanghai', true)).toBe('12-11 下午 12:30')
    expect(formatBucketLabel(winter, 'day', 'Asia/Shanghai', true)).toBe('2026-12-11')
    expect(formatBucketLabel(winter, 'month', 'Asia/Shanghai')).toBe('12月')
  })

  it('handles midnight, noon, and daylight-saving transitions in 12-hour mode', () => {
    timeFormat.value = '12h'

    expect(formatDateTime(Date.UTC(2026, 11, 11, 0, 5), 'UTC')).toBe('2026-12-11 12:05:00 AM')
    expect(formatDateTime(Date.UTC(2026, 11, 11, 12, 5), 'UTC')).toBe('2026-12-11 12:05:00 PM')
    expect(formatDateTime(Date.UTC(2026, 11, 11, 23, 5), 'UTC')).toBe('2026-12-11 11:05:00 PM')

    // 2026-03-08 New York springs forward from 02:00 EST to 03:00 EDT.
    expect(formatDateTime(Date.UTC(2026, 2, 8, 6, 30), 'America/New_York')).toBe(
      '2026-03-08 1:30:00 AM',
    )
    expect(formatDateTime(Date.UTC(2026, 2, 8, 7, 30), 'America/New_York')).toBe(
      '2026-03-08 3:30:00 AM',
    )
    // 2026-11-01 fall-back: both 01:30 instants read 1:30 AM.
    expect(formatDateTime(Date.UTC(2026, 10, 1, 5, 30), 'America/New_York')).toBe(
      '2026-11-01 1:30:00 AM',
    )
    expect(formatDateTime(Date.UTC(2026, 10, 1, 6, 30), 'America/New_York')).toBe(
      '2026-11-01 1:30:00 AM',
    )
    expect(formatDateTime(Date.UTC(2026, 10, 1, 7, 30), 'America/New_York')).toBe(
      '2026-11-01 2:30:00 AM',
    )
  })

  it('returns to 24-hour output when the preference switches back', () => {
    timeFormat.value = '12h'
    expect(formatDateTime(winter, 'Asia/Shanghai')).toBe('2026-12-11 12:30:45 PM')
    timeFormat.value = '24h'
    expect(formatDateTime(winter, 'Asia/Shanghai')).toBe('2026-12-11 12:30:45')
  })
})
