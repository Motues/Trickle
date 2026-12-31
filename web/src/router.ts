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
  | 'visitors'
  | 'reports'
  | 'utm'
  | 'ai'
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
  /** Decoded query string parameters (the part after "?" in the hash). */
  query: Readonly<Record<string, string>>
}

const SITE_SECTIONS: readonly RouteName[] = [
  'realtime',
  'vitals',
  'errors',
  'events',
  'sessions',
  'visitors',
  'reports',
  'utm',
  'ai',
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

interface RawLocation {
  path: string
  query: Readonly<Record<string, string>>
}

function readLocation(): RawLocation {
  const raw = window.location.hash.replace(/^#/, '')
  if (!raw) return { path: '/', query: {} }
  const queryIndex = raw.indexOf('?')
  const withoutQuery = queryIndex >= 0 ? raw.slice(0, queryIndex) : raw
  // `#login` (no slash) is tolerated as `/login`.
  const path = withoutQuery.startsWith('/') ? withoutQuery : `/${withoutQuery}`
  const normalized = path.length > 1 && path.endsWith('/') ? path.slice(0, -1) : path
  const query: Record<string, string> = {}
  if (queryIndex >= 0) {
    const params = new URLSearchParams(raw.slice(queryIndex + 1))
    for (const [key, value] of params) {
      // Keep the first value when a parameter is repeated, matching URLSearchParams.get.
      if (!(key in query)) query[key] = value
    }
  }
  return { path: normalized, query }
}

type MatchedRoute = Omit<RouteLocation, 'query'>

function matchPathOnly(path: string): MatchedRoute {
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

function matchLocation(location: RawLocation): RouteLocation {
  return { ...matchPathOnly(location.path), query: location.query }
}

const routeRef = shallowRef<RouteLocation>(matchLocation(readLocation()))
let started = false

function sync(): void {
  const next = matchLocation(readLocation())
  const pathChanged = next.path !== routeRef.value.path
  routeRef.value = next
  // Query-only changes (e.g. opening a session drawer) keep the list position.
  if (pathChanged) window.scrollTo({ top: 0 })
}

/** Installs the hashchange listener once; safe to call before mounting. */
export function startRouter(): void {
  if (started) return
  started = true
  if (!window.location.hash) {
    window.history.replaceState(null, '', '#/')
    routeRef.value = matchLocation({ path: '/', query: {} })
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
    routeRef.value = matchLocation(readLocation())
    return
  }
  if (options.replace) {
    window.history.replaceState(null, '', target)
    sync()
    return
  }
  window.location.hash = target
}
