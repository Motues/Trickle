import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import type { Filter } from '../api/types'
import { locale } from '../i18n'
import { reportsEn } from '../i18n/messages/en/reports'
import { reportsZh } from '../i18n/messages/zh-CN/reports'
import {
  DEFAULT_REPORT_TYPE,
  REPORT_DIMENSIONS,
  REPORT_PAGE_SIZE,
  applyReportDeepLinkFilters,
  findReportDimension,
  parseReportType,
  parseReportsQuery,
  reportFilter,
  reportHasNext,
  reportOffset,
  reportRowFiltered,
  reportsDimensions,
  reportsPath,
  toggleReportFilter,
} from './reports'

beforeEach(() => {
  locale.value = 'en'
})

afterEach(() => {
  locale.value = 'en'
})

describe('REPORT_DIMENSIONS', () => {
  it('maps the five report dimensions to metrics types and filter fields', () => {
    expect(REPORT_DIMENSIONS.map((item) => item.type)).toEqual([
      'entry',
      'exit',
      'screen',
      'language',
      'hostname',
    ])
    expect(REPORT_DIMENSIONS.map((item) => item.filterField)).toEqual([
      'entry_page',
      'exit_page',
      'screen',
      'language',
      'hostname',
    ])
    expect(DEFAULT_REPORT_TYPE).toBe('entry')
    expect(new Set(REPORT_DIMENSIONS.map((item) => item.type)).size).toBe(5)
    expect(new Set(REPORT_DIMENSIONS.map((item) => item.filterField)).size).toBe(5)
  })

  it('localizes dimension labels and follows the active language', () => {
    expect(reportsDimensions().map((item) => item.label)).toEqual([
      'Entry pages',
      'Exit pages',
      'Screen',
      'Language',
      'Hostname',
    ])
    locale.value = 'zh-CN'
    expect(reportsDimensions().map((item) => item.label)).toEqual([
      '入口页',
      '退出页',
      '屏幕',
      '语言',
      '主机名',
    ])
  })
})

describe('report dimension parsing', () => {
  it('parses each report type and falls back to entry for unknown values', () => {
    expect(parseReportType('entry')).toBe('entry')
    expect(parseReportType('exit')).toBe('exit')
    expect(parseReportType('screen')).toBe('screen')
    expect(parseReportType('language')).toBe('language')
    expect(parseReportType('hostname')).toBe('hostname')
    expect(parseReportType('  SCREEN ')).toBe('screen')
    for (const raw of ['', 'path', 'entry_page', 'utm_source', undefined, null, 42]) {
      expect(parseReportType(raw)).toBe('entry')
    }
  })

  it('resolves a dimension and falls back to entry', () => {
    expect(findReportDimension('exit').filterField).toBe('exit_page')
    expect(findReportDimension('hostname').type).toBe('hostname')
    expect(findReportDimension('bogus').type).toBe('entry')
    expect(findReportDimension('path').type).toBe('entry')
  })
})

describe('report filters', () => {
  const entry = findReportDimension('entry')
  const exit = findReportDimension('exit')
  const screen = findReportDimension('screen')
  const language = findReportDimension('language')

  it('builds the exact-match filter for the dimension field', () => {
    expect(reportFilter(entry, '/landing')).toEqual({
      field: 'entry_page',
      op: 'eq',
      value: '/landing',
    })
    expect(reportFilter(exit, '/checkout')).toEqual({
      field: 'exit_page',
      op: 'eq',
      value: '/checkout',
    })
    expect(reportFilter(screen, '1920x1080')).toEqual({
      field: 'screen',
      op: 'eq',
      value: '1920x1080',
    })
    expect(reportFilter(language, 'zh-CN')).toEqual({
      field: 'language',
      op: 'eq',
      value: 'zh-CN',
    })
  })

  it('toggles one row filter on and off without touching other conditions', () => {
    const added = toggleReportFilter([], screen, '1920x1080')
    expect(added).toEqual([{ field: 'screen', op: 'eq', value: '1920x1080' }])
    expect(toggleReportFilter(added, screen, '1920x1080')).toEqual([])

    const current: Filter[] = [
      { field: 'screen', op: 'contains', value: '1920x1080' },
      { field: 'screen', op: 'eq', value: '1920x1080' },
      { field: 'language', op: 'eq', value: 'zh-CN' },
    ]
    expect(toggleReportFilter(current, screen, '1920x1080')).toEqual([current[0], current[2]])
    expect(toggleReportFilter([current[2]], screen, '1920x1080')).toEqual([
      current[2],
      { field: 'screen', op: 'eq', value: '1920x1080' },
    ])
    expect(toggleReportFilter([current[2]], language, 'zh-CN')).toEqual([])
    expect(toggleReportFilter([], language, 'en-US')).toEqual([
      { field: 'language', op: 'eq', value: 'en-US' },
    ])
  })

  it('ignores non-filterable placeholder values', () => {
    const current: Filter[] = [{ field: 'screen', op: 'eq', value: '1920x1080' }]
    for (const value of ['', '(not set)', '(direct)']) {
      const next = toggleReportFilter(current, screen, value)
      expect(next).toEqual(current)
      expect(next).not.toBe(current)
    }
  })

  it('detects whether a row is already filtered for its dimension', () => {
    const current: Filter[] = [
      { field: 'screen', op: 'eq', value: '1920x1080' },
      { field: 'language', op: 'contains', value: 'zh' },
    ]
    expect(reportRowFiltered(current, screen, '1920x1080')).toBe(true)
    expect(reportRowFiltered(current, screen, '1280x720')).toBe(false)
    expect(reportRowFiltered(current, language, 'zh')).toBe(false)
    expect(reportRowFiltered(current, entry, '1920x1080')).toBe(false)
  })
})

