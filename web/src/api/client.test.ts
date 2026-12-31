import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from 'vitest'
import { locale } from '../i18n'
import { ApiError, DEFAULT_REQUEST_TIMEOUT, UNAUTHORIZED_EVENT, api } from './client'

let fetchMock: Mock<typeof fetch>
let dispatchEvent: Mock

function jsonResponse(body: unknown, status = 200, headers: Record<string, string> = {}): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json', ...headers },
  })
}

function fetchCall(index = 0): [string, RequestInit] {
  const call = fetchMock.mock.calls[index]
  if (!call) throw new Error(`fetch call ${index} was not made`)
  return call as unknown as [string, RequestInit]
}

function requestUrl(index = 0): URL {
  return new URL(fetchCall(index)[0], 'http://trickle.test')
}

beforeEach(() => {
  locale.value = 'en'
  fetchMock = vi.fn<typeof fetch>()
  dispatchEvent = vi.fn()
  vi.stubGlobal('fetch', fetchMock)
  vi.stubGlobal('window', { dispatchEvent })
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  vi.useRealTimers()
  locale.value = 'en'
})

describe('request construction', () => {
  it('sends a GET with the client header and same-origin credentials', async () => {
    fetchMock.mockResolvedValue(jsonResponse({ authenticated: true, hasUsers: true }))

    const result = await api.authStatus()

    expect(result).toEqual({ authenticated: true, hasUsers: true })
    expect(fetchMock).toHaveBeenCalledTimes(1)
    const [url, init] = fetchCall()
    expect(url).toBe('/api/auth/status')
    expect(init.method).toBe('GET')
    expect(init.credentials).toBe('same-origin')
    expect(init.headers).toMatchObject({
      Accept: 'application/json',
      'X-Trickle-Client': 'dashboard',
    })
    expect(init.body).toBeUndefined()
    expect(dispatchEvent).not.toHaveBeenCalled()
  })

  it('serialises JSON bodies and sets Content-Type for mutations', async () => {
    fetchMock.mockResolvedValue(new Response(null, { status: 204 }))

    await api.login('admin', 'correct horse')

    const [url, init] = fetchCall()
    expect(url).toBe('/api/auth/login')
    expect(init.method).toBe('POST')
    expect(init.headers).toMatchObject({
      Accept: 'application/json',
      'Content-Type': 'application/json',
      'X-Trickle-Client': 'dashboard',
    })
    expect(init.body).toBe(JSON.stringify({ username: 'admin', password: 'correct horse' }))
  })

  it('returns undefined for 204 and empty 200 responses', async () => {
    fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }))
    await expect(api.logout()).resolves.toBeUndefined()

    fetchMock.mockResolvedValueOnce(new Response('', { status: 200 }))
    await expect(api.logout()).resolves.toBeUndefined()
  })

  it('returns the 2FA challenge from a 200 login response and posts the second step', async () => {
    fetchMock.mockResolvedValueOnce(
      jsonResponse({ twoFactorRequired: true, challenge: 'challenge-token' }),
    )
    await expect(api.login('admin', 'correct horse')).resolves.toEqual({
      twoFactorRequired: true,
      challenge: 'challenge-token',
    })

    fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }))
    await api.loginTwoFactor('challenge-token', '123456')
    const [url, init] = fetchCall(1)
    expect(url).toBe('/api/auth/login/2fa')
    expect(init.method).toBe('POST')
    expect(init.body).toBe(JSON.stringify({ challenge: 'challenge-token', code: '123456' }))
  })

  it('serialises 2FA management and error status calls', async () => {
    fetchMock.mockResolvedValueOnce(
      jsonResponse({ enabled: false, pending: false, recoveryCodesRemaining: 0 }),
    )
    await expect(api.twoFactorStatus()).resolves.toEqual({
      enabled: false,
      pending: false,
      recoveryCodesRemaining: 0,
    })

    fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }))
    await api.disableTwoFactor({ currentPassword: 'pw' })
    const [disableUrl, disableInit] = fetchCall(1)
    expect(disableUrl).toBe('/api/auth/2fa/disable')
    expect(disableInit.body).toBe(JSON.stringify({ currentPassword: 'pw' }))

    fetchMock.mockResolvedValueOnce(
      jsonResponse({ fingerprint: 'fp', status: 'resolved', updatedAt: 1700000000000 }),
    )
    await expect(api.updateErrorStatus('site-1', 'fp', 'resolved')).resolves.toMatchObject({
      status: 'resolved',
    })
    const [errorUrl, errorInit] = fetchCall(2)
    expect(errorUrl).toBe('/api/websites/site-1/errors/fp')
    expect(errorInit.method).toBe('PATCH')
    expect(errorInit.body).toBe(JSON.stringify({ status: 'resolved' }))
  })

  it('URL-encodes website and session identifiers', async () => {
    fetchMock.mockResolvedValue(jsonResponse({}))
    await api.getWebsite('site a/b')
    expect(fetchCall()[0]).toBe('/api/websites/site%20a%2Fb')

    fetchMock.mockClear()
    fetchMock.mockResolvedValue(jsonResponse({}))
    await api.sessionDetail('site a/b', 'sess/1 2')
    expect(fetchCall()[0]).toBe('/api/websites/site%20a%2Fb/sessions/sess%2F1%202')
  })

  it('unwraps the website list envelope and tolerates a missing array', async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ data: [{ id: 'site-1' }] }))
    await expect(api.listWebsites()).resolves.toEqual([{ id: 'site-1' }])

    fetchMock.mockResolvedValueOnce(jsonResponse({}))
    await expect(api.listWebsites()).resolves.toEqual([])
  })
})

