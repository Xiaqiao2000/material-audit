<script setup lang="ts">
import ListPagination from '@/components/ListPagination.vue'
import { useListPage } from '@/utils/listPagination'
import { computed, onMounted, ref, watch, type Component } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import {
  CircleCheckFilled,
  CircleCloseFilled,
  Clock,
  Document,
  DocumentChecked,
  InfoFilled,
  Refresh,
  Search,
  Setting,
  Stamp,
  WarningFilled,
} from '@element-plus/icons-vue'
import { listAdminApprovalProjects, listApprovals } from '@/api/approvals'
import { getErrorMessage as errMsg } from '@/api/http'
import { useAuthStore } from '@/stores/auth'
import type { ApprovalProjectItem, ApprovalSummary } from '@/api/types'
import { formatDateTime } from '@/utils/format'
import {
  formatApprovalStageLabel,
  formatUserRoleLabel,
  getApprovalStatusMeta,
  isActionableReturnedApproval,
  isApprovalOpen,
} from '@/utils/approval'
import ProjectAssignmentDialog from '@/components/approvals/ProjectAssignmentDialog.vue'

interface PerspectiveTabDef {
  key: string
  label: string
  count: number
  badgeText?: string
  badgeWarn?: boolean
}

const STATUS_FILTER_OPTIONS = [
  { value: '', label: '全部签批状态' },
  { value: 'pending_assignment', label: '待指派经理' },
  { value: 'pending_approval', label: '待项目经理审批' },
  { value: 'approved', label: '已批准送签' },
  { value: 'approved_with_exception', label: '含例外批准送签' },
  { value: 'returned', label: '已退回整改' },
  { value: 'withdrawn', label: '已撤回送审' },
  { value: 'superseded', label: '已被新版替代' },
]

const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()

const loading = ref(false)
const items = ref<ApprovalSummary[]>([])

const activeTab = ref('')
const statusFilter = ref('')
const keyword = ref('')

// Admin dispatch dialog state
const assignDialogVisible = ref(false)
const assignLoadingId = ref('')
const assigningProject = ref<ApprovalProjectItem | null>(null)

let loadSeq = 0
let syncingRoute = false

const currentRole = computed<string>(() => String(authStore.user?.role || 'user'))
const isAdminRole = computed(() => currentRole.value === 'admin')
const isManagerRole = computed(() => currentRole.value === 'manager')
const myId = computed(() => String(authStore.user?.id ?? ''))

const defaultTabForRole = computed(() => (isManagerRole.value ? 'todo' : 'all'))

function isNeedsAdminDispatch(item: ApprovalSummary): boolean {
  return item.status === 'pending_assignment'
}

function matchesPerspectiveTab(item: ApprovalSummary, tabKey: string): boolean {
  if (isManagerRole.value) {
    switch (tabKey) {
      case 'todo':
        return Boolean(item.can_decide)
      case 'handled':
        return (
          !item.can_decide &&
          (String(item.submitter?.id ?? '') !== myId.value ||
            Boolean(item.self_approved) ||
            String(item.first_manager_id ?? '') === myId.value)
        )
      case 'submitted':
        return String(item.submitter?.id ?? '') === myId.value
      case 'all':
      default:
        return true
    }
  }

  if (isAdminRole.value) {
    switch (tabKey) {
      case 'dispatch':
        return isNeedsAdminDispatch(item)
      case 'open':
        return isApprovalOpen(item.status)
      case 'done':
        return !isApprovalOpen(item.status)
      case 'all':
      default:
        return true
    }
  }

  // Normal submitter ('user')
  switch (tabKey) {
    case 'open':
      return isApprovalOpen(item.status)
    case 'returned':
      return isActionableReturnedApproval(item)
    case 'approved':
      return item.status === 'approved' || item.status === 'approved_with_exception'
    case 'all':
    default:
      return true
  }
}

const adminDispatchCount = computed(
  () => items.value.filter((it) => isNeedsAdminDispatch(it)).length,
)

