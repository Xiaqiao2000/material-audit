<template>
  <div class="shell-wrapper">
    <a href="#user-main-content" class="skip-link">跳至主内容区</a>

    <aside class="shell-sidebar" aria-label="桌面端侧栏">
      <div class="brand-block">
        <div class="brand-mark" aria-hidden="true">审</div>
        <div class="brand-meta">
          <div class="brand-title">AI 材料自动审核</div>
          <div class="brand-sub" data-workspace-subtitle>{{ workspaceSubtitle }}</div>
        </div>
      </div>

      <nav class="nav-groups" aria-label="主导航">
        <router-link class="nav-item swiss-rail-link" active-class="is-active" to="/workbench">
          <el-icon><House /></el-icon><span>我的工作台</span>
        </router-link>
        <div class="nav-group-label">审核执行</div>
        <router-link
          class="nav-item swiss-rail-link"
          :class="{ 'is-active': route.name === 'audit-execute' }"
          :aria-current="route.name === 'audit-execute' ? 'page' : undefined"
          to="/audits/new"
        >
          <el-icon><DocumentChecked /></el-icon>
          <span>执行审核</span>
        </router-link>
        <router-link
          class="nav-item swiss-rail-link"
          :class="{ 'is-active': isReportsSection }"
          :aria-current="isReportsSection ? 'page' : undefined"
          to="/reports"
        >
          <el-icon><Document /></el-icon>
          <span>审核报告</span>
        </router-link>
        <router-link
          class="nav-item swiss-rail-link"
          :class="{ 'is-active': isApprovalsSection }"
          :aria-current="isApprovalsSection ? 'page' : undefined"
          to="/approvals"
          data-nav-approvals
        >
          <el-icon><Stamp /></el-icon>
          <span>审批中心</span>
        </router-link>
        <router-link
          class="nav-item swiss-rail-link"
          :class="{ 'is-active': route.name === 'reaudit' }"
          :aria-current="route.name === 'reaudit' ? 'page' : undefined"
          to="/reaudit"
        >
          <el-icon><RefreshRight /></el-icon>
          <span>资料复审</span>
        </router-link>

        <div class="nav-group-label">资产与规范</div>
        <router-link
          class="nav-item swiss-rail-link"
          :class="{ 'is-active': route.name === 'materials' }"
          :aria-current="route.name === 'materials' ? 'page' : undefined"
          to="/materials"
        >
          <el-icon><FolderOpened /></el-icon>
          <span>资料管理</span>
        </router-link>
        <router-link
          class="nav-item swiss-rail-link"
          :class="{ 'is-active': rulesActive }"
          :aria-current="rulesActive ? 'page' : undefined"
          to="/rules"
        >
          <el-icon><Collection /></el-icon>
          <span>审核规则管理</span>
        </router-link>

        <div class="nav-group-label">文档中心</div>
        <router-link class="nav-item swiss-rail-link" active-class="is-active" to="/document-center/projects">
          <el-icon><FolderOpened /></el-icon><span>维保项目</span>
        </router-link>
        <router-link class="nav-item swiss-rail-link" active-class="is-active" to="/document-center/documents">
          <el-icon><DocumentChecked /></el-icon><span>文档审核</span>
        </router-link>

        <div class="nav-group-label">追溯与模型</div>
        <router-link
          class="nav-item swiss-rail-link"
          :class="{ 'is-active': route.name === 'records' }"
          :aria-current="route.name === 'records' ? 'page' : undefined"
          to="/records"
        >
          <el-icon><Tickets /></el-icon>
          <span>记录管理</span>
        </router-link>
        <router-link
          class="nav-item swiss-rail-link"
          :class="{ 'is-active': route.name === 'models' }"
          :aria-current="route.name === 'models' ? 'page' : undefined"
          to="/models"
        >
          <el-icon><Cpu /></el-icon>
          <span>模型管理</span>
        </router-link>

        <div v-if="authStore.isAdmin" class="nav-admin-section">
          <router-link
            class="nav-item swiss-rail-link"
            :class="{ 'is-active': isAdminUsersSection }"
            :aria-current="isAdminUsersSection ? 'page' : undefined"
            to="/admin/users"
            data-nav-admin-users
          >
            <el-icon><UserFilled /></el-icon>
            <span>{{ adminUsersNavLabel }}</span>
          </router-link>
        </div>
      </nav>

      <div class="sidebar-footer">
        <div
          class="isolation-tip"
          :data-workspace-indicator="authStore.isSharedWorkspace ? 'shared' : 'personal'"
        >
          <el-icon>
            <Connection v-if="authStore.isSharedWorkspace" />
            <Lock v-else />
          </el-icon>
          <span>{{ workspaceIndicatorText }}</span>
        </div>
      </div>
    </aside>

    <div class="shell-main">
      <header class="shell-topbar">
        <div class="topbar-left">
          <button
            type="button"
            class="mobile-menu-btn"
            aria-label="打开主导航菜单"
            :aria-expanded="mobileNavVisible"
            @click="mobileNavVisible = true"
          >
            <svg viewBox="0 0 20 20" width="18" height="18" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" aria-hidden="true">
              <path d="M3 5.5h14M3 10h14M3 14.5h14" />
            </svg>
          </button>
          <div class="mobile-brand-mark" aria-hidden="true">审</div>
          <div class="topbar-breadcrumb">
            <template v-if="route.name === 'audit-report'">
              <button type="button" class="breadcrumb-parent" @click="goBackToReports">审核报告</button>
              <span class="breadcrumb-sep" aria-hidden="true">/</span>
              <span class="current-title">报告详情</span>
            </template>
            <template v-else-if="route.name === 'approval-detail'">
              <button
                type="button"
                class="breadcrumb-parent"
                data-breadcrumb-approvals
                @click="goBackToApprovals"
              >
                审批中心
              </button>
              <span class="breadcrumb-sep" aria-hidden="true">/</span>
              <span class="current-title">审批详情</span>
            </template>
            <span v-else class="current-title">{{ currentTitle }}</span>
          </div>
        </div>

        <div class="topbar-user">
          <AITaskDrawer />
          <!-- A same-origin opener gives the new tab the current sessionStorage login. -->
          <router-link
            v-if="route.name !== 'user-manual'"
            class="manual-link"
            :to="{ name: 'user-manual', query: { module: String(route.name) } }"
            target="_blank"
            rel="opener"
            title="在新标签页打开使用手册"
            data-topbar-manual
          >
            <el-icon :size="16" aria-hidden="true"><Reading /></el-icon>
            <span>使用手册</span>
          </router-link>
          <el-dropdown trigger="click" @command="handleCommand">
            <button type="button" class="user-trigger" data-topbar-user-trigger>
              <span class="user-avatar" aria-hidden="true">{{ avatarInitial }}</span>
              <span class="user-name" data-topbar-user-name>{{ authStore.user?.display_name || authStore.user?.username }}</span>
              <span :class="['user-role-pill', userRoleChipClass]" data-topbar-user-role>
                {{ userRoleLabel }}
              </span>
              <el-icon><ArrowDown /></el-icon>
            </button>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item disabled>
                  <div class="dropdown-account-info">
                    <span class="mono-text">账号：{{ authStore.user?.username }}</span>
                    <div class="dropdown-meta-row">
                      <span
                        :class="['user-role-pill', 'is-compact', userRoleChipClass]"
                        data-dropdown-user-role
                      >
                        {{ userRoleLabel }}
                      </span>
                      <span class="dropdown-meta-sep" aria-hidden="true">·</span>
                      <span class="dropdown-auth-source" data-topbar-auth-source>{{ authSourceLabel }}</span>
                    </div>
                  </div>
                </el-dropdown-item>
                <template v-if="authStore.isAdUser">
                  <el-dropdown-item divided disabled>
                    <span class="ad-managed-note" data-ad-managed-note>姓名与密码由域控维护</span>
                  </el-dropdown-item>
                </template>
                <template v-else>
                  <el-dropdown-item divided command="profile" data-topbar-edit-profile>
                    <el-icon><UserFilled /></el-icon> 修改显示名称
                  </el-dropdown-item>
                </template>
                <el-dropdown-item divided command="logout" data-topbar-logout>
                  <el-icon><SwitchButton /></el-icon> 退出登录
                </el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
        </div>
      </header>

      <main id="user-main-content" class="shell-content" tabindex="-1">
        <router-view />
      </main>
    </div>

    <el-drawer
      v-model="mobileNavVisible"
      direction="ltr"
      size="248px"
      :with-header="false"
      :append-to-body="false"
      class="swiss-rail-drawer"
    >
      <div class="mobile-drawer-rail">
        <div class="brand-block mobile-brand-header">
          <div class="brand-row">
            <div class="brand-mark" aria-hidden="true">审</div>
            <div class="brand-meta">
              <div class="brand-title">AI 材料自动审核</div>
              <div class="brand-sub" data-workspace-subtitle>{{ workspaceSubtitle }}</div>
            </div>
          </div>
          <button
            type="button"
            class="drawer-close-btn"
            aria-label="关闭导航菜单"
            @click="mobileNavVisible = false"
          >
            <svg viewBox="0 0 20 20" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" aria-hidden="true">
              <path d="M5 5l10 10M15 5L5 15" />
            </svg>
          </button>
        </div>

        <nav class="nav-groups" aria-label="移动端主导航">
          <router-link class="nav-item swiss-rail-link" active-class="is-active" to="/workbench">
            <el-icon><House /></el-icon><span>我的工作台</span>
          </router-link>
          <div class="nav-group-label">审核执行</div>
          <router-link
            class="nav-item swiss-rail-link"
            :class="{ 'is-active': route.name === 'audit-execute' }"
            :aria-current="route.name === 'audit-execute' ? 'page' : undefined"
            to="/audits/new"
          >
            <el-icon><DocumentChecked /></el-icon>
            <span>执行审核</span>
          </router-link>
          <router-link
            class="nav-item swiss-rail-link"
            :class="{ 'is-active': isReportsSection }"
            :aria-current="isReportsSection ? 'page' : undefined"
            to="/reports"
          >
            <el-icon><Document /></el-icon>
            <span>审核报告</span>
          </router-link>
          <router-link
            class="nav-item swiss-rail-link"
            :class="{ 'is-active': isApprovalsSection }"
            :aria-current="isApprovalsSection ? 'page' : undefined"
            to="/approvals"
            data-nav-approvals
            data-mobile-nav-approvals
          >
            <el-icon><Stamp /></el-icon>
            <span>审批中心</span>
          </router-link>
          <router-link
            class="nav-item swiss-rail-link"
            :class="{ 'is-active': route.name === 'reaudit' }"
            :aria-current="route.name === 'reaudit' ? 'page' : undefined"
            to="/reaudit"
          >
            <el-icon><RefreshRight /></el-icon>
            <span>资料复审</span>
          </router-link>

          <div class="nav-group-label">资产与规范</div>
          <router-link
            class="nav-item swiss-rail-link"
            :class="{ 'is-active': route.name === 'materials' }"
            :aria-current="route.name === 'materials' ? 'page' : undefined"
            to="/materials"
          >
            <el-icon><FolderOpened /></el-icon>
            <span>资料管理</span>
          </router-link>
          <router-link
            class="nav-item swiss-rail-link"
            :class="{ 'is-active': rulesActive }"
            :aria-current="rulesActive ? 'page' : undefined"
            to="/rules"
          >
            <el-icon><Collection /></el-icon>
            <span>审核规则管理</span>
          </router-link>

          <div class="nav-group-label">文档中心</div>
        <router-link class="nav-item swiss-rail-link" active-class="is-active" to="/document-center/projects">
          <el-icon><FolderOpened /></el-icon><span>维保项目</span>
        </router-link>
        <router-link class="nav-item swiss-rail-link" active-class="is-active" to="/document-center/documents">
          <el-icon><DocumentChecked /></el-icon><span>文档审核</span>
        </router-link>

        <div class="nav-group-label">追溯与模型</div>
          <router-link
            class="nav-item swiss-rail-link"
            :class="{ 'is-active': route.name === 'records' }"
            :aria-current="route.name === 'records' ? 'page' : undefined"
            to="/records"
          >
            <el-icon><Tickets /></el-icon>
            <span>记录管理</span>
          </router-link>
          <router-link
            class="nav-item swiss-rail-link"
            :class="{ 'is-active': route.name === 'models' }"
            :aria-current="route.name === 'models' ? 'page' : undefined"
            to="/models"
          >
            <el-icon><Cpu /></el-icon>
            <span>模型管理</span>
          </router-link>

          <div v-if="authStore.isAdmin" class="nav-admin-section">
            <router-link
              class="nav-item swiss-rail-link"
              :class="{ 'is-active': isAdminUsersSection }"
              :aria-current="isAdminUsersSection ? 'page' : undefined"
              to="/admin/users"
              data-mobile-nav-admin-users
            >
              <el-icon><UserFilled /></el-icon>
              <span>{{ adminUsersNavLabel }}</span>
            </router-link>
          </div>
        </nav>

        <div class="sidebar-footer">
          <div
            class="isolation-tip"
            :data-workspace-indicator="authStore.isSharedWorkspace ? 'shared' : 'personal'"
          >
            <el-icon>
              <Connection v-if="authStore.isSharedWorkspace" />
              <Lock v-else />
            </el-icon>
            <span>{{ workspaceIndicatorText }}</span>
          </div>
        </div>
      </div>
    </el-drawer>

    <el-dialog
      v-if="!authStore.isAdUser"
      v-model="profileDialogVisible"
      title="修改显示名称"
      width="420px"
      :close-on-click-modal="false"
      @closed="resetProfileForm"
    >
      <div class="profile-account-note">
        <span>登录账号：</span>
        <span class="mono-text">{{ authStore.user?.username }}</span>
      </div>
      <el-form
        ref="profileFormRef"
        :model="profileForm"
        :rules="profileRules"
        label-position="top"
        @submit.prevent="submitProfile"
      >
        <el-form-item label="显示名称" prop="displayName" class="profile-last-item">
          <el-input
            v-model="profileForm.displayName"
            maxlength="150"
            show-word-limit
            placeholder="请输入显示名称（1-150 字符）"
            autocomplete="nickname"
            @keyup.enter="submitProfile"
          />
        </el-form-item>
      </el-form>
      <template #footer>
        <div class="profile-dialog-footer">
          <el-button @click="profileDialogVisible = false">取消</el-button>
          <el-button type="primary" :loading="profileSubmitting" @click="submitProfile">保存</el-button>
        </div>
      </template>
    </el-dialog>

  </div>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  ArrowDown,
  Collection,
  Connection,
  Cpu,
  Document,
  DocumentChecked,
  FolderOpened,
  House,
  Lock,
  Reading,
  RefreshRight,
  Stamp,
  SwitchButton,
  Tickets,
  UserFilled,
} from '@element-plus/icons-vue'
import { ElMessage, type FormInstance, type FormRules } from 'element-plus'
import { showErrorToast } from '@/api/http'
import AITaskDrawer from '@/components/AITaskDrawer.vue'
import { useAuthStore } from '@/stores/auth'
import { formatUserRoleLabel } from '@/utils/approval'