describe('query strings', () => {
  it('builds analytics, paging, search, and repeated filter parameters', async () => {
    fetchMock.mockResolvedValue(jsonResponse({ data: [] }))

    await api.events('site', {
      startAt: 100,
      endAt: 200,
      unit: 'hour',
      compare: 'prev',
      match: 'any',
      filters: [
        { field: 'country', op: 'eq', value: 'CN' },
        { field: 'path', op: 'eq', value: '/' },
        { field: 'path', op: 'eq', value: '' },
      ],
      page: 2,
      pageSize: 50,
      search: 'signup',
      event: 'click',
    })

    const url = requestUrl()
    expect(url.pathname).toBe('/api/websites/site/events')
    expect(url.searchParams.get('startAt')).toBe('100')
    expect(url.searchParams.get('endAt')).toBe('200')
    expect(url.searchParams.get('unit')).toBe('hour')
    expect(url.searchParams.get('compare')).toBe('prev')
    expect(url.searchParams.get('match')).toBe('any')
    expect(url.searchParams.getAll('filter')).toEqual(['country:eq:CN', 'path:eq:/'])
    expect(url.searchParams.get('page')).toBe('2')
    expect(url.searchParams.get('pageSize')).toBe('50')
    expect(url.searchParams.get('search')).toBe('signup')
    expect(url.searchParams.get('event')).toBe('click')
  })

  it('includes metric type, limit, offset, and optional search', async () => {
    fetchMock.mockResolvedValue(jsonResponse({ type: 'country', values: [] }))

    await api.metrics('site', 'country', {
      startAt: 1,
      endAt: 2,
      limit: 10,
      offset: 0,
      search: '',
    })

    const url = requestUrl()
    expect(url.pathname).toBe('/api/websites/site/metrics')
    expect(url.searchParams.get('type')).toBe('country')
    expect(url.searchParams.get('startAt')).toBe('1')
    expect(url.searchParams.get('endAt')).toBe('2')
    expect(url.searchParams.get('limit')).toBe('10')
    expect(url.searchParams.get('offset')).toBe('0')
    expect(url.searchParams.has('search')).toBe(false)
    expect(url.searchParams.has('compare')).toBe(false)
    expect(url.searchParams.has('filter')).toBe(false)
    expect(url.searchParams.has('unit')).toBe(false)
    expect(url.searchParams.has('match')).toBe(false)
  })

  it('builds the vitals query with page limits, filters, and search', async () => {
    fetchMock.mockResolvedValue(jsonResponse({}))

    await api.vitals('site', {
      startAt: 100,
      endAt: 200,
      limit: 5,
      minSamples: 3,
      search: 'pricing',
      filters: [{ field: 'path', op: 'eq', value: '/pricing' }],
    })

    const url = requestUrl()
    expect(url.pathname).toBe('/api/websites/site/vitals')
    expect(url.searchParams.get('startAt')).toBe('100')
    expect(url.searchParams.get('endAt')).toBe('200')
    expect(url.searchParams.get('limit')).toBe('5')
    expect(url.searchParams.get('minSamples')).toBe('3')
    expect(url.searchParams.get('search')).toBe('pricing')
    expect(url.searchParams.getAll('filter')).toEqual(['path:eq:/pricing'])
  })

  it('fetches the combined overview endpoint in one request', async () => {
    fetchMock.mockResolvedValue(
      jsonResponse({ stats: {}, pageviews: {}, metrics: {}, countries: [] }),
    )

    await api.overview('site', {
      startAt: 100,
      endAt: 200,
      unit: 'day',
      compare: 'prev',
      filters: [{ field: 'country', op: 'eq', value: 'CN' }],
      search: 'blog',
    })

    expect(fetchMock).toHaveBeenCalledTimes(1)
    const url = requestUrl()
    expect(url.pathname).toBe('/api/websites/site/overview')
    expect(url.searchParams.get('startAt')).toBe('100')
    expect(url.searchParams.get('endAt')).toBe('200')
    expect(url.searchParams.get('unit')).toBe('day')
    expect(url.searchParams.get('compare')).toBe('prev')
    expect(url.searchParams.getAll('filter')).toEqual(['country:eq:CN'])
    expect(url.searchParams.get('search')).toBe('blog')
    // None of the per-section parameters belong to the combined request.
    expect(url.searchParams.has('type')).toBe(false)
    expect(url.searchParams.has('limit')).toBe(false)
    expect(url.searchParams.has('offset')).toBe(false)
  })

  it('omits an empty overview search and filters', async () => {
    fetchMock.mockResolvedValue(jsonResponse({}))

    await api.overview('site', { startAt: 1, endAt: 2, search: '' })

    const url = requestUrl()
    expect(url.pathname).toBe('/api/websites/site/overview')
    expect(url.searchParams.has('search')).toBe(false)
    expect(url.searchParams.has('filter')).toBe(false)
    expect(url.searchParams.has('compare')).toBe(false)
    expect(url.searchParams.has('unit')).toBe(false)
  })

  it('omits empty optional filters and passes zero-valued options', async () => {
    fetchMock.mockResolvedValue(jsonResponse({ data: [] }))

    await api.sessions('site', {
      startAt: 1,
      endAt: 2,
      page: 0,
      pageSize: 20,
      search: '',
      filters: [{ field: 'country', op: 'eq', value: '' }],
    })

    const url = requestUrl()
    expect(url.pathname).toBe('/api/websites/site/sessions')
    expect(url.searchParams.get('page')).toBe('0')
    expect(url.searchParams.get('pageSize')).toBe('20')
    expect(url.searchParams.has('search')).toBe(false)
    expect(url.searchParams.has('filter')).toBe(false)
  })

  it('builds CSV export paths without fetching', () => {
    const path = api.exportPath(
      'site a/b',
      {
        startAt: 100,
        endAt: 200,
        unit: 'day',
        compare: 'prev',
        filters: [{ field: 'country', op: 'eq', value: 'CN' }],
      },
      'custom',
    )

    expect(fetchMock).not.toHaveBeenCalled()
    const url = new URL(path, 'http://trickle.test')
    expect(url.pathname).toBe('/api/websites/site%20a%2Fb/export')
    expect(url.searchParams.get('startAt')).toBe('100')
    expect(url.searchParams.get('endAt')).toBe('200')
    expect(url.searchParams.get('unit')).toBe('day')
    expect(url.searchParams.get('compare')).toBe('prev')
    expect(url.searchParams.get('type')).toBe('custom')
    expect(url.searchParams.getAll('filter')).toEqual(['country:eq:CN'])

    const defaultPath = api.exportPath('site', { startAt: 1, endAt: 2 })
    expect(new URL(defaultPath, 'http://trickle.test').searchParams.get('type')).toBe('all')
  })

  it('builds aggregate export paths for the overview and metric reports', () => {
    const overviewPath = api.aggregateExportPath('site a/b', {
      report: 'overview',
      startAt: 100,
      endAt: 200,
      compare: 'prev',
      match: 'any',
      filters: [
        { field: 'country', op: 'eq', value: 'CN' },
        { field: 'gclid', op: 'contains', value: 'abc' },
      ],
    })
    expect(fetchMock).not.toHaveBeenCalled()
    const overview = new URL(overviewPath, 'http://trickle.test')
    expect(overview.pathname).toBe('/api/websites/site%20a%2Fb/export/aggregate')
    expect(overview.searchParams.get('report')).toBe('overview')
    expect(overview.searchParams.get('startAt')).toBe('100')
    expect(overview.searchParams.get('endAt')).toBe('200')
    expect(overview.searchParams.get('compare')).toBe('prev')
    expect(overview.searchParams.get('match')).toBe('any')
    expect(overview.searchParams.getAll('filter')).toEqual([
      'country:eq:CN',
      'gclid:contains:abc',
    ])
    expect(overview.searchParams.has('type')).toBe(false)
    expect(overview.searchParams.has('search')).toBe(false)
    expect(overview.searchParams.has('unit')).toBe(false)

    const metricsPath = api.aggregateExportPath('site', {
      report: 'metrics',
      type: 'gclid',
      startAt: 100,
      endAt: 200,
      filters: [{ field: 'path', op: 'eq', value: '/' }],
      match: 'all',
      search: 'campaign',
    })
    const metrics = new URL(metricsPath, 'http://trickle.test')
    expect(metrics.pathname).toBe('/api/websites/site/export/aggregate')
    expect(metrics.searchParams.get('report')).toBe('metrics')
    expect(metrics.searchParams.get('type')).toBe('gclid')
    expect(metrics.searchParams.get('search')).toBe('campaign')
    expect(metrics.searchParams.getAll('filter')).toEqual(['path:eq:/'])
    expect(metrics.searchParams.has('match')).toBe(false)
    expect(metrics.searchParams.has('compare')).toBe(false)

    const minimalPath = api.aggregateExportPath('site', {
      report: 'metrics',
      type: 'entry',
      startAt: 1,
      endAt: 2,
      search: '',
    })
    const minimal = new URL(minimalPath, 'http://trickle.test')
    expect(minimal.searchParams.get('type')).toBe('entry')
    expect(minimal.searchParams.has('search')).toBe(false)
  })

  it('deletes a single session with DELETE and returns the cascade counts', async () => {
    fetchMock.mockResolvedValueOnce(
      jsonResponse({
        eventsDeleted: 4,
        errorsDeleted: 2,
        visitSourcesDeleted: 1,
        errorIssuesDeleted: 3,
      }),
    )

    const result = await api.deleteSession('site a/b', 'sess/1 2')

    expect(result).toEqual({
      eventsDeleted: 4,
      errorsDeleted: 2,
      visitSourcesDeleted: 1,
      errorIssuesDeleted: 3,
    })
    const [url, init] = fetchCall()
    expect(url).toBe('/api/websites/site%20a%2Fb/sessions/sess%2F1%202')
    expect(init.method).toBe('DELETE')
    expect(init.headers).toMatchObject({
      Accept: 'application/json',
      'X-Trickle-Client': 'dashboard',
    })
    expect(init.body).toBeUndefined()
  })

  it('passes simple query options through to fetch', async () => {
    fetchMock.mockResolvedValue(jsonResponse({}))
    await api.realtime('site', 10)
    expect(requestUrl().pathname).toBe('/api/websites/site/realtime')
    expect(requestUrl().searchParams.get('minutes')).toBe('10')

    fetchMock.mockClear()
    fetchMock.mockResolvedValue(jsonResponse({}))
    await api.realtime('site')
    expect(requestUrl().searchParams.get('minutes')).toBe('5')

    fetchMock.mockClear()
    fetchMock.mockResolvedValue(jsonResponse({}))
    await api.checkGeoipLatest()
    expect(fetchCall()[0]).toBe('/api/settings/geoip/local/latest')

    fetchMock.mockClear()
    fetchMock.mockResolvedValue(jsonResponse({}))
    await api.checkGeoipLatest(true)
    expect(fetchCall()[0]).toBe('/api/settings/geoip/local/latest?refresh=1')
  })

  it('passes keyset cursors for events and sessions', async () => {
    fetchMock.mockResolvedValue(jsonResponse({ data: [] }))
    await api.events('site', {
      startAt: 100,
      endAt: 200,
      page: 3,
      pageSize: 50,
      cursor: 'next-cursor',
    })
    let url = requestUrl()
    expect(url.pathname).toBe('/api/websites/site/events')
    expect(url.searchParams.get('page')).toBe('3')
    expect(url.searchParams.get('cursor')).toBe('next-cursor')

    fetchMock.mockClear()
    fetchMock.mockResolvedValue(jsonResponse({ data: [] }))
    await api.sessions('site', { startAt: 100, endAt: 200, cursor: 'session-cursor' })
    url = requestUrl()
    expect(url.pathname).toBe('/api/websites/site/sessions')
    expect(url.searchParams.get('cursor')).toBe('session-cursor')

    fetchMock.mockClear()
    fetchMock.mockResolvedValue(jsonResponse({ data: [] }))
    await api.events('site', { startAt: 100, endAt: 200, cursor: '' })
    expect(requestUrl().searchParams.has('cursor')).toBe(false)
  })

  it('requests AI traffic and visitor profiles with analytics parameters', async () => {
    fetchMock.mockResolvedValue(jsonResponse({}))
    await api.aiTraffic('site', {
      startAt: 100,
      endAt: 200,
      unit: 'day',
      compare: 'yoy',
      filters: [{ field: 'ai_provider', op: 'eq', value: 'ChatGPT' }],
      match: 'all',
      limit: 50,
    })
    let url = requestUrl()
    expect(url.pathname).toBe('/api/websites/site/ai')
    expect(url.searchParams.get('startAt')).toBe('100')
    expect(url.searchParams.get('endAt')).toBe('200')
    expect(url.searchParams.get('unit')).toBe('day')
    expect(url.searchParams.get('compare')).toBe('yoy')
    expect(url.searchParams.get('filter')).toBe('ai_provider:eq:ChatGPT')
    expect(url.searchParams.has('match')).toBe(false)
    expect(url.searchParams.get('limit')).toBe('50')

    fetchMock.mockClear()
    fetchMock.mockResolvedValue(jsonResponse({}))
    await api.visitorProfile('site', {
      startAt: 100,
      endAt: 200,
      distinctId: 'visitor-42',
      page: 2,
      pageSize: 20,
      timelinePage: 3,
      timelinePageSize: 50,
      filters: [{ field: 'path', op: 'eq', value: '/pricing' }],
      match: 'any',
    })
    url = requestUrl()
    expect(url.pathname).toBe('/api/websites/site/visitors')
    expect(url.searchParams.get('distinctId')).toBe('visitor-42')
    expect(url.searchParams.get('page')).toBe('2')
    expect(url.searchParams.get('pageSize')).toBe('20')
    expect(url.searchParams.get('timelinePage')).toBe('3')
    expect(url.searchParams.get('timelinePageSize')).toBe('50')
    expect(url.searchParams.get('filter')).toBe('path:eq:/pricing')
    expect(url.searchParams.get('match')).toBe('any')
  })

  it('requests property analysis with the raw key and limit', async () => {
    fetchMock.mockResolvedValue(jsonResponse({}))
    await api.propertyAnalysis('site', {
      startAt: 100,
      endAt: 200,
      event: 'signup',
      key: 'plan tier',
      limit: 100,
      filters: [{ field: 'country', op: 'eq', value: 'CN' }],
      match: 'any',
    })
    const url = requestUrl()
    expect(url.pathname).toBe('/api/websites/site/properties/analysis')
    expect(url.searchParams.get('event')).toBe('signup')
    expect(url.searchParams.get('key')).toBe('plan tier')
    expect(url.searchParams.get('limit')).toBe('100')
    expect(url.searchParams.get('filter')).toBe('country:eq:CN')
    expect(url.searchParams.get('match')).toBe('any')
  })

  it('manages deleted websites through the recycle bin endpoints', async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ data: [{ id: 'site-1', deletedAt: 100 }] }))
    await expect(api.listDeletedWebsites()).resolves.toEqual([{ id: 'site-1', deletedAt: 100 }])
    expect(fetchCall()[0]).toBe('/api/websites/deleted')

    fetchMock.mockClear()
    fetchMock.mockResolvedValueOnce(jsonResponse({ id: 'site-1' }))
    await api.restoreWebsite('site a/b')
    expect(fetchCall()[0]).toBe('/api/websites/site%20a%2Fb/restore')
    expect(fetchCall()[1].method).toBe('POST')

    fetchMock.mockClear()
    fetchMock.mockResolvedValueOnce(
      jsonResponse({ eventsDeleted: 2, sessionsDeleted: 1, tokensDeleted: 0 }),
    )
    await expect(api.purgeWebsite('site-1')).resolves.toMatchObject({ eventsDeleted: 2 })
    expect(fetchCall()[0]).toBe('/api/websites/site-1/purge')
    expect(fetchCall()[1].method).toBe('POST')
  })
})

