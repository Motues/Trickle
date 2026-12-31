import { describe, expect, it } from 'vitest'
import type { SeriesPoint } from '../api/types'
import { bucketZoom, isZoomableGranularity } from './chart'

function point(t: number, pageviews = 1, sessions = 1): SeriesPoint {
  return { t, pageviews, sessions }
}

describe('isZoomableGranularity', () => {
  it('allows zooming only for day, week, and month buckets', () => {
    expect(isZoomableGranularity('day')).toBe(true)
    expect(isZoomableGranularity('week')).toBe(true)
    expect(isZoomableGranularity('month')).toBe(true)
  })

  it('disables zooming for hour and minute buckets', () => {
    expect(isZoomableGranularity('hour')).toBe(false)
    expect(isZoomableGranularity('minute')).toBe(false)
  })
})

describe('bucketZoom', () => {
  const points = [point(1000, 5, 2), point(2000, 6, 3), point(3000, 7, 4)]

  it('spans a bucket from its timestamp to the next bucket', () => {
    const zoom = bucketZoom(points, 0, 4500)
    expect(zoom).toEqual({ index: 0, point: points[0], startAt: 1000, endAt: 2000 })

    const middle = bucketZoom(points, 1, 4500)
    expect(middle?.startAt).toBe(2000)
    expect(middle?.endAt).toBe(3000)
  })

  it('ends the last bucket at the current range end', () => {
    const last = bucketZoom(points, 2, 4500)
    expect(last).toEqual({ index: 2, point: points[2], startAt: 3000, endAt: 4500 })
  })

  it('handles a single-bucket series', () => {
    expect(bucketZoom([point(1000)], 0, 5000)).toMatchObject({ startAt: 1000, endAt: 5000 })
  })

  it('rejects invalid indices and empty ranges', () => {
    expect(bucketZoom(points, -1, 4500)).toBeNull()
    expect(bucketZoom(points, 3, 4500)).toBeNull()
    expect(bucketZoom(points, 1.5, 4500)).toBeNull()
    expect(bucketZoom([], 0, 4500)).toBeNull()
    expect(bucketZoom(points, 2, 3000)).toBeNull()
    expect(bucketZoom(points, 2, 2999)).toBeNull()
    expect(bucketZoom(points, 2, Number.NaN)).toBeNull()
  })

  it('rejects malformed timestamps', () => {
    expect(bucketZoom([point(Number.NaN), point(2000)], 0, 3000)).toBeNull()
    expect(bucketZoom([point(1000), point(Number.NaN)], 0, 3000)).toBeNull()
    expect(bucketZoom([point(1000), point(500)], 0, 3000)).toBeNull()
  })

  it('does not mutate the input series', () => {
    const before = points.map((item) => ({ ...item }))
    bucketZoom(points, 0, 4500)
    expect(points).toEqual(before)
  })
})
