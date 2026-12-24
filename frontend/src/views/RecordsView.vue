<script setup lang="ts">
import TraceNumber from '@/components/TraceNumber.vue'
import { DEFAULT_LIST_PAGE_SIZE, LIST_PAGE_SIZES, useListPage } from '@/utils/listPagination'
import ListPagination from '@/components/ListPagination.vue'
import TaskProgress from '@/components/TaskProgress.vue'
import { pollParse } from '@/utils/parseProgress'
import { computed, defineAsyncComponent, onBeforeUnmount, onMounted, reactive, ref, watch, type Component } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  ArrowDown,
  Box,
  CircleCheckFilled,
  CircleCloseFilled,
  CirclePlus,
  Clock,
  CollectionTag,
  CopyDocument,
  Cpu,
  Delete,
  Document,
  DocumentChecked,
  Filter,
  Finished,
  InfoFilled,
  Link,
  Loading,
  Lock,
  Refresh,
  RefreshLeft,
  RefreshRight,
  RemoveFilled,
  Search,
  Upload,
  View,
  WarnTriangleFilled,
  WarningFilled,
} from '@element-plus/icons-vue'
import { retryAudit } from '@/api/audits'
import { hasMethodCounts, hasPointReview, canRetryPoints, pointReviewComplete, pointReviewCounts, reviewLabel, reviewModeLabel, reviewUnitKind } from '@/utils/auditCoverage'
import { selectionIssue } from '@/utils/readability'
import { listApprovals } from '@/api/approvals'
import {
  listRecords,
  purgeRecord,
  restoreRecord,
  softDeleteRecord,
} from '@/api/records'
import { listRuleVersions, listTags } from '@/api/rules'
import { listModels } from '@/api/models'
import { ApiError, getErrorMessage as errMsg } from '@/api/http'
import { useViewport } from '@/composables/useViewport'
import { useAuthStore } from '@/stores/auth'
import type {
  ApprovalSummary,
  AuditSnapshotFileRef,
  ModelConfigItem,
  OperationRecordDetail,
  OperationRecordItem,
  RecordType,
  RuleVersionItem,
  TagItem,
  TaskStatus,
} from '@/api/types'
import {
  formatActorLabel,
  formatActorTitle,
  formatDateTime,
  isTerminalTaskStatus,
  PARSE_STATUS_META,
  RECORD_ACTION_META,
  RECORD_TYPE_LABEL,
  TASK_STATUS_META,
  VERDICT_META,
  VERSION_STATUS_META,
} from '@/utils/format'
import {
  buildLatestApprovalBySourceMap,
  getApprovalStatusMeta,
  formatUserRoleLabel,
  isApprovedApprovalStatus,
  type ApprovalBadgeMeta,
} from '@/utils/approval'
import type { AuditConclusionMeta } from '@/utils/batchTitle'
import { createIdempotencyKey } from '@/utils/idempotency'
import {
  APPROVAL_PURGE_LOCK_TOOLTIP,
  buildAuditSoftDeleteConfirmMessage,
  resolveAuditSoftDeleteState,
  type AuditSoftDeleteState,
} from '@/utils/reportDelete'
import {
  approvalBadgeIcon,
  buildAuditRowConclusionBadges,
  buildRowCountsSummary,
  effectiveRowRuleReviewState,
  formatPointReviewUnitSuffix,
  isRowPointReviewIncomplete,
  resolveRecordAuditDeleteState,
  swissToneIcon as conclusionBadgeIcon,
} from '@/utils/recordRowMeta'

const StorageCleanupDrawer = defineAsyncComponent(
  () => import('@/components/StorageCleanupDrawer.vue'),
)

type TabKey = 'audit' | 'all' | 'trash'

interface LinkRef {
  id: string
  title: string
  mode: string
  status: string
  is_deleted: boolean
  is_purged: boolean
}

const RETRYABLE_STATUSES = new Set<string>(['partial_success', 'failed', 'cancelled', 'interrupted'])
const SUMMARY_VERDICT_KEYS = ['pass', 'fail', 'missing', 'doubt', 'not_applicable', 'incomplete'] as const
const APPROVAL_ELIGIBLE_TYPES = new Set<string>(['audit', 'reaudit', 'retry', 'doc_review'])
const BATCH_AUDIT_TYPES = new Set<string>(['audit', 'reaudit', 'retry'])
const APPROVAL_LOCK_TOOLTIP = '该记录已进入审批流转或已产生签批留痕，受审计锁定保护不可删除'

const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()

function parseRouteTab(raw: unknown): TabKey {
  const val = Array.isArray(raw) ? raw[0] : raw
  if (val === 'all' || val === 'trash' || val === 'audit') return val
  return 'all'
}

const activeTab = ref<TabKey>(parseRouteTab(route.query.tab))
const isTrash = computed(() => activeTab.value === 'trash')
const showMoreFilters = ref(false)
const storageDrawerVisible = ref(false)

const loading = ref(false)
const rows = ref<OperationRecordItem[]>([])
const approvals = ref<ApprovalSummary[]>([])
const total = ref(0)

const auditApprovalMap = computed(() =>
  buildLatestApprovalBySourceMap(approvals.value, 'audit'),
)
const docApprovalMap = computed(() =>
  buildLatestApprovalBySourceMap(approvals.value, 'document'),
)

const importBatch = authStore.isAdmin && typeof route.query.batch_id === 'string' ? route.query.batch_id : ''
const query = reactive({
  q: importBatch,
  type: (importBatch ? 'change' : '') as RecordType | '',
  status: '' as TaskStatus | '',
  tag_id: '',
  version_id: '',
  model_id: '',
  page: 1,
  page_size: DEFAULT_LIST_PAGE_SIZE,
})
const dateRange = ref<[Date, Date] | null>(null)

const secondaryFilterCount = computed(() => {
  let n = 0
  if (query.tag_id) n += 1
  if (query.version_id) n += 1
  if (query.model_id) n += 1
  if (dateRange.value) n += 1
  return n
})

const hasAnyFilter = computed(
  () =>
    Boolean(query.q.trim() || query.type || query.status) || secondaryFilterCount.value > 0,
)

const typeOptions = Object.entries(RECORD_TYPE_LABEL).map(([value, label]) => ({ value, label }))
const statusOptions = Object.entries(TASK_STATUS_META).map(([value, meta]) => ({
  value,
  label: meta.label,
}))

const tags = ref<TagItem[]>([])
const versions = ref<RuleVersionItem[]>([])
const models = ref<ModelConfigItem[]>([])

// ---- Swiss icon + label status helpers (WCAG 1.4.1 & AI vs. Human Dual-Track Visual Isolation) ----
function taskStatusChip(
  status: string | undefined,
  recordType?: string,
  row?: OperationRecordItem,
): { label: string; cls: string; icon: Component } {
  const s = status ?? ''
  if (['completed', 'partial_success'].includes(s) && row?.table_state === 'pending') {
    return { label: '表格待核', cls: 'is-incomplete', icon: InfoFilled }
  }
  if (['completed', 'partial_success'].includes(s) && selectionIssue(row)) {
    return { label: selectionIssue(row), cls: 'is-incomplete', icon: InfoFilled }
  }
  const effectiveRuleState = effectiveRowRuleReviewState(row)
  if (s === 'completed' && recordType && BATCH_AUDIT_TYPES.has(recordType)
    && (row?.coverage_state !== 'complete' || effectiveRuleState !== 'complete')) {
    return { label: reviewLabel(row?.coverage_state, effectiveRuleState), cls: 'is-incomplete', icon: InfoFilled }
  }
  const isAiReview = Boolean(recordType && APPROVAL_ELIGIBLE_TYPES.has(recordType))
  const label =
    s === 'completed' && isAiReview
      ? (hasMethodCounts(row) ? '核验已完成' : 'AI 核验已完成')
      : (TASK_STATUS_META[s]?.label ?? (s || '—'))
  switch (s) {
    case 'completed':
      return { label, cls: 'is-neutral', icon: CircleCheckFilled }
    case 'partial_success':
      return { label, cls: 'is-missing', icon: WarningFilled }
    case 'failed':
      return { label, cls: 'is-fail', icon: CircleCloseFilled }
    case 'interrupted':
      return { label, cls: 'is-fail', icon: WarnTriangleFilled }
    case 'running':
      return { label, cls: 'is-brand', icon: Loading }
    case 'queued':
      return { label, cls: 'is-incomplete', icon: Clock }
    case 'cancelled':
      return { label, cls: 'is-neutral', icon: RemoveFilled }
    default:
      return { label, cls: 'is-neutral', icon: InfoFilled }
  }
}

function isApprovalEligibleRecord(
  record: Pick<OperationRecordItem, 'type'> | null | undefined,
): boolean {
  return Boolean(record?.type && APPROVAL_ELIGIBLE_TYPES.has(record.type))
}

function isBatchAuditRecord(
  record: Pick<OperationRecordItem, 'type'> | null | undefined,
): boolean {
  return Boolean(record?.type && BATCH_AUDIT_TYPES.has(record.type))
}

function rowConclusionPrimaryBadge(row: OperationRecordItem): AuditConclusionMeta | null {
  if (!isBatchAuditRecord(row) || !row.summary) return null
  return buildAuditRowConclusionBadges(row)[0] ?? null
}

const approvalUnavailable = ref(false)

function recordApproval(
  record: Pick<OperationRecordItem, 'id' | 'type' | 'audit_id'> | null | undefined,
): ApprovalSummary | undefined {
  if (!record || !isApprovalEligibleRecord(record)) return undefined
  if (record.type === 'doc_review') {
    return (
      (record.audit_id ? docApprovalMap.value.get(record.audit_id) : undefined) ??
      docApprovalMap.value.get(record.id)
    )
  }
  return (
    (record.audit_id ? auditApprovalMap.value.get(record.audit_id) : undefined) ??
    auditApprovalMap.value.get(record.id)
  )
}

