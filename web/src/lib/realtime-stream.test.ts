import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { openRealtimeStream } from './realtime-stream'

class FakeEventSource {
  static instances: FakeEventSource[] = []
  readonly url: string
  readyState = 0
  closed = false
  private listeners = new Map<string, Set<(event: Event) => void>>()

  constructor(url: string) {
    this.url = url
    FakeEventSource.instances.push(this)
  }

  addEventListener(type: string, listener: (event: Event) => void): void {
    const set = this.listeners.get(type) ?? new Set()
    set.add(listener)
    this.listeners.set(type, set)
  }

  removeEventListener(type: string, listener: (event: Event) => void): void {
    this.listeners.get(type)?.delete(listener)
  }

  emit(type: string, data = ''): void {
    for (const listener of [...(this.listeners.get(type) ?? [])]) {
      listener({ data } as MessageEvent)
    }
  }

  close(): void {
    this.closed = true
    this.readyState = 2
  }
}

describe('openRealtimeStream', () => {
  const original = globalThis.EventSource

  beforeEach(() => {
    FakeEventSource.instances = []
    vi.stubGlobal('EventSource', FakeEventSource)
  })

  afterEach(() => {
    vi.stubGlobal('EventSource', original)
  })

  it('parses realtime events and ignores malformed frames', () => {
    const onData = vi.fn()
    const onFallback = vi.fn()
    openRealtimeStream('/api/websites/site-1/realtime/stream?minutes=5', { onData, onFallback })
    const source = FakeEventSource.instances[0]
    expect(source.url).toBe('/api/websites/site-1/realtime/stream?minutes=5')
    source.emit('realtime', '{"visitors":3}')
    source.emit('realtime', 'not json')
    expect(onData).toHaveBeenCalledWith({ visitors: 3 })
    expect(onData).toHaveBeenCalledTimes(1)
    expect(onFallback).not.toHaveBeenCalled()
  })

  it('falls back after repeated reconnect errors and stops cleanly', () => {
    const onData = vi.fn()
    const onFallback = vi.fn()
    const stop = openRealtimeStream('/stream', { onData, onFallback, failureLimit: 2 })
    const source = FakeEventSource.instances[0]
    source.emit('error')
    expect(onFallback).not.toHaveBeenCalled()
    source.emit('realtime', '{"visitors":1}')
    source.emit('error')
    expect(onFallback).not.toHaveBeenCalled()
    source.emit('error')
    expect(onFallback).toHaveBeenCalledTimes(1)
    expect(source.closed).toBe(true)
    stop()
    source.emit('realtime', '{"visitors":9}')
    expect(onData).toHaveBeenCalledTimes(1)
  })

  it('falls back immediately when the server closes the stream', () => {
    const onFallback = vi.fn()
    openRealtimeStream('/stream', { onData: vi.fn(), onFallback })
    const source = FakeEventSource.instances[0]
    source.readyState = 2
    source.emit('error')
    expect(onFallback).toHaveBeenCalledTimes(1)
  })

  it('falls back immediately when EventSource is unavailable', () => {
    vi.stubGlobal('EventSource', undefined)
    const onFallback = vi.fn()
    const stop = openRealtimeStream('/stream', { onData: vi.fn(), onFallback })
    expect(onFallback).toHaveBeenCalledTimes(1)
    expect(() => stop()).not.toThrow()
  })
})
