import { requestBlob, requestData } from './http'
import { parseFilenameFromDisposition, triggerBlobDownload } from '@/utils/download'
import type {
  ActorRef,
  ApprovalActionPayload,
  ApprovalDetail,
  ApprovalExceptionItem,
  ApprovalProjectAssignmentPayload,
  ApprovalProjectItem,
  ApprovalSourceKind,
  ApprovalSourceResponse,
  ApprovalSummary,
  MaterialTextPage,
  SubmitApprovalSourcePayload,
} from './types'

export async function listApprovalProjects(): Promise<ApprovalProjectItem[]> {
  const data = await requestData<{ items: ApprovalProjectItem[] }>({
    method: 'GET',
    url: '/api/approval-projects',
  })
  return data.items ?? []
}

export async function listAdminApprovalProjects(): Promise<ApprovalProjectItem[]> {
  const data = await requestData<{ items: ApprovalProjectItem[] }>({
    method: 'GET',
    url: '/api/approval-admin/projects',
  })
  return data.items ?? []
}

export async function listApprovalManagers(): Promise<ActorRef[]> {
  const data = await requestData<{ items: ActorRef[] }>({
    method: 'GET',
    url: '/api/approval-admin/managers',
  })
  return data.items ?? []
}

export function assignApprovalProject(
  projectId: string,
  payload: ApprovalProjectAssignmentPayload,
): Promise<ApprovalProjectItem> {
  return requestData<ApprovalProjectItem>({
    method: 'PUT',
    url: `/api/approval-projects/${encodeURIComponent(projectId)}/assignment`,
    data: payload,
  })
}

export async function listProjectExceptions(projectId: string): Promise<ApprovalExceptionItem[]> {
  const data = await requestData<{ items: ApprovalExceptionItem[] }>({
    method: 'GET',
    url: `/api/approval-projects/${encodeURIComponent(projectId)}/exceptions`,
  })
  return data.items ?? []
}

export function getApprovalSource(
  kind: ApprovalSourceKind,
  sourceId: string,
): Promise<ApprovalSourceResponse> {
  return requestData<ApprovalSourceResponse>({
    method: 'GET',
    url: `/api/approval-source/${encodeURIComponent(kind)}/${encodeURIComponent(sourceId)}`,
  })
}

export function submitApprovalSource(
  kind: ApprovalSourceKind,
  sourceId: string,
  payload: SubmitApprovalSourcePayload,
): Promise<ApprovalDetail> {
  return requestData<ApprovalDetail>({
    method: 'POST',
    url: `/api/approval-source/${encodeURIComponent(kind)}/${encodeURIComponent(sourceId)}`,
    data: payload,
  })
}

export async function listApprovals(): Promise<ApprovalSummary[]> {
  const data = await requestData<{ items: ApprovalSummary[] }>({
    method: 'GET',
    url: '/api/approvals',
  })
  return data.items ?? []
}

export function getApprovalDetail(approvalId: string): Promise<ApprovalDetail> {
  return requestData<ApprovalDetail>({
    method: 'GET',
    url: `/api/approvals/${encodeURIComponent(approvalId)}`,
  })
}

export function postApprovalAction(
  approvalId: string,
  payload: ApprovalActionPayload,
): Promise<ApprovalDetail> {
  return requestData<ApprovalDetail>({
    method: 'POST',
    url: `/api/approvals/${encodeURIComponent(approvalId)}/action`,
    data: payload,
  })
}

export function getApprovalFileText(
  approvalId: string,
  fileId: string,
  params: { segment_id?: string; page?: number; page_size?: number } = {},
): Promise<MaterialTextPage> {
  return requestData<MaterialTextPage>({
    method: 'GET',
    url: `/api/approvals/${encodeURIComponent(approvalId)}/files/${encodeURIComponent(fileId)}/text`,
    params,
  })
}

export async function downloadApprovalFile(
  approvalId: string,
  fileId: string,
  fallbackName: string,
): Promise<void> {
  const { blob, headers } = await requestBlob({
    method: 'GET',
    url: `/api/approvals/${encodeURIComponent(approvalId)}/files/${encodeURIComponent(fileId)}/download`,
  })
  const filename = parseFilenameFromDisposition(headers['content-disposition'], fallbackName)
  triggerBlobDownload(blob, filename)
}