const route = useRoute()
const rulesActive = computed(() => route.name === 'rules' || route.name === 'contract-templates')
const router = useRouter()
const authStore = useAuthStore()
const profileDialogVisible = ref(false)
const profileSubmitting = ref(false)
const profileFormRef = ref<FormInstance>()
const mobileNavVisible = ref(false)

const profileForm = reactive({
  displayName: '',
})

const profileRules: FormRules = {
  displayName: [
    {
      required: true,
      validator: (_rule, value: string, callback) => {
        const trimmed = (value || '').trim()
        if (!trimmed) {
          callback(new Error('请输入显示名称'))
        } else if (Array.from(trimmed).length > 150) {
          callback(new Error('显示名超出 150 字符'))
        } else {
          callback()
        }
      },
      trigger: 'blur',
    },
  ],
}

const isReportsSection = computed(
  () => route.name === 'audit-reports' || route.name === 'audit-report',
)
const isApprovalsSection = computed(
  () => route.name === 'approvals' || route.name === 'approval-detail',
)
const isAdminUsersSection = computed(
  () => route.name === 'admin-users' || route.path.startsWith('/admin'),
)
const userRoleLabel = computed(() => formatUserRoleLabel(authStore.user?.role))
const userRoleChipClass = computed(() => {
  if (authStore.isAdmin) return 'is-role-admin'
  if (authStore.isManager) return 'is-role-manager'
  return 'is-role-user'
})
const workspaceSubtitle = computed(() =>
  authStore.isSharedWorkspace ? '团队审核工作区' : '个人独立审核空间',
)
const workspaceIndicatorText = computed(() =>
  authStore.isSharedWorkspace ? '团队共享工作区' : '当前空间仅本人可见',
)
const adminUsersNavLabel = computed(() =>
  authStore.isSharedWorkspace ? '成员管理' : '用户管理',
)
const authSourceLabel = computed(() => {
  if (authStore.isAdUser) return '域账号'
  if (authStore.isSharedWorkspace && authStore.isAdmin) {
    return '本地应急管理员'
  }
  return '本地账号'
})
const currentTitle = computed(() => {
  if (route.name === 'admin-users' && authStore.isSharedWorkspace) {
    return '成员管理'
  }
  return (route.meta.title as string) || 'AI材料自动审核工具'
})
const avatarInitial = computed(() => {
  const name = authStore.user?.display_name || authStore.user?.username || 'U'
  return name.slice(0, 1).toUpperCase()
})

