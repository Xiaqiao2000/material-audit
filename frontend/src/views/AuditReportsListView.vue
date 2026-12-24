<script setup lang="ts">
import { DEFAULT_LIST_PAGE_SIZE, LIST_PAGE_SIZES } from '@/utils/listPagination'
import { computed, ref, watch, type Component } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  Delete,
  Document,
  DocumentChecked,
  EditPen,
  Lock,
  Plus,
  Refresh,
  RefreshRight,
  Search,
} from '@element-plus/icons-vue'
import { listRecords, softDeleteRecord } from '@/api/records'
import { hasMethodCounts } from '@/utils/auditCoverage'
import { listApprovals } from '@/api/approvals'
import { ApiError, getErrorMessage as errMsg } from '@/api/http'
import { useAuthStore } from '@/stores/auth'
import type { ApprovalSummary, OperationRecordItem } from '@/api/types'
import { formatActorLabel, formatActorTitle, formatDateTime } from '@/utils/format'
import {
  buildLatestApprovalBySourceMap,
  getApprovalStatusMeta,
  isApprovedApprovalStatus,
  type ApprovalBadgeMeta,
} from '@/utils/approval'
import {
  getTaskRunBadgeMeta,
  resolveBatchDisplayTitle,
  type AuditConclusionMeta,
  type ResolvedBatchTitle,
  type TaskRunBadgeMeta,
} from '@/utils/batchTitle'
import {
  getReviewStageMeta,
  type ReviewStage,
  type ReviewStageMeta,
} from '@/utils/reviewStage'
import {
  buildAuditSoftDeleteConfirmMessage,
  type AuditSoftDeleteState,
} from '@/utils/reportDelete'
import {
  approvalBadgeIcon,
  buildAuditRowConclusionBadges,
  buildRowCountsSummary,
  cleanSourceArchiveNames,
  effectiveRowRuleReviewState,
  formatPointSummaryBrief,
  resolveRecordAuditDeleteState,
  swissToneIcon as badgeIcon,
} from '@/utils/recordRowMeta'



const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()

const loading = ref(false)
const rows = ref<OperationRecordItem[]>([])
const approvals = ref<ApprovalSummary[]>([])
const total = ref(0)

const approvalByAuditId = computed(() =>
  buildLatestApprovalBySourceMap(approvals.value, 'audit'),
)

const searchInput = ref('')
const appliedQ = ref('')
const page = ref(1)
const pageSize = ref(DEFAULT_LIST_PAGE_SIZE)

let latestReqId = 0

function parseRouteState(rq: Record<string, unknown>): {
  q: string
  page: number
  pageSize: number
} {
  const rawQ = Array.isArray(rq.q) ? rq.q[0] : rq.q
  const q = typeof rawQ === 'string' ? rawQ.trim() : ''

  const rawPage = Number(Array.isArray(rq.page) ? rq.page[0] : rq.page)
  const parsedPage = Number.isFinite(rawPage) && rawPage >= 1 ? Math.floor(rawPage) : 1

  const rawSize = Number(Array.isArray(rq.page_size) ? rq.page_size[0] : rq.page_size)
  const parsedSize = LIST_PAGE_SIZES.includes(rawSize) ? rawSize : DEFAULT_LIST_PAGE_SIZE

  return { q, page: parsedPage, pageSize: parsedSize }
}

function buildRouteQuery(q: string, p: number, ps: number): Record<string, string> {
  const out: Record<string, string> = {}
  const trimmed = q.trim()
  if (trimmed) out.q = trimmed
  if (p > 1) out.page = String(p)
  if (ps !== DEFAULT_LIST_PAGE_SIZE) out.page_size = String(ps)
  return out
}

const isFiltered = computed(() => Boolean(appliedQ.value))

function rowBatchTitle(row: OperationRecordItem): ResolvedBatchTitle {
  return resolveBatchDisplayTitle(row.title, {
    mode: row.mode || row.type,
    resumeFullText: row.resume_full_text,
    reconcileDisagreements: row.reconcile_disagreements,
    fastFullText: row.fast_full_text,
    strictFullText: row.strict_full_text,
    createdAt: row.created_at,
    id: row.audit_id || row.id,
    materialCount: row.material_count,
    contractCount: row.contract_count,
    sourceArchiveNames: row.source_archive_names,
  })
}

