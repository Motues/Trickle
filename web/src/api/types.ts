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
  /** True until a generated first-run password has been replaced. */
  mustChangePassword: boolean
  createdAt: number
  updatedAt: number
}

export interface AuthStatus {
  authenticated: boolean
  hasUsers: boolean
  user?: User
}

export interface LoginResponse {
  twoFactorRequired: boolean
  challenge?: string
}

export interface TwoFactorStatus {
  enabled: boolean
  /** True after setup started but before the first code was confirmed. */
  pending: boolean
  recoveryCodesRemaining: number
}

export interface TwoFactorSetup {
  secret: string
  otpauthUri: string
  /** Data URL containing the QR SVG. */
  qrCode: string
}

export interface TwoFactorRecoveryCodes {
  recoveryCodes: string[]
}

export interface TwoFactorProof {
  currentPassword?: string
  code?: string
}

export interface Website {
  id: string
  name: string
  domain: string
  timezone: string
  createdAt: number
  updatedAt: number
  /** Unix seconds when the website was soft-deleted; absent while live. */
  deletedAt?: number | null
}

export interface PurgeResult {
  eventsDeleted: number
  sessionsDeleted: number
  tokensDeleted: number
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
  /** True when the operator confirmed plaintext HTTP lookups (ip-api.com). */
  allowInsecure: boolean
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
  /** Required for providers whose endpoint is plaintext HTTP (ip-api.com). */
  allowInsecure?: boolean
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
  /** Window used for comparison, present when compare=prev|yoy. */
  comparisonRange?: RangeInfo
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
  /** Previous equal-length period when compare=prev was requested. */
  comparison?: PageviewsResponse | null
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
  | 'gclid'
  | 'fbclid'
  | 'msclkid'
  | 'ttclid'
  | 'li_fat_id'
  | 'twclid'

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
  /** Per-bucket series feeding the KPI sparklines; optional for older servers. */
  kpiSeries?: KpiSeriesPoint[]
}

/** One bucket of the KPI sparkline series (unix milliseconds for `t`). */
export interface KpiSeriesPoint {
  t: number
  pageviews: number
  visitors: number
  visits: number
  bounces: number
  /** Total visit time in seconds for the bucket. */
  totaltime: number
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
  gclid: string
  fbclid: string
  msclkid: string
  ttclid: string
  li_fat_id: string
  twclid: string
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
  /** Opaque keyset cursor for the next page, absent on the last page. */
  nextCursor?: string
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
  /** Opaque keyset cursor for the next page, absent on the last page. */
  nextCursor?: string
  range: RangeInfo
}

/** Aggregated activity for one identified visitor within the active range. */
export interface VisitorTotals {
  sessions: number
  visits: number
  pageviews: number
  events: number
  /** unix seconds */
  firstSeen: number
  /** unix seconds */
  lastSeen: number
}