describe('error handling', () => {
  it('parses structured JSON errors into ApiError', async () => {
    fetchMock.mockResolvedValue(
      jsonResponse(
        { error: { message: 'invalid username or password', code: 'invalid_credentials' } },
        400,
      ),
    )

    const error = await api.login('admin', 'wrong').catch((cause: unknown) => cause)

    expect(error).toBeInstanceOf(ApiError)
    expect(error).toBeInstanceOf(Error)
    const apiError = error as ApiError
    expect(apiError.name).toBe('ApiError')
    expect(apiError.message).toBe('invalid username or password')
    expect(apiError.status).toBe(400)
    expect(apiError.code).toBe('invalid_credentials')
    expect(apiError.retryAfter).toBeNull()
  })

  it('falls back to the HTTP status when the error body only has a message', async () => {
    fetchMock.mockResolvedValue(jsonResponse({ error: { message: 'quota exceeded' } }, 403))

    await expect(api.createWebsite({ name: 'x' })).rejects.toMatchObject({
      name: 'ApiError',
      message: 'quota exceeded',
      status: 403,
      code: '403',
    })
  })

  it('accepts a string error field', async () => {
    fetchMock.mockResolvedValue(jsonResponse({ error: 'plain failure' }, 409))

    await expect(api.logout()).rejects.toMatchObject({
      message: 'plain failure',
      status: 409,
      code: '409',
    })
  })

  it('keeps the localized HTTP status for non-JSON error pages', async () => {
    fetchMock.mockResolvedValue(
      new Response('<html>Bad Gateway</html>', {
        status: 502,
        headers: { 'Content-Type': 'text/html' },
      }),
    )

    await expect(api.me()).rejects.toMatchObject({
      message: 'Request failed (HTTP 502)',
      status: 502,
      code: '502',
      retryAfter: null,
    })
  })

  it('falls back to the HTTP status for a JSON body without an error field', async () => {
    fetchMock.mockResolvedValue(jsonResponse({ reason: 'unknown' }, 500))

    await expect(api.me()).rejects.toMatchObject({
      message: 'Request failed (HTTP 500)',
      status: 500,
      code: '500',
    })
  })

  it('dispatches the unauthorized event on 401', async () => {
    fetchMock.mockResolvedValue(
      jsonResponse({ error: { message: 'unauthorized', code: 'unauthorized' } }, 401),
    )

    await expect(api.me()).rejects.toMatchObject({
      name: 'ApiError',
      status: 401,
      code: 'unauthorized',
    })

    expect(dispatchEvent).toHaveBeenCalledTimes(1)
    const event = dispatchEvent.mock.calls[0][0] as Event
    expect(event).toBeInstanceOf(Event)
    expect(event.type).toBe(UNAUTHORIZED_EVENT)
    expect(UNAUTHORIZED_EVENT).toBe('trickle:unauthorized')
  })

  it('does not dispatch the unauthorized event for other statuses', async () => {
    fetchMock.mockResolvedValue(jsonResponse({ error: { message: 'forbidden' } }, 403))
    await expect(api.me()).rejects.toMatchObject({ status: 403 })
    expect(dispatchEvent).not.toHaveBeenCalled()
  })

  it.each([
    ['5', 5],
    ['1.5', 1.5],
    ['0', null],
    ['-2', null],
    ['soon', null],
  ])('parses Retry-After %j as %j', async (header, expected) => {
    fetchMock.mockResolvedValue(
      jsonResponse({ error: { message: 'slow down', code: 'rate_limited' } }, 429, {
        'Retry-After': header,
      }),
    )

    const error = await api.me().catch((cause: unknown) => cause)

    expect(error).toBeInstanceOf(ApiError)
    expect((error as ApiError).retryAfter).toBe(expected)
    expect((error as ApiError).status).toBe(429)
  })

  it('leaves retryAfter null when the header is absent', async () => {
    fetchMock.mockResolvedValue(jsonResponse({ error: { message: 'slow down' } }, 429))
    const error = await api.me().catch((cause: unknown) => cause)
    expect((error as ApiError).retryAfter).toBeNull()
  })

  it('maps fetch rejections to a network ApiError', async () => {
    fetchMock.mockRejectedValue(new TypeError('Failed to fetch'))

    await expect(api.authStatus()).rejects.toMatchObject({
      name: 'ApiError',
      message: 'Cannot reach the server. Make sure the Trickle service is running.',
      status: 0,
      code: 'network',
      retryAfter: null,
    })
    expect(dispatchEvent).not.toHaveBeenCalled()
  })

  it('localizes the HTTP status message for the active language', async () => {
    locale.value = 'zh-CN'
    fetchMock.mockResolvedValue(new Response('', { status: 503 }))

    await expect(api.me()).rejects.toMatchObject({
      message: '请求失败（HTTP 503）',
      status: 503,
      code: '503',
    })
  })
})

