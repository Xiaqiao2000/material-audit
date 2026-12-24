<template>
  <main class="login-page" data-login-page :data-auth-mode="authMode">
    <div class="login-shell">
      <section class="login-brief" aria-labelledby="login-system-title">
        <h1 id="login-system-title">AI 材料自动审核工具</h1>
        <p class="brief-desc">按合同要求审核验收材料，查看问题、原文依据和修改建议。</p>
      </section>

      <section class="login-panel" aria-labelledby="login-form-title">
        <div class="login-panel-header">
          <h2 id="login-form-title">账号登录</h2>
          <p>{{ isAdMode ? '使用公司短域账号或本地管理员账号登录。' : '使用本地账号登录。' }}</p>
        </div>

        <div v-if="noticeText" class="swiss-banner is-warning" data-login-notice role="status">
          <el-icon class="banner-icon"><WarningFilled /></el-icon>
          <span class="banner-text">{{ noticeText }}</span>
          <button
            type="button"
            class="banner-close"
            aria-label="关闭会话提示"
            @click="noticeText = ''"
          >
            关闭
          </button>
        </div>

        <div v-if="modeError" class="swiss-banner is-warning" data-auth-mode-error role="alert">
          <el-icon class="banner-icon"><WarningFilled /></el-icon>
          <span class="banner-text">{{ modeError }}</span>
          <button
            type="button"
            class="banner-close"
            data-retry-auth-mode
            :disabled="modeLoading"
            @click="loadAuthMode"
          >
            {{ modeLoading ? '重试中…' : '重试连接' }}
          </button>
        </div>

        <div v-if="errorText" class="swiss-banner is-error" data-login-error role="alert">
          <el-icon class="banner-icon"><CircleClose /></el-icon>
          <span class="banner-text">{{ errorText }}</span>
          <button
            type="button"
            class="banner-close"
            aria-label="关闭错误提示"
            @click="errorText = ''"
          >
            关闭
          </button>
        </div>

        <el-form
          ref="formRef"
          :model="form"
          :rules="rules"
          :validate-on-rule-change="false"
          label-position="top"
          size="large"
          class="login-form"
          @submit.prevent="handleSubmit"
        >
          <el-form-item :label="isAdMode ? '登录账号' : '用户名'" prop="username">
            <el-input
              v-model.trim="form.username"
              :placeholder="isAdMode ? '请输入账号' : '请输入用户名'"
              autocomplete="username"
              :prefix-icon="User"
              data-login-username
              @input="clearError"
            />
          </el-form-item>

          <el-form-item label="密码" prop="password">
            <el-input
              v-model="form.password"
              type="password"
              placeholder="请输入密码"
              autocomplete="current-password"
              :prefix-icon="Lock"
              data-login-password
              @input="clearError"
              @keyup.enter="handleSubmit"
            />
          </el-form-item>

          <el-button
            type="primary"
            native-type="submit"
            :loading="submitting"
            class="login-submit-btn"
            data-login-submit
          >
            登录
          </el-button>
        </el-form>

        <p v-if="!isAdMode" class="login-footnote" data-login-footnote>如需开通账号，请联系管理员。</p>
      </section>
    </div>
  </main>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { onBeforeRouteLeave, useRoute, useRouter } from 'vue-router'
import { CircleClose, Lock, User, WarningFilled } from '@element-plus/icons-vue'
import { ElMessage, type FormInstance, type FormRules } from 'element-plus'
import { fetchAuthMode } from '@/api/auth'
import { showErrorToast } from '@/api/http'
import type { AuthMode } from '@/api/types'
import { resolvePostAuthTarget } from '@/router'
import { useAuthStore } from '@/stores/auth'

const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()

const formRef = ref<FormInstance>()
const submitting = ref(false)
const modeLoading = ref(false)
const authMode = ref<AuthMode>('local')
const modeError = ref('')
const noticeText = ref('')
const errorText = ref('')

let authModeRequestSeq = 0
let isUnmounted = false

const isAdMode = computed(() => authMode.value === 'ad')

const form = reactive({
  username: '',
  password: '',
})

const rules = computed<FormRules>(() => ({
  username: [
    {
      required: true,
      message: isAdMode.value ? '请输入登录账号' : '请输入用户名',
      trigger: 'blur',
    },
  ],
  password: [
    {
      required: true,
      message: '请输入密码',
      trigger: 'blur',
    },
  ],
}))

function clearPassword(): void {
  form.password = ''
}

function clearError(): void {
  if (errorText.value) {
    errorText.value = ''
  }
}

watch(authMode, () => {
  clearPassword()
  formRef.value?.clearValidate()
  void nextTick(() => {
    formRef.value?.clearValidate()
  })
})

async function loadAuthMode(): Promise<void> {
  const reqSeq = ++authModeRequestSeq
  modeLoading.value = true
  modeError.value = ''
  try {
    const { mode } = await fetchAuthMode()
    if (isUnmounted || reqSeq !== authModeRequestSeq) return
    const modeChanged = authMode.value !== mode
    if (modeChanged) {
      clearPassword()
    }
    authMode.value = mode
    if (modeChanged) {
      formRef.value?.clearValidate()
      void nextTick(() => {
        formRef.value?.clearValidate()
      })
    }
    modeError.value = ''
  } catch (err) {
    if (isUnmounted || reqSeq !== authModeRequestSeq) return
    const fallback = '暂时无法获取登录模式配置，请检查后端服务状态后重试'
    modeError.value = err instanceof Error && err.message ? err.message : fallback
  } finally {
    if (!isUnmounted && reqSeq === authModeRequestSeq) {
      modeLoading.value = false
    }
  }
}

