import type { RouteName } from '../router'
import type { MessageKey } from '../i18n'
import { t } from '../i18n'

export interface SiteNavItem {
  name: RouteName
  labelKey: MessageKey
  /** Appended to `/websites/:id`. */
  path: string
}

export const SITE_NAV: readonly SiteNavItem[] = [
  { name: 'overview', labelKey: 'nav.overview', path: '' },
  { name: 'realtime', labelKey: 'nav.realtime', path: '/realtime' },
  { name: 'events', labelKey: 'nav.events', path: '/events' },
  { name: 'sessions', labelKey: 'nav.sessions', path: '/sessions' },
  { name: 'utm', labelKey: 'nav.utm', path: '/utm' },
  { name: 'ai', labelKey: 'nav.ai', path: '/ai' },
  { name: 'reports', labelKey: 'nav.reports', path: '/reports' },
  { name: 'vitals', labelKey: 'nav.vitals', path: '/vitals' },
  { name: 'errors', labelKey: 'nav.errors', path: '/errors' },
  { name: 'settings', labelKey: 'nav.settings', path: '/settings' },
]

/** Pages whose queries are driven by the shared date range picker. */
export function usesDateRange(name: RouteName): boolean {
  return (
    name === 'overview' ||
    name === 'vitals' ||
    name === 'utm' ||
    name === 'ai' ||
    name === 'reports' ||
    name === 'errors' ||
    name === 'events' ||
    name === 'sessions' ||
    name === 'visitors' ||
    name === 'settings'
  )
}

/** Built lazily so the Beijing label follows the active language. */
export function timezones(): readonly { value: string; label: string }[] {
  return [
    { value: 'Asia/Shanghai', label: t('format.timezoneBeijing') },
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
}
