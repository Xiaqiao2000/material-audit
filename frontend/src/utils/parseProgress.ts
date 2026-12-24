import { ApiError } from '@/api/http'
import { getRecordDetail } from '@/api/records'
import type { OperationRecordDetail } from '@/api/types'
import { startPoller } from '@/utils/polling'

export function retryableProgressError(error: unknown) {
  return error instanceof ApiError && ([0, 408, 429].includes(error.httpStatus) || error.httpStatus >= 500)
}

// Only retry the GET. Applying its result (including navigation) is never replayed on error.
export function pollTaskRead<T>(
  read: () => Promise<T>,
  onRecord: (detail: T) => Promise<boolean | void> | boolean | void,
  onConnection: (disconnected: boolean) => void,
  onError: (error: unknown) => void,
): () => void {
  let stopped = false
  const stop = startPoller({
    intervalMs: 1500,
    onTick: async () => {
      let detail: T
      try {
        detail = await read()
      } catch (error) {
        if (stopped) return false
        if (!retryableProgressError(error)) throw error
        onConnection(true)
        return 4000
      }
      if (stopped) return false
      onConnection(false)
      return onRecord(detail)
    },
    onError: error => {
      if (stopped) return
      onConnection(false)
      onError(error)
    },
  })
  return () => {
    stopped = true
    stop()
  }
}

export function pollParse(
  id: string,
  onRecord: (detail: OperationRecordDetail) => Promise<boolean | void> | boolean | void,
  onConnection: (disconnected: boolean) => void,
  onError: (error: unknown) => void,
): () => void {
  return pollTaskRead(() => getRecordDetail(id), onRecord, onConnection, onError)
}
