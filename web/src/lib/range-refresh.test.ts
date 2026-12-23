import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { locale } from '../i18n'
import {
  RANGE_REFRESH_INTERVAL,
  currentRange,
  refreshRange,
  setCustomRange,
  setRangePreset,
  setRangeTimezone,
  startRangeAutoRefresh,
} from './range'

const MINUTE = 60 * 1000
const NOW = Date.UTC(2026, 5, 15, 12, 30, 0)

class EventTargetStub {
  private listeners = new Map<string, Set<() => void>>()
  addEventListener(type: string, listener: () => void): void {
    if (!this.listeners.has(type)) this.listeners.set(type, new Set())
    this.listeners.get(type)!.add(listener)
  }
  removeEventListener(type: string, listener: () => void): void {
    this.listeners.get(type)?.delete(listener)
  }
  emit(type: string): void {
    for (const listener of this.listeners.get(type) ?? []) listener()
  }
}

class DocumentStub extends EventTargetStub {
  visibilityState: DocumentVisibilityState = 'visible'
}

let stops: Array<() => void> = []
let doc: DocumentStub
let win: EventTargetStub

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(NOW)
  locale.value = 'en'
  setRangePreset('24h')
  setRangeTimezone('UTC')
  refreshRange()
  doc = new DocumentStub()
  win = new EventTargetStub()
  vi.stubGlobal('document', doc)
  vi.stubGlobal('window', win)
  stops = []
})

afterEach(() => {
  for (const stop of stops) stop()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

describe('range auto refresh', () => {
  it('re-anchors relative presets while the page stays visible', () => {
    stops.push(startRangeAutoRefresh())
    vi.advanceTimersByTime(RANGE_REFRESH_INTERVAL)
    expect(currentRange.value).toEqual({
      startAt: NOW + RANGE_REFRESH_INTERVAL - 24 * 60 * MINUTE,
      endAt: NOW + RANGE_REFRESH_INTERVAL,
      preset: '24h',
    })
  })

  it('stops refreshing while hidden and catches up when visible again', () => {
    stops.push(startRangeAutoRefresh())
    expect(currentRange.value.endAt).toBe(NOW)
    doc.visibilityState = 'hidden'
    doc.emit('visibilitychange')
    vi.advanceTimersByTime(3 * RANGE_REFRESH_INTERVAL)

    expect(currentRange.value.endAt).toBe(NOW)

    const later = Date.now()
    doc.visibilityState = 'visible'
    doc.emit('visibilitychange')
    expect(currentRange.value.endAt).toBe(later)

    vi.advanceTimersByTime(RANGE_REFRESH_INTERVAL)
    expect(currentRange.value.endAt).toBe(later + RANGE_REFRESH_INTERVAL)
  })

  it('re-anchors when the window regains focus', () => {
    stops.push(startRangeAutoRefresh())
    vi.setSystemTime(NOW + 2 * MINUTE)
    win.emit('focus')
    expect(currentRange.value.endAt).toBe(NOW + 2 * MINUTE)
  })

  it('never moves a custom range', () => {
    const startAt = NOW - 3 * 60 * MINUTE
    const endAt = NOW - 60 * MINUTE
    expect(setCustomRange(startAt, endAt)).toBeNull()
    stops.push(startRangeAutoRefresh())

    vi.advanceTimersByTime(3 * RANGE_REFRESH_INTERVAL)
    win.emit('focus')

    expect(currentRange.value).toEqual({ startAt, endAt, preset: 'custom' })
  })

  it('is idempotent and stops cleanly', () => {
    const stop = startRangeAutoRefresh()
    stops.push(stop)
    expect(startRangeAutoRefresh()).toBe(stop)
    expect(currentRange.value.endAt).toBe(NOW)
    stop()
    vi.advanceTimersByTime(3 * RANGE_REFRESH_INTERVAL)
    expect(currentRange.value.endAt).toBe(NOW)
  })
})
