type StopFn = () => void

const activePollers = new Set<StopFn>()

export function registerPoller(stopFn: StopFn): () => void {
  activePollers.add(stopFn)
  return () => {
    activePollers.delete(stopFn)
  }
}

export function stopAllPollers(): void {
  for (const stop of Array.from(activePollers)) {
    try {
      stop()
    } catch {
      // ignore individual cleanup errors
    }
  }
  activePollers.clear()
}

export interface PollerOptions {
  intervalMs?: number
  onTick: () => Promise<boolean | number | void>
  onError?: (err: unknown) => void
}

/**
 * Starts a managed async poller.
 * - Return `false` from `onTick` to stop polling cleanly.
 * - Return a positive number to override the next poll delay (e.g. server `poll_after_ms`).
 * - Automatically stopped if `stopAllPollers()` is triggered (e.g. 401 session termination).
 */
export function startPoller(options: PollerOptions): () => void {
  let stopped = false
  let timer: number | undefined
  let unregister: (() => void) | null = null

  const stop = () => {
    if (stopped) return
    stopped = true
    if (timer !== undefined) {
      window.clearTimeout(timer)
      timer = undefined
    }
    if (unregister) {
      unregister()
      unregister = null
    }
  }

  unregister = registerPoller(stop)

  const run = async () => {
    if (stopped) return
    try {
      const result = await options.onTick()
      if (stopped || result === false) {
        stop()
        return
      }
      const nextDelay =
        typeof result === 'number' && result >= 300
          ? result
          : (options.intervalMs ?? 2000)
      timer = window.setTimeout(run, nextDelay)
    } catch (err) {
      if (stopped) return
      options.onError?.(err)
      stop()
    }
  }

  void run()
  return stop
}
