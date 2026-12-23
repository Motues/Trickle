import type { APIToken, BadgeMetric, BadgePeriod } from '../api/types'

export interface BadgeUrlOptions {
  /** Defaults to `pageviews`; the default is omitted from the URL. */
  metric?: BadgeMetric
  /** Defaults to `today`; the default is omitted from the URL. */
  period?: BadgePeriod
  /** Optional custom label; empty or whitespace-only means the metric label. */
  label?: string
}

export type TokenStatus = 'active' | 'revoked' | 'expired'

/**
 * Status shown in the token list. Revocation wins over expiry because a
 * revoked token stays unusable even after its expiry timestamp has passed.
 */
export function tokenStatus(
  token: Pick<APIToken, 'revokedAt' | 'expiresAt'>,
  nowSeconds: number,
): TokenStatus {
  if (token.revokedAt !== null) return 'revoked'
  if (token.expiresAt !== null && token.expiresAt <= nowSeconds) return 'expired'
  return 'active'
}

/**
 * Builds the public badge URL with the read-only token in the query string,
 * which is the form GitHub READMEs need. Defaults are omitted so the URL stays
 * short; the server applies `pageviews` and `today` when they are absent.
 */
export function buildBadgeUrl(
  origin: string,
  websiteId: string,
  token: string,
  options: BadgeUrlOptions = {},
): string {
  const base = origin.replace(/\/+$/, '')
  const params = new URLSearchParams()
  params.set('token', token)
  if (options.metric && options.metric !== 'pageviews') params.set('metric', options.metric)
  if (options.period && options.period !== 'today') params.set('period', options.period)
  const label = options.label?.trim()
  if (label) params.set('label', label)
  return `${base}/badge/${encodeURIComponent(websiteId)}.svg?${params.toString()}`
}

/** Markdown image snippet suitable for a README. */
export function buildBadgeMarkdown(alt: string, url: string): string {
  const safeAlt = alt
    .replace(/[\\[\]]/g, '\\$&')
    .replace(/\r?\n/g, ' ')
    .trim()
  return `![${safeAlt}](${url})`
}