function recordApprovalMeta(
  record: Pick<OperationRecordItem, 'id' | 'type' | 'audit_id' | 'status' | 'has_approval'> | null | undefined,
): ApprovalBadgeMeta | null {
  if (!record || !isApprovalEligibleRecord(record)) return null
  return getApprovalStatusMeta(recordApproval(record), { taskStatus: record.status, hasApproval: record.has_approval, unavailable: approvalUnavailable.value })
}

function isRecordApprovalLocked(
  record: Pick<OperationRecordItem, 'id' | 'type' | 'audit_id' | 'has_approval'> | null | undefined,
): boolean {
  return Boolean(record?.has_approval || recordApproval(record))
}

function auditRecordDeleteState(
  record: OperationRecordItem | OperationRecordDetail | null | undefined,
): AuditSoftDeleteState {
  if (!record || !isBatchAuditRecord(record)) {
    return resolveAuditSoftDeleteState({})
  }
  return resolveRecordAuditDeleteState(record, recordApproval(record))
}

function hasRowMoreMenu(row: OperationRecordItem): boolean {
  if (row.retention_reason) return false
  if (row.audit_id && !isChangeRecord(row)) return true
  if (recordApproval(row)) return true
  if (isBatchAuditRecord(row)) {
    const state = auditRecordDeleteState(row)
    return state.canDelete || Boolean(state.blockReason)
  }
  return true
}

function recordTypeLabel(type: string | undefined): string {
  const t = type ?? ''
  return RECORD_TYPE_LABEL[t] ?? (t || '—')
}

function rowCountsSubline(row: OperationRecordItem): string {
  return buildRowCountsSummary(row, { includeSourceArchives: true })
}

function isChangeRecord(record: Pick<OperationRecordItem, 'type'> | null | undefined): boolean {
  return record?.type === 'change'
}

const CHANGE_DETAIL_KEY_LABELS: Record<string, string> = {
  action: '变更动作',
  previous_role: '原角色',
  role: '新角色',
  manager_id: '审批经理 ID',
  previous_assignment: '原经理信息',
  note: '说明',
  batch_id: '导入批次',
  department_changed: '部门变更',
  row: '工作表行号',
  resource_type: '变更对象类型',
  target_type: '变更对象类型',
  resource_name: '对象名称',
  target_name: '对象名称',
  name: '对象名称',
  resource_id: '对象 ID',
  target_id: '对象 ID',
  summary: '变更说明',
  message: '变更说明',
  description: '变更说明',
  count: '影响数量',
  affected: '影响数量',
  changes: '变更明细',
  fields: '变更明细',
}

interface ChangeDetailEntry {
  key: string
  label: string
  value: string
  isMultiline: boolean
}

function formatChangeDetailValue(val: unknown): { text: string; isMultiline: boolean } {
  if (val === null || val === undefined || val === '') {
    return { text: '—', isMultiline: false }
  }
  if (typeof val === 'string') {
    return { text: val, isMultiline: val.includes('\n') || val.length > 60 }
  }
  if (typeof val === 'number' || typeof val === 'boolean') {
    return { text: String(val), isMultiline: false }
  }
  if (Array.isArray(val)) {
    if (val.length === 0) return { text: '—', isMultiline: false }
    const allPrimitive = val.every(
      (item) =>
        item === null ||
        item === undefined ||
        typeof item === 'string' ||
        typeof item === 'number' ||
        typeof item === 'boolean',
    )
    if (allPrimitive) {
      const joined = val.map((item) => (item == null ? '—' : String(item))).join('、')
      return { text: joined, isMultiline: joined.length > 60 }
    }
    try {
      return { text: JSON.stringify(val, null, 2), isMultiline: true }
    } catch {
      return { text: String(val), isMultiline: false }
    }
  }
  if (typeof val === 'object') {
    try {
      const entries = Object.entries(val as Record<string, unknown>)
      if (entries.length === 0) return { text: '—', isMultiline: false }
      return { text: JSON.stringify(val, null, 2), isMultiline: true }
    } catch {
      return { text: String(val), isMultiline: false }
    }
  }
  return { text: String(val), isMultiline: false }
}

function fileActionChip(action: string | undefined): { label: string; cls: string; icon: Component } {
  const a = action ?? ''
  const label = RECORD_ACTION_META[a]?.label ?? (a || '—')
  switch (a) {
    case 'created':
      return { label, cls: 'is-pass', icon: CirclePlus }
    case 'revised':
      return { label, cls: 'is-brand', icon: RefreshRight }
    case 'reused':
      return { label, cls: 'is-neutral', icon: Finished }
    case 'failed':
      return { label, cls: 'is-fail', icon: CircleCloseFilled }
    default:
      return { label, cls: 'is-neutral', icon: InfoFilled }
  }
}

function parseChip(status: string | undefined): { label: string; cls: string; icon: Component } | null {
  if (!status) return null
  const label = PARSE_STATUS_META[status]?.label ?? status
  if (status === 'parsed') return { label, cls: 'is-pass', icon: CircleCheckFilled }
  if (status === 'parsed_with_warning') return { label, cls: 'is-missing', icon: WarningFilled }
  if (status === 'raw_only') return { label, cls: 'is-incomplete', icon: Box }
  if (status === 'failed') return { label, cls: 'is-fail', icon: CircleCloseFilled }
  return { label, cls: 'is-neutral', icon: InfoFilled }
}

function versionStatusChip(status: string | undefined): { label: string; cls: string } | null {
  if (!status) return null
  const label = VERSION_STATUS_META[status]?.label ?? status
  if (status === 'published') return { label, cls: 'is-pass' }
  if (status === 'draft') return { label, cls: 'is-missing' }
  if (status === 'disabled') return { label, cls: 'is-fail' }
  return { label, cls: 'is-neutral' }
}

function isActive(status: string): boolean {
  return status === 'queued' || status === 'running'
}

async function loadFilterOptions(): Promise<void> {
  const [t, m] = await Promise.allSettled([listTags(), listModels()])
  if (t.status === 'fulfilled') tags.value = t.value
  if (m.status === 'fulfilled') models.value = m.value
}

let listReqSeq = 0
let tagReqSeq = 0

async function onTagChange(): Promise<void> {
  query.version_id = ''
  versions.value = []
  search()
  const tagId = query.tag_id
  const seq = ++tagReqSeq
  if (!tagId) return
  try {
    const list = await listRuleVersions(tagId)
    if (seq !== tagReqSeq || query.tag_id !== tagId) return
    versions.value = list
  } catch (e) {
    if (seq !== tagReqSeq || query.tag_id !== tagId) return
    ElMessage.error(errMsg(e, '加载规则版本失败'))
  }
}

async function load(): Promise<void> {
  const seq = ++listReqSeq
  loading.value = true
  try {
    const trash = activeTab.value === 'trash'
    const view = activeTab.value === 'audit' ? 'audit' : 'all'
    const [data, approvalItems] = await Promise.all([
      listRecords({
        view,
        deleted: trash,
        q: query.q.trim() || undefined,
        type: view === 'all' && query.type ? query.type : undefined,
        status: query.status || undefined,
        tag_id: query.tag_id || undefined,
        version_id: query.version_id || undefined,
        model_id: query.model_id || undefined,
        from: dateRange.value ? dateRange.value[0].toISOString() : undefined,
        to: dateRange.value ? dateRange.value[1].toISOString() : undefined,
        page: query.page,
        page_size: query.page_size,
      }),
      listApprovals().catch(() => null),
    ])
    if (seq !== listReqSeq) return
    const lastPage = Math.max(1, Math.ceil(data.total / query.page_size))
    if (query.page > lastPage) {
      query.page = lastPage
      void load()
      return
    }
    rows.value = data.items
    total.value = data.total
    approvalUnavailable.value = approvalItems === null
    approvals.value = approvalItems ?? []
  } catch (e) {
    if (seq !== listReqSeq) return
    ElMessage.error(errMsg(e, '加载记录失败'))
  } finally {
    if (seq === listReqSeq) loading.value = false
  }
}

function search(): void {
  query.page = 1
  void load()
}

function resetFilters(): void {
  query.q = ''
  query.type = ''
  query.status = ''
  query.tag_id = ''
  query.version_id = ''
  query.model_id = ''
  versions.value = []
  dateRange.value = null
  search()
}

watch(
  () => route.query.tab,
  (rawTab) => {
    const next = parseRouteTab(rawTab)
    if (activeTab.value !== next) {
      activeTab.value = next
      if (next === 'audit') query.type = ''
      search()
    }
  },
)

function onPageChange(p: number): void {
  query.page = p
  void load()
}

function onSizeChange(s: number): void {
  query.page_size = s
  query.page = 1
  void load()
}

// ---- navigation ----
function openReport(auditId: string): void {
  void router.push(`/audits/${encodeURIComponent(auditId)}`)
}

function openApproval(approvalId: string): void {
  if (!approvalId) return
  void router.push(`/approvals/${encodeURIComponent(approvalId)}`)
}

function openReaudit(auditId: string): void {
  void router.push({ path: '/reaudit', query: { parent_audit_id: auditId } })
}

function onRowCommand(cmd: string, row: OperationRecordItem): void {
  if (cmd === 'detail') void openDetail(row.id)
  else if (cmd === 'approval' && recordApproval(row)) openApproval(recordApproval(row)!.id)
  else if (cmd === 'reaudit' && row.audit_id && !isChangeRecord(row)) openReaudit(row.audit_id)
  else if (cmd === 'delete') void onSoftDelete(row)
}

