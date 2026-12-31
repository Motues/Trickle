import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../api/client'
import type { MetricValue, OverviewResponse } from '../api/types'
import { locale } from '../i18n'
import {
  cancelOverview,
  createOverviewState,
  loadOverview,
  overviewErrors,
  overviewMetricValues,
  topCountries,
} from './overview'

function value(name: string, count: number, visitors = count): MetricValue {
  return { value: name, count, visitors }
}

function overviewResponse(overrides: Partial<OverviewResponse> = {}): OverviewResponse {
  return {
    stats: {
      pageviews: 10,
      visitors: 4,
      visits: 5,
      bounces: 2,
      totaltime: 600,
      comparison: null,
      range: { startAt: 1, endAt: 2, unit: 'hour', timezone: 'UTC' },
    },
    pageviews: {
      unit: 'hour',
      series: [{ t: 1, pageviews: 10, sessions: 4 }],
      range: { startAt: 1, endAt: 2, unit: 'hour', timezone: 'UTC' },
    },
    metrics: { path: [value('/', 10)], country: [value('US', 1)] },
    countries: [value('CN', 8), value('US', 2)],
    ...overrides,
  }
}

beforeEach(() => {
  locale.value = 'en'
})

afterEach(() => {
  locale.value = 'en'
})

describe('loadOverview', () => {
  it('loads every block with a single request', async () => {
    const fetchOverview = vi.fn().mockResolvedValue(overviewResponse())
    const state = createOverviewState()

    await loadOverview(state, fetchOverview, 'site-1', {
      startAt: 100,
      endAt: 200,
      filters: [{ field: 'country', op: 'eq', value: 'CN' }],
      compare: 'prev',
    })

    expect(fetchOverview).toHaveBeenCalledTimes(1)
    expect(fetchOverview).toHaveBeenCalledWith('site-1', {
      startAt: 100,
      endAt: 200,
      filters: [{ field: 'country', op: 'eq', value: 'CN' }],
      compare: 'prev',
    })
    expect(state.loading).toBe(false)
    expect(state.error).toBeNull()
    expect(state.data?.stats.pageviews).toBe(10)
    expect(state.data?.pageviews.series).toHaveLength(1)
    expect(state.data?.countries).toHaveLength(2)
  })

  it('ignores an empty site id without issuing a request', async () => {
    const fetchOverview = vi.fn()
    await loadOverview(createOverviewState(), fetchOverview, '', { startAt: 1, endAt: 2 })
    expect(fetchOverview).not.toHaveBeenCalled()
  })

  it('exposes localized per-section errors and recovers on retry', async () => {
    const fetchOverview = vi
      .fn()
      .mockRejectedValueOnce(new Error('boom'))
      .mockResolvedValueOnce(overviewResponse())
    const state = createOverviewState()
    const query = { startAt: 1, endAt: 2 }

    await loadOverview(state, fetchOverview, 'site-1', query)

    expect(state.loading).toBe(false)
    expect(state.data).toBeNull()
    expect(state.error).not.toBeNull()
    expect(overviewErrors(state.error)).toEqual({
      stats: 'Failed to load metrics',
      trend: 'Failed to load the trend',
      map: 'Failed to load map data',
      metric: 'Failed to load',
    })

    await loadOverview(state, fetchOverview, 'site-1', query)
    expect(fetchOverview).toHaveBeenCalledTimes(2)
    expect(state.error).toBeNull()
    expect(state.data?.stats.pageviews).toBe(10)
    expect(overviewErrors(state.error)).toEqual({
      stats: null,
      trend: null,
      map: null,
      metric: null,
    })
  })

  it('keeps the latest response when an older request resolves last', async () => {
    let resolveFirst: (value: OverviewResponse) => void = () => {}
    let resolveSecond: (value: OverviewResponse) => void = () => {}
    const first = new Promise<OverviewResponse>((resolve) => {
      resolveFirst = resolve
    })
    const second = new Promise<OverviewResponse>((resolve) => {
      resolveSecond = resolve
    })
    const fetchOverview = vi.fn().mockReturnValueOnce(first).mockReturnValueOnce(second)
    const state = createOverviewState()
    const query = { startAt: 1, endAt: 2 }

    const stale = loadOverview(state, fetchOverview, 'site-1', query)
    const current = loadOverview(state, fetchOverview, 'site-1', { ...query, startAt: 3 })

    resolveSecond(overviewResponse({ countries: [value('DE', 1)] }))
    await current
    resolveFirst(overviewResponse({ countries: [value('FR', 99)] }))
    await stale

    expect(state.loading).toBe(false)
    expect(state.data?.countries).toEqual([value('DE', 1)])
  })

  it('drops an in-flight response after cancel', async () => {
    let resolve: (value: OverviewResponse) => void = () => {}
    const fetchOverview = vi.fn().mockReturnValue(
      new Promise<OverviewResponse>((done) => {
        resolve = done
      }),
    )
    const state = createOverviewState()

    const pending = loadOverview(state, fetchOverview, 'site-1', { startAt: 1, endAt: 2 })
    cancelOverview(state)
    resolve(overviewResponse())
    await pending

    expect(state.data).toBeNull()
  })
})

describe('overview country reuse', () => {
  const countries: MetricValue[] = [
    value('US', 5),
    value('CN', 12),
    value('DE', 5),
    value('FR', 2),
    value('JP', 1),
    value('GB', 8),
    value('IN', 7),
    value('BR', 3),
    value('CA', 4),
    value('AU', 2),
    value('IT', 1),
    value('ES', 1),
  ]

  it('takes the top ten country rows from the complete list', () => {
    const before = countries.map((row) => ({ ...row }))
    const top = topCountries(countries)

    expect(top).toHaveLength(10)
    expect(top.map((row) => row.value)).toEqual([
      'CN',
      'GB',
      'IN',
      'DE',
      'US',
      'CA',
      'BR',
      'AU',
      'FR',
      'ES',
    ])
    // The full list is never mutated; the map still receives every country.
    expect(countries).toEqual(before)
  })

  it('handles lists shorter than the limit and a custom limit', () => {
    expect(topCountries(countries.slice(0, 3))).toHaveLength(3)
    expect(topCountries(countries, 2).map((row) => row.value)).toEqual(['CN', 'GB'])
  })

  it('feeds the country card from countries instead of an extra metric query', () => {
    const response = overviewResponse({
      metrics: { path: [value('/', 3)], country: [value('ZZ', 1000)] },
      countries,
    })

    expect(overviewMetricValues(response, 'country')[0]).toEqual(value('CN', 12))
    expect(overviewMetricValues(response, 'country')).toHaveLength(10)
    expect(overviewMetricValues(response, 'path')).toEqual([value('/', 3)])
    expect(overviewMetricValues(response, 'browser')).toEqual([])
    expect(overviewMetricValues(null, 'country')).toEqual([])
  })
})

describe('overviewErrors', () => {
  it('returns no errors before a request fails', () => {
    expect(overviewErrors(null)).toEqual({ stats: null, trend: null, map: null, metric: null })
  })

  it('maps a network failure to the same localized sentence in every section', () => {
    const error = new ApiError('Cannot reach the server.', 0, 'network')
    expect(overviewErrors(error)).toEqual({
      stats: 'Cannot reach the server. Make sure the Trickle service is running.',
      trend: 'Cannot reach the server. Make sure the Trickle service is running.',
      map: 'Cannot reach the server. Make sure the Trickle service is running.',
      metric: 'Cannot reach the server. Make sure the Trickle service is running.',
    })
  })
})
