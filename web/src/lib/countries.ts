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

/** "(not set)" and empty codes mean the address could not be geolocated. */
export function countryLabel(code: string): string {
  const value = code.trim()
  if (!value || value === '(not set)') return '未知'
  if (!/^[A-Za-z]{2}$/.test(value)) return value
  const upper = value.toUpperCase()
  try {
    return regionNames?.of(upper) ?? upper
  } catch {
    return upper
  }
}

/** True for values that can be used as an exact `country` filter. */
export function isCountryCode(value: string): boolean {
  return /^[A-Za-z]{2}$/.test(value.trim())
}
