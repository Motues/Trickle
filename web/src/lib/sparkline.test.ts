import { describe, expect, it } from 'vitest'
import type { KpiSeriesPoint } from '../api/types'
import { kpiSparklineSeries, sparklineGeometry } from './sparkline'

function bucket(overrides: Partial<KpiSeriesPoint> = {}): KpiSeriesPoint {
  return {
    t: 1000,
    pageviews: 10,
    visitors: 4,
    visits: 5,
    bounces: 2,
    totaltime: 100,
    ...overrides,
  }
}

describe('kpiSparklineSeries', () => {
  it('extracts the five KPI series in bucket order', () => {
    const series = kpiSparklineSeries([
      bucket({ t: 3000, pageviews: 30, visitors: 8, visits: 10, bounces: 5, totaltime: 400 }),
      bucket({ t: 1000, pageviews: 10, visitors: 4, visits: 5, bounces: 2, totaltime: 100 }),
      bucket({ t: 2000, pageviews: 20, visitors: 6, visits: 4, bounces: 1, totaltime: 80 }),
    ])

    expect(series.pageviews).toEqual([10, 20, 30])
    expect(series.visitors).toEqual([4, 6, 8])
    expect(series.visits).toEqual([5, 4, 10])
    expect(series.bounceRate).toEqual([2 / 5, 1 / 4, 5 / 10])
    expect(series.avgDuration).toEqual([100 / 5, 80 / 4, 400 / 10])
  })

  it('uses zero rates for buckets without visits', () => {
    const series = kpiSparklineSeries([
      bucket({ t: 1000, visits: 0, bounces: 3, totaltime: 50 }),
      bucket({ t: 2000, visits: 2, bounces: 1, totaltime: 30 }),
    ])

    expect(series.bounceRate).toEqual([0, 0.5])
    expect(series.avgDuration).toEqual([0, 15])
  })

  it('returns empty series for missing or empty payloads', () => {
    expect(kpiSparklineSeries(undefined)).toEqual({
      pageviews: [],
      visitors: [],
      visits: [],
      bounceRate: [],
      avgDuration: [],
    })
    expect(kpiSparklineSeries([]).pageviews).toEqual([])
    expect(kpiSparklineSeries(null).visits).toEqual([])
  })

  it('sanitizes non-finite values to zero', () => {
    const series = kpiSparklineSeries([
      bucket({
        pageviews: Number.NaN,
        visitors: Number.POSITIVE_INFINITY,
        visits: 2,
        bounces: 1,
        totaltime: 20,
      }),
    ])
    expect(series.pageviews).toEqual([0])
    expect(series.visitors).toEqual([0])
    expect(series.bounceRate).toEqual([0.5])
    expect(series.avgDuration).toEqual([10])
  })
})

describe('sparklineGeometry', () => {
  it('returns null when there are fewer than two samples or no activity', () => {
    expect(sparklineGeometry([])).toBeNull()
    expect(sparklineGeometry([5])).toBeNull()
    expect(sparklineGeometry(undefined)).toBeNull()
    expect(sparklineGeometry([0, 0, 0])).toBeNull()
  })

  it('maps values into the padded viewBox', () => {
    const geometry = sparklineGeometry([0, 10])
    expect(geometry).toEqual({
      line: 'M2 28 L98 2',
      area: 'M2 28 L98 2 L98 28 L2 28 Z',
      min: 0,
      max: 10,
    })
  })

  it('draws a flat line for a constant positive series', () => {
    const geometry = sparklineGeometry([5, 5, 5])
    expect(geometry?.line).toBe('M2 15 L50 15 L98 15')
    expect(geometry?.area).toBe('M2 15 L50 15 L98 15 L98 28 L2 28 Z')
    expect(geometry?.min).toBe(5)
    expect(geometry?.max).toBe(5)
  })

  it('scales to the series minimum instead of forcing zero', () => {
    const geometry = sparklineGeometry([100, 110], { width: 40, height: 20, padding: 2 })
    expect(geometry?.line).toBe('M2 18 L38 2')
  })

  it('clamps negative and non-finite samples to zero', () => {
    const geometry = sparklineGeometry([-5, Number.NaN, 10])
    expect(geometry?.min).toBe(0)
    expect(geometry?.max).toBe(10)
    expect(geometry?.line.startsWith('M2 28')).toBe(true)
    expect(geometry?.line.endsWith('L98 2')).toBe(true)
  })
})
