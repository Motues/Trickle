import { computed, reactive, watch } from 'vue'
import type { Ref, WritableComputedRef } from 'vue'
import type { Filter } from '../api/types'

interface SiteFiltersState {
  /** The site the filters below belong to. */
  siteId: string
  filters: Filter[]
}

const state = reactive<SiteFiltersState>({ siteId: '', filters: [] })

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

/** Drops the binding and every stored filter (for example on sign-out). */
export function clearSiteFilters(): void {
  state.siteId = ''
  state.filters = []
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