function onTableRowClick(row: OperationRecordItem, _col: unknown, event: Event): void {
  const target = event.target
  if (target instanceof Element && target.closest('button, a, .el-dropdown')) return
  void openDetail(row.id)
}

// ---- direct quick retry with per-audit Idempotency-Key reuse ----
const retryKeys = new Map<string, string>()
const retryingAuditId = ref('')

function canQuickRetryRow(row: OperationRecordItem): boolean {
  if (row.fast_full_text || row.strict_full_text || row.reconcile_disagreements) return false
  if (hasPointReview(row) && (row.table_state === 'pending' || pointReviewComplete(row))) return false
  if (!isBatchAuditRecord(row) || !canRetryPoints(row.coverage_state, row.rule_review_state, row.total_segments, row.reviewed_segments)) return false
  return !row.deleted_at && Boolean(row.audit_id) && (RETRYABLE_STATUSES.has(row.status) || (!isActive(row.status) && isRowPointReviewIncomplete(row)))
}

function canQuickRetryDetail(d: OperationRecordDetail | null): boolean {
  if (!d || d.fast_full_text || d.strict_full_text || d.reconcile_disagreements || !isBatchAuditRecord(d) || d.deleted_at || !d.audit_id) return false
  if (hasPointReview(d) && (d.table_state === 'pending' || pointReviewComplete(d))) return false
  if (!canRetryPoints(d.coverage_state, d.rule_review_state, d.total_segments, d.reviewed_segments)) return false
  if (RETRYABLE_STATUSES.has(d.status)) return true
  return !isActive(d.status) && ((d.summary?.incomplete ?? 0) > 0 || isRowPointReviewIncomplete(d))
}

async function onQuickRetry(auditId: string): Promise<void> {
  if (!auditId || retryingAuditId.value) return
  let key = retryKeys.get(auditId)
  if (!key) {
    key = createIdempotencyKey()
    retryKeys.set(auditId, key)
  }
  retryingAuditId.value = auditId
  try {
    const res = await retryAudit(auditId, [], key)
    retryKeys.delete(auditId)
    if (res.idempotent_replay) {
      ElMessage.info('已复用已提交的重跑任务，正在跳转报告')
    } else {
      ElMessage.success('已发起未完成项重跑')
    }
    detailVisible.value = false
    openReport(res.audit_id)
  } catch (e) {
    if (
      e instanceof ApiError &&
      e.httpStatus >= 400 &&
      e.httpStatus < 500 &&
      e.httpStatus !== 408 &&
      e.httpStatus !== 429
    ) {
      retryKeys.delete(auditId)
    }
    ElMessage.error(errMsg(e, '发起重跑失败'))
  } finally {
    retryingAuditId.value = ''
  }
}

// ---- soft delete / restore / purge ----
const busyId = ref('')
const confirmOpen = ref(false)

async function onSoftDelete(row: OperationRecordItem | OperationRecordDetail): Promise<void> {
  if (confirmOpen.value || busyId.value) return
  const isAudit = isBatchAuditRecord(row)
  let confirmTitle = '移入回收站'
  let confirmMessage = `确定将「${row.title || row.id}」移入回收站？可在回收站中恢复。`

  if (isAudit) {
    const state = auditRecordDeleteState(row)
    if (!state.canDelete) {
      if (state.blockReason) ElMessage.warning(state.blockReason)
      return
    }
    const built = buildAuditSoftDeleteConfirmMessage(row.title || row.id, state.hasApprovalHistory)
    confirmTitle = built.title
    confirmMessage = built.message
  } else {
    if (isActive(row.status)) return
    if (row.retention_reason) {
      ElMessage.warning(row.retention_reason)
      return
    }
    if (isRecordApprovalLocked(row)) {
      ElMessage.warning(APPROVAL_LOCK_TOOLTIP)
      return
    }
  }

  confirmOpen.value = true
  try {
    await ElMessageBox.confirm(confirmMessage, confirmTitle, {
      type: 'warning',
      confirmButtonText: '移入回收站',
      cancelButtonText: '取消',
    })
  } catch {
    return
  } finally {
    confirmOpen.value = false
  }
  if (busyId.value) return
  busyId.value = row.id
  try {
    await softDeleteRecord(row.id)
    ElMessage.success('已移入回收站')
    if (detailVisible.value && detail.value?.id === row.id) detailVisible.value = false
    if (rows.value.length <= 1 && query.page > 1) query.page -= 1
    await load()
  } catch (e) {
    if (e instanceof ApiError && e.httpStatus === 409) {
      ElMessage.warning(
        e.message ||
          (!isAudit && isRecordApprovalLocked(row)
            ? APPROVAL_LOCK_TOOLTIP
            : '当前记录暂不可删除，已刷新状态'),
      )
      await load()
      if (detailVisible.value && detail.value?.id === row.id) {
        openDetail(row.id)
      }
    } else {
      ElMessage.error(errMsg(e, '移入回收站失败'))
    }
  } finally {
    busyId.value = ''
  }
}

async function onRestore(row: OperationRecordItem): Promise<void> {
  if (busyId.value) return
  busyId.value = row.id
  try {
    await restoreRecord(row.id)
    ElMessage.success('已恢复')
    if (rows.value.length <= 1 && query.page > 1) query.page -= 1
    await load()
  } catch (e) {
    ElMessage.error(errMsg(e, '恢复失败'))
  } finally {
    busyId.value = ''
  }
}

const PURGE_CONFIRM_TEXT = '确认删除'

async function onPurge(row: OperationRecordItem): Promise<void> {
  if (confirmOpen.value || busyId.value) return
  if (!isTerminalTaskStatus(row.status)) return
  if (row.retention_reason) {
    ElMessage.warning(row.retention_reason)
    return
  }
  if (isRecordApprovalLocked(row)) {
    ElMessage.warning(APPROVAL_PURGE_LOCK_TOOLTIP)
    return
  }
  const name = row.title || row.id
  confirmOpen.value = true
  try {
    await ElMessageBox.confirm(
      `「${name}」将被彻底物理删除，相关快照与报告数据无法恢复。` +
        (row.audit_id && !isChangeRecord(row)
          ? '已有的复审报告会保留，原审核记录将显示为“已彻底删除”。'
          : ''),
      '彻底删除（第 1 步 / 共 2 步）',
      { type: 'error', confirmButtonText: '继续', cancelButtonText: '取消' },
    )
    await ElMessageBox.prompt(
      `此操作不可撤销。请输入“${PURGE_CONFIRM_TEXT}”以彻底删除「${name}」。`,
      '彻底删除（第 2 步 / 共 2 步）',
      {
        type: 'error',
        confirmButtonText: '彻底删除',
        cancelButtonText: '取消',
        inputPlaceholder: PURGE_CONFIRM_TEXT,
        inputValidator: (v: string) => v.trim() === PURGE_CONFIRM_TEXT || `请输入“${PURGE_CONFIRM_TEXT}”`,
      },
    )
  } catch {
    return
  } finally {
    confirmOpen.value = false
  }
  if (busyId.value) return
  busyId.value = row.id
  try {
    await purgeRecord(row.id)
    ElMessage.success('已彻底删除')
    if (detailVisible.value && detail.value?.id === row.id) detailVisible.value = false
    if (rows.value.length <= 1 && query.page > 1) query.page -= 1
    await load()
  } catch (e) {
    if (e instanceof ApiError && e.httpStatus === 409) {
      ElMessage.warning(
        e.message ||
          (isRecordApprovalLocked(row)
            ? APPROVAL_PURGE_LOCK_TOOLTIP
            : '仅可彻底删除回收站内已结束且未锁定的记录'),
      )
      await load()
    } else {
      ElMessage.error(errMsg(e, '彻底删除失败'))
    }
  } finally {
    busyId.value = ''
  }
}

// ---- detail drawer & responsive viewport ----
const detailVisible = ref(false)
const detailLoading = ref(false)
const detail = ref<OperationRecordDetail | null>(null)
const progressOffline = ref(false)
const liveDetail = computed(() => detailVisible.value && detail.value &&
  ['queued', 'running'].includes(detail.value.status) ? detail.value.id : '')
let stopDetail: (() => void) | undefined
watch(detailVisible, visible => { if (!visible) stopDetail?.() })
watch(() => route.query.record_id, id => {
  if (typeof id === 'string' && id) void openDetail(id)
})

const isMobile = useViewport('(max-width: 768px)')

function openDetail(id: string): void {
  stopDetail?.()
  progressOffline.value = false
  detailVisible.value = true
  detailLoading.value = true
  detail.value = null
  stopDetail = pollParse(id, row => {
    const wasRunning = !!liveDetail.value
    detail.value = row
    if (liveDetail.value) return
    if (wasRunning) void load()
    return false
  }, offline => {
    progressOffline.value = offline
    detailLoading.value = false
  }, e => ElMessage.error(errMsg(e, '加载记录详情失败')))
}

function onDetailClosed(): void {
  if (detailVisible.value) return
  detailLoading.value = false
  if (route.query.record_id) void router.replace({ query: { ...route.query, record_id: undefined } })
}

function toLinkRefs(
  list:
    | Array<
        | string
        | {
            id: string
            title?: string
            mode?: string
            status?: string
            is_deleted?: boolean
            is_purged?: boolean
          }
      >
    | undefined,
): LinkRef[] {
  if (!Array.isArray(list)) return []
  return list
    .filter((x) => x !== null && x !== undefined)
    .map((x) =>
      typeof x === 'string'
        ? { id: x, title: '', mode: '', status: '', is_deleted: false, is_purged: false }
        : {
            id: String(x.id ?? ''),
            title: x.title ?? '',
            mode: x.mode ?? '',
            status: x.status ?? '',
            is_deleted: Boolean(x.is_deleted),
            is_purged: Boolean(x.is_purged),
          },
    )
    .filter((x) => x.id)
}

