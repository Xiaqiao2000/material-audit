<script setup lang="ts">
import { DEFAULT_LIST_PAGE_SIZE, LIST_PAGE_SIZES } from '@/utils/listPagination'
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox, type FormInstance, type FormRules } from 'element-plus'
import {
  CircleCheck,
  Plus,
  Refresh,
  Remove,
  Search,
  Stamp,
  User,
  UserFilled,
} from '@element-plus/icons-vue'
import {
  createUser,
  listUsers,
  resetUserPassword,
  updateUser,
  type ImportReceipt,
  type UpdateUserPayload,
} from '@/api/adminUsers'
import { getErrorMessage as errMsg } from '@/api/http'
import type { UserItem, UserRole, UserStatus } from '@/api/types'
import UserImportDialog from '@/components/UserImportDialog.vue'
import { useAuthStore } from '@/stores/auth'
import { formatUserRoleLabel } from '@/utils/approval'
import { formatDateTime } from '@/utils/format'

const authStore = useAuthStore()
const receipt = ref<ImportReceipt>()

function onImported(result: ImportReceipt) {
  receipt.value = result
  resetFilters()
}

const loading = ref(false)
const rows = ref<UserItem[]>([])
const total = ref(0)
const query = reactive({
  q: '',
  status: '' as UserStatus | '',
  role: '' as UserRole | '',
  page: 1,
  page_size: DEFAULT_LIST_PAGE_SIZE,
})

const PASSWORD_MIN_LEN = 8
const PASSWORD_MAX_BYTES = 72

const hasActiveFilter = computed(() => Boolean(query.q.trim() || query.status || query.role))
const isPartialPage = computed(() => total.value > rows.value.length)
const pageActiveCount = computed(() => rows.value.filter((r) => r.status === 'active').length)
const pageDisabledCount = computed(() => rows.value.filter((r) => r.status === 'disabled').length)
const pagePendingCount = computed(() => rows.value.filter((r) => r.status === 'pending').length)
const pageManagerCount = computed(() => rows.value.filter((r) => r.role === 'manager').length)
const pageAdminCount = computed(() => rows.value.filter((r) => r.role === 'admin').length)

function validatePasswordBytes(
  _rule: unknown,
  value: string,
  cb: (err?: Error) => void,
): void {
  if (!value) {
    cb()
    return
  }
  if (value.length < PASSWORD_MIN_LEN) {
    cb(new Error(`密码长度不能少于 ${PASSWORD_MIN_LEN} 位字符`))
    return
  }
  const byteLen = new TextEncoder().encode(value).length
  if (byteLen < PASSWORD_MIN_LEN || byteLen > PASSWORD_MAX_BYTES) {
    cb(new Error(`密码长度需为 ${PASSWORD_MIN_LEN} 至 ${PASSWORD_MAX_BYTES} 字节`))
    return
  }
  cb()
}

let usersRequest = 0

async function load(): Promise<void> {
  const request = ++usersRequest
  if (
    !authStore.initialized ||
    authStore.hasPendingSessionVerification ||
    !authStore.isAuthenticated ||
    !authStore.isAdmin
  ) {
    return
  }
  loading.value = true
  try {
    const data = await listUsers({
      q: query.q.trim() || undefined,
      status: query.status || undefined,
      role: query.role || undefined,
      page: query.page,
      page_size: query.page_size,
    })
    if (request !== usersRequest) return
    const maxPage = Math.max(1, Math.ceil(data.total / query.page_size))
    if (query.page > maxPage) {
      query.page = maxPage
      return load()
    }
    rows.value = data.items
    total.value = data.total
  } catch (e) {
    if (request !== usersRequest) return
    ElMessage.error(
      errMsg(e, authStore.isSharedWorkspace ? '加载成员列表失败' : '加载用户列表失败'),
    )
  } finally {
    if (request === usersRequest) loading.value = false
  }
}

function search(): void {
  query.page = 1
  void load()
}

function resetFilters(): void {
  query.q = ''
  query.status = ''
  query.role = ''
  query.page = 1
  void load()
}

function onPageChange(p: number): void {
  query.page = p
  void load()
}

function onSizeChange(s: number): void {
  query.page_size = s
  query.page = 1
  void load()
}

function isSelf(row: UserItem): boolean {
  const me = authStore.user?.id
  return me !== undefined && String(me) === String(row.id)
}

function isProtectedLocalAccount(row: UserItem): boolean {
  return row.auth_source === 'local' && (row.role === 'admin' || row.username.toLowerCase() === 'admin')
}

function isRoleChangeLocked(row: UserItem | null): boolean {
  if (!row) return true
  return isSelf(row) || row.username.trim().toLowerCase() === 'admin'
}

