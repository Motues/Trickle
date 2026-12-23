import { describe, expect, it } from 'vitest'
import { fromDateTimeLocalValue, toDateTimeLocalValue } from './annotations'

describe('annotation datetime-local helpers', () => {
  it('round-trips site-local wall time to unix milliseconds', () => {
    const wall = '2026-01-15T08:30'
    const ms = fromDateTimeLocalValue(wall, 'Asia/Shanghai')
    expect(ms).toBe(Date.parse('2026-01-15T00:30:00Z'))
    expect(toDateTimeLocalValue(ms as number, 'Asia/Shanghai')).toBe(wall)
  })

  it('handles UTC and rejects malformed values', () => {
    const ms = fromDateTimeLocalValue('2026-01-15T12:00', 'UTC')
    expect(ms).toBe(Date.parse('2026-01-15T12:00:00Z'))
    expect(toDateTimeLocalValue(ms as number, 'UTC')).toBe('2026-01-15T12:00')
    expect(fromDateTimeLocalValue('', 'UTC')).toBeNull()
    expect(fromDateTimeLocalValue('not-a-date', 'UTC')).toBeNull()
    expect(fromDateTimeLocalValue('2026-13-01T12:00', 'UTC')).toBeNull()
  })
})
