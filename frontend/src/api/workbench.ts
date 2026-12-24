import { requestData } from './http'
import type { ApprovalStatus } from './types'

interface WorkbenchRow {
  id: string
  title: string
  project_id: string
  project_name: string
  updated_at: string
  action?: 'confirm' | 'decide' | 'rectify' | 'assign'
  submitter_name?: string
  return_note?: string
  document_id?: string
}
export type WorkbenchItem = WorkbenchRow & (
  | { kind: 'approval'; status: ApprovalStatus; scope_stage?: string }
  | { kind: 'contract'; status: string; clause_count?: number }
  | { kind: 'audit' | 'document'; status: string }
)
export interface WorkbenchProject {
  id: string
  name: string
  relation: string
}
export interface Workbench {
  todos: WorkbenchItem[]
  submissions: WorkbenchItem[]
  projects: WorkbenchProject[]
}
export const getWorkbench = () => requestData<Workbench>({ method: 'GET', url: '/api/workbench' })
