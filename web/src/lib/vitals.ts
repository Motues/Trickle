import type { VitalMetric, VitalRating } from '../api/types'
import type { MessageKey } from '../i18n'
import { localeTag, t } from '../i18n'

/** Ordered metrics used by the cards and every breakdown table. */
export const VITAL_METRICS: readonly VitalMetric[] = ['lcp', 'inp', 'cls', 'fcp', 'ttfb']

/**
 * Below five samples a p75 is easy to misread: one slow visitor can move the
 * 75th percentile by a whole rank. The API hides pages below this threshold by
 * default; the UI uses the same number for its warnings.
 */
export const SMALL_SAMPLE_THRESHOLD = 5

const METRIC_LABEL_KEYS: Record<VitalMetric, MessageKey> = {
  lcp: 'vitals.metric.lcp',
  inp: 'vitals.metric.inp',
  cls: 'vitals.metric.cls',
  fcp: 'vitals.metric.fcp',
  ttfb: 'vitals.metric.ttfb',
}

const METRIC_NAME_KEYS: Record<VitalMetric, MessageKey> = {
  lcp: 'vitals.metric.lcpName',
  inp: 'vitals.metric.inpName',
  cls: 'vitals.metric.clsName',
  fcp: 'vitals.metric.fcpName',
  ttfb: 'vitals.metric.ttfbName',
}

const THRESHOLD_KEYS: Record<VitalMetric, MessageKey> = {
  lcp: 'vitals.threshold.lcp',
  inp: 'vitals.threshold.inp',
  cls: 'vitals.threshold.cls',
  fcp: 'vitals.threshold.fcp',
  ttfb: 'vitals.threshold.ttfb',
}

const RATING_KEYS: Record<VitalRating, MessageKey> = {
  good: 'vitals.rating.good',
  'needs-improvement': 'vitals.rating.needsImprovement',
  poor: 'vitals.rating.poor',
}

/** Short metric name, e.g. "LCP". */
export function vitalMetricLabel(metric: VitalMetric): string {
  return t(METRIC_LABEL_KEYS[metric])
}

/** Full metric name, e.g. "Largest Contentful Paint". */
export function vitalMetricName(metric: VitalMetric): string {
  return t(METRIC_NAME_KEYS[metric])
}

/** Human-readable rating thresholds for tooltips and card footnotes. */
export function vitalThresholdHint(metric: VitalMetric): string {
  return t(THRESHOLD_KEYS[metric])
}

/** Rating copy; a missing rating (no samples) renders as an em dash. */
export function vitalRatingLabel(rating: VitalRating | null | undefined): string {
  return rating ? t(RATING_KEYS[rating]) : '—'
}

/** True for a present but small sample set; zero samples are shown as empty. */
export function isSmallSample(samples: number): boolean {
  return samples > 0 && samples < SMALL_SAMPLE_THRESHOLD
}

const msFormatters = new Map<string, Intl.NumberFormat>()
const secondFormatters = new Map<string, Intl.NumberFormat>()
const clsFormatters = new Map<string, Intl.NumberFormat>()

function formatter(
  cache: Map<string, Intl.NumberFormat>,
  options: Intl.NumberFormatOptions,
): Intl.NumberFormat {
  const tag = localeTag()
  let instance = cache.get(tag)
  if (!instance) {
    instance = new Intl.NumberFormat(tag, options)
    cache.set(tag, instance)
  }
  return instance
}

/**
 * Formats a stored vital value. LCP/INP/FCP/TTFB are stored in milliseconds
 * and switch to seconds from 1000 ms; CLS is a unitless ratio shown with two
 * or three decimals. Null and non-finite values render as an em dash.
 */
export function formatVitalValue(metric: VitalMetric, value: number | null | undefined): string {
  if (value === null || value === undefined || !Number.isFinite(value)) return '—'
  if (metric === 'cls') {
    return formatter(clsFormatters, {
      minimumFractionDigits: 2,
      maximumFractionDigits: 3,
    }).format(value)
  }
  if (Math.abs(value) >= 1000) {
    const seconds = formatter(secondFormatters, { maximumFractionDigits: 2 }).format(value / 1000)
    return `${seconds} s`
  }
  return `${formatter(msFormatters, { maximumFractionDigits: 1 }).format(value)} ms`
}
