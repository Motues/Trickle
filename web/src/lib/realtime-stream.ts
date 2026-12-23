export interface RealtimeStreamHandlers {
  onData: (payload: unknown) => void
  onFallback: () => void
  /** Consecutive reconnect errors before falling back to polling. */
  failureLimit?: number
}

/**
 * Opens the realtime SSE stream and returns an idempotent stop function. If
 * EventSource is unavailable, or the stream errors repeatedly or is closed by
 * the server, it calls onFallback once so the caller can switch to polling.
 * Normal EventSource reconnects (readyState CONNECTING) are allowed up to the
 * failure limit instead of immediately giving up.
 */
export function openRealtimeStream(url: string, handlers: RealtimeStreamHandlers): () => void {
  if (typeof EventSource === 'undefined') {
    handlers.onFallback()
    return () => {}
  }
  let stopped = false
  let failures = 0
  const source = new EventSource(url)
  const limit = handlers.failureLimit ?? 2

  const stop = (): void => {
    if (stopped) return
    stopped = true
    source.removeEventListener('realtime', onMessage)
    source.removeEventListener('error', onError)
    source.close()
  }
  const onMessage = (event: Event): void => {
    failures = 0
    const message = event as MessageEvent
    try {
      handlers.onData(JSON.parse(String(message.data)))
    } catch {
      // Ignore a malformed frame; the connection stays usable.
    }
  }
  const onError = (): void => {
    failures += 1
    if (source.readyState === 2 || failures >= limit) {
      stop()
      handlers.onFallback()
    }
  }
  source.addEventListener('realtime', onMessage)
  source.addEventListener('error', onError)
  return stop
}