describe('timeouts and cancellation', () => {
  function hangingFetch(
    seen?: (signal: AbortSignal | null | undefined) => void,
  ): Mock<typeof fetch> {
    return vi.fn((_url: string | URL | Request, init?: RequestInit) => {
      seen?.(init?.signal)
      return new Promise<Response>((_resolve, reject) => {
        init?.signal?.addEventListener('abort', () =>
          reject(new DOMException('The operation was aborted.', 'AbortError')),
        )
      })
    }) as unknown as Mock<typeof fetch>
  }

  it('times out a hanging request after the default timeout', async () => {
    vi.useFakeTimers()
    let signal: AbortSignal | null | undefined
    fetchMock = hangingFetch((seen) => {
      signal = seen
    })
    vi.stubGlobal('fetch', fetchMock)

    const pending = api.me().catch((error: unknown) => error)
    await vi.advanceTimersByTimeAsync(DEFAULT_REQUEST_TIMEOUT - 1)
    expect(signal?.aborted).toBe(false)
    await vi.advanceTimersByTimeAsync(1)

    const error = await pending
    expect(error).toBeInstanceOf(ApiError)
    expect(error).toMatchObject({
      status: 0,
      code: 'timeout',
      message: 'The request timed out. Please try again.',
    })
  })

  it('aborts when the caller signal fires and does not dispatch unauthorized', async () => {
    let signal: AbortSignal | null | undefined
    fetchMock = hangingFetch((seen) => {
      signal = seen
    })
    vi.stubGlobal('fetch', fetchMock)
    const controller = new AbortController()

    const pending = api.realtime('site', 5, controller.signal).catch((error: unknown) => error)
    expect(signal).toBeInstanceOf(AbortSignal)
    controller.abort()

    const error = await pending
    expect(error).toBeInstanceOf(ApiError)
    expect(error).toMatchObject({
      status: 0,
      code: 'canceled',
      message: 'The request was canceled',
    })
    expect(signal?.aborted).toBe(true)
    expect(dispatchEvent).not.toHaveBeenCalled()
  })

  it('clears the timeout after a successful response', async () => {
    vi.useFakeTimers()
    let signal: AbortSignal | null | undefined
    fetchMock = vi.fn((_url: string | URL | Request, init?: RequestInit) => {
      signal = init?.signal
      return Promise.resolve(jsonResponse({ authenticated: true, hasUsers: true }))
    }) as unknown as Mock<typeof fetch>
    vi.stubGlobal('fetch', fetchMock)

    await expect(api.authStatus()).resolves.toEqual({ authenticated: true, hasUsers: true })
    await vi.advanceTimersByTimeAsync(DEFAULT_REQUEST_TIMEOUT * 2)
    expect(signal?.aborted).toBe(false)
  })
})