const perspectiveTabs = computed<PerspectiveTabDef[]>(() => {
  const countFor = (k: string) => items.value.filter((it) => matchesPerspectiveTab(it, k)).length

  if (isManagerRole.value) {
    return [
      { key: 'todo', label: '待我审批', count: countFor('todo'), badgeWarn: countFor('todo') > 0 },
      { key: 'handled', label: '我已处理 / 参与', count: countFor('handled') },
      { key: 'submitted', label: '我提交的', count: countFor('submitted') },
      { key: 'all', label: '全部可见', count: items.value.length },
    ]
  }

  if (isAdminRole.value) {
    const dispatchN = adminDispatchCount.value
    return [
      {
        key: 'all',
        label: '全部派单记录',
        count: items.value.length,
        badgeText: `待指派 ${dispatchN}`,
        badgeWarn: dispatchN > 0,
      },
      {
        key: 'dispatch',
        label: '待指派',
        count: dispatchN,
        badgeWarn: dispatchN > 0,
      },
      { key: 'open', label: '流转审批中', count: countFor('open') },
      { key: 'done', label: '已办结 / 终态', count: countFor('done') },
    ]
  }

  return [
    { key: 'all', label: '全部我提交的', count: items.value.length },
    { key: 'open', label: '审批流转中', count: countFor('open') },
    {
      key: 'returned',
      label: '已退回需整改',
      count: countFor('returned'),
      badgeWarn: countFor('returned') > 0,
    },
    { key: 'approved', label: '已批准送签', count: countFor('approved') },
  ]
})

const validTabKeys = computed(() => new Set(perspectiveTabs.value.map((t) => t.key)))

function readSingleQuery(val: unknown): string {
  if (Array.isArray(val)) return typeof val[0] === 'string' ? val[0].trim() : ''
  return typeof val === 'string' ? val.trim() : ''
}

function applyRouteQuery(): void {
  const qTab = readSingleQuery(route.query.tab)
  const qStatus = readSingleQuery(route.query.status)
  const qSearch = readSingleQuery(route.query.q)

  activeTab.value = validTabKeys.value.has(qTab) ? qTab : defaultTabForRole.value
  statusFilter.value = STATUS_FILTER_OPTIONS.some((o) => o.value === qStatus) ? qStatus : ''
  keyword.value = qSearch
}

function syncRouteQuery(): void {
  if (syncingRoute) return
  const nextQuery: Record<string, string> = {}
  if (activeTab.value && activeTab.value !== defaultTabForRole.value) {
    nextQuery.tab = activeTab.value
  }
  if (statusFilter.value) {
    nextQuery.status = statusFilter.value
  }
  const trimmedQ = keyword.value.trim()
  if (trimmedQ) {
    nextQuery.q = trimmedQ
  }

  const curTab = readSingleQuery(route.query.tab)
  const curStatus = readSingleQuery(route.query.status)
  const curQ = readSingleQuery(route.query.q)
  if (
    (nextQuery.tab || '') === curTab &&
    (nextQuery.status || '') === curStatus &&
    (nextQuery.q || '') === curQ
  ) {
    return
  }

  syncingRoute = true
  void router
    .replace({ query: nextQuery })
    .catch(() => undefined)
    .finally(() => {
      syncingRoute = false
    })
}

watch(
  () => [route.query.tab, route.query.status, route.query.q, currentRole.value] as const,
  () => {
    if (!syncingRoute) {
      applyRouteQuery()
    }
  },
  { immediate: true },
)

watch([activeTab, statusFilter, keyword], () => {
  syncRouteQuery()
})

const filteredRows = computed<ApprovalSummary[]>(() => {
  const q = keyword.value.trim().toLowerCase()
  const st = statusFilter.value
  const tab = activeTab.value || defaultTabForRole.value

  return items.value.filter((row) => {
    if (!matchesPerspectiveTab(row, tab)) return false
    if (st && row.status !== st) return false
    if (q) {
      const submitterName = (
        row.submitter?.display_name ||
        row.submitter?.username ||
        ''
      ).toLowerCase()
      const submitterUser = (row.submitter?.username || '').toLowerCase()
      const assignee = (row.assignee_name || '').toLowerCase()
      const title = (row.title || '').toLowerCase()
      const proj = (row.project_name || '').toLowerCase()
      if (
        !title.includes(q) &&
        !proj.includes(q) &&
        !submitterName.includes(q) &&
        !submitterUser.includes(q) &&
        !assignee.includes(q)
      ) {
        return false
      }
    }
    return true
  })
})

