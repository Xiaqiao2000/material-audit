<script setup lang="ts">
import ListPagination from '@/components/ListPagination.vue'
import { DEFAULT_LIST_PAGE_SIZE, useListPage } from '@/utils/listPagination'
import { computed, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  assignApprovalProject,
  listAdminApprovalProjects,
  listApprovalProjects,
  listProjectExceptions,
} from '@/api/approvals'
import {
  centerGet,
  centerWrite,
  downloadAttachment,
  frequencies,
  results,
  type Inspection,
  type Project,
  type Visit,
} from '@/api/documentCenter'
import { ApiError, showErrorToast, type PaginatedData } from '@/api/http'
import type { ApprovalExceptionItem, ApprovalProjectItem } from '@/api/types'
import ProjectAssignmentDialog from '@/components/approvals/ProjectAssignmentDialog.vue'
import { useAuthStore } from '@/stores/auth'
import { formatApprovalStageLabel, isExceptionOverdue } from '@/utils/approval'
import '@/styles/document-center.css'

const router = useRouter()
const authStore = useAuthStore()

function launchBatchAuditForProject(projectId: string) {
  if (!projectId) return
  void router.push({ path: '/audits/new', query: { project_id: projectId } })
}

function launchDocAuditForProject(projectId: string) {
  if (!projectId) return
  void router.push({ path: '/document-center/documents', query: { project_id: projectId } })
}

const isAdmin = computed(() => String(authStore.user?.role || '') === 'admin')
const assigningSelf = ref('')

function canAssignSelf(p: Project) {
  const user = authStore.user
  return user?.role === 'manager' && p.created_by?.id === String(user.id) &&
    !(approvalMap.value.get(p.id) ?? p).manager_id
}

async function assignSelf(p: Project) {
  const user = authStore.user
  if (!user || !canAssignSelf(p) || assigningSelf.value) return
  assigningSelf.value = p.id
  try {
    await ElMessageBox.confirm(
      '「' + p.name + '」将列为正式项目，由你负责合同规则确认和送审签批。后续改派需联系管理员。',
      '确认由我负责', { confirmButtonText: '确认登记', cancelButtonText: '取消' },
    )
    const updated = await assignApprovalProject(p.id, { manager_id: String(user.id) })
    handleAssignmentSaved(updated)
    ElMessage.success('已登记为正式项目，你是该项目的审批经理')
  } catch (error) {
    if (error === 'cancel' || error === 'close') return
    showErrorToast(error, '登记失败，请刷新后重试')
    await fetchApprovalDirectory()
  } finally {
    assigningSelf.value = ''
  }
}

const rows = ref<Project[]>([])
const page = ref(1)
const pageSize = ref(DEFAULT_LIST_PAGE_SIZE)
const total = ref(0)
const query = ref('')
const status = ref('')
const appliedQuery = ref('')
const appliedStatus = ref('')

const approvalDirectory = ref<ApprovalProjectItem[]>([])
const approvalMap = computed(() => {
  const map = new Map<string, ApprovalProjectItem>()
  for (const item of approvalDirectory.value) {
    map.set(item.id, item)
  }
  return map
})

const unfilteredExternalProjects = computed(() =>
  approvalDirectory.value.filter((ap) => ap.own_workspace === false),
)

const externalApprovalProjects = computed(() => {
  const q = appliedQuery.value
  const st = appliedStatus.value
  return unfilteredExternalProjects.value.filter((ap) => {
    if (st) {
      const effectiveStatus = ap.status || 'active'
      if (effectiveStatus !== st) return false
    }
    if (q) {
      const haystack = [
        ap.name,
        ap.manager || '',
        ap.manager_name || '',
        ap.id,
      ]
        .join(' ')
        .toLowerCase()
      if (!haystack.includes(q)) return false
    }
    return true
  })
})

const selected = ref<Project>()
const ledgerOnlyProject = ref<ApprovalProjectItem>()
const visits = ref<Visit[]>([])
const visit = ref<Visit>()

const projectExceptions = ref<ApprovalExceptionItem[]>([])
const loadingExceptions = ref(false)
const exceptionsAccessDenied = ref(false)
const exceptionsError = ref('')
const exceptionsLoadedForId = ref('')

const assignDialogVisible = ref(false)
const assignTargetProject = ref<ApprovalProjectItem | null>(null)
const assignLegacyManagerHint = ref('')

const editing = ref<'' | 'project' | 'visit' | 'item'>('')
const editID = ref('')
const form = ref<Record<string, string>>({})
const files = ref<File[]>([])
const saving = ref(false)
const loading = ref(false)

let listRequest = 0
let approvalListRequest = 0
let detailRequest = 0
let exceptionRequest = 0

const projectFields = {
  name: '项目名称',
  contract_number: '合同编号',
  client_name: '客户单位',
  provider_name: '服务商',
  service_system: '服务系统',
  service_location: '服务地点',
  manager: '项目负责人',
}
const evidenceTypes = '.pdf,.doc,.docx,.xls,.xlsx,.txt,.md,.png,.jpg,.jpeg,.webp'

