import type {
  AggregateExportQuery,
  AnalyticsQuery,
  Annotation,
  AnnotationInput,
  AnnotationUpdateInput,
  APIToken,
  APITokenInput,
  APITokenSecret,
  AITrafficQuery,
  AITrafficResponse,
  AuthStatus,
  EventsQuery,
  EventsResponse,
  EventPropertiesResponse,
  PropertyAnalysisQuery,
  PropertyAnalysisResponse,
  ErrorStatus,
  FilterRule,
  FilterRuleCreateInput,
  FilterRulePreview,
  FilterRulePreviewInput,
  FilterRuleUpdateInput,
  ErrorDetailResponse,
  ErrorsQuery,
  ErrorsResponse,
  GeoIPSettings,
  GeoIPSettingsInput,
  GeoIPTestResult,
  GeoIPLocalStatus,
  LoginResponse,
  MetricType,
  MetricsQuery,
  MetricsResponse,
  OverviewQuery,
  OverviewResponse,
  PageviewsResponse,
  PublicShareMeta,
  PurgeResult,
  RealtimeResponse,
  SavedSegment,
  SegmentCreateInput,
  SegmentUpdateInput,
  SessionDeleteResult,
  SessionDetail,
  SessionsQuery,
  SessionsResponse,
  ShareAnalyticsQuery,
  ShareCreateInput,
  ShareCreated,
  ShareLink,
  ShareMetricsQuery,
  ShareUnlockResult,
  StatsResponse,
  StorageStatus,
  TwoFactorProof,
  TwoFactorRecoveryCodes,
  TwoFactorSetup,
  TwoFactorStatus,
  UpdateErrorStatusResponse,
  User,
  VitalsQuery,
  VitalsResponse,
  VisitorProfile,
  VisitorQuery,
  Webhook,
  WebhookCreateInput,
  WebhookSecret,
  WebhookTestResult,
  WebhookUpdateInput,
  Website,
  WebsiteInput,
  WebsiteWithStats,
} from './types'
import { t } from '../i18n'

/**
 * The backend requires this header on every mutating admin request (CSRF
 * protection) and ignores it on reads. Sending it unconditionally keeps the
 * fetch wrapper trivial.
 */
const CLIENT_HEADER = 'X-Trickle-Client'
const CLIENT_VALUE = 'dashboard'
/** Carries the short-lived unlock grant for password-protected share links. */
const SHARE_GRANT_HEADER = 'X-Trickle-Share-Grant'

/** Dispatched on every 401 so the app can drop its auth state and redirect. */
export const UNAUTHORIZED_EVENT = 'trickle:unauthorized'

export class ApiError extends Error {
  readonly status: number
  readonly code: string
  /** Seconds from a 429 `Retry-After` header, when present. */
  readonly retryAfter: number | null

  constructor(message: string, status: number, code = '', retryAfter: number | null = null) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.retryAfter = retryAfter
  }
}

type QueryPrimitive = string | number | boolean
type QueryValue = QueryPrimitive | null | undefined | QueryPrimitive[]
export type QueryParams = Record<string, QueryValue>

/** Builds a query string, repeating keys for array values (e.g. `filter`). */
function buildQuery(params: QueryParams): string {
  const search = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === null || value === '') continue
    if (Array.isArray(value)) {
      for (const item of value) {
        if (item === undefined || item === null || item === '') continue
        search.append(key, String(item))
      }
      continue
    }
    search.append(key, String(value))
  }
  const text = search.toString()
  return text ? `?${text}` : ''
}

interface RequestOptions {
  method?: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE'
  body?: unknown
  query?: QueryParams
  /** Extra request headers, e.g. the public share grant. */
  headers?: Record<string, string>
  /**
   * Public endpoints: do not send the dashboard CSRF header and do not dispatch
   * the global unauthorized event on 401 (a share password challenge or wrong
   * password must not sign an admin out).
   */
  public?: boolean
  /** Cancels the request, for example when the calling view unmounts. */
  signal?: AbortSignal
  /** Per-request timeout in milliseconds; defaults to DEFAULT_REQUEST_TIMEOUT. */
  timeoutMs?: number
}

