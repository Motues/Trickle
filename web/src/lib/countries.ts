import { CHINA_FILTER_LABEL, isChinaGroup } from './map'

/**
 * Country labels come from the browser's CLDR data instead of a bundled table:
 * Intl.DisplayNames knows every ISO 3166-1 alpha-2 code, including the ones the
 * dashboard never sees in a metric response.
 */
const regionNames = (() => {
  try {
    return new Intl.DisplayNames(['zh-CN'], { type: 'region' })
  } catch {
    return null
  }
})()

/**
 * CLDR already renders Hong Kong and Macao with the "中国" prefix, but the
 * short names are easier to scan and the prefix is required for all three
 * regions here. Keep the overrides explicit instead of relying on CLDR wording.
 */
const REGION_LABEL_OVERRIDES: Readonly<Record<string, string>> = {
  CN: '中国',
  TW: '中国台湾',
  HK: '中国香港',
  MO: '中国澳门',
}

/** "(not set)" and empty codes mean the address could not be geolocated. */
export function countryLabel(code: string): string {
  const value = code.trim()
  if (!value || value === '(not set)') return '未知'
  if (!/^[A-Za-z]{2}$/.test(value)) return value
  const upper = value.toUpperCase()
  const override = REGION_LABEL_OVERRIDES[upper]
  if (override) return override
  try {
    return regionNames?.of(upper) ?? upper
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
  if (isChinaGroup(codes)) return CHINA_FILTER_LABEL
  return codes.map(countryLabel).join('、')
}

/** True for values that can be used as an exact `country` filter. */
export function isCountryCode(value: string): boolean {
  return /^[A-Za-z]{2}$/.test(value.trim())
}
