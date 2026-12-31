import { ApiError } from '../api/client'
import type { Filter, FilterField, FilterOp, ShareLink } from '../api/types'

/** Filter fields accepted by the analytics API and the share form. */
export const SHARE_FILTER_FIELDS: readonly FilterField[] = [
  'path',
  'entry_page',
  'exit_page',
  'query',
  'title',
  'referrer',
  'channel',
  'country',
  'region',
  'city',
  'browser',
  'os',
  'device',
  'screen',
  'language',
  'hostname',
  'event',
  'tag',
  'utm_source',
  'utm_medium',
  'utm_campaign',
  'utm_content',
  'utm_term',
  'gclid',
  'fbclid',
  'msclkid',
  'ttclid',
  'li_fat_id',
  'twclid',
  'distinct_id',
  'ai_provider',
  'ai_channel',
  'ai_detection',
]

export const SHARE_FILTER_OPS: readonly FilterOp[] = ['eq', 'neq', 'contains', 'not_contains', 'in']

const FIELD_SET = new Set<string>(SHARE_FILTER_FIELDS)
const OP_SET = new Set<string>(SHARE_FILTER_OPS)

const PROPERTY_FIELD_PATTERN = /^s?prop\.[A-Za-z0-9_]{1,40}(?:\.[A-Za-z0-9_]{1,40}){0,2}$/

/** Mirrors the server-side filter field allowlist, including custom properties. */
export function isFilterField(field: string): field is FilterField {
  return FIELD_SET.has(field) || PROPERTY_FIELD_PATTERN.test(field)
}

/**
 * Parses one canonical `field:op:value` string returned by the server. Values
 * may contain colons, so only the first two separators are significant.
 * Malformed or unknown conditions return null instead of rendering a broken
 * chip.
 */
export function parseShareFilter(raw: string): Filter | null {
  const first = raw.indexOf(':')
  if (first <= 0) return null
  const second = raw.indexOf(':', first + 1)
  if (second < 0) return null
  const field = raw.slice(0, first).trim()
  const op = raw
    .slice(first + 1, second)
    .trim()
    .toLowerCase()
  const value = raw.slice(second + 1).trim()
  if (!isFilterField(field) || !OP_SET.has(op)) return null
  return { field: field as FilterField, op: op as FilterOp, value }
}

export function parseShareFilters(raw: readonly string[]): Filter[] {
  const filters: Filter[] = []
  for (const item of raw) {
    const parsed = parseShareFilter(item)
    if (parsed) filters.push(parsed)
  }
  return filters
}

/** Serialises one share form condition into the API's canonical string. */
export function shareFilterParam(filter: Filter): string {
  return `${filter.field}:${filter.op}:${filter.value.trim()}`
}

export type ShareStatus = 'active' | 'expired' | 'revoked'

/** Derives the list status of a share link from its expiry and revocation. */
export function shareStatus(
  link: Pick<ShareLink, 'expiresAt' | 'revokedAt'>,
  now = Date.now(),
): ShareStatus {
  if (link.revokedAt !== null) return 'revoked'
  if (link.expiresAt !== null && link.expiresAt <= now) return 'expired'
  return 'active'
}

/** Converts a `datetime-local` input value (browser local time) to unix ms. */
export function datetimeLocalToMillis(value: string): number | null {
  const trimmed = value.trim()
  if (!trimmed) return null
  const milliseconds = new Date(trimmed).getTime()
  return Number.isFinite(milliseconds) ? milliseconds : null
}

/**
 * Matches Go's byte-length checks (auth.HashPassword accepts 8..1024 bytes),
 * so the client does not reject a multi-byte password the server would accept.
 */
export function utf8ByteLength(value: string): number {
  return new TextEncoder().encode(value).length
}

export type SharePublicError =
  'not_found' | 'unavailable' | 'password_required' | 'invalid_password' | 'rate_limited' | 'other'

/** Classifies a public share failure so the page can render the right state. */
export function sharePublicErrorKind(error: unknown): SharePublicError {
  if (!(error instanceof ApiError)) return 'other'
  if (error.code === 'password_required') return 'password_required'
  if (error.code === 'invalid_password') return 'invalid_password'
  if (error.code === 'share_not_found' || error.status === 404) return 'not_found'
  if (error.status === 410 || error.code === 'share_revoked' || error.code === 'share_expired') {
    return 'unavailable'
  }
  if (error.status === 429) return 'rate_limited'
  return 'other'
}
