import { describe, expect, it } from 'vitest'
import { ApiError } from '../api/client'
import {
  datetimeLocalToMillis,
  parseShareFilter,
  parseShareFilters,
  shareFilterParam,
  sharePublicErrorKind,
  shareStatus,
  utf8ByteLength,
} from './share'

describe('share filters', () => {
  it('parses canonical field:op:value conditions, keeping colons in the value', () => {
    expect(parseShareFilter('path:eq:/pricing')).toEqual({
      field: 'path',
      op: 'eq',
      value: '/pricing',
    })
    expect(parseShareFilter(' path : contains : /docs/a:b ')).toEqual({
      field: 'path',
      op: 'contains',
      value: '/docs/a:b',
    })
    expect(parseShareFilter('country:in:CN,US')).toEqual({
      field: 'country',
      op: 'in',
      value: 'CN,US',
    })
  })

  it('drops malformed or unknown conditions instead of rendering broken chips', () => {
    for (const raw of ['', 'path', 'path:eq', ':eq:/x', 'bogus:eq:/x', 'path:between:/x']) {
      expect(parseShareFilter(raw)).toBeNull()
    }
    expect(parseShareFilters(['path:eq:/', 'bogus:eq:x', 'country:neq:US', 'path:eq'])).toEqual([
      { field: 'path', op: 'eq', value: '/' },
      { field: 'country', op: 'neq', value: 'US' },
    ])
  })

  it('serialises the draft condition with the value trimmed', () => {
    expect(shareFilterParam({ field: 'referrer', op: 'eq', value: '  google.com  ' })).toBe(
      'referrer:eq:google.com',
    )
    expect(shareFilterParam({ field: 'country', op: 'in', value: 'CN, US' })).toBe(
      'country:in:CN, US',
    )
  })

  it('accepts the new standard fields, not_contains and validated property paths', () => {
    expect(parseShareFilter('query:not_contains:utm_source=news')).toEqual({
      field: 'query',
      op: 'not_contains',
      value: 'utm_source=news',
    })
    expect(parseShareFilter('title:contains:Pricing')).toEqual({
      field: 'title',
      op: 'contains',
      value: 'Pricing',
    })
    expect(parseShareFilter('distinct_id:eq:user-42')).toEqual({
      field: 'distinct_id',
      op: 'eq',
      value: 'user-42',
    })
    expect(parseShareFilter('sprop.meta.tier:eq:gold')).toEqual({
      field: 'sprop.meta.tier',
      op: 'eq',
      value: 'gold',
    })
    expect(parseShareFilter('gclid:eq:Cj0KCQ')).toEqual({
      field: 'gclid',
      op: 'eq',
      value: 'Cj0KCQ',
    })
    expect(parseShareFilter('li_fat_id:contains:abc')).toEqual({
      field: 'li_fat_id',
      op: 'contains',
      value: 'abc',
    })
    expect(parseShareFilter('prop.a.b.c.d:eq:x')).toBeNull()
    expect(parseShareFilter('sprop.bad-key:eq:x')).toBeNull()
  })
})

describe('share status and form helpers', () => {
  const now = 1_800_000_000_000

  it('derives active, expired and revoked status', () => {
    expect(shareStatus({ expiresAt: null, revokedAt: null }, now)).toBe('active')
    expect(shareStatus({ expiresAt: now + 1, revokedAt: null }, now)).toBe('active')
    expect(shareStatus({ expiresAt: now, revokedAt: null }, now)).toBe('expired')
    expect(shareStatus({ expiresAt: now - 1, revokedAt: null }, now)).toBe('expired')
    // Revocation wins even when the link is also past its expiry.
    expect(shareStatus({ expiresAt: now - 1, revokedAt: now - 2 }, now)).toBe('revoked')
    expect(shareStatus({ expiresAt: null, revokedAt: now }, now)).toBe('revoked')
  })

  it('converts datetime-local input using browser local time', () => {
    expect(datetimeLocalToMillis('')).toBeNull()
    expect(datetimeLocalToMillis('not a date')).toBeNull()
    expect(datetimeLocalToMillis('2030-01-02T03:04')).toBe(new Date(2030, 0, 2, 3, 4).getTime())
  })

  it('counts UTF-8 bytes like the Go password policy', () => {
    expect(utf8ByteLength('abcdefgh')).toBe(8)
    expect(utf8ByteLength('密码密码')).toBe(12)
    expect(utf8ByteLength('密码')).toBe(6)
  })
})

describe('public share error classification', () => {
  it('maps share API responses to page states', () => {
    expect(sharePublicErrorKind(new ApiError('password required', 401, 'password_required'))).toBe(
      'password_required',
    )
    expect(sharePublicErrorKind(new ApiError('invalid password', 401, 'invalid_password'))).toBe(
      'invalid_password',
    )
    expect(sharePublicErrorKind(new ApiError('not found', 404, '404'))).toBe('not_found')
    expect(sharePublicErrorKind(new ApiError('gone', 410, 'share_revoked'))).toBe('unavailable')
    expect(sharePublicErrorKind(new ApiError('gone', 410, 'share_expired'))).toBe('unavailable')
    expect(sharePublicErrorKind(new ApiError('slow', 429, '429'))).toBe('rate_limited')
    expect(sharePublicErrorKind(new ApiError('boom', 500, '500'))).toBe('other')
    expect(sharePublicErrorKind(new Error('network'))).toBe('other')
    expect(sharePublicErrorKind(null)).toBe('other')
  })
})
