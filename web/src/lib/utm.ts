import type { Filter, FilterField, MetricType } from '../api/types'
import type { MessageKey } from '../i18n'
import { t } from '../i18n'

/** Rows requested per page. The metrics API caps one page at 100 rows. */
export const UTM_PAGE_SIZE = 20

/** Advertising click IDs that join the UTM report as attribution dimensions. */
export const CLICK_ID_TYPES = [
  'gclid',
  'fbclid',
  'msclkid',
  'ttclid',
  'li_fat_id',
  'twclid',
] as const

export type ClickIdType = (typeof CLICK_ID_TYPES)[number]

/** The UTM metrics and click IDs exposed by `GET /api/websites/{id}/metrics`. */
export type UtmType = Extract<MetricType, `utm_${string}`> | ClickIdType

/** Visual grouping of the report tabs: classic UTM parameters or click IDs. */
export type UtmGroup = 'utm' | 'click'

export interface UtmDimension {
  /** Stable tab id, also used for DOM data attributes. */
  key: 'source' | 'medium' | 'campaign' | 'content' | 'term' | ClickIdType
  /** Metric type sent to the metrics endpoint. */
  type: UtmType
  /** Localized tab label. */
  labelKey: MessageKey
  /** Filter field written when a row is selected. */
  filterField: FilterField
  /** Which family the tab belongs to (drives `data-group` and styling). */
  group: UtmGroup
}

/**
 * Ordered UTM breakdowns. Every dimension maps one-to-one to a metric type and
 * filter field, so the tab strip and the row-filter action stay in sync.
 */
export const UTM_DIMENSIONS: readonly UtmDimension[] = [
  {
    key: 'source',
    type: 'utm_source',
    labelKey: 'utm.tab.source',
    filterField: 'utm_source',
    group: 'utm',
  },
  {
    key: 'medium',
    type: 'utm_medium',
    labelKey: 'utm.tab.medium',
    filterField: 'utm_medium',
    group: 'utm',
  },
  {
    key: 'campaign',
    type: 'utm_campaign',
    labelKey: 'utm.tab.campaign',
    filterField: 'utm_campaign',
    group: 'utm',
  },
  {
    key: 'content',
    type: 'utm_content',
    labelKey: 'utm.tab.content',
    filterField: 'utm_content',
    group: 'utm',
  },
  {
    key: 'term',
    type: 'utm_term',
    labelKey: 'utm.tab.term',
    filterField: 'utm_term',
    group: 'utm',
  },
  { key: 'gclid', type: 'gclid', labelKey: 'utm.tab.gclid', filterField: 'gclid', group: 'click' },
  {
    key: 'fbclid',
    type: 'fbclid',
    labelKey: 'utm.tab.fbclid',
    filterField: 'fbclid',
    group: 'click',
  },
  {
    key: 'msclkid',
    type: 'msclkid',
    labelKey: 'utm.tab.msclkid',
    filterField: 'msclkid',
    group: 'click',
  },
  {
    key: 'ttclid',
    type: 'ttclid',
    labelKey: 'utm.tab.ttclid',
    filterField: 'ttclid',
    group: 'click',
  },
  {
    key: 'li_fat_id',
    type: 'li_fat_id',
    labelKey: 'utm.tab.li_fat_id',
    filterField: 'li_fat_id',
    group: 'click',
  },
  {
    key: 'twclid',
    type: 'twclid',
    labelKey: 'utm.tab.twclid',
    filterField: 'twclid',
    group: 'click',
  },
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
