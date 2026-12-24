import axios, { AxiosError, type AxiosRequestConfig, type AxiosResponse } from 'axios'
import { ElMessage } from 'element-plus'
import { createIdempotencyKey } from '@/utils/idempotency'
import { stopAllPollers } from '@/utils/polling'

export type AuthSessionEntry = 'standard' | 'admin'

export const SESSION_TOKEN_KEY = 'ai_audit_session_token'
export const ADMIN_SESSION_TOKEN_KEY = 'ai_audit_admin_session_token'
export const SESSION_ENTRY_KEY = 'ai_audit_session_entry'

export interface ApiEnvelope<T> {
  code: number | string
  message: string
  data: T
  details?: Record<string, unknown>
}

export interface PaginatedData<T> {
  items: T[]
  total: number
  page: number
  page_size: number
}

export class ApiError extends Error {
  httpStatus: number
  code: number | string
  details?: Record<string, unknown>

  constructor(
    message: string,
    httpStatus: number,
    code: number | string = httpStatus,
    details?: Record<string, unknown>,
  ) {
    super(message)
    this.name = 'ApiError'
    this.httpStatus = httpStatus
    this.code = code
    this.details = details
  }
}

export function isUnauthorizedError(err: unknown): err is ApiError {
  return err instanceof ApiError && err.httpStatus === 401
}

let unauthorizedHandler: ((reason: string, code?: string | number) => void) | null = null

export function setUnauthorizedHandler(
  handler: (reason: string, code?: string | number) => void,
): void {
  unauthorizedHandler = handler
}

function getTokenStorageKey(entry: AuthSessionEntry): string {
  return entry === 'admin' ? ADMIN_SESSION_TOKEN_KEY : SESSION_TOKEN_KEY
}

export function getActiveSessionEntry(): AuthSessionEntry {
  return sessionStorage.getItem(SESSION_ENTRY_KEY) === 'admin' ? 'admin' : 'standard'
}

export function setActiveSessionEntry(entry: AuthSessionEntry): void {
  sessionStorage.setItem(SESSION_ENTRY_KEY, entry === 'admin' ? 'admin' : 'standard')
}

export function getStoredToken(entry?: AuthSessionEntry): string {
  const resolvedEntry = entry ?? getActiveSessionEntry()
  return sessionStorage.getItem(getTokenStorageKey(resolvedEntry)) || ''
}

export function setStoredToken(token: string, entry?: AuthSessionEntry): void {
  const resolvedEntry = entry ?? getActiveSessionEntry()
  const key = getTokenStorageKey(resolvedEntry)
  if (token) {
    sessionStorage.setItem(key, token)
  } else {
    sessionStorage.removeItem(key)
  }
}