watch(
  () => route.fullPath,
  () => {
    mobileNavVisible.value = false
  },
)

function goBackToReports() {
  const backState = typeof window !== 'undefined' ? window.history.state?.back : undefined
  if (
    typeof backState === 'string' &&
    (backState === '/reports' || backState.startsWith('/reports?'))
  ) {
    router.back()
  } else {
    void router.push('/reports')
  }
}

function goBackToApprovals() {
  const backState = typeof window !== 'undefined' ? window.history.state?.back : undefined
  if (
    typeof backState === 'string' &&
    (backState === '/approvals' || backState.startsWith('/approvals?'))
  ) {
    router.back()
  } else {
    void router.push('/approvals')
  }
}

function openProfileDialog() {
  if (authStore.isAdUser) return
  profileForm.displayName = authStore.user?.display_name || authStore.user?.username || ''
  profileDialogVisible.value = true
}

function resetProfileForm() {
  profileFormRef.value?.clearValidate()
}

async function submitProfile() {
  if (authStore.isAdUser) return
  if (!profileFormRef.value) return
  const valid = await profileFormRef.value.validate().catch(() => false)
  if (!valid) return

  profileSubmitting.value = true
  try {
    await authStore.updateProfile(profileForm.displayName.trim())
    profileDialogVisible.value = false
    ElMessage.success('显示名称已更新')
  } catch (err) {
    showErrorToast(err, '修改显示名称失败')
  } finally {
    profileSubmitting.value = false
  }
}

