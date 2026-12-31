import type { Filter, FilterField, MetricType } from '../api/types'
import type { MessageKey } from '../i18n'
import { t } from '../i18n'
import { isFilterableValue } from './metrics'
import { parseShareFilters } from './share'

/** Rows requested per page. The metrics API caps one page at 100 rows. */
export const REPORT_PAGE_SIZE = 20

/**
 * The extra standard dimensions exposed by the reports page. Each one maps to
 * an existing `GET /api/websites/{id}/metrics` type and filter field.
 */
export type ReportType = Extract<MetricType, 'entry' | 'exit' | 'screen' | 'language' | 'hostname'>

/** Dimension opened when `?type=` is missing or invalid. */
export const DEFAULT_REPORT_TYPE: ReportType = 'entry'

export interface ReportDimension {
  /** Stable tab id, also used as the metrics `type` and DOM data attribute. */
  type: ReportType
  /** Localized tab and heading label. */
  labelKey: MessageKey
  /** Filter field written when a row is selected. */
  filterField: FilterField
}

/**
 * Ordered report dimensions. Every dimension maps one-to-one to a metric type
 * and filter field, so the tab strip and the row-filter action stay in sync.
 * Labels reuse the metric names shared with the filter builder.
 */
export const REPORT_DIMENSIONS: readonly ReportDimension[] = [
  { type: 'entry', labelKey: 'metrics.entryPage', filterField: 'entry_page' },
  { type: 'exit', labelKey: 'metrics.exitPage', filterField: 'exit_page' },
  { type: 'screen', labelKey: 'metrics.screen', filterField: 'screen' },
  { type: 'language', labelKey: 'metrics.language', filterField: 'language' },
  { type: 'hostname', labelKey: 'metrics.hostname', filterField: 'hostname' },
]

/** Built lazily so tab labels follow the active language. */
export function reportsDimensions(): readonly (ReportDimension & { label: string })[] {
  return REPORT_DIMENSIONS.map((item) => ({ ...item, label: t(item.labelKey) }))
}

/** Parses `?type=...`, falling back to entry for missing or unknown values. */
export function parseReportType(raw: unknown): ReportType {
  if (typeof raw !== 'string') return DEFAULT_REPORT_TYPE
  const normalized = raw.trim().toLowerCase()
  const match = REPORT_DIMENSIONS.find((item) => item.type === normalized)
  return match ? match.type : DEFAULT_REPORT_TYPE
}

/** Resolves a metric type or query value to its report dimension. */
export function findReportDimension(type: string): ReportDimension {
  const resolved = parseReportType(type)
  return REPORT_DIMENSIONS.find((item) => item.type === resolved) ?? REPORT_DIMENSIONS[0]
}

/** Query values as the router exposes them: one string per key, or an array. */
export type ReportsQueryInput = Readonly<Record<string, string | readonly string[] | undefined>>

export interface ReportsQueryState {
  type: ReportType
  filters: Filter[]
}

function queryValues(raw: string | readonly string[] | undefined): string[] {
  if (raw === undefined) return []
  return typeof raw === 'string' ? [raw] : [...raw]
}

function queryFirst(raw: string | readonly string[] | undefined): string | undefined {
  return typeof raw === 'string' ? raw : raw?.[0]
}

/**
 * Parses the reports deep link. `?type=` selects the dimension (invalid values
 * fall back to entry) and `?filter=field:op:value` seeds the shared filters
 * using the same canonical syntax as share links. Repeated values are accepted
 * as an array even though the hash router keeps only the first occurrence.
 */
export function parseReportsQuery(query: ReportsQueryInput): ReportsQueryState {
  return {
    type: parseReportType(queryFirst(query.type)),
    filters: parseShareFilters(queryValues(query.filter)),
  }
}

/**
 * Builds the reports hash path for a dimension. The optional filter parameter
 * is carried over verbatim when present, so switching dimensions keeps the
 * deep-linked filter.
 */
export function reportsPath(siteId: string, type: ReportType, filter?: string): string {
  const params = new URLSearchParams()
  params.set('type', type)
  if (filter && filter.trim()) params.set('filter', filter)
  return `/websites/${encodeURIComponent(siteId)}/reports?${params.toString()}`
}

/**
 * Deep-link filters replace the current set when present; an empty deep link
 * leaves the shared filters (for example from the overview) untouched.
 */
export function applyReportDeepLinkFilters(
  current: readonly Filter[],
  incoming: readonly Filter[],
): Filter[] {
  const source = incoming.length > 0 ? incoming : current
  return source.map((filter) => ({ ...filter }))
}

/** Exact-match filter for one report row value. */
export function reportFilter(dimension: ReportDimension, value: string): Filter {
  return { field: dimension.filterField, op: 'eq', value }
}

/** True when the dimension's row value is already applied as an `eq` filter. */
export function reportRowFiltered(
  filters: readonly Filter[],
  dimension: ReportDimension,
  value: string,
): boolean {
  return filters.some(
    (filter) =>
      filter.field === dimension.filterField && filter.op === 'eq' && filter.value === value,
  )
}

/**
 * Adds the row's exact-match filter, or removes every matching condition when
 * the row is already filtered. Placeholder values such as `(not set)` cannot
 * be filtered and leave the list unchanged.
 */
export function toggleReportFilter(
  filters: readonly Filter[],
  dimension: ReportDimension,
  value: string,
): Filter[] {
  if (!isFilterableValue(value)) return [...filters]
  if (reportRowFiltered(filters, dimension, value)) {
    return filters.filter(
      (filter) =>
        !(filter.field === dimension.filterField && filter.op === 'eq' && filter.value === value),
    )
  }
  return [...filters, reportFilter(dimension, value)]
}

/** Zero-based row offset for a 1-based UI page. */
export function reportOffset(page: number, pageSize = REPORT_PAGE_SIZE): number {
  const safePage = Number.isFinite(page) ? Math.max(1, Math.floor(page)) : 1
  const safeSize =
    Number.isFinite(pageSize) && pageSize >= 1 ? Math.floor(pageSize) : REPORT_PAGE_SIZE
  return (safePage - 1) * safeSize
}

/**
 * The metrics response carries no total, so a full page is the only signal
 * that another page may exist. Fewer rows than the page size disables "next".
 */
export function reportHasNext(rowCount: number, pageSize = REPORT_PAGE_SIZE): boolean {
  return rowCount >= pageSize
}
