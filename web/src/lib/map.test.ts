import { afterEach, describe, expect, it } from 'vitest'
import { locale } from '../i18n'
import { CHINA_GROUP, CHINA_REGIONS, chinaFilterLabel, chinaNote, isChinaGroup } from './map'

afterEach(() => {
  locale.value = 'en'
})

describe('China map grouping', () => {
  it('groups CN with Taiwan, Hong Kong, and Macao', () => {
    expect(CHINA_REGIONS).toEqual(['TW', 'HK', 'MO'])
    expect(CHINA_GROUP).toEqual(['CN', 'TW', 'HK', 'MO'])
  })

  it('recognises the grouped country filter in any order or case', () => {
    expect(isChinaGroup(['CN', 'TW', 'HK', 'MO'])).toBe(true)
    expect(isChinaGroup(['mo', 'hk', 'tw', 'cn'])).toBe(true)
    expect(isChinaGroup([' CN ', 'tw', 'Hk', ' mo'])).toBe(true)
  })

  it('rejects incomplete, extra, duplicate, or different groups', () => {
    expect(isChinaGroup([])).toBe(false)
    expect(isChinaGroup(['CN', 'TW', 'HK'])).toBe(false)
    expect(isChinaGroup(['CN', 'TW', 'HK', 'MO', 'JP'])).toBe(false)
    expect(isChinaGroup(['CN', 'CN', 'HK', 'MO'])).toBe(false)
    expect(isChinaGroup(['CN', 'TW', 'HK', 'US'])).toBe(false)
    expect(isChinaGroup(['CN', 'TW', 'HK', ''])).toBe(false)
  })

  it('labels the group and note in the active language', () => {
    locale.value = 'en'
    expect(chinaNote()).toBe('Includes Taiwan, Hong Kong and Macao')
    expect(chinaFilterLabel()).toBe('China (incl. Taiwan, Hong Kong & Macao)')

    locale.value = 'zh-CN'
    expect(chinaNote()).toBe('含中国台湾、中国香港、中国澳门')
    expect(chinaFilterLabel()).toBe('中国（含台港澳）')
  })
})
