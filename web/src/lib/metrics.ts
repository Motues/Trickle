import type { FilterField, MetricType } from '../api/types'
import type { MessageKey } from '../i18n'
import { t } from '../i18n'

/** Standard filter fields offered by the dashboard filter builder. */
export const FILTER_FIELDS: readonly FilterField[] = [
  'path',
  'entry_page',
  'exit_page',
  'query',
  'title',
  'referrer',
  'channel',
  'country',
  'region',
  'city',
  'browser',
  'os',
  'device',
  'screen',
  'language',
  'hostname',
  'event',
  'tag',
  'utm_source',
  'utm_medium',
  'utm_campaign',
  'utm_content',
  'utm_term',
  'gclid',
  'fbclid',
  'msclkid',
  'ttclid',
  'li_fat_id',
  'twclid',
  'distinct_id',
  'ai_provider',
  'ai_channel',
  'ai_detection',
]

export interface OverviewMetric {
  type: MetricType
  title: string
  /** Column shown as the filter dimension when a row is clicked. */
  filterField: FilterField
}

/**
 * The ten breakdowns on the overview page. Entry/exit pages are deliberately
 * absent from the overview (they have a dedicated reports page), and their
 * `entry_page`/`exit_page` filter fields are available everywhere. The order
 * also drives the two/three/three/two column rhythm of the ranking grid.
 */
const METRIC_DEFINITIONS: readonly {
  type: MetricType
  labelKey: MessageKey
  filterField: FilterField
}[] = [
  { type: 'path', labelKey: 'metrics.path', filterField: 'path' },
  { type: 'referrer', labelKey: 'metrics.referrer', filterField: 'referrer' },
  { type: 'browser', labelKey: 'metrics.browser', filterField: 'browser' },
  { type: 'os', labelKey: 'metrics.os', filterField: 'os' },
  { type: 'device', labelKey: 'metrics.device', filterField: 'device' },
  { type: 'country', labelKey: 'metrics.country', filterField: 'country' },
  { type: 'region', labelKey: 'metrics.region', filterField: 'region' },
  { type: 'city', labelKey: 'metrics.city', filterField: 'city' },
  { type: 'channel', labelKey: 'metrics.channel', filterField: 'channel' },
  { type: 'event', labelKey: 'metrics.customEvent', filterField: 'event' },
]

/** Built lazily so ranking titles follow the active language. */
export function overviewMetrics(): readonly OverviewMetric[] {
  return METRIC_DEFINITIONS.map((item) => ({
    type: item.type,
    title: t(item.labelKey),
    filterField: item.filterField,
  }))
}

const FILTER_FIELD_KEYS: Record<FilterField, MessageKey> = {
  path: 'metrics.path',
  entry_page: 'metrics.entryPage',
  exit_page: 'metrics.exitPage',
  query: 'metrics.query',
  title: 'metrics.title',
  referrer: 'metrics.referrer',
  channel: 'metrics.channel',
  country: 'metrics.country',
  region: 'metrics.region',
  city: 'metrics.city',
  browser: 'metrics.browser',
  os: 'metrics.os',
  device: 'metrics.device',
  screen: 'metrics.screen',
  language: 'metrics.language',
  hostname: 'metrics.hostname',
  event: 'metrics.event',
  tag: 'metrics.tag',
  utm_source: 'metrics.utmSource',
  utm_medium: 'metrics.utmMedium',
  utm_campaign: 'metrics.utmCampaign',
  utm_content: 'metrics.utmContent',
  utm_term: 'metrics.utmTerm',
  gclid: 'metrics.gclid',
  fbclid: 'metrics.fbclid',
  msclkid: 'metrics.msclkid',
  ttclid: 'metrics.ttclid',
  li_fat_id: 'metrics.li_fat_id',
  twclid: 'metrics.twclid',
  distinct_id: 'metrics.distinctId',
  ai_provider: 'metrics.aiProvider',
  ai_channel: 'metrics.aiChannel',
  ai_detection: 'metrics.aiDetection',
}

export function filterFieldLabel(field: FilterField): string {
  if (field.startsWith('prop.')) return `${t('metrics.customProperty')}: ${field.slice(5)}`
  if (field.startsWith('sprop.')) return `${t('metrics.sessionProperty')}: ${field.slice(6)}`
  return t(FILTER_FIELD_KEYS[field as Exclude<FilterField, `prop.${string}` | `sprop.${string}`>])
}

/** Placeholder values returned by the API cannot be used as exact filters. */
const NON_FILTERABLE_VALUES = new Set(['(not set)', '(direct)'])

export function isFilterableValue(value: string): boolean {
  return value !== '' && !NON_FILTERABLE_VALUES.has(value)
}