/** Upper bound for one JSON API request, including reading the response body. */
export const DEFAULT_REQUEST_TIMEOUT = 30_000

interface ParsedError {
  message?: string
  code?: string
}

/** Reads `{ error: { code, message } }` without trusting the payload shape. */
function extractError(payload: unknown): ParsedError {
  if (typeof payload !== 'object' || payload === null) return {}
  const error = (payload as { error?: unknown }).error
  if (typeof error === 'string') return { message: error }
  if (typeof error !== 'object' || error === null) return {}
  const record = error as { message?: unknown; code?: unknown }
  return {
    message: typeof record.message === 'string' ? record.message : undefined,
    code: typeof record.code === 'string' ? record.code : undefined,
  }
}

async function toApiError(response: Response): Promise<ApiError> {
  let message = t('errors.httpStatus', { status: response.status })
  let code = String(response.status)
  try {
    const parsed = extractError(await response.json())
    if (parsed.message) message = parsed.message
    if (parsed.code) code = parsed.code
  } catch {
    // Non-JSON body (reverse proxy error page, empty 5xx); keep the HTTP text.
  }
  const retryAfterHeader = response.headers.get('Retry-After')
  const retryAfter = retryAfterHeader === null ? Number.NaN : Number(retryAfterHeader)
  return new ApiError(
    message,
    response.status,
    code,
    Number.isFinite(retryAfter) && retryAfter > 0 ? retryAfter : null,
  )
}

/** Builds the ApiError for a failed XHR upload from its response body. */
function uploadFailure(xhr: XMLHttpRequest): ApiError {
  let message = t('errors.httpStatus', { status: xhr.status })
  let code = String(xhr.status)
  try {
    const parsed = extractError(JSON.parse(xhr.responseText) as unknown)
    if (parsed.message) message = parsed.message
    if (parsed.code) code = parsed.code
  } catch {
    // Non-JSON body (reverse proxy error page); keep the HTTP text.
  }
  return new ApiError(message, xhr.status, code)
}

async function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const headers: Record<string, string> = {
    Accept: 'application/json',
    ...options.headers,
  }
  if (!options.public) headers[CLIENT_HEADER] = CLIENT_VALUE
  const init: RequestInit = {
    method: options.method ?? 'GET',
    credentials: 'same-origin',
    headers,
  }
  if (options.body !== undefined) {
    headers['Content-Type'] = 'application/json'
    init.body = JSON.stringify(options.body)
  }

  const controller = new AbortController()
  let timedOut = false
  const timeoutMs = options.timeoutMs ?? DEFAULT_REQUEST_TIMEOUT
  const timer =
    timeoutMs > 0
      ? setTimeout(() => {
          timedOut = true
          controller.abort()
        }, timeoutMs)
      : null
  const abortFromCaller = (): void => controller.abort()
  if (options.signal) {
    if (options.signal.aborted) controller.abort()
    else options.signal.addEventListener('abort', abortFromCaller, { once: true })
  }
  init.signal = controller.signal

  const abortedError = (): ApiError => {
    if (timedOut) return new ApiError(t('errors.timeout'), 0, 'timeout')
    if (controller.signal.aborted) return new ApiError(t('errors.requestCanceled'), 0, 'canceled')
    return new ApiError(t('errors.network'), 0, 'network')
  }

  try {
    let response: Response
    try {
      response = await fetch(path + buildQuery(options.query ?? {}), init)
    } catch {
      throw abortedError()
    }

    if (response.status === 401 && !options.public) {
      window.dispatchEvent(new Event(UNAUTHORIZED_EVENT))
    }
    if (!response.ok) throw await toApiError(response)
    if (response.status === 204) return undefined as T

    let text: string
    try {
      text = await response.text()
    } catch {
      throw abortedError()
    }
    if (!text) return undefined as T
    // Single trust boundary: docs/api.md is the frozen shape of every 2xx body.
    return JSON.parse(text) as T
  } finally {
    if (timer !== null) clearTimeout(timer)
    options.signal?.removeEventListener('abort', abortFromCaller)
  }
}

