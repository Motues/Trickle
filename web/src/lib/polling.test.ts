import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPoller } from './polling'

interface PendingCall {
  signal: AbortSignal
  resolve: () => void
  reject: (error: unknown) => void
}

function deferredRun(): {
  run: (signal: AbortSignal) => Promise<void>
  calls: PendingCall[]
} {
  const calls: PendingCall[] = []
  const run = (signal: AbortSignal): Promise<void> =>
    new Promise<void>((resolve, reject) => {
      calls.push({ signal, resolve, reject })
    })
  return { run, calls }
}

const flush = async (): Promise<void> => {
  await vi.advanceTimersByTimeAsync(0)
}

beforeEach(() => {
  vi.useFakeTimers()
})

afterEach(() => {
  vi.useRealTimers()
})

describe('createPoller', () => {
  it('schedules the next round only after the previous request finishes', async () => {
    const { run, calls } = deferredRun()
    const poller = createPoller({ intervalMs: 5000, maxBackoffMs: 30_000, run })

    poller.start()
    await flush()
    expect(calls).toHaveLength(1)

    // A 10-second backend response must not accumulate concurrent polls.
    await vi.advanceTimersByTimeAsync(10_000)
    expect(calls).toHaveLength(1)

    calls[0].resolve()
    await flush()
    await vi.advanceTimersByTimeAsync(4999)
    expect(calls).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(calls).toHaveLength(2)
  })

  it('backs off exponentially after errors and resets after a success', async () => {
    let attempts = 0
    const onError = vi.fn()
    const run = vi.fn(async () => {
      attempts += 1
      if (attempts <= 2) throw new Error('network down')
    })
    const poller = createPoller({ intervalMs: 5000, maxBackoffMs: 30_000, run, onError })

    poller.start()
    await flush()
    expect(run).toHaveBeenCalledTimes(1)
    expect(onError).toHaveBeenCalledTimes(1)

    await vi.advanceTimersByTimeAsync(4999)
    expect(run).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(run).toHaveBeenCalledTimes(2)
    expect(onError).toHaveBeenCalledTimes(2)

    // Second failure doubles the delay to 10 seconds.
    await vi.advanceTimersByTimeAsync(9999)
    expect(run).toHaveBeenCalledTimes(2)
    await vi.advanceTimersByTimeAsync(1)
    expect(run).toHaveBeenCalledTimes(3)

    // Third attempt succeeds, so the next delay returns to 5 seconds.
    await vi.advanceTimersByTimeAsync(4999)
    expect(run).toHaveBeenCalledTimes(3)
    await vi.advanceTimersByTimeAsync(1)
    expect(run).toHaveBeenCalledTimes(4)
  })

  it('caps the backoff at maxBackoffMs', async () => {
    const run = vi.fn(async () => {
      throw new Error('still down')
    })
    const poller = createPoller({ intervalMs: 5000, maxBackoffMs: 12_000, run, onError: vi.fn() })

    poller.start()
    await flush()
    await vi.advanceTimersByTimeAsync(5000) // 1st retry
    expect(run).toHaveBeenCalledTimes(2)
    await vi.advanceTimersByTimeAsync(10_000) // 2nd retry
    expect(run).toHaveBeenCalledTimes(3)
    await vi.advanceTimersByTimeAsync(12_000) // capped delay
    expect(run).toHaveBeenCalledTimes(4)
    await vi.advanceTimersByTimeAsync(11_999)
    expect(run).toHaveBeenCalledTimes(4)
    await vi.advanceTimersByTimeAsync(1)
    expect(run).toHaveBeenCalledTimes(5)
  })

  it('stop aborts the in-flight request and prevents any further rounds', async () => {
    const { run, calls } = deferredRun()
    const onError = vi.fn()
    const poller = createPoller({ intervalMs: 5000, run, onError })

    poller.start()
    await flush()
    expect(calls).toHaveLength(1)

    poller.stop()
    expect(calls[0].signal.aborted).toBe(true)
    calls[0].reject(new DOMException('Aborted', 'AbortError'))
    await flush()
    await vi.advanceTimersByTimeAsync(60_000)

    expect(calls).toHaveLength(1)
    expect(onError).not.toHaveBeenCalled()
  })

  it('pause suspends scheduling and resume polls immediately', async () => {
    const { run, calls } = deferredRun()
    const poller = createPoller({ intervalMs: 5000, run })

    poller.start()
    await flush()
    calls[0].resolve()
    await flush()

    poller.pause()
    await vi.advanceTimersByTimeAsync(20_000)
    expect(calls).toHaveLength(1)

    poller.resume()
    await flush()
    expect(calls).toHaveLength(2)
    calls[1].resolve()
    await flush()
    await vi.advanceTimersByTimeAsync(5000)
    expect(calls).toHaveLength(3)
  })

  it('refresh never overlaps an in-flight round', async () => {
    const { run, calls } = deferredRun()
    const poller = createPoller({ intervalMs: 5000, run })

    poller.start()
    await flush()
    const pending = poller.refresh()
    await flush()
    expect(calls).toHaveLength(1)

    calls[0].resolve()
    await pending
    await flush()
    await vi.advanceTimersByTimeAsync(5000)
    expect(calls).toHaveLength(2)
  })

  it('refresh runs immediately instead of waiting for the backoff', async () => {
    let fail = true
    const run = vi.fn(async () => {
      if (fail) throw new Error('down')
    })
    const poller = createPoller({
      intervalMs: 5000,
      maxBackoffMs: 30_000,
      run,
      onError: vi.fn(),
    })

    poller.start()
    await flush()
    expect(run).toHaveBeenCalledTimes(1)

    fail = false
    await poller.refresh()
    expect(run).toHaveBeenCalledTimes(2)

    await vi.advanceTimersByTimeAsync(4999)
    expect(run).toHaveBeenCalledTimes(2)
    await vi.advanceTimersByTimeAsync(1)
    expect(run).toHaveBeenCalledTimes(3)
  })
})