const approvalsPage = useListPage(() => filteredRows.value, [activeTab, statusFilter, keyword])

const hasActiveFilter = computed(() => Boolean(statusFilter.value || keyword.value.trim()))

function resetFilters(): void {
  statusFilter.value = ''
  keyword.value = ''
}

async function loadApprovals(): Promise<void> {
  const seq = ++loadSeq
  loading.value = true
  try {
    const list = await listApprovals()
    if (seq !== loadSeq) return
    items.value = list
  } catch (e) {
    if (seq !== loadSeq) return
    ElMessage.error(errMsg(e, '加载审批中心记录失败'))
  } finally {
    if (seq === loadSeq) {
      loading.value = false
    }
  }
}

onMounted(() => {
  void loadApprovals()
})

function sourceKindLabel(kind: string): string {
  return kind === 'document' ? '单文档审核' : '批量验收报告'
}

function submitterText(row: ApprovalSummary): string {
  return row.submitter?.display_name || row.submitter?.username || '—'
}

function sealIcon(sealClass: string): Component {
  switch (sealClass) {
    case 'is-seal-approved':
      return CircleCheckFilled
    case 'is-seal-exception':
    case 'is-seal-assign':
      return WarningFilled
    case 'is-seal-returned':
      return CircleCloseFilled
    case 'is-seal-pending':
      return Clock
    default:
      return InfoFilled
  }
}

function openDetail(row: ApprovalSummary): void {
  void router.push(`/approvals/${encodeURIComponent(row.id)}`)
}

async function openAdminAssignDialog(row: ApprovalSummary): Promise<void> {
  if (!isAdminRole.value) return
  assignLoadingId.value = row.id
  try {
    const projList = await listAdminApprovalProjects()
    const matched = projList.find((p) => p.id === row.project_id)
    assigningProject.value = matched ?? {
      id: row.project_id,
      name: row.project_name || row.project_id,
      formal: true,
      manager_id: row.assignee_id || '',
      manager_name: row.assignee_name || '',
    }
    assignDialogVisible.value = true
  } catch (e) {
    ElMessage.error(errMsg(e, '读取项目指派配置失败'))
  } finally {
    assignLoadingId.value = ''
  }
}

async function handleProjectAssigned(): Promise<void> {
  await loadApprovals()
}
</script>

