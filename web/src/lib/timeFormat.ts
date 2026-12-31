import { ref } from 'vue'

/** Clock display preference applied to every formatted time in the UI. */
export type TimeFormat = '24h' | '12h'

export const TIME_FORMAT_STORAGE_KEY = 'trickle.timeFormat'
export const DEFAULT_TIME_FORMAT: TimeFormat = '24h'

export const timeFormat = ref<TimeFormat>(DEFAULT_TIME_FORMAT)

export function isTimeFormat(value: unknown): value is TimeFormat {
  return value === '24h' || value === '12h'
}

function readStored(): TimeFormat | null {
  if (typeof window === 'undefined') return null
  try {
    const value = window.localStorage.getItem(TIME_FORMAT_STORAGE_KEY)
    return isTimeFormat(value) ? value : null
  } catch {
    // localStorage can throw in private modes; fall back to the default.
    return null
  }
}

function store(value: TimeFormat): void {
  if (typeof window === 'undefined') return
  try {
    window.localStorage.setItem(TIME_FORMAT_STORAGE_KEY, value)
  } catch {
    // A blocked storage only means the choice is not remembered.
  }
}

export function setTimeFormat(next: TimeFormat): void {
  if (!isTimeFormat(next)) return
  timeFormat.value = next
  store(next)
}

export function toggleTimeFormat(): void {
  setTimeFormat(timeFormat.value === '24h' ? '12h' : '24h')
}

/** Resolves the initial preference before the app mounts (stored value or 24h). */
export function initTimeFormat(): void {
  timeFormat.value = readStored() ?? DEFAULT_TIME_FORMAT
}