const activeDrawerApprovalProject = computed<ApprovalProjectItem | null>(() => {
  if (selected.value) return getRowApprovalInfo(selected.value)
  if (ledgerOnlyProject.value) {
    const ap = approvalMap.value.get(ledgerOnlyProject.value.id)
    return ap ? { ...ledgerOnlyProject.value, ...ap } : ledgerOnlyProject.value
  }
  return null
})

const drawerTitle = computed(() => {
  if (selected.value) return selected.value.name
  if (ledgerOnlyProject.value) return `${ledgerOnlyProject.value.name} · 审批与例外台账`
  return ''
})

const sortedProjectExceptions = computed(() => {
  return [...projectExceptions.value].sort((a, b) => {
    const aOpen = a.status === 'open' ? 0 : 1
    const bOpen = b.status === 'open' ? 0 : 1
    if (aOpen !== bOpen) return aOpen - bOpen
    const aOverdue = isExceptionOverdue(a) ? 0 : 1
    const bOverdue = isExceptionOverdue(b) ? 0 : 1
    if (aOverdue !== bOverdue) return aOverdue - bOverdue
    return (b.updated_at || b.created_at || '').localeCompare(a.updated_at || a.created_at || '')
  })
})

const directoryPage = useListPage(() => externalApprovalProjects.value, [appliedQuery, appliedStatus])
const ledgerPage = useListPage(() => sortedProjectExceptions.value, [() => activeDrawerApprovalProject.value?.id])
const visitsPage = useListPage(() => visits.value, [() => selected.value?.id])
const itemsPage = useListPage(() => visit.value?.items ?? [], [() => visit.value?.id])

const openExceptionCount = computed(
  () => projectExceptions.value.filter((ex) => ex.status === 'open').length,
)
const overdueExceptionCount = computed(
  () => projectExceptions.value.filter((ex) => isExceptionOverdue(ex)).length,
)
const closedExceptionCount = computed(
  () => projectExceptions.value.filter((ex) => ex.status !== 'open').length,
)
const hasMetadataOnlyExceptions = computed(
  () =>
    isAdmin.value &&
    projectExceptions.value.length > 0 &&
    projectExceptions.value.every((ex) => !(ex.title || '').trim() && !(ex.note || '').trim()),
)

function formatExceptionTitle(ex: ApprovalExceptionItem): string {
  const title = (ex.title ?? '').trim()
  if (title) return title
  if (ex.id) return `例外编号 #${ex.id.slice(0, 8)}`
  return '例外事项'
}

function getRowApprovalInfo(p: Project): ApprovalProjectItem {
  const ap = approvalMap.value.get(p.id)
  if (ap) {
    return {
      ...ap,
      name: ap.name || p.name,
      manager: ap.manager ?? p.manager,
      status: ap.status ?? p.status,
    }
  }
  return {
    id: p.id,
    name: p.name,
    manager: p.manager,
    formal: !!p.formal,
    manager_id: p.manager_id,
    manager_name: p.manager_name,
    status: p.status,
  }
}

async function fetchApprovalDirectory(): Promise<void> {
  const seq = ++approvalListRequest
  try {
    const items = isAdmin.value
      ? await listAdminApprovalProjects()
      : await listApprovalProjects()
    if (seq === approvalListRequest) {
      approvalDirectory.value = items
    }
  } catch (err) {
    if (seq === approvalListRequest) {
      if (!(err instanceof ApiError && (err.httpStatus === 403 || err.httpStatus === 404))) {
        showErrorToast(err, '加载正式审批项目名录失败')
      }
    }
  }
}

function applyFilter() {
  appliedQuery.value = query.value.trim().toLowerCase()
  appliedStatus.value = status.value
  void load(1)
}

async function load(p = page.value, size = pageSize.value) {
  const seq = ++listRequest
  loading.value = true
  try {
    const [projectsResult] = await Promise.allSettled([
      centerGet<PaginatedData<Project>>('/projects', {
        page: p,
        page_size: size,
        q: appliedQuery.value,
        status: appliedStatus.value,
      }),
      fetchApprovalDirectory(),
    ])
    if (seq === listRequest) {
      if (projectsResult.status === 'fulfilled') {
        rows.value = projectsResult.value.items
        total.value = projectsResult.value.total
        page.value = p
        pageSize.value = size
      } else {
        showErrorToast(projectsResult.reason)
      }
    }
  } finally {
    if (seq === listRequest) loading.value = false
  }
}

function resetExceptionsState(): void {
  exceptionRequest++
  projectExceptions.value = []
  loadingExceptions.value = false
  exceptionsAccessDenied.value = false
  exceptionsError.value = ''
  exceptionsLoadedForId.value = ''
}

