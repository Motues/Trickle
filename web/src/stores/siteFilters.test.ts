import { nextTick, ref } from 'vue'
import { beforeEach, describe, expect, it } from 'vitest'
import type { Filter } from '../api/types'
import {
  bindSiteFilters,
  clearSiteFilters,
  filtersForSite,
  replaceSiteFilters,
  replaceSiteMatch,
  siteMatchFor,
  useSiteFilters,
  useSiteMatch,
} from './siteFilters'

const google: Filter = { field: 'utm_source', op: 'eq', value: 'google' }
const cpc: Filter = { field: 'utm_medium', op: 'eq', value: 'cpc' }
const spring: Filter = { field: 'utm_campaign', op: 'eq', value: 'spring' }

beforeEach(() => {
  clearSiteFilters()
})

describe('site filter store', () => {
  it('keeps filters for the bound site and isolates other sites', () => {
    bindSiteFilters('site-a')
    replaceSiteFilters('site-a', [google])
    expect(filtersForSite('site-a')).toEqual([google])
    expect(filtersForSite('site-b')).toEqual([])
  })

  it('keeps filters when the same site is bound again', () => {
    bindSiteFilters('site-a')
    replaceSiteFilters('site-a', [google, cpc])
    // Navigating from the UTM report to the overview re-binds the same site.
    bindSiteFilters('site-a')
    expect(filtersForSite('site-a')).toEqual([google, cpc])
  })

  it('clears filters when switching to another site', () => {
    bindSiteFilters('site-a')
    replaceSiteFilters('site-a', [google, cpc])
    bindSiteFilters('site-b')
    expect(filtersForSite('site-a')).toEqual([])
    expect(filtersForSite('site-b')).toEqual([])
    replaceSiteFilters('site-b', [spring])
    expect(filtersForSite('site-b')).toEqual([spring])
    bindSiteFilters('site-a')
    expect(filtersForSite('site-a')).toEqual([])
  })

  it('copies filter rows so callers cannot mutate shared state', () => {
    const input: Filter[] = [{ ...google }]
    replaceSiteFilters('site-a', input)
    input.push(cpc)
    input[0].value = 'mutated'
    expect(filtersForSite('site-a')).toEqual([google])
  })

  it('stores the match mode per site and resets it on a site switch', () => {
    bindSiteFilters('site-a')
    replaceSiteFilters('site-a', [google, cpc])
    replaceSiteMatch('site-a', 'any')
    expect(siteMatchFor('site-a')).toBe('any')
    bindSiteFilters('site-a')
    expect(siteMatchFor('site-a')).toBe('any')
    bindSiteFilters('site-b')
    expect(siteMatchFor('site-b')).toBe('all')
    expect(siteMatchFor('site-a')).toBe('all')
  })
})

describe('useSiteFilters', () => {
  it('reads and writes the shared filters for the current site', () => {
    const siteId = ref('site-a')
    const filters = useSiteFilters(siteId)

    expect(filters.value).toEqual([])
    filters.value = [google]
    expect(filters.value).toEqual([google])
    expect(filtersForSite('site-a')).toEqual([google])

    filters.value = [...filters.value, cpc]
    expect(filtersForSite('site-a')).toEqual([google, cpc])

    filters.value = filters.value.filter((item) => item.value !== 'google')
    expect(filtersForSite('site-a')).toEqual([cpc])
  })

  it('clears filters when the site changes and keeps the other site isolated', async () => {
    const siteId = ref('site-a')
    const filters = useSiteFilters(siteId)
    filters.value = [google]

    siteId.value = 'site-b'
    await nextTick()
    expect(filters.value).toEqual([])
    expect(filtersForSite('site-a')).toEqual([])
    expect(filtersForSite('site-b')).toEqual([])

    filters.value = [spring]
    expect(filtersForSite('site-b')).toEqual([spring])
    siteId.value = 'site-a'
    await nextTick()
    expect(filters.value).toEqual([])
    expect(filtersForSite('site-b')).toEqual([])
  })

  it('preserves the same site across a page switch', () => {
    const siteId = ref('site-a')
    const first = useSiteFilters(siteId)
    first.value = [google, spring]

    // A fresh component setup for the overview after leaving the UTM page.
    const second = useSiteFilters(ref('site-a'))
    expect(second.value).toEqual([google, spring])
  })

  it('reads and writes the shared match mode for the current site', () => {
    const siteId = ref('site-a')
    const match = useSiteMatch(siteId)
    expect(match.value).toBe('all')
    match.value = 'any'
    expect(siteMatchFor('site-a')).toBe('any')
    expect(useSiteMatch(ref('site-a')).value).toBe('any')
  })
})