function sitePath(id: string, suffix = ''): string {
  return `/api/websites/${encodeURIComponent(id)}${suffix}`
}

function sharePath(token: string, suffix = ''): string {
  return `/api/public/share/${encodeURIComponent(token)}${suffix}`
}

function shareGrantHeaders(grant?: string): Record<string, string> | undefined {
  return grant ? { [SHARE_GRANT_HEADER]: grant } : undefined
}

function shareAnalyticsQuery(query: ShareAnalyticsQuery): QueryParams {
  return {
    startAt: query.startAt,
    endAt: query.endAt,
    unit: query.unit,
    compare: query.compare,
  }
}

function analyticsQuery(query: AnalyticsQuery): QueryParams {
  const filters = query.filters?.filter((filter) => filter.value !== '')
  return {
    startAt: query.startAt,
    endAt: query.endAt,
    unit: query.unit,
    compare: query.compare,
    match: query.match && query.match !== 'all' ? query.match : undefined,
    filter: filters?.length
      ? filters.map((filter) => `${filter.field}:${filter.op}:${filter.value}`)
      : undefined,
  }
}

export const api = {
  // -- auth ---------------------------------------------------------------
  authStatus(): Promise<AuthStatus> {
    return request<AuthStatus>('/api/auth/status')
  },
  login(username: string, password: string): Promise<LoginResponse | undefined> {
    return request<LoginResponse | undefined>('/api/auth/login', {
      method: 'POST',
      body: { username, password },
    })
  },
  loginTwoFactor(challenge: string, code: string): Promise<void> {
    return request<void>('/api/auth/login/2fa', {
      method: 'POST',
      body: { challenge, code },
    })
  },
  twoFactorStatus(): Promise<TwoFactorStatus> {
    return request<TwoFactorStatus>('/api/auth/2fa')
  },
  setupTwoFactor(currentPassword: string): Promise<TwoFactorSetup> {
    return request<TwoFactorSetup>('/api/auth/2fa/setup', {
      method: 'POST',
      body: { currentPassword },
    })
  },
  enableTwoFactor(code: string): Promise<TwoFactorRecoveryCodes> {
    return request<TwoFactorRecoveryCodes>('/api/auth/2fa/enable', {
      method: 'POST',
      body: { code },
    })
  },
  disableTwoFactor(proof: TwoFactorProof): Promise<void> {
    return request<void>('/api/auth/2fa/disable', { method: 'POST', body: proof })
  },
  regenerateRecoveryCodes(proof: TwoFactorProof): Promise<TwoFactorRecoveryCodes> {
    return request<TwoFactorRecoveryCodes>('/api/auth/2fa/recovery-codes', {
      method: 'POST',
      body: proof,
    })
  },
  logout(): Promise<void> {
    return request<void>('/api/auth/logout', { method: 'POST' })
  },
  /** Revokes every session of this account, including the current one. */
  logoutAll(): Promise<void> {
    return request<void>('/api/auth/logout-all', { method: 'POST' })
  },
  me(): Promise<User> {
    return request<User>('/api/auth/me')
  },
  updateUsername(username: string): Promise<User> {
    return request<User>('/api/auth/me', { method: 'PATCH', body: { username } })
  },
  changePassword(currentPassword: string, newPassword: string): Promise<void> {
    return request<void>('/api/auth/password', {
      method: 'POST',
      body: { currentPassword, newPassword },
    })
  },

  // -- read-only API tokens -----------------------------------------------
  async listTokens(): Promise<APIToken[]> {
    const response = await request<{ data: APIToken[] }>('/api/tokens')
    return response.data ?? []
  },
  createToken(input: APITokenInput): Promise<APITokenSecret> {
    return request<APITokenSecret>('/api/tokens', { method: 'POST', body: input })
  },
  rotateToken(id: string): Promise<APITokenSecret> {
    return request<APITokenSecret>(`/api/tokens/${encodeURIComponent(id)}/rotate`, {
      method: 'POST',
    })
  },
  revokeToken(id: string): Promise<void> {
    return request<void>(`/api/tokens/${encodeURIComponent(id)}`, { method: 'DELETE' })
  },

  // -- instance settings --------------------------------------------------
  geoipSettings(): Promise<GeoIPSettings> {
    return request<GeoIPSettings>('/api/settings/geoip')
  },
  updateGeoipSettings(input: GeoIPSettingsInput): Promise<GeoIPSettings> {
    return request<GeoIPSettings>('/api/settings/geoip', { method: 'PUT', body: input })
  },
  testGeoip(ip: string): Promise<GeoIPTestResult> {
    return request<GeoIPTestResult>('/api/settings/geoip/test', {
      method: 'POST',
      body: { ip },
    })
  },

  // -- storage and data retention -----------------------------------------
  storageStatus(): Promise<StorageStatus> {
    return request<StorageStatus>('/api/settings/system/storage')
  },
  pauseRetention(): Promise<StorageStatus> {
    return request<StorageStatus>('/api/settings/system/storage/pause', { method: 'POST' })
  },
  resumeRetention(): Promise<StorageStatus> {
    return request<StorageStatus>('/api/settings/system/storage/resume', { method: 'POST' })
  },

  // -- outbound webhooks --------------------------------------------------
  async listWebhooks(): Promise<Webhook[]> {
    const response = await request<{ data: Webhook[] }>('/api/settings/webhooks')
    return response.data ?? []
  },
  createWebhook(input: WebhookCreateInput): Promise<WebhookSecret> {
    return request<WebhookSecret>('/api/settings/webhooks', { method: 'POST', body: input })
  },
  updateWebhook(id: string, input: WebhookUpdateInput): Promise<Webhook> {
    return request<Webhook>(`/api/settings/webhooks/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: input,
    })
  },
  deleteWebhook(id: string): Promise<void> {
    return request<void>(`/api/settings/webhooks/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    })
  },
  rotateWebhookSecret(id: string): Promise<WebhookSecret> {
    return request<WebhookSecret>(
      `/api/settings/webhooks/${encodeURIComponent(id)}/rotate-secret`,
      { method: 'POST' },
    )
  },
  testWebhook(id: string): Promise<WebhookTestResult> {
    return request<WebhookTestResult>(`/api/settings/webhooks/${encodeURIComponent(id)}/test`, {
      method: 'POST',
      timeoutMs: 20_000,
    })
  },

  // -- local city database -------------------------------------------------
  geoipLocal(): Promise<GeoIPLocalStatus> {
    return request<GeoIPLocalStatus>('/api/settings/geoip/local')
  },
  /** Probes the newest published release end to end; `refresh` skips the cache. */
  checkGeoipLatest(refresh = false): Promise<GeoIPLocalStatus> {
    return request<GeoIPLocalStatus>(
      `/api/settings/geoip/local/latest${refresh ? '?refresh=1' : ''}`,
    )
  },
  updateGeoipLocalSource(urlTemplate: string): Promise<GeoIPLocalStatus> {
    return request<GeoIPLocalStatus>('/api/settings/geoip/local/source', {
      method: 'PUT',
      body: { urlTemplate },
    })
  },
  /** Starts a download; `force` re-downloads the release already mounted. */
  downloadGeoipLocal(month?: string, force = false): Promise<GeoIPLocalStatus> {
    return request<GeoIPLocalStatus>('/api/settings/geoip/local/download', {
      method: 'POST',
      body: { ...(month ? { month } : {}), ...(force ? { force: true } : {}) },
    })
  },
  removeGeoipLocal(): Promise<GeoIPLocalStatus> {
    return request<GeoIPLocalStatus>('/api/settings/geoip/local/remove', { method: 'POST' })
  },
  /**
   * Multipart upload of a local MaxMind file. `request()` only speaks JSON and
   * cannot report progress, so this uses XHR and forwards upload events.
   */
  uploadGeoipLocal(
    file: File,
    onProgress?: (loaded: number, total: number) => void,
    signal?: AbortSignal,
  ): Promise<GeoIPLocalStatus> {
    const body = new FormData()
    body.append('file', file)

    return new Promise<GeoIPLocalStatus>((resolve, reject) => {
      const xhr = new XMLHttpRequest()
      xhr.open('POST', '/api/settings/geoip/local/upload')
      xhr.setRequestHeader('Accept', 'application/json')
      xhr.setRequestHeader(CLIENT_HEADER, CLIENT_VALUE)
      xhr.upload.onprogress = (event) => {
        if (event.lengthComputable) onProgress?.(event.loaded, event.total)
      }
      xhr.onload = () => {
        if (xhr.status === 401) window.dispatchEvent(new Event(UNAUTHORIZED_EVENT))
        if (xhr.status >= 200 && xhr.status < 300) {
          try {
            const status = xhr.responseText
              ? (JSON.parse(xhr.responseText) as GeoIPLocalStatus)
              : (undefined as unknown as GeoIPLocalStatus)
            resolve(status)
          } catch {
            reject(new ApiError(t('errors.invalidResponse'), xhr.status, 'invalid_response'))
          }
          return
        }
        reject(uploadFailure(xhr))
      }
      xhr.onerror = () => reject(new ApiError(t('errors.network'), 0, 'network'))
      xhr.onabort = () => reject(new ApiError(t('errors.uploadCanceled'), 0, 'aborted'))
      signal?.addEventListener('abort', () => xhr.abort(), { once: true })
      xhr.send(body)
    })
  },

  // -- websites -----------------------------------------------------------
  async listWebsites(): Promise<WebsiteWithStats[]> {
    const response = await request<{ data: WebsiteWithStats[] }>('/api/websites')
    return response.data ?? []
  },
  createWebsite(input: WebsiteInput): Promise<Website> {
    return request<Website>('/api/websites', { method: 'POST', body: input })
  },
  getWebsite(id: string): Promise<Website> {
    return request<Website>(sitePath(id))
  },
  updateWebsite(id: string, input: Partial<WebsiteInput>): Promise<Website> {
    return request<Website>(sitePath(id), { method: 'PATCH', body: input })
  },
  deleteWebsite(id: string): Promise<void> {
    return request<void>(sitePath(id), { method: 'DELETE' })
  },
  resetWebsite(id: string): Promise<void> {
    return request<void>(sitePath(id, '/reset'), { method: 'POST' })
  },
  async listDeletedWebsites(): Promise<Website[]> {
    const response = await request<{ data: Website[] }>('/api/websites/deleted')
    return response.data ?? []
  },
  restoreWebsite(id: string): Promise<Website> {
    return request<Website>(sitePath(id, '/restore'), { method: 'POST' })
  },
  purgeWebsite(id: string): Promise<PurgeResult> {
    return request<PurgeResult>(sitePath(id, '/purge'), { method: 'POST' })
  },

  // -- read-only share links (management) ---------------------------------
  async listShares(id: string): Promise<ShareLink[]> {
    const response = await request<{ data: ShareLink[] }>(sitePath(id, '/shares'))
    return response.data ?? []
  },
  createShare(id: string, input: ShareCreateInput): Promise<ShareCreated> {
    return request<ShareCreated>(sitePath(id, '/shares'), { method: 'POST', body: input })
  },
  updateShare(
    id: string,
    shareId: string,
    input: { includeAnnotations: boolean },
  ): Promise<ShareLink> {
    return request<ShareLink>(sitePath(id, `/shares/${encodeURIComponent(shareId)}`), {
      method: 'PATCH',
      body: input,
    })
  },
  /** Issues a fresh URL; the previous one stops working immediately. */
  rotateShare(id: string, shareId: string): Promise<ShareCreated> {
    return request<ShareCreated>(sitePath(id, `/shares/${encodeURIComponent(shareId)}/rotate`), {
      method: 'POST',
    })
  },
  revokeShare(id: string, shareId: string): Promise<void> {
    return request<void>(sitePath(id, `/shares/${encodeURIComponent(shareId)}`), {
      method: 'DELETE',
    })
  },

  // -- public share endpoints (no dashboard session) -----------------------
  shareMeta(token: string, grant?: string): Promise<PublicShareMeta> {
    return request<PublicShareMeta>(sharePath(token), {
      public: true,
      headers: shareGrantHeaders(grant),
    })
  },
  unlockShare(token: string, password: string): Promise<ShareUnlockResult> {
    return request<ShareUnlockResult>(sharePath(token, '/unlock'), {
      method: 'POST',
      body: { password },
      public: true,
    })
  },
  shareStats(token: string, query: ShareAnalyticsQuery, grant?: string): Promise<StatsResponse> {
    return request<StatsResponse>(sharePath(token, '/stats'), {
      query: shareAnalyticsQuery(query),
      headers: shareGrantHeaders(grant),
      public: true,
    })
  },
  sharePageviews(
    token: string,
    query: ShareAnalyticsQuery,
    grant?: string,
  ): Promise<PageviewsResponse> {
    return request<PageviewsResponse>(sharePath(token, '/pageviews'), {
      query: shareAnalyticsQuery(query),
      headers: shareGrantHeaders(grant),
      public: true,
    })
  },
  shareMetrics(
    token: string,
    type: MetricType,
    query: ShareMetricsQuery,
    grant?: string,
  ): Promise<MetricsResponse> {
    return request<MetricsResponse>(sharePath(token, '/metrics'), {
      query: {
        ...shareAnalyticsQuery(query),
        type,
        limit: query.limit,
        offset: query.offset,
        search: query.search || undefined,
      },
      headers: shareGrantHeaders(grant),
      public: true,
    })
  },
  async shareAnnotations(
    token: string,
    query: ShareAnalyticsQuery,
    grant?: string,
  ): Promise<Annotation[]> {
    const response = await request<{ data: Annotation[] }>(sharePath(token, '/annotations'), {
      query: shareAnalyticsQuery(query),
      headers: shareGrantHeaders(grant),
      public: true,
    })
    return response.data ?? []
  },

  // -- saved segments -----------------------------------------------------
  async listSegments(websiteId: string): Promise<SavedSegment[]> {
    const response = await request<{ data: SavedSegment[] }>('/api/segments', {
      query: { websiteId },
    })
    return response.data ?? []
  },
  createSegment(input: SegmentCreateInput): Promise<SavedSegment> {
    return request<SavedSegment>('/api/segments', { method: 'POST', body: input })
  },
  updateSegment(id: string, input: SegmentUpdateInput): Promise<SavedSegment> {
    return request<SavedSegment>(`/api/segments/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: input,
    })
  },
  deleteSegment(id: string): Promise<void> {
    return request<void>(`/api/segments/${encodeURIComponent(id)}`, { method: 'DELETE' })
  },

  // -- timeline annotations ----------------------------------------------
  async listAnnotations(
    id: string,
    range?: { startAt?: number; endAt?: number },
  ): Promise<Annotation[]> {
    const response = await request<{ data: Annotation[] }>(sitePath(id, '/annotations'), {
      query: { startAt: range?.startAt, endAt: range?.endAt },
    })
    return response.data ?? []
  },
  createAnnotation(id: string, input: AnnotationInput): Promise<Annotation> {
    return request<Annotation>(sitePath(id, '/annotations'), { method: 'POST', body: input })
  },
  updateAnnotation(
    id: string,
    annotationId: string,
    input: AnnotationUpdateInput,
  ): Promise<Annotation> {
    return request<Annotation>(sitePath(id, `/annotations/${encodeURIComponent(annotationId)}`), {
      method: 'PATCH',
      body: input,
    })
  },
  deleteAnnotation(id: string, annotationId: string): Promise<void> {
    return request<void>(sitePath(id, `/annotations/${encodeURIComponent(annotationId)}`), {
      method: 'DELETE',
    })
  },

  // -- analytics ----------------------------------------------------------
  stats(id: string, query: AnalyticsQuery): Promise<StatsResponse> {
    return request<StatsResponse>(sitePath(id, '/stats'), { query: analyticsQuery(query) })
  },
  pageviews(id: string, query: AnalyticsQuery): Promise<PageviewsResponse> {
    return request<PageviewsResponse>(sitePath(id, '/pageviews'), { query: analyticsQuery(query) })
  },
  /** One request for the whole overview; see docs/api.md §3.9. */
  overview(id: string, query: OverviewQuery): Promise<OverviewResponse> {
    return request<OverviewResponse>(sitePath(id, '/overview'), {
      query: { ...analyticsQuery(query), search: query.search || undefined },
    })
  },
  metrics(id: string, type: MetricType, query: MetricsQuery): Promise<MetricsResponse> {
    return request<MetricsResponse>(sitePath(id, '/metrics'), {
      query: {
        ...analyticsQuery(query),
        type,
        limit: query.limit,
        offset: query.offset,
        search: query.search || undefined,
      },
    })
  },
  vitals(id: string, query: VitalsQuery): Promise<VitalsResponse> {
    return request<VitalsResponse>(sitePath(id, '/vitals'), {
      query: {
        ...analyticsQuery(query),
        limit: query.limit,
        minSamples: query.minSamples,
        search: query.search || undefined,
      },
    })
  },
  aiTraffic(id: string, query: AITrafficQuery): Promise<AITrafficResponse> {
    return request<AITrafficResponse>(sitePath(id, '/ai'), {
      query: {
        ...analyticsQuery(query),
        limit: query.limit,
      },
    })
  },
  events(id: string, query: EventsQuery): Promise<EventsResponse> {
    return request<EventsResponse>(sitePath(id, '/events'), {
      query: {
        ...analyticsQuery(query),
        page: query.page,
        pageSize: query.pageSize,
        cursor: query.cursor || undefined,
        event: query.event || undefined,
        search: query.search || undefined,
      },
    })
  },
  eventProperties(
    id: string,
    query: AnalyticsQuery & { event: string; limit?: number },
  ): Promise<EventPropertiesResponse> {
    return request<EventPropertiesResponse>(sitePath(id, '/properties'), {
      query: {
        ...analyticsQuery(query),
        event: query.event,
        limit: query.limit,
      },
    })
  },
  propertyAnalysis(id: string, query: PropertyAnalysisQuery): Promise<PropertyAnalysisResponse> {
    return request<PropertyAnalysisResponse>(sitePath(id, '/properties/analysis'), {
      query: {
        ...analyticsQuery(query),
        event: query.event,
        key: query.key,
        limit: query.limit,
      },
    })
  },
  sessions(id: string, query: SessionsQuery): Promise<SessionsResponse> {
    return request<SessionsResponse>(sitePath(id, '/sessions'), {
      query: {
        ...analyticsQuery(query),
        page: query.page,
        pageSize: query.pageSize,
        cursor: query.cursor || undefined,
        search: query.search || undefined,
      },
    })
  },
  visitorProfile(id: string, query: VisitorQuery): Promise<VisitorProfile> {
    return request<VisitorProfile>(sitePath(id, '/visitors'), {
      query: {
        ...analyticsQuery(query),
        distinctId: query.distinctId,
        page: query.page,
        pageSize: query.pageSize,
        timelinePage: query.timelinePage,
        timelinePageSize: query.timelinePageSize,
      },
    })
  },
  errors(id: string, query: ErrorsQuery): Promise<ErrorsResponse> {
    return request<ErrorsResponse>(sitePath(id, '/errors'), {
      query: {
        ...analyticsQuery(query),
        fingerprint: query.fingerprint || undefined,
        release: query.release || undefined,
        page: query.page || undefined,
        browser: query.browser || undefined,
        environment: query.environment || undefined,
        status: query.status || undefined,
        search: query.search || undefined,
        limit: query.limit,
        offset: query.offset,
      },
    })
  },
  errorDetail(
    id: string,
    fingerprint: string,
    query: AnalyticsQuery,
  ): Promise<ErrorDetailResponse> {
    return request<ErrorDetailResponse>(
      sitePath(id, `/errors/${encodeURIComponent(fingerprint)}`),
      { query: analyticsQuery(query) },
    )
  },
  updateErrorStatus(
    id: string,
    fingerprint: string,
    status: ErrorStatus,
  ): Promise<UpdateErrorStatusResponse> {
    return request<UpdateErrorStatusResponse>(
      sitePath(id, `/errors/${encodeURIComponent(fingerprint)}`),
      { method: 'PATCH', body: { status } },
    )
  },
  async listFilterRules(websiteId: string): Promise<FilterRule[]> {
    const response = await request<{ data: FilterRule[] }>('/api/filter-rules', {
      query: { websiteId },
    })
    return response.data ?? []
  },
  createFilterRule(input: FilterRuleCreateInput): Promise<FilterRule> {
    return request<FilterRule>('/api/filter-rules', { method: 'POST', body: input })
  },
  updateFilterRule(id: string, input: FilterRuleUpdateInput): Promise<FilterRule> {
    return request<FilterRule>(`/api/filter-rules/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: input,
    })
  },
  deleteFilterRule(id: string): Promise<void> {
    return request<void>(`/api/filter-rules/${encodeURIComponent(id)}`, { method: 'DELETE' })
  },
  previewFilterRule(input: FilterRulePreviewInput): Promise<FilterRulePreview> {
    return request<FilterRulePreview>('/api/filter-rules/preview', {
      method: 'POST',
      body: input,
    })
  },
  sessionDetail(id: string, sessionId: string): Promise<SessionDetail> {
    return request<SessionDetail>(sitePath(id, `/sessions/${encodeURIComponent(sessionId)}`))
  },
  /** Deletes one session and its events, errors, and visit attribution (admin). */
  deleteSession(id: string, sessionId: string): Promise<SessionDeleteResult> {
    return request<SessionDeleteResult>(
      sitePath(id, `/sessions/${encodeURIComponent(sessionId)}`),
      {
        method: 'DELETE',
      },
    )
  },
  realtime(id: string, minutes = 5, signal?: AbortSignal): Promise<RealtimeResponse> {
    return request<RealtimeResponse>(sitePath(id, '/realtime'), { query: { minutes }, signal })
  },

  /** Normal `<a href>` target for the CSV export (not a fetch). */
  exportPath(
    id: string,
    query: AnalyticsQuery,
    type: 'all' | 'pageview' | 'custom' | 'performance' = 'all',
  ): string {
    return sitePath(id, '/export') + buildQuery({ ...analyticsQuery(query), type })
  },

  /**
   * Normal `<a href>` target for the aggregate CSV export. The overview report
   * honours `compare`; the metrics report needs the active dimension `type`.
   */
  aggregateExportPath(id: string, query: AggregateExportQuery): string {
    const { report, type, search, ...analytics } = query
    return (
      sitePath(id, '/export/aggregate') +
      buildQuery({
        ...analyticsQuery(analytics),
        search: search || undefined,
        report,
        type: report === 'metrics' ? type : undefined,
      })
    )
  },
}