<template>
  <div class="page-container approvals-list-page" data-approvals-list-view>
    <header class="page-header">
      <div class="page-header-left">
        <div class="title-with-role">
          <h1>项目经理审批中心</h1>
          <span class="swiss-chip is-brand">
            当前视角：{{ formatUserRoleLabel(currentRole) }}
          </span>
        </div>
        <p>
          签批以经理意见为准。已补件的退回单可在全部记录中查看。
        </p>
      </div>

      <div class="page-header-actions">
        <el-button :icon="Refresh" :loading="loading" @click="loadApprovals">
          刷新列表
        </el-button>
      </div>
    </header>

    <!-- Admin Duty Separation Compliance Banner -->
    <div
      v-if="isAdminRole"
      class="swiss-callout admin-compliance-banner"
      data-admin-compliance-banner
      role="note"
    >
      <el-icon class="callout-icon"><InfoFilled /></el-icon>
      <span>
        管理员可登记项目、指派和更换经理。项目经理可在维保项目中自助登记本人创建且未指派的项目。管理员查看他人提交的审批单时只显示派单信息，签批由该项目经理完成。
      </span>
    </div>

    <section class="surface-card approvals-card">
      <!-- Role-Aware Perspective Tabs -->
      <div class="perspective-tabs-bar" data-approvals-tabs role="tablist" aria-label="审批视角切换">
        <button
          v-for="t in perspectiveTabs"
          :key="t.key"
          type="button"
          role="tab"
          class="perspective-tab-btn"
          :class="{ 'is-active': activeTab === t.key }"
          :aria-selected="activeTab === t.key"
          :data-approvals-tab="t.key"
          @click="activeTab = t.key"
        >
          <span>{{ t.label }}</span>
          <span class="tab-count tabular-nums" :class="{ 'is-warn': t.badgeWarn && !t.badgeText }">
            {{ t.count }}
          </span>
          <span
            v-if="t.badgeText"
            class="tab-dispatch-badge tabular-nums"
            :class="{ 'is-warn': t.badgeWarn }"
            data-admin-dispatch-badge
          >
            {{ t.badgeText }}
          </span>
        </button>
      </div>

      <!-- Filter Bar -->
      <div class="filter-bar approvals-filter-bar">
        <el-input
          v-model="keyword"
          clearable
          :prefix-icon="Search"
          placeholder="搜索送审标题 / 项目名 / 提交人 / 审批人"
          class="keyword-input"
          data-approvals-search-input
        />

        <el-select
          v-model="statusFilter"
          placeholder="全部签批状态"
          class="status-select"
          data-approvals-status-filter
        >
          <el-option
            v-for="opt in STATUS_FILTER_OPTIONS"
            :key="opt.value"
            :label="opt.label"
            :value="opt.value"
          />
        </el-select>

        <el-button v-if="hasActiveFilter" link type="primary" @click="resetFilters">
          清空筛选
        </el-button>

        <span class="result-count-hint tabular-nums">
          当前显示 {{ filteredRows.length }} / {{ items.length }} 条
        </span>
      </div>

      <!-- Swiss Desktop Data Table -->
      <el-table
        v-loading="loading"
        :data="approvalsPage.rows"
        row-key="id"
        class="approvals-table"
        data-approvals-table
      >
        <template #empty>
          <div class="empty-placeholder">
            {{
              hasActiveFilter
                ? '没有符合当前筛选条件的审批记录'
                : '当前视角下暂无送审审批记录'
            }}
          </div>
        </template>

        <el-table-column label="送审标题与审核阶段" min-width="210">
          <template #default="{ row }">
            <div class="title-cell">
              <button
                type="button"
                class="row-title-link"
                :title="row.title"
                @click="openDetail(row)"
              >
                {{ row.title || row.id }}
              </button>
              <div class="title-sub-badges">
                <span class="swiss-chip is-neutral">
                  <el-icon><Document /></el-icon>
                  <span>{{ sourceKindLabel(row.source_kind) }}</span>
                </span>
                <span
                  class="swiss-chip"
                  :class="row.scope_stage === 'pre_signature' ? 'is-brand' : row.scope_stage === 'post_signature' ? 'is-pass' : 'is-neutral'"
                >
                  {{ formatApprovalStageLabel(row.scope_stage) }}
                </span>
                      <span v-if="row.previous_id" class="lineage-tag">含前序版</span>
                <span v-if="row.next_id" class="lineage-tag is-superseded">已有新版</span>
              </div>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="所属正式项目" min-width="128">
          <template #default="{ row }">
            <span class="project-name-text">{{ row.project_name || '—' }}</span>
          </template>
        </el-table-column>

        <el-table-column label="提交人 / 更新时间" width="136">
          <template #default="{ row }">
            <span class="submitter-text" :title="row.submitter?.username || ''">
              {{ submitterText(row) }}
            </span>
            <div class="tabular-nums time-text">{{ formatDateTime(row.updated_at || row.created_at) }}</div>
          </template>
        </el-table-column>

        <el-table-column label="人工签批状态" min-width="140">
          <template #default="{ row }">
            <div class="status-cell">
              <span
                class="table-status-seal"
                :class="getApprovalStatusMeta(row).sealClass"
                data-row-status-seal
              >
                <el-icon><component :is="sealIcon(getApprovalStatusMeta(row).sealClass)" /></el-icon>
                <span>{{ getApprovalStatusMeta(row).shortLabel }}</span>
              </span>
              <span
                v-if="row.self_approved"
                class="self-approved-mini"
                data-self-approved-tag
              >
                自审签批
              </span>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="审批人 / 下一步" min-width="148">
          <template #default="{ row }">
            <div class="assignee-cell">
              <div class="assignee-primary">
                <el-icon><Stamp /></el-icon>
                <span>{{ getApprovalStatusMeta(row).assigneeText }}</span>
              </div>
              <div class="next-step-hint" :title="getApprovalStatusMeta(row).nextStep">
                {{ getApprovalStatusMeta(row).nextStep }}
              </div>
            </div>
          </template>
        </el-table-column>

        <el-table-column
          label="操作"
          fixed="right"
          :width="isAdminRole ? 200 : 124"
          align="right"
        >
          <template #default="{ row }">
            <div class="row-actions">
              <router-link
                v-if="row.next_id"
                :to="`/approvals/${encodeURIComponent(row.next_id)}`"
                class="row-next-version-link"
                data-row-view-next
              >
                查看新版 ›
              </router-link>

              <el-button
                v-if="row.can_decide"
                type="primary"
                size="small"
                :icon="DocumentChecked"
                data-row-enter-decide
                @click="openDetail(row)"
              >
                进入签批
              </el-button>
              <el-button
                v-else
                size="small"
                data-row-view-detail
                @click="openDetail(row)"
              >
                查看详情
              </el-button>

              <el-button
                v-if="isAdminRole"
                size="small"
                :type="isNeedsAdminDispatch(row) ? 'primary' : 'default'"
                :plain="isNeedsAdminDispatch(row)"
                :icon="Setting"
                :loading="assignLoadingId === row.id"
                data-dispatch-assign
                @click="openAdminAssignDialog(row)"
              >
                指派经理
              </el-button>
            </div>
          </template>
        </el-table-column>
      </el-table>
      <ListPagination v-model:page="approvalsPage.page" v-model:size="approvalsPage.size" :total="approvalsPage.total" />
    </section>

    <ProjectAssignmentDialog
      v-if="isAdminRole"
      v-model="assignDialogVisible"
      :project="assigningProject"
      :legacy-manager-hint="assigningProject?.manager"
      @saved="handleProjectAssigned"
    />
  </div>
