import type { AnnotationCategory } from '../api/types'
import { t } from '../i18n'
import type { MessageKey } from '../i18n'
import { zonedParts, zonedTimeToUtc } from './timezone'

export const ANNOTATION_CATEGORIES: readonly AnnotationCategory[] = [
  'deployment',
  'release',
  'marketing',
  'other',
]

const CATEGORY_KEYS: Record<AnnotationCategory, MessageKey> = {
  deployment: 'annotations.category.deployment',
  release: 'annotations.category.release',
  marketing: 'annotations.category.marketing',
  other: 'annotations.category.other',
}

export function annotationCategoryLabel(category: AnnotationCategory): string {
  return t(CATEGORY_KEYS[category] ?? 'annotations.category.other')
}

function pad(value: number): string {
  return String(value).padStart(2, '0')
}

/** Formats an instant as a site-timezone `datetime-local` input value. */
export function toDateTimeLocalValue(milliseconds: number, timeZone: string): string {
  const parts = zonedParts(milliseconds, timeZone)
  return `${String(parts.year).padStart(4, '0')}-${pad(parts.month)}-${pad(parts.day)}T${pad(parts.hour)}:${pad(parts.minute)}`
}

/** Parses a site-timezone `datetime-local` input value back to unix ms. */
export function fromDateTimeLocalValue(value: string, timeZone: string): number | null {
  const match = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})/.exec(value.trim())
  if (!match) return null
  const year = Number(match[1])
  const month = Number(match[2])
  const day = Number(match[3])
  const hour = Number(match[4])
  const minute = Number(match[5])
  if (month < 1 || month > 12 || day < 1 || day > 31 || hour > 23 || minute > 59) return null
  const result = zonedTimeToUtc({ year, month, day, hour, minute }, timeZone)
  return Number.isFinite(result) ? result : null
}
