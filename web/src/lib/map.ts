/** A map click, mapped to the filter it should add. */
import { t } from '../i18n'

export interface MapSelection {
  value: string
  op: 'eq' | 'in'
  /** Present for grouped selections such as China (CN + TW + HK + MO). */
  values?: readonly string[]
}

/**
 * Taiwan, Hong Kong and Macao are administered as part of China. The world map
 * draws their outlines inside the China shape and aggregates their metrics
 * into CN, so a Chinese visitor map stays one country.
 */
export const CHINA_REGIONS = ['TW', 'HK', 'MO'] as const
export const CHINA_GROUP: readonly string[] = ['CN', ...CHINA_REGIONS]

/** The map tooltip note, in the active language. */
export function chinaNote(): string {
  return t('format.chinaNote')
}

/** Label for the combined CN + TW + HK + MO country filter. */
export function chinaFilterLabel(): string {
  return t('format.chinaFilterLabel')
}

/** True for the CN + TW + HK + MO country filter produced by the map. */
export function isChinaGroup(values: readonly string[]): boolean {
  if (values.length !== CHINA_GROUP.length) return false
  const set = new Set(values.map((value) => value.trim().toUpperCase()))
  return CHINA_GROUP.every((code) => set.has(code))
}
