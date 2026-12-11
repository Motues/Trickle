import type { RouteName } from '../router'

export interface SiteNavItem {
  name: RouteName
  label: string
  /** Appended to `/websites/:id`. */
  path: string
}

export const SITE_NAV: readonly SiteNavItem[] = [
  { name: 'overview', label: '概览', path: '' },
  { name: 'realtime', label: '实时', path: '/realtime' },
  { name: 'events', label: '事件', path: '/events' },
  { name: 'sessions', label: '会话', path: '/sessions' },
  { name: 'settings', label: '设置', path: '/settings' },
]

/** Pages whose queries are driven by the shared date range picker. */
export function usesDateRange(name: RouteName): boolean {
  return name === 'overview' || name === 'events' || name === 'sessions' || name === 'settings'
}

export const TIMEZONES: readonly { value: string; label: string }[] = [
  { value: 'Asia/Shanghai', label: 'Asia/Shanghai（北京时间）' },
  { value: 'Asia/Hong_Kong', label: 'Asia/Hong_Kong' },
  { value: 'Asia/Taipei', label: 'Asia/Taipei' },
  { value: 'Asia/Tokyo', label: 'Asia/Tokyo' },
  { value: 'Asia/Singapore', label: 'Asia/Singapore' },
  { value: 'UTC', label: 'UTC' },
  { value: 'Europe/London', label: 'Europe/London' },
  { value: 'Europe/Berlin', label: 'Europe/Berlin' },
  { value: 'America/New_York', label: 'America/New_York' },
  { value: 'America/Los_Angeles', label: 'America/Los_Angeles' },
  { value: 'Australia/Sydney', label: 'Australia/Sydney' },
]