function rowCountsLabel(row: OperationRecordItem): string {
  return buildRowCountsSummary(row, { includeCoverageBanner: true })
}

function rowArchiveHint(row: OperationRecordItem, resolved: ResolvedBatchTitle): string {
  const archives = cleanSourceArchiveNames(row)
  if (!archives.length) return ''
  const firstBase = archives[0]!.replace(/\.(?:zip|rar|7z|tar\.gz|tgz|tar|gz)$/i, '').trim()
  if (firstBase && resolved.displayTitle.includes(firstBase)) {
    return archives.length > 1 ? `全部来源包：${archives.join('、')}` : ''
  }
  return archives.length === 1 ? `来源包 ${archives[0]}` : `来源包 ${archives[0]} 等 ${archives.length} 个`
}

function rowArchiveTooltip(row: OperationRecordItem): string | undefined {
  const archives = cleanSourceArchiveNames(row)
  return archives.length ? `来源业务包：${archives.join('、')}` : undefined
}

function rowReviewStage(row: OperationRecordItem): ReviewStageMeta {
  return getReviewStageMeta(row.review_stage)
}

function stageIcon(stage: ReviewStage): Component {
  if (stage === 'pre_signature') return EditPen
  if (stage === 'post_signature') return DocumentChecked
  return Document
}

function rowTaskRunBadge(row: OperationRecordItem): TaskRunBadgeMeta {
  return getTaskRunBadgeMeta(row.status, row.coverage_state, effectiveRowRuleReviewState(row), row.table_state, hasMethodCounts(row))
}

function rowConclusionBadges(row: OperationRecordItem): AuditConclusionMeta[] {
  return buildAuditRowConclusionBadges(row)
}

function rowPointBrief(row: OperationRecordItem): string {
  return formatPointSummaryBrief(row.summary)
}

const approvalUnavailable = ref(false)

function rowApproval(row: OperationRecordItem): ApprovalSummary | undefined {
  const targetId = row.audit_id || row.id
  return targetId ? approvalByAuditId.value.get(targetId) : undefined
}

function rowApprovalMeta(row: OperationRecordItem): ApprovalBadgeMeta {
  return getApprovalStatusMeta(rowApproval(row), { taskStatus: row.status, hasApproval: row.has_approval, unavailable: approvalUnavailable.value })
}

function openApproval(approvalId: string): void {
  if (!approvalId) return
  void router.push(`/approvals/${encodeURIComponent(approvalId)}`)
}

async function load(): Promise<void> {
  const reqId = ++latestReqId
  loading.value = true
  try {
    const [data, approvalItems] = await Promise.all([
      listRecords({
        view: 'audit',
        deleted: false,
        q: appliedQ.value || undefined,
        page: page.value,
        page_size: pageSize.value,
      }),
      listApprovals().catch(() => null),
    ])
    if (reqId !== latestReqId) return
    const lastPage = Math.max(1, Math.ceil(data.total / pageSize.value))
    if (page.value > lastPage) {
      await navigateQuery(appliedQ.value, lastPage)
      return
    }
    rows.value = data.items
    total.value = data.total
    approvalUnavailable.value = approvalItems === null
    approvals.value = approvalItems ?? []
  } catch (e) {
    if (reqId !== latestReqId) return
    ElMessage.error(errMsg(e, '加载审核报告列表失败'))
  } finally {
    if (reqId === latestReqId) loading.value = false
  }
}

async function navigateQuery(nextQ: string, nextPage: number, nextSize = pageSize.value): Promise<void> {
  const current = parseRouteState(route.query as Record<string, unknown>)
  const normalizedQ = nextQ.trim()
  if (
    current.q === normalizedQ &&
    current.page === nextPage &&
    current.pageSize === nextSize
  ) {
    searchInput.value = normalizedQ
    appliedQ.value = normalizedQ
    page.value = nextPage
    pageSize.value = nextSize
    await load()
    return
  }
  await router.replace({ query: buildRouteQuery(normalizedQ, nextPage, nextSize) })
}

