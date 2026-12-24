import { fetchAllPages, requestBlob, requestData, type PaginatedData } from './http'
import { parseFilenameFromDisposition, triggerBlobDownload } from '@/utils/download'
import type {
  FolderItem,
  ImageGapItem,
  MaterialItem,
  MaterialTextPage,
  ParseStatus,
  UploadResponse,
} from './types'

export type { ImageGapItem }

export async function listFolders(): Promise<FolderItem[]> {
  return fetchAllPages<FolderItem>('/api/folders')
}

export function createFolder(payload: {
  name: string
  parent_id: string
  kind: 'folder' | 'collection'
}): Promise<FolderItem> {
  return requestData<FolderItem>({
    method: 'POST',
    url: '/api/folders',
    data: payload,
  })
}

export function updateFolder(
  id: string,
  payload: Partial<{ name: string; parent_id: string; kind: 'folder' | 'collection' }>,
): Promise<FolderItem> {
  return requestData<FolderItem>({
    method: 'PUT',
    url: `/api/folders/${encodeURIComponent(id)}`,
    data: payload,
  })
}

export function deleteFolder(id: string): Promise<unknown> {
  return requestData<unknown>({
    method: 'DELETE',
    url: `/api/folders/${encodeURIComponent(id)}`,
  })
}

export type ReadabilityFilterParam = 'attention' | 'unreadable' | 'partial' | 'readable'

export interface ListMaterialsParams {
  folder_id?: string
  purpose?: string
  tag_id?: string
  parse_status?: ParseStatus | ''
  readability?: ReadabilityFilterParam | ''
  q?: string
  archive_name?: string
  from?: string
  to?: string
  page?: number
  page_size?: number
  include_suggestions?: 0 | 1 | boolean
}

export interface MaterialsPageData extends PaginatedData<MaterialItem> {
  suggestion_ids?: string[]
}

export interface AdoptSuggestionsPayload {
  material_ids: string[]
}

export interface AdoptSuggestionsResponse {
  applied: number
  skipped: number
}

export function cleanListMaterialsParams(
  params: ListMaterialsParams = {},
): Record<string, string | number> {
  const cleaned: Record<string, string | number> = {}
  const stringKeys = [
    'folder_id',
    'purpose',
    'tag_id',
    'parse_status',
    'readability',
    'q',
    'archive_name',
    'from',
    'to',
  ] as const

  for (const key of stringKeys) {
    const val = params[key]
    if (typeof val === 'string' && val.trim() !== '') {
      cleaned[key] = val.trim()
    }
  }

  if (typeof params.page === 'number' && Number.isFinite(params.page)) {
    cleaned.page = params.page
  }
  if (typeof params.page_size === 'number' && Number.isFinite(params.page_size)) {
    cleaned.page_size = params.page_size
  }

  if (params.include_suggestions === true || params.include_suggestions === 1) {
    cleaned.include_suggestions = 1
  } else if (params.include_suggestions === 0) {
    cleaned.include_suggestions = 0
  }

  return cleaned
}

export function listMaterials(
  params: ListMaterialsParams = {},
): Promise<MaterialsPageData> {
  return requestData<MaterialsPageData>({
    method: 'GET',
    url: '/api/materials',
    params: cleanListMaterialsParams(params),
  })
}

export function adoptMaterialSuggestions(
  payload: AdoptSuggestionsPayload,
): Promise<AdoptSuggestionsResponse> {
  return requestData<AdoptSuggestionsResponse>({
    method: 'POST',
    url: '/api/materials/adopt-suggestions',
    data: {
      material_ids: payload.material_ids,
    },
  })
}

export function getMaterial(id: string): Promise<MaterialItem> {
  return requestData<MaterialItem>({
    method: 'GET',
    url: `/api/materials/${encodeURIComponent(id)}`,
  })
}

export function uploadMaterials(options: {
  files: File[]
  contract_rule_options?: import('./contractRules').ContractOptions
  folder_id?: string
  purpose?: string
  relative_paths?: string[]
}): Promise<UploadResponse> {
  const form = new FormData()
  for (const file of options.files) {
    form.append('files', file, file.name)
  }
  if (options.contract_rule_options) form.append('contract_rule_options', JSON.stringify(options.contract_rule_options))
  if (options.folder_id) {
    form.append('folder_id', options.folder_id)
  }
  if (options.purpose) {
    form.append('purpose', options.purpose)
  }
  if (options.relative_paths && options.relative_paths.length === options.files.length) {
    form.append('relative_paths', JSON.stringify(options.relative_paths))
  }
  return requestData<UploadResponse>({
    method: 'POST',
    url: '/api/materials/upload',
    data: form,
    timeout: 180000,
    headers: {
      'Content-Type': 'multipart/form-data',
    },
  })
}