async function loadProjectExceptionsForDrawer(projectId: string): Promise<void> {
  const seq = ++exceptionRequest
  loadingExceptions.value = true
  exceptionsAccessDenied.value = false
  exceptionsError.value = ''
  exceptionsLoadedForId.value = projectId
  try {
    const items = await listProjectExceptions(projectId)
    if (seq !== exceptionRequest) return
    projectExceptions.value = items
  } catch (err) {
    if (seq !== exceptionRequest) return
    projectExceptions.value = []
    if (err instanceof ApiError && (err.httpStatus === 403 || err.httpStatus === 404)) {
      exceptionsAccessDenied.value = true
    } else {
      exceptionsError.value = err instanceof Error && err.message ? err.message : '加载例外台账失败'
    }
  } finally {
    if (seq === exceptionRequest) {
      loadingExceptions.value = false
    }
  }
}

async function openProject(p: Project) {
  const seq = ++detailRequest
  ledgerOnlyProject.value = undefined
  selected.value = p
  visit.value = undefined
  visits.value = []

  const ap = getRowApprovalInfo(p)
  if (ap.formal) {
    void loadProjectExceptionsForDrawer(p.id)
  } else {
    resetExceptionsState()
  }

  try {
    const data = await centerGet<{ items: Visit[] }>('/projects/' + p.id + '/records')
    if (seq === detailRequest) visits.value = data.items
  } catch (e) {
    showErrorToast(e)
  }
}

function openExceptionLedgerDrawer(ap: ApprovalProjectItem) {
  detailRequest++
  selected.value = undefined
  visit.value = undefined
  visits.value = []
  ledgerOnlyProject.value = ap
  if (ap.formal) {
    void loadProjectExceptionsForDrawer(ap.id)
  } else {
    resetExceptionsState()
  }
}

function closeProject() {
  detailRequest++
  selected.value = undefined
  ledgerOnlyProject.value = undefined
  resetExceptionsState()
}

watch(
  () => [activeDrawerApprovalProject.value?.id, activeDrawerApprovalProject.value?.formal] as const,
  ([projId, isFormal]) => {
    if (projId && isFormal && exceptionsLoadedForId.value !== projId && !loadingExceptions.value) {
      void loadProjectExceptionsForDrawer(projId)
    }
  },
)

function openAssignForMaintenanceProject(p: Project) {
  assignTargetProject.value = getRowApprovalInfo(p)
  assignLegacyManagerHint.value = p.manager || ''
  assignDialogVisible.value = true
}

function openAssignDialog(ap: ApprovalProjectItem, legacyHint = '') {
  assignTargetProject.value = { ...ap }
  assignLegacyManagerHint.value = legacyHint || ap.manager || ''
  assignDialogVisible.value = true
}

function handleAssignmentSaved(updated: ApprovalProjectItem) {
  const existingIdx = approvalDirectory.value.findIndex((item) => item.id === updated.id)
  if (existingIdx >= 0) {
    const next = [...approvalDirectory.value]
    next[existingIdx] = { ...next[existingIdx], ...updated }
    approvalDirectory.value = next
  } else {
    approvalDirectory.value = [updated, ...approvalDirectory.value]
  }

  if (ledgerOnlyProject.value?.id === updated.id) {
    ledgerOnlyProject.value = { ...ledgerOnlyProject.value, ...updated }
  }

  void fetchApprovalDirectory()

  const activeId = selected.value?.id || ledgerOnlyProject.value?.id
  if (activeId === updated.id && updated.formal) {
    void loadProjectExceptionsForDrawer(updated.id)
  }
}

async function openVisit(id: string) {
  const seq = ++detailRequest
  try {
    const data = await centerGet<Visit>('/records/' + id)
    if (seq === detailRequest) visit.value = data
  } catch (e) {
    showErrorToast(e)
  }
}

function edit(kind: 'project' | 'visit' | 'item', row?: Project | Visit | Inspection) {
  form.value = { status: 'active', service_frequency: '', result: 'pending' }
  if (row)
    for (const [key, value] of Object.entries(row))
      if (typeof value === 'string') form.value[key] = value
  files.value = []
  editID.value = row?.id ?? ''
  editing.value = kind
}

async function save() {
  if (saving.value) return
  saving.value = true
  const id = editID.value
  const kind = editing.value
  try {
    if (kind === 'project') {
      const row = await centerWrite<Project>(
        id ? '/projects/' + id : '/projects',
        id ? 'PUT' : 'POST',
        form.value,
      )
      if (selected.value?.id === id) selected.value = row
      await load(id ? page.value : 1)
    } else if (kind === 'visit' && selected.value) {
      const base = '/projects/' + selected.value.id + '/records'
      const row = await centerWrite<Visit>(
        base + (id ? '/' + id : ''),
        id ? 'PUT' : 'POST',
        form.value,
      )
      await openProject(selected.value)
      await openVisit(row.id)
    } else if (kind === 'item' && visit.value) {
      const base = '/records/' + visit.value.id + '/items'
      const data = new FormData()
      for (const [key, value] of Object.entries(form.value)) data.append(key, value)
      for (const file of files.value) data.append('files', file)
      await centerWrite(base + (id ? '/' + id : ''), id ? 'PUT' : 'POST', id ? form.value : data)
      await openVisit(visit.value.id)
    }
    editing.value = ''
    ElMessage.success('已保存')
  } catch (e) {
    showErrorToast(e)
  } finally {
    saving.value = false
  }
}