function submitSearch(): void {
  void navigateQuery(searchInput.value, 1)
}

function clearSearch(): void {
  searchInput.value = ''
  void navigateQuery('', 1)
}

function onPageChange(nextPage: number): void {
  void navigateQuery(appliedQ.value, nextPage)
}

function onSizeChange(nextSize: number): void {
  void navigateQuery(appliedQ.value, 1, nextSize)
}

function openReportRow(row: OperationRecordItem): void {
  const targetId = row.audit_id || row.id
  if (!targetId) return
  void router.push(`/audits/${encodeURIComponent(targetId)}`)
}

function canReauditReportRow(row: OperationRecordItem): boolean {
  return (
    (row.status === 'completed' || row.status === 'partial_success') &&
    Boolean(row.audit_id || row.id)
  )
}

function openReauditRow(row: OperationRecordItem): void {
  const targetId = row.audit_id || row.id
  if (!targetId) return
  void router.push({ path: '/reaudit', query: { parent_audit_id: targetId } })
}

const deletingId = ref('')
const deleteConfirmOpen = ref(false)

function rowDeleteState(row: OperationRecordItem): AuditSoftDeleteState {
  return resolveRecordAuditDeleteState(row, rowApproval(row))
}

async function onDeleteReportRow(row: OperationRecordItem): Promise<void> {
  const state = rowDeleteState(row)
  if (!state.canDelete || !state.operationId) return
  if (deleteConfirmOpen.value || deletingId.value) return
  const resolvedTitle = rowBatchTitle(row).displayTitle || row.title || row.id
  const { title, message } = buildAuditSoftDeleteConfirmMessage(
    resolvedTitle,
    state.hasApprovalHistory,
  )
  deleteConfirmOpen.value = true
  try {
    await ElMessageBox.confirm(message, title, {
      type: 'warning',
      confirmButtonText: '移入回收站',
      cancelButtonText: '取消',
    })
  } catch {
    return
  } finally {
    deleteConfirmOpen.value = false
  }
  if (deletingId.value) return
  deletingId.value = state.operationId
  try {
    await softDeleteRecord(state.operationId)
    ElMessage.success('已移入回收站，可在记录管理回收站中恢复')
    if (rows.value.length <= 1 && page.value > 1) {
      await navigateQuery(appliedQ.value, page.value - 1)
    } else {
      await load()
    }
  } catch (e) {
    if (e instanceof ApiError && e.httpStatus === 409) {
      ElMessage.warning(e.message || '当前报告暂不可删除，已刷新列表')
      await load()
    } else {
      ElMessage.error(errMsg(e, '移入回收站失败'))
    }
  } finally {
    deletingId.value = ''
  }
}

function onRowClick(row: OperationRecordItem, _col: unknown, event: Event): void {
  const target = event.target
  if (target instanceof Element && target.closest('button, a, [data-report-delete-blocked]')) return
  openReportRow(row)
}

watch(
  () => [route.query.q, route.query.page, route.query.page_size],
  () => {
    const next = parseRouteState(route.query as Record<string, unknown>)
    searchInput.value = next.q
    appliedQ.value = next.q
    page.value = next.page
    pageSize.value = next.pageSize
    void load()
  },
  { immediate: true },
)
</script>