onMounted(() => {
  const notice = authStore.consumeSessionNotice()
  if (notice) {
    noticeText.value = notice
  }
  void loadAuthMode()
})

onBeforeRouteLeave(() => {
  clearPassword()
})

onBeforeUnmount(() => {
  isUnmounted = true
  clearPassword()
})

async function handleSubmit(): Promise<void> {
  if (submitting.value) return

  if (!formRef.value) return
  const valid = await formRef.value.validate().catch(() => false)
  if (!valid) return

  const username = form.username
  const password = form.password
  errorText.value = ''
  submitting.value = true
  try {
    const profile = await authStore.login(username, password)
    clearPassword()
    ElMessage.success(`欢迎回来，${profile.display_name || profile.username}`)
    await router.replace(resolvePostAuthTarget(route.query.redirect))
  } catch (err) {
    const fallback = isAdMode.value
      ? '登录失败，请核对账号与对应认证密码'
      : '登录失败，请核对用户名和密码'
    errorText.value = err instanceof Error && err.message ? err.message : fallback
    showErrorToast(err, fallback)
  } finally {
    clearPassword()
    submitting.value = false
  }
}
</script>

<style scoped>
.login-page {
  min-height: 100vh;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 28px 20px;
  background: var(--bg-canvas, #f5f6f8);
  color: var(--text-primary, #18181b);
}

.login-shell {
  width: 100%;
  max-width: 980px;
  display: grid;
  grid-template-columns: 1.15fr 0.85fr;
  background: var(--bg-surface, #ffffff);
  border: 1px solid var(--border-strong, #b8bfc9);
  border-radius: 8px;
  overflow: hidden;
  box-shadow: 0 2px 8px rgba(24, 24, 27, 0.05);
}

.login-brief {
  background: var(--bg-sidebar, #eceef2);
  color: var(--text-primary, #18181b);
  border-right: 1px solid var(--border-light, #d8dce3);
  padding: 44px 40px;
  display: flex;
  flex-direction: column;
  justify-content: center;
}

.login-brief h1 {
  margin: 0 0 14px;
  font-size: 26px;
  line-height: 1.32;
  font-weight: 700;
  letter-spacing: -0.02em;
  color: var(--text-primary, #18181b);
}

.brief-desc {
  margin: 0;
  color: var(--text-secondary, #3f3f46);
  font-size: 13.5px;
  line-height: 1.72;
}

.login-panel {
  background: var(--bg-surface, #ffffff);
  padding: 44px 38px;
  display: flex;
  flex-direction: column;
  justify-content: center;
}

.login-panel-header h2 {
  margin: 0;
  font-size: 22px;
  font-weight: 700;
  letter-spacing: -0.01em;
  color: var(--text-primary, #18181b);
}

.login-panel-header p {
  margin: 6px 0 22px;
  font-size: 13px;
  color: var(--text-muted, #646973);
  line-height: 1.5;
}

.swiss-banner {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 10px 12px;
  border-radius: 4px;
  border: 1px solid var(--border-light, #d8dce3);
  margin-bottom: 16px;
  font-size: 12.5px;
  line-height: 1.5;
}

.swiss-banner.is-warning {
  background: var(--status-missing-bg, #fdf4e6);
  border-color: var(--status-missing-bd, #ebd1a7);
  color: var(--status-missing, #925210);
}

.swiss-banner.is-error {
  background: var(--status-fail-bg, #fceceb);
  border-color: var(--status-fail-bd, #f0c0bd);
  color: var(--status-fail, #b42b25);
}

.banner-icon {
  margin-top: 2px;
  flex-shrink: 0;
  font-size: 15px;
}

.banner-text {
  flex: 1;
  min-width: 0;
  word-break: break-word;
}

.banner-close {
  background: transparent;
  border: 0;
  padding: 0 2px;
  font-size: 12px;
  font-weight: 600;
  color: inherit;
  cursor: pointer;
  flex-shrink: 0;
  text-decoration: underline;
}

.banner-close:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}

.login-form :deep(.el-form-item__label) {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--text-secondary, #3f3f46);
  padding-bottom: 6px;
  line-height: 1.35;
}

.login-submit-btn {
  width: 100%;
  margin-top: 8px;
  height: 42px;
  font-size: 14px;
  font-weight: 600;
  border-radius: 4px;
  background-color: var(--brand-primary, #284b9a);
  border-color: var(--brand-primary, #284b9a);
  box-shadow: none;
  transition: background-color 0.15s ease, border-color 0.15s ease, transform 0.08s ease;
}

.login-submit-btn:hover,
.login-submit-btn:focus-visible {
  background-color: var(--brand-primary-hover, #1f3c7d);
  border-color: var(--brand-primary-hover, #1f3c7d);
}

.login-submit-btn:active {
  transform: translateY(1px);
}

.login-footnote {
  margin-top: 22px;
  padding-top: 16px;
  border-top: 1px solid var(--border-light, #d8dce3);
  font-size: 12px;
  line-height: 1.55;
  color: var(--text-muted, #646973);
  text-align: center;
}

@media (max-width: 820px) {
  .login-page {
    padding: 16px 12px;
  }

  .login-shell {
    grid-template-columns: 1fr;
  }

  .login-brief {
    border-right: 0;
    border-bottom: 1px solid var(--border-light, #d8dce3);
    padding: 28px 24px;
    gap: 24px;
  }

  .login-brief h1 {
    font-size: 22px;
  }

  .login-panel {
    padding: 28px 24px;
  }
}
</style>
