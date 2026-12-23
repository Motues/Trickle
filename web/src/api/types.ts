/**
 * Types mirroring the frozen HTTP contract in docs/api.md.
 *
 * Time units are intentionally *not* normalised here:
 *  - event / session `createdAt` / `lastAt` are unix SECONDS;
 *  - every range boundary and every series bucket `t` is unix MILLISECONDS.
 * Formatting helpers in `lib/format.ts` expect milliseconds unless the name says
 * otherwise (`formatEventTime` takes the raw seconds value).
 */

export type Unit = 'hour' | 'day' | 'week' | 'month'

export interface User {
  id: string
  username: string
  role: string
  createdAt: number
  updatedAt: number
}

export interface AuthStatus {
  authenticated: boolean
  hasUsers: boolean
  user?: User
}

export interface Website {
  id: string
  name: string
  domain: string
  timezone: string
  createdAt: number
  updatedAt: number
}

export interface WebsiteWithStats extends Website {
  pageviews: number
  visitors: number
}

export interface WebsiteInput {
  name: string
  domain?: string
  timezone?: string
}

export type GeoIPProvider = 'local' | 'ipinfo' | 'ipapi'

/** Instance-wide geolocation configuration. Secrets are never returned. */
export interface GeoIPSettings {
  provider: GeoIPProvider
  tokenConfigured: boolean
  tokenHint: string
  /** "embedded" (country only), "file" (MaxMind file mounted by env), "managed" (downloaded here) or "none". */
  localSource: string
  localCityAvailable: boolean
  updatedAt: number
}

export interface GeoIPSettingsInput {
  provider: GeoIPProvider
  /** Empty or omitted keeps the stored token. */
  token?: string
  clearToken?: boolean
}

export interface GeoIPTestResult {
  ip: string
  country: string
  region: string
  city: string
  /** "local", "ipinfo" or "ipapi". */
  source: string
  latencyMs: number
}

export type GeoIPDownloadState = 'idle' | 'downloading' | 'validating' | 'ready' | 'failed'

/** Progress of the managed city-database download job. */
export interface GeoIPDownloadProgress {
  state: GeoIPDownloadState
  /** YYYY-MM of the release being downloaded, empty when idle. */
  month: string
  downloadedBytes: number
  /** 0 when the server did not announce a length. */
  totalBytes: number
  /** unix seconds, 0 when unknown */
  startedAt: number
  /** unix seconds, 0 when unknown */
  finishedAt: number
  error: string
}

/** A partially downloaded archive that a retry continues. */
export interface GeoIPResumeState {
  /** YYYY-MM of the release the partial file belongs to. */
  month: string
  /** Bytes already on disk. */
  bytes: number
  /** Announced archive size; 0 when the server did not say. */
  totalBytes: number
}

/** State of the local (offline) geolocation database. */
export interface GeoIPLocalStatus {
  /** "embedded" (compiled-in countries), "file" (TRICKLE_GEOIP_DB), "managed" (downloaded) or "none". */
  source: string
  /** True when the active database came from the settings page and can be removed. */
  managed: boolean
  path: string
  cityAvailable: boolean
  databaseType: string
  /** Database build time, unix seconds; 0 when unknown. */
  buildTime: number
  sizeBytes: number
  /** Active download template, with the {month} placeholder. */
  urlTemplate: string
  defaultUrlTemplate: string
  /** Release month of the managed database; empty when uploaded or unmanaged. */
  installedMonth: string
  /** Newest published release found by the last check. */
  latestMonth: string
  /** Unix seconds of the last check; 0 when never checked. */
  latestCheckedAt: number
  /** Why the last check failed, when it did. */
  latestError?: string
  /** True when a newer release than the installed one exists. */
  updateAvailable: boolean
  /** Interrupted download that a retry continues instead of starting over. */
  resume?: GeoIPResumeState
  download: GeoIPDownloadProgress
}

/** Storage usage and automatic retention state from `GET /api/settings/system/storage`. */
export interface StorageStatus {
  retentionDays: number
  enabled: boolean
  intervalSeconds: number
  batchSize: number
  vacuumThreshold: number
  databaseBytes: number
  walBytes: number
  totalBytes: number
  events: number
  sessions: number
  /** unix seconds, 0 when there are no events */
  oldestEventAt: number
  /** unix seconds, 0 when there are no events */
  newestEventAt: number
  running: boolean
  paused: boolean
  /** unix seconds, 0 when cleanup has never run */
  lastCleanupAt: number
  lastCleanupDurationMs: number
  lastCleanupEvents: number
  lastCleanupSessions: number
  lastCleanupError?: string
  totalEventsDeleted: number
  totalSessionsDeleted: number
  /** unix seconds, 0 when VACUUM has never run */
  lastVacuumAt: number
  vacuumCount: number
}

