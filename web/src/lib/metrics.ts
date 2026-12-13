import type { FilterField, MetricType } from '../api/types'

export interface OverviewMetric {
  type: MetricType
  title: string
  /** Column shown as the filter dimension when a row is clicked. */
  filterField: FilterField
}

/**
 * The ten breakdowns on the overview page. Entry/exit pages are deliberately
 * absent because the API does not accept them as filter fields. The order also
 * drives the two/three/three/two column rhythm of the ranking grid.
 */
export const OVERVIEW_METRICS: readonly OverviewMetric[] = [
  { type: 'path', title: '页面', filterField: 'path' },
  { type: 'referrer', title: '来源', filterField: 'referrer' },
  { type: 'browser', title: '浏览器', filterField: 'browser' },
  { type: 'os', title: '操作系统', filterField: 'os' },
  { type: 'device', title: '设备', filterField: 'device' },
  { type: 'country', title: '国家/地区', filterField: 'country' },
  { type: 'region', title: '地区', filterField: 'region' },
  { type: 'city', title: '城市', filterField: 'city' },
  { type: 'channel', title: '渠道', filterField: 'channel' },
  { type: 'event', title: '自定义事件', filterField: 'event' },
]

export const FILTER_FIELD_LABELS: Record<FilterField, string> = {
  path: '页面',
  referrer: '来源',
  channel: '渠道',
  country: '国家/地区',
  region: '地区',
  city: '城市',
  browser: '浏览器',
  os: '操作系统',
  device: '设备',
  screen: '屏幕',
  language: '语言',
  hostname: '主机名',
  event: '事件',
  tag: '标签',
  utm_source: 'UTM 来源',
  utm_medium: 'UTM 媒介',
  utm_campaign: 'UTM 活动',
  utm_content: 'UTM 内容',
  utm_term: 'UTM 关键词',
}

/** Placeholder values returned by the API cannot be used as exact filters. */
const NON_FILTERABLE_VALUES = new Set(['(not set)', '(direct)'])

export function isFilterableValue(value: string): boolean {
  return value !== '' && !NON_FILTERABLE_VALUES.has(value)
}
