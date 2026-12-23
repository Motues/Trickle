import { readonly, shallowRef } from 'vue'
import type { Ref } from 'vue'

export type RouteName =
  | 'login'
  | 'websites'
  | 'overview'
  | 'realtime'
  | 'vitals'
  | 'errors'
  | 'events'
  | 'sessions'
  | 'settings'
  | 'system-settings'
  | 'account'
  | 'share'
  | 'not-found'

export interface RouteLocation {
  name: RouteName
  /** Normalised hash path, always starting with "/". */
  path: string
  params: Readonly<Record<string, string>>
}

const SITE_SECTIONS: readonly RouteName[] = [
  'realtime',
  'vitals',
  'errors',
  'events',
  'sessions',
  'settings',
]

/** The instance settings page is split into one address per section. */
export const SETTINGS_SECTIONS = [
  'provider',
  'local',
  'test',
  'storage',
  'tokens',
  'webhooks',
] as const
export type SettingsSection = (typeof SETTINGS_SECTIONS)[number]

function readPath(): string {
  const raw = window.location.hash.replace(/^#/, '')
  if (!raw) return '/'
  const withoutQuery = raw.split('?')[0]
  // `#login` (no slash) is tolerated as `/login`.
  const path = withoutQuery.startsWith('/') ? withoutQuery : `/${withoutQuery}`
  return path.length > 1 && path.endsWith('/') ? path.slice(0, -1) : path
}

function matchPath(path: string): RouteLocation {
  if (path === '/login') return { name: 'login', path, params: {} }
  if (path === '/') return { name: 'websites', path, params: {} }
  if (path === '/account') return { name: 'account', path, params: {} }
  if (path === '/settings') {
    return { name: 'system-settings', path, params: { section: 'provider' } }
  }

  const settingsMatch = /^\/settings\/([a-z-]+)$/.exec(path)
  if (settingsMatch) {
    const section = settingsMatch[1]
    if ((SETTINGS_SECTIONS as readonly string[]).includes(section)) {
      return { name: 'system-settings', path, params: { section } }
    }
    return { name: 'not-found', path, params: {} }
  }

  const sectionMatch = /^\/websites\/([^/]+)\/([a-z-]+)$/.exec(path)
  if (sectionMatch) {
    const section = sectionMatch[2] as RouteName
    if (SITE_SECTIONS.includes(section)) {
      return {
        name: section,
        path,
        params: { id: decodeURIComponent(sectionMatch[1]) },
      }
    }
    return { name: 'not-found', path, params: {} }
  }

  const overviewMatch = /^\/websites\/([^/]+)$/.exec(path)
  if (overviewMatch) {
    return { name: 'overview', path, params: { id: decodeURIComponent(overviewMatch[1]) } }
  }

  const shareMatch = /^\/share\/([^/]+)$/.exec(path)
  if (shareMatch) {
    let token: string
    try {
      token = decodeURIComponent(shareMatch[1])
    } catch {
      return { name: 'not-found', path, params: {} }
    }
    return { name: 'share', path, params: { token } }
  }

  return { name: 'not-found', path, params: {} }
}

const routeRef = shallowRef<RouteLocation>(matchPath(readPath()))
let started = false

function sync(): void {
  routeRef.value = matchPath(readPath())
  window.scrollTo({ top: 0 })
}

/** Installs the hashchange listener once; safe to call before mounting. */
export function startRouter(): void {
  if (started) return
  started = true
  if (!window.location.hash) {
    window.history.replaceState(null, '', '#/')
    routeRef.value = matchPath('/')
  }
  window.addEventListener('hashchange', sync)
}

export function useRoute(): Readonly<Ref<RouteLocation>> {
  return readonly(routeRef)
}

export interface NavigateOptions {
  replace?: boolean
}

export function navigate(path: string, options: NavigateOptions = {}): void {
  const target = path.startsWith('#') ? path : `#${path.startsWith('/') ? path : `/${path}`}`
  if (window.location.hash === target) {
    // Same hash: no hashchange event fires, so re-sync explicitly.
    routeRef.value = matchPath(readPath())
    return
  }
  if (options.replace) {
    window.history.replaceState(null, '', target)
    sync()
    return
  }
  window.location.hash = target
}