export interface RangeInfo {
  startAt: number
  endAt: number
  unit: Unit
  timezone: string
}

export interface StatsTotals {
  pageviews: number
  visitors: number
  visits: number
  bounces: number
  totaltime: number
}

export interface StatsResponse extends StatsTotals {
  comparison: StatsTotals | null
  range: RangeInfo
}

export interface SeriesPoint {
  t: number
  pageviews: number
  sessions: number
}

export interface PageviewsResponse {
  unit: Unit
  series: SeriesPoint[]
  range: RangeInfo
}

export type MetricType =
  | 'path'
  | 'entry'
  | 'exit'
  | 'referrer'
  | 'channel'
  | 'country'
  | 'region'
  | 'city'
  | 'browser'
  | 'os'
  | 'device'
  | 'screen'
  | 'language'
  | 'hostname'
  | 'event'
  | 'tag'
  | 'utm_source'
  | 'utm_medium'
  | 'utm_campaign'
  | 'utm_content'
  | 'utm_term'

export interface MetricValue {
  value: string
  count: number
  visitors: number
}

export interface MetricsResponse {
  type: MetricType
  values: MetricValue[]
}

/**
 * The dashboard overview payload: every section matches the dedicated endpoint
 * for the same query. `metrics` holds top-10 values per overview dimension;
 * `countries` is the complete list (up to 100) used by the map, and the country
 * card reuses its top ten instead of querying again.
 */
export interface OverviewResponse {
  stats: StatsResponse
  pageviews: PageviewsResponse
  metrics: Partial<Record<MetricType, MetricValue[]>>
  countries: MetricValue[]
}

export interface EventRecord {
  id: number
  websiteId: string
  sessionId: string
  visitId: string
  /** unix seconds */
  createdAt: number
  eventType: number
  urlPath: string
  urlQuery: string
  pageTitle: string
  hostname: string
  referrerPath: string
  referrerDomain: string
  utmSource: string
  utmMedium: string
  utmCampaign: string
  utmContent: string
  utmTerm: string
  eventName: string
  tag: string
  props: string
  lcp: number | null
  inp: number | null
  cls: number | null
  fcp: number | null
  ttfb: number | null
}

export interface EventsResponse {
  data: EventRecord[]
  page: number
  pageSize: number
  total: number
  range: RangeInfo
}

export interface SessionRow {
  id: string
  browser: string
  os: string
  device: string
  screen: string
  language: string
  country: string
  region: string
  city: string
  distinctId: string
  props: string
  /** unix seconds */
  createdAt: number
  /** unix seconds */
  lastAt: number
  pageviews: number
  events: number
  visits: number
  duration: number
}

export interface SessionsResponse {
  data: SessionRow[]
  page: number
  pageSize: number
  total: number
  range: RangeInfo
}

export interface SessionEntity {
  id: string
  websiteId: string
  browser: string
  os: string
  device: string
  screen: string
  language: string
  country: string
  region: string
  city: string
  distinctId: string
  props: string
  /** unix seconds */
  createdAt: number
}

export interface VisitRecord {
  id: string
  /** unix seconds */
  startAt: number
  /** unix seconds */
  endAt: number
  pageviews: number
  events: number
  entry: string
  exit: string
}

export interface SessionDetail {
  session: SessionEntity
  visits: VisitRecord[]
  /** ascending by createdAt, at most 1000 */
  events: EventRecord[]
}

export interface RealtimeResponse {
  visitors: number
  pageviews: number
  series: SeriesPoint[]
  pages: MetricValue[]
  referrers: MetricValue[]
  countries: MetricValue[]
  /** unix milliseconds */
  updatedAt: number
}

/** One Core Web Vitals metric; also the JSON/event column name. */
export type VitalMetric = 'lcp' | 'inp' | 'cls' | 'fcp' | 'ttfb'

export type VitalRating = 'good' | 'needs-improvement' | 'poor'

/**
 * p75 and its independent sample count. Both p75 and rating are null when the
 * metric has no non-null samples.
 */
export interface VitalStat {
  p75: number | null
  samples: number
  rating: VitalRating | null
}

export interface VitalMetrics {
  lcp: VitalStat
  inp: VitalStat
  cls: VitalStat
  fcp: VitalStat
  ttfb: VitalStat
}

/** One row of a page, device, or browser breakdown. */
export interface VitalGroup {
  value: string
  /** Performance events with at least one non-null metric. */
  samples: number
  metrics: VitalMetrics
}

