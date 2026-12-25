import type { ActorRef, MaterialItem, ModelIssue, RulePointItem, TaskProgressInfo } from './types'
import { requestData } from './http'

export type { ModelIssue } from './types'

export interface ContractPromptTemplate {
  id: string
  name: string
  content: string
  builtin: boolean
  modified: boolean
  default?: boolean
  revision: string
}
export interface ContractPromptLibrary {
  scope: 'personal' | 'shared'
  protocol: string
  items: ContractPromptTemplate[]
}
export interface ContractPromptChoice {
  template_id: string
  content: string
  revision?: string
}
export interface ContractPromptSnapshot extends ContractPromptChoice {
  template_name: string
  system_prompt: string
  legacy?: boolean
}
export interface ContractOptions {
  extraction_prompt?: ContractPromptChoice
  source_contract_id?: string
  project_id: string
  model_id: string
  version_ids: string[]
}
export type Relation = 'covered' | 'partial' | 'new' | 'conflict'
export const relationLabels: Record<Relation, string> = {
  covered: '已有规则覆盖',
  partial: '部分覆盖',
  new: '合同新增',
  conflict: '条款冲突',
}
export type ReviewTier = 'mandatory' | 'conditional' | 'review_needed' | 'reference'
export const reviewTierLabels: Record<ReviewTier, string> = {
  mandatory: '本期必审',
  conditional: '条件触发',
  review_needed: '待确认',
  reference: '仅供参考',
}
export interface ContractCitation {
  locator_label: string
  parse_source: string
  quote: string
  display_filename?: string
  context?: string
}
export interface Decision {
  action: '' | 'accept' | 'edit' | 'ignore'
  standard: string
  note: string
  relation?: Relation
  target_id?: string
}
export interface ManualClause {
  title: string
  standard: string
  quote: string
  locator: string
  target_id: string
}
export interface ContractRow {
  id: string
  manual?: boolean
  title: string
  standard: string
  relation: Relation
  quote: string
  difference: string
  verified: boolean
  target_id?: string
  context?: string
  citation?: ContractCitation
  citations?: ContractCitation[]
  merged_count?: number
  review_tier?: ReviewTier
  tier_reason?: string
  verification_issues?: string[]
  verification_codes?: string[]
  decision?: Decision
}
export interface DraftSummary {
  project_id: string
  contract_id: string
  purpose: string
  own_workspace: boolean
  id: string
  name: string
  status: string
  stage: string
  project_name: string
  created_at: string
}
export interface ContractDraft extends TaskProgressInfo {
  model_issues?: ModelIssue[] | null
  model_issues_omitted?: number | null
  id: string
  own_workspace: boolean
  status: string
  stage: string
  project_name: string
  manager_name: string
  extraction_prompt: ContractPromptSnapshot
  contract: MaterialItem
  base_points: RulePointItem[]
  rows?: ContractRow[]
  unmatched?: string[]
  can_confirm: boolean
  confirmed_by?: ActorRef
  confirmed_at?: string
  done?: number
  total?: number
  error_message?: string
  warnings_reviewed?: boolean
}
const templatePath = '/api/contract-rule-templates'
type TemplateResult = ContractPromptLibrary & { id: string }
type TemplateTarget = Pick<ContractPromptTemplate, 'id' | 'revision'>

export const listContractPromptTemplates = () =>
  requestData<ContractPromptLibrary>({ method: 'GET', url: templatePath })
export const saveContractPromptTemplate = (
  scope: ContractPromptLibrary['scope'],
  name: string,
  content: string,
  target?: TemplateTarget,
) =>
  requestData<TemplateResult>({
    method: target ? 'PUT' : 'POST',
    url: target ? templatePath + '/' + target.id : templatePath,
    data: { scope, name, content, revision: target?.revision },
  })
export const restoreContractPromptTemplate = (scope: ContractPromptLibrary['scope'], target: TemplateTarget) =>
  requestData<TemplateResult>({
    method: 'POST',
    url: templatePath + '/' + target.id + '/restore',
    data: { scope, revision: target.revision },
  })
export const deleteContractPromptTemplate = (scope: ContractPromptLibrary['scope'], target: TemplateTarget) =>
  requestData<TemplateResult>({
    method: 'DELETE',
    url: templatePath + '/' + target.id,
    data: { scope, revision: target.revision },
  })

const path = '/api/contract-rules'
export const listContractDrafts = () =>
  requestData<{ items: DraftSummary[] }>({ method: 'GET', url: path })
export const getContractDraft = (id: string) =>
  requestData<ContractDraft>({ method: 'GET', url: path + '/' + id })
export const createContractDraft = (material_id: string, options: ContractOptions) =>
  requestData<{ id: string }>({ method: 'POST', url: path, data: { material_id, ...options } })
export const confirmContractDraft = (
  id: string,
  decisions: (Decision & { id: string })[],
  warnings_reviewed: boolean,
  manual: ManualClause[],
) =>
  requestData<{ id: string }>({
    method: 'POST',
    url: path + '/' + id + '/confirm',
    data: { decisions, warnings_reviewed, manual },
  })

export interface ContractTransferInput {
  tag_id: string
  version_id?: string
  version_name?: string
  rows: { id: string; merge_point_id?: string }[]
}
export interface ContractTransferReceipt {
  tag_id: string
  version_id: string
  created: number
  merged: number
  skipped: number
}
export interface ContractTransferPreview extends ContractTransferReceipt {
  tag_name: string
  version_name: string
  existing: number
  preview_key?: string
  rows: {
    id: string
    row: number
    title: string
    code: string
    standard: string
    action: 'create' | 'merge' | 'skip'
    message: string
    merge_point_id?: string
  }[]
}
export const previewContractTransfer = (id: string, data: ContractTransferInput) =>
  requestData<ContractTransferPreview>({ method: 'POST', url: path + '/' + id + '/transfer?mode=preview', data })
export const commitContractTransfer = (id: string, input: ContractTransferInput, preview_key: string) =>
  requestData<ContractTransferReceipt>({
    method: 'POST',
    url: path + '/' + id + '/transfer?mode=commit',
    data: { ...input, preview_key },
  })
