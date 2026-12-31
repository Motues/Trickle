import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { locale } from '../i18n'
import {
  UTM_DIMENSIONS,
  UTM_PAGE_SIZE,
  findUtmDimension,
  utmDimensions,
  utmFilter,
  utmHasNext,
  utmOffset,
} from './utm'

beforeEach(() => {
  locale.value = 'en'
})

afterEach(() => {
  locale.value = 'en'
})

describe('UTM_DIMENSIONS', () => {
  it('defines the UTM and click-ID dimensions in display order', () => {
    expect(UTM_DIMENSIONS.map((item) => item.key)).toEqual([
      'source',
      'medium',
      'campaign',
      'content',
      'term',
      'gclid',
      'fbclid',
      'msclkid',
      'ttclid',
      'li_fat_id',
      'twclid',
    ])
    expect(UTM_DIMENSIONS.map((item) => item.type)).toEqual([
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
    ])
    expect(UTM_DIMENSIONS.map((item) => item.filterField)).toEqual([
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
    ])
  })

  it('groups classic UTM parameters separately from click IDs', () => {
    expect(UTM_DIMENSIONS.map((item) => item.group)).toEqual([
      'utm',
      'utm',
      'utm',
      'utm',
      'utm',
      'click',
      'click',
      'click',
      'click',
      'click',
      'click',
    ])
  })

  it('maps every dimension to its own label key and filter field', () => {
    expect(UTM_DIMENSIONS.map((item) => item.labelKey)).toEqual([
      'utm.tab.source',
      'utm.tab.medium',
      'utm.tab.campaign',
      'utm.tab.content',
      'utm.tab.term',
      'utm.tab.gclid',
      'utm.tab.fbclid',
      'utm.tab.msclkid',
      'utm.tab.ttclid',
      'utm.tab.li_fat_id',
      'utm.tab.twclid',
    ])
    for (const dimension of UTM_DIMENSIONS) {
      expect(dimension.filterField).toBe(dimension.type)
    }
    expect(new Set(UTM_DIMENSIONS.map((item) => item.type)).size).toBe(11)
    expect(new Set(UTM_DIMENSIONS.map((item) => item.key)).size).toBe(11)
  })

  it('localizes tab labels and follows the active language', () => {
    expect(utmDimensions().map((item) => item.label)).toEqual([
      'Source',
      'Medium',
      'Campaign',
      'Content',
      'Term',
      'Google Ads click ID (gclid)',
      'Meta click ID (fbclid)',
      'Microsoft Ads click ID (msclkid)',
      'TikTok click ID (ttclid)',
      'LinkedIn click ID (li_fat_id)',
      'X/Twitter click ID (twclid)',
    ])
    locale.value = 'zh-CN'
    expect(utmDimensions().map((item) => item.label)).toEqual([
      '来源',
      '媒介',
      '广告系列',
      '内容',
      '关键词',
      'Google Ads 点击 ID (gclid)',
      'Meta 点击 ID (fbclid)',
      '微软广告点击 ID (msclkid)',
      'TikTok 点击 ID (ttclid)',
      '领英点击 ID (li_fat_id)',
      'X/Twitter 点击 ID (twclid)',
    ])
  })
})

describe('UTM helpers', () => {
  it('resolves a dimension by metric type and falls back to source', () => {
    expect(findUtmDimension('utm_campaign').key).toBe('campaign')
    expect(findUtmDimension('utm_term').type).toBe('utm_term')
    expect(findUtmDimension('gclid').key).toBe('gclid')
    expect(findUtmDimension('gclid').filterField).toBe('gclid')
    expect(findUtmDimension('twclid').group).toBe('click')
    expect(findUtmDimension('path').key).toBe('source')
    expect(findUtmDimension('unknown').type).toBe('utm_source')
  })

  it('builds the exact-match filter for a row value', () => {
    const campaign = findUtmDimension('utm_campaign')
    expect(utmFilter(campaign, 'spring-sale')).toEqual({
      field: 'utm_campaign',
      op: 'eq',
      value: 'spring-sale',
    })
  })

  it('computes the API offset for a 1-based page', () => {
    expect(UTM_PAGE_SIZE).toBe(20)
    expect(utmOffset(1)).toBe(0)
    expect(utmOffset(2)).toBe(20)
    expect(utmOffset(3, 50)).toBe(100)
    expect(utmOffset(0)).toBe(0)
    expect(utmOffset(Number.NaN)).toBe(0)
    expect(utmOffset(2, 0)).toBe(UTM_PAGE_SIZE)
  })

  it('enables the next page only when the current page is full', () => {
    expect(utmHasNext(UTM_PAGE_SIZE)).toBe(true)
    expect(utmHasNext(UTM_PAGE_SIZE - 1)).toBe(false)
    expect(utmHasNext(0)).toBe(false)
    expect(utmHasNext(10, 10)).toBe(true)
    expect(utmHasNext(9, 10)).toBe(false)
  })
})
