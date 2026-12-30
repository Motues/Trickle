import type { Filter, FilterField, MetricType } from '../api/types'
import type { MessageKey } from '../i18n'
import { t } from '../i18n'

/** Rows requested per page. The metrics API caps one page at 100 rows. */
export const UTM_PAGE_SIZE = 20

/** The five UTM metrics exposed by `GET /api/websites/{id}/metrics`. */
export type UtmType = Extract<MetricType, `utm_${string}`>

export interface UtmDimension {
  /** Stable tab id, also used for DOM data attributes. */
  key: 'source' | 'medium' | 'campaign' | 'content' | 'term'
  /** Metric type sent to the metrics endpoint. */
  type: UtmType
  /** Localized tab label. */
  labelKey: MessageKey
  /** Filter field written when a row is selected. */
  filterField: FilterField
}

/**
 * Ordered UTM breakdowns. Every dimension maps one-to-one to a metric type and
 * filter field, so the tab strip and the row-filter action stay in sync.
 */
export const UTM_DIMENSIONS: readonly UtmDimension[] = [
  { key: 'source', type: 'utm_source', labelKey: 'utm.tab.source', filterField: 'utm_source' },
  { key: 'medium', type: 'utm_medium', labelKey: 'utm.tab.medium', filterField: 'utm_medium' },
  {
    key: 'campaign',
    type: 'utm_campaign',
    labelKey: 'utm.tab.campaign',
    filterField: 'utm_campaign',
  },
  { key: 'content', type: 'utm_content', labelKey: 'utm.tab.content', filterField: 'utm_content' },
  { key: 'term', type: 'utm_term', labelKey: 'utm.tab.term', filterField: 'utm_term' },
]

/** Built lazily so tab labels follow the active language. */
export function utmDimensions(): readonly (UtmDimension & { label: string })[] {
  return UTM_DIMENSIONS.map((item) => ({ ...item, label: t(item.labelKey) }))
}

/** Resolves a metric type to its UTM dimension, falling back to source. */
export function findUtmDimension(type: string): UtmDimension {
  return UTM_DIMENSIONS.find((item) => item.type === type) ?? UTM_DIMENSIONS[0]
}

/** Exact-match filter for one UTM row value. */
export function utmFilter(dimension: UtmDimension, value: string): Filter {
  return { field: dimension.filterField, op: 'eq', value }
}

/** Zero-based row offset for a 1-based UI page. */
export function utmOffset(page: number, pageSize = UTM_PAGE_SIZE): number {
  const safePage = Number.isFinite(page) ? Math.max(1, Math.floor(page)) : 1
  const safeSize = Number.isFinite(pageSize) && pageSize >= 1 ? Math.floor(pageSize) : UTM_PAGE_SIZE
  return (safePage - 1) * safeSize
}

/**
 * The metrics response carries no total, so a full page is the only signal
 * that another page may exist. Fewer rows than the page size disables "next".
 */
export function utmHasNext(rowCount: number, pageSize = UTM_PAGE_SIZE): boolean {
  return rowCount >= pageSize
}
