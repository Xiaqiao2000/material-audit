<template>
  <main class="status-page" data-forbidden-page>
    <section class="status-card" aria-labelledby="forbidden-title">
      <header class="status-card-bar">
        <span class="swiss-chip status-badge is-fail">
          <el-icon><Lock /></el-icon>
          <span>权限隔离拦截</span>
        </span>
        <span class="status-protocol mono-text tabular-nums">HTTP 403</span>
      </header>

      <div class="status-card-body">
        <div class="code-row">
          <span class="status-code mono-text tabular-nums">403</span>
          <div class="code-meta">
            <h1 id="forbidden-title">无权访问该页面</h1>
          </div>
        </div>

        <p class="status-desc" data-forbidden-desc>
          <template v-if="authStore.isManager">
            当前账号角色为「项目经理」，拥有审核工作台与审批中心权限，但无系统管理员专属权限。请返回{{ workspaceLabel }}继续操作。
          </template>
          <template v-else>
            当前账号无权访问该管理页面，请返回{{ workspaceLabel }}继续操作。
          </template>
        </p>

        <div class="status-actions">
          <el-button type="primary" data-forbidden-home @click="goHome">
            {{ authStore.isSharedWorkspace ? '返回团队工作区' : '返回我的工作台' }}
          </el-button>
          <el-button v-if="authStore.isManager" data-forbidden-approvals @click="goApprovals">
            前往审批中心
          </el-button>
          <el-button :icon="Back" data-forbidden-back @click="goBack">返回上一页</el-button>
        </div>
      </div>
    </section>
  </main>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useRouter } from 'vue-router'
import { Back, Lock } from '@element-plus/icons-vue'
import { DEFAULT_HOME_PATH } from '@/router'
import { useAuthStore } from '@/stores/auth'

const router = useRouter()
const authStore = useAuthStore()

const workspaceLabel = computed(() =>
  authStore.isSharedWorkspace ? '团队审核工作区' : '个人审核工作区',
)

function goHome(): void {
  if (!authStore.isAuthenticated) {
    void router.replace(authStore.getLoginPath())
    return
  }
  void router.replace(DEFAULT_HOME_PATH)
}

function goApprovals(): void {
  if (!authStore.isAuthenticated) {
    void router.replace(authStore.getLoginPath())
    return
  }
  void router.replace('/approvals')
}

function goBack(): void {
  if (window.history.length > 1) {
    router.back()
  } else {
    goHome()
  }
}
</script>

<style scoped>
.status-page {
  min-height: 100vh;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 24px;
  background: var(--bg-canvas, #f5f6f8);
  color: var(--text-primary, #18181b);
}

.status-card {
  width: 100%;
  max-width: 500px;
  background: var(--bg-surface, #ffffff);
  border: 1px solid var(--border-strong, #b8bfc9);
  border-radius: 8px;
  overflow: hidden;
  box-shadow: 0 2px 8px rgba(24, 24, 27, 0.05);
}

.status-card-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 12px 24px;
  background: var(--bg-subtle, #f0f2f5);
  border-bottom: 1px solid var(--border-light, #d8dce3);
}

.status-badge {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 8px;
  border-radius: 4px;
  font-size: 12px;
  font-weight: 600;
  color: var(--status-fail, #b42b25);
  background: var(--status-fail-bg, #fceceb);
  border: 1px solid var(--status-fail-bd, #f0c0bd);
}

.status-protocol {
  font-size: 11.5px;
  font-weight: 600;
  color: var(--text-muted, #646973);
}

.status-card-body {
  padding: 28px 24px 24px;
}

.code-row {
  display: flex;
  align-items: center;
  gap: 16px;
  padding-left: 14px;
  border-left: 3px solid var(--status-fail, #b42b25);
  margin-bottom: 16px;
}

.status-code {
  font-size: 40px;
  font-weight: 700;
  line-height: 1;
  letter-spacing: -0.03em;
  color: var(--status-fail, #b42b25);
}

.code-meta h1 {
  margin: 0;
  font-size: 20px;
  font-weight: 700;
  line-height: 1.3;
  color: var(--text-primary, #18181b);
}

.status-desc {
  margin: 0 0 22px;
  color: var(--text-secondary, #3f3f46);
  font-size: 13.5px;
  line-height: 1.68;
}

.status-actions {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  padding-top: 18px;
  border-top: 1px solid var(--border-light, #d8dce3);
}

@media (forced-colors: active) {
  .code-row {
    border-left-color: CanvasText;
  }
}
</style>
