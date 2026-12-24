import { fetchAllPages, requestData } from './http'
import type { AuditRole, ModelCapabilities, ModelConfigItem, ModelTestResult, TextProtocol } from './types'

export async function listModels(): Promise<ModelConfigItem[]> {
  return fetchAllPages<ModelConfigItem>('/api/models')
}

export interface UpsertModelPayload {
  url?: string
  base_url?: string
  name?: string
  model_id?: string
  provider?: string
  api_key?: string | null
  audit_role?: AuditRole
  capabilities: ModelCapabilities
  is_default_audit: boolean
  is_default_vision: boolean
  enabled: boolean
  temperature: number
  max_tokens: number
  context_window: number
  timeout_sec: number
  max_retries: number
  max_concurrency: number
  supports_json_mode: boolean
  text_protocol?: TextProtocol
}

export function createModel(payload: UpsertModelPayload): Promise<ModelConfigItem> {
  return requestData<ModelConfigItem>({
    method: 'POST',
    url: '/api/models',
    data: payload,
  })
}

export function updateModel(
  id: string,
  payload: Partial<UpsertModelPayload>,
): Promise<ModelConfigItem> {
  return requestData<ModelConfigItem>({
    method: 'PUT',
    url: `/api/models/${encodeURIComponent(id)}`,
    data: payload,
  })
}

export function deleteModel(id: string): Promise<unknown> {
  return requestData<unknown>({
    method: 'DELETE',
    url: `/api/models/${encodeURIComponent(id)}`,
  })
}

export function testSavedModel(configId: string): Promise<ModelTestResult> {
  return requestData<ModelTestResult>({
    method: 'POST',
    url: '/api/models/test',
    data: { model_id: configId },
    timeout: 910000,
  })
}

export function testModelForm(
  payload: Partial<UpsertModelPayload> & { config_id?: string },
): Promise<ModelTestResult> {
  return requestData<ModelTestResult>({
    method: 'POST',
    url: '/api/models/test',
    data: payload,
    timeout: 910000,
  })
}