</template>

<style scoped>
.title-with-role {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}

.admin-compliance-banner {
  align-items: center;
}

.callout-icon {
  font-size: 16px;
  color: var(--brand-primary);
  flex-shrink: 0;
  margin-top: 1px;
}

.approvals-card {
  padding: 14px 18px 18px;
}

.perspective-tabs-bar {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
  border-bottom: 1px solid var(--border-light);
  margin-bottom: 14px;
}

.perspective-tab-btn {
  appearance: none;
  border: none;
  background: transparent;
  padding: 9px 14px 11px;
  margin-bottom: -1px;
  border-bottom: 3px solid transparent;
  font-family: inherit;
  font-size: 13.5px;
  font-weight: 600;
  color: var(--text-muted);
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  gap: 7px;
  transition: color 0.14s ease, border-color 0.14s ease;
}

.perspective-tab-btn:hover {
  color: var(--text-primary);
}

.perspective-tab-btn.is-active {
  color: var(--brand-primary);
  border-bottom-color: var(--brand-primary);
}

.tab-count {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 20px;
  height: 19px;
  padding: 0 6px;
  border-radius: 999px;
  font-size: 11.5px;
  font-family: var(--font-mono);
  background: var(--bg-subtle);
  color: var(--text-secondary);
}

.tab-count.is-warn {
  background: var(--status-missing-bg);
  color: var(--status-missing);
  border: 1px solid var(--status-missing-bd);
}

.tab-dispatch-badge {
  display: inline-flex;
  align-items: center;
  padding: 1px 7px;
  border-radius: var(--radius-sm);
  font-size: 11.5px;
  font-weight: 600;
  background: var(--bg-subtle);
  color: var(--text-secondary);
  border: 1px solid var(--border-light);
}

.tab-dispatch-badge.is-warn {
  background: var(--status-missing-bg);
  color: var(--status-missing);
  border-color: var(--status-missing-bd);
}