export function updateMaterial(
  id: string,
  payload: Partial<{
    name: string
    folder_id: string
    purpose: string
    tag_ids: string[]
    notes: string
  }>,
): Promise<MaterialItem> {
  return requestData<MaterialItem>({
    method: 'PUT',
    url: `/api/materials/${encodeURIComponent(id)}`,
    data: payload,
  })
}

export function deleteMaterial(id: string): Promise<unknown> {
  return requestData<unknown>({
    method: 'DELETE',
    url: `/api/materials/${encodeURIComponent(id)}`,
  })
}

export function reviewBlankPage(id: string, page: number, version: string, confirmed: boolean): Promise<MaterialItem> {
  return requestData<MaterialItem>({
    method: 'PUT',
    url: `/api/materials/${encodeURIComponent(id)}/blank-pages/${page}`,
    data: { parse_version_id: version, confirmed },
  })
}

export function reparseMaterial(id: string): Promise<{ operation_id: string }> {
  return requestData<{ operation_id: string }>({
    method: 'POST',
    url: `/api/materials/${encodeURIComponent(id)}/reparse`,
  })
}

export function retryMaterialPage(id: string, page: number, version: string): Promise<{ operation_id: string }> {
  return requestData<{ operation_id: string }>({
    method: 'POST',
    url: `/api/materials/${encodeURIComponent(id)}/pages/${page}/reparse`,
    data: { parse_version_id: version },
  })
}

export function getMaterialText(
  id: string,
  params: { page?: number; page_size?: number } = {},
): Promise<MaterialTextPage> {
  return requestData<MaterialTextPage>({
    method: 'GET',
    url: `/api/materials/${encodeURIComponent(id)}/text`,
    params,
  })
}

export async function downloadMaterial(id: string, fallbackName: string): Promise<void> {
  const { blob, headers } = await requestBlob({
    method: 'GET',
    url: `/api/materials/${encodeURIComponent(id)}/download`,
  })
  const filename = parseFilenameFromDisposition(headers['content-disposition'], fallbackName)
  triggerBlobDownload(blob, filename)
}

export type CheckboxDecision = 'checked' | 'unchecked' | 'unreadable'

export interface CheckboxItem {
  id: string
  page: number
  locator_label?: string
  figure_index?: number
  label?: string
  context?: string
  reason?: string
  reason_code?: string
  state: CheckboxDecision | 'unknown'
  machine_state?: CheckboxDecision | 'unknown'
  source?: string
  confirmed_by?: string
  confirmed_at?: string
  can_confirm: boolean
  can_revoke: boolean
  can_preview: boolean
}

export interface CheckboxReview {
  parse_version_id: string
  checkbox_review: MaterialItem['checkbox_review']
  can_redetect: boolean
  items: CheckboxItem[]
  image_gaps?: ImageGapItem[] | null
}

const reviewURL = (id: string) => `/api/materials/${encodeURIComponent(id)}/checkbox-review`

export function getCheckboxReview(id: string, version?: string): Promise<CheckboxReview> {
  return requestData({ method: 'GET', url: reviewURL(id), params: { parse_version_id: version } })
}

export async function getCheckboxPreview(id: string, item: string, version: string): Promise<Blob> {
  const { blob } = await requestBlob({
    method: 'GET', url: `${reviewURL(id)}/${encodeURIComponent(item)}/preview`,
    params: { parse_version_id: version },
  })
  return blob
}

export function saveCheckboxDecision(
  id: string, item: string, version: string, decision: CheckboxDecision | 'revoke',
): Promise<MaterialItem> {
  return requestData({
    method: 'PUT', url: `${reviewURL(id)}/${encodeURIComponent(item)}`,
    data: decision === 'revoke'
      ? { parse_version_id: version, action: 'revoke' }
      : { parse_version_id: version, action: 'confirm', state: decision },
  })
}

export function retryCheckboxReview(id: string, version: string): Promise<{ operation_id: string }> {
  return requestData({
    method: 'POST', url: reviewURL(id) + '/retry', data: { parse_version_id: version },
  })
}