function snapshotFileName(file: AuditSnapshotFileRef): string {
  return file.display_filename || file.name || file.material_id || file.snapshot_file_id || file.id || '—'
}

const summaryEntries = computed(() => {
  const s = detail.value?.summary
  if (!s || Object.keys(s).length === 0) return []
  const verdictItems = SUMMARY_VERDICT_KEYS.map((key) => ({
    key,
    label: VERDICT_META[key]?.label ?? key,
    count: Number(s[key] ?? 0),
  }))
  const computedSum = verdictItems.reduce((acc, item) => acc + item.count, 0)
  const totalCount = typeof s.total === 'number' ? s.total : computedSum
  return [
    {
      key: 'total',
      label: '审核点总数',
      count: totalCount,
    },
    ...verdictItems,
  ]
})

const detailContracts = computed(() => detail.value?.contracts ?? [])
const detailMaterials = computed(() => detail.value?.materials ?? [])
const detailRuleVersions = computed(() => detail.value?.rule_versions ?? [])
const childAudits = computed(() => toLinkRefs(detail.value?.child_audits))
const relatedAudits = computed(() => toLinkRefs(detail.value?.related_audits))
const sourceUploads = computed(() => toLinkRefs(detail.value?.source_upload_operations))
const detailFiles = computed(() => detail.value?.files ?? [])

const detailRuleVersionsPage = useListPage(() => detailRuleVersions.value, [() => detail.value?.id])
const detailContractsPage = useListPage(() => detailContracts.value, [() => detail.value?.id])
const detailMaterialsPage = useListPage(() => detailMaterials.value, [() => detail.value?.id])
const childAuditsPage = useListPage(() => childAudits.value, [() => detail.value?.id])
const relatedAuditsPage = useListPage(() => relatedAudits.value, [() => detail.value?.id])
const sourceUploadsPage = useListPage(() => sourceUploads.value, [() => detail.value?.id])
const detailFilesPage = useListPage(() => detailFiles.value, [() => detail.value?.id])

const changeDetailEntries = computed<ChangeDetailEntry[]>(() => {
  const d = detail.value
  if (!d || !isChangeRecord(d)) return []
  const raw = d.details
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return []
  return Object.entries(raw)
    .filter(([, value]) => value !== undefined)
    .map(([key, value]) => {
      const labels: Record<string, string> = { assign: '指派项目经理', import_users: '批量导入人员', transfer_rules: '转入合同条款' }
      let display = value
      if (key === 'action' && typeof value === 'string') display = labels[value] || value
      if (key === 'target_type' && value === 'user') display = '人员账号'
      if (key === 'target_type' && value === 'version' && raw.action === 'transfer_rules') display = '规则版本'
      if (key === 'target_type' && value === 'dc_project') display = '维保项目'
      if (raw.target_type === 'contract_template') {
        if (key === 'target_type') display = '合同规则提示词模板'
        if (key === 'action' && typeof value === 'string') {
          const actions: Record<string, string> = { create: '新建', edit: '修改', restore_default: '恢复默认', delete: '删除' }
          display = actions[value] || value
        }
      }
      if (key === 'department_changed') display = value ? '是' : '否'
      if (['role', 'previous_role'].includes(key) && value) display = formatUserRoleLabel(String(value))
      const formatted = formatChangeDetailValue(display)
      return {
        key,
        label: CHANGE_DETAIL_KEY_LABELS[key] ?? key,
        value: formatted.text,
        isMultiline: formatted.isMultiline,
      }
    })
})

function openRelatedRecord(id: string): void {
  void openDetail(id)
}

onMounted(async () => {
  void loadFilterOptions()
  await load()
  const rid = route.query.record_id
  const recordId = Array.isArray(rid) ? rid[0] : rid
  if (typeof recordId === 'string' && recordId) void openDetail(recordId)
})

onBeforeUnmount(() => {
  stopDetail?.()
})
</script>