async function changeStatus(row: Project) {
  try {
    await centerWrite('/projects/' + row.id + '/status', 'PATCH', {
      status: row.status === 'active' ? 'stopped' : 'active',
    })
    await load()
  } catch (e) {
    showErrorToast(e)
  }
}

async function addFile(item: Inspection, event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file || !visit.value) return
  const id = visit.value.id
  const data = new FormData()
  data.append('file', file)
  try {
    await centerWrite('/items/' + item.id + '/attachments', 'POST', data)
    await openVisit(id)
  } catch (e) {
    showErrorToast(e)
  } finally {
    input.value = ''
  }
}

onMounted(() => load())
</script>

<template>
  <section class="page-container dc-page">
    <header class="page-header">
      <div class="page-header-left">
        <h1>维保项目</h1>
        <p>管理服务合同、现场巡检凭证，以及正式审批项目登记、经理绑定与例外放行台账。</p>
      </div>
      <div class="page-header-actions">
        <el-button type="primary" @click="edit('project')">新建项目</el-button>
      </div>
    </header>

    <div v-loading="loading" class="dc-surface">
      <form class="dc-toolbar" aria-label="筛选维保项目" @submit.prevent="applyFilter">
        <input
          v-model="query"
          type="search"
          aria-label="项目名称或合同编号"
          placeholder="项目名称或合同编号"
        />
        <select v-model="status" aria-label="项目状态">
          <option value="">全部状态</option>
          <option value="active">进行中</option>
          <option value="stopped">已停用</option>
        </select>
        <el-button native-type="submit">查询</el-button>
      </form>

      <div class="dc-table-scroll">
        <table class="dc-table">
          <thead>
            <tr>
              <th>项目名称</th>
              <th>合同编号</th>
              <th>服务期限</th>
              <th>负责人</th>
              <th>正式审批与经理绑定</th>
              <th>状态</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="p in rows" :key="p.id">
              <td>
                <button type="button" class="dc-link" @click="openProject(p)">{{ p.name }}</button>
              </td>
              <td>{{ p.contract_number || '—' }}</td>
              <td class="tabular-nums">
                {{ p.contract_start || '—' }} 至 {{ p.contract_end || '—' }}
              </td>
              <td>{{ p.manager || '—' }}</td>
              <td>
                <div class="dc-approval-cell">
                  <div class="dc-approval-badges">
                    <span
                      v-if="getRowApprovalInfo(p).formal"
                      class="swiss-chip is-pass"
                    >
                      正式项目
                    </span>
                    <span v-else class="swiss-chip is-neutral">未登记正式项目</span>
                  </div>
                  <div class="dc-approval-managers">
                    <span
                      :class="[
                        'dc-manager-line',
                        {
                          'is-unassigned':
                            getRowApprovalInfo(p).formal && !getRowApprovalInfo(p).manager_name,
                        },
                      ]"
                    >
                      审批经理：{{ getRowApprovalInfo(p).manager_name || '待指派' }}
                    </span>
                  </div>
                  <el-button
                    v-if="canAssignSelf(p)" link type="primary" :data-self-assign="p.id"
                    :loading="assigningSelf === p.id" @click="assignSelf(p)"
                  >
                    {{ getRowApprovalInfo(p).formal ? '由我负责' : '登记并由我负责' }}
                  </el-button>
                </div>
              </td>
              <td class="dc-status-cell">{{ p.status === 'active' ? '进行中' : '已停用' }}</td>
              <td class="dc-ops-cell">
                <el-button
                  link
                  type="primary"
                  :data-project-batch-audit="p.id"
                  @click="launchBatchAuditForProject(p.id)"
                >
                  批量审核
                </el-button>
                <el-button
                  link
                  type="primary"
                  :data-project-doc-audit="p.id"
                  @click="launchDocAuditForProject(p.id)"
                >
                  单文档审核
                </el-button>
                <el-button link type="primary" @click="edit('project', p)">编辑</el-button>
                <el-button link @click="changeStatus(p)">{{
                  p.status === 'active' ? '停用' : '启用'
                }}</el-button>
                <el-button
                  v-if="isAdmin"
                  link
                  type="primary"
                  :data-assign-project="p.id"
                  @click="openAssignForMaintenanceProject(p)"
                >
                  审批指派
                </el-button>
                <el-button
                  v-if="getRowApprovalInfo(p).formal"
                  link
                  type="primary"
                  :data-view-exceptions="p.id"
                  @click="openProject(p)"
                >
                  查看例外台账
                </el-button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-if="!rows.length" class="dc-empty">暂无匹配的维保项目</div>
      <div class="dc-pager">
        <ListPagination
          :page="page" :size="pageSize" :total="total"
          @update:page="load($event)" @update:size="load(1, $event)"
        />
      </div>
    </div>

    <div
      v-if="unfilteredExternalProjects.length > 0"
      v-loading="loading"
      class="dc-surface dc-directory-section"
      data-approval-directory-section
    >
      <div class="dc-directory-header">
        <div>
          <h2 class="dc-directory-title">
            {{ isAdmin ? '跨空间正式审批项目名录 / 待登记指派' : '跨空间正式审批项目名录' }}
          </h2>
          <p class="dc-subtle dc-directory-desc">
            {{
              isAdmin
                ? '展示其他个人工作空间创建的项目及全域正式审批项目，系统管理员可登记正式项目并指派项目经理。'
                : '展示全域已登记的正式审批项目及绑定项目经理；参与项目送审或签批的成员与经理可查阅例外放行台账。'
            }}
          </p>
        </div>
        <span class="swiss-chip is-brand tabular-nums">
          共 {{ externalApprovalProjects.length }} 项
        </span>
      </div>

      <div class="dc-table-scroll">
        <table class="dc-table">
          <thead>
            <tr>
              <th>项目名称</th>
              <th>正式审批状态</th>
              <th>审批经理与复核绑定</th>
              <th>历史文本负责人</th>
              <th>项目状态</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="ap in directoryPage.rows" :key="ap.id">
              <td>
                <button
                  v-if="ap.formal"
                  type="button"
                  class="dc-link"
                  @click="openExceptionLedgerDrawer(ap)"
                >
                  {{ ap.name }}
                </button>
                <span v-else class="dc-project-plain-name">{{ ap.name }}</span>
              </td>
              <td>
                <span v-if="ap.formal" class="swiss-chip is-pass">正式项目</span>
                <span v-else class="swiss-chip is-neutral">未登记正式项目</span>
              </td>
              <td>
                <div class="dc-approval-managers">
                  <span
                    :class="[
                      'dc-manager-line',
                      { 'is-unassigned': ap.formal && !ap.manager_name },
                    ]"
                  >
                    审批经理：{{ ap.manager_name || '待指派' }}
                  </span>
                </div>
              </td>
              <td>{{ ap.manager || '—' }}</td>
              <td class="dc-status-cell">{{ ap.status === 'stopped' ? '已停用' : '进行中' }}</td>
              <td class="dc-ops-cell">
                <template v-if="ap.formal">
                  <el-button
                    link
                    type="primary"
                    :data-project-batch-audit="ap.id"
                    @click="launchBatchAuditForProject(ap.id)"
                  >
                    批量审核
                  </el-button>
                  <el-button
                    link
                    type="primary"
                    :data-project-doc-audit="ap.id"
                    @click="launchDocAuditForProject(ap.id)"
                  >
                    单文档审核
                  </el-button>
                </template>
                <el-button
                  v-if="isAdmin"
                  link
                  type="primary"
                  :data-assign-project="ap.id"
                  @click="openAssignDialog(ap)"
                >
                  {{ ap.formal ? '更换经理' : '登记并指派经理' }}
                </el-button>
                <el-button
                  v-if="ap.formal"
                  link
                  type="primary"
                  :data-view-exceptions="ap.id"
                  @click="openExceptionLedgerDrawer(ap)"
                >
                  查看例外台账
                </el-button>
                <span v-if="!isAdmin && !ap.formal" class="dc-subtle">待管理员登记</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <ListPagination v-model:page="directoryPage.page" v-model:size="directoryPage.size" :total="directoryPage.total" />
      <div v-if="!externalApprovalProjects.length" class="dc-empty">
        当前筛选条件下暂无匹配的跨空间审批项目
      </div>
    </div>

    <el-drawer
      :model-value="Boolean(selected || ledgerOnlyProject)"
      :title="drawerTitle"
      size="68%"
      @close="closeProject"
    >
      <div v-if="selected || ledgerOnlyProject" class="dc-stack">
        <div v-if="selected" class="dc-box">
          <div class="dc-heading">
            <h3>合同与服务</h3>
            <div class="dc-actions">
              <el-button
                size="small"
                type="primary"
                @click="launchBatchAuditForProject(selected.id)"
              >
                批量审核
              </el-button>
              <el-button
                size="small"
                type="primary"
                plain
                @click="launchDocAuditForProject(selected.id)"
              >
                单文档审核
              </el-button>
              <router-link
                :to="{ path: '/document-center/documents', query: { project_id: selected.id } }"
              >
                查看项目文档
              </router-link>
            </div>
          </div>
          <p>
            {{ selected.client_name || '客户未填写' }} ·
            {{ selected.provider_name || '服务商未填写' }}
          </p>
          <p>
            服务系统 {{ selected.service_system || '—' }}　地点
            {{ selected.service_location || '—' }}　频次
            {{ frequencies[selected.service_frequency] || '—' }}
          </p>
          <p v-if="selected.description" class="dc-lines">{{ selected.description }}</p>
        </div>

        <div
          v-if="activeDrawerApprovalProject"
          class="dc-box dc-ledger-box"
          data-project-exceptions-section
        >
          <div class="dc-heading">
            <div class="dc-ledger-heading-left">
              <h3>项目审批绑定与例外台账</h3>
              <span
                v-if="activeDrawerApprovalProject.formal"
                class="swiss-chip is-pass"
              >
                正式项目
              </span>
              <span v-else class="swiss-chip is-neutral">未登记正式项目</span>
            </div>
            <div class="dc-actions">
              <template v-if="!selected && activeDrawerApprovalProject.formal">
                <el-button
                  size="small"
                  type="primary"
                  @click="launchBatchAuditForProject(activeDrawerApprovalProject.id)"
                >
                  批量审核
                </el-button>
                <el-button
                  size="small"
                  type="primary"
                  plain
                  @click="launchDocAuditForProject(activeDrawerApprovalProject.id)"
                >
                  单文档审核
                </el-button>
              </template>
              <template
                v-if="
                  activeDrawerApprovalProject.formal &&
                  !exceptionsAccessDenied &&
                  !exceptionsError
                "
              >
                <span class="swiss-chip is-missing tabular-nums">
                  待核销 {{ openExceptionCount }}
                </span>
                <span
                  v-if="overdueExceptionCount > 0"
                  class="swiss-chip is-fail tabular-nums"
                >
                  已超期 {{ overdueExceptionCount }}
                </span>
                <span class="swiss-chip is-pass tabular-nums">
                  已核销关闭 {{ closedExceptionCount }}
                </span>
              </template>
              <el-button
                v-if="selected && canAssignSelf(selected)" size="small" type="primary"
                :loading="assigningSelf === selected.id" @click="assignSelf(selected)"
              >
                {{ activeDrawerApprovalProject.formal ? '由我负责' : '登记并由我负责' }}
              </el-button>
              <el-button
                v-if="isAdmin"
                size="small"
                type="primary"
                plain
                data-drawer-assign-btn
                @click="openAssignDialog(activeDrawerApprovalProject, selected?.manager || '')"
              >
                {{ activeDrawerApprovalProject.formal ? '调整指派' : '登记并指派经理' }}
              </el-button>
            </div>
          </div>

          <div class="dc-binding-summary">
            <div class="dc-binding-item">
              <span class="dc-binding-label">审批项目经理：</span>
              <strong
                :class="{
                  'is-unassigned-text':
                    activeDrawerApprovalProject.formal &&
                    !activeDrawerApprovalProject.manager_name,
                }"
              >
                {{ activeDrawerApprovalProject.manager_name || '待指派' }}
              </strong>
            </div>
            <div class="dc-binding-item">
              <span class="dc-binding-label">历史文本负责人：</span>
              <span>{{ activeDrawerApprovalProject.manager || selected?.manager || '—' }}</span>
            </div>
          </div>

          <div v-if="!activeDrawerApprovalProject.formal" class="dc-ledger-empty">
            正式登记后可送审并记录例外台账。项目经理可登记本人创建且未指派的项目，其他项目由管理员登记。
          </div>

          <div v-else v-loading="loadingExceptions" class="dc-ledger-content">
            <div v-if="exceptionsAccessDenied" class="dc-ledger-empty">
              当前账号未参与该项目的送审或签批，无权查阅该项目例外放行台账明细。
            </div>

            <div
              v-else-if="exceptionsError"
              class="swiss-callout is-danger"
              role="alert"
            >
              <div class="dc-error-row">
                <span>{{ exceptionsError }}</span>
                <el-button
                  link
                  type="primary"
                  @click="loadProjectExceptionsForDrawer(activeDrawerApprovalProject.id)"
                >
                  重试
                </el-button>
              </div>
            </div>

            <div
              v-else-if="!loadingExceptions && !sortedProjectExceptions.length"
              class="dc-ledger-empty"
            >
              当前项目暂无例外放行记录。
            </div>

            <template v-else>
              <p v-if="hasMetadataOnlyExceptions" class="dc-subtle dc-metadata-note">
                管理员视角仅展示例外流程与期限元数据，不默认展示成员报告问题正文与放行理由。
              </p>

              <div class="dc-exception-list">
                <article
                  v-for="ex in ledgerPage.rows"
                  :key="ex.id"
                  :class="[
                    'dc-exception-card',
                    {
                      'is-open': ex.status === 'open',
                      'is-overdue': isExceptionOverdue(ex),
                      'is-closed': ex.status !== 'open',
                    },
                  ]"
                  :data-exception-item="ex.id"
                >
                  <div class="dc-exception-top">
                    <strong class="dc-exception-title">{{ formatExceptionTitle(ex) }}</strong>
                    <div class="dc-exception-badges">
                      <span
                        v-if="isExceptionOverdue(ex)"
                        class="swiss-chip is-fail"
                        data-exception-overdue
                      >
                        已超期
                      </span>
                      <span
                        v-if="ex.status === 'open'"
                        class="swiss-chip is-missing"
                      >
                        待核销
                      </span>
                      <span v-else class="swiss-chip is-pass">已核销关闭</span>
                      <span class="swiss-chip is-neutral">
                        {{ formatApprovalStageLabel(ex.stage) }}
                      </span>
                    </div>
                  </div>

                  <div class="dc-exception-meta">
                    <span v-if="ex.owner">
                      责任人：<strong>{{ ex.owner }}</strong>
                    </span>
                    <span :class="{ 'is-overdue-due': isExceptionOverdue(ex) }">
                      承诺期限：<span class="mono-text tabular-nums">{{
                        ex.due || '未设定承诺期限'
                      }}</span>
                    </span>
                    <router-link
                      v-if="ex.approval_id"
                      :to="'/approvals/' + ex.approval_id"
                      class="dc-approval-link"
                    >
                      查看关联审批单
                    </router-link>
                  </div>

                  <p v-if="ex.note" class="dc-lines dc-exception-note">{{ ex.note }}</p>
                </article>
              </div>
              <ListPagination v-model:page="ledgerPage.page" v-model:size="ledgerPage.size" :total="ledgerPage.total" />
            </template>
          </div>
        </div>

        <template v-if="selected">
          <div class="dc-heading">
            <h3>现场巡检记录</h3>
            <el-button type="primary" @click="edit('visit')">登记巡检</el-button>
          </div>
          <table class="dc-table">
            <thead>
              <tr>
                <th>实际到场</th>
                <th>实际离场</th>
                <th>带队人</th>
                <th>操作</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="v in visitsPage.rows" :key="v.id">
                <td>{{ v.arrival_date }}</td>
                <td>{{ v.departure_date || '—' }}</td>
                <td>{{ v.lead_person }}</td>
                <td>
                  <el-button link type="primary" @click="openVisit(v.id)">查看巡检项</el-button>
                  <el-button link @click="edit('visit', v)">编辑</el-button>
                </td>
              </tr>
            </tbody>
          </table>
          <ListPagination v-model:page="visitsPage.page" v-model:size="visitsPage.size" :total="visitsPage.total" />
          <p v-if="!visits.length" class="dc-empty">还没有巡检记录</p>

          <template v-if="visit">
            <div class="dc-heading">
              <h3>{{ visit.arrival_date }} 巡检明细</h3>
              <el-button @click="edit('item')">添加巡检项</el-button>
            </div>
            <p v-if="visit.description">{{ visit.description }}</p>
            <div v-for="item in itemsPage.rows" :key="item.id" class="dc-box dc-stack">
              <div class="dc-heading">
                <strong>{{ item.name }} · {{ results[item.result] }}</strong>
                <el-button link type="primary" @click="edit('item', item)">编辑巡检项</el-button>
              </div>
              <span v-if="item.description">{{ item.description }}</span>
              <span v-if="item.remark">备注　{{ item.remark }}</span>
              <div class="dc-actions">
                <el-button
                  v-for="a in item.attachments"
                  :key="a.id"
                  link
                  type="primary"
                  @click="downloadAttachment(a).catch(showErrorToast)"
                >
                  {{ a.name }}
                </el-button>
                <label class="dc-field">
                  追加凭证
                  <input type="file" :accept="evidenceTypes" @change="addFile(item, $event)" />
                </label>
              </div>
            </div>
            <ListPagination v-model:page="itemsPage.page" v-model:size="itemsPage.size" :total="itemsPage.total" />
            <p v-if="!visit.items.length" class="dc-empty">此记录还没有巡检项</p>
          </template>
        </template>
      </div>
    </el-drawer>

    <el-dialog
      :model-value="!!editing"
      :close-on-click-modal="false"
      :title="
        ({ project: '维保项目', visit: '巡检记录', item: '巡检项' } as Record<string, string>)[
          editing
        ]
      "
      width="620px"
      @close="editing = ''"
    >
      <form class="dc-form" @submit.prevent="save">
        <template v-if="editing === 'project'">
          <label v-for="(label, key) in projectFields" :key="key" class="dc-field">
            {{ label }}{{ key === 'name' ? ' *' : '' }}
            <input v-model="form[key]" :required="key === 'name'" maxlength="128" />
          </label>
          <label class="dc-field">
            服务频次
            <select v-model="form.service_frequency">
              <option value="">未指定</option>
              <option v-for="(label, k) in frequencies" :key="k" :value="k">{{ label }}</option>
            </select>
          </label>
          <label class="dc-field">
            合同开始日期
            <input v-model="form.contract_start" type="date" />
          </label>
          <label class="dc-field">
            合同结束日期
            <input v-model="form.contract_end" type="date" :min="form.contract_start" />
          </label>
        </template>
        <template v-if="editing === 'visit'">
          <label class="dc-field">
            实际到场日期 *
            <input v-model="form.arrival_date" type="date" required />
          </label>
          <label class="dc-field">
            实际离场日期
            <input v-model="form.departure_date" type="date" :min="form.arrival_date" />
          </label>
          <label class="dc-field">
            带队人 *
            <input v-model="form.lead_person" required maxlength="128" />
          </label>
        </template>
        <template v-if="editing === 'item'">
          <label class="dc-field">
            巡检项名称 *
            <input v-model="form.name" required maxlength="128" />
          </label>
          <label class="dc-field">
            检查结果
            <select v-model="form.result">
              <option v-for="(label, k) in results" :key="k" :value="k">{{ label }}</option>
            </select>
          </label>
          <label class="dc-field dc-full">
            备注
            <textarea v-model="form.remark" maxlength="4000" />
          </label>
          <label v-if="!editID" class="dc-field dc-full">
            检查凭证
            <input
              type="file"
              multiple
              :accept="evidenceTypes"
              @change="files = Array.from(($event.target as HTMLInputElement).files ?? [])"
            />
          </label>
        </template>
        <label class="dc-field dc-full">
          说明
          <textarea v-model="form.description" rows="3" maxlength="4000" />
        </label>
        <div class="dc-actions dc-full">
          <el-button native-type="button" @click="editing = ''">取消</el-button>
          <el-button type="primary" native-type="submit" :loading="saving">保存</el-button>
        </div>
      </form>
    </el-dialog>

    <ProjectAssignmentDialog
      v-model="assignDialogVisible"
      :project="assignTargetProject"
      :legacy-manager-hint="assignLegacyManagerHint"
      @saved="handleAssignmentSaved"
    />
  </section>
