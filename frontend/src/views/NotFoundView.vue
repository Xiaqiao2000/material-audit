<template>
  <main class="status-page" data-notfound-page>
    <section class="status-card" aria-labelledby="notfound-title">
      <header class="status-card-bar">
        <span class="swiss-chip status-badge is-incomplete">
          <el-icon><Compass /></el-icon>
          <span>路由未命中</span>
        </span>
        <span class="status-protocol mono-text tabular-nums">HTTP 404</span>
      </header>

      <div class="status-card-body">
        <div class="code-row">
          <span class="status-code mono-text tabular-nums">404</span>
          <div class="code-meta">
            <h1 id="notfound-title">页面不存在</h1>
          </div>
        </div>

        <p class="status-desc">
          未找到与当前地址匹配的功能页面，请核对访问链接或返回主工作台继续操作。
        </p>

        <div class="route-box">
          <span class="route-label">请求路径</span>
          <code class="route-value mono-text">{{ route.fullPath }}</code>
        </div>

        <div class="status-actions">
          <el-button type="primary" data-notfound-home @click="goHome">
            {{ authStore.isAuthenticated ? '返回工作台首页' : '前往登录页' }}
          </el-button>
          <el-button :icon="Back" data-notfound-back @click="goBack">返回上一页</el-button>
        </div>
      </div>
    </section>
  </main>
</template>

<script setup lang="ts">
import { useRoute, useRouter } from 'vue-router'
import { Back, Compass } from '@element-plus/icons-vue'
import { DEFAULT_HOME_PATH } from '@/router'
import { useAuthStore } from '@/stores/auth'

const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()

function goHome(): void {
  if (!authStore.isAuthenticated) {
    void router.replace('/login')
    return
  }
  void router.replace(DEFAULT_HOME_PATH)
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
  color: var(--status-incomplete, #475569);
  background: var(--status-incomplete-bg, #eef1f4);
  border: 1px solid var(--status-incomplete-bd, #cbd2dc);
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
  border-left: 3px solid var(--brand-primary, #284b9a);
  margin-bottom: 16px;
}

.status-code {
  font-size: 40px;
  font-weight: 700;
  line-height: 1;
  letter-spacing: -0.03em;
  color: var(--text-primary, #18181b);
}

.code-meta h1 {
  margin: 0;
  font-size: 20px;
  font-weight: 700;
  line-height: 1.3;
  color: var(--text-primary, #18181b);
}

.status-desc {
  margin: 0 0 14px;
  color: var(--text-secondary, #3f3f46);
  font-size: 13.5px;
  line-height: 1.68;
}

.route-box {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 12px;
  margin-bottom: 22px;
  background: var(--bg-subtle, #f0f2f5);
  border: 1px solid var(--border-light, #d8dce3);
  border-radius: 4px;
}

.route-label {
  font-size: 12px;
  font-weight: 600;
  color: var(--text-muted, #646973);
  flex-shrink: 0;
}

.route-value {
  font-size: 12px;
  color: var(--text-primary, #18181b);
  word-break: break-all;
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