// ---- create ----
const createVisible = ref(false)
const createSaving = ref(false)
const createFormRef = ref<FormInstance>()
const createForm = reactive({
  username: '',
  display_name: '',
  password: '',
  role: 'user' as UserRole,
})
const createRules: FormRules = {
  username: [
    { required: true, whitespace: true, message: '请输入用户名', trigger: 'blur' },
    { max: 100, message: '用户名不能超过 100 个字符', trigger: 'blur' },
  ],
  display_name: [
    { required: true, whitespace: true, message: '请输入显示名称', trigger: 'blur' },
    { max: 150, message: '显示名称不能超过 150 个字符', trigger: 'blur' },
  ],
  password: [
    { required: true, message: '请输入初始密码', trigger: 'blur' },
    { min: PASSWORD_MIN_LEN, message: `密码长度不能少于 ${PASSWORD_MIN_LEN} 位字符`, trigger: 'blur' },
    { validator: validatePasswordBytes, trigger: 'blur' },
  ],
  role: [{ required: true, message: '请选择角色', trigger: 'change' }],
}

function clearCreateSecrets(): void {
  createForm.password = ''
}

function openCreate(): void {
  if (authStore.isSharedWorkspace) {
    ElMessage.warning('共享工作区不支持手工新建成员')
    return
  }
  createForm.username = ''
  createForm.display_name = ''
  createForm.password = ''
  createForm.role = 'user'
  createVisible.value = true
}

async function submitCreate(): Promise<void> {
  if (authStore.isSharedWorkspace) return
  const form = createFormRef.value
  if (!form) return
  if (!(await form.validate().catch(() => false))) return
  const payload = {
    username: createForm.username.trim(),
    display_name: createForm.display_name.trim(),
    password: createForm.password,
    role: createForm.role,
  }
  createSaving.value = true
  try {
    await createUser(payload)
    ElMessage.success('用户已创建')
    createVisible.value = false
    query.page = 1
    await load()
  } catch (e) {
    ElMessage.error(errMsg(e, '创建用户失败'))
  } finally {
    clearCreateSecrets()
    createSaving.value = false
  }
}

// ---- edit ----
const editVisible = ref(false)
const editSaving = ref(false)
const editFormRef = ref<FormInstance>()
const editingRow = ref<UserItem | null>(null)
const editForm = reactive({
  display_name: '',
  status: 'active' as UserStatus,
  role: 'user' as UserRole,
})
const editRules: FormRules = {
  display_name: [
    { required: true, whitespace: true, message: '请输入显示名称', trigger: 'blur' },
    { max: 150, message: '显示名称不能超过 150 个字符', trigger: 'blur' },
  ],
}

function openEdit(row: UserItem): void {
  if (authStore.isSharedWorkspace) {
    ElMessage.warning(
      isProtectedLocalAccount(row)
        ? '本地应急账号受保护，不可编辑'
        : '域成员信息由域控维护，不可在此编辑',
    )
    return
  }
  editingRow.value = row
  editForm.display_name = row.display_name
  editForm.status = row.status
  editForm.role = row.role
  editVisible.value = true
}

async function submitEdit(): Promise<void> {
  const form = editFormRef.value
  const row = editingRow.value
  if (!form || !row) return
  if (authStore.isSharedWorkspace) {
    ElMessage.warning(
      isProtectedLocalAccount(row)
        ? '本地应急账号受保护，不可编辑'
        : '域成员信息由域控维护，不可在此编辑',
    )
    return
  }
  if (!(await form.validate().catch(() => false))) return
  if (isSelf(row) && editForm.status === 'disabled') {
    ElMessage.warning('不能停用自己的账号')
    return
  }
  editSaving.value = true
  try {
    const nextDisplayName = editForm.display_name.trim()
    const payload: UpdateUserPayload = {
      display_name: nextDisplayName,
      status: editForm.status === 'pending' ? undefined : editForm.status,
    }
    if (!isRoleChangeLocked(row) && editForm.role !== row.role) {
      payload.role = editForm.role
    }
    const updated = await updateUser(row.id, payload)
    if (isSelf(row) && authStore.user) {
      authStore.user = {
        ...authStore.user,
        display_name: updated?.display_name || nextDisplayName,
      }
    }
    ElMessage.success('用户信息已更新')
    editVisible.value = false
    await load()
  } catch (e) {
    ElMessage.error(errMsg(e, '更新用户失败'))
  } finally {
    editSaving.value = false
  }
}

// ---- shared mode role authorization ----
const roleVisible = ref(false)
const roleSaving = ref(false)
const roleRow = ref<UserItem | null>(null)
const roleForm = reactive({
  role: 'user' as UserRole,
})