async function handleCommand(cmd: string) {
  if (cmd === 'profile') {
    if (authStore.isAdUser) return
    openProfileDialog()
  } else if (cmd === 'logout') {
    const loginPath = authStore.getLoginPath()
    await authStore.logout()
    ElMessage.success('已安全退出登录')
    await router.replace(loginPath)
  }
}
</script>

<style scoped>
.shell-wrapper {
  display: flex;
  min-height: 100dvh;
  background: var(--bg-canvas);
}

.shell-sidebar {
  width: 224px;
  flex-shrink: 0;
  background: var(--bg-sidebar);
  color: var(--text-primary);
  border-right: 1px solid var(--border-light);
  display: flex;
  flex-direction: column;
  padding: 14px 12px;
  position: sticky;
  top: 0;
  height: 100dvh;
}

.brand-block {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 2px 4px 14px;
  border-bottom: 1px solid var(--border-light);
  margin-bottom: 10px;
}

.brand-mark {
  width: 32px;
  height: 32px;
  border-radius: var(--radius-sm);
  background: var(--brand-primary);
  color: #FFFFFF;
  font-weight: 700;
  font-size: 15px;
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.brand-meta {
  min-width: 0;
}

.brand-title {
  font-size: 14px;
  font-weight: 700;
  color: var(--text-primary);
  line-height: 1.25;
  letter-spacing: -0.01em;
}

.brand-sub {
  font-size: 11.5px;
  color: var(--text-muted);
  margin-top: 2px;
  line-height: 1.25;
}

.nav-groups {
  display: flex;
  flex-direction: column;
  gap: 2px;
  flex: 1;
  overflow-y: auto;
}

.nav-group-label {
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.04em;
  color: var(--text-muted);
  padding: 12px 10px 4px;
}

.nav-group-label:first-child {
  padding-top: 4px;
}

.nav-item {
  display: flex;
  align-items: center;
  gap: 9px;
  padding: 8px 10px 8px 9px;
  border-radius: var(--radius-sm);
  border: 1px solid transparent;
  border-left: 3px solid transparent;
  color: var(--text-secondary);
  text-decoration: none;
  font-size: 13.5px;
  font-weight: 500;
  transition: background-color 0.14s ease, color 0.14s ease, border-color 0.14s ease;
}

.nav-item .el-icon {
  font-size: 15px;
  flex-shrink: 0;
  color: var(--text-muted);
  transition: color 0.14s ease;
}

.nav-item:hover:not(.is-active) {
  background: var(--bg-sidebar-hover);
  color: var(--text-primary);
}

.nav-item:hover:not(.is-active) .el-icon {
  color: var(--text-primary);
}

.nav-item.is-active {
  background: var(--bg-sidebar-active);
  color: var(--text-primary);
  font-weight: 600;
  border-color: var(--border-light);
  border-left: 3px solid var(--brand-primary);
}

.nav-item.is-active .el-icon {
  color: var(--brand-primary);
}

.nav-admin-section {
  margin-top: auto;
  padding: 8px 0;
  border-top: 1px solid var(--border-light);
}

.sidebar-footer {
  padding-top: 12px;
  border-top: 1px solid var(--border-light);
}

.isolation-tip {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--text-muted);
  padding: 7px 9px;
  background: var(--bg-surface);
  border: 1px solid var(--border-light);
  border-radius: var(--radius-sm);
}