describe('report pagination', () => {
  it('computes the API offset for a 1-based page', () => {
    expect(REPORT_PAGE_SIZE).toBe(20)
    expect(reportOffset(1)).toBe(0)
    expect(reportOffset(2)).toBe(20)
    expect(reportOffset(3, 50)).toBe(100)
    expect(reportOffset(0)).toBe(0)
    expect(reportOffset(Number.NaN)).toBe(0)
    expect(reportOffset(2, 0)).toBe(REPORT_PAGE_SIZE)
  })

  it('enables the next page only when the current page is full', () => {
    expect(reportHasNext(REPORT_PAGE_SIZE)).toBe(true)
    expect(reportHasNext(REPORT_PAGE_SIZE - 1)).toBe(false)
    expect(reportHasNext(0)).toBe(false)
    expect(reportHasNext(10, 10)).toBe(true)
    expect(reportHasNext(9, 10)).toBe(false)
  })
})

describe('reports deep links', () => {
  it('parses the dimension and filter from the query string', () => {
    expect(parseReportsQuery({})).toEqual({ type: 'entry', filters: [] })
    expect(parseReportsQuery({ type: 'screen' })).toEqual({ type: 'screen', filters: [] })
    expect(parseReportsQuery({ type: 'exit', filter: 'exit_page:eq:/checkout/done' })).toEqual({
      type: 'exit',
      filters: [{ field: 'exit_page', op: 'eq', value: '/checkout/done' }],
    })
    expect(parseReportsQuery({ filter: 'hostname:eq:example.com' })).toEqual({
      type: 'entry',
      filters: [{ field: 'hostname', op: 'eq', value: 'example.com' }],
    })
  })

  it('falls back to entry for missing or invalid dimensions', () => {
    for (const type of ['', 'bogus', 'path', 'utm_source']) {
      expect(parseReportsQuery({ type }).type).toBe('entry')
    }
    expect(parseReportsQuery({ type: 'exit' }).type).toBe('exit')
  })

  it('keeps colons in filter values and drops malformed conditions', () => {
    expect(parseReportsQuery({ filter: 'path:eq:/docs/a:b' }).filters).toEqual([
      { field: 'path', op: 'eq', value: '/docs/a:b' },
    ])
    expect(parseReportsQuery({ filter: ' language : contains : zh-CN ' }).filters).toEqual([
      { field: 'language', op: 'contains', value: 'zh-CN' },
    ])
    for (const raw of ['language', 'language:eq', 'bogus:eq:x', 'language:between:x', ':eq:x']) {
      expect(parseReportsQuery({ type: 'language', filter: raw }).filters).toEqual([])
    }
  })

  it('accepts repeated values as arrays and uses the first dimension', () => {
    expect(
      parseReportsQuery({
        type: ['exit', 'screen'],
        filter: ['screen:eq:1920x1080', 'language:eq:zh-CN', 'language:broken'],
      }),
    ).toEqual({
      type: 'exit',
      filters: [
        { field: 'screen', op: 'eq', value: '1920x1080' },
        { field: 'language', op: 'eq', value: 'zh-CN' },
      ],
    })
    expect(parseReportsQuery({ type: [], filter: [] })).toEqual({ type: 'entry', filters: [] })
  })

  it('replaces shared filters when the deep link carries one and keeps them otherwise', () => {
    const current: Filter[] = [{ field: 'country', op: 'eq', value: 'CN' }]
    const incoming: Filter[] = [{ field: 'entry_page', op: 'eq', value: '/landing' }]
    const replaced = applyReportDeepLinkFilters(current, incoming)
    expect(replaced).toEqual(incoming)
    expect(replaced).not.toBe(incoming)

    const kept = applyReportDeepLinkFilters(current, [])
    expect(kept).toEqual(current)
    expect(kept).not.toBe(current)
  })

  it('builds the reports path and preserves the filter parameter', () => {
    expect(reportsPath('site-1', 'entry')).toBe('/websites/site-1/reports?type=entry')
    expect(reportsPath('site-1', 'exit', '')).toBe('/websites/site-1/reports?type=exit')
    expect(reportsPath('site-1', 'exit', '   ')).toBe('/websites/site-1/reports?type=exit')

    const path = reportsPath('site 1', 'hostname', 'entry_page:eq:/docs/a:b')
    expect(path.startsWith('/websites/site%201/reports?')).toBe(true)
    const params = new URLSearchParams(path.slice(path.indexOf('?') + 1))
    expect(params.get('type')).toBe('hostname')
    expect(params.get('filter')).toBe('entry_page:eq:/docs/a:b')
  })

  it('round-trips a generated path through parseReportsQuery', () => {
    const path = reportsPath('abc', 'screen', 'screen:eq:1920x1080')
    const params = new URLSearchParams(path.slice(path.indexOf('?') + 1))
    expect(
      parseReportsQuery({
        type: params.get('type') ?? undefined,
        filter: params.get('filter') ?? undefined,
      }),
    ).toEqual({
      type: 'screen',
      filters: [{ field: 'screen', op: 'eq', value: '1920x1080' }],
    })
  })
})

describe('reports messages', () => {
  it('defines exactly the same keys in zh-CN and en', () => {
    expect(Object.keys(reportsEn).sort()).toEqual(Object.keys(reportsZh).sort())
  })

  it('uses the same placeholders in both locales', () => {
    const placeholders = (text: string): string[] =>
      [...text.matchAll(/\{(\w+)\}/g)].map((match) => match[1]).sort()
    for (const key of Object.keys(reportsZh) as (keyof typeof reportsZh)[]) {
      expect(placeholders(reportsEn[key])).toEqual(placeholders(reportsZh[key]))
    }
  })
})
