import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  DEFAULT_TIME_FORMAT,
  TIME_FORMAT_STORAGE_KEY,
  initTimeFormat,
  isTimeFormat,
  setTimeFormat,
  timeFormat,
  toggleTimeFormat,
} from './timeFormat'

function fakeStorage(initial: Record<string, string> = {}) {
  const data = new Map(Object.entries(initial))
  return {
    getItem: vi.fn((key: string) => data.get(key) ?? null),
    setItem: vi.fn((key: string, value: string) => {
      data.set(key, value)
    }),
    data,
  }
}

let storage: ReturnType<typeof fakeStorage>

beforeEach(() => {
  timeFormat.value = '24h'
  storage = fakeStorage()
  vi.stubGlobal('window', { localStorage: storage })
})

afterEach(() => {
  vi.unstubAllGlobals()
  timeFormat.value = '24h'
})

describe('time format preference', () => {
  it('defaults to 24 hours when nothing is stored', () => {
    expect(DEFAULT_TIME_FORMAT).toBe('24h')
    expect(TIME_FORMAT_STORAGE_KEY).toBe('trickle.timeFormat')
    expect(timeFormat.value).toBe('24h')

    initTimeFormat()

    expect(timeFormat.value).toBe('24h')
    expect(storage.getItem).toHaveBeenCalledWith('trickle.timeFormat')
  })

  it('accepts only 24h and 12h values', () => {
    expect(isTimeFormat('24h')).toBe(true)
    expect(isTimeFormat('12h')).toBe(true)
    for (const value of ['', '24', '12', 'AM', null, undefined, 24, {}]) {
      expect(isTimeFormat(value)).toBe(false)
    }
  })

  it('restores a stored 12-hour choice and ignores invalid stored values', () => {
    vi.stubGlobal('window', { localStorage: fakeStorage({ 'trickle.timeFormat': '12h' }) })
    initTimeFormat()
    expect(timeFormat.value).toBe('12h')

    vi.stubGlobal('window', { localStorage: fakeStorage({ 'trickle.timeFormat': 'bogus' }) })
    initTimeFormat()
    expect(timeFormat.value).toBe('24h')
  })

  it('updates the preference and persists it to localStorage', () => {
    setTimeFormat('12h')
    expect(timeFormat.value).toBe('12h')
    expect(storage.setItem).toHaveBeenCalledWith('trickle.timeFormat', '12h')
    expect(storage.data.get('trickle.timeFormat')).toBe('12h')

    setTimeFormat('24h')
    expect(timeFormat.value).toBe('24h')
    expect(storage.data.get('trickle.timeFormat')).toBe('24h')
  })

  it('ignores invalid values passed to setTimeFormat', () => {
    setTimeFormat('12h')
    setTimeFormat('nope' as never)
    expect(timeFormat.value).toBe('12h')
    expect(storage.setItem).toHaveBeenCalledTimes(1)
  })

  it('toggles between 24-hour and 12-hour modes', () => {
    toggleTimeFormat()
    expect(timeFormat.value).toBe('12h')
    expect(storage.data.get('trickle.timeFormat')).toBe('12h')

    toggleTimeFormat()
    expect(timeFormat.value).toBe('24h')
    expect(storage.data.get('trickle.timeFormat')).toBe('24h')
  })

  it('still works when localStorage is blocked', () => {
    const blocked = {
      getItem: vi.fn(() => {
        throw new Error('blocked')
      }),
      setItem: vi.fn(() => {
        throw new Error('blocked')
      }),
    }
    vi.stubGlobal('window', { localStorage: blocked })

    expect(() => initTimeFormat()).not.toThrow()
    expect(timeFormat.value).toBe('24h')
    expect(() => setTimeFormat('12h')).not.toThrow()
    expect(timeFormat.value).toBe('12h')
  })

  it('works without a window object (server-side rendering)', () => {
    vi.unstubAllGlobals()
    expect(() => initTimeFormat()).not.toThrow()
    expect(timeFormat.value).toBe('24h')
    expect(() => setTimeFormat('12h')).not.toThrow()
    expect(timeFormat.value).toBe('12h')
  })
})
