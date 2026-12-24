import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { updateProfile as requestUpdateProfile } from '@/api/auth'
import {
  ApiError,
  getActiveSessionEntry,
  getStoredToken,
  isUnauthorizedError,
  requestData,
  setActiveSessionEntry,
  setStoredToken,
  type AuthSessionEntry,
} from '@/api/http'
import type { AuthSource, UserRole, WorkspaceMode } from '@/api/types'
import { requestEncryptedPasswordData } from '@/utils/passwordEnvelope'
import { stopAllPollers } from '@/utils/polling'

export type { UserRole }

export interface UserProfile {
  id: number | string
  username: string
  display_name: string
  role: UserRole
  status: 'active' | 'disabled' | string
  auth_source?: AuthSource
  workspace_mode?: WorkspaceMode
  created_at?: string
  last_login_at?: string | null
}

export interface LoginResponse {
  token: string
  access_token?: string
  expires_at?: string
  absolute_expires_at?: string
  auth_source?: AuthSource
  workspace_mode?: WorkspaceMode
  user: UserProfile
}

type MeResponse =
  | UserProfile
  | {
      user: UserProfile
      auth_source?: AuthSource
      workspace_mode?: WorkspaceMode
    }

function normalizeUserProfile(
  profile: UserProfile,
  fallback?: { auth_source?: AuthSource; workspace_mode?: WorkspaceMode },
): UserProfile {
  return {
    ...profile,
    auth_source: profile.auth_source ?? fallback?.auth_source,
    workspace_mode: profile.workspace_mode ?? fallback?.workspace_mode,
  }
}

