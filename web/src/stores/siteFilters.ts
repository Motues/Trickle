import { computed, reactive, watch } from 'vue'
import type { Ref, WritableComputedRef } from 'vue'
import type { Filter, FilterMatch } from '../api/types'

interface SiteFiltersState {
  /** The site the filters below belong to. */
  siteId: string
  filters: Filter[]
  /** How filters combine: all=AND, any=OR. */
  match: FilterMatch
}

const state = reactive<SiteFiltersState>({ siteId: '', filters: [], match: 'all' })

/**
 * Binds the shared filters to a site. Re-binding the same site keeps the
 * current filters, so navigating between the overview and the UTM report does
 * not lose them; switching to another site clears them like the overview used
 * to do on its own.
 */
export function bindSiteFilters(siteId: string): void {
  if (state.siteId === siteId) return
  state.siteId = siteId
  state.filters = []
  state.match = 'all'
}

/** Filters currently stored for `siteId`; empty when another site is bound. */
export function filtersForSite(siteId: string): Filter[] {
  return state.siteId === siteId ? state.filters : []
}

/** Replaces the filters for a site, cloning the rows so callers cannot alias state. */
export function replaceSiteFilters(siteId: string, filters: readonly Filter[]): void {
  bindSiteFilters(siteId)
  state.filters = filters.map((filter) => ({ ...filter }))
}

/** Match mode for `siteId`; empty sites report the default AND mode. */
export function siteMatchFor(siteId: string): FilterMatch {
  return state.siteId === siteId ? state.match : 'all'
}

/** Replaces the match mode for a site, binding the site first. */
export function replaceSiteMatch(siteId: string, match: FilterMatch): void {
  bindSiteFilters(siteId)
  state.match = match === 'any' ? 'any' : 'all'
}

/** Drops the binding and every stored filter (for example on sign-out). */
export function clearSiteFilters(): void {
  state.siteId = ''
  state.filters = []
  state.match = 'all'
}

/**
 * Connects a site page to the shared filter state. The returned ref behaves
 * like a local `ref<Filter[]>`: reading returns the filters for the current
 * site and assigning replaces them. A site switch clears the filters before
 * the page's own reload watcher runs.
 */
export function useSiteFilters(siteId: Ref<string>): WritableComputedRef<Filter[]> {
  watch(
    siteId,
    (value) => {
      bindSiteFilters(value)
    },
    { immediate: true },
  )

  return computed<Filter[]>({
    get: () => filtersForSite(siteId.value),
    set: (next) => replaceSiteFilters(siteId.value, next),
  })
}

/** Match mode bound to a site, with the same site-switch reset semantics. */
export function useSiteMatch(siteId: Ref<string>): WritableComputedRef<FilterMatch> {
  watch(
    siteId,
    (value) => {
      bindSiteFilters(value)
    },
    { immediate: true },
  )

  return computed<FilterMatch>({
    get: () => siteMatchFor(siteId.value),
    set: (next) => replaceSiteMatch(siteId.value, next),
  })
}