describe('share links', () => {
  it('omits the dashboard client header on public requests and sends the grant header', async () => {
    fetchMock.mockResolvedValue(
      jsonResponse({
        websiteName: 'Test',
        timezone: 'UTC',
        filters: ['path:eq:/about'],
        hasPassword: true,
        expiresAt: null,
      }),
    )

    await api.shareMeta('trickle_sh_a/b', 'grant-1')

    const [url, init] = fetchCall()
    expect(url).toBe('/api/public/share/trickle_sh_a%2Fb')
    expect(init.method).toBe('GET')
    expect(init.headers).toMatchObject({
      Accept: 'application/json',
      'X-Trickle-Share-Grant': 'grant-1',
    })
    expect(init.headers).not.toHaveProperty('X-Trickle-Client')
  })

  it('does not dispatch the global unauthorized event for public 401 responses', async () => {
    fetchMock.mockResolvedValue(
      jsonResponse({ error: { message: 'password required', code: 'password_required' } }, 401),
    )

    await expect(api.shareMeta('trickle_sh_token')).rejects.toMatchObject({
      status: 401,
      code: 'password_required',
    })
    expect(dispatchEvent).not.toHaveBeenCalled()
  })

  it('unlocks with a JSON password body and no client header', async () => {
    fetchMock.mockResolvedValue(jsonResponse({ grant: 'grant-1', expiresAt: 1_800_000_000_000 }))

    const result = await api.unlockShare('trickle_sh_token', 'secret-pass')

    expect(result).toEqual({ grant: 'grant-1', expiresAt: 1_800_000_000_000 })
    const [url, init] = fetchCall()
    expect(url).toBe('/api/public/share/trickle_sh_token/unlock')
    expect(init.method).toBe('POST')
    expect(init.headers).toMatchObject({ 'Content-Type': 'application/json' })
    expect(init.headers).not.toHaveProperty('X-Trickle-Client')
    expect(init.body).toBe(JSON.stringify({ password: 'secret-pass' }))
  })

  it('queries public analytics with time controls only and the grant header', async () => {
    fetchMock.mockResolvedValue(jsonResponse({ pageviews: 0, range: {} }))

    await api.shareStats(
      'trickle_sh_token',
      { startAt: 100, endAt: 200, unit: 'hour', compare: 'prev' },
      'grant-2',
    )
    let url = requestUrl()
    expect(url.pathname).toBe('/api/public/share/trickle_sh_token/stats')
    expect(url.searchParams.get('startAt')).toBe('100')
    expect(url.searchParams.get('endAt')).toBe('200')
    expect(url.searchParams.get('unit')).toBe('hour')
    expect(url.searchParams.get('compare')).toBe('prev')
    expect(url.searchParams.has('filter')).toBe(false)
    expect(fetchCall()[1].headers).toMatchObject({ 'X-Trickle-Share-Grant': 'grant-2' })

    fetchMock.mockClear()
    fetchMock.mockResolvedValue(jsonResponse({ unit: 'hour', series: [], range: {} }))
    await api.sharePageviews('trickle_sh_token', { startAt: 100, endAt: 200 })
    url = requestUrl()
    expect(url.pathname).toBe('/api/public/share/trickle_sh_token/pageviews')
    expect(url.searchParams.has('compare')).toBe(false)
    expect(fetchCall()[1].headers).not.toHaveProperty('X-Trickle-Share-Grant')

    fetchMock.mockClear()
    fetchMock.mockResolvedValue(jsonResponse({ type: 'path', values: [] }))
    await api.shareMetrics(
      'trickle_sh_token',
      'path',
      { startAt: 100, endAt: 200, limit: 10, offset: 0, search: '' },
      'grant-3',
    )
    url = requestUrl()
    expect(url.pathname).toBe('/api/public/share/trickle_sh_token/metrics')
    expect(url.searchParams.get('type')).toBe('path')
    expect(url.searchParams.get('limit')).toBe('10')
    expect(url.searchParams.get('offset')).toBe('0')
    expect(url.searchParams.has('search')).toBe(false)
    expect(url.searchParams.has('filter')).toBe(false)
    expect(fetchCall()[1].headers).toMatchObject({ 'X-Trickle-Share-Grant': 'grant-3' })
  })

  it('manages share links with authenticated dashboard requests', async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ data: [{ id: 's1' }] }))
    await expect(api.listShares('site a/b')).resolves.toEqual([{ id: 's1' }])
    expect(fetchCall()[0]).toBe('/api/websites/site%20a%2Fb/shares')

    fetchMock.mockResolvedValueOnce(jsonResponse({ data: [] }))
    await expect(api.listShares('site')).resolves.toEqual([])

    fetchMock.mockClear()
    fetchMock.mockResolvedValueOnce(
      jsonResponse({ id: 's1', token: 'trickle_sh_x', link: 'http://x/#/share/trickle_sh_x' }, 201),
    )
    await api.createShare('site', {
      name: 'Report',
      filters: ['path:eq:/'],
      password: 'secret-pass',
    })
    let [url, init] = fetchCall()
    expect(url).toBe('/api/websites/site/shares')
    expect(init.method).toBe('POST')
    expect(init.headers).toMatchObject({ 'X-Trickle-Client': 'dashboard' })
    expect(init.body).toBe(
      JSON.stringify({ name: 'Report', filters: ['path:eq:/'], password: 'secret-pass' }),
    )

    fetchMock.mockClear()
    fetchMock.mockResolvedValueOnce(jsonResponse({ id: 's 1', token: 't', link: 'l' }))
    await api.rotateShare('site', 's 1')
    ;[url, init] = fetchCall()
    expect(url).toBe('/api/websites/site/shares/s%201/rotate')
    expect(init.method).toBe('POST')
    expect(init.headers).toMatchObject({ 'X-Trickle-Client': 'dashboard' })

    fetchMock.mockClear()
    fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }))
    await api.revokeShare('site', 's 1')
    ;[url, init] = fetchCall()
    expect(url).toBe('/api/websites/site/shares/s%201')
    expect(init.method).toBe('DELETE')
    expect(init.headers).toMatchObject({ 'X-Trickle-Client': 'dashboard' })
  })
})

