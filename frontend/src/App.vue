<template>
  <el-config-provider :locale="zhCn">
    <main
      v-if="showSessionVerifyShell"
      class="session-verify-shell"
      data-session-verify-shell
      aria-labelledby="session-verify-title"
    >
      <section class="session-verify-card">
        <div class="verify-head">
          <span class="swiss-chip is-missing">
            <el-icon><WarningFilled /></el-icon>
            <span>会话验证暂未完成</span>
          </span>
          <span v-if="authStore.verifyErrorCode" class="verify-code mono-text tabular-nums">
            {{ authStore.verifyErrorCode }}
          </span>
        </div>

        <h1 id="session-verify-title" class="verify-title">暂时无法验证当前登录状态</h1>
        <p class="verify-desc">
          网络连接异常或后端服务暂时繁忙，系统已保留您当前的登录凭据（未退出账号）。请待服务恢复后点击「重试验证」继续访问。
        </p>

        <div class="swiss-callout is-warning verify-alert" role="alert" aria-live="polite">
          <el-icon class="alert-icon"><RefreshRight /></el-icon>
          <div class="alert-content">
            <div class="alert-msg">{{ authStore.verifyError }}</div>
            <div class="alert-meta mono-text tabular-nums">
              <span>目标路径：{{ route.fullPath }}</span>
              <span v-if="authStore.verifyRetryCount > 0">
                · 已重试 {{ authStore.verifyRetryCount }} 次
              </span>
            </div>
          </div>
        </div>

        <div class="verify-actions">
          <el-button
            type="primary"
            data-retry-verify
            :loading="authStore.loading || settlingRoute"
            @click="handleRetryVerify"
          >
            <el-icon v-if="!authStore.loading && !settlingRoute"><RefreshRight /></el-icon>
            <span>重试验证</span>
          </el-button>
          <el-button
            data-verify-logout
            :disabled="loggingOut || settlingRoute"
            :loading="loggingOut"
            @click="handleManualLogout"
          >
            <el-icon v-if="!loggingOut"><SwitchButton /></el-icon>
            <span>退出登录</span>
          </el-button>
        </div>
      </section>
    </main>

    <router-view v-else-if="canRenderCurrentRoute" />

    <div v-else class="session-settling-shell" role="status" aria-live="polite">
      <span class="sr-only">正在核对访问权限…</span>
    </div>
  </el-config-provider>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { RefreshRight, SwitchButton, WarningFilled } from '@element-plus/icons-vue'
import zhCn from 'element-plus/es/locale/lang/zh-cn'
import { evaluateRouteAccess, resolvePostAuthTarget } from '@/router'
import { useAuthStore } from '@/stores/auth'

const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()
const loggingOut = ref(false)
const settlingRoute = ref(false)

const isAdminLoginRoute = computed(() => route.path === '/admin/login')

const showSessionVerifyShell = computed(
  () => authStore.hasPendingSessionVerification && !isAdminLoginRoute.value,
)

const canRenderCurrentRoute = computed(() => {
  if (route.matched.length === 0) return false
  if (isAdminLoginRoute.value) return true
  if (settlingRoute.value) return false
  if (!authStore.initialized) return false
  if (authStore.hasPendingSessionVerification) return false
  return evaluateRouteAccess(route, authStore.isAuthenticated, authStore.user?.role) === 'allow'
})

async function handleRetryVerify() {
  if (authStore.loading || loggingOut.value || settlingRoute.value) return
  settlingRoute.value = true
  try {
    const profile = await authStore.retrySessionVerification()

    if (profile) {
      if (route.path === '/login') {
        await router.replace(resolvePostAuthTarget(route.query.redirect))
        return
      }

      const access = evaluateRouteAccess(route, true, profile.role)
      if (access === 'forbidden') {
        await router.replace('/403')
      } else if (access === 'unauthenticated') {
        await router.replace({
          path: authStore.getLoginPath(),
          query: { redirect: route.fullPath },
        })
      }
      return
    }

    const loginPath = authStore.getLoginPath()
    if (
      !authStore.hasPendingSessionVerification &&
      route.path !== '/login' &&
      route.path !== '/admin/login'
    ) {
      await router.replace({
        path: loginPath,
        query: { redirect: route.fullPath },
      })
    }
  } finally {
    settlingRoute.value = false
  }
}

async function handleManualLogout() {
  if (loggingOut.value || settlingRoute.value) return
  loggingOut.value = true
  settlingRoute.value = true
  try {
    const loginPath = authStore.getLoginPath()
    await authStore.logout()
    if (route.path !== loginPath) {
      await router.replace(loginPath)
    }
  } finally {
    loggingOut.value = false
    settlingRoute.value = false
  }
}

function handleBrowserOnline() {
  if (
    showSessionVerifyShell.value &&
    !authStore.loading &&
    !loggingOut.value &&
    !settlingRoute.value
  ) {
    void handleRetryVerify()
  }
}

onMounted(() => {
  window.addEventListener('online', handleBrowserOnline)
})

onBeforeUnmount(() => {
  window.removeEventListener('online', handleBrowserOnline)
})
</script>

<style scoped>
.session-settling-shell {
  min-height: 100dvh;
  background: var(--bg-canvas);
}

.session-verify-shell {
  min-height: 100dvh;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 24px 16px;
  background: var(--bg-canvas);
}

.session-verify-card {
  width: 100%;
  max-width: 468px;
  background: var(--bg-surface);
  border: 1px solid var(--border-light);
  border-top: 3px solid var(--status-missing);
  border-radius: var(--radius-md);
  box-shadow: var(--shadow-sm);
  padding: 24px 24px 22px;
}

.verify-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  flex-wrap: wrap;
}

.verify-code {
  font-size: 12px;
  color: var(--text-muted);
  padding: 2px 7px;
  border-radius: var(--radius-sm);
  background: var(--bg-subtle);
  border: 1px solid var(--border-light);
}

.verify-title {
  margin: 14px 0 6px;
  font-size: 19px;
  font-weight: 600;
  line-height: 1.35;
  letter-spacing: -0.01em;
  color: var(--text-primary);
}

.verify-desc {
  margin: 0 0 16px;
  font-size: 13.5px;
  line-height: 1.6;
  color: var(--text-secondary);
}

.verify-alert {
  margin-bottom: 18px;
}

.alert-icon {
  margin-top: 2px;
  font-size: 15px;
  color: var(--status-missing);
  flex-shrink: 0;
}

.alert-content {
  min-width: 0;
  flex: 1;
}

.alert-msg {
  font-size: 13px;
  font-weight: 500;
  color: var(--text-primary);
  word-break: break-word;
}

.alert-meta {
  margin-top: 4px;
  font-size: 11.5px;
  color: var(--text-muted);
  word-break: break-all;
}

.verify-actions {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}

@media (max-width: 767px) {
  .session-verify-shell {
    padding: 16px 12px;
  }

  .session-verify-card {
    padding: 18px 16px;
  }

  .verify-actions {
    flex-direction: column;
    align-items: stretch;
  }

  .verify-actions :deep(.el-button) {
    width: 100%;
    margin-left: 0;
    min-height: 40px;
  }
}

@media (forced-colors: active) {
  .session-verify-card {
    border: 2px solid CanvasText;
    border-top-width: 4px;
  }
}
</style>