<template>
  <div class="page-container records-page">
    <div class="page-header">
      <div class="page-header-left">
        <h1>{{ activeTab === 'audit' ? '审核流水' : '记录管理' }}</h1>
        <p v-if="isTrash">记录可恢复。彻底删除后无法找回，需再次确认。</p>
      </div>
      <div class="page-header-actions">
        <el-button-group aria-label="记录视图切换">
          <el-button :type="activeTab === 'all' ? 'primary' : 'default'" @click="router.replace({ query: { tab: 'all' } })">全部操作流水</el-button>
          <el-button :type="isTrash ? 'primary' : 'default'" :icon="Delete" @click="router.replace({ query: { tab: 'trash' } })">回收站</el-button>
        </el-button-group>
        <span class="records-count-text tabular-nums muted">共 {{ total }} 条</span>
        <el-button :icon="Box" data-storage-cleanup-trigger @click="storageDrawerVisible = true">存储与清理预览</el-button>
        <el-button :icon="Refresh" :loading="loading" @click="load">刷新</el-button>
      </div>
    </div>

    <div class="surface-card">

      <!-- Primary Filter Bar + Progressive "更多筛选" Toggle -->
      <div class="filter-bar">
        <el-input
          v-model="query.q"
          :placeholder="authStore.isAdmin ? '标题 / 记录 ID / 文件名 / 导入批次' : '搜索标题 / 记录 ID / 文件名'"
          clearable
          style="width: 240px"
          :prefix-icon="Search"
          @keyup.enter="search"
          @clear="search"
        />
        <el-select
          v-if="activeTab !== 'audit'"
          v-model="query.type"
          placeholder="记录类型"
          clearable
          style="width: 136px"
          @change="search"
        >
          <el-option v-for="o in typeOptions" :key="o.value" :label="o.label" :value="o.value" />
        </el-select>
        <el-select
          v-model="query.status"
          placeholder="执行状态"
          clearable
          style="width: 132px"
          @change="search"
        >
          <el-option v-for="o in statusOptions" :key="o.value" :label="o.label" :value="o.value" />
        </el-select>

        <el-button type="primary" :icon="Search" @click="search">查询</el-button>
        <el-button v-if="hasAnyFilter" @click="resetFilters">重置</el-button>

        <button
          type="button"
          class="more-filter-toggle"
          :class="{ 'is-open': showMoreFilters || secondaryFilterCount > 0 }"
          :aria-expanded="showMoreFilters"
          @click="showMoreFilters = !showMoreFilters"
        >
          <el-icon><Filter /></el-icon>
          <span>更多筛选</span>
          <span v-if="secondaryFilterCount > 0" class="mono-text tabular-nums">
            ({{ secondaryFilterCount }})
          </span>
        </button>
      </div>

      <!-- Folded Secondary Filters (`tag_id`, `version_id`, `model_id`, `dateRange`) -->
      <div v-if="showMoreFilters" class="secondary-filter-bar">
        <el-select
          v-model="query.tag_id"
          placeholder="组件标签"
          clearable
          filterable
          style="width: 152px"
          @change="onTagChange"
        >
          <el-option v-for="t in tags" :key="t.id" :label="t.name" :value="t.id" />
        </el-select>
        <el-select
          v-model="query.version_id"
          placeholder="规则版本"
          clearable
          filterable
          :disabled="!query.tag_id"
          style="width: 156px"
          @change="search"
        >
          <el-option v-for="v in versions" :key="v.id" :label="v.name" :value="v.id" />
        </el-select>
        <el-select
          v-model="query.model_id"
          placeholder="审核模型"
          clearable
          filterable
          style="width: 156px"
          @change="search"
        >
          <el-option v-for="m in models" :key="m.id" :label="m.name" :value="m.id" />
        </el-select>
        <el-date-picker
          v-model="dateRange"
          type="datetimerange"
          range-separator="至"
          start-placeholder="开始时间"
          end-placeholder="结束时间"
          style="width: 336px"
          @change="search"
        />
      </div>

      <!-- Calm Swiss Table (1 Status Chip per Row, Clean Action Column) -->
      <el-table
        v-loading="loading"
        :data="rows"
        row-key="id"
        style="width: 100%"
        @row-click="onTableRowClick"
      >
        <el-table-column label="记录类型" width="110">
          <template #default="{ row }">
            <span class="plain-type-text" :data-record-type="row.type">{{ reviewModeLabel(row, recordTypeLabel(row.type)) }}</span>
          </template>
        </el-table-column>

        <el-table-column label="标题" min-width="190">
          <template #default="{ row }">
            <div class="record-title-cell">
              <el-tooltip :content="`记录 ID：${row.id}`" placement="top" :show-after="400">
                <el-link
                  type="primary"
                  :underline="false"
                  class="record-title-link"
                  @click.stop="openDetail(row.id)"
                >
                  {{ row.title || row.id }}
                </el-link>
              </el-tooltip>
              <span v-if="row.error_message" class="error-text" :title="row.error_message">{{ row.error_message }}</span>
              <span v-if="rowCountsSubline(row)" class="record-counts-subline tabular-nums muted">
                {{ rowCountsSubline(row) }}
              </span>
            </div>
          </template>
        </el-table-column>

        <el-table-column :label="query.type === 'change' ? '操作状态' : rows.some(hasMethodCounts) ? '核验状态' : 'AI 核验状态'" min-width="145">
          <template #default="{ row }">
            <div class="ai-status-cell" data-record-list-ai-col>
              <span
                v-if="rowConclusionPrimaryBadge(row)"
                class="swiss-chip"
                :class="rowConclusionPrimaryBadge(row)!.chipClass"
                :title="rowConclusionPrimaryBadge(row)!.reason"
              >
                <el-icon>
                  <component
                    :is="
                      conclusionBadgeIcon(
                        rowConclusionPrimaryBadge(row)!.tone,
                        rowConclusionPrimaryBadge(row)!.key,
                      )
                    "
                  />
                </el-icon>
                <span>{{ rowConclusionPrimaryBadge(row)!.label }}</span>
              </span>
              <span class="swiss-chip" :class="taskStatusChip(row.status, row.type, row).cls">
                <el-icon><component :is="taskStatusChip(row.status, row.type, row).icon" /></el-icon>
                <span>{{ taskStatusChip(row.status, row.type, row).label }}</span>
              </span>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="人工签批状态" min-width="165">
          <template #default="{ row }">
            <div class="approval-cell" data-record-list-approval-col>
              <span v-if="row.fast_full_text || row.strict_full_text || row.reconcile_disagreements" class="swiss-chip is-neutral">仅自检 · 不送审</span>
              <template v-else-if="isApprovalEligibleRecord(row) && recordApprovalMeta(row)">
                <div class="approval-badge-line">
                  <button
                    v-if="recordApproval(row)"
                    type="button"
                    class="approval-chip-btn"
                    :title="recordApprovalMeta(row)!.nextStep"
                    @click.stop="openApproval(recordApproval(row)!.id)"
                  >
                    <span
                      class="swiss-chip"
                      :class="[
                        recordApprovalMeta(row)!.chipClass,
                        { 'is-approved-conclusion': isApprovedApprovalStatus(recordApproval(row)?.status) },
                      ]"
                    >
                      <el-icon><component :is="approvalBadgeIcon(recordApprovalMeta(row)!)" /></el-icon>
                      <span>{{ recordApprovalMeta(row)!.label }}</span>
                    </span>
                  </button>
                  <span
                    v-else
                    class="swiss-chip"
                    :class="recordApprovalMeta(row)!.chipClass"
                    :title="recordApprovalMeta(row)!.nextStep"
                  >
                    <el-icon><component :is="approvalBadgeIcon(recordApprovalMeta(row)!)" /></el-icon>
                    <span>{{ recordApprovalMeta(row)!.label }}</span>
                  </span>

                  <span
                    v-if="recordApproval(row)?.self_approved"
                    class="self-approved-tag"
                    title="提交人与初审项目经理为同一人（自审留痕）"
                  >
                    自审
                  </span>
                </div>

                <div v-if="recordApproval(row)" class="approval-subline">
                  <span
                    v-if="recordApproval(row)?.project_name"
                    class="approval-project-name muted"
                    :title="recordApproval(row)?.project_name"
                  >
                    {{ recordApproval(row)?.project_name }}
                  </span>
                  <button
                    type="button"
                    class="approval-detail-link"
                    @click.stop="openApproval(recordApproval(row)!.id)"
                  >
                    审批详情 ›
                  </button>
                </div>
              </template>
              <span v-else class="muted">—</span>
            </div>
          </template>
        </el-table-column>

        <el-table-column
          v-if="authStore.isSharedWorkspace"
          label="操作人"
          width="90"
        >
          <template #default="{ row }">
            <span
              class="actor-cell-text"
              data-record-actor
              :title="formatActorTitle(row.actor) || undefined"
            >
              {{ formatActorLabel(row.actor) || '—' }}
            </span>
          </template>
        </el-table-column>

        <el-table-column :label="isTrash ? '移入时间' : '更新时间'" width="128">
          <template #default="{ row }">
            <span class="tabular-nums muted" :title="'创建于 ' + formatDateTime(row.created_at)">
              {{ formatDateTime(isTrash ? row.deleted_at : row.updated_at) }}
            </span>
          </template>
        </el-table-column>

        <el-table-column label="操作" :width="isTrash ? 188 : 176" fixed="right">
          <template #default="{ row }">
            <div class="row-actions" @click.stop>
              <template v-if="!isTrash">
                <el-button
                  v-if="row.audit_id && !isChangeRecord(row)"
                  link
                  size="small"
                  type="primary"
                  @click="openReport(row.audit_id)"
                >
                  打开报告
                </el-button>
                <el-button
                  v-else
                  link
                  size="small"
                  type="primary"
                  @click="openDetail(row.id)"
                >
                  查看详情
                </el-button>

                <el-button
                  v-if="canQuickRetryRow(row)"
                  link
                  size="small"
                  type="warning"
                  :loading="retryingAuditId === row.audit_id"
                  @click="onQuickRetry(row.audit_id!)"
                >
                  重跑未完成项
                </el-button>

                <el-tooltip v-if="row.retention_reason" :content="row.retention_reason" placement="top">
                  <span class="muted" data-retained-record><el-icon><Lock /></el-icon> 审计留痕</span>
                </el-tooltip>
                <template v-else>
                  <el-tooltip
                    v-if="isBatchAuditRecord(row) && !auditRecordDeleteState(row).canDelete && auditRecordDeleteState(row).blockReason"
                    :content="auditRecordDeleteState(row).blockReason"
                    placement="top"
                  >
                    <span
                      class="record-delete-blocked-hint muted"
                      data-record-delete-blocked-hint
                      :title="auditRecordDeleteState(row).blockReason"
                    >
                      <el-icon><Lock /></el-icon>
                    </span>
                  </el-tooltip>
                  <el-dropdown
                    v-if="hasRowMoreMenu(row)"
                    trigger="click"
                    @command="(cmd: string) => onRowCommand(cmd, row)"
                  >
                    <el-button link size="small" type="primary" class="more-action-link">
                      更多<el-icon class="el-icon--right"><ArrowDown /></el-icon>
                    </el-button>
                    <template #dropdown>
                      <el-dropdown-menu>
                        <el-dropdown-item
                          v-if="row.audit_id && !isChangeRecord(row)"
                          command="detail"
                          :icon="View"
                        >
                          查看记录详情
                        </el-dropdown-item>
                        <el-dropdown-item
                          v-if="recordApproval(row)"
                          command="approval"
                          :icon="DocumentChecked"
                        >
                          查看审批单
                        </el-dropdown-item>
                        <el-dropdown-item
                          v-if="row.audit_id && !isChangeRecord(row) && isTerminalTaskStatus(row.status)"
                          command="reaudit"
                          :icon="CopyDocument"
                        >
                          基于此报告复审
                        </el-dropdown-item>
                        <template v-if="isBatchAuditRecord(row)">
                          <el-dropdown-item
                            v-if="auditRecordDeleteState(row).canDelete"
                            command="delete"
                            :icon="Delete"
                            :disabled="Boolean(busyId)"
                            :divided="Boolean(row.audit_id && !isChangeRecord(row))"
                            data-record-delete-action
                          >
                            移入回收站
                          </el-dropdown-item>
                          <div
                            v-else-if="auditRecordDeleteState(row).blockReason"
                            class="dropdown-block-reason"
                            data-record-delete-blocked
                            :title="auditRecordDeleteState(row).blockReason"
                          >
                            <el-icon><Lock /></el-icon>
                            <span>不可删除：{{ auditRecordDeleteState(row).blockReason }}</span>
                          </div>
                        </template>
                        <el-tooltip
                          v-else
                          :disabled="!isRecordApprovalLocked(row)"
                          :content="APPROVAL_LOCK_TOOLTIP"
                          placement="left"
                        >
                          <span class="dropdown-lock-wrap">
                            <el-dropdown-item
                              command="delete"
                              :icon="isRecordApprovalLocked(row) ? Lock : Delete"
                              :disabled="
                                isRecordApprovalLocked(row) || isActive(row.status) || Boolean(busyId)
                              "
                              :divided="Boolean(row.audit_id && !isChangeRecord(row))"
                              data-record-delete-action
                            >
                              {{
                                isRecordApprovalLocked(row)
                                  ? '审批锁定不可删除'
                                  : isActive(row.status)
                                    ? '运行中不可删除'
                                    : '移入回收站'
                              }}
                            </el-dropdown-item>
                          </span>
                        </el-tooltip>
                      </el-dropdown-menu>
                    </template>
                  </el-dropdown>
                </template>
              </template>

              <template v-else>
                <el-button
                  link
                  size="small"
                  type="primary"
                  :icon="RefreshLeft"
                  :loading="busyId === row.id"
                  :disabled="Boolean(busyId)"
                  @click="onRestore(row)"
                >
                  恢复
                </el-button>
                <el-tooltip v-if="row.retention_reason" :content="row.retention_reason" placement="top">
                  <span class="muted" data-retained-record><el-icon><Lock /></el-icon> 审计留痕</span>
                </el-tooltip>
                <el-tooltip v-else
                  :disabled="!isRecordApprovalLocked(row) && isTerminalTaskStatus(row.status)"
                  :content="
                    isRecordApprovalLocked(row)
                      ? APPROVAL_PURGE_LOCK_TOOLTIP
                      : '仅已结束的记录可彻底删除'
                  "
                  placement="top"
                >
                  <span class="action-tooltip-wrap">
                    <el-button
                      link
                      size="small"
                      type="danger"
                      :icon="isRecordApprovalLocked(row) ? Lock : Delete"
                      :disabled="
                        isRecordApprovalLocked(row) ||
                        !isTerminalTaskStatus(row.status) ||
                        Boolean(busyId)
                      "
                      data-record-purge-action
                      @click="onPurge(row)"
                    >
                      {{ isRecordApprovalLocked(row) ? '审批锁定' : '彻底删除' }}
                    </el-button>
                  </span>
                </el-tooltip>
              </template>
            </div>
          </template>
        </el-table-column>

        <template #empty>
          <el-empty :description="isTrash ? '回收站为空' : '暂无匹配的记录'" />
        </template>
      </el-table>

      <div class="pagination-bar">
        <el-pagination
          background
          layout="total, sizes, prev, pager, next, jumper"
          :total="total"
          :current-page="query.page"
          :page-size="query.page_size"
          :page-sizes="LIST_PAGE_SIZES"
          @current-change="onPageChange"
          @size-change="onSizeChange"
        />
      </div>
    </div>

    <!-- Calm Swiss Detail Drawer -->
    <el-drawer
      v-model="detailVisible"
      title="操作记录详情"
      :size="isMobile ? '100%' : '700px'"
      class="records-detail-drawer"
      destroy-on-close
      @closed="onDetailClosed"
    >
      <div v-loading="detailLoading" class="detail-body">
        <template v-if="detail">
          <TaskProgress v-if="liveDetail" :task="detail" :disconnected="progressOffline" />
          <div
            v-if="
              (detail.audit_id && !isChangeRecord(detail)) ||
              recordApproval(detail) ||
              (!detail.deleted_at &&
                isBatchAuditRecord(detail) &&
                (auditRecordDeleteState(detail).canDelete ||
                  Boolean(auditRecordDeleteState(detail).blockReason)))
            "
            class="detail-cta"
          >
            <el-button
              v-if="detail.audit_id && !isChangeRecord(detail) && detail.type !== 'doc_review'"
              type="primary"
              :icon="Document"
              @click="openReport(detail.audit_id)"
            >
              打开审核报告
            </el-button>
            <el-button
              v-if="recordApproval(detail)"
              type="primary"
              plain
              :icon="DocumentChecked"
              @click="openApproval(recordApproval(detail)!.id)"
            >
              查看经理审批单
            </el-button>
            <el-button
              v-if="detail.audit_id && canQuickRetryDetail(detail)"
              type="warning"
              plain
              :icon="RefreshRight"
              :loading="retryingAuditId === detail.audit_id"
              @click="onQuickRetry(detail.audit_id)"
            >
              重跑未完成项
            </el-button>
            <el-button
              v-if="
                detail.audit_id &&
                detail.type !== 'doc_review' &&
                isTerminalTaskStatus(detail.status) &&
                !detail.deleted_at
              "
              :icon="CopyDocument"
              @click="openReaudit(detail.audit_id)"
            >
              基于此报告复审
            </el-button>
            <el-button
              v-if="!detail.deleted_at && isBatchAuditRecord(detail) && auditRecordDeleteState(detail).canDelete"
              type="danger"
              plain
              :icon="Delete"
              :loading="busyId === detail.id"
              :disabled="Boolean(busyId)"
              data-record-detail-delete
              @click="onSoftDelete(detail)"
            >
              移入回收站
            </el-button>
            <span
              v-else-if="!detail.deleted_at && isBatchAuditRecord(detail) && auditRecordDeleteState(detail).blockReason"
              class="swiss-chip is-neutral detail-delete-blocked"
              data-record-detail-delete-blocked
              :title="auditRecordDeleteState(detail).blockReason"
            >
              <el-icon><Lock /></el-icon>
              <span>不可删除：{{ auditRecordDeleteState(detail).blockReason }}</span>
            </span>
          </div>

          <!-- Basic Telemetry -->
          <div class="drawer-section-card">
            <div class="kv-grid">
              <div class="kv-cell is-full">
                <span class="kv-k">记录标题</span>
                <span class="kv-v strong">{{ detail.title || '—' }}</span>
              </div>
              <div class="kv-cell">
                <span class="kv-k">记录类型</span>
                <span class="kv-v">{{ reviewModeLabel(detail, recordTypeLabel(detail.type)) }}</span>
              </div>
              <div class="kv-cell">
                <span class="kv-k">{{ isChangeRecord(detail) ? '操作状态' : 'AI 执行状态' }}</span>
                <span class="kv-v">
                  <span class="swiss-chip" :class="taskStatusChip(detail.status, detail.type, detail).cls">
                    <el-icon><component :is="taskStatusChip(detail.status, detail.type, detail).icon" /></el-icon>
                    <span>{{ taskStatusChip(detail.status, detail.type, detail).label }}</span>
                  </span>
                </span>
              </div>
              <div v-if="hasPointReview(detail) && !liveDetail" class="kv-cell is-full">
                <span class="kv-k">材料核验</span>
                <span class="kv-v">逐段事实核验 {{ detail.reviewed_segments ?? 0 }} / {{ detail.total_segments ?? '待统计' }} 段 · {{ pointReviewCounts(detail) }}<template v-if="formatPointReviewUnitSuffix(detail)"> · {{ formatPointReviewUnitSuffix(detail) }}</template></span>
              </div>
              <div v-else-if="reviewUnitKind(detail) === 'unknown' && !liveDetail" class="kv-cell is-full">
                <span class="kv-k">材料核验</span>
                <span class="kv-v">核验粒度未识别，请结合原文核对</span>
              </div>
              <div v-if="!detail.fast_full_text && !detail.strict_full_text && !detail.reconcile_disagreements && isApprovalEligibleRecord(detail) && recordApprovalMeta(detail)" class="kv-cell is-full">
                <span class="kv-k">人工签批状态</span>
                <span class="kv-v">
                  <span class="swiss-chip" :class="recordApprovalMeta(detail)!.chipClass">
                    <el-icon><component :is="approvalBadgeIcon(recordApprovalMeta(detail)!)" /></el-icon>
                    <span>{{ recordApprovalMeta(detail)!.label }}</span>
                  </span>
                  <span v-if="recordApproval(detail)?.project_name" class="muted">
                    {{ recordApproval(detail)?.project_name }}
                  </span>
                  <el-link
                    v-if="recordApproval(detail)"
                    type="primary"
                    :underline="false"
                    @click="openApproval(recordApproval(detail)!.id)"
                  >
                    审批详情 ›
                  </el-link>
                </span>
              </div>
              <div
                class="kv-cell"
                :class="{ 'is-full': isChangeRecord(detail) && !authStore.isSharedWorkspace }"
              >
                <template v-if="isChangeRecord(detail)">
                  <span class="kv-k">记录 ID</span>
                  <span class="kv-v mono-text">{{ detail.id }}</span>
                </template>
                <TraceNumber v-else :value="detail.id" />
              </div>
              <div v-if="!isChangeRecord(detail)" class="kv-cell">
                <span class="kv-k">审核报告 ID</span>
                <span class="kv-v mono-text">{{ detail.audit_id || '—' }}</span>
              </div>
              <div
                v-if="authStore.isSharedWorkspace"
                class="kv-cell"
                :class="{ 'is-full': !isChangeRecord(detail) }"
                data-record-detail-actor
              >
                <span class="kv-k">操作人</span>
                <span class="kv-v" :title="formatActorTitle(detail.actor) || undefined">
                  {{ formatActorTitle(detail.actor) || '—' }}
                </span>
              </div>
              <div class="kv-cell">
                <span class="kv-k">创建时间</span>
                <span class="kv-v mono-text tabular-nums">{{ formatDateTime(detail.created_at) }}</span>
              </div>
              <div class="kv-cell">
                <span class="kv-k">更新时间</span>
                <span class="kv-v mono-text tabular-nums">{{ formatDateTime(detail.updated_at) }}</span>
              </div>
              <div v-if="detail.deleted_at" class="kv-cell is-full">
                <span class="kv-k">移入回收站</span>
                <span class="kv-v mono-text tabular-nums">{{ formatDateTime(detail.deleted_at) }}</span>
              </div>
              <div v-if="detail.parent_audit || detail.parent_audit_id" class="kv-cell is-full">
                <span class="kv-k">父审核记录</span>
                <span class="kv-v">
                  <template v-if="detail.parent_audit">
                    <span v-if="detail.parent_audit.is_purged" class="swiss-chip is-fail">
                      <el-icon><CircleCloseFilled /></el-icon>
                      <span>原审核记录已彻底删除</span>
                    </span>
                    <template v-else-if="detail.parent_audit.is_deleted">
                      <span class="swiss-chip is-missing">
                        <el-icon><WarningFilled /></el-icon>
                        <span>父记录在回收站</span>
                      </span>
                      <span class="muted">{{ detail.parent_audit.title || detail.parent_audit.id }}</span>
                    </template>
                    <el-link v-else type="primary" :underline="false" @click="openReport(detail.parent_audit.id)">
                      <el-icon class="mr4"><Link /></el-icon>
                      {{ detail.parent_audit.title || detail.parent_audit.id }}
                    </el-link>
                  </template>
                  <el-link
                    v-else-if="detail.parent_audit_id"
                    type="primary"
                    :underline="false"
                    @click="openReport(detail.parent_audit_id)"
                  >
                    <el-icon class="mr4"><Link /></el-icon>
                    {{ detail.parent_audit_id }}
                  </el-link>
                </span>
              </div>
              <div v-if="detail.error_message" class="kv-cell is-full">
                <span class="kv-k">异常信息</span>
                <span class="kv-v error-full">{{ detail.error_message }}</span>
              </div>
            </div>
          </div>

          <!-- Business Change Details -->
          <template v-if="isChangeRecord(detail)">
            <h3 class="section-title">变更详情</h3>
            <div class="drawer-section-card" data-change-details>
              <div v-if="changeDetailEntries.length" class="kv-grid">
                <div
                  v-for="item in changeDetailEntries"
                  :key="item.key"
                  class="kv-cell"
                  :class="{ 'is-full': item.isMultiline || changeDetailEntries.length === 1 }"
                  :data-change-detail-key="item.key"
                >
                  <span class="kv-k" :title="item.key">{{ item.label }}</span>
                  <pre v-if="item.isMultiline" class="kv-v change-detail-pre mono-text">{{ item.value }}</pre>
                  <span v-else class="kv-v">{{ item.value }}</span>
                </div>
              </div>
              <div v-else class="change-details-empty muted">无附加变更字段</div>
            </div>
          </template>

          <!-- Calm 1-Line Summary (Replaces 7-Box KPI Strip) -->
          <template v-if="summaryEntries.length">
            <h3 class="section-title">核验结论统计</h3>
            <div class="summary-inline-bar tabular-nums">
              <span
                v-for="(item, idx) in summaryEntries"
                :key="item.key"
                class="summary-inline-item"
                :class="{
                  'is-alert': (item.key === 'fail' || item.key === 'missing') && item.count > 0,
                  'is-brand': item.key === 'pass' && item.count > 0,
                }"
              >
                <span v-if="idx > 0" class="summary-dot" aria-hidden="true">·</span>
                <span class="summary-label">{{ item.label }}</span>
                <strong class="mono-text">{{ item.count }}</strong>
              </span>
            </div>
          </template>

          <!-- Model & Rule Versions -->
          <template v-if="detail.model || detailRuleVersions.length">
            <h3 class="section-title">模型与规则版本快照</h3>
            <div class="drawer-section-card">
              <div v-if="detail.model" class="stack-row">
                <span class="kv-k">审核模型</span>
                <div class="chip-wrap">
                  <span class="strong">{{ detail.model.name || detail.model.model_id || '—' }}</span>
                  <span v-if="detail.model.provider" class="swiss-chip is-neutral">
                    <el-icon><Cpu /></el-icon>
                    <span>{{ detail.model.provider }}</span>
                  </span>
                  <span v-if="detail.model.model_id && detail.model.name" class="mono-text muted">
                    {{ detail.model.model_id }}
                  </span>
                  <span v-if="detail.model.temperature != null" class="mono-text tabular-nums muted">
                    T={{ detail.model.temperature }}
                  </span>
                </div>
              </div>
              <div v-if="detailRuleVersions.length" class="stack-row">
                <span class="kv-k">规则版本</span>
                <div class="chip-wrap">
                  <span
                    v-for="(rv, idx) in detailRuleVersionsPage.rows"
                    :key="rv.version_id || rv.id || idx"
                    class="swiss-chip"
                    :class="versionStatusChip(rv.status)?.cls ?? 'is-neutral'"
                  >
                    <el-icon><CollectionTag /></el-icon>
                    <span>
                      {{ rv.tag_name ? `${rv.tag_name} · ` : '' }}{{ rv.name || rv.version_id || rv.id }}
                    </span>
                    <span v-if="versionStatusChip(rv.status)">
                      （{{ versionStatusChip(rv.status)?.label }}）
                    </span>
                  </span>
                </div>
                <ListPagination v-if="detailRuleVersionsPage.total > DEFAULT_LIST_PAGE_SIZE" v-model:page="detailRuleVersionsPage.page" v-model:size="detailRuleVersionsPage.size" :total="detailRuleVersionsPage.total" />
              </div>
            </div>
          </template>

          <!-- Contracts & Materials Snapshot -->
          <template v-if="detailContracts.length || detailMaterials.length">
            <h3 class="section-title">
              固化合同与材料清单
              <span class="mono-text tabular-nums muted">
                （合同 {{ detailContracts.length }} · 材料 {{ detailMaterials.length }}<template v-if="typeof detail.archive_count === 'number' && detail.archive_count > 0 && !(detail.source_archive_names && detail.source_archive_names.length)"> · 原包 {{ detail.archive_count }} 个</template>）
              </span>
            </h3>
            <div class="drawer-section-card">
              <div v-if="detailContracts.length" class="stack-row">
                <span class="kv-k tabular-nums">合同 ({{ detailContracts.length }})</span>
                <div class="chip-wrap">
                  <el-tooltip
                    v-for="(f, idx) in detailContractsPage.rows"
                    :key="f.snapshot_file_id || f.id || idx"
                    :disabled="!f.archive_path"
                    :content="f.archive_path"
                    placement="top"
                  >
                    <span class="file-chip is-contract">
                      <el-icon><DocumentChecked /></el-icon>
                      <span>{{ snapshotFileName(f) }}</span>
                      <span
                        v-if="parseChip(f.parse_status)"
                        class="file-chip-parse"
                        :class="parseChip(f.parse_status)?.cls"
                      >
                        · {{ parseChip(f.parse_status)?.label }}
                      </span>
                    </span>
                  </el-tooltip>
                </div>
                <ListPagination v-if="detailContractsPage.total > DEFAULT_LIST_PAGE_SIZE" v-model:page="detailContractsPage.page" v-model:size="detailContractsPage.size" :total="detailContractsPage.total" />
              </div>
              <div v-if="detailMaterials.length" class="stack-row">
                <span class="kv-k tabular-nums">材料 ({{ detailMaterials.length }})</span>
                <div class="chip-wrap">
                  <el-tooltip
                    v-for="(f, idx) in detailMaterialsPage.rows"
                    :key="f.snapshot_file_id || f.id || idx"
                    :disabled="!f.archive_path"
                    :content="f.archive_path"
                    placement="top"
                  >
                    <span class="file-chip">
                      <el-icon><Document /></el-icon>
                      <span>{{ snapshotFileName(f) }}</span>
                      <span
                        v-if="parseChip(f.parse_status)"
                        class="file-chip-parse"
                        :class="parseChip(f.parse_status)?.cls"
                      >
                        · {{ parseChip(f.parse_status)?.label }}
                      </span>
                    </span>
                  </el-tooltip>
                </div>
                <ListPagination v-if="detailMaterialsPage.total > DEFAULT_LIST_PAGE_SIZE" v-model:page="detailMaterialsPage.page" v-model:size="detailMaterialsPage.size" :total="detailMaterialsPage.total" />
              </div>
            </div>
          </template>

          <!-- Child Audits -->
          <template v-if="childAudits.length">
            <h3 class="section-title">
              关联子报告
              <span class="mono-text tabular-nums muted">（{{ childAudits.length }}）</span>
            </h3>
            <div class="link-card-list">
              <div v-for="c in childAuditsPage.rows" :key="c.id" class="link-card-row">
                <span v-if="c.mode" class="plain-type-tag">{{ recordTypeLabel(c.mode) }}</span>
                <span v-if="c.status" class="swiss-chip" :class="taskStatusChip(c.status).cls">
                  <el-icon><component :is="taskStatusChip(c.status).icon" /></el-icon>
                  <span>{{ taskStatusChip(c.status).label }}</span>
                </span>
                <template v-if="c.is_purged">
                  <span class="swiss-chip is-fail">
                    <el-icon><CircleCloseFilled /></el-icon>
                    <span>已彻底删除</span>
                  </span>
                  <span class="mono-text muted">{{ c.id }}</span>
                </template>
                <template v-else>
                  <span v-if="c.is_deleted" class="swiss-chip is-missing">
                    <el-icon><WarningFilled /></el-icon>
                    <span>回收站</span>
                  </span>
                  <el-link type="primary" :underline="false" @click="openReport(c.id)">
                    {{ c.title || c.id }}
                  </el-link>
                </template>
              </div>
            </div>
            <ListPagination v-if="childAuditsPage.total > DEFAULT_LIST_PAGE_SIZE" v-model:page="childAuditsPage.page" v-model:size="childAuditsPage.size" :total="childAuditsPage.total" />
          </template>

          <!-- File Processing Results (Upload / Reparse Operations) -->
          <template v-if="detailFiles.length">
            <h3 class="section-title">
              文件处理结果
              <span class="mono-text tabular-nums muted">（{{ detailFiles.length }}）</span>
            </h3>
            <el-table :data="detailFilesPage.rows" size="small" max-height="360">
              <el-table-column prop="name" label="文件名" min-width="150" show-overflow-tooltip />
              <el-table-column label="归档路径" min-width="170" show-overflow-tooltip>
                <template #default="{ row }">
                  <span class="mono-text muted">{{ row.archive_path || '—' }}</span>
                </template>
              </el-table-column>
              <el-table-column label="处理动作" width="112">
                <template #default="{ row }">
                  <span class="swiss-chip" :class="fileActionChip(row.action).cls">
                    <el-icon><component :is="fileActionChip(row.action).icon" /></el-icon>
                    <span>{{ fileActionChip(row.action).label }}</span>
                  </span>
                </template>
              </el-table-column>
              <el-table-column label="状态" width="118">
                <template #default="{ row }">
                  <span v-if="parseChip(row.status)" class="swiss-chip" :class="parseChip(row.status)?.cls">
                    <el-icon><component :is="parseChip(row.status)?.icon" /></el-icon>
                    <span>{{ parseChip(row.status)?.label }}</span>
                  </span>
                  <span v-else class="mono-text">{{ row.status || '—' }}</span>
                </template>
              </el-table-column>
              <el-table-column prop="message" label="说明" min-width="140" show-overflow-tooltip />
            </el-table>
            <ListPagination v-if="detailFilesPage.total > DEFAULT_LIST_PAGE_SIZE" v-model:page="detailFilesPage.page" v-model:size="detailFilesPage.size" :total="detailFilesPage.total" />
          </template>

          <!-- Related Audits -->
          <template v-if="relatedAudits.length">
            <h3 class="section-title">
              关联审核报告
              <span class="mono-text tabular-nums muted">（{{ relatedAudits.length }}）</span>
            </h3>
            <div class="link-card-list">
              <div v-for="a in relatedAuditsPage.rows" :key="a.id" class="link-card-row">
                <template v-if="a.is_purged">
                  <span class="swiss-chip is-fail">
                    <el-icon><CircleCloseFilled /></el-icon>
                    <span>已彻底删除</span>
                  </span>
                  <span class="mono-text muted">{{ a.id }}</span>
                </template>
                <template v-else>
                  <span v-if="a.is_deleted" class="swiss-chip is-missing">
                    <el-icon><WarningFilled /></el-icon>
                    <span>回收站</span>
                  </span>
                  <el-link type="primary" :underline="false" @click="openReport(a.id)">
                    <el-icon class="mr4"><Document /></el-icon>
                    {{ a.title || a.id }}
                  </el-link>
                </template>
              </div>
            </div>
            <ListPagination v-if="relatedAuditsPage.total > DEFAULT_LIST_PAGE_SIZE" v-model:page="relatedAuditsPage.page" v-model:size="relatedAuditsPage.size" :total="relatedAuditsPage.total" />
          </template>

          <!-- Source Upload Operations -->
          <template v-if="sourceUploads.length">
            <h3 class="section-title">
              来源上传操作
              <span class="mono-text tabular-nums muted">（{{ sourceUploads.length }}）</span>
            </h3>
            <div class="link-card-list">
              <div v-for="s in sourceUploadsPage.rows" :key="s.id" class="link-card-row">
                <template v-if="s.is_purged">
                  <span class="swiss-chip is-fail">
                    <el-icon><CircleCloseFilled /></el-icon>
                    <span>已彻底删除</span>
                  </span>
                  <span class="mono-text muted">{{ s.id }}</span>
                </template>
                <template v-else>
                  <span v-if="s.is_deleted" class="swiss-chip is-missing">
                    <el-icon><WarningFilled /></el-icon>
                    <span>回收站</span>
                  </span>
                  <el-link type="primary" :underline="false" @click="openRelatedRecord(s.id)">
                    <el-icon class="mr4"><Upload /></el-icon>
                    {{ s.title || s.id }}
                  </el-link>
                </template>
              </div>
            </div>
            <ListPagination v-if="sourceUploadsPage.total > DEFAULT_LIST_PAGE_SIZE" v-model:page="sourceUploadsPage.page" v-model:size="sourceUploadsPage.size" :total="sourceUploadsPage.total" />
          </template>
        </template>

        <p v-else-if="progressOffline" role="status">记录暂未同步，正在重连</p>
        <el-empty v-else-if="!detailLoading" description="未找到记录详情" />
      </div>
    </el-drawer>

    <StorageCleanupDrawer v-model="storageDrawerVisible" @cleaned="load" />
  </div>
