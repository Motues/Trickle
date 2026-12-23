import { computed, onMounted, watch } from 'vue'
import type { ComputedRef } from 'vue'
import type { Website } from '../api/types'
import { useRoute } from '../router'
import { websites } from '../stores/websites'
import { setRangeTimezone } from './range'

export interface SiteContext {
  id: ComputedRef<string>
  website: ComputedRef<Website | undefined>
  /** IANA timezone used for every timestamp on the page. */
  timezone: ComputedRef<string>
  detailError: ComputedRef<string | undefined>
}

/**
 * Resolves the `:id` route param to a website. Site pages call this once; the
 * shared store deduplicates the detail request against the list request made by
 * the app shell.
 */
export function useSite(): SiteContext {
  const route = useRoute()
  const id = computed(() => route.value.params.id ?? '')
  const website = computed(() => websites.get(id.value))
  const timezone = computed(() => website.value?.timezone || 'UTC')
  const detailError = computed(() => (id.value ? websites.detailError(id.value) : undefined))

  onMounted(() => {
    void websites.ensure(id.value)
  })
  watch(id, (value) => {
    void websites.ensure(value)
  })
  // Calendar presets ("今日"/"本月"), the custom picker, and the shared range
  // picker must follow the site's IANA timezone, not the browser's.
  watch(timezone, (value) => setRangeTimezone(value), { immediate: true })

  return { id, website, timezone, detailError }
}