function normalizeRequestPath(url?: string): string {
  if (!url) return ''
  const withoutQuery = url.split(/[?#]/, 1)[0] || ''
  return withoutQuery.replace(/\/+$/, '')
}

function isAnonymousAuthEndpoint(url?: string): boolean {
  const path = normalizeRequestPath(url)
  return (
    path === '/api/auth/mode' ||
    path === '/api/auth/password-challenge' ||
    path === '/api/auth/login' ||
    path === '/api/auth/admin/login' ||
    path.endsWith('/api/auth/mode') ||
    path.endsWith('/api/auth/password-challenge') ||
    path.endsWith('/api/auth/login') ||
    path.endsWith('/api/auth/admin/login')
  )
}

export const httpClient = axios.create({
  baseURL: import.meta.env.BASE_URL,
  timeout: 60000,
  headers: {
    Accept: 'application/json',
  },
})

httpClient.interceptors.request.use((config) => {
  // A timeout may hide the response headers. Generate a fresh lookup ID
  // for each write, independent of the stable business idempotency key.
  if (config.url?.startsWith('/api/') && ['post', 'put', 'patch', 'delete'].includes(config.method?.toLowerCase() ?? '')) {
    config.headers['X-Audit-Action-ID'] = createIdempotencyKey().replaceAll('-', '')
  }
  if (isAnonymousAuthEndpoint(config.url)) {
    if (config.headers) {
      if (typeof config.headers.delete === 'function') {
        config.headers.delete('Authorization')
      } else {
        delete (config.headers as Record<string, unknown>).Authorization
        delete (config.headers as Record<string, unknown>).authorization
      }
    }
    return config
  }

  const token = getStoredToken()
  if (token) {
    config.headers = config.headers || {}
    config.headers.Authorization = `Bearer ${token}`
  }
  return config
})

async function extractErrorPayload(
  err: AxiosError,
): Promise<{ message: string; code: number | string; details?: Record<string, unknown> }> {
  const status = err.response?.status ?? 0
  let data: unknown = err.response?.data

  if (data instanceof Blob && data.type.includes('application/json')) {
    try {
      data = JSON.parse(await data.text())
    } catch {
      data = null
    }
  }

  if (data && typeof data === 'object') {
    const obj = data as Record<string, unknown>
    const msg =
      (typeof obj.message === 'string' && obj.message.trim()) ||
      (typeof obj.detail === 'string' && obj.detail.trim()) ||
      (typeof obj.error === 'string' && obj.error.trim()) ||
      ''
    const code =
      typeof obj.code === 'string' || typeof obj.code === 'number' ? obj.code : status
    const details =
      obj.details && typeof obj.details === 'object'
        ? (obj.details as Record<string, unknown>)
        : undefined
    if (msg) {
      return { message: msg, code, details }
    }
  }

  if (err.code === 'ECONNABORTED') {
    return { message: '请求超时，请检查服务连接或稍后重试', code: 'TIMEOUT' }
  }
  if (!err.response) {
    return { message: '无法连接后端服务，请确认网络连接或服务状态后重试', code: 'NETWORK_ERROR' }
  }
  if (status === 401) {
    return { message: '登录会话已失效，请重新登录', code: 'UNAUTHORIZED' }
  }
  if (status === 403) {
    return { message: '无权访问该功能或接口', code: 'FORBIDDEN' }
  }
  if (status === 404) {
    return { message: '请求的资源不存在或无权查看', code: 'NOT_FOUND' }
  }
  if (status === 502 || status === 503 || status === 504) {
    return { message: `服务暂时不可用（HTTP ${status}），请稍后重试`, code: status }
  }
  if (status >= 500) {
    return { message: `服务端异常（HTTP ${status}），请稍后重试`, code: status }
  }
  return { message: `请求失败（HTTP ${status}）`, code: status }
}

httpClient.interceptors.response.use(
  (response) => response,
  async (error: AxiosError) => {
    const status = error.response?.status ?? 0
    const { message, code, details } = await extractErrorPayload(error)

    if (status === 401) {
      const path = normalizeRequestPath(error.config?.url)
      const method = (error.config?.method || 'get').toLowerCase()
      const isAuthLifecycleCall =
        path.endsWith('/api/auth/login') ||
        path.endsWith('/api/auth/admin/login') ||
        path.endsWith('/api/auth/mode') ||
        path.endsWith('/api/auth/password-challenge') ||
        path.endsWith('/api/auth/logout') ||
        (method === 'get' && path.endsWith('/api/auth/me'))
      const token = getStoredToken()
      if (!isAuthLifecycleCall && token && error.config?.headers?.Authorization === `Bearer ${token}`) {
        stopAllPollers()
        unauthorizedHandler?.(message, code)
      }
    }

    const trace = error.response?.headers?.['x-request-id']
    const action = error.config?.headers?.['X-Audit-Action-ID']
    const validId = (v: unknown): v is string => typeof v === 'string' && /^[a-f0-9]{32}$/.test(v)
    let description = message
    if (validId(trace)) description += '（排查编号 ' + trace + '）'
    else if (validId(action)) description += '（请求排查编号 ' + action + '，未收到服务端编号）'
    return Promise.reject(new ApiError(description, status, code, details))
  },
)

export async function requestData<T>(config: AxiosRequestConfig): Promise<T> {
  const resp: AxiosResponse<ApiEnvelope<T> | T> = await httpClient.request(config)
  const body = resp.data
  if (body && typeof body === 'object' && 'code' in body && 'data' in body) {
    const env = body as ApiEnvelope<T>
    if (env.code !== 0 && env.code !== '0' && env.code !== 'OK') {
      throw new ApiError(env.message || '操作失败', resp.status, env.code, env.details)
    }
    return env.data
  }
  return body as T
}

export async function requestFullResponse<T>(
  config: AxiosRequestConfig,
): Promise<{ status: number; data: T; headers: AxiosResponse['headers'] }> {
  const resp: AxiosResponse<ApiEnvelope<T> | T> = await httpClient.request(config)
  const body = resp.data
  if (body && typeof body === 'object' && 'code' in body && 'data' in body) {
    const env = body as ApiEnvelope<T>
    if (env.code !== 0 && env.code !== '0' && env.code !== 'OK') {
      throw new ApiError(env.message || '操作失败', resp.status, env.code, env.details)
    }
    return { status: resp.status, data: env.data, headers: resp.headers }
  }
  return { status: resp.status, data: body as T, headers: resp.headers }
}

export async function requestBlob(
  config: AxiosRequestConfig,
): Promise<{ blob: Blob; headers: AxiosResponse['headers'] }> {
  const resp = await httpClient.request<Blob>({
    ...config,
    responseType: 'blob',
    headers: {
      ...(config.headers || {}),
      Accept: '*/*',
    },
  })
  return { blob: resp.data, headers: resp.headers }
}

export async function fetchAllPages<T>(
  url: string,
  params: Record<string, unknown> = {},
  pageSize = 100,
): Promise<T[]> {
  const results: T[] = []
  for (let page = 1; ; page += 1) {
    const data = await requestData<T[] | PaginatedData<T>>({
      method: 'GET',
      url,
      params: { ...params, page, page_size: pageSize },
    })
    if (Array.isArray(data)) {
      return data
    }
    const items = Array.isArray(data.items) ? data.items : []
    results.push(...items)
    const total = typeof data.total === 'number' ? data.total : results.length
    if (items.length === 0 || results.length >= total) {
      return results
    }
  }
}

export function getErrorMessage(err: unknown, fallback = '操作失败'): string {
  return err instanceof Error && err.message ? err.message : fallback
}

export function showErrorToast(err: unknown, fallback = '操作失败'): void {
  ElMessage.error(getErrorMessage(err, fallback))
}
