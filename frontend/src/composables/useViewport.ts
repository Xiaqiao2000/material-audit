import { onMounted, onUnmounted, ref, type Ref } from 'vue'

/**
 * Reactive `window.matchMedia` listener with SSR safety and automatic teardown.
 */
export function useViewport(query: string): Ref<boolean> {
  const matches = ref(
    typeof window !== 'undefined' && typeof window.matchMedia === 'function'
      ? window.matchMedia(query).matches
      : false,
  )

  let mql: MediaQueryList | null = null

  function sync(event: MediaQueryListEvent | MediaQueryList): void {
    matches.value = event.matches
  }

  onMounted(() => {
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return
    mql = window.matchMedia(query)
    sync(mql)
    if (typeof mql.addEventListener === 'function') {
      mql.addEventListener('change', sync)
    } else if (typeof mql.addListener === 'function') {
      mql.addListener(sync)
    }
  })

  onUnmounted(() => {
    if (!mql) return
    if (typeof mql.removeEventListener === 'function') {
      mql.removeEventListener('change', sync)
    } else if (typeof mql.removeListener === 'function') {
      mql.removeListener(sync)
    }
    mql = null
  })

  return matches
}
