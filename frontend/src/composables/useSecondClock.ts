import { getCurrentScope, onScopeDispose, readonly, ref, type Ref } from 'vue'

const sharedNow = ref(Date.now())
let subscribers = 0
let timer: number | undefined
let visibilityBound = false

function isDocumentHidden(): boolean {
  return typeof document !== 'undefined' && document.hidden === true
}

function startTimer(): void {
  if (timer !== undefined || typeof window === 'undefined' || isDocumentHidden()) return
  sharedNow.value = Date.now()
  timer = window.setInterval(() => {
    sharedNow.value = Date.now()
  }, 1000)
}

function stopTimer(): void {
  if (timer === undefined || typeof window === 'undefined') return
  window.clearInterval(timer)
  timer = undefined
}

function handleVisibilityChange(): void {
  if (isDocumentHidden()) {
    stopTimer()
  } else if (subscribers > 0) {
    startTimer()
  }
}

function bindVisibility(): void {
  if (visibilityBound || typeof document === 'undefined') return
  document.addEventListener('visibilitychange', handleVisibilityChange)
  visibilityBound = true
}

function unbindVisibility(): void {
  if (!visibilityBound || typeof document === 'undefined') return
  document.removeEventListener('visibilitychange', handleVisibilityChange)
  visibilityBound = false
}

function releaseSubscriber(): void {
  if (subscribers <= 0) return
  subscribers -= 1
  if (subscribers === 0) {
    stopTimer()
    unbindVisibility()
  }
}

/**
 * Shared ref-counted 1-second reactive clock.
 * All mounted consumers share a single interval that automatically pauses
 * when `document.hidden` is true and stops when the last consumer disposes.
 */
export function useSecondClock(): Readonly<Ref<number>> {
  subscribers += 1
  if (subscribers === 1) {
    sharedNow.value = Date.now()
    bindVisibility()
    startTimer()
  }
  if (getCurrentScope()) {
    onScopeDispose(releaseSubscriber)
  }
  return readonly(sharedNow)
}

/**
 * Safely compute server-to-local clock offset in milliseconds.
 * Preserves the previous valid offset when an intermediate poll omits `server_time`
 * or provides a malformed timestamp, preventing NaN poisoning and timer jumps.
 */
export function resolveClockOffset(
  serverTime: string | null | undefined,
  previousOffset: number,
  localNow = Date.now(),
): number {
  const safePrev = Number.isFinite(previousOffset) ? previousOffset : 0
  if (typeof serverTime !== 'string' || !serverTime.trim()) return safePrev
  const parsed = Date.parse(serverTime)
  if (!Number.isFinite(parsed)) return safePrev
  const safeNow = Number.isFinite(localNow) ? localNow : Date.now()
  return parsed - safeNow
}