/** Cross-session profile for one website-scoped distinct ID. */
export interface VisitorProfile {
  distinctId: string
  range: RangeInfo
  totals: VisitorTotals
  sessions: SessionRow[]
  sessionPage: number
  sessionPageSize: number
  sessionTotal: number
  timeline: EventRecord[]
  timelinePage: number
  timelinePageSize: number
  timelineTotal: number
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

/** One row of an AI traffic breakdown. Share is the share of AI visits (0..1). */
export interface AIBreakdown {
  value: string
  visits: number
  visitors: number
  share: number
}

export interface AITrafficTotals {
  aiVisitors: number
  aiVisits: number
  allVisits: number
  aiBounces: number
  aiTotalTime: number
  /** AI visits / all visits, 0..1. */
  shareOfVisits: number
  /** AI bounces / AI visits, 0..1. */
  bounceRate: number
  /** Average seconds per AI visit. */
  avgDuration: number
}

export interface AISeriesPoint {
  t: number
  visits: number
  allVisits: number
}

export interface AITrafficResponse {
  range: RangeInfo
  totals: AITrafficTotals
  series: AISeriesPoint[]
  providers: AIBreakdown[]
  entryPages: AIBreakdown[]
  channels: AIBreakdown[]
  detections: AIBreakdown[]
}

export interface AITrafficQuery extends AnalyticsQuery {
  limit?: number
}

/** The filter field whitelist from docs/api.md §3. */
export type FilterField =
  | 'path'
  | 'entry_page'
  | 'exit_page'
  | 'query'
  | 'title'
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
  | 'gclid'
  | 'fbclid'
  | 'msclkid'
  | 'ttclid'
  | 'li_fat_id'
  | 'twclid'
  | 'distinct_id'
  | 'ai_provider'
  | 'ai_channel'
  | 'ai_detection'
  | `prop.${string}`
  | `sprop.${string}`

export type FilterOp = 'eq' | 'neq' | 'contains' | 'not_contains' | 'in'

/** How filter conditions combine: all=AND (legacy default), any=OR. */
export type FilterMatch = 'all' | 'any'

export interface Filter {
  field: FilterField
  op: FilterOp
  value: string
}

/**
 * Common analytics query parameters (`startAt` / `endAt` / `unit` / `filter` /
 * `compare`). Every analytics endpoint accepts them.
 */
/** Comparison window: previous period or the same period last year. */
export type CompareMode = 'prev' | 'yoy'

export interface AnalyticsQuery {
  startAt: number
  endAt: number
  unit?: Unit
  filters?: Filter[]
  match?: FilterMatch
  compare?: CompareMode
}

export interface MetricsQuery extends AnalyticsQuery {
  limit?: number
  offset?: number
  search?: string
}

export interface OverviewQuery extends AnalyticsQuery {
  search?: string
}

/** Which aggregate table the CSV export renders. */
export type AggregateReport = 'overview' | 'metrics'

/**
 * Query for `GET /api/websites/{id}/export/aggregate`. `type` selects the
 * metric dimension and is required when `report` is `metrics`; `compare` is
 * only meaningful for the overview report.
 */
export interface AggregateExportQuery extends AnalyticsQuery {
  report: AggregateReport
  type?: MetricType
  search?: string
}

export interface EventsQuery extends AnalyticsQuery {
  page?: number
  pageSize?: number
  cursor?: string
  search?: string
  event?: string
}

export interface PropertyValue {
  value: string
  count: number
  visitors: number
}

export interface PropertyKey {
  key: string
  count: number
  visitors: number
  values: PropertyValue[]
}

export interface EventPropertiesResponse {
  event: string
  keys: PropertyKey[]
}

/** Collapsed value type of one event property key. */
export type PropertyType =
  'string' | 'number' | 'boolean' | 'date' | 'array' | 'object' | 'mixed' | 'unknown'

export interface PropertyOther {
  count: number
  visitors: number
}

/** Numeric summary; present only when at least one numeric sample exists. */
export interface PropertyNumeric {
  min: number
  max: number
  avg: number
  sum: number
  samples: number
  nonNumeric: number
}

export interface PropertySeriesPoint {
  /** Bucket start in Unix milliseconds. */
  t: number
  count: number
}

/** Detailed analysis of one property key of one custom event. */
export interface PropertyAnalysisResponse {
  event: string
  key: string
  /** Events that carry the key. */
  count: number
  /** Distinct sessions that carry the key. */
  visitors: number
  type: PropertyType
  /** Raw SQLite/JSON type counts, e.g. text, integer, true, array. */
  typeCounts: Record<string, number>
  values: PropertyValue[]
  other: PropertyOther
  numeric?: PropertyNumeric
  series: PropertySeriesPoint[]
  unit: Unit
  range: RangeInfo
}

export interface PropertyAnalysisQuery extends AnalyticsQuery {
  event: string
  key: string
  limit?: number
}

export interface SessionsQuery extends AnalyticsQuery {
  page?: number
  pageSize?: number
  cursor?: string
  search?: string
}

/** Result of deleting one session and its dependent rows. */
export interface SessionDeleteResult {
  eventsDeleted: number
  errorsDeleted: number
  visitSourcesDeleted: number
  errorIssuesDeleted: number
}

export interface VisitorQuery extends AnalyticsQuery {
  distinctId: string
  page?: number
  pageSize?: number
  timelinePage?: number
  timelinePageSize?: number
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
  /** How fixed filters combine. */
  match: FilterMatch
  /** Whether website annotations are shown on the public share. */
  includeAnnotations: boolean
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
  match?: FilterMatch
  includeAnnotations?: boolean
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
  match: FilterMatch
  includeAnnotations: boolean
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
  compare?: CompareMode
}

export interface ShareMetricsQuery extends ShareAnalyticsQuery {
  limit?: number
  offset?: number
  search?: string
}

// -- saved segments ----------------------------------------------------------

/** A named filter set, either site-scoped (websiteId) or global (null). */
export interface SavedSegment {
  id: string
  /** null for a global segment. */
  websiteId: string | null
  name: string
  /** Canonical field:op:value conditions. */
  filters: string[]
  /** How the filters combine. */
  match: FilterMatch
  /** Unix milliseconds. */
  createdAt: number
  /** Unix milliseconds. */
  updatedAt: number
}

export interface SegmentCreateInput {
  name: string
  websiteId?: string
  filters: string[]
  match?: FilterMatch
}

export interface SegmentUpdateInput {
  name?: string
  filters?: string[]
  match?: FilterMatch
}

// -- timeline annotations ----------------------------------------------------

export type AnnotationCategory = 'deployment' | 'release' | 'marketing' | 'other'

export interface Annotation {
  id: string
  websiteId: string
  title: string
  description: string
  category: AnnotationCategory
  /** Unix milliseconds. */
  at: number
  /** Unix milliseconds. */
  createdAt: number
  /** Unix milliseconds. */
  updatedAt: number
}

export interface AnnotationInput {
  title: string
  description?: string
  category?: AnnotationCategory
  /** Unix milliseconds. */
  at: number
}

export interface AnnotationUpdateInput {
  title?: string
  description?: string
  category?: AnnotationCategory
  /** Unix milliseconds. */
  at?: number
}

// -- outbound webhooks -------------------------------------------------------

export type WebhookEvent =
  | 'summary.daily'
  | 'summary.weekly'
  | 'alert.write_failure'
  | 'alert.geoip_failure'
  | 'alert.disk'
  | 'alert.database'
  | 'traffic.spike'

export interface Webhook {
  id: string
  name: string
  url: string
  events: WebhookEvent[]
  enabled: boolean
  maxRetries: number
  timeoutSeconds: number
  hasSecret: boolean
  /** Unix milliseconds; null when never delivered. */
  lastDeliveryAt: number | null
  lastDeliveryStatus: number | null
  lastDeliveryError: string
  /** Unix milliseconds. */
  createdAt: number
  /** Unix milliseconds. */
  updatedAt: number
}

/** Creation/rotation response: the plaintext signing secret is shown once. */
export interface WebhookSecret extends Webhook {
  secret: string
}

export interface WebhookCreateInput {
  name: string
  url: string
  secret?: string
  events: WebhookEvent[]
  enabled?: boolean
  maxRetries?: number
  timeoutSeconds?: number
}

export interface WebhookUpdateInput {
  name?: string
  url?: string
  events?: WebhookEvent[]
  enabled?: boolean
  maxRetries?: number
  timeoutSeconds?: number
}

export interface WebhookTestResult {
  ok: boolean
  statusCode: number
  attempts: number
  error?: string
  durationMs: number
}

// -- browser error monitoring ------------------------------------------------

export interface ErrorTrendPoint {
  /** Unix milliseconds bucket start. */
  t: number
  count: number
}

export interface ErrorDimension {
  value: string
  count: number
  sessions: number
}

export interface ErrorGroup {
  fingerprint: string
  name: string
  message: string
  status: ErrorStatus
  release: string
  page: string
  count: number
  sessions: number
  /** Unix milliseconds. */
  firstSeen: number
  /** Unix milliseconds. */
  lastSeen: number
}

export interface ErrorsResponse {
  range: RangeInfo
  total: number
  sessions: number
  groups: ErrorGroup[]
  series: ErrorTrendPoint[]
  releases: ErrorDimension[]
  pages: ErrorDimension[]
  browsers: ErrorDimension[]
  environments: ErrorDimension[]
}

export interface ErrorOccurrence {
  id: number
  sessionId: string
  /** Unix milliseconds. */
  createdAt: number
  page: string
  release: string
  environment: string
  browser: string
  os: string
  device: string
  country: string
  message: string
  stack: string
  handled: boolean
  tags: string
}

export interface ErrorDetailResponse {
  range: RangeInfo
  group: ErrorGroup
  series: ErrorTrendPoint[]
  occurrences: ErrorOccurrence[]
}

export interface ErrorsQuery extends AnalyticsQuery {
  fingerprint?: string
  release?: string
  page?: string
  browser?: string
  environment?: string
  status?: ErrorStatus | ''
  search?: string
  limit?: number
  offset?: number
}

export type ErrorStatus = 'unresolved' | 'resolved' | 'ignored'

export interface UpdateErrorStatusResponse {
  fingerprint: string
  status: ErrorStatus
  /** Unix milliseconds. */
  updatedAt: number
}

// -- traffic filter rules ----------------------------------------------------

export type FilterRuleType = 'ip' | 'path_prefix' | 'country' | 'user_agent'
export type FilterRuleAction = 'exclude' | 'include'

export interface FilterRule {
  id: string
  /** null marks an explicitly global rule. */
  websiteId: string | null
  name: string
  type: FilterRuleType
  value: string
  action: FilterRuleAction
  priority: number
  enabled: boolean
  /** Unix milliseconds. */
  createdAt: number
  /** Unix milliseconds. */
  updatedAt: number
}

export interface FilterRuleCreateInput {
  websiteId?: string
  name: string
  type: FilterRuleType
  value: string
  action?: FilterRuleAction
  priority?: number
  enabled?: boolean
}

export interface FilterRuleUpdateInput {
  name?: string
  type?: FilterRuleType
  value?: string
  action?: FilterRuleAction
  priority?: number
  enabled?: boolean
}

export interface FilterRulePreviewInput {
  websiteId: string
  name?: string
  type: FilterRuleType
  value: string
  action?: FilterRuleAction
  startAt?: number
  endAt?: number
}

export interface FilterRulePreview {
  supported: boolean
  matched: number
  reason?: string
  startAt: number
  endAt: number
}