.shell-main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
}

.shell-topbar {
  height: 52px;
  background: var(--bg-surface);
  border-bottom: 1px solid var(--border-light);
  padding: 0 24px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  position: sticky;
  top: 0;
  z-index: 20;
}

.topbar-left {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

.mobile-menu-btn {
  display: none;
  align-items: center;
  justify-content: center;
  width: 44px;
  height: 44px;
  margin-left: -8px;
  border: 1px solid transparent;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--text-primary);
  cursor: pointer;
  flex-shrink: 0;
}

.mobile-menu-btn:hover {
  background: var(--bg-subtle);
  border-color: var(--border-light);
}

.mobile-brand-mark {
  display: none;
  width: 26px;
  height: 26px;
  border-radius: var(--radius-sm);
  background: var(--brand-primary);
  color: #FFFFFF;
  font-size: 12px;
  font-weight: 700;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.topbar-breadcrumb {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.breadcrumb-parent {
  padding: 0;
  margin: 0;
  border: 0;
  background: transparent;
  font-family: var(--font-sans);
  font-size: 13.5px;
  font-weight: 500;
  color: var(--text-muted);
  cursor: pointer;
  white-space: nowrap;
}

.breadcrumb-parent:hover {
  color: var(--brand-primary);
}

.breadcrumb-sep {
  color: var(--border-strong);
  font-size: 13px;
}

.current-title {
  font-size: 14.5px;
  font-weight: 600;
  color: var(--text-primary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.topbar-user {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-shrink: 0;
}

.manual-link {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  min-height: 34px;
  padding: 0 11px;
  border: 1px solid var(--brand-primary-border);
  border-radius: var(--radius-sm);
  background: var(--brand-primary-soft);
  color: var(--brand-primary);
  font-size: 13px;
  font-weight: 600;
  text-decoration: none;
  white-space: nowrap;
}

.manual-link:hover {
  border-color: var(--brand-primary);
  color: var(--brand-primary-hover);
}

.user-trigger {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  min-height: 34px;
  background: var(--bg-surface);
  border: 1px solid var(--border-light);
  border-radius: var(--radius-sm);
  padding: 3px 10px 3px 5px;
  cursor: pointer;
  color: var(--text-primary);
  font-size: 13px;
  font-family: var(--font-sans);
  transition: background-color 0.14s ease, border-color 0.14s ease;
}

.user-trigger:hover {
  background: var(--bg-subtle);
  border-color: var(--border-strong);
}

.user-avatar {
  width: 24px;
  height: 24px;
  border-radius: 3px;
  background: var(--brand-navy);
  color: #FFFFFF;
  font-weight: 600;
  font-size: 12px;
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.user-name {
  max-width: 148px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-weight: 500;
}

.user-role-pill {
  display: inline-flex;
  align-items: center;
  padding: 1px 7px;
  border-radius: 3px;
  font-size: 11.5px;
  font-weight: 600;
  line-height: 1.45;
  border: 1px solid var(--border-light);
  background: var(--bg-subtle);
  color: var(--text-secondary);
  white-space: nowrap;
  flex-shrink: 0;
}

.user-role-pill.is-role-manager {
  color: var(--brand-primary);
  background: var(--brand-primary-soft);
  border-color: var(--brand-primary-border);
}

.user-role-pill.is-role-admin {
  color: var(--brand-navy);
  background: #e8ecf2;
  border-color: var(--border-strong);
}

.user-role-pill.is-compact {
  padding: 1px 6px;
  font-size: 11px;
}

.dropdown-account-info {
  display: flex;
  flex-direction: column;
  gap: 3px;
  line-height: 1.35;
}

.dropdown-meta-row {
  display: flex;
  align-items: center;
  gap: 6px;
}

.dropdown-meta-sep {
  color: var(--border-strong);
  font-size: 11.5px;
}

.dropdown-auth-source {
  font-size: 11.5px;
  color: var(--text-muted);
}

.ad-managed-note {
  font-size: 12px;
  color: var(--text-muted);
}

.shell-content {
  flex: 1;
  padding: 20px 24px 32px;
  max-width: 1520px;
  width: 100%;
  margin: 0 auto;
}

.shell-content:focus {
  outline: none;
}

.mobile-drawer-rail {
  display: flex;
  flex-direction: column;
  height: 100%;
  padding: 14px 12px;
  background: var(--bg-sidebar);
  color: var(--text-primary);
}

.mobile-brand-header {
  justify-content: space-between;
}

.brand-row {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

.drawer-close-btn {
  width: 36px;
  height: 36px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border: 1px solid transparent;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--text-secondary);
  cursor: pointer;
  flex-shrink: 0;
}

.drawer-close-btn:hover {
  background: var(--bg-sidebar-hover);
  color: var(--text-primary);
}

.profile-account-note {
  margin-bottom: 14px;
  padding: 8px 10px;
  border-radius: var(--radius-sm);
  background: var(--bg-subtle);
  border: 1px solid var(--border-light);
  font-size: 12.5px;
  color: var(--text-muted);
}

.profile-last-item {
  margin-bottom: 4px;
}

.profile-dialog-footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}

@media (max-width: 767px) {
  .shell-sidebar {
    display: none;
  }

  .shell-topbar {
    padding: 0 12px;
  }

  .mobile-menu-btn {
    display: inline-flex;
  }

  .mobile-brand-mark {
    display: inline-flex;
  }

  .user-trigger {
    min-height: 40px;
  }

  .user-name {
    max-width: 88px;
  }

  .user-role-pill {
    padding: 1px 5px;
    font-size: 11px;
  }

  .shell-content {
    padding: 14px 12px 24px;
  }
}
</style>
