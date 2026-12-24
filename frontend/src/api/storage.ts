import { requestData } from './http'
import type {
  StorageCleanupExecutePayload,
  StorageCleanupExecuteResponse,
  StorageCleanupPreviewPayload,
  StorageCleanupPreviewResponse,
  StorageStatsResponse,
} from './types'

export interface StorageRequestOptions {
  signal?: AbortSignal
}

export function getStorageStats(
  options?: StorageRequestOptions,
): Promise<StorageStatsResponse> {
  return requestData<StorageStatsResponse>({
    method: 'GET',
    url: '/api/storage/stats',
    signal: options?.signal,
  })
}

export function previewStorageCleanup(
  payload: StorageCleanupPreviewPayload = {},
  options?: StorageRequestOptions,
): Promise<StorageCleanupPreviewResponse> {
  return requestData<StorageCleanupPreviewResponse>({
    method: 'POST',
    url: '/api/storage/cleanup/preview',
    data: payload,
    signal: options?.signal,
  })
}

export function executeStorageCleanup(
  payload: StorageCleanupExecutePayload,
  idempotencyKey: string,
): Promise<StorageCleanupExecuteResponse> {
  return requestData<StorageCleanupExecuteResponse>({
    method: 'POST',
    url: '/api/storage/cleanup/execute',
    data: payload,
    headers: { 'Idempotency-Key': idempotencyKey },
  })
}
