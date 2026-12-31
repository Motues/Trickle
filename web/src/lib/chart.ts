import type { SeriesPoint } from '../api/types'
import type { Granularity } from './format'

/**
 * Zooming into a single bucket only makes sense for day/week/month charts;
 * hour and minute buckets are already the finest useful range.
 */
export function isZoomableGranularity(granularity: Granularity): boolean {
  return granularity === 'day' || granularity === 'week' || granularity === 'month'
}

/** Emitted when the user asks to zoom the date range into one bucket. */
export interface ChartZoomPayload {
  /** Zero-based bucket index within the current series. */
  index: number
  /** The bucket's data point. */
  point: SeriesPoint
  /** Inclusive start of the bucket (unix milliseconds). */
  startAt: number
  /** Exclusive end of the bucket (unix milliseconds). */
  endAt: number
}

/**
 * Resolves the date range covered by one bucket. A bucket spans from its own
 * timestamp to the next bucket's timestamp; the last bucket falls back to the
 * end of the current range. Returns null for invalid indices, malformed
 * timestamps, or a range that would be empty.
 */
export function bucketZoom(
  points: readonly SeriesPoint[],
  index: number,
  rangeEndAt: number,
): ChartZoomPayload | null {
  if (!Number.isInteger(index) || index < 0 || index >= points.length) return null
  const point = points[index]
  if (!Number.isFinite(point.t)) return null
  const next = points[index + 1]
  const endAt = next ? next.t : rangeEndAt
  if (!Number.isFinite(endAt) || endAt <= point.t) return null
  return { index, point, startAt: point.t, endAt }
}