export const useAuthStore = defineStore('auth', () => {
  const initialEntry = getActiveSessionEntry()
  let resolvedInitialEntry: AuthSessionEntry = initialEntry
  let resolvedInitialToken = getStoredToken(initialEntry)
  if (!resolvedInitialToken) {
    const standardStored = getStoredToken('standard')
    const adminStored = getStoredToken('admin')
    if (standardStored) {
      resolvedInitialEntry = 'standard'
      setActiveSessionEntry('standard')
      resolvedInitialToken = standardStored
    } else if (adminStored) {
      resolvedInitialEntry = 'admin'
      setActiveSessionEntry('admin')
      resolvedInitialToken = adminStored
    }
  }

  const activeEntry = ref<AuthSessionEntry>(resolvedInitialEntry)
  const token = ref<string>(resolvedInitialToken)
  const user = ref<UserProfile | null>(null)
  const initialized = ref<boolean>(false)
  const loading = ref<boolean>(false)
  const sessionNotice = ref<string>('')
  const verifyError = ref<string>('')
  const verifyErrorCode = ref<string | number>('')
  const verifyRetryCount = ref<number>(0)

  let inflightVerify: Promise<UserProfile | null> | null = null

  let sessionEpoch = 0
  function invalidatePendingSession() {
    sessionEpoch++
    inflightVerify = null
    loading.value = false
  }

  const isAuthenticated = computed(() => Boolean(token.value && user.value))
  const hasPendingSessionVerification = computed(() =>
    Boolean(token.value && !user.value && verifyError.value),
  )
  const isAdmin = computed(() => user.value?.role === 'admin')
  const isManager = computed(() => user.value?.role === 'manager')
  const isNormalUser = computed(() => user.value?.role === 'user')
  const canAccessWorkspace = computed(() =>
    Boolean(user.value?.role && ['user', 'manager', 'admin'].includes(user.value.role)),
  )
  const authSource = computed<AuthSource>(() =>
    user.value?.auth_source === 'ad' ? 'ad' : 'local',
  )
  const workspaceMode = computed<WorkspaceMode>(() =>
    user.value?.workspace_mode === 'shared' ? 'shared' : 'personal',
  )
  const isSharedWorkspace = computed<boolean>(() => workspaceMode.value === 'shared')
  const isAdUser = computed<boolean>(() => authSource.value === 'ad')
  const isLocalUser = computed<boolean>(() => authSource.value === 'local')

  function getLoginPath(): string {
    return '/login'
  }

  function clearSession(notice = '') {
    invalidatePendingSession()
    stopAllPollers()
    token.value = ''
    user.value = null
    verifyError.value = ''
    verifyErrorCode.value = ''
    verifyRetryCount.value = 0
    setStoredToken('', activeEntry.value)
    setStoredToken('', 'standard')
    setStoredToken('', 'admin')
    activeEntry.value = 'standard'
    setActiveSessionEntry('standard')
    if (notice) {
      sessionNotice.value = notice
    }
  }

  function consumeSessionNotice(): string {
    const msg = sessionNotice.value
    sessionNotice.value = ''
    return msg
  }

  async function fetchCurrentUser(): Promise<UserProfile | null> {
    activeEntry.value = getActiveSessionEntry()

    if (!token.value) {
      let stored = getStoredToken(activeEntry.value)
      if (!stored) {
        const standardStored = getStoredToken('standard')
        const adminStored = getStoredToken('admin')
        if (standardStored) {
          activeEntry.value = 'standard'
          setActiveSessionEntry('standard')
          stored = standardStored
        } else if (adminStored) {
          activeEntry.value = 'admin'
          setActiveSessionEntry('admin')
          stored = adminStored
        }
      }
      if (stored) {
        token.value = stored
      }
    }

    if (!token.value) {
      user.value = null
      verifyError.value = ''
      verifyErrorCode.value = ''
      verifyRetryCount.value = 0
      initialized.value = true
      return null
    }

    if (inflightVerify) {
      return inflightVerify
    }

    loading.value = true
    const epoch = sessionEpoch
    inflightVerify = (async () => {
      try {
        const data = await requestData<MeResponse>({
          method: 'GET',
          url: '/api/auth/me',
        })
        if (epoch !== sessionEpoch) return null
        const profile =
          'user' in data && data.user
            ? normalizeUserProfile(data.user, {
                auth_source: data.auth_source,
                workspace_mode: data.workspace_mode,
              })
            : normalizeUserProfile(data as UserProfile)
        user.value = profile
        verifyError.value = ''
        verifyErrorCode.value = ''
        verifyRetryCount.value = 0
        initialized.value = true
        return profile
      } catch (err) {
        if (epoch !== sessionEpoch) return null
        if (isUnauthorizedError(err)) {
          clearSession(err.message || '登录会话已失效，请重新登录')
          initialized.value = true
          return null
        }

        // Transient network / 5xx / 503 failure: preserve stored token and allow retry
        const fallbackMsg = '暂时无法连接服务验证当前会话，登录凭据已保留，请稍后重试'
        verifyError.value = err instanceof Error && err.message ? err.message : fallbackMsg
        if (err instanceof ApiError) {
          verifyErrorCode.value = err.httpStatus > 0 ? `HTTP ${err.httpStatus}` : String(err.code || 'NETWORK_ERROR')
        } else {
          verifyErrorCode.value = 'NETWORK_ERROR'
        }
        initialized.value = true
        return null
      } finally {
        if (epoch === sessionEpoch) {
          loading.value = false
          inflightVerify = null
        }
      }
    })()

    return inflightVerify
  }

  async function retrySessionVerification(): Promise<UserProfile | null> {
    verifyRetryCount.value += 1
    return fetchCurrentUser()
  }

  async function ensureInitialized(): Promise<void> {
    if (initialized.value && !hasPendingSessionVerification.value) return
    await fetchCurrentUser()
  }

  async function login(username: string, password: string): Promise<UserProfile> {
    invalidatePendingSession()
    const epoch = sessionEpoch
    loading.value = true
    try {
      const data = await requestEncryptedPasswordData<LoginResponse>({
        method: 'POST',
        url: '/api/auth/login',
        data: { username, password },
      })
      if (epoch !== sessionEpoch) throw new Error('登录状态已变更，请重新登录')
      const nextToken = data.token || data.access_token || ''
      if (!nextToken) {
        throw new Error('登录响应缺少有效会话令牌')
      }
      const profile = normalizeUserProfile(data.user, {
        auth_source: data.auth_source,
        workspace_mode: data.workspace_mode,
      })
      invalidatePendingSession()
      stopAllPollers()
      setStoredToken('', 'admin')
      activeEntry.value = 'standard'
      setActiveSessionEntry('standard')
      token.value = nextToken
      setStoredToken(nextToken, 'standard')
      user.value = profile
      verifyError.value = ''
      verifyErrorCode.value = ''
      verifyRetryCount.value = 0
      initialized.value = true
      sessionNotice.value = ''
      return profile
    } finally {
      if (epoch === sessionEpoch) loading.value = false
    }
  }

  async function adminLogin(username: string, password: string): Promise<UserProfile> {
    return login(username, password)
  }

  async function logout(): Promise<void> {
    const epoch = sessionEpoch
    try {
      if (token.value) {
        await requestData<unknown>({
          method: 'POST',
          url: '/api/auth/logout',
          timeout: 4000,
        })
      }
    } catch {
      // ignore network/already-revoked errors on logout
    } finally {
      if (epoch === sessionEpoch) {
        clearSession()
        initialized.value = true
      }
    }
  }

  async function updateProfile(displayName: string): Promise<UserProfile> {
    const epoch = sessionEpoch
    const updated = await requestUpdateProfile(displayName.trim())
    if (epoch !== sessionEpoch) throw new Error('当前账号已切换')
    const merged: UserProfile = {
      ...(user.value ?? {}),
      ...updated,
      auth_source: updated.auth_source ?? user.value?.auth_source,
      workspace_mode: updated.workspace_mode ?? user.value?.workspace_mode,
    }
    user.value = merged
    return merged
  }

  return {
    activeEntry,
    token,
    user,
    initialized,
    loading,
    sessionNotice,
    verifyError,
    verifyErrorCode,
    verifyRetryCount,
    isAuthenticated,
    hasPendingSessionVerification,
    isAdmin,
    isManager,
    isNormalUser,
    canAccessWorkspace,
    authSource,
    workspaceMode,
    isSharedWorkspace,
    isAdUser,
    isLocalUser,
    getLoginPath,
    clearSession,
    consumeSessionNotice,
    fetchCurrentUser,
    retrySessionVerification,
    ensureInitialized,
    login,
    adminLogin,
    logout,
    updateProfile,
  }
})
