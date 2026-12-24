import { fetchAllPages, requestBlob, requestData } from './http'
import type { RulePointItem, RuleType, RuleVersionItem, SeverityLevel, TagItem } from './types'

export interface RuleImportTarget {
  tag_id: string
  version_id?: string
  version_name?: string
}

export interface RuleImportPreview {
  tag_name: string
  version_name: string
  existing: number
  created: number
  errors: number
  preview_key?: string
  rows: (Partial<RulePointItem> & { row: number; error: string })[]
}

export interface RuleImportReceipt {
  tag_id: string
  version_id: string
  created: number
}

export const downloadRuleTemplate = () => requestBlob({ method: 'GET', url: '/api/rules/import/template' })

function ruleWorkbook(file: File, target: RuleImportTarget) {
  const data = new FormData()
  data.append('file', file)
  data.append('tag_id', target.tag_id)
  if (target.version_id) data.append('version_id', target.version_id)
  else data.append('version_name', target.version_name ?? '')
  return data
}

export function previewRules(file: File, target: RuleImportTarget) {
  return requestData<RuleImportPreview>({
    method: 'POST', url: '/api/rules/import?mode=preview', data: ruleWorkbook(file, target), timeout: 30000,
  })
}

export function commitRules(file: File, target: RuleImportTarget, key: string) {
  const data = ruleWorkbook(file, target)
  data.append('preview_key', key)
  return requestData<RuleImportReceipt>({
    method: 'POST', url: '/api/rules/import?mode=commit', data, timeout: 180000,
  })
}

export async function listTags(): Promise<TagItem[]> {
  return fetchAllPages<TagItem>('/api/tags')
}

export function createTag(payload: {
  name: string
  keywords: string[]
  description?: string
}): Promise<TagItem> {
  return requestData<TagItem>({
    method: 'POST',
    url: '/api/tags',
    data: payload,
  })
}

export function updateTag(
  id: string,
  payload: Partial<{
    name: string
    keywords: string[]
    description: string
    status: 'active' | 'disabled'
  }>,
): Promise<TagItem> {
  return requestData<TagItem>({
    method: 'PUT',
    url: `/api/tags/${encodeURIComponent(id)}`,
    data: payload,
  })
}

export function deleteTag(id: string): Promise<unknown> {
  return requestData<unknown>({
    method: 'DELETE',
    url: `/api/tags/${encodeURIComponent(id)}`,
  })
}

export async function listRuleVersions(tagId?: string): Promise<RuleVersionItem[]> {
  return fetchAllPages<RuleVersionItem>(
    '/api/rule-versions',
    tagId ? { tag_id: tagId } : {},
  )
}

export function createRuleVersion(payload: {
  tag_id: string
  name: string
  clone_from_id?: string
}): Promise<RuleVersionItem> {
  return requestData<RuleVersionItem>({
    method: 'POST',
    url: '/api/rule-versions',
    data: payload,
  })
}

export function updateRuleVersion(id: string, payload: { name: string }): Promise<RuleVersionItem> {
  return requestData<RuleVersionItem>({
    method: 'PUT',
    url: `/api/rule-versions/${encodeURIComponent(id)}`,
    data: payload,
  })
}

export function deleteRuleVersion(id: string): Promise<unknown> {
  return requestData<unknown>({
    method: 'DELETE',
    url: `/api/rule-versions/${encodeURIComponent(id)}`,
  })
}

export function publishRuleVersion(id: string): Promise<RuleVersionItem> {
  return requestData<RuleVersionItem>({
    method: 'POST',
    url: `/api/rule-versions/${encodeURIComponent(id)}/publish`,
  })
}

export function disableRuleVersion(id: string): Promise<RuleVersionItem> {
  return requestData<RuleVersionItem>({
    method: 'POST',
    url: `/api/rule-versions/${encodeURIComponent(id)}/disable`,
  })
}

export async function listVersionPoints(versionId: string): Promise<RulePointItem[]> {
  return fetchAllPages<RulePointItem>(
    `/api/rule-versions/${encodeURIComponent(versionId)}/points`,
  )
}

export interface UpsertPointPayload {
  code: string
  title: string
  rule_type: RuleType
  category: string
  standard: string
  evidence_guidance?: string
  contract_basis?: string
  requires_contract_basis: boolean
  severity: SeverityLevel
  suggestion?: string
}

export function createVersionPoint(
  versionId: string,
  payload: UpsertPointPayload,
): Promise<RulePointItem> {
  return requestData<RulePointItem>({
    method: 'POST',
    url: `/api/rule-versions/${encodeURIComponent(versionId)}/points`,
    data: payload,
  })
}

export function updatePoint(
  pointId: string,
  payload: Partial<UpsertPointPayload> & { expected_updated_at?: string },
): Promise<RulePointItem> {
  return requestData<RulePointItem>({
    method: 'PUT',
    url: `/api/points/${encodeURIComponent(pointId)}`,
    data: payload,
  })
}

export function deletePoint(pointId: string): Promise<unknown> {
  return requestData<unknown>({
    method: 'DELETE',
    url: `/api/points/${encodeURIComponent(pointId)}`,
  })
}

export async function listGlobalMandatoryPoints(): Promise<RulePointItem[]> {
  const data = await requestData<RulePointItem[] | { items: RulePointItem[] }>({
    method: 'GET',
    url: '/api/rules/mandatory',
  })
  return Array.isArray(data) ? data : (data.items ?? [])
}