<template>
  <div class="page-container reports-list-page">
    <div class="page-header">
      <div class="page-header-left">
        <h1>审核报告</h1>
      </div>
      <div class="page-header-actions">
        <span class="reports-count tabular-nums muted">共 {{ total }} 批</span>
        <router-link
          class="context-reaudit-link"
          :to="{ path: '/reaudit', query: { tab: 'library' } }"
          data-library-reaudit-link
        >
          <el-icon><RefreshRight /></el-icon>
          <span>按资料库复审</span>
        </router-link>
        <el-button :icon="Refresh" :loading="loading" @click="load">刷新</el-button>
        <el-button type="primary" :icon="Plus" @click="router.push('/audits/new')">
          新建审核
        </el-button>
      </div>
    </div>

    <div class="surface-card">
      <div class="search-toolbar">
        <el-input
          v-model="searchInput"
          placeholder="搜索标题、来源包、材料名或 #短编号"
          clearable
          class="report-search-input"
          :prefix-icon="Search"
          @keyup.enter="submitSearch"
          @clear="submitSearch"
        />
        <el-button type="primary" :icon="Search" @click="submitSearch">搜索</el-button>
        <el-button v-if="isFiltered" @click="clearSearch">清空搜索</el-button>
      </div>

      <div class="table-scroll-wrap">
        <el-table
          v-loading="loading"
          :data="rows"
          row-key="id"
          style="width: 100%"
          @row-click="onRowClick"
        >
          <el-table-column label="审核批次" min-width="220">
            <template #default="{ row }">
              <button
                type="button"
                class="report-title-btn"
                :title="rowArchiveTooltip(row)"
                @click.stop="openReportRow(row)"
              >
                <span class="report-title-main">
                  {{ rowBatchTitle(row).displayTitle }}
                </span>
                <span class="report-title-sub">
                  <span v-if="rowTaskRunBadge(row).key !== 'completed'" class="swiss-chip" :class="rowTaskRunBadge(row).chipClass">
                    <el-icon>
                      <component :is="badgeIcon(rowTaskRunBadge(row).tone, rowTaskRunBadge(row).key)" />
                    </el-icon>
                    <span>{{ rowTaskRunBadge(row).label }}</span>
                  </span>
                  <span class="batch-mode-pill">{{ rowBatchTitle(row).batchModeLabel }}</span>
                  <span
                    v-if="rowReviewStage(row).value !== 'standard'"
                    class="stage-mode-pill"
                    :class="rowReviewStage(row).chipClass"
                    :title="rowReviewStage(row).summary"
                  >
                    <el-icon class="stage-pill-icon">
                      <component :is="stageIcon(rowReviewStage(row).value)" />
                    </el-icon>
                    <span>{{ rowReviewStage(row).label }}</span>
                  </span>
                  <span
                    v-if="rowBatchTitle(row).shortId"
                    class="batch-short-id mono-text tabular-nums"
                  >
                    {{ rowBatchTitle(row).shortId }}
                  </span>
                  <span v-if="rowCountsLabel(row)" class="tabular-nums muted">
                    {{ rowCountsLabel(row) }}
                  </span>
                  <span
                    v-if="rowArchiveHint(row, rowBatchTitle(row))"
                    class="batch-archive-hint muted"
                  >
                    {{ rowArchiveHint(row, rowBatchTitle(row)) }}
                  </span>
                </span>
              </button>
            </template>
          </el-table-column>

          <el-table-column label="人工签批状态" min-width="170">
            <template #default="{ row }">
              <span v-if="row.reconcile_disagreements || row.fast_full_text || row.strict_full_text" class="swiss-chip is-neutral">仅自检 · 不送审</span>
              <div v-else class="approval-cell" data-report-list-approval-col>
                <div class="approval-badge-line">
                  <button
                    v-if="rowApproval(row)"
                    type="button"
                    class="approval-chip-btn"
                    :title="rowApprovalMeta(row).nextStep"
                    @click.stop="openApproval(rowApproval(row)!.id)"
                  >
                    <span
                      class="swiss-chip"
                      :class="[
                        rowApprovalMeta(row).chipClass,
                        { 'is-approved-conclusion': isApprovedApprovalStatus(rowApproval(row)?.status) },
                      ]"
                    >
                      <el-icon><component :is="approvalBadgeIcon(rowApprovalMeta(row))" /></el-icon>
                      <span>{{ rowApprovalMeta(row).shortLabel }}</span>
                    </span>
                  </button>
                  <span
                    v-else
                    class="swiss-chip"
                    :class="rowApprovalMeta(row).chipClass"
                    :title="rowApprovalMeta(row).nextStep"
                  >
                    <el-icon><component :is="approvalBadgeIcon(rowApprovalMeta(row))" /></el-icon>
                    <span>{{ rowApprovalMeta(row).shortLabel }}</span>
                  </span>

                  <span
                    v-if="rowApproval(row)?.self_approved"
                    class="self-approved-tag"
                    title="提交人与初审项目经理为同一人（自审留痕）"
                  >
                    自审
                  </span>
                </div>

                <div v-if="rowApproval(row)" class="approval-subline">
                  <span
                    v-if="rowApproval(row)?.project_name"
                    class="approval-project-name muted"
                    :title="rowApproval(row)?.project_name"
                  >
                    {{ rowApproval(row)?.project_name }}
                  </span>
                </div>
              </div>
            </template>
          </el-table-column>

          <el-table-column :label="rows.some(hasMethodCounts) ? '核验结论' : 'AI 核验结论'" min-width="150">
            <template #default="{ row }">
              <div class="conclusion-cell" data-report-list-ai-col>
                <div class="conclusion-badges">
                  <span
                    v-for="badge in rowConclusionBadges(row)"
                    :key="badge.key"
                    class="swiss-chip"
                    :class="badge.chipClass"
                    :title="badge.reason"
                  >
                    <el-icon><component :is="badgeIcon(badge.tone, badge.key)" /></el-icon>
                    <span>{{ badge.label }}</span>
                  </span>
                </div>
                <span v-if="rowPointBrief(row)" class="conclusion-sub tabular-nums muted">
                  {{ rowPointBrief(row) }}
                </span>
              </div>
            </template>
          </el-table-column>

          <el-table-column
            v-if="authStore.isSharedWorkspace"
            label="操作人"
            width="100"
          >
            <template #default="{ row }">
              <span
                class="actor-cell-text"
                data-report-actor
                :title="formatActorTitle(row.actor) || undefined"
              >
                {{ formatActorLabel(row.actor) || '—' }}
              </span>
            </template>
          </el-table-column>

          <el-table-column label="创建时间" width="124">
            <template #default="{ row }">
              <span class="mono-text tabular-nums muted">{{ formatDateTime(row.created_at) }}</span>
            </template>
          </el-table-column>

          <el-table-column label="操作" fixed="right" width="196" align="right">
            <template #default="{ row }">
              <div class="report-row-actions">
                <el-button link size="small" type="primary" @click.stop="openReportRow(row)">
                  查看报告
                </el-button>
                <el-button
                  v-if="canReauditReportRow(row)"
                  link
                  size="small"
                  type="primary"
                  data-report-row-reaudit
                  title="用新规则重查原件"
                  @click.stop="openReauditRow(row)"
                >
                  复审
                </el-button>
                <el-button
                  v-if="rowDeleteState(row).canDelete"
                  link
                  size="small"
                  type="danger"
                  :icon="Delete"
                  :loading="deletingId === row.id"
                  :disabled="Boolean(deletingId)"
                  data-report-row-delete
                  @click.stop="onDeleteReportRow(row)"
                >
                  删除
                </el-button>
                <el-tooltip
                  v-else-if="rowDeleteState(row).blockReason"
                  :content="rowDeleteState(row).blockReason"
                  placement="top"
                >
                  <span
                    class="delete-blocked-hint muted"
                    data-report-delete-blocked
                    :title="rowDeleteState(row).blockReason"
                    @click.stop
                  >
                    <el-icon><Lock /></el-icon>
                    <span>不可删</span>
                  </span>
                </el-tooltip>
              </div>
            </template>
          </el-table-column>

          <template #empty>
            <el-empty :description="isFiltered ? '未找到匹配的审核批次' : '暂无审核报告'">
              <el-button v-if="isFiltered" size="small" @click="clearSearch">清空搜索</el-button>
              <el-button
                v-else
                type="primary"
                size="small"
                :icon="Plus"
                @click="router.push('/audits/new')"
              >
                新建审核
              </el-button>
            </el-empty>
          </template>
        </el-table>
      </div>

      <div class="pagination-bar">
        <el-pagination
          background
          layout="total, sizes, prev, pager, next"
          :total="total"
          :current-page="page"
          :page-size="pageSize"
          :page-sizes="LIST_PAGE_SIZES"
          @current-change="onPageChange"
          @size-change="onSizeChange"
        />
      </div>
    </div>
  </div>
