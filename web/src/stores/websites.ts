import { reactive } from 'vue'
import { api } from '../api/client'
import type { Website, WebsiteInput, WebsiteWithStats } from '../api/types'
import { errorMessage } from '../lib/errors'

export interface WebsitesState {
  items: WebsiteWithStats[]
  loading: boolean
  loaded: boolean
  error: string | null
}

const state = reactive<WebsitesState>({
  items: [],
  loading: false,
  loaded: false,
  error: null,
})

/** Full details for sites opened by direct link (not present in the list). */
const details = reactive<Record<string, Website>>({})
const detailErrors = reactive<Record<string, string>>({})
const pendingDetails = new Map<string, Promise<void>>()
let listPromise: Promise<void> | null = null

function find(id: string): WebsiteWithStats | undefined {
  return state.items.find((item) => item.id === id)
}

function get(id: string): Website | undefined {
  return find(id) ?? details[id]
}

function detailError(id: string): string | undefined {
  return detailErrors[id]
}

function load(force = false): Promise<void> {
  if (listPromise && !force) return listPromise
  state.loading = true
  state.error = null
  listPromise = (async () => {
    try {
      state.items = await api.listWebsites()
      state.loaded = true
    } catch (error) {
      state.error = errorMessage(error, 'sites.loadFailed')
    } finally {
      state.loading = false
      listPromise = null
    }
  })()
  return listPromise
}

/** Ensures a single website is available, fetching it when missing. */
function ensure(id: string): Promise<void> {
  if (!id || get(id)) return Promise.resolve()
  const pending = pendingDetails.get(id)
  if (pending) return pending

  const promise = (async () => {
    try {
      const website = await api.getWebsite(id)
      details[website.id] = website
      delete detailErrors[id]
      // A stale list entry may exist without this site; keep it authoritative.
      const index = state.items.findIndex((item) => item.id === website.id)
      if (index >= 0) state.items[index] = { ...state.items[index], ...website }
    } catch (error) {
      detailErrors[id] = errorMessage(error, 'sites.detailFailed')
    } finally {
      pendingDetails.delete(id)
    }
  })()
  pendingDetails.set(id, promise)
  return promise
}

async function create(input: WebsiteInput): Promise<Website> {
  const website = await api.createWebsite(input)
  details[website.id] = website
  await load(true)
  return website
}

async function update(id: string, patch: Partial<WebsiteInput>): Promise<Website> {
  const website = await api.updateWebsite(id, patch)
  details[website.id] = website
  const index = state.items.findIndex((item) => item.id === id)
  if (index >= 0) state.items[index] = { ...state.items[index], ...website }
  return website
}

async function remove(id: string): Promise<void> {
  await api.deleteWebsite(id)
  state.items = state.items.filter((item) => item.id !== id)
  delete details[id]
  delete detailErrors[id]
}

async function resetData(id: string): Promise<void> {
  await api.resetWebsite(id)
  await load(true)
}

function clear(): void {
  state.items = []
  state.loaded = false
  state.error = null
  state.loading = false
  listPromise = null
  for (const key of Object.keys(details)) delete details[key]
  for (const key of Object.keys(detailErrors)) delete detailErrors[key]
  pendingDetails.clear()
}

export const websites = {
  state,
  load,
  ensure,
  find,
  get,
  detailError,
  create,
  update,
  remove,
  resetData,
  clear,
}
