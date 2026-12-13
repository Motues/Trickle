import { formatList, localeTag, t } from '../i18n'
import type { MessageKey } from '../i18n'
import { chinaFilterLabel, isChinaGroup } from './map'

/**
 * Country labels come from the browser's CLDR data instead of a bundled table:
 * Intl.DisplayNames knows every ISO 3166-1 alpha-2 code, including the ones the
 * dashboard never sees in a metric response.
 */
let regionNamesCache: { tag: string; names: Intl.DisplayNames | null } | null = null

function regionNames(): Intl.DisplayNames | null {
  const tag = localeTag()
  if (regionNamesCache?.tag === tag) return regionNamesCache.names
  let names: Intl.DisplayNames | null = null
  try {
    names = new Intl.DisplayNames([tag], { type: 'region' })
  } catch {
    names = null
  }
  regionNamesCache = { tag, names }
  return names
}

/**
 * CLDR renders Hong Kong and Macao differently per language, and the Chinese
 * copy requires the explicit "中国" prefix. Keep the four names in the message
 * catalog instead of relying on CLDR wording.
 */
const REGION_LABEL_KEYS: Readonly<Record<string, MessageKey>> = {
  CN: 'format.regionCN',
  TW: 'format.regionTW',
  HK: 'format.regionHK',
  MO: 'format.regionMO',
}

/** "(not set)" and empty codes mean the address could not be geolocated. */
export function countryLabel(code: string): string {
  const value = code.trim()
  if (!value || value === '(not set)') return t('format.unknown')
  if (!/^[A-Za-z]{2}$/.test(value)) return value
  const upper = value.toUpperCase()
  const overrideKey = REGION_LABEL_KEYS[upper]
  if (overrideKey) return t(overrideKey)
  try {
    return regionNames()?.of(upper) ?? upper
  } catch {
    return upper
  }
}

/**
 * Labels a `country` filter value. Filters produced by the map can be an
 * `in` list (China + Taiwan + Hong Kong + Macao); render that as one readable
 * chip instead of the raw comma-separated ISO codes.
 */
export function countryFilterLabel(value: string): string {
  const codes = value
    .split(',')
    .map((code) => code.trim())
    .filter(Boolean)
  if (codes.length <= 1) return countryLabel(codes[0] ?? value)
  if (isChinaGroup(codes)) return chinaFilterLabel()
  return formatList(codes.map(countryLabel))
}

/** True for values that can be used as an exact `country` filter. */
export function isCountryCode(value: string): boolean {
  return /^[A-Za-z]{2}$/.test(value.trim())
}
