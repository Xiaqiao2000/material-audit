import { requestData } from './http'
import type { AuthMode, UserItem } from './types'

export interface AuthModeResponse {
  mode: AuthMode
}

export async function fetchAuthMode(): Promise<AuthModeResponse> {
  const data = await requestData<{ mode?: unknown }>({
    method: 'GET',
    url: '/api/auth/mode',
  })

  if (!data || (data.mode !== 'local' && data.mode !== 'ad')) {
    throw new Error('认证模式配置异常，请检查后端服务状态或联系系统管理员')
  }

  return { mode: data.mode }
}

export function updateProfile(displayName: string): Promise<UserItem> {
  return requestData<UserItem>({
    method: 'PUT',
    url: '/api/auth/me',
    data: { display_name: displayName },
  })
}
