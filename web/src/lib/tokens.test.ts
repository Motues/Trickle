import { describe, expect, it } from 'vitest'
import { buildBadgeMarkdown, buildBadgeUrl, tokenStatus } from './tokens'

describe('buildBadgeUrl', () => {
  it('builds a README badge URL with only the token for defaults', () => {
    const url = buildBadgeUrl(
      'https://analytics.example.com',
      '6d1c0000-0000-4000-8000-000000000001',
      'trickle_ro_abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG',
    )
    expect(url).toBe(
      'https://analytics.example.com/badge/6d1c0000-0000-4000-8000-000000000001.svg?token=trickle_ro_abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG',
    )
    const parsed = new URL(url)
    expect(parsed.pathname).toBe('/badge/6d1c0000-0000-4000-8000-000000000001.svg')
    expect(parsed.searchParams.get('token')).toBe(
      'trickle_ro_abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG',
    )
    expect(parsed.searchParams.has('metric')).toBe(false)
    expect(parsed.searchParams.has('period')).toBe(false)
    expect(parsed.searchParams.has('label')).toBe(false)
  })

  it('includes non-default metric, period and escaped label parameters', () => {
    const url = buildBadgeUrl('https://analytics.example.com/', 'site 1/a', 'token-1', {
      metric: 'visitors',
      period: '7d',
      label: '  My site & friends  ',
    })
    const parsed = new URL(url)
    expect(parsed.origin).toBe('https://analytics.example.com')
    expect(parsed.pathname).toBe('/badge/site%201%2Fa.svg')
    expect(parsed.searchParams.get('token')).toBe('token-1')
    expect(parsed.searchParams.get('metric')).toBe('visitors')
    expect(parsed.searchParams.get('period')).toBe('7d')
    expect(parsed.searchParams.get('label')).toBe('My site & friends')
  })

  it('omits explicit defaults and empty labels', () => {
    const url = buildBadgeUrl('https://analytics.example.com', 'site-1', 'token-1', {
      metric: 'pageviews',
      period: 'today',
      label: '   ',
    })
    expect(url).toBe('https://analytics.example.com/badge/site-1.svg?token=token-1')
  })

  it('keeps the token first and supports every period', () => {
    for (const period of ['today', '24h', '7d', '30d'] as const) {
      const url = buildBadgeUrl('https://stats.example.com', 'site-1', 'tok', { period })
      const parsed = new URL(url)
      expect(parsed.searchParams.get('token')).toBe('tok')
      if (period === 'today') expect(parsed.searchParams.has('period')).toBe(false)
      else expect(parsed.searchParams.get('period')).toBe(period)
    }
  })
})

describe('buildBadgeMarkdown', () => {
  it('wraps the URL in an image tag and escapes alt text', () => {
    const url = 'https://analytics.example.com/badge/site.svg?token=trickle_ro_x'
    expect(buildBadgeMarkdown('Pageviews', url)).toBe(`![Pageviews](${url})`)
    expect(buildBadgeMarkdown('My [site] \\ stats\nnow', url)).toBe(
      `![My \\[site\\] \\\\ stats now](${url})`,
    )
  })
})

describe('tokenStatus', () => {
  const now = 1_700_000_000

  it('is active without revocation or expiry', () => {
    expect(tokenStatus({ revokedAt: null, expiresAt: null }, now)).toBe('active')
    expect(tokenStatus({ revokedAt: null, expiresAt: now + 1 }, now)).toBe('active')
  })

  it('is expired at and after the expiry second', () => {
    expect(tokenStatus({ revokedAt: null, expiresAt: now }, now)).toBe('expired')
    expect(tokenStatus({ revokedAt: null, expiresAt: now - 1 }, now)).toBe('expired')
  })

  it('prefers revoked over expired', () => {
    expect(tokenStatus({ revokedAt: now - 10, expiresAt: now - 20 }, now)).toBe('revoked')
    expect(tokenStatus({ revokedAt: now - 10, expiresAt: null }, now)).toBe('revoked')
  })
})
