import type { ModelIssue, TableReview, TaskProgressInfo } from './types'
import { fetchAllPages, requestBlob, requestData } from './http'
import { parseFilenameFromDisposition, triggerBlobDownload } from '@/utils/download'

const root = '/api/document-center'
export function centerGet<T>(path: string, params?: Record<string, unknown>) {
  return requestData<T>({ method: 'GET', url: root + path, params })
}
export function centerWrite<T>(
  path: string,
  method: 'POST' | 'PUT' | 'PATCH' | 'DELETE',
  data?: unknown,
  key?: string,
) {
  return requestData<T>({
    method,
    url: root + path,
    data,
    timeout: data instanceof FormData ? 180000 : undefined,
    headers: key ? { 'Idempotency-Key': key } : undefined,
  })
}
export const allProjects = () => fetchAllPages<Project>(root + '/projects')
export async function downloadAttachment(file: Attachment) {
  const { blob } = await requestBlob({ method: 'GET', url: root + '/attachments/' + file.id + '/download' })
  triggerBlobDownload(blob, file.name)
}
export async function downloadReviewOriginal(id: string, name: string) {
  const { blob, headers } = await requestBlob({ method: 'GET', url: root + '/reviews/' + encodeURIComponent(id) + '/download' })
  triggerBlobDownload(blob, parseFilenameFromDisposition(headers['content-disposition'], name))
}
export interface Project {
  id: string
  created_by?: { id: string }
  formal?: boolean
  manager_id?: string
  manager_name?: string
  name: string
  contract_number: string
  manager: string
  client_name: string
  provider_name: string
  service_system: string
  service_location: string
  service_frequency: string
  description: string
  contract_start: string
  contract_end: string
  status: string
}
export interface Attachment {
  id: string
  name: string
}
export interface Inspection {
  id: string
  name: string
  description: string
  result: string
  remark: string
  attachments: Attachment[]
}
export interface Visit {
  id: string
  arrival_date: string
  departure_date: string
  lead_person: string
  description: string
  items: Inspection[]
}
export interface CenterDocument {
  parse_task?: TaskProgressInfo
  has_approval?: boolean
  id: string
  name: string
  material_id: string
  project_id: string
  project_name: string
  uploader: string
  parse_status: string
  prompt: string
  status: string
  conclusion: string
  latest_review_id: string
  reviews: { id: string; status: string; created_at: string }[]
}
export interface Review extends TaskProgressInfo {
  model_issues?: ModelIssue[] | null
  model_issues_omitted?: number | null
  id: string
  status: string
  stage: string
  done: number
  total: number
  prompt: string
  model_name: string
  error_message?: string
  report?: {
    table_review?: TableReview
    conclusion: string
    summary: string
    suggestions: string[]
    warnings: string[]
    manual_review_pages?: number[]
    findings: { issue: string; severity: string; basis: string; quote: string; suggestion: string; locator_label?: string; locator_meta?: {page?: number} }[]
  }
}
export const statuses: Record<string, string> = {
  pending: '待审核',
  queued: '排队中',
  running: '审核中',
  completed: '已完成',
  failed: '执行失败',
  interrupted: '已中断',
}
export const conclusions: Record<string, string> = {
  pass: 'AI 初核无异常',
  fail: 'AI 初核发现问题',
  review: 'AI 建议人工复核',
}
export function documentConclusionLabel(report: {conclusion: string; manual_review_pages?: number[]}) {
  const verdict = report.conclusion === 'pass' && report.manual_review_pages?.length ? 'review' : report.conclusion
  return conclusions[verdict] || verdict
}
export const results: Record<string, string> = { pending: '待检查', normal: '正常', abnormal: '异常' }
export const frequencies: Record<string, string> = {
  weekly: '每周',
  monthly: '每月',
  quarterly: '每季度',
  semiannual: '每半年',
  annual: '每年',
  as_needed: '按需',
}
