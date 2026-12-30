import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { locale } from '../i18n'
import {
  ERROR_STATUSES,
  ERROR_STATUS_TABS,
  errorStatusActions,
  errorStatusLabel,
  errorStatusTabs,
  isErrorStatus,
} from './error-status'

beforeEach(() => {
  locale.value = 'en'
})

afterEach(() => {
  locale.value = 'en'
})

describe('ERROR_STATUSES', () => {
  it('lists the three API statuses in display order', () => {
    expect(ERROR_STATUSES).toEqual(['unresolved', 'resolved', 'ignored'])
  })
})

describe('error status filters', () => {
  it('defines all plus the three statuses', () => {
    expect(ERROR_STATUS_TABS.map((tab) => tab.value)).toEqual([
      '',
      'unresolved',
      'resolved',
      'ignored',
    ])
    expect(ERROR_STATUS_TABS.map((tab) => tab.labelKey)).toEqual([
      'errorsView.statusAll',
      'errorsView.statusUnresolved',
      'errorsView.statusResolved',
      'errorsView.statusIgnored',
    ])
  })

  it('localizes tab labels and follows the active language', () => {
    expect(errorStatusTabs().map((tab) => tab.label)).toEqual([
      'All',
      'Unresolved',
      'Resolved',
      'Ignored',
    ])
    locale.value = 'zh-CN'
    expect(errorStatusTabs().map((tab) => tab.label)).toEqual([
      '全部',
      '未解决',
      '已解决',
      '已忽略',
    ])
  })

  it('narrows incoming status strings', () => {
    for (const status of ERROR_STATUSES) expect(isErrorStatus(status)).toBe(true)
    expect(isErrorStatus('')).toBe(false)
    expect(isErrorStatus('RESOLVED')).toBe(false)
    expect(isErrorStatus('open')).toBe(false)
  })
})

describe('error status labels', () => {
  it('localizes every status and falls back safely', () => {
    expect(errorStatusLabel('unresolved')).toBe('Unresolved')
    expect(errorStatusLabel('resolved')).toBe('Resolved')
    expect(errorStatusLabel('ignored')).toBe('Ignored')
    locale.value = 'zh-CN'
    expect(errorStatusLabel('unresolved')).toBe('未解决')
    expect(errorStatusLabel('resolved')).toBe('已解决')
    expect(errorStatusLabel('ignored')).toBe('已忽略')
    expect(errorStatusLabel('unknown' as never)).toBe('未解决')
  })
})

describe('error status actions', () => {
  it('offers resolve and ignore for unresolved issues', () => {
    expect(errorStatusActions('unresolved')).toEqual([
      { status: 'resolved', labelKey: 'errorsView.actionResolve' },
      { status: 'ignored', labelKey: 'errorsView.actionIgnore' },
    ])
  })

  it('reopens resolved and ignored issues', () => {
    expect(errorStatusActions('resolved')).toEqual([
      { status: 'unresolved', labelKey: 'errorsView.actionReopen' },
    ])
    expect(errorStatusActions('ignored')).toEqual([
      { status: 'unresolved', labelKey: 'errorsView.actionReopen' },
    ])
  })

  it('falls back to reopen for an unknown state', () => {
    expect(errorStatusActions('stale' as never)).toEqual([
      { status: 'unresolved', labelKey: 'errorsView.actionReopen' },
    ])
  })
})
