import { readonly, ref } from 'vue'
import { en, zhCN } from './messages'
import type { MessageKey } from './messages'

export type { MessageKey } from './messages'

export const LOCALES = ['zh-CN', 'en'] as const
export type Locale = (typeof LOCALES)[number]

export const LOCALE_LABELS: Readonly<Record<Locale, string>> = {
  'zh-CN': '简体中文',
  en: 'English',
}

const STORAGE_KEY = 'trickle.locale'

/** Fallback for browsers whose language is neither Chinese nor English. */
const FALLBACK: Locale = 'en'

export const locale = ref<Locale>(FALLBACK)
export const currentLocale = readonly(locale)

/** The BCP 47 tag handed to `Intl.*`; the UI only ships these two variants. */
export function localeTag(value: Locale = locale.value): string {
  return value === 'en' ? 'en-US' : 'zh-CN'
}

export function normalizeLocale(value: string | null | undefined): Locale | null {
  if (!value) return null
  const tag = value.trim().toLowerCase()
  if (tag.startsWith('zh')) return 'zh-CN'
  if (tag.startsWith('en')) return 'en'
  return null
}

export function isLocale(value: unknown): value is Locale {
  return value === 'zh-CN' || value === 'en'
}

function readStored(): Locale | null {
  try {
    return normalizeLocale(window.localStorage.getItem(STORAGE_KEY))
  } catch {
    // localStorage can throw in private modes; fall back to detection.
    return null
  }
}

function store(value: Locale): void {
  try {
    window.localStorage.setItem(STORAGE_KEY, value)
  } catch {
    // A blocked storage only means the choice is not remembered.
  }
}

/** Stored choice first, then the browser's ordered language preferences. */
export function detectLocale(): Locale {
  const stored = readStored()
  if (stored) return stored

  const languages =
    typeof navigator !== 'undefined' && navigator.languages.length > 0
      ? navigator.languages
      : typeof navigator !== 'undefined' && navigator.language
        ? [navigator.language]
        : []
  for (const language of languages) {
    const match = normalizeLocale(language)
    if (match) return match
  }
  return FALLBACK
}

function applyDocumentLocale(): void {
  if (typeof document === 'undefined') return
  // `lang` names the language of the document, while `localeTag()` feeds the
  // region-aware `Intl` formatters; English copy is not US-specific.
  document.documentElement.lang = locale.value
  document.title = t('app.title')
  const description = document.querySelector('meta[name="description"]')
  if (description) description.setAttribute('content', t('app.description'))
}

export function setLocale(next: Locale): void {
  if (!isLocale(next)) return
  if (next === locale.value) return
  locale.value = next
  store(next)
  applyDocumentLocale()
}

/** Resolves the initial language before the app mounts. */
export function initLocale(): void {
  locale.value = detectLocale()
  applyDocumentLocale()
}

type MessageParams = Record<string, string | number>

/**
 * Translates a key and replaces `{name}` placeholders. Reading `locale.value`
 * here makes every template/computed that calls `t()` re-render on a switch.
 */
export function t(key: MessageKey, params?: MessageParams): string {
  const table = locale.value === 'en' ? en : zhCN
  let text = table[key] ?? key
  if (params) {
    text = text.replace(/\{(\w+)\}/g, (match, name: string) =>
      Object.prototype.hasOwnProperty.call(params, name) ? String(params[name]) : match,
    )
  }
  return text
}

/** Joins labels with the list separator used by the active language. */
export function formatList(items: readonly string[]): string {
  return items.join(locale.value === 'en' ? ', ' : '、')
}