</template>

<style scoped>
.reports-count {
  font-size: 13px;
}

.context-reaudit-link {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 32px;
  padding: 0 10px;
  border-radius: var(--radius-sm, 4px);
  border: 1px solid var(--brand-primary-border, #BAC8E8);
  background: var(--brand-primary-soft, #EBF0FA);
  color: var(--brand-primary, #284B9A);
  font-size: 12.5px;
  font-weight: 600;
  text-decoration: none;
  white-space: nowrap;
  transition: border-color 0.14s ease, color 0.14s ease;
}

.context-reaudit-link:hover {
  border-color: var(--brand-primary, #284B9A);
  color: var(--brand-primary-hover, #1F3C7D);
}

.report-row-actions {
  justify-content: flex-end;
}

.delete-blocked-hint {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  font-size: 12px;
  line-height: 1;
  cursor: default;
  user-select: none;
}

.search-toolbar {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  margin-bottom: 14px;
}

.report-search-input {
  width: 396px;
  max-width: 100%;
}

.table-scroll-wrap {
  width: 100%;
  overflow-x: auto;
}

.table-scroll-wrap :deep(.el-table__row) {
  cursor: pointer;
}

.report-title-btn {
  appearance: none;
  border: 0;
  background: transparent;
  padding: 2px 0;
  font: inherit;
  text-align: left;
  cursor: pointer;
  display: inline-flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 4px;
  max-width: 100%;
}

.report-title-main {
  font-size: 13.5px;
  font-weight: 560;
  color: var(--brand-primary, #284B9A);
  line-height: 1.4;
  word-break: break-word;
}

.report-title-btn:hover .report-title-main {
  text-decoration: underline;
}

.report-title-sub {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  font-size: 12px;
  line-height: 1.35;
}

.batch-mode-pill {
  display: inline-flex;
  align-items: center;
  padding: 0 6px;
  border-radius: 3px;
  font-size: 11px;
  line-height: 18px;
  color: var(--text-secondary, #3F3F46);
  background: var(--bg-subtle, #F0F2F5);
  border: 1px solid var(--border-light, #D8DCE3);
}

.stage-mode-pill {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  padding: 0 6px;
  border-radius: 3px;
  font-size: 11px;
  font-weight: 500;
  line-height: 18px;
  white-space: nowrap;
  color: var(--text-secondary, #3F3F46);
  background: var(--bg-subtle, #F0F2F5);
  border: 1px solid var(--border-light, #D8DCE3);
}
.stage-mode-pill.is-brand {
  color: var(--brand-primary, #284B9A);
  background: var(--brand-primary-soft, #EBF0FA);
  border-color: var(--brand-primary-border, #BAC8E8);
}
.stage-mode-pill.is-pass {
  color: var(--status-pass, #16653E);
  background: var(--status-pass-bg, #EAF6EF);
  border-color: var(--status-pass-bd, #B6DFC7);
}
.stage-pill-icon {
  font-size: 11px;
}

.batch-short-id {
  font-size: 11.5px;
  color: var(--text-secondary, #3F3F46);
}

.batch-archive-hint {
  font-size: 11.5px;
  word-break: break-all;
}

.conclusion-cell {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 4px;
}

.conclusion-badges {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 5px;
}

.conclusion-sub {
  font-size: 11.5px;
  line-height: 1.3;
}

.approval-chip-btn .swiss-chip {
  white-space: normal;
  text-align: left;
}

@media (max-width: 640px) {
  .report-search-input {
    flex: 1 1 200px;
    width: auto;
  }
  .pagination-bar {
    justify-content: flex-start;
  }
}

@media (forced-colors: active) {
  .swiss-chip,
  .batch-mode-pill,
  .stage-mode-pill {
    forced-color-adjust: none;
    border: 1px solid ButtonText;
  }
}
</style>
