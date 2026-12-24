import { requestBlob, requestData, requestFullResponse } from './http'
import { parseFilenameFromDisposition, triggerBlobDownload } from '@/utils/download'
import type {
  AuditDetailResponse,
  AuditProgressResponse,
  AuditRecommendResponse,
  AuditSubmissionResponse,
  CreateAuditPayload,
  LineageItem,
  MaterialTextPage,
  RuleSelectionInput,
} from './types'

export function recommendAuditRules(payload: {
  contract_material_ids: string[]
  material_ids: string[]
  folder_ids?: string[]
}): Promise<AuditRecommendResponse> {
  return requestData<AuditRecommendResponse>({
    method: 'POST',
    url: '/api/audits/recommend',
    data: payload,
  })
}

async function submitAuditRequest(url: string, data: object, idempotencyKey: string): Promise<AuditSubmissionResponse> {
  const res = await requestFullResponse<AuditSubmissionResponse>({
    method: 'POST',
    url,
    data,
    headers: { 'Idempotency-Key': idempotencyKey },
  })
  return {
    ...res.data,
    idempotent_replay: res.data.idempotent_replay ?? res.status === 200,
  }
}

export function createAudit(
  payload: CreateAuditPayload,
  idempotencyKey: string,
): Promise<AuditSubmissionResponse> {
  return submitAuditRequest('/api/audits', payload, idempotencyKey)
}

export function retryAudit(
  auditId: string,
  selection: string[] | { resume_full_text: true; auto_submit: false }
    | { reconcile_disagreements: true; auto_submit: false },
  idempotencyKey: string,
): Promise<AuditSubmissionResponse> {
  return submitAuditRequest(`/api/audits/${encodeURIComponent(auditId)}/retry`, Array.isArray(selection) ? { point_ids: selection } : selection, idempotencyKey)
}

export function resumeAudit(
  auditId: string,
  idempotencyKey: string,
): Promise<AuditSubmissionResponse> {
  return submitAuditRequest(`/api/audits/${encodeURIComponent(auditId)}/resume`, {}, idempotencyKey)
}

export function reauditFromReport(
  auditId: string,
  payload: {
    title?: string
    selections: RuleSelectionInput[]
    model_id: string
    project_id?: string
    auto_submit?: boolean
  },
  idempotencyKey: string,
): Promise<AuditSubmissionResponse> {
  return submitAuditRequest(`/api/audits/${encodeURIComponent(auditId)}/reaudit`, payload, idempotencyKey)
}

export function getAuditProgress(auditId: string): Promise<AuditProgressResponse> {
  return requestData<AuditProgressResponse>({
    method: 'GET',
    url: `/api/audits/${encodeURIComponent(auditId)}/progress`,
  })
}

export function cancelAudit(auditId: string): Promise<unknown> {
  return requestData<unknown>({
    method: 'POST',
    url: `/api/audits/${encodeURIComponent(auditId)}/cancel`,
  })
}

export function getAuditDetail(auditId: string, view?: 'combined'): Promise<AuditDetailResponse> {
  return requestData<AuditDetailResponse>({
    method: 'GET',
    url: `/api/audits/${encodeURIComponent(auditId)}`,
    params: view ? { view } : undefined,
  })
}

export async function getAuditLineage(auditId: string): Promise<LineageItem[]> {
  const data = await requestData<LineageItem[] | { items: LineageItem[] }>({
    method: 'GET',
    url: `/api/audits/${encodeURIComponent(auditId)}/lineage`,
  })
  return Array.isArray(data) ? data : (data.items ?? [])
}

export function getAuditSnapshotText(
  auditId: string,
  snapshotFileId: string,
  params: { segment_id?: string; page?: number; page_size?: number } = {},
): Promise<MaterialTextPage> {
  return requestData<MaterialTextPage>({
    method: 'GET',
    url: `/api/audits/${encodeURIComponent(auditId)}/snapshots/${encodeURIComponent(snapshotFileId)}/text`,
    params,
  })
}

export async function downloadAuditSnapshotFile(
  auditId: string,
  snapshotFileId: string,
  fallbackName: string,
): Promise<void> {
  const { blob, headers } = await requestBlob({
    method: 'GET',
    url: `/api/audits/${encodeURIComponent(auditId)}/snapshots/${encodeURIComponent(snapshotFileId)}/download`,
  })
  const filename = parseFilenameFromDisposition(headers['content-disposition'], fallbackName)
  triggerBlobDownload(blob, filename)
}
