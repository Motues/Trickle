import type { MetricType, MetricValue, OverviewQuery, OverviewResponse } from '../api/types'
import { errorMessage } from './errors'

/** Number of rows the overview ranking cards show. */
export const OVERVIEW_METRIC_LIMIT = 10

/** The state of the single overview request, shared by every section. */
export interface OverviewState {
  loading: boolean
  error: unknown | null
  data: OverviewResponse | null
  /** Monotonic token so a stale response never overwrites a newer load. */
  requestId: number
}

export function createOverviewState(): OverviewState {
  return { loading: true, error: null, data: null, requestId: 0 }
}

/**
 * Loads the whole overview with one request. The caller supplies `fetchOverview`
 * so this stays framework-free and testable; the view passes `api.overview`.
 */
export async function loadOverview(
  state: OverviewState,
  fetchOverview: (siteId: string, query: OverviewQuery) => Promise<OverviewResponse>,
  siteId: string,
  query: OverviewQuery,
): Promise<void> {
  if (!siteId) return
  const current = ++state.requestId
  state.loading = true
  state.error = null
  try {
    const response = await fetchOverview(siteId, query)
    if (current !== state.requestId) return
    state.data = response
  } catch (error) {
    if (current !== state.requestId) return
    state.error = error
  } finally {
    if (current === state.requestId) state.loading = false
  }
}

/** Drops the in-flight response after unmount or a site switch. */
export function cancelOverview(state: OverviewState): void {
  state.requestId++
}

export interface OverviewErrors {
  stats: string | null
  trend: string | null
  map: string | null
  metric: string | null
}

/**
 * Per-section error messages for the shared request. A failure is shown inside
 * each section's own error state, with the section's own retry action, instead
 * of blanking the whole page.
 */
export function overviewErrors(error: unknown): OverviewErrors {
  if (error === null || error === undefined) {
    return { stats: null, trend: null, map: null, metric: null }
  }
  return {
    stats: errorMessage(error, 'overview.statsLoadFailed'),
    trend: errorMessage(error, 'overview.trendLoadFailed'),
    map: errorMessage(error, 'overview.mapLoadFailed'),
    metric: errorMessage(error, 'overview.metricLoadFailed'),
  }
}

function compareText(a: string, b: string): number {
  return a < b ? -1 : a > b ? 1 : 0
}

/**
 * The country ranking card reuses the full country list fetched for the map.
 * The API already orders it by count, but sorting a copy keeps the card's top
 * ten deterministic if rows are ever reordered client-side.
 */
export function topCountries(
  countries: readonly MetricValue[],
  limit = OVERVIEW_METRIC_LIMIT,
): MetricValue[] {
  return [...countries]
    .sort((a, b) => b.count - a.count || compareText(a.value, b.value))
    .slice(0, limit)
}

/**
 * Rows for one overview ranking card. Country is sliced from the complete
 * list shared with the map; every other dimension comes straight from the
 * combined response. A missing payload yields an empty list so a section can
 * render its empty state.
 */
export function overviewMetricValues(
  response: Pick<OverviewResponse, 'metrics' | 'countries'> | null,
  type: MetricType,
): MetricValue[] {
  if (!response) return []
  if (type === 'country') {
    return topCountries(Array.isArray(response.countries) ? response.countries : [])
  }
  return response.metrics[type] ?? []
}