function openRoleDialog(row: UserItem): void {
  if (isProtectedLocalAccount(row)) {
    ElMessage.warning('本地应急账号受保护，不可变更角色')
    return
  }
  if (isSelf(row)) {
    ElMessage.warning('不能更改本人的角色')
    return
  }
  roleRow.value = row
  roleForm.role = row.role
  roleVisible.value = true
}

async function submitRoleGrant(): Promise<void> {
  const row = roleRow.value
  if (!row) return
  if (isProtectedLocalAccount(row)) {
    ElMessage.warning('本地应急账号受保护，不可变更角色')
    return
  }
  if (isSelf(row)) {
    ElMessage.warning('不能更改本人的角色')
    return
  }
  roleSaving.value = true
  try {
    await updateUser(row.id, { role: roleForm.role })
    ElMessage.success(
      `已将「${row.display_name || row.username}」角色授权为「${formatUserRoleLabel(roleForm.role)}」`,
    )
    roleVisible.value = false
    await load()
  } catch (e) {
    ElMessage.error(errMsg(e, '角色授权失败'))
  } finally {
    roleSaving.value = false
  }
}

// ---- toggle status ----
async function toggleStatus(row: UserItem): Promise<void> {
  if (authStore.isSharedWorkspace && isProtectedLocalAccount(row)) {
    ElMessage.warning('本地应急账号受保护，不可停用或修改状态')
    return
  }
  const disabling = row.status !== 'disabled'
  if (disabling && isSelf(row)) {
    ElMessage.warning('不能停用自己的账号')
    return
  }
  const subject = authStore.isSharedWorkspace ? '成员' : '用户'
  try {
    await ElMessageBox.confirm(
      disabling
        ? `确认停用${subject}「${row.username}」？停用后该${subject}的所有已登录会话将被立即撤销。`
        : `确认启用${subject}「${row.username}」？`,
      disabling ? `停用${subject}` : `启用${subject}`,
      { type: disabling ? 'warning' : 'info', confirmButtonText: '确认', cancelButtonText: '取消' },
    )
  } catch {
    return
  }
  try {
    await updateUser(row.id, { status: disabling ? 'disabled' : 'active' })
    ElMessage.success(disabling ? `${subject}已停用` : '已解除停用，待激活账号仍需完成验证')
    await load()
  } catch (e) {
    ElMessage.error(errMsg(e, '操作失败'))
  }
}

// ---- reset password ----
const resetVisible = ref(false)
const resetSaving = ref(false)
const resetFormRef = ref<FormInstance>()
const resetRow = ref<UserItem | null>(null)
const resetForm = reactive({ new_password: '', confirm: '' })
const resetRules: FormRules = {
  new_password: [
    { required: true, message: '请输入新密码', trigger: 'blur' },
    { min: PASSWORD_MIN_LEN, message: `新密码长度不能少于 ${PASSWORD_MIN_LEN} 位`, trigger: 'blur' },
    { validator: validatePasswordBytes, trigger: 'blur' },
  ],
  confirm: [
    { required: true, message: '请再次输入新密码', trigger: 'blur' },
    {
      validator: (_rule: unknown, value: string, cb: (err?: Error) => void) => {
        cb(value === resetForm.new_password ? undefined : new Error('两次输入的新密码不一致'))
      },
      trigger: 'blur',
    },
  ],
}

function clearResetSecrets(): void {
  resetForm.new_password = ''
  resetForm.confirm = ''
}

function openReset(row: UserItem): void {
  if (authStore.isSharedWorkspace) {
    ElMessage.warning(
      isProtectedLocalAccount(row)
        ? '本地应急账号受保护，不可重置密码'
        : '域成员密码由域控维护，不可在此重置',
    )
    return
  }
  resetRow.value = row
  clearResetSecrets()
  resetVisible.value = true
}

async function submitReset(): Promise<void> {
  const form = resetFormRef.value
  const row = resetRow.value
  if (!form || !row) return
  if (authStore.isSharedWorkspace) {
    ElMessage.warning(
      isProtectedLocalAccount(row)
        ? '本地应急账号受保护，不可重置密码'
        : '域成员密码由域控维护，不可在此重置',
    )
    return
  }
  if (!(await form.validate().catch(() => false))) return
  const nextPassword = resetForm.new_password
  resetSaving.value = true
  try {
    await resetUserPassword(row.id, nextPassword)
    ElMessage.success('密码已重置，该用户的现有会话已失效')
    resetVisible.value = false
    await load()
  } catch (e) {
    ElMessage.error(errMsg(e, '重置密码失败'))
  } finally {
    clearResetSecrets()
    resetSaving.value = false
  }
}

