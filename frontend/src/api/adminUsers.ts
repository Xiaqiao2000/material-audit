import { requestBlob, requestData, type PaginatedData } from './http'
import type { UserItem, UserRole, UserStatus } from './types'
import { requestEncryptedPasswordData } from '@/utils/passwordEnvelope'

export interface ListUsersParams {
  q?: string
  status?: UserStatus | ''
  role?: UserRole | ''
  page?: number
  page_size?: number
}

export function listUsers(params: ListUsersParams): Promise<PaginatedData<UserItem>> {
  return requestData<PaginatedData<UserItem>>({
    method: 'GET',
    url: '/api/admin/users',
    params,
  })
}

export interface CreateUserPayload {
  username: string
  display_name: string
  password: string
  role: UserRole
}

export function createUser(payload: CreateUserPayload): Promise<UserItem> {
  return requestEncryptedPasswordData<UserItem>({
    method: 'POST',
    url: '/api/admin/users',
    data: { ...payload },
  })
}

export interface UpdateUserPayload {
  display_name?: string
  status?: UserStatus
  role?: UserRole
}

export function updateUser(id: string, payload: UpdateUserPayload): Promise<UserItem> {
  return requestData<UserItem>({
    method: 'PUT',
    url: `/api/admin/users/${encodeURIComponent(id)}`,
    data: payload,
  })
}

export function resetUserPassword(id: string, newPassword: string): Promise<unknown> {
  return requestEncryptedPasswordData<unknown>({
    method: 'POST',
    url: `/api/admin/users/${encodeURIComponent(id)}/reset-password`,
    data: { new_password: newPassword },
  })
}

export interface ImportRow {
  row: number
  username: string
  display_name: string
  previous_name: string
  role: UserRole | ''
  previous_role: UserRole | ''
  department: string
  previous_department: string
  status: UserStatus | ''
  action: 'created' | 'updated' | 'unchanged' | 'errors'
  error: string
}

export interface ImportCounts {
  created: number
  updated: number
  unchanged: number
}
export type ImportReceipt = ImportCounts & { batch_id: string }
export interface ImportPreview extends ImportCounts {
  rows: ImportRow[]
  admin_changes: number
  errors: number
  preview_key?: string
}

export function downloadUserTemplate() {
  return requestBlob({ method: 'GET', url: '/api/admin/users/import/template' })
}
export function previewUsers(file: File) {
  const data = new FormData()
  data.append('file', file)
  return requestData<ImportPreview>({ method: 'POST', url: '/api/admin/users/import?mode=preview', data })
}
export function commitUsers(file: File, key: string, confirmAdmin: boolean) {
  const data = new FormData()
  data.append('file', file)
  data.append('preview_key', key)
  data.append('confirm_admin', String(confirmAdmin))
  return requestData<ImportReceipt>({
    method: 'POST', url: '/api/admin/users/import?mode=commit', data, timeout: 180000,
  })
}