class FakeXHR {
  static instances: FakeXHR[] = []

  method = ''
  url = ''
  headers: Record<string, string> = {}
  status = 0
  responseText = ''
  body: XMLHttpRequestBodyInit | null = null
  aborted = false
  upload: { onprogress?: (event: ProgressEvent) => void } = {}
  onload: (() => void) | null = null
  onerror: (() => void) | null = null
  onabort: (() => void) | null = null

  open(method: string, url: string): void {
    this.method = method
    this.url = url
  }

  setRequestHeader(name: string, value: string): void {
    this.headers[name] = value
  }

  send(body: XMLHttpRequestBodyInit | null): void {
    this.body = body
    FakeXHR.instances.push(this)
  }

  abort(): void {
    this.aborted = true
    this.onabort?.()
  }

  respond(status: number, text: string): void {
    this.status = status
    this.responseText = text
    this.onload?.()
  }

  progress(loaded: number, total: number, lengthComputable = true): void {
    this.upload.onprogress?.({
      lengthComputable,
      loaded,
      total,
    } as ProgressEvent)
  }

  static last(): FakeXHR {
    const instance = FakeXHR.instances[FakeXHR.instances.length - 1]
    if (!instance) throw new Error('no XMLHttpRequest was created')
    return instance
  }
}

