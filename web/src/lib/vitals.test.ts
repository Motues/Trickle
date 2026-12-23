import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { locale } from '../i18n'
import {
  SMALL_SAMPLE_THRESHOLD,
  VITAL_METRICS,
  formatVitalValue,
  isSmallSample,
  vitalMetricLabel,
  vitalMetricName,
  vitalRatingLabel,
  vitalThresholdHint,
} from './vitals'

beforeEach(() => {
  locale.value = 'en'
})

afterEach(() => {
  locale.value = 'en'
})

describe('VITAL_METRICS', () => {
  it('lists the five metrics in display order', () => {
    expect(VITAL_METRICS).toEqual(['lcp', 'inp', 'cls', 'fcp', 'ttfb'])
  })
})

describe('formatVitalValue', () => {
  it('formats millisecond metrics and switches to seconds at 1000 ms', () => {
    expect(formatVitalValue('lcp', 0)).toBe('0 ms')
    expect(formatVitalValue('lcp', 999)).toBe('999 ms')
    expect(formatVitalValue('inp', 180.4)).toBe('180.4 ms')
    expect(formatVitalValue('inp', 999.5)).toBe('999.5 ms')
    expect(formatVitalValue('lcp', 1000)).toBe('1 s')
    expect(formatVitalValue('lcp', 2150)).toBe('2.15 s')
    expect(formatVitalValue('lcp', 2500)).toBe('2.5 s')
    expect(formatVitalValue('fcp', 1800.4)).toBe('1.8 s')
    expect(formatVitalValue('ttfb', 800)).toBe('800 ms')
  })

  it('formats CLS as a unitless ratio with two or three decimals', () => {
    expect(formatVitalValue('cls', 0)).toBe('0.00')
    expect(formatVitalValue('cls', 0.08)).toBe('0.08')
    expect(formatVitalValue('cls', 0.1)).toBe('0.10')
    expect(formatVitalValue('cls', 0.105)).toBe('0.105')
    expect(formatVitalValue('cls', 0.25)).toBe('0.25')
    expect(formatVitalValue('cls', 1)).toBe('1.00')
  })

  it('renders an em dash for missing or non-finite values', () => {
    expect(formatVitalValue('lcp', null)).toBe('—')
    expect(formatVitalValue('lcp', undefined)).toBe('—')
    expect(formatVitalValue('lcp', Number.NaN)).toBe('—')
    expect(formatVitalValue('cls', Number.POSITIVE_INFINITY)).toBe('—')
  })

  it('keeps the number format stable across locales', () => {
    locale.value = 'zh-CN'
    expect(formatVitalValue('lcp', 2150)).toBe('2.15 s')
    expect(formatVitalValue('inp', 180)).toBe('180 ms')
    expect(formatVitalValue('cls', 0.105)).toBe('0.105')
  })
})

describe('isSmallSample', () => {
  it('flags present samples below the threshold and ignores zero', () => {
    expect(SMALL_SAMPLE_THRESHOLD).toBe(5)
    expect(isSmallSample(0)).toBe(false)
    expect(isSmallSample(-1)).toBe(false)
    expect(isSmallSample(1)).toBe(true)
    expect(isSmallSample(4)).toBe(true)
    expect(isSmallSample(5)).toBe(false)
    expect(isSmallSample(120)).toBe(false)
  })
})

describe('vital labels', () => {
  it('maps metrics and ratings to localized copy', () => {
    expect(vitalMetricLabel('lcp')).toBe('LCP')
    expect(vitalMetricName('lcp')).toBe('Largest Contentful Paint')
    expect(vitalMetricName('cls')).toBe('Cumulative Layout Shift')
    expect(vitalThresholdHint('lcp')).toBe('Good ≤ 2.5 s, poor > 4 s')
    expect(vitalThresholdHint('cls')).toBe('Good ≤ 0.10, poor > 0.25')
    expect(vitalRatingLabel('good')).toBe('Good')
    expect(vitalRatingLabel('needs-improvement')).toBe('Needs improvement')
    expect(vitalRatingLabel('poor')).toBe('Poor')
    expect(vitalRatingLabel(null)).toBe('—')
    expect(vitalRatingLabel(undefined)).toBe('—')
  })

  it('follows the active language', () => {
    locale.value = 'zh-CN'
    expect(vitalMetricLabel('inp')).toBe('INP')
    expect(vitalMetricName('lcp')).toBe('最大内容绘制')
    expect(vitalThresholdHint('ttfb')).toBe('良好 ≤ 800 ms，较差 > 1.8 s')
    expect(vitalRatingLabel('good')).toBe('良好')
    expect(vitalRatingLabel('needs-improvement')).toBe('有待改进')
    expect(vitalRatingLabel('poor')).toBe('较差')
    expect(vitalRatingLabel(null)).toBe('—')
  })
})