</template>

<style scoped>
.records-count-text {
  font-size: 12.5px;
}

.record-title-cell {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 3px;
  min-width: 0;
}

.record-counts-subline {
  font-size: 11.5px;
  line-height: 1.35;
}

/* Progressive Secondary Filter Toggle */
.more-filter-toggle {
  appearance: none;
  border: 1px solid var(--border-light, #D8DCE3);
  background: var(--bg-surface, #FFFFFF);
  border-radius: 4px;
  height: 32px;
  padding: 0 10px;
  font-family: inherit;
  font-size: 12.5px;
  color: var(--text-secondary, #3F3F46);
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  gap: 5px;
}
.more-filter-toggle:hover {
  border-color: var(--border-strong, #B8BFC9);
  color: var(--text-primary, #18181B);
}
.more-filter-toggle.is-open {
  border-color: var(--brand-primary-border, #BAC8E8);
  background: var(--brand-primary-soft, #EBF0FA);
  color: var(--brand-primary, #284B9A);
  font-weight: 500;
}
.secondary-filter-bar {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  padding: 10px 12px;
  margin-bottom: 14px;
  border: 1px solid var(--border-light, #D8DCE3);
  border-radius: var(--radius-sm, 6px);
  background: var(--bg-subtle, #F0F2F5);
}

/* Calm Table Cells & Compact Action Column */
.plain-type-text {
  font-size: 13px;
  color: var(--text-secondary, #3F3F46);
}
.change-detail-pre {
  margin: 0;
  font-size: 12px;
  line-height: 1.5;
  white-space: pre-wrap;
  word-break: break-word;
  color: var(--text-primary, #18181B);
}
.change-details-empty {
  padding: 12px;
  font-size: 13px;
}
.plain-type-tag {
  font-size: 12px;
  color: var(--text-muted, #646973);
}
.record-title-link {
  font-weight: 550;
  max-width: 100%;
}
.row-actions {
  display: flex;
  gap: 12px;
}
.more-action-link {
  color: var(--text-secondary, #3F3F46);
}
.action-tooltip-wrap {
  display: inline-flex;
  align-items: center;
}
.dropdown-lock-wrap {
  display: block;
}
.record-delete-blocked-hint {
  display: inline-flex;
  align-items: center;
  font-size: 13px;
  cursor: default;
}
.dropdown-block-reason {
  display: flex;
  align-items: flex-start;
  gap: 5px;
  max-width: 240px;
  padding: 6px 14px;
  margin-top: 4px;
  border-top: 1px solid var(--border-light, #D8DCE3);
  font-size: 12px;
  line-height: 1.4;
  color: var(--text-muted, #646973);
  white-space: normal;
  word-break: break-word;
  cursor: default;
}
.detail-delete-blocked {
  white-space: normal;
  line-height: 1.4;
}

.ai-status-cell {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 4px;
}

.approval-project-name {
  max-width: 140px;
}

.approval-detail-link {
  appearance: none;
  border: 0;
  background: transparent;
  padding: 0;
  font: inherit;
  font-size: 11.5px;
  font-weight: 500;
  color: var(--brand-primary, #284B9A);
  cursor: pointer;
  white-space: nowrap;
}

.approval-detail-link:hover {
  text-decoration: underline;
}

.error-text {
  display: inline-block;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  vertical-align: middle;
  color: var(--status-fail, #B42B25);
}
.error-full {
  color: var(--status-fail, #B42B25);
  white-space: pre-wrap;
  word-break: break-all;
}
.strong {
  font-weight: 600;
  color: var(--text-primary, #18181B);
}
.mr4 {
  margin-right: 4px;
}

/* Detail Drawer */
.detail-body {
  min-height: 200px;
  max-width: 100%;
  min-width: 0;
}
.detail-cta {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 16px;
}
.detail-cta :deep(.el-button + .el-button) {
  margin-left: 0;
}
.drawer-section-card {
  border: 1px solid var(--border-light, #D8DCE3);
  border-radius: var(--radius-sm, 6px);
  background: var(--bg-surface, #FFFFFF);
  overflow: hidden;
}
.kv-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
}
.kv-cell {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 10px 12px;
  border-bottom: 1px solid var(--border-light, #D8DCE3);
  border-right: 1px solid var(--border-light, #D8DCE3);
}
.kv-cell:nth-child(2n) {
  border-right: none;
}
.kv-cell.is-full {
  grid-column: 1 / -1;
  border-right: none;
}
.kv-k {
  font-size: 12px;
  color: var(--text-muted, #646973);
  font-weight: 500;
}
.kv-v {
  font-size: 13px;
  color: var(--text-primary, #18181B);
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.stack-row {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  padding: 10px 12px;
  border-bottom: 1px solid var(--border-light, #D8DCE3);
}
.stack-row:last-child {
  border-bottom: none;
}
.stack-row .kv-k {
  flex: 0 0 88px;
  line-height: 22px;
}

/* Calm 1-Line Summary Bar in Drawer */
.summary-inline-bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px;
  padding: 10px 14px;
  border: 1px solid var(--border-light, #D8DCE3);
  border-radius: var(--radius-sm, 6px);
  background: var(--bg-subtle, #F0F2F5);
  font-size: 13px;
}
.summary-inline-item {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  color: var(--text-secondary, #3F3F46);
}
.summary-inline-item strong {
  color: var(--text-primary, #18181B);
  font-weight: 600;
}
.summary-inline-item.is-alert strong {
  color: var(--status-fail, #B42B25);
}
.summary-inline-item.is-brand strong {
  color: var(--brand-primary, #284B9A);
}
.summary-dot {
  color: var(--border-strong, #B8BFC9);
  margin: 0 4px;
}

.chip-wrap {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}
.file-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 3px 8px;
  border-radius: 4px;
  font-size: 12px;
  border: 1px solid var(--border-light, #D8DCE3);
  background: var(--bg-subtle, #F0F2F5);
  color: var(--text-primary, #18181B);
}
.file-chip.is-contract {
  border-color: var(--brand-primary-border, #BAC8E8);
  background: var(--brand-primary-soft, #EBF0FA);
  color: var(--brand-primary, #284B9A);
}
.file-chip-parse.is-pass {
  color: var(--status-pass, #16653E);
}
.file-chip-parse.is-missing {
  color: var(--status-missing, #925210);
}
.file-chip-parse.is-fail {
  color: var(--status-fail, #B42B25);
}

.section-title {
  margin: 18px 0 8px;
  font-size: 13.5px;
  font-weight: 600;
  color: var(--text-primary, #18181B);
  display: flex;
  align-items: center;
  gap: 4px;
}
.link-card-list {
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.link-card-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  padding: 8px 10px;
  border: 1px solid var(--border-light, #D8DCE3);
  border-radius: var(--radius-sm, 6px);
  background: var(--bg-subtle, #F0F2F5);
}

@media (max-width: 768px) {
  .kv-grid {
    grid-template-columns: 1fr;
  }
  .kv-cell {
    border-right: none;
    min-width: 0;
  }
  .kv-v {
    min-width: 0;
    overflow-wrap: anywhere;
    word-break: break-word;
  }
  .stack-row {
    flex-direction: column;
    gap: 6px;
  }
  .stack-row .kv-k {
    flex: none;
  }
  .file-chip {
    max-width: 100%;
    white-space: normal;
    word-break: break-word;
  }
}

:global(.records-detail-drawer) {
  max-width: 100vw !important;
}

@media (forced-colors: active) {
  .swiss-chip,
  .summary-inline-bar {
    forced-color-adjust: none;
    border: 1px solid ButtonText;
  }
}
</style>