describe('uploadGeoipLocal', () => {
  let file: File

  beforeEach(() => {
    FakeXHR.instances = []
    vi.stubGlobal('XMLHttpRequest', FakeXHR)
    file = new File(['mmdb-bytes'], 'GeoLite2-City.mmdb', { type: 'application/octet-stream' })
  })

  it('uploads multipart form data and reports progress', async () => {
    const onProgress = vi.fn()
    const payload = { source: 'managed', managed: true, cityAvailable: true }

    const promise = api.uploadGeoipLocal(file, onProgress)
    const xhr = FakeXHR.last()

    expect(xhr.method).toBe('POST')
    expect(xhr.url).toBe('/api/settings/geoip/local/upload')
    expect(xhr.headers).toEqual({
      Accept: 'application/json',
      'X-Trickle-Client': 'dashboard',
    })
    expect(xhr.body).toBeInstanceOf(FormData)
    expect((xhr.body as FormData).get('file')).toBe(file)

    xhr.progress(25, 100)
    expect(onProgress).toHaveBeenCalledWith(25, 100)
    xhr.progress(50, 0, false)
    expect(onProgress).toHaveBeenCalledTimes(1)

    xhr.respond(200, JSON.stringify(payload))
    await expect(promise).resolves.toMatchObject(payload)
  })

  it('resolves undefined for an empty success body', async () => {
    const promise = api.uploadGeoipLocal(file)
    FakeXHR.last().respond(200, '')
    await expect(promise).resolves.toBeUndefined()
  })

  it('rejects malformed success bodies as invalid responses', async () => {
    const promise = api.uploadGeoipLocal(file)
    FakeXHR.last().respond(200, '{not json')
    await expect(promise).rejects.toMatchObject({
      name: 'ApiError',
      message: 'The server returned a response that could not be parsed.',
      status: 200,
      code: 'invalid_response',
    })
  })

  it('parses structured upload failures', async () => {
    const promise = api.uploadGeoipLocal(file)
    FakeXHR.last().respond(
      413,
      JSON.stringify({ error: { message: 'file too large', code: 'too_large' } }),
    )
    await expect(promise).rejects.toMatchObject({
      name: 'ApiError',
      message: 'file too large',
      status: 413,
      code: 'too_large',
    })
  })

  it('falls back to the HTTP status for non-JSON upload failures', async () => {
    const promise = api.uploadGeoipLocal(file)
    FakeXHR.last().respond(502, '<html>Bad Gateway</html>')
    await expect(promise).rejects.toMatchObject({
      message: 'Request failed (HTTP 502)',
      status: 502,
      code: '502',
    })
  })

  it('dispatches the unauthorized event on a 401 upload', async () => {
    const promise = api.uploadGeoipLocal(file)
    FakeXHR.last().respond(401, JSON.stringify({ error: { message: 'unauthorized' } }))

    await expect(promise).rejects.toMatchObject({ status: 401 })
    expect(dispatchEvent).toHaveBeenCalledTimes(1)
    expect((dispatchEvent.mock.calls[0][0] as Event).type).toBe(UNAUTHORIZED_EVENT)
  })

  it('maps a transport error to the network error', async () => {
    const promise = api.uploadGeoipLocal(file)
    FakeXHR.last().onerror?.()
    await expect(promise).rejects.toMatchObject({
      name: 'ApiError',
      message: 'Cannot reach the server. Make sure the Trickle service is running.',
      status: 0,
      code: 'network',
    })
  })

  it('rejects and aborts the request when the AbortSignal fires', async () => {
    const controller = new AbortController()
    const promise = api.uploadGeoipLocal(file, undefined, controller.signal)
    const xhr = FakeXHR.last()

    controller.abort()

    expect(xhr.aborted).toBe(true)
    await expect(promise).rejects.toMatchObject({
      name: 'ApiError',
      message: 'Upload canceled',
      status: 0,
      code: 'aborted',
    })
  })
})