.approvals-filter-bar {
  margin-bottom: 12px;
}

.keyword-input {
  width: 300px;
  max-width: 100%;
}

.status-select {
  width: 210px;
}

.result-count-hint {
  margin-left: auto;
  font-size: 12.5px;
  color: var(--text-muted);
}

.title-cell {
  display: flex;
  flex-direction: column;
  gap: 5px;
  min-width: 0;
}

.row-title-link {
  appearance: none;
  border: none;
  background: transparent;
  padding: 0;
  text-align: left;
  font-family: inherit;
  font-size: 13.5px;
  font-weight: 600;
  color: var(--text-primary);
  cursor: pointer;
  line-height: 1.4;
  word-break: break-word;
}

.row-title-link:hover {
  color: var(--brand-primary);
  text-decoration: underline;
}

.title-sub-badges {
  display: flex;
  align-items: center;
  gap: 5px;
  flex-wrap: wrap;
}

.lineage-tag {
  padding: 1px 6px;
  border-radius: var(--radius-sm);
  font-size: 11px;
  font-weight: 600;
  color: var(--text-muted);
  background: var(--bg-canvas);
  border: 1px solid var(--border-light);
}

.lineage-tag.is-superseded {
  color: var(--status-missing);
  background: var(--status-missing-bg);
  border-color: var(--status-missing-bd);
}

.project-name-text {
  font-weight: 600;
  color: var(--text-primary);
  word-break: break-word;
}

.submitter-text {
  color: var(--text-secondary);
  word-break: break-word;
}

.status-cell {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 4px;
}

.table-status-seal {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 3px 9px;
  border-radius: var(--radius-sm);
  font-size: 12px;
  font-weight: 700;
  line-height: 1.35;
  border: 1px solid var(--border-light);
}

.table-status-seal.is-seal-approved {
  background: #16653E;
  color: #FFFFFF;
  border-color: #114F31;
}

.table-status-seal.is-seal-exception {
  background: #FEF3C7;
  color: #92400E;
  border-color: #D97706;
}

.table-status-seal.is-seal-assign {
  background: var(--status-missing-bg);
  color: var(--status-missing);
  border-color: var(--status-missing-bd);
}

.table-status-seal.is-seal-pending {
  background: var(--brand-primary-soft);
  color: var(--brand-primary);
  border-color: var(--brand-primary-border);
}

.table-status-seal.is-seal-returned {
  background: var(--status-fail-bg);
  color: var(--status-fail);
  border-color: var(--status-fail-bd);
}

.table-status-seal.is-seal-muted {
  background: var(--bg-subtle);
  color: var(--text-muted);
  border-color: var(--border-light);
}

.self-approved-mini {
  display: inline-flex;
  align-items: center;
  padding: 1px 6px;
  border-radius: var(--radius-sm);
  font-size: 11px;
  font-weight: 700;
  color: var(--brand-primary);
  background: var(--brand-primary-soft);
  border: 1px solid var(--brand-primary-border);
}

.assignee-cell {
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.assignee-primary {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 12.5px;
  font-weight: 600;
  color: var(--text-primary);
}

.next-step-hint {
  font-size: 11.5px;
  color: var(--text-muted);
  line-height: 1.4;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.time-text {
  font-size: 12px;
  color: var(--text-secondary);
}

.row-actions {
  display: inline-flex;
  align-items: center;
  justify-content: flex-end;
  gap: 6px;
  flex-wrap: wrap;
}

.row-actions .el-button + .el-button {
  margin-left: 0;
}

.row-next-version-link {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  height: 24px;
  padding: 0 8px;
  border-radius: var(--radius-sm);
  border: 1px solid var(--brand-primary-border);
  background: var(--brand-primary-soft);
  color: var(--brand-primary);
  font-size: 12px;
  font-weight: 700;
  text-decoration: none;
  white-space: nowrap;
  transition: background-color 0.14s ease, border-color 0.14s ease;
}

.row-next-version-link:hover {
  background: #DCE6F7;
  border-color: var(--brand-primary);
  text-decoration: underline;
}
</style>