onMounted(() => {
  if (
    !authStore.initialized ||
    authStore.hasPendingSessionVerification ||
    !authStore.isAuthenticated ||
    !authStore.isAdmin
  ) {
    return
  }
  void load()
})

onBeforeUnmount(() => {
  clearCreateSecrets()
  clearResetSecrets()
})
</script>

<template>
  <div class="page-container admin-users-page" data-admin-users-page>
    <div class="page-header admin-header">
      <div class="page-header-left">
        <h1>{{ authStore.isSharedWorkspace ? '成员管理' : '用户管理' }}</h1>
      </div>
      <div class="page-header-actions">
        <UserImportDialog :shared="authStore.isSharedWorkspace" @saved="onImported" />
        <el-button :icon="Refresh" :loading="loading" data-user-refresh-btn @click="load">
          刷新
        </el-button>
        <el-button
          v-if="!authStore.isSharedWorkspace"
          type="primary"
          :icon="Plus"
          data-open-create-user
          @click="openCreate"
        >
          新建用户
        </el-button>
      </div>
    </div>

    <el-alert v-if="receipt" type="success" show-icon @close="receipt = undefined">
      <template #title>
        导入完成，新增 {{ receipt.created }} 人，更新 {{ receipt.updated }} 人，无变更 {{ receipt.unchanged }} 人。
        <router-link :to="{ name: 'records', query: { batch_id: receipt.batch_id } }">查看本批变更记录</router-link>
      </template>
    </el-alert>
    <div class="surface-card admin-table-card">
      <div class="admin-toolbar">
        <div class="toolbar-filters">
          <el-input
            v-model="query.q"
            :placeholder="authStore.isSharedWorkspace ? '域账号 / 姓名 / 部门' : '用户名 / 姓名 / 部门'"
            clearable
            class="search-input"
            :prefix-icon="Search"
            data-user-search
            @keyup.enter="search"
            @clear="search"
          />
          <el-select
            v-model="query.status"
            placeholder="全部状态"
            clearable
            class="status-select"
            data-user-status-filter
            @change="search"
          >
            <el-option label="启用" value="active" />
            <el-option :label="authStore.isSharedWorkspace ? '待域认证' : '待设密码'" value="pending" />
            <el-option label="停用" value="disabled" />
          </el-select>
          <el-select
            v-model="query.role"
            placeholder="全部角色"
            clearable
            class="role-select"
            data-user-role-filter
            @change="search"
          >
            <el-option label="普通成员" value="user" />
            <el-option label="项目经理" value="manager" />
            <el-option label="系统管理员" value="admin" />
          </el-select>
          <el-button type="primary" :icon="Search" data-user-search-btn @click="search">
            查询
          </el-button>
          <el-button v-if="hasActiveFilter" data-user-reset-filter @click="resetFilters">
            清空筛选
          </el-button>
        </div>

        <div class="toolbar-summary tabular-nums" role="status" aria-live="polite">
          <span>{{ hasActiveFilter ? '匹配' : '共' }}</span>
          <strong class="mono-text tabular-nums">{{ total }}</strong>
          <span>{{ authStore.isSharedWorkspace ? '名成员' : '个账号' }}</span>
          <template v-if="rows.length > 0">
            <span class="summary-sep">·</span>
            <span>{{ isPartialPage ? '本页启用' : '启用' }} {{ pageActiveCount }}</span>
            <template v-if="pagePendingCount">
              <span class="summary-sep">·</span>
              <span>待激活 {{ pagePendingCount }}</span>
            </template>
            <span class="summary-sep">·</span>
            <span>停用 {{ pageDisabledCount }}</span>
            <span class="summary-sep">·</span>
            <span>项目经理 {{ pageManagerCount }}</span>
            <span class="summary-sep">·</span>
            <span>系统管理员 {{ pageAdminCount }}</span>
          </template>
        </div>
      </div>

      <div
        v-if="authStore.isSharedWorkspace"
        class="shared-members-hint"
        data-shared-members-hint
      >
        未预授权的域成员首次登录为普通成员。批量预授权在本人首次域认证后生效，姓名和密码由企业目录维护。
      </div>

      <el-table
        v-loading="loading"
        :data="rows"
        row-key="id"
        class="swiss-user-table"
        data-user-table
      >
        <el-table-column label="用户名" min-width="170">
          <template #default="{ row }">
            <div class="username-line">
              <el-tooltip
                :content="`账号 ID：${row.id}`"
                placement="top"
                :show-after="300"
              >
                <span class="username-text mono-text">{{ row.username }}</span>
              </el-tooltip>
              <span v-if="isSelf(row)" class="self-note">（当前账号）</span>
            </div>
          </template>
        </el-table-column>

        <el-table-column prop="display_name" label="显示名称" min-width="150">
          <template #default="{ row }">
            <span class="display-name-text">{{ row.display_name || '—' }}</span>
          </template>
        </el-table-column>

        <el-table-column label="部门" min-width="108" prop="department" show-overflow-tooltip>
          <template #default="{ row }">{{ row.department || '—' }}</template>
        </el-table-column>

        <el-table-column label="角色" width="136">
          <template #default="{ row }">
            <span
              :class="[
                'swiss-chip',
                'role-chip',
                row.role === 'admin'
                  ? 'is-admin-role'
                  : row.role === 'manager'
                    ? 'is-brand'
                    : 'is-neutral',
              ]"
              :data-user-role="row.role"
            >
              <el-icon>
                <UserFilled v-if="row.role === 'admin'" />
                <Stamp v-else-if="row.role === 'manager'" />
                <User v-else />
              </el-icon>
              <span>{{ formatUserRoleLabel(row.role) }}</span>
            </span>
          </template>
        </el-table-column>

        <el-table-column v-if="authStore.isSharedWorkspace" label="账号来源" width="116">
          <template #default="{ row }">
            <span
              :class="['source-chip', row.auth_source === 'local' ? 'is-local' : 'is-ad']"
              :data-user-source="row.auth_source"
            >
              {{ row.auth_source === 'local' ? '本地账号' : '域账号' }}
            </span>
          </template>
        </el-table-column>

        <el-table-column label="状态" width="116">
          <template #default="{ row }">
            <span
              v-if="row.status === 'active'"
              class="swiss-chip status-chip is-pass"
            >
              <el-icon><CircleCheck /></el-icon>
              <span>启用</span>
            </span>
            <span v-else-if="row.status === 'pending'" class="swiss-chip status-chip is-missing">
              {{ row.auth_source === 'ad' ? '待域认证' : '待设密码' }}
            </span>
            <span v-else class="swiss-chip status-chip is-incomplete">
              <el-icon><Remove /></el-icon>
              <span>停用</span>
            </span>
          </template>
        </el-table-column>

        <el-table-column label="创建时间" min-width="168">
          <template #default="{ row }">
            <span class="mono-text tabular-nums timestamp-cell">
              {{ formatDateTime(row.created_at) }}
            </span>
          </template>
        </el-table-column>

        <el-table-column
          label="操作"
          :width="authStore.isSharedWorkspace ? 196 : 228"
          fixed="right"
        >
          <template #default="{ row }">
            <div class="row-actions">
              <template v-if="authStore.isSharedWorkspace">
                <span
                  v-if="isProtectedLocalAccount(row)"
                  class="protected-note"
                  data-emergency-protected="true"
                >
                  本地应急账号受保护
                </span>
                <template v-else>
                  <el-button
                    link
                    type="primary"
                    :disabled="isSelf(row)"
                    :data-grant-user-role="row.username || row.id"
                    @click="openRoleDialog(row)"
                  >
                    角色授权
                  </el-button>
                  <el-button
                    link
                    :type="row.status !== 'disabled' ? 'warning' : 'success'"
                    :disabled="row.status === 'active' && isSelf(row)"
                    :data-toggle-user-status="row.username || row.id"
                    @click="toggleStatus(row)"
                  >
                    {{ row.status !== 'disabled' ? '停用' : '启用' }}
                  </el-button>
                </template>
              </template>
              <template v-else>
                <el-button
                  link
                  type="primary"
                  :data-edit-user="row.username || row.id"
                  @click="openEdit(row)"
                >
                  编辑信息
                </el-button>
                <el-button
                  link
                  :type="row.status !== 'disabled' ? 'warning' : 'success'"
                  :disabled="row.status === 'active' && isSelf(row)"
                  :data-toggle-user-status="row.username || row.id"
                  @click="toggleStatus(row)"
                >
                  {{ row.status !== 'disabled' ? '停用' : '启用' }}
                </el-button>
                <el-button
                  link
                  type="danger"
                  :data-reset-user-password="row.username || row.id"
                  @click="openReset(row)"
                >
                  重置密码
                </el-button>
              </template>
            </div>
          </template>
        </el-table-column>

        <template #empty>
          <div class="empty-placeholder">
            <template v-if="authStore.isSharedWorkspace">
              {{ hasActiveFilter ? '未找到匹配筛选条件的成员' : '暂无成员数据' }}
            </template>
            <template v-else>
              {{ hasActiveFilter ? '未找到匹配筛选条件的用户账号' : '暂无用户账号数据' }}
            </template>
          </div>
        </template>
      </el-table>

      <div class="pagination-bar tabular-nums">
        <el-pagination
          background
          layout="total, sizes, prev, pager, next"
          :total="total"
          :current-page="query.page"
          :page-size="query.page_size"
          :page-sizes="LIST_PAGE_SIZES"
          @current-change="onPageChange"
          @size-change="onSizeChange"
        />
      </div>
    </div>

    <el-dialog
      v-if="!authStore.isSharedWorkspace"
      v-model="createVisible"
      title="新建用户"
      width="480px"
      :close-on-click-modal="false"
      destroy-on-close
      @close="clearCreateSecrets"
      @closed="clearCreateSecrets"
    >
      <el-form
        ref="createFormRef"
        :model="createForm"
        :rules="createRules"
        label-position="top"
        data-create-user-form
      >
        <el-form-item label="用户名" prop="username">
          <el-input
            v-model="createForm.username"
            autocomplete="off"
            placeholder="用于登录的唯一标识（最多 100 字符）"
            data-create-username
          />
        </el-form-item>
        <el-form-item label="显示名称" prop="display_name">
          <el-input
            v-model="createForm.display_name"
            placeholder="工作台展示姓名或角色名称"
            data-create-display-name
          />
        </el-form-item>
        <el-form-item label="初始密码" prop="password">
          <el-input
            v-model="createForm.password"
            type="password"
            autocomplete="new-password"
            placeholder="至少 8 位字符（8–72 字节）"
            data-create-password
          />
        </el-form-item>
        <el-form-item label="账号角色" prop="role">
          <el-radio-group v-model="createForm.role" class="role-radio-group" data-create-role>
            <el-radio value="user">普通成员</el-radio>
            <el-radio value="manager">项目经理</el-radio>
            <el-radio value="admin">系统管理员</el-radio>
          </el-radio-group>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="createVisible = false">取消</el-button>
        <el-button
          type="primary"
          :loading="createSaving"
          data-create-user-submit
          @click="submitCreate"
        >
          确认创建
        </el-button>
      </template>
    </el-dialog>

    <el-dialog
      v-if="!authStore.isSharedWorkspace"
      v-model="editVisible"
      title="编辑用户信息"
      width="480px"
      :close-on-click-modal="false"
      destroy-on-close
    >
      <el-form
        ref="editFormRef"
        :model="editForm"
        :rules="editRules"
        label-position="top"
        data-edit-user-form
      >
        <el-form-item label="用户名">
          <el-input :model-value="editingRow?.username" disabled />
        </el-form-item>
        <el-form-item label="显示名称" prop="display_name">
          <el-input
            v-model="editForm.display_name"
            placeholder="请输入显示名称"
            data-edit-display-name
          />
        </el-form-item>
        <el-form-item label="账号角色">
          <el-radio-group
            v-model="editForm.role"
            :disabled="isRoleChangeLocked(editingRow)"
            class="role-radio-group"
            data-edit-role
          >
            <el-radio value="user">普通成员</el-radio>
            <el-radio value="manager">项目经理</el-radio>
            <el-radio value="admin">系统管理员</el-radio>
          </el-radio-group>
          <div
            v-if="isRoleChangeLocked(editingRow)"
            class="field-helper-note"
            data-edit-role-locked-note
          >
            本人或保留管理员账号不可变更角色
          </div>
        </el-form-item>
        <el-form-item v-if="editingRow?.status !== 'pending'" label="账号状态">
          <el-radio-group v-model="editForm.status" data-edit-status>
            <el-radio value="active">启用</el-radio>
            <el-radio value="disabled" :disabled="editingRow !== null && isSelf(editingRow)">
              停用
            </el-radio>
          </el-radio-group>
        </el-form-item>
        <el-alert
          v-if="editingRow && editForm.status === 'disabled' && editingRow.status === 'active'"
          type="warning"
          :closable="false"
          show-icon
          title="停用账号将立即撤销其已登录会话。"
        />
      </el-form>
      <template #footer>
        <el-button @click="editVisible = false">取消</el-button>
        <el-button
          type="primary"
          :loading="editSaving"
          data-edit-user-submit
          @click="submitEdit"
        >
          保存修改
        </el-button>
      </template>
    </el-dialog>

    <el-dialog
      v-if="!authStore.isSharedWorkspace"
      v-model="resetVisible"
      title="重置登录密码"
      width="440px"
      :close-on-click-modal="false"
      destroy-on-close
      @close="clearResetSecrets"
      @closed="clearResetSecrets"
    >
      <el-alert
        type="warning"
        :closable="false"
        show-icon
        style="margin-bottom: 16px"
        :title="`重置「${resetRow?.username ?? ''}」密码后，其现有登录会话将立即失效。`"
      />
      <el-form
        ref="resetFormRef"
        :model="resetForm"
        :rules="resetRules"
        label-position="top"
        data-reset-password-form
      >
        <el-form-item label="新密码" prop="new_password">
          <el-input
            v-model="resetForm.new_password"
            type="password"
            autocomplete="new-password"
            placeholder="至少 8 位字符（8–72 字节）"
            data-reset-new-password
          />
        </el-form-item>
        <el-form-item label="确认新密码" prop="confirm">
          <el-input
            v-model="resetForm.confirm"
            type="password"
            autocomplete="new-password"
            placeholder="请再次输入新密码"
            data-reset-confirm-password
          />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="resetVisible = false">取消</el-button>
        <el-button
          type="primary"
          :loading="resetSaving"
          data-reset-password-submit
          @click="submitReset"
        >
          确认重置
        </el-button>
      </template>
    </el-dialog>

    <el-dialog
      v-if="authStore.isSharedWorkspace"
      v-model="roleVisible"
      title="成员角色授权"
      width="500px"
      :close-on-click-modal="false"
      destroy-on-close
      data-role-dialog
    >
      <div v-if="roleRow" class="role-target-summary">
        <div class="role-target-main">
          <span class="role-target-name">{{ roleRow.display_name || roleRow.username }}</span>
          <span class="mono-text role-target-username">({{ roleRow.username }})</span>
        </div>
        <div class="role-target-current">
          <span>当前角色：</span>
          <strong>{{ formatUserRoleLabel(roleRow.role) }}</strong>
        </div>
      </div>

      <el-form label-position="top" @submit.prevent="submitRoleGrant">
        <el-form-item label="授予角色" class="role-grant-form-item">
          <el-radio-group
            v-model="roleForm.role"
            class="role-grant-options"
            data-role-select-group
          >
            <el-radio value="user" class="role-grant-option">
              <div class="role-option-content">
                <span class="role-option-title">普通成员</span>
                <span class="role-option-desc">可执行资料管理、AI 审核、文档审核并向正式项目提交送审</span>
              </div>
            </el-radio>
            <el-radio value="manager" class="role-grant-option">
              <div class="role-option-content">
                <span class="role-option-title">项目经理</span>
                <span class="role-option-desc">可被指派负责正式项目审批及独立例外复核</span>
              </div>
            </el-radio>
            <el-radio value="admin" class="role-grant-option">
              <div class="role-option-content">
                <span class="role-option-title">系统管理员</span>
                <span class="role-option-desc">负责成员授权与项目指派，不替代经理业务签批</span>
              </div>
            </el-radio>
          </el-radio-group>
        </el-form-item>
      </el-form>

      <template #footer>
        <el-button @click="roleVisible = false">取消</el-button>
        <el-button
          type="primary"
          :loading="roleSaving"
          data-role-dialog-submit
          @click="submitRoleGrant"
        >
          确认授权
        </el-button>
      </template>
    </el-dialog>
  </div>
