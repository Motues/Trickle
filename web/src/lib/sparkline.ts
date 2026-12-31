import type { KpiSeriesPoint } from '../api/types'

/** The five KPI trend series extracted from `OverviewResponse.kpiSeries`. */
export interface KpiSparklineSeries {
  pageviews: number[]
  visitors: number[]
  visits: number[]
  bounceRate: number[]
  avgDuration: number[]
}

function finite(value: unknown): number {
  return typeof value === 'number' && Number.isFinite(value) ? value : 0
}

/**
 * Maps the overview's per-bucket KPI payload to the five sparkline series.
 * Bounce rate and average visit time use the same definitions as the KPI
 * cards: zero when a bucket has no visits. Missing or malformed buckets yield
 * empty series so the cards simply omit the sparkline.
 */
export function kpiSparklineSeries(
  points: readonly KpiSeriesPoint[] | null | undefined,
): KpiSparklineSeries {
  const series: KpiSparklineSeries = {
    pageviews: [],
    visitors: [],
    visits: [],
    bounceRate: [],
    avgDuration: [],
  }
  if (!Array.isArray(points) || points.length === 0) return series
  const ordered = [...points].sort((a, b) => finite(a.t) - finite(b.t))
  for (const point of ordered) {
    const visits = finite(point.visits)
    series.pageviews.push(finite(point.pageviews))
    series.visitors.push(finite(point.visitors))
    series.visits.push(visits)
    series.bounceRate.push(visits > 0 ? finite(point.bounces) / visits : 0)
    series.avgDuration.push(visits > 0 ? finite(point.totaltime) / visits : 0)
  }
  return series
}

export interface SparklineGeometry {
  /** SVG path for the trend line. */
  line: string
  /** SVG path for the filled area under the line. */
  area: string
  min: number
  max: number
}

export interface SparklineOptions {
  width?: number
  height?: number
  padding?: number
}

function round(value: number): string {
  return (Math.round(value * 100) / 100).toString()
}

/**
 * Builds the line/area paths for a tiny sparkline. Returns null when there is
 * nothing meaningful to draw: fewer than two samples or an all-zero series.
 * Non-finite and negative values are clamped to zero.
 */
export function sparklineGeometry(
  values: readonly number[] | null | undefined,
  options: SparklineOptions = {},
): SparklineGeometry | null {
  const width = options.width ?? 100
  const height = options.height ?? 30
  const padding = Math.min(options.padding ?? 2, Math.min(width, height) / 2)
  const clean = (values ?? []).map((value) => (Number.isFinite(value) ? Math.max(0, value) : 0))
  if (clean.length < 2) return null
  const min = Math.min(...clean)
  const max = Math.max(...clean)
  if (max === 0) return null

  const innerWidth = Math.max(1, width - padding * 2)
  const innerHeight = Math.max(1, height - padding * 2)
  const bottom = height - padding
  const x = (index: number): number => padding + (index * innerWidth) / (clean.length - 1)
  const y = (value: number): number =>
    max === min ? height / 2 : padding + (1 - (value - min) / (max - min)) * innerHeight

  const coords = clean.map((value, index) => ({ x: x(index), y: y(value) }))
  const line = coords
    .map((point, index) => `${index === 0 ? 'M' : 'L'}${round(point.x)} ${round(point.y)}`)
    .join(' ')
  const first = coords[0]
  const last = coords[coords.length - 1]
  const area = `${line} L${round(last.x)} ${round(bottom)} L${round(first.x)} ${round(bottom)} Z`
  return { line, area, min, max }
}
