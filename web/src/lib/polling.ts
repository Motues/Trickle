/** One request performed by a poller. A rejection marks the round as failed. */
export type PollRun = (signal: AbortSignal) => Promise<void>

export interface PollerOptions {
  /** Delay after a successful round, and the first delay after a failure. */
  intervalMs: number
  /** Upper bound for the exponential retry backoff. Defaults to 8x interval. */
  maxBackoffMs?: number
  run: PollRun
  /** Called for failures that were not caused by stopping the poller. */
  onError?: (error: unknown) => void
}

export interface Poller {
  start(): void
  stop(): void
  pause(): void
  resume(): void
  /** Runs a round immediately unless one is already in flight. */
  refresh(): Promise<void>
}

/**
 * Serial poll loop: the next round is scheduled only after the previous one
 * settles, so a slow backend never causes overlapping requests. Failed rounds
 * back off exponentially; stopping aborts the in-flight request and stops all
 * future scheduling. Pausing (a hidden tab) only suspends scheduling.
 */
export function createPoller(options: PollerOptions): Poller {
  const maxBackoff = options.maxBackoffMs ?? options.intervalMs * 8
  let stopped = false
  let paused = false
  let failures = 0
  let timer: ReturnType<typeof setTimeout> | null = null
  let controller: AbortController | null = null
  let inFlight: Promise<void> | null = null

  const clearTimer = (): void => {
    if (timer !== null) {
      clearTimeout(timer)
      timer = null
    }
  }

  const nextDelay = (): number => {
    if (failures === 0) return options.intervalMs
    const exponent = Math.min(failures - 1, 10)
    return Math.min(maxBackoff, options.intervalMs * 2 ** exponent)
  }

  const schedule = (): void => {
    clearTimer()
    if (stopped || paused) return
    timer = setTimeout(() => {
      timer = null
      void tick()
    }, nextDelay())
  }

  const tick = (): Promise<void> => {
    if (stopped || paused) return Promise.resolve()
    if (inFlight) return inFlight
    clearTimer()
    const ctrl = new AbortController()
    controller = ctrl
    const execute = async (): Promise<void> => {
      // Yield once so inFlight is assigned even if run throws synchronously.
      await Promise.resolve()
      if (stopped || paused) {
        if (controller === ctrl) controller = null
        inFlight = null
        return
      }
      try {
        await options.run(ctrl.signal)
        if (!stopped) failures = 0
      } catch (error) {
        if (stopped || ctrl.signal.aborted) return
        failures += 1
        options.onError?.(error)
      } finally {
        if (controller === ctrl) controller = null
        inFlight = null
        if (!stopped && !paused) schedule()
      }
    }
    const promise = execute()
    inFlight = promise
    return promise
  }

  return {
    start(): void {
      if (inFlight || timer !== null) return
      stopped = false
      paused = false
      void tick()
    },
    stop(): void {
      stopped = true
      clearTimer()
      controller?.abort()
      controller = null
    },
    pause(): void {
      if (stopped) return
      paused = true
      clearTimer()
    },
    resume(): void {
      if (stopped) return
      if (!paused) {
        void tick()
        return
      }
      paused = false
      void tick()
    },
    refresh(): Promise<void> {
      if (stopped || paused) return Promise.resolve()
      if (inFlight) return inFlight
      clearTimer()
      return tick()
    },
  }
}