</template>

<style scoped>
.admin-header {
  align-items: center;
  padding-bottom: 2px;
}

.admin-table-card {
  padding: 0;
  overflow: hidden;
}

.admin-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  padding: 12px 18px;
  background: var(--bg-subtle, #f0f2f5);
  border-bottom: 1px solid var(--border-light, #d8dce3);
}

.toolbar-filters {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}

.search-input {
  width: 240px;
}

.status-select,
.role-select {
  width: 136px;
}

.toolbar-summary {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  flex-wrap: wrap;
  font-size: 12.5px;
  color: var(--text-muted, #646973);
}

.toolbar-summary strong {
  color: var(--text-primary, #18181b);
  font-weight: 600;
}

.summary-sep {
  color: var(--border-strong, #b8bfc9);
}

.shared-members-hint {
  padding: 9px 18px;
  font-size: 12.5px;
  line-height: 1.5;
  color: var(--text-muted, #646973);
  background: var(--bg-surface, #ffffff);
  border-bottom: 1px solid var(--border-light, #d8dce3);
}

.source-chip {
  display: inline-flex;
  align-items: center;
  padding: 2px 8px;
  border-radius: 4px;
  font-size: 12px;
  font-weight: 500;
  line-height: 1.45;
  border: 1px solid var(--border-light, #d8dce3);
  white-space: nowrap;
}

.source-chip.is-ad {
  color: var(--text-secondary, #3f3f46);
  background: var(--bg-subtle, #f0f2f5);
  border-color: var(--border-light, #d8dce3);
}

.source-chip.is-local {
  color: var(--status-missing, #9a4b00);
  background: var(--status-missing-bg, #fdf4e8);
  border-color: var(--status-missing-bd, #ebd2ae);
}

.protected-note {
  font-size: 12.5px;
  color: var(--text-muted, #646973);
  white-space: nowrap;
}

.swiss-user-table {
  width: 100%;
}

.username-line {
  display: inline-flex;
  align-items: baseline;
  gap: 4px;
  flex-wrap: wrap;
}

.username-text {
  font-size: 13.5px;
  font-weight: 600;
  color: var(--text-primary, #18181b);
  cursor: default;
}

.self-note {
  font-size: 12px;
  color: var(--text-muted, #646973);
}

.display-name-text {
  color: var(--text-primary, #18181b);
}

.role-chip.is-admin-role {
  color: var(--brand-navy, #1e293b);
  background: #e8ecf2;
  border-color: var(--border-strong, #b8bfc9);
}

.role-radio-group {
  display: flex;
  flex-wrap: wrap;
  gap: 6px 18px;
}

.field-helper-note {
  width: 100%;
  margin-top: 4px;
  font-size: 12px;
  line-height: 1.45;
  color: var(--text-muted, #646973);
}

.role-target-summary {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  margin-bottom: 16px;
  padding: 10px 12px;
  border-radius: var(--radius-sm, 4px);
  background: var(--bg-subtle, #f0f2f5);
  border: 1px solid var(--border-light, #d8dce3);
  font-size: 13px;
}

.role-target-main {
  display: inline-flex;
  align-items: baseline;
  gap: 6px;
  min-width: 0;
}

.role-target-name {
  font-weight: 600;
  color: var(--text-primary, #18181b);
}

.role-target-username {
  color: var(--text-muted, #646973);
}

.role-target-current {
  font-size: 12.5px;
  color: var(--text-secondary, #3f3f46);
}

.role-target-current strong {
  color: var(--text-primary, #18181b);
}

.role-grant-form-item {
  margin-bottom: 4px;
}

.role-grant-options {
  display: flex;
  flex-direction: column;
  align-items: stretch;
  gap: 10px;
  width: 100%;
}

.role-grant-options :deep(.role-grant-option) {
  display: flex;
  align-items: flex-start;
  height: auto;
  margin-right: 0;
  padding: 10px 12px;
  border: 1px solid var(--border-light, #d8dce3);
  border-radius: var(--radius-sm, 4px);
  background: var(--bg-surface, #ffffff);
  white-space: normal;
  transition: border-color 0.14s ease, background-color 0.14s ease;
}

.role-grant-options :deep(.role-grant-option:hover) {
  border-color: var(--border-strong, #b8bfc9);
}

.role-grant-options :deep(.role-grant-option.is-checked) {
  border-color: var(--brand-primary, #284b9a);
  background: var(--brand-primary-soft, #ebf0fa);
}

.role-grant-options :deep(.el-radio__input) {
  margin-top: 3px;
}

.role-grant-options :deep(.el-radio__label) {
  white-space: normal;
  line-height: 1.45;
  padding-left: 10px;
}

.role-option-content {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.role-option-title {
  font-size: 13.5px;
  font-weight: 600;
  color: var(--text-primary, #18181b);
}

.role-option-desc {
  font-size: 12px;
  color: var(--text-muted, #646973);
  line-height: 1.45;
}

.status-chip {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 8px;
  border-radius: 4px;
  font-size: 12px;
  font-weight: 600;
  line-height: 1.45;
  border: 1px solid var(--border-light, #d8dce3);
  white-space: nowrap;
}

.status-chip.is-pass {
  color: var(--status-pass, #16653e);
  background: var(--status-pass-bg, #eaf6ef);
  border-color: var(--status-pass-bd, #b6dfc7);
}

.status-chip.is-incomplete {
  color: var(--status-incomplete, #475569);
  background: var(--status-incomplete-bg, #eef1f4);
  border-color: var(--status-incomplete-bd, #cbd2dc);
}

.timestamp-cell {
  color: var(--text-secondary, #3f3f46);
  font-size: 12.5px;
}

.row-actions {
  display: inline-flex;
  align-items: center;
  gap: 12px;
  flex-wrap: nowrap;
}

.row-actions :deep(.el-button + .el-button) {
  margin-left: 0;
}

.admin-table-card .pagination-bar {
  margin-top: 0;
  padding: 12px 18px;
  border-top: 1px solid var(--border-light, #d8dce3);
  background: var(--bg-surface, #ffffff);
}

@media (max-width: 600px) {
  .search-input,
  .status-select,
  .role-select {
    width: 100%;
  }
}
</style>
