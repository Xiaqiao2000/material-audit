import { fetchAllPages, requestData } from './http'
import type { AuditRoleTemplateItem } from './types'

export interface CreateAuditRolePayload {
  name: string
  content: string
}

export async function listAuditRoles(): Promise<AuditRoleTemplateItem[]> {
  return fetchAllPages<AuditRoleTemplateItem>('/api/audit-roles')
}

export function createAuditRole(
  payload: CreateAuditRolePayload,
): Promise<AuditRoleTemplateItem> {
  return requestData<AuditRoleTemplateItem>({
    method: 'POST',
    url: '/api/audit-roles',
    data: payload,
  })
}