</template>

<style scoped>
.dc-table-scroll {
  overflow-x: auto;
  max-inline-size: 100%;
}

.dc-approval-cell {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 4px;
}

.dc-approval-badges {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

.dc-approval-managers {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  font-size: 12.5px;
  color: var(--text-secondary, #3f3f46);
}

.dc-manager-line.is-unassigned {
  color: var(--status-missing, #925210);
  font-weight: 600;
}

.dc-status-cell, .dc-ops-cell {
  white-space: nowrap;
}

.dc-directory-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  padding: 16px 20px;
  flex-wrap: wrap;
}

.dc-directory-title {
  margin: 0;
  font-size: 15.5px;
  font-weight: 600;
  color: var(--text-primary, #18181b);
}

.dc-directory-desc {
  margin: 4px 0 0;
}

.dc-project-plain-name {
  font-weight: 500;
  color: var(--text-primary, #18181b);
}

.dc-ledger-box {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.dc-ledger-heading-left {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.dc-binding-summary {
  display: flex;
  align-items: center;
  gap: 12px 24px;
  flex-wrap: wrap;
  padding: 10px 12px;
  border-radius: var(--radius-sm, 4px);
  background: var(--bg-subtle, #f0f2f5);
  border: 1px solid var(--border-light, #d8dce3);
  font-size: 13px;
}

.dc-binding-item {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.dc-binding-label {
  color: var(--text-muted, #646973);
}

.is-unassigned-text {
  color: var(--status-missing, #925210);
}

.dc-ledger-content {
  display: flex;
  flex-direction: column;
  gap: 10px;
  min-height: 44px;
}

.dc-ledger-empty {
  padding: 16px 12px;
  text-align: center;
  font-size: 13px;
  color: var(--text-muted, #646973);
  background: var(--bg-subtle, #f0f2f5);
  border-radius: var(--radius-sm, 4px);
  border: 1px dashed var(--border-light, #d8dce3);
}

.dc-error-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  width: 100%;
  flex-wrap: wrap;
}

.dc-metadata-note {
  margin: 0;
}

.dc-exception-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.dc-exception-card {
  padding: 12px 14px;
  border-radius: var(--radius-sm, 4px);
  border: 1px solid var(--border-light, #d8dce3);
  background: var(--bg-surface, #ffffff);
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.dc-exception-card.is-open {
  border-left: 3px solid var(--status-missing, #925210);
  background: #fffdf9;
}

.dc-exception-card.is-overdue {
  border-color: var(--status-fail-bd, #f0c0bd);
  border-left: 3px solid var(--status-fail, #b42b25);
  background: var(--status-fail-bg, #fceceb);
}

.dc-exception-card.is-closed {
  border-left: 3px solid var(--status-pass, #16653e);
}

.dc-exception-top {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 10px;
  flex-wrap: wrap;
}

.dc-exception-title {
  font-size: 14px;
  font-weight: 600;
  color: var(--text-primary, #18181b);
  line-height: 1.45;
}

.dc-exception-badges {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

.dc-exception-meta {
  display: flex;
  align-items: center;
  gap: 8px 18px;
  flex-wrap: wrap;
  font-size: 12.5px;
  color: var(--text-secondary, #3f3f46);
}

.is-overdue-due {
  color: var(--status-fail, #b42b25);
  font-weight: 600;
}

.dc-approval-link {
  color: var(--brand-primary, #284b9a);
  font-weight: 600;
  text-decoration: none;
}

.dc-approval-link:hover {
  text-decoration: underline;
}

.dc-exception-note {
  margin: 0;
  padding: 8px 10px;
  border-radius: var(--radius-sm, 4px);
  background: rgba(240, 242, 245, 0.75);
  font-size: 13px;
  line-height: 1.55;
  color: var(--text-primary, #18181b);
}
</style>
