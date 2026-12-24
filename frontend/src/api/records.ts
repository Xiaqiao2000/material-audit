import { requestData, type PaginatedData } from './http'
import type { OperationRecordDetail, OperationRecordItem, RecordType, TaskStatus } from './types'

export interface ListRecordsParams {
  view?: 'audit' | 'all'
  type?: RecordType | ''
  status?: TaskStatus | ''
  tag_id?: string
  version_id?: string
  model_id?: string
  from?: string
  to?: string
  q?: string
  deleted?: boolean
  page?: number
  page_size?: number
}

export function listRecords(
  params: ListRecordsParams,
): Promise<PaginatedData<OperationRecordItem>> {
  return requestData<PaginatedData<OperationRecordItem>>({
    method: 'GET',
    url: '/api/records',
    params,
  })
}

export function getRecordDetail(id: string): Promise<OperationRecordDetail> {
  return requestData<OperationRecordDetail>({
    method: 'GET',
    url: `/api/records/${encodeURIComponent(id)}`,
  })
}

export function softDeleteRecord(id: string): Promise<unknown> {
  return requestData<unknown>({
    method: 'DELETE',
    url: `/api/records/${encodeURIComponent(id)}`,
  })
}

export function restoreRecord(id: string): Promise<unknown> {
  return requestData<unknown>({
    method: 'POST',
    url: `/api/records/${encodeURIComponent(id)}/restore`,
  })
}

export function purgeRecord(id: string): Promise<unknown> {
  return requestData<unknown>({
    method: 'DELETE',
    url: `/api/records/${encodeURIComponent(id)}/purge`,
  })
}
