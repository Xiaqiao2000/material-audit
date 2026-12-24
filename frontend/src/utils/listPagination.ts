import { computed, reactive, ref, watch, type WatchSource } from 'vue'

export const LIST_PAGE_SIZES = [30, 50, 100]
export const DEFAULT_LIST_PAGE_SIZE = LIST_PAGE_SIZES[0]

export function useListPage<T>(source: () => readonly T[], resetOn: WatchSource[] = []) {
  const page = ref(1)
  const size = ref(DEFAULT_LIST_PAGE_SIZE)
  const items = computed(source)
  const total = computed(() => items.value.length)
  watch([size, ...resetOn], () => { page.value = 1 }, { flush: 'sync' })
  watch(total, (count) => {
    page.value = Math.min(page.value, Math.max(1, Math.ceil(count / size.value)))
  }, { flush: 'sync' })
  const rows = computed(() => {
    const start = (page.value - 1) * size.value
    return items.value.slice(start, start + size.value)
  })
  return reactive({ page, size, total, rows })
}
