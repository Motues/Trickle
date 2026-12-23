import { describe, expect, it } from 'vitest'
import { startOfZonedDay, startOfZonedMonth, zonedParts, zonedTimeToUtc } from './timezone'

const HOUR = 60 * 60 * 1000

describe('zonedParts', () => {
  it('reads the wall clock in the requested IANA timezone', () => {
    const instant = Date.UTC(2026, 11, 11, 4, 30, 45)

    expect(zonedParts(instant, 'UTC')).toEqual({
      year: 2026,
      month: 12,
      day: 11,
      hour: 4,
      minute: 30,
      second: 45,
    })
    expect(zonedParts(instant, 'Asia/Shanghai')).toEqual({
      year: 2026,
      month: 12,
      day: 11,
      hour: 12,
      minute: 30,
      second: 45,
    })
    expect(zonedParts(instant, 'America/New_York')).toEqual({
      year: 2026,
      month: 12,
      day: 10,
      hour: 23,
      minute: 30,
      second: 45,
    })
  })
})

describe('zonedTimeToUtc', () => {
  it('converts a wall time in the site timezone to UTC milliseconds', () => {
    const wall = { year: 2026, month: 12, day: 13, hour: 9, minute: 5 }

    expect(zonedTimeToUtc(wall, 'UTC')).toBe(Date.UTC(2026, 11, 13, 9, 5))
    expect(zonedTimeToUtc(wall, 'Asia/Shanghai')).toBe(Date.UTC(2026, 11, 13, 1, 5))
    expect(zonedTimeToUtc(wall, 'America/New_York')).toBe(Date.UTC(2026, 11, 13, 14, 5))
  })

  it('chooses the earlier instant for ambiguous fall-back times', () => {
    // New York falls back from 02:00 EDT to 01:00 EST on 2026-11-01, so
    // 01:30 happens twice; the first occurrence is 05:30 UTC.
    expect(
      zonedTimeToUtc({ year: 2026, month: 11, day: 1, hour: 1, minute: 30 }, 'America/New_York'),
    ).toBe(Date.UTC(2026, 10, 1, 5, 30))
  })

  it('shifts nonexistent spring-forward times forward by the gap', () => {
    // New York jumps from 02:00 EST to 03:00 EDT on 2026-03-08.
    expect(
      zonedTimeToUtc({ year: 2026, month: 3, day: 8, hour: 2, minute: 30 }, 'America/New_York'),
    ).toBe(Date.UTC(2026, 2, 8, 7, 30))
  })
})

describe('zoned day and month boundaries', () => {
  it('uses the site calendar day rather than the UTC day', () => {
    // 2026-12-11 16:30 UTC is Dec 12 00:30 in Shanghai but Dec 11 11:30 in
    // New York.
    const instant = Date.UTC(2026, 11, 11, 16, 30)

    expect(startOfZonedDay(instant, 'Asia/Shanghai')).toBe(Date.UTC(2026, 11, 11, 16, 0))
    expect(startOfZonedDay(instant, 'America/New_York')).toBe(Date.UTC(2026, 11, 11, 5, 0))
  })

  it('handles 23-hour and 25-hour DST days', () => {
    // Spring forward: 2026-03-08 is 23 hours long in New York.
    const springStart = startOfZonedDay(Date.UTC(2026, 2, 8, 12, 0), 'America/New_York')
    const springNext = startOfZonedDay(Date.UTC(2026, 2, 9, 12, 0), 'America/New_York')
    expect(springStart).toBe(Date.UTC(2026, 2, 8, 5, 0))
    expect(springNext).toBe(Date.UTC(2026, 2, 9, 4, 0))
    expect(springNext - springStart).toBe(23 * HOUR)

    // Fall back: 2026-11-01 is 25 hours long in New York.
    const fallStart = startOfZonedDay(Date.UTC(2026, 10, 1, 12, 0), 'America/New_York')
    const fallNext = startOfZonedDay(Date.UTC(2026, 10, 2, 12, 0), 'America/New_York')
    expect(fallStart).toBe(Date.UTC(2026, 10, 1, 4, 0))
    expect(fallNext).toBe(Date.UTC(2026, 10, 2, 5, 0))
    expect(fallNext - fallStart).toBe(25 * HOUR)
  })

  it('starts a day at its first existing instant when local midnight is skipped', () => {
    // Chile jumps from 2024-09-08 00:00 to 01:00 local, so the day starts at
    // 04:00 UTC instead of a nonexistent 03:00 UTC midnight.
    expect(startOfZonedDay(Date.UTC(2024, 8, 8, 12, 0), 'America/Santiago')).toBe(
      Date.UTC(2024, 8, 8, 4, 0),
    )
  })

  it('picks the site-local month start across a year boundary', () => {
    const instant = Date.UTC(2026, 11, 31, 16, 30)

    expect(startOfZonedMonth(instant, 'Asia/Shanghai')).toBe(Date.UTC(2026, 11, 31, 16, 0))
    expect(startOfZonedMonth(instant, 'America/New_York')).toBe(Date.UTC(2026, 11, 1, 5, 0))
  })

  it('uses the DST offset in effect at the month start', () => {
    expect(startOfZonedMonth(Date.UTC(2026, 2, 15, 12, 0), 'America/New_York')).toBe(
      Date.UTC(2026, 2, 1, 5, 0),
    )
    expect(startOfZonedMonth(Date.UTC(2026, 10, 15, 12, 0), 'America/New_York')).toBe(
      Date.UTC(2026, 10, 1, 4, 0),
    )
  })
})