export interface VitalsResponse {
  range: RangeInfo
  overall: VitalMetrics
  pages: VitalGroup[]
  devices: VitalGroup[]
  browsers: VitalGroup[]
}

/** The filter field whitelist from docs/api.md §3. */
export type FilterField =
  | 'path'
  | 'referrer'
  | 'channel'
  | 'country'
  | 'region'
  | 'city'
  | 'browser'
  | 'os'
  | 'device'
  | 'screen'
  | 'language'
  | 'hostname'
  | 'event'
  | 'tag'
  | 'utm_source'
  | 'utm_medium'
  | 'utm_campaign'
  | 'utm_content'
  | 'utm_term'

export type FilterOp = 'eq' | 'neq' | 'contains' | 'in'

export interface Filter {
  field: FilterField
  op: FilterOp
  value: string
}

/**
 * Common analytics query parameters (`startAt` / `endAt` / `unit` / `filter` /
 * `compare`). Every analytics endpoint accepts them.
 */
export interface AnalyticsQuery {
  startAt: number
  endAt: number
  unit?: Unit
  filters?: Filter[]
  compare?: boolean
}

export interface MetricsQuery extends AnalyticsQuery {
  limit?: number
  offset?: number
  search?: string
}

export interface OverviewQuery extends AnalyticsQuery {
  search?: string
}

export interface EventsQuery extends AnalyticsQuery {
  page?: number
  pageSize?: number
  search?: string
  event?: string
}

export interface SessionsQuery extends AnalyticsQuery {
  page?: number
  pageSize?: number
  search?: string
}

// -- read-only API tokens ----------------------------------------------------

/** `today` follows the website timezone; the others are rolling windows. */
export type BadgeMetric = 'pageviews' | 'visitors'
export type BadgePeriod = 'today' | '24h' | '7d' | '30d'

/** Token metadata. The plaintext and its hash are never part of this shape. */
export interface APIToken {
  id: string
  name: string
  /** Non-reversible display prefix, e.g. `trickle_ro_AbCdEf`. */
  prefix: string
  /** Empty string means every website; otherwise one website ID. */
  websiteId: string
  /** unix seconds */
  createdAt: number
  /** unix seconds */
  lastUsedAt: number | null
  /** unix seconds */
  expiresAt: number | null
  /** unix seconds */
  revokedAt: number | null
}

export interface APITokenInput {
  name: string
  websiteId?: string
  /** unix seconds; omitted means the token never expires. */
  expiresAt?: number
}

/** Creation and rotation responses carry the plaintext token exactly once. */
export interface APITokenSecret extends APIToken {
  token: string
}

export interface VitalsQuery extends AnalyticsQuery {
  /** Number of pages returned (API default 10, max 50). */
  limit?: number
  /** Minimum performance samples for a page to be listed (API default 5). */
  minSamples?: number
  search?: string
}

// -- read-only share links ---------------------------------------------------

/** Management view of a share link. Secrets (token, hashes) are never returned. */
export interface ShareLink {
  id: string
  name: string
  /** Display-only prefix of the public token. */
  prefix: string
  /** Canonical field:op:value filters enforced on every public query. */
  filters: string[]
  /** Unix milliseconds; null means never expires. */
  expiresAt: number | null
  hasPassword: boolean
  /** Unix milliseconds. */
  createdAt: number
  /** Unix milliseconds; null when never used. */
  lastUsedAt: number | null
  /** Unix milliseconds; null while active. */
  revokedAt: number | null
}

export interface ShareCreateInput {
  name: string
  filters?: string[]
  /** Unix milliseconds in the future. */
  expiresAt?: number
  /** Optional password (at least 8 bytes). */
  password?: string
}

/** Create/rotate response: the full URL and token are returned exactly once. */
export interface ShareCreated extends ShareLink {
  token: string
  link: string
}

/** Minimal metadata exposed by a public share link. */
export interface PublicShareMeta {
  websiteName: string
  timezone: string
  filters: string[]
  hasPassword: boolean
  /** Unix milliseconds; null means never expires. */
  expiresAt: number | null
}

export interface ShareUnlockResult {
  /** Short-lived HMAC grant sent as the grant header on public requests. */
  grant: string
  /** Unix milliseconds. */
  expiresAt: number
}

/** Public share queries carry time controls only; filters are fixed server-side. */
export interface ShareAnalyticsQuery {
  startAt: number
  endAt: number
  unit?: Unit
  compare?: boolean
}

export interface ShareMetricsQuery extends ShareAnalyticsQuery {
  limit?: number
  offset?: number
  search?: string
}
