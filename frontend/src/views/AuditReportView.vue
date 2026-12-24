<script setup lang="ts">
import { GROUP_VALIDATION_LABELS } from '@/utils/modelDiagnostics'
import {
  SYSTEM_VERIFICATION_FAILURE_NOTICE,
  formatSynthesisDiagnosticCode,
  resolveSynthesisFailureDiagnostic,
  summarizeIncompleteCategories,
  type ResolvedSynthesisDiagnostic,
} from '@/utils/synthesisDiagnostics'
import AuditAppliedRulesPanel from '@/components/AuditAppliedRulesPanel.vue'
import AuditResumePanel from '@/components/AuditResumePanel.vue'
import TaskProgress from '@/components/TaskProgress.vue'
import AuditCoveragePanel from '@/components/AuditCoveragePanel.vue'
import AuditOriginalResult from '@/components/AuditOriginalResult.vue'
import {
  auditStageLabel,
  canRetryPoints,
  fullTextAction,
  hasMethodCounts,
  hasPointReview,
  hasSourceGap,
  isCrossFindingsFinal,
  isCrossMaterialBlocking,
  pointReviewComplete,
  resumeReviewNotice,
  reviewUnitKind,
  summaryOnly,
} from '@/utils/auditCoverage'
import {
  auditTableState,
  hasPendingTables,
  isArithmeticScoreMode,
  pendingTableBlockReason,
  pendingTableCount,
} from '@/utils/tableReview'
import { resolveEvidenceIndex, type ResolvedEvidenceIndexRule } from '@/utils/evidenceIndex'
import { formatCheckMethodLabel, hasFileConflict } from '@/utils/auditRules'
import {
  normalizeResultsVersion,
  shouldApplyLiveDetailResponse,
  shouldRefreshLiveDetail,
  summarizeLiveProgress,
} from '@/utils/liveAuditStream'
import { pollTaskRead, retryableProgressError } from '@/utils/parseProgress'
import { useListPage } from '@/utils/listPagination'
import ListPagination from '@/components/ListPagination.vue'
import {
  computed,
  defineAsyncComponent,
  nextTick,
  onBeforeUnmount,
  onMounted,
  reactive,
  ref,
  shallowRef,
  watch,
  type Component,
} from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  CircleCloseFilled,
  Close,
  Delete,
  Document,
  DocumentChecked,
  EditPen,
  Files,
  Lock,
  MoreFilled,
  QuestionFilled,
  Refresh,
  RefreshRight,
  Search,
} from '@element-plus/icons-vue'
import {
  cancelAudit,
  downloadAuditSnapshotFile,
  getAuditDetail,
  getAuditLineage,
  getAuditProgress,
  resumeAudit,
  retryAudit,
} from '@/api/audits'
import { softDeleteRecord } from '@/api/records'
import { ApiError, getErrorMessage as errMsg } from '@/api/http'
import { useViewport } from '@/composables/useViewport'
import { useAuthStore } from '@/stores/auth'
import type {
  ApprovalSourceResponse,
  AuditDetailResponse,
  AuditProgressResponse,
  AuditResultItem,
  AuditSnapshotFileRef,
  CitationItem,
  LineageItem,
} from '@/api/types'
import {
  SEVERITY_META,
  SEVERITY_OPTIONS,
  VERDICT_META,
  formatAuditMethod,
  formatSelectionCounts,
  isInternalRuleCode,
  isTerminalTaskStatus,
} from '@/utils/format'
import { resolveMaterialReadability, summarizeContractReadability } from '@/utils/readability'
import {
  getAuditConclusionBadges,
  getTaskRunBadgeMeta,
  resolveBatchDisplayTitle,
  type AuditConclusionMeta,
} from '@/utils/batchTitle'
import { getReviewStageMeta, type ReviewStage } from '@/utils/reviewStage'
import { startPoller } from '@/utils/polling'
import { createIdempotencyKey } from '@/utils/idempotency'
import { resolveFindingText } from '@/utils/findingBrief'
import type { OverviewFileMeta } from '@/utils/reportOverview'
import {
  buildAuditSoftDeleteConfirmMessage,
  resolveAuditSoftDeleteState,
} from '@/utils/reportDelete'
import {
  displayRuleTitle,
  formatCitationContextTitle,
  textSourceTag,
  verdictPill,
  visibleRuleCode,
} from '@/utils/ruleDisplay'
import {
  swissToneIcon,
} from '@/utils/recordRowMeta'
import type FileReviewDetailPanelType from '@/components/FileReviewDetailPanel.vue'
import ReportOverviewPanel from '@/components/ReportOverviewPanel.vue'
import ApprovalSourceCard from '@/components/approvals/ApprovalSourceCard.vue'
import type { OpenCitationContext } from '@/components/fileReviewTypes'
import '@/components/report/reportShared.css'
import FindingCard from '@/components/report/FindingCard.vue'
import SnapshotTextDrawer from '@/components/report/SnapshotTextDrawer.vue'
import type ReportDirectoryTableType from '@/components/report/ReportDirectoryTable.vue'
import ReportParamsCollapse from '@/components/report/ReportParamsCollapse.vue'
import {
  CONTRACT_ROOT_KEY,
  DELIVERY_ROOT_KEY,
  OVERVIEW_DIR_KEY,
  READBAR_ITEMS,
  buildBasisCitationsByFileId,
  buildCrossBridgeLeads,
  buildDirectoryNodes,
  buildFindingsByFileId,
  buildOverviewFileMetaById,
  buildPackageFiles,
  buildSnapshotIndexes,
  buildSpecialEntries,
  buildUnlinkedPackageFindings,
  canViewContractSnapshot,
  collectSourceArchiveNames,
  comparePackageFiles,
  isRawZipContainer,
  matchesVerifyFilter,
  withinDir,
  type CrossBridgeHopItem,
  type CrossBridgeLeadEntry,
  type DirectoryNode,
  type FileVerifyKey,
  type LinkedFinding,
  type PackageFileItem,
  type ReadabilityKey,
  type ResolvedResultEntry,
  type ResolvedSpecialEntry,
  type SnapshotExtended,
  type SnapshotRow,
  type ViewMode,
} from '@/components/report/reportPackageModel'

const AuditModelDiagnostics = defineAsyncComponent(
  () => import('@/components/AuditModelDiagnostics.vue'),
)
const AuditEvidenceIndexPanel = defineAsyncComponent(
  () => import('@/components/AuditEvidenceIndexPanel.vue'),
)
const TableScorePanel = defineAsyncComponent(
  () => import('@/components/TableScorePanel.vue'),
)
const FileReviewDetailPanel = defineAsyncComponent(
  () => import('@/components/FileReviewDetailPanel.vue'),
)
const ReportDirectoryPane = defineAsyncComponent(
  () => import('@/components/report/ReportDirectoryPane.vue'),
)
const ReportDirectoryTable = defineAsyncComponent(
  () => import('@/components/report/ReportDirectoryTable.vue'),
)

const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()

const auditId = computed(() => String(route.params.id ?? ''))
const combinedRequested = computed(() => readQueryParam(route.query.view) === 'combined')
// Keep existing ?view=directory links intact. The combined report already uses view.
const sectionParam = computed(() => (combinedRequested.value ? 'section' : 'view'))
const section = computed(() => readQueryParam(route.query[sectionParam.value]))
const loading = ref(false)
const loadError = ref('')
const detail = shallowRef<AuditDetailResponse | null>(null)
const combined = computed(() => detail.value?.combined === true)
const reconciliation = computed(() => detail.value?.reconcile_disagreements === true)
const fastReview = computed(() => detail.value?.fast_full_text === true)
const legacySelfCheck = computed(() => detail.value?.strict_full_text === true)
const standaloneReview = computed(
  () => !combined.value && !reconciliation.value && !fastReview.value && !legacySelfCheck.value,
)
const rerunIds = computed(() => new Set(detail.value?.rerun_point_ids ?? []))
const lineage = shallowRef<LineageItem[]>([])
const progress = shallowRef<AuditProgressResponse | null>(null)
const progressOffline = ref(false)
const reportOffline = ref(false)
const cancelling = ref(false)
const retrying = ref(false)
const deleting = ref(false)
const deleteConfirmOpen = ref(false)
const approvalSource = shallowRef<ApprovalSourceResponse | null>(null)
const approvalRefreshTick = ref(0)
const activeTab = ref<ViewMode>('snapshots')
const tabInitialized = ref(false)
const paramsCollapseOpen = ref(false)
const dirTreeInitializedForId = ref('')

const pkgFilter = reactive({
  dir: OVERVIEW_DIR_KEY,
  readability: 'all' as ReadabilityKey,
  verify: 'all' as FileVerifyKey,
  keyword: '',
})
const expandedDirs = shallowRef<Set<string>>(
  new Set<string>([OVERVIEW_DIR_KEY, DELIVERY_ROOT_KEY, CONTRACT_ROOT_KEY]),
)
const selectedPkgUid = ref('')
const showDirTreeInCheck = ref(false)

const isOverviewSelected = computed(
  () => pkgFilter.dir === OVERVIEW_DIR_KEY && !selectedPkgUid.value,
)
const isBatchOverviewActive = computed(
  () => activeTab.value === 'snapshots' && isOverviewSelected.value,
)
const isDirCheckMode = computed(
  () => activeTab.value === 'snapshots' && !isOverviewSelected.value,
)
const needDirectoryData = computed(
  () => isDirCheckMode.value || paramsCollapseOpen.value,
)

const resultSurface = ref<HTMLElement | null>(null)
const surfaceRef = ref<HTMLElement | null>(null)
const detailPanelRef = ref<InstanceType<typeof FileReviewDetailPanelType> | null>(null)
const directoryTableRef = ref<InstanceType<typeof ReportDirectoryTableType> | null>(null)
const snapshotDrawerRef = ref<InstanceType<typeof SnapshotTextDrawer> | null>(null)
const mobilePane = ref<'list' | 'detail'>('list')
const isMobile = useViewport('(max-width: 768px)')

const LIVE_DETAIL_MIN_INTERVAL_MS = 1500
let stopProgress: (() => void) | null = null
let retryKeyCache: { intent: string; key: string } | null = null
let reportEpoch = 0
let liveRefreshEpoch = 0
let pollSeq = 0
let displayedResultsVersion: number | null = null
let inFlightLiveTargetVersion: number | null = null
let pendingLiveTargetVersion: number | null = null
let lastLiveDetailRefreshAt = 0
let liveDetailThrottleTimer: ReturnType<typeof setTimeout> | null = null

function clearLiveDetailThrottle(): void {
  if (liveDetailThrottleTimer !== null) {
    clearTimeout(liveDetailThrottleTimer)
    liveDetailThrottleTimer = null
  }
  pendingLiveTargetVersion = null
}

function stopProgressPolling(): void {
  pollSeq++
  clearLiveDetailThrottle()
  if (stopProgress) {
    stopProgress()
    stopProgress = null
  }
}

function loadAll(id: string, options: { preserveWhileLoading?: boolean } = {}): void {
  if (!id) return
  stopProgressPolling()
  liveRefreshEpoch++
  inFlightLiveTargetVersion = null
  const epoch = reportEpoch
  const view = combinedRequested.value ? 'combined' : undefined
  const preserve = Boolean(options.preserveWhileLoading && detail.value?.id === id)
  if (!preserve) loading.value = true
  reportOffline.value = false
  loadError.value = ''
  stopProgress = pollTaskRead(
    () =>
      Promise.all([
        getAuditDetail(id, view),
        getAuditLineage(id).catch(() => [] as LineageItem[]),
      ]),
    ([d, l]) => {
      if (epoch !== reportEpoch || id !== auditId.value || Boolean(view) !== combinedRequested.value) {
        return false
      }
      loading.value = false
      progress.value = null
      detail.value = d
      lineage.value = l
      displayedResultsVersion = normalizeResultsVersion(d.results_version)
      inFlightLiveTargetVersion = null
      if (!tabInitialized.value) {
        showDirTreeInCheck.value = false
        tabInitialized.value = true
        applyRouteQuerySelection()
        if (isDirCheckMode.value) {
          initExpandedDirs()
          dirTreeInitializedForId.value = d.id
        }
      } else if (
        selectedPkgUid.value &&
        isDirCheckMode.value &&
        !packageFileByUid.value.has(selectedPkgUid.value)
      ) {
        selectedPkgUid.value = ''
        clearSelectedCheck()
      }
      if (!isTerminalTaskStatus(d.status)) startProgressPolling(id)
      return false
    },
    (offline) => {
      loading.value = false
      reportOffline.value = offline
    },
    (e) => {
      if (epoch !== reportEpoch) return
      loading.value = false
      if (preserve) {
        detail.value = null
      }
      loadError.value = errMsg(e, '加载审核报告失败')
      ElMessage.error(loadError.value)
    },
  )
}

function flushPendingLiveRefresh(id: string): void {
  const nextVersion = pendingLiveTargetVersion
  pendingLiveTargetVersion = null
  if (
    nextVersion !== null &&
    (inFlightLiveTargetVersion === null || nextVersion > inFlightLiveTargetVersion) &&
    shouldRefreshLiveDetail(displayedResultsVersion, nextVersion)
  ) {
    lastLiveDetailRefreshAt = Date.now()
    void silentRefreshLiveDetail(id, nextVersion)
  }
}

function scheduleLiveDetailRefresh(id: string, targetVersion: number): void {
  if (inFlightLiveTargetVersion !== null && targetVersion <= inFlightLiveTargetVersion) return
  if (pendingLiveTargetVersion === null || targetVersion > pendingLiveTargetVersion) {
    pendingLiveTargetVersion = targetVersion
  }
  const waitMs = LIVE_DETAIL_MIN_INTERVAL_MS - (Date.now() - lastLiveDetailRefreshAt)
  if (waitMs <= 0) {
    if (liveDetailThrottleTimer !== null) {
      clearTimeout(liveDetailThrottleTimer)
      liveDetailThrottleTimer = null
    }
    flushPendingLiveRefresh(id)
    return
  }
  if (liveDetailThrottleTimer !== null) return
  const epoch = reportEpoch
  const refreshEpoch = liveRefreshEpoch
  liveDetailThrottleTimer = setTimeout(() => {
    liveDetailThrottleTimer = null
    if (epoch !== reportEpoch || refreshEpoch !== liveRefreshEpoch || id !== auditId.value || !isLive.value) {
      pendingLiveTargetVersion = null
      return
    }
    flushPendingLiveRefresh(id)
  }, Math.max(50, waitMs))
}

async function silentRefreshLiveDetail(id: string, targetVersion: number): Promise<void> {
  if (inFlightLiveTargetVersion !== null && inFlightLiveTargetVersion >= targetVersion) return
  const epoch = reportEpoch
  const refreshEpoch = liveRefreshEpoch
  const view = combinedRequested.value ? 'combined' : undefined
  const viewKey = view ?? ''
  inFlightLiveTargetVersion = targetVersion
  try {
    const d = await getAuditDetail(id, view)
    if (refreshEpoch !== liveRefreshEpoch) return
    const responseVersion = normalizeResultsVersion(d.results_version)
    const terminal = isTerminalTaskStatus(d.status)
    const accepted = shouldApplyLiveDetailResponse({
      expectedAuditId: id,
      expectedView: viewKey,
      expectedEpoch: epoch,
      currentAuditId: auditId.value,
      currentView: combinedRequested.value ? 'combined' : '',
      currentEpoch: reportEpoch,
      displayedVersion: displayedResultsVersion,
      responseAuditId: d.id,
      responseVersion,
      forceTerminal: terminal,
    })
    if (!accepted) return
    detail.value = d
    if (responseVersion !== null) {
      displayedResultsVersion = responseVersion
    } else if (terminal) {
      displayedResultsVersion = targetVersion
    }
    if (terminal) {
      stopProgressPolling()
      progress.value = null
      void getAuditLineage(id)
        .then((l) => {
          if (epoch === reportEpoch && id === auditId.value) lineage.value = l
        })
        .catch(() => {})
    }
  } catch {
    // Keep previously displayed version intact so the next poll retries automatically.
  } finally {
    if (
      epoch === reportEpoch &&
      refreshEpoch === liveRefreshEpoch &&
      inFlightLiveTargetVersion === targetVersion
    ) {
      inFlightLiveTargetVersion = null
      if (
        pendingLiveTargetVersion !== null &&
        isLive.value &&
        shouldRefreshLiveDetail(displayedResultsVersion, pendingLiveTargetVersion)
      ) {
        scheduleLiveDetailRefresh(id, pendingLiveTargetVersion)
      }
    }
  }
}

function startProgressPolling(id: string): void {
  stopProgressPolling()
  progressOffline.value = false
  const seq = pollSeq
  stopProgress = startPoller({
    intervalMs: 2000,
    onTick: async () => {
      if (seq !== pollSeq || id !== auditId.value) return false
      let p: AuditProgressResponse
      try {
        p = await getAuditProgress(id)
      } catch (error) {
        if (seq !== pollSeq || id !== auditId.value) return false
        if (!retryableProgressError(error)) throw error
        progressOffline.value = true
        return 4000
      }
      if (seq !== pollSeq || id !== auditId.value) return false
      progressOffline.value = false
      if (isTerminalTaskStatus(p.status)) {
        clearLiveDetailThrottle()
        loadAll(id, { preserveWhileLoading: true })
        return false
      }
      progress.value = p
      if (detail.value && detail.value.status !== p.status) {
        detail.value = { ...detail.value, status: p.status }
      }
      const incomingVersion = normalizeResultsVersion(p.results_version)
      if (
        incomingVersion !== null &&
        shouldRefreshLiveDetail(displayedResultsVersion, incomingVersion)
      ) {
        scheduleLiveDetailRefresh(id, incomingVersion)
      }
      return p.poll_after_ms && p.poll_after_ms > 0 ? p.poll_after_ms : 2000
    },
    onError: (e) => {
      if (seq !== pollSeq || id !== auditId.value) return
      stopProgress = null
      ElMessage.warning(errMsg(e, '获取审核进度失败，请手动刷新'))
    },
  })
}

function resetState(): void {
  reportEpoch++
  liveRefreshEpoch++
  cancelling.value = false
  retrying.value = false
  deleting.value = false
  deleteConfirmOpen.value = false
  approvalSource.value = null
  stopProgressPolling()
  displayedResultsVersion = null
  inFlightLiveTargetVersion = null
  lastLiveDetailRefreshAt = 0
  retryKeyCache = null
  detail.value = null
  lineage.value = []
  progress.value = null
  selectedPointIds.value = []
  activeTab.value = 'snapshots'
  tabInitialized.value = false
  paramsCollapseOpen.value = false
  dirTreeInitializedForId.value = ''
  mobilePane.value = 'list'
  resetResultFilters()
  pkgFilter.dir = OVERVIEW_DIR_KEY
  pkgFilter.readability = 'all'
  pkgFilter.verify = 'all'
  pkgFilter.keyword = ''
  selectedPkgUid.value = ''
  showDirTreeInCheck.value = false
  clearSelectedCheck()
  expandedDirs.value = new Set<string>([OVERVIEW_DIR_KEY, DELIVERY_ROOT_KEY, CONTRACT_ROOT_KEY])
  snapshotDrawerRef.value?.reset()
}

const isLive = computed(() => {
  const s = detail.value?.status
  return s === 'queued' || s === 'running'
})

const reportDeleteState = computed(() => {
  const d = detail.value
  if (!d) return resolveAuditSoftDeleteState({})
  const legacyHasApproval = (d as AuditDetailResponse & { has_approval?: boolean }).has_approval
  return resolveAuditSoftDeleteState({
    operationId: d.operation_id,
    status: currentTaskStatus.value || d.status,
    canDelete: d.can_delete,
    deleteBlockReason: d.delete_block_reason,
    hasApproval: Boolean(approvalSource.value?.has_approval || legacyHasApproval),
    approval: approvalSource.value?.approval ?? null,
  })
})

async function onDeleteReport(): Promise<void> {
  const d = detail.value
  const state = reportDeleteState.value
  if (!d || !state.canDelete || !state.operationId) return
  if (deleteConfirmOpen.value || deleting.value) return
  const epoch = reportEpoch
  const displayTitle = batchTitleMeta.value.displayTitle || d.title || d.id
  const { title, message } = buildAuditSoftDeleteConfirmMessage(
    displayTitle,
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
  if (epoch !== reportEpoch || deleting.value || !reportDeleteState.value.canDelete) return
  deleting.value = true
  try {
    await softDeleteRecord(state.operationId)
    if (epoch !== reportEpoch) return
    ElMessage.success('已移入回收站，可在记录管理回收站中恢复')
    await router.replace({ name: 'audit-reports' })
  } catch (e) {
    if (epoch !== reportEpoch) return
    if (e instanceof ApiError && e.httpStatus === 409) {
      ElMessage.warning(e.message || '当前报告暂不可删除，已刷新状态')
      approvalRefreshTick.value += 1
      manualRefresh()
    } else {
      ElMessage.error(errMsg(e, '移入回收站失败'))
    }
  } finally {
    if (epoch === reportEpoch) deleting.value = false
  }
}

async function onCancel(): Promise<void> {
  const epoch = reportEpoch
  const id = auditId.value
  try {
    await ElMessageBox.confirm('确定取消该审核任务吗？已完成的审核点将保留。', '取消审核', {
      type: 'warning',
      confirmButtonText: '确定取消',
      cancelButtonText: '返回',
    })
  } catch {
    return
  }
  if (epoch !== reportEpoch || id !== auditId.value || !isLive.value) return
  cancelling.value = true
  try {
    await cancelAudit(id)
    if (epoch !== reportEpoch) return
    ElMessage.success('已提交取消请求')
    if (!stopProgress) startProgressPolling(id)
  } catch (e) {
    if (epoch === reportEpoch) ElMessage.error(errMsg(e, '取消审核失败'))
  } finally {
    if (epoch === reportEpoch) cancelling.value = false
  }
}

function manualRefresh(): void {
  snapshotDrawerRef.value?.clearCache()
  loadAll(auditId.value)
}

function switchReportView(): void {
  if (!detail.value?.can_combine || retrying.value) return
  const query = { ...route.query }
  delete query.view
  delete query.section
  if (!combined.value) query.view = 'combined'
  if (section.value) query[combined.value ? 'view' : 'section'] = section.value
  void router.push({ path: route.path, query })
}

function goBack(): void {
  const backState =
    typeof window !== 'undefined'
      ? (window.history.state as { back?: unknown } | null)?.back
      : undefined
  if (typeof backState === 'string' && backState.startsWith('/reports')) {
    router.back()
  } else {
    void router.push('/reports')
  }
}

function handleMoreCommand(cmd: string): void {
  if (cmd === 'refresh') manualRefresh()
  else if (cmd === 'retryIncomplete') retryIncomplete()
  else if (cmd === 'reaudit') goReaudit()
  else if (cmd === 'reauditMaterials') goNewMaterialReaudit()
}

// ---- Diagnostic & Formatting Helpers ----
function formatDiagnosticCode(code: string | null | undefined): string {
  return formatSynthesisDiagnosticCode(code, GROUP_VALIDATION_LABELS)
}

function formatOriginalDiagnostic(
  original: { diagnostic_code?: string; synthesis_section_error?: string } | null | undefined,
): string {
  if (!original) return ''
  const resolved = resolveSynthesisFailureDiagnostic(original, GROUP_VALIDATION_LABELS)
  return [resolved.diagnosticLabel, resolved.distinctSectionErrorLabel].filter(Boolean).join(' · ')
}

function resolveResultDiagnostic(row: AuditResultItem): ResolvedSynthesisDiagnostic | null {
  if (
    row.verdict !== 'incomplete' &&
    !pointNeedsRetry(row) &&
    !(row.diagnostic_code ?? '').trim() &&
    !(row.synthesis_section_error ?? '').trim()
  ) {
    return null
  }
  return resolveSynthesisFailureDiagnostic(
    {
      diagnostic_code: row.diagnostic_code,
      synthesis_section_error: row.synthesis_section_error,
      synthesis_incomplete: row.synthesis_incomplete,
    },
    GROUP_VALIDATION_LABELS,
  )
}

function severityLabel(severity: string | undefined): string {
  return severity ? (SEVERITY_META[severity]?.label ?? severity) : '—'
}

function textSourceLabel(source: string | undefined): string {
  return textSourceTag(source, { includeModel: true })
}

// ---- Coverage, Progress & Summary Metrics ----
const currentTaskStatus = computed(() => progress.value?.status ?? detail.value?.status ?? '')
const effectivePointStates = computed(() => progress.value?.point_states ?? detail.value?.point_states ?? null)
const liveStageSummary = computed(() => {
  const d = detail.value
  if (!d) return null
  return summarizeLiveProgress({
    totalPoints: d.points?.length || progress.value?.total_points || 0,
    results: d.results,
    progress: progress.value,
    detail: d,
  })
})
const resultsIncompleteSummary = computed(() =>
  summarizeIncompleteCategories(
    results.value
      .filter((row) => row.verdict === 'incomplete' || pointNeedsRetry(row))
      .map((row) => ({
        diagnosticCode: row.diagnostic_code,
        synthesisSectionError: row.synthesis_section_error,
      })),
    GROUP_VALIDATION_LABELS,
  ),
)
const coverage = computed(() => detail.value?.coverage)
const methodAware = computed(
  () =>
    hasMethodCounts(coverage.value) ||
    hasMethodCounts(coverage.value?.rule_review) ||
    !!detail.value?.table_review?.score_mode ||
    !!detail.value?.results?.some((row) => row.check_method || row.file_checks),
)
const tableState = computed(() => auditTableState(detail.value))
const hasPendingTableGap = computed(() => hasPendingTables(detail.value?.table_review, tableState.value))
const effectiveTableState = computed(() => (hasPendingTableGap.value ? 'pending' : tableState.value))
const pendingTableSubmitBlockReason = computed(() => {
  if (isLive.value) return ''
  const tableReason = pendingTableBlockReason(detail.value?.table_review, tableState.value)
  if (tableReason) return tableReason
  if (isCrossMaterialBlocking(coverage.value)) {
    return '跨材料关系核验尚未完成，暂不可提交审批，请先补审或等待跨材料核验完成。'
  }
  if (detail.value?.summary?.synthesis_incomplete === true) {
    return '跨材料综合尚未完成，暂不可提交审批，请先补审或等待综合完成后再送审。'
  }
  return ''
})
const isHistoricalAttempt = computed(() =>
  Boolean(detail.value?.current_attempt_id && detail.value.current_attempt_id !== detail.value.id),
)
const canResumeInPlace = computed(() =>
  Boolean(
    detail.value?.can_resume_in_place &&
      !isHistoricalAttempt.value &&
      standaloneReview.value &&
      !combined.value &&
      !isLive.value,
  ),
)
const suppressLegacyResumeEntry = computed(
  () => canResumeInPlace.value || isHistoricalAttempt.value || Boolean(detail.value?.resume_block_reason),
)
const effectivePendingTables = computed(() => {
  const explicit = detail.value?.pending_tables
  if (typeof explicit === 'number' && Number.isInteger(explicit) && explicit >= 0) {
    return Math.max(explicit, pendingTableCount(detail.value?.table_review))
  }
  return detail.value?.table_review ? pendingTableCount(detail.value.table_review) : null
})
const modelDisplayLabel = computed(() => detail.value?.model?.name || detail.value?.model?.model_id || '')
const evidenceIndex = computed(() =>
  resolveEvidenceIndex(
    detail.value?.evidence_index,
    detail.value?.points,
    detail.value?.results,
    detail.value?.materials,
  ),
)
function pointEvidenceIndex(pointId?: string): ResolvedEvidenceIndexRule | undefined {
  if (evidenceIndex.value.state !== 'v1' || !pointId) return undefined
  return evidenceIndex.value.rulesByPointId.get(pointId)
}
const perPointReview = computed(
  () => legacySelfCheck.value || (!fastReview.value && hasPointReview(coverage.value?.rule_review)),
)
const showModelDiagnostics = computed(() => {
  const current = detail.value
  if (!current?.operation_id) return false
  return (
    ['failed', 'partial_success', 'interrupted'].includes(current.status) ||
    current.table_review?.state === 'pending' ||
    (current.model_issues?.length ?? 0) > 0 ||
    (current.model_retries ?? 0) > 0
  )
})
const modelDiagnosticsDefaultOpen = computed(() => {
  const current = detail.value
  if (!current) return false
  return (
    ['failed', 'partial_success', 'interrupted'].includes(current.status) ||
    current.table_review?.state === 'pending'
  )
})
const pointReviewIncomplete = computed(() => {
  const rules = coverage.value?.rule_review
  if (hasSourceGap(coverage.value)) return true
  if (reviewUnitKind(rules) === 'unknown') return true
  if (detail.value?.results?.some(sectionReviewIncomplete)) return true
  return perPointReview.value && !fastReview.value && !pointReviewComplete(rules)
})
const effectiveRuleReviewState = computed(() => {
  const state = coverage.value?.rule_review?.state
  return state === 'complete' && pointReviewIncomplete.value ? 'incomplete' : state
})
const crossFindingsFinal = computed(() =>
  isCrossFindingsFinal(detail.value, progress.value, {
    isLive: isLive.value,
    hasPendingTables: hasPendingTableGap.value,
  }),
)
const findingProgress = computed(() => {
  const d = detail.value
  if (!d) return ''
  if (isLive.value) return '核验中'
  if (!crossFindingsFinal.value || pointReviewIncomplete.value) return '未核完'
  return ''
})
function findingCount(count = 0): string {
  if (!findingProgress.value) return String(count)
  return count ? `已列 ${count}，${findingProgress.value}` : findingProgress.value
}
const crossTabCountLabel = computed<string>(() => {
  const confirmed = detail.value?.cross_findings?.length ?? 0
  const leads = crossBridgeLeads.value.length
  if (findingProgress.value) {
    if (confirmed > 0 && leads > 0) return `已列 ${confirmed} · 线索 ${leads}，${findingProgress.value}`
    if (confirmed > 0) return `已列 ${confirmed}，${findingProgress.value}`
    if (leads > 0) return `待核线索 ${leads}，${findingProgress.value}`
    return findingProgress.value
  }
  if (confirmed > 0 && leads > 0) return `已确认 ${confirmed} · 待核线索 ${leads}`
  if (confirmed > 0) return String(confirmed)
  if (leads > 0) return `待核线索 ${leads}`
  return '0'
})
const taskRunBadge = computed(() =>
  getTaskRunBadgeMeta(
    currentTaskStatus.value,
    coverage.value?.state,
    effectiveRuleReviewState.value,
    effectiveTableState.value,
    methodAware.value,
  ),
)
const reviewStageMeta = computed(() => getReviewStageMeta(detail.value?.review_stage))

function reviewStageIcon(stage: ReviewStage): Component {
  if (stage === 'pre_signature') return EditPen
  if (stage === 'post_signature') return DocumentChecked
  return Document
}

function goAudit(id: string): void {
  if (id && id !== auditId.value) void router.push(`/audits/${id}`)
}

const results = computed<AuditResultItem[]>(() => detail.value?.results ?? [])

const pointsById = computed(() => {
  const m = new Map<string, NonNullable<AuditDetailResponse['points']>[number]>()
  for (const p of detail.value?.points ?? []) {
    if (p.id) m.set(p.id, p)
  }
  return m
})

const resultsByPointId = computed(() => {
  const m = new Map<string, AuditResultItem>()
  for (const r of detail.value?.results ?? []) {
    if (r.point_id) m.set(r.point_id, r)
  }
  return m
})

function kpiValue(key: string): number {
  const v = detail.value?.summary?.[key]
  if (typeof v === 'number') return v
  if (key === 'total') return results.value.length
  return results.value.filter((r) => r.verdict === key).length
}

const summaryRecord = computed<Record<string, number>>(() => ({
  total: kpiValue('total'),
  pass: kpiValue('pass'),
  fail: kpiValue('fail'),
  missing: kpiValue('missing'),
  doubt: kpiValue('doubt'),
  not_applicable: kpiValue('not_applicable'),
  incomplete: kpiValue('incomplete'),
}))

// ---- Retry & Re-Audit ----
const selectedPointIds = ref<string[]>([])
const canContinueReview = computed(
  () =>
    (legacySelfCheck.value || fastReview.value) &&
    detail.value?.can_strict_review === true &&
    !combined.value &&
    !isLive.value,
)
const canReconcile = computed(
  () =>
    detail.value?.can_reconcile === true &&
    !combined.value &&
    !fastReview.value &&
    !legacySelfCheck.value &&
    !isLive.value,
)
const uniformLabels = { support: '支持', conflict: '冲突', uncertain: '待核', unrelated: '无关' }
const uniformCount = computed(() =>
  fastReview.value &&
  reviewUnitKind(coverage.value?.rule_review) === 'unit' &&
  (coverage.value?.rule_review?.total_units ?? 0) > 0
    ? results.value.filter((row) => row.uniform_check).length
    : 0,
)
const comparisonCount = computed(() => results.value.filter((result) => result.original_result).length)
const allowPointRetry = computed(
  () =>
    standaloneReview.value &&
    !isLive.value &&
    !isHistoricalAttempt.value &&
    !(perPointReview.value && coverage.value?.table_state === 'pending') &&
    canRetryPoints(
      coverage.value?.state,
      coverage.value?.rule_review?.state,
      coverage.value?.total_segments,
      coverage.value?.reviewed_segments,
    ),
)
const canResumeFullText = computed(() => {
  if (!detail.value || isLive.value || !standaloneReview.value) return false
  const c = coverage.value
  if (!c || c.state === 'legacy' || c.total_segments == null) return true
  if (c.table_state === 'pending' && !detail.value.table_review?.tables.some((t) => t.legacy)) return true
  return (
    c.total_segments > 0 &&
    (summaryOnly(c.state, c.rule_review?.state) || (c.reviewed_segments ?? 0) < c.total_segments)
  )
})

function sectionReviewIncomplete(row: AuditResultItem): boolean {
  const total = row.synthesis_sections
  if (total == null) return false
  return (
    !Number.isInteger(total) ||
    total <= 0 ||
    row.synthesis_sections_done !== total ||
    row.synthesis_incomplete === true ||
    row.verdict === 'incomplete'
  )
}

function pointNeedsRetry(row: AuditResultItem): boolean {
  return row.verdict === 'incomplete' || row.synthesis_incomplete === true || sectionReviewIncomplete(row)
}

const needsRetry = computed(() => {
  const s = detail.value?.status
  return (
    results.value.some(pointNeedsRetry) ||
    pointReviewIncomplete.value ||
    (s === 'partial_success' && (!perPointReview.value || !pointReviewComplete(coverage.value?.rule_review))) ||
    s === 'cancelled' ||
    s === 'interrupted' ||
    s === 'failed'
  )
})

async function confirmRetryAction(
  message: string,
  title: string,
  confirmButtonText: string,
  mode: keyof typeof retryModes,
  allowed: boolean,
): Promise<void> {
  const report = detail.value
  if (!report || retrying.value || !allowed) return
  const epoch = reportEpoch
  try {
    await ElMessageBox.confirm(message, title, {
      type: 'warning',
      confirmButtonText,
      cancelButtonText: '取消',
    })
  } catch {
    return
  }
  if (epoch === reportEpoch && detail.value === report) await doRetry(mode)
}

function confirmResumeInPlace(): Promise<void> {
  const model = modelDisplayLabel.value
  return confirmRetryAction(
    `系统会保留已核实的结果。未完成的项目和依据有变化的项目会按原配置调用模型${model ? '「' + model + '」' : ''}，可能产生模型费用。原报告快照完整保留，不会自动送审。`,
    '继续完成剩余项',
    '确认调用原模型',
    'resume',
    canResumeInPlace.value,
  )
}

function confirmFullText(): Promise<void> {
  const c = coverage.value
  const scope =
    !c?.reviewed_segments || c.state === 'legacy'
      ? '将从头分段核验原报告快照'
      : '将复用原快照中已通过校验的逐段记录，若有遗漏则先补审'
  const model = modelDisplayLabel.value
  return confirmRetryAction(
    `${scope}，再核对全部审核点。系统会为每个模型审核点分批向配置的模型${model ? '「' + model + '」' : ''}发送材料与合同的全部可读原文。审核点和正文越多，耗时和模型用量越大。将生成新的自检报告，保留原报告，不自动送审。`,
    c?.table_state === 'pending' ? '补审表格与全文' : fullTextAction(c?.state, c?.rule_review?.state),
    '确认调用模型',
    'full',
    canResumeFullText.value,
  )
}

function confirmReconciliation(): Promise<void> {
  const scope = reconciliation.value
    ? '仅继续处理未完成的复核项'
    : `将复核完整自检报告中的 ${detail.value?.disagreement_count} 个分歧项`
  const model = modelDisplayLabel.value
  return confirmRetryAction(
    `${scope}。系统会把相关审核点、各批证据原文和原判断发送给原模型${model ? '「' + model + '」' : ''}，额外消耗模型额度。将生成新的自检报告，保留原报告和原证据，不送审。`,
    reconciliation.value ? '继续复核未完成项' : '综合复核分歧项',
    '确认调用原模型',
    'reconcile',
    canReconcile.value,
  )
}

function confirmContinueReview(): Promise<void> {
  const model = modelDisplayLabel.value
  const scope = fastReview.value
    ? reviewUnitKind(coverage.value?.rule_review) === 'unit'
      ? '初筛的区间分类不会计入逐片回执。'
      : '初筛的区间分类不会计入核验回执。'
    : ''
  return confirmRetryAction(
    scope +
      resumeReviewNotice(model, legacySelfCheck.value, coverage.value?.rule_review?.review_unit) +
      '沿用原快照，已有判断会提交原模型供对照。原报告和证据保留。',
    legacySelfCheck.value ? '继续审核' : '重新审核',
    '确认调用原模型',
    'continue',
    canContinueReview.value,
  )
}

const retryFullText = (id: string, key: string) => retryAudit(id, { resume_full_text: true, auto_submit: false }, key)
const retryModes = {
  full: { name: '全文核验', allowed: canResumeFullText, call: retryFullText, refreshOnConflict: false },
  reconcile: {
    name: '综合复核',
    allowed: canReconcile,
    call: (id: string, key: string) => retryAudit(id, { reconcile_disagreements: true, auto_submit: false }, key),
    refreshOnConflict: false,
  },
  continue: { name: '材料审核', allowed: canContinueReview, call: retryFullText, refreshOnConflict: false },
  resume: { name: '续跑', allowed: canResumeInPlace, call: resumeAudit, refreshOnConflict: true },
} as const

async function doRetry(selection?: string[] | keyof typeof retryModes): Promise<void> {
  const mode = typeof selection === 'string' ? retryModes[selection] : undefined
  const allowed = mode ? mode.allowed.value : allowPointRetry.value
  if (retrying.value || !allowed) return
  const targetAuditId = auditId.value
  const epoch = reportEpoch
  const canonicalIds = Array.isArray(selection) ? Array.from(new Set(selection)).sort() : []
  const intentKey = `${targetAuditId}::${typeof selection === 'string' ? selection : 'points:' + canonicalIds.join(',')}`
  const taskName = mode?.name ?? '重跑'
  const idempotencyKey =
    retryKeyCache && retryKeyCache.intent === intentKey ? retryKeyCache.key : createIdempotencyKey()
  retryKeyCache = { intent: intentKey, key: idempotencyKey }

  retrying.value = true
  try {
    const res = mode
      ? await mode.call(targetAuditId, idempotencyKey)
      : await retryAudit(targetAuditId, canonicalIds, idempotencyKey)
    if (epoch !== reportEpoch) return
    if (retryKeyCache?.intent === intentKey) retryKeyCache = null
    ElMessage.success(res.idempotent_replay ? '已复用原任务，正在跳转' : `已创建${taskName}任务`)
    if (res.audit_id && res.audit_id !== targetAuditId) {
      void router.push(`/audits/${res.audit_id}`)
    } else {
      loadAll(targetAuditId)
    }
  } catch (e) {
    if (epoch !== reportEpoch) return
    if (
      e instanceof ApiError &&
      e.httpStatus >= 400 &&
      e.httpStatus < 500 &&
      e.httpStatus !== 408 &&
      e.httpStatus !== 429 &&
      retryKeyCache?.intent === intentKey
    ) {
      retryKeyCache = null
    }
    ElMessage.error(errMsg(e, `创建${taskName}任务失败`))
    if (mode?.refreshOnConflict && e instanceof ApiError && (e.httpStatus === 409 || e.httpStatus === 403)) {
      loadAll(targetAuditId)
    }
  } finally {
    if (epoch === reportEpoch) retrying.value = false
  }
}

function retryIncomplete(): void {
  void doRetry()
}

function retrySelected(): void {
  if (selectedPointIds.value.length > 0) void doRetry(selectedPointIds.value)
}

function goReaudit(): void {
  if (!standaloneReview.value) return
  void router.push({ path: '/reaudit', query: { parent_audit_id: auditId.value } })
}

function startFromCurrentMaterials(overrideProjectId?: string): void {
  const d = detail.value
  if (!d || !standaloneReview.value) return
  const extractIds = (files?: AuditSnapshotFileRef[]) => {
    const rawList = files ?? []
    const nonArchive = rawList.filter((f) => !isRawZipContainer(f))
    const source = nonArchive.length > 0 ? nonArchive : rawList
    return [...new Set(source.map((f) => f.material_id || f.id).filter((id): id is string => !!id))]
  }
  const cIds = extractIds(d.contracts)
  const mIds = extractIds(d.materials)
  const cStr = cIds.join(',')
  const mStr = mIds.join(',')
  const keepIdsInQuery = cStr.length + mStr.length <= 1800
  const effectiveProjId = (overrideProjectId ?? d.project_id ?? '').trim()
  void router.push({
    path: '/audits/new',
    query: {
      mode: 'reaudit',
      project_id: effectiveProjId || undefined,
      auto_submit: d.auto_submit === false ? 'false' : undefined,
      contract_ids: keepIdsInQuery && cStr ? cStr : undefined,
      material_ids: keepIdsInQuery && mStr ? mStr : undefined,
    },
    state: { sourceContractIds: cIds, sourceMaterialIds: mIds },
  })
}

function goNewMaterialReaudit(): void {
  startFromCurrentMaterials()
}

function goNewAuditWithCurrentMaterials(): void {
  startFromCurrentMaterials()
}

function onApprovalSourceUpdated(res: ApprovalSourceResponse): void {
  approvalSource.value = res
  if (detail.value && standaloneReview.value && res.project_id && detail.value.project_id !== res.project_id) {
    detail.value = { ...detail.value, project_id: res.project_id }
  }
}

function onRequestNewVersionFromApproval(projectId: string, supersedesId?: string): void {
  if (!standaloneReview.value) return
  const supId = (supersedesId ?? '').trim()
  const effectiveProjId = (projectId || detail.value?.project_id || '').trim()
  if (supId) {
    void router.push({
      path: '/audits/new',
      query: { supersedes_id: supId, project_id: effectiveProjId || undefined },
    })
    return
  }
  startFromCurrentMaterials(effectiveProjId || undefined)
}

// ---- Results Filter & Selection ----
const filters = reactive({
  linkedPoint: '',
  verdict: '',
  rule_type: '',
  severity: '',
  keyword: '',
  reconciledOnly: false,
})

const VERDICT_OPTIONS = [
  { value: '__issues__', label: '异常与待核对' },
  ...Object.entries(VERDICT_META).map(([value, m]) => ({ value, label: m.label })),
]

const hasResultFilters = computed(() =>
  Boolean(filters.verdict || filters.rule_type || filters.severity || filters.keyword.trim() || filters.reconciledOnly),
)

function resetResultFilters(): void {
  filters.reconciledOnly = false
  filters.verdict = ''
  filters.rule_type = ''
  filters.severity = ''
  filters.keyword = ''
  filters.linkedPoint = ''
}

function openResultsWithVerdict(verdictKey: string): void {
  resetResultFilters()
  filters.verdict = verdictKey
  activeTab.value = 'results'
  syncUrlWithDirectoryState()
}

function openComparisons(): void {
  openResultsWithVerdict('')
  filters.reconciledOnly = true
}

function openRuleInResults(payload: { pointId: string; code: string; title: string }): void {
  resetResultFilters()
  const matched = payload.pointId ? resultsByPointId.value.get(payload.pointId) : undefined
  const code = visibleRuleCode(matched?.code ?? payload.code)
  const title = displayRuleTitle(matched?.title ?? payload.title, matched?.code ?? payload.code)
  filters.keyword = code || title || ''
  filters.linkedPoint = matched?.point_id ?? ''
  activeTab.value = 'results'
  syncUrlWithDirectoryState()
  void nextTick(() => resultSurface.value?.scrollIntoView({ block: 'start' }))
}

function openMaterialFromEvidenceIndex(payload: { fileId: string; name: string }): void {
  openFileFromOverview({ fileId: payload.fileId, uid: '', isContract: false })
  void nextTick(() => surfaceRef.value?.scrollIntoView({ block: 'start' }))
}

const filteredResults = computed<AuditResultItem[]>(() => {
  const kw = filters.keyword.trim().toLowerCase()
  return results.value.filter((r) => {
    if (filters.linkedPoint && r.point_id !== filters.linkedPoint) return false
    if (filters.reconciledOnly && !r.original_result) return false
    if (filters.verdict === '__uniform__') {
      if (!r.uniform_check) return false
    } else if (filters.verdict === '__issues__') {
      if (r.verdict !== 'fail' && r.verdict !== 'missing' && r.verdict !== 'doubt' && r.verdict !== 'incomplete') {
        return false
      }
    } else if (filters.verdict && r.verdict !== filters.verdict) {
      return false
    }
    if (filters.rule_type && r.rule_type !== filters.rule_type) return false
    if (filters.severity && r.severity !== filters.severity) return false
    if (kw && !filters.linkedPoint) {
      const hay = [
        r.code,
        r.title,
        r.category,
        r.reason,
        r.reason_detail,
        r.suggestion,
        r.suggestion_detail,
        r.contract_basis,
        r.diagnostic_code,
        r.original_result?.reason,
        r.original_result?.reason_detail,
        r.original_result?.suggestion,
        r.original_result?.suggestion_detail,
      ]
        .filter(Boolean)
        .join(' ')
        .toLowerCase()
      if (!hay.includes(kw)) return false
    }
    return true
  })
})

const filteredResultEntries = computed<ResolvedResultEntry[]>(() => {
  const ptMap = pointsById.value
  return filteredResults.value.map((row, idx) => {
    const resolved = resolveFindingText(row)
    const pt = row.point_id ? ptMap.get(row.point_id) : undefined
    return {
      key: row.point_id || `res-${idx}`,
      row,
      resolved,
      reviewGroup: (row.review_group ?? pt?.review_group ?? '').trim(),
      contractBasis: (row.contract_basis ?? '').trim() ? row.contract_basis : '',
      citations: row.citations ?? [],
    }
  })
})

const snapshotIndexes = computed(() =>
  buildSnapshotIndexes(detail.value, deliverySnapshotRows.value, contractSnapshotRows.value, coverage.value),
)

const crossBridgeLeads = computed<CrossBridgeLeadEntry[]>(() =>
  buildCrossBridgeLeads(
    coverage.value,
    snapshotIndexes.value.snapshotByFileId,
    snapshotIndexes.value.crossFileNameById,
  ),
)

function openCrossBridgeHopSnapshot(hop: CrossBridgeHopItem): void {
  const snap =
    hop.snapshot ?? (hop.fileId ? { id: hop.fileId, snapshot_file_id: hop.fileId, name: hop.fileName } : undefined)
  if (snap) openSnapshot(snap)
}

const crossFindingEntries = computed<ResolvedSpecialEntry[]>(() =>
  buildSpecialEntries(
    detail.value?.cross_findings,
    'cross',
    resultsByPointId.value,
    detail.value?.results_version != null,
  ),
)

const nonContractEntries = computed<ResolvedSpecialEntry[]>(() =>
  buildSpecialEntries(
    detail.value?.non_contract_items,
    'noncontract',
    resultsByPointId.value,
    detail.value?.results_version != null,
  ),
)

const resultPage = useListPage(() => filteredResultEntries.value, [
  auditId,
  () => filters.linkedPoint,
  () => filters.keyword,
  () => filters.verdict,
  () => filters.rule_type,
  () => filters.severity,
  () => filters.reconciledOnly,
])
const crossPage = useListPage(() => crossFindingEntries.value, [auditId])
const nonContractPage = useListPage(() => nonContractEntries.value, [auditId])

const selectedPointIdSet = computed(() => new Set(selectedPointIds.value))
const selectableFilteredPointIds = computed<string[]>(() =>
  filteredResults.value.map((r) => r.point_id).filter(Boolean),
)
const allFilteredPointsSelected = computed(
  () =>
    selectableFilteredPointIds.value.length > 0 &&
    selectableFilteredPointIds.value.every((id) => selectedPointIdSet.value.has(id)),
)
const someFilteredPointsSelected = computed(
  () =>
    selectableFilteredPointIds.value.some((id) => selectedPointIdSet.value.has(id)) &&
    !allFilteredPointsSelected.value,
)

function toggleSelectAllFilteredPoints(): void {
  const next = new Set(selectedPointIds.value)
  if (allFilteredPointsSelected.value) {
    for (const id of selectableFilteredPointIds.value) next.delete(id)
  } else {
    for (const id of selectableFilteredPointIds.value) next.add(id)
  }
  selectedPointIds.value = Array.from(next)
}

function togglePointSelection(pointId: string): void {
  if (!pointId) return
  const next = new Set(selectedPointIds.value)
  if (next.has(pointId)) next.delete(pointId)
  else next.add(pointId)
  selectedPointIds.value = Array.from(next)
}

// ---- Snapshot Files & Header Summaries ----
const rawZipContainers = computed<AuditSnapshotFileRef[]>(() =>
  (detail.value?.materials ?? []).filter((m) => isRawZipContainer(m)),
)
const deliverySnapshotRows = computed<SnapshotRow[]>(() =>
  (detail.value?.materials ?? [])
    .filter((m) => !isRawZipContainer(m))
    .map((m) => ({ ...(m as SnapshotExtended), bucket: 'material' as const })),
)
const contractSnapshotRows = computed<SnapshotRow[]>(() =>
  (detail.value?.contracts ?? [])
    .filter((c) => !isRawZipContainer(c))
    .map((c) => ({ ...(c as SnapshotExtended), bucket: 'contract' as const })),
)
const snapshotRows = computed<SnapshotRow[]>(() => [
  ...deliverySnapshotRows.value,
  ...contractSnapshotRows.value,
])
const sourceArchiveNames = computed<string[]>(() => collectSourceArchiveNames(detail.value))
const contractSummary = computed(() => summarizeContractReadability(contractSnapshotRows.value))

const hasUnreadableContractDiagnostic = computed(
  () =>
    contractSummary.value.hasUnreadable ||
    contractSnapshotRows.value.some((c) => (c.parse_status ?? '').trim() === 'failed') ||
    (contractSnapshotRows.value.length > 0 &&
      contractSummary.value.unavailableItems.length === contractSnapshotRows.value.length &&
      results.value.some((r) => r.diagnostic_code === 'contract_unreadable')),
)
const hasUnreadableContractSnapshot = computed(
  () => contractSummary.value.hasUnreadable || hasUnreadableContractDiagnostic.value,
)
const effectiveUnreadableContractCount = computed(() => {
  const byState = contractSnapshotRows.value.filter((c) => {
    const st = resolveMaterialReadability(c).state
    return st === 'unreadable' || (c.parse_status ?? '').trim() === 'failed'
  }).length
  if (byState > 0) return byState
  return hasUnreadableContractDiagnostic.value ? contractSnapshotRows.value.length : 0
})

const conclusionBadges = computed<AuditConclusionMeta[]>(() => {
  const crossBlocking = isCrossMaterialBlocking(coverage.value)
  const badges = getAuditConclusionBadges({
    summary: {
      ...detail.value?.summary,
      ...summaryRecord.value,
      manual_review_required:
        detail.value?.summary?.manual_review_required ||
        Boolean(detail.value?.manual_review_files?.length) ||
        Boolean(detail.value?.summary?.synthesis_incomplete) ||
        crossBridgeLeads.value.length > 0 ||
        Boolean(coverage.value?.cross_material?.manual_review_required) ||
        Boolean(coverage.value?.cross_material?.blocks_silent_pass),
    },
    fileConflict: detail.value?.results?.some(hasFileConflict),
    methodAware: methodAware.value,
    arithmeticOnly: isArithmeticScoreMode(detail.value?.table_review),
    taskStatus: currentTaskStatus.value,
    coverageState: coverage.value?.state ?? 'legacy',
    ruleReviewState: effectiveRuleReviewState.value,
    tableState: effectiveTableState.value,
    hasUnreadableContract: hasUnreadableContractSnapshot.value,
    hasPartialContract: contractSummary.value.hasPartial,
    contractCount: contractSnapshotRows.value.length,
    unreadableContractCount: effectiveUnreadableContractCount.value,
  })
  if (!crossBlocking) return badges
  return [
    ...badges.filter((b) => b.key !== 'pass' && b.key !== 'pending_detail' && b.key !== 'incomplete'),
    {
      key: 'incomplete',
      label: '核验未完成',
      tone: 'incomplete',
      chipClass: 'is-incomplete',
      reason: '跨材料关系核验尚未完成，尚不能判定无异常。',
    },
  ]
})

const effectiveMaterialCount = computed<number>(() =>
  typeof detail.value?.material_count === 'number'
    ? detail.value.material_count
    : deliverySnapshotRows.value.length,
)
const effectiveContractCount = computed<number>(() =>
  typeof detail.value?.contract_count === 'number'
    ? detail.value.contract_count
    : contractSnapshotRows.value.length,
)
const effectiveArchiveCount = computed<number>(() =>
  typeof detail.value?.archive_count === 'number'
    ? detail.value.archive_count
    : rawZipContainers.value.length,
)
const selectionCountsSummary = computed<string>(() =>
  formatSelectionCounts({
    material_count: effectiveMaterialCount.value,
    contract_count: effectiveContractCount.value,
    archive_count: effectiveArchiveCount.value,
  }),
)
const headerRunSummaryLabel = computed<string>(() => {
  if (!detail.value) return ''
  if (isLive.value) {
    if (fastReview.value && progress.value?.stage === 'verifying') return '初筛中'
    if (progress.value?.stage === 'synthesizing') return '跨材料综合中'
    if (reconciliation.value && progress.value?.stage === 'verifying') return '综合复核中'
    return auditStageLabel(progress.value) || progress.value?.stage_label || taskRunBadge.value.label
  }
  const issueTotal = kpiValue('fail') + kpiValue('missing') + kpiValue('doubt')
  const incompleteTotal = kpiValue('incomplete')
  const parts = [taskRunBadge.value.label]
  if (issueTotal > 0) parts.push(`待处理 ${issueTotal} 项`)
  if (incompleteTotal > 0) parts.push(`未完成 ${incompleteTotal} 项`)
  else if (!issueTotal && kpiValue('total') > 0) parts.push(`审核点 ${kpiValue('total')} 项`)
  return parts.join(' · ')
})
const batchTitleMeta = computed(() =>
  resolveBatchDisplayTitle(detail.value?.title, {
    mode: detail.value?.mode,
    resumeFullText: detail.value?.resume_full_text,
    reconcileDisagreements: detail.value?.reconcile_disagreements,
    fastFullText: detail.value?.fast_full_text,
    strictFullText: detail.value?.strict_full_text,
    createdAt: detail.value?.created_at,
    id: detail.value?.id || auditId.value,
    materialCount: effectiveMaterialCount.value,
    contractCount: effectiveContractCount.value,
    sourceArchiveNames: sourceArchiveNames.value,
  }),
)

// ---- Directory Data (Gated so Overview doesn't compute directory indexes) ----
const unlinkedPackageFindings = computed<LinkedFinding[]>(() =>
  needDirectoryData.value
    ? buildUnlinkedPackageFindings(
        detail.value,
        snapshotIndexes.value.deliveryFileNameById,
        pointsById.value,
        resultsByPointId.value,
      )
    : [],
)
const findingsByFileId = computed(() =>
  needDirectoryData.value
    ? buildFindingsByFileId(
        detail.value,
        snapshotIndexes.value.contractFileIdSet,
        pointsById.value,
        resultsByPointId.value,
      )
    : new Map<string, LinkedFinding[]>(),
)
const basisCitationsByFileId = computed(() =>
  needDirectoryData.value ? buildBasisCitationsByFileId(detail.value, resultsByPointId.value) : new Map(),
)
const packageFiles = computed<PackageFileItem[]>(() =>
  needDirectoryData.value
    ? buildPackageFiles(
        snapshotRows.value,
        findingsByFileId.value,
        basisCitationsByFileId.value,
        snapshotIndexes.value.contractFileIdSet,
        snapshotIndexes.value.deliveryFileNameById,
      )
    : [],
)
const packageFileByUid = computed(() => {
  const m = new Map<string, PackageFileItem>()
  for (const f of packageFiles.value) m.set(f.uid, f)
  return m
})
const packageFileByFileId = computed(() => {
  const m = new Map<string, PackageFileItem>()
  for (const f of packageFiles.value) {
    if (f.fileId && !m.has(f.fileId)) m.set(f.fileId, f)
  }
  return m
})
const deliveryFiles = computed<PackageFileItem[]>(() =>
  packageFiles.value.filter((f) => f.bucket === 'material').sort(comparePackageFiles),
)
const contractFiles = computed<PackageFileItem[]>(() =>
  packageFiles.value.filter((f) => f.bucket === 'contract').sort(comparePackageFiles),
)
const overviewFileMetaById = computed<Map<string, OverviewFileMeta>>(() =>
  buildOverviewFileMetaById(snapshotRows.value),
)

watch(isDirCheckMode, (active) => {
  const id = detail.value?.id
  if (active && id && dirTreeInitializedForId.value !== id) {
    initExpandedDirs()
    dirTreeInitializedForId.value = id
  }
})

const isContractDirSelected = computed(
  () => pkgFilter.dir === CONTRACT_ROOT_KEY || pkgFilter.dir.startsWith(`${CONTRACT_ROOT_KEY}/`),
)
const activeSubDirLabel = computed(() => {
  if (
    pkgFilter.dir === OVERVIEW_DIR_KEY ||
    pkgFilter.dir === DELIVERY_ROOT_KEY ||
    pkgFilter.dir === CONTRACT_ROOT_KEY
  ) {
    return ''
  }
  return pkgFilter.dir.split('/').filter(Boolean).slice(1).join(' / ')
})
const duplicateFilenameCountMap = computed(() => {
  const pool = isContractDirSelected.value ? contractFiles.value : deliveryFiles.value
  const counts = new Map<string, number>()
  for (const f of pool) {
    const k = f.name.trim().toLowerCase()
    counts.set(k, (counts.get(k) ?? 0) + 1)
  }
  return counts
})

const allDirectoryNodes = computed<DirectoryNode[]>(() =>
  isDirCheckMode.value ? buildDirectoryNodes(deliveryFiles.value, contractFiles.value) : [],
)
const visibleDirectoryNodes = computed<DirectoryNode[]>(() =>
  allDirectoryNodes.value.filter((node) => {
    if (node.key === OVERVIEW_DIR_KEY) return true
    if (!expandedDirs.value.has(OVERVIEW_DIR_KEY)) return false
    if (node.depth === 1) return true
    const segs = node.key.split('/')
    let parent = ''
    for (let i = 0; i < segs.length - 1; i += 1) {
      parent = parent ? `${parent}/${segs[i]}` : segs[i]!
      if (!expandedDirs.value.has(parent)) return false
    }
    return true
  }),
)

function initExpandedDirs(): void {
  const next = new Set<string>([OVERVIEW_DIR_KEY, DELIVERY_ROOT_KEY, CONTRACT_ROOT_KEY])
  for (const node of allDirectoryNodes.value) {
    if (node.depth === 2 && node.hasChildren) next.add(node.key)
  }
  expandedDirs.value = next
}

const expandableDirKeys = computed(() =>
  allDirectoryNodes.value.filter((n) => n.hasChildren).map((n) => n.key),
)
const allDirsExpanded = computed(
  () => expandableDirKeys.value.length > 0 && expandableDirKeys.value.every((k) => expandedDirs.value.has(k)),
)

function toggleAllDirs(): void {
  expandedDirs.value = allDirsExpanded.value
    ? new Set<string>([OVERVIEW_DIR_KEY])
    : new Set<string>(expandableDirKeys.value)
}

function toggleDirExpand(dirKey: string): void {
  const next = new Set(expandedDirs.value)
  if (next.has(dirKey)) next.delete(dirKey)
  else next.add(dirKey)
  expandedDirs.value = next
}

function expandAncestorsOf(dirKey: string): void {
  if (!dirKey || dirKey === OVERVIEW_DIR_KEY) return
  const next = new Set(expandedDirs.value)
  next.add(OVERVIEW_DIR_KEY)
  let acc = ''
  for (const seg of dirKey.split('/').filter(Boolean)) {
    acc = acc ? `${acc}/${seg}` : seg
    next.add(acc)
  }
  expandedDirs.value = next
}

function openBatchOverview(): void {
  activeTab.value = 'snapshots'
  pkgFilter.dir = OVERVIEW_DIR_KEY
  selectedPkgUid.value = ''
  mobilePane.value = 'list'
  clearSelectedCheck()
  const next = new Set(expandedDirs.value)
  next.add(OVERVIEW_DIR_KEY)
  expandedDirs.value = next
  syncUrlWithDirectoryState()
}

function switchViewTab(tab: ViewMode): void {
  if (tab === 'snapshots') {
    if (isOverviewSelected.value) {
      selectDirectory(DELIVERY_ROOT_KEY)
      return
    }
    activeTab.value = 'snapshots'
    syncUrlWithDirectoryState()
    return
  }
  activeTab.value = tab
  syncUrlWithDirectoryState()
}

function selectDirectory(dirKey: string): void {
  if (dirKey === OVERVIEW_DIR_KEY) {
    openBatchOverview()
    return
  }
  activeTab.value = 'snapshots'
  pkgFilter.dir = dirKey
  if (dirKey === CONTRACT_ROOT_KEY || dirKey.startsWith(`${CONTRACT_ROOT_KEY}/`)) {
    pkgFilter.readability = 'all'
    pkgFilter.verify = 'all'
  }
  expandAncestorsOf(dirKey)
  selectedPkgUid.value = ''
  mobilePane.value = 'list'
  clearSelectedCheck()
  directoryTableRef.value?.scrollToTop()
  syncUrlWithDirectoryState()
}

function switchCheckPartition(partition: 'delivery' | 'contract'): void {
  const targetRoot = partition === 'contract' ? CONTRACT_ROOT_KEY : DELIVERY_ROOT_KEY
  if (!isOverviewSelected.value && pkgFilter.dir === targetRoot) return
  selectDirectory(targetRoot)
}

function clearSubDirFilter(): void {
  selectDirectory(isContractDirSelected.value ? CONTRACT_ROOT_KEY : DELIVERY_ROOT_KEY)
}

function toggleDirTreePanel(): void {
  showDirTreeInCheck.value = !showDirTreeInCheck.value
}

function onTreeNodeRowClick(node: DirectoryNode): void {
  if (node.key === OVERVIEW_DIR_KEY) {
    openBatchOverview()
    return
  }
  if (!node.hasChildren) {
    if (activeTab.value === 'snapshots' && !isOverviewSelected.value && pkgFilter.dir === node.key) return
    selectDirectory(node.key)
    return
  }
  const isExpanded = expandedDirs.value.has(node.key)
  const isSelected = pkgFilter.dir === node.key
  const next = new Set(expandedDirs.value)
  next.add(OVERVIEW_DIR_KEY)
  if (!isExpanded) {
    next.add(node.key)
    expandedDirs.value = next
    selectDirectory(node.key)
  } else if (!isSelected) {
    selectDirectory(node.key)
  } else {
    next.delete(node.key)
    expandedDirs.value = next
  }
}

const deliveryReadabilityCountMap = computed<Record<ReadabilityKey, number>>(() => {
  const counts: Record<ReadabilityKey, number> = {
    all: deliveryFiles.value.length,
    parsed: 0,
    parsed_with_warning: 0,
    raw_only: 0,
    failed: 0,
  }
  for (const f of deliveryFiles.value) counts[f.readabilityKey] += 1
  return counts
})

function selectReadability(key: ReadabilityKey): void {
  activeTab.value = 'snapshots'
  if (
    pkgFilter.dir === OVERVIEW_DIR_KEY ||
    pkgFilter.dir === CONTRACT_ROOT_KEY ||
    pkgFilter.dir.startsWith(`${CONTRACT_ROOT_KEY}/`)
  ) {
    pkgFilter.dir = DELIVERY_ROOT_KEY
    expandAncestorsOf(DELIVERY_ROOT_KEY)
  }
  pkgFilter.readability = key
  selectedPkgUid.value = ''
  mobilePane.value = 'list'
  clearSelectedCheck()
  directoryTableRef.value?.scrollToTop()
  syncUrlWithDirectoryState()
}

const deliveryDirScopedPool = computed<PackageFileItem[]>(() => {
  if (pkgFilter.dir === OVERVIEW_DIR_KEY || isContractDirSelected.value) return deliveryFiles.value
  return deliveryFiles.value.filter(
    (f) =>
      withinDir(f.dirPath, pkgFilter.dir) &&
      (pkgFilter.readability === 'all' || f.readabilityKey === pkgFilter.readability),
  )
})

const verifyFilterCountMap = computed<Record<FileVerifyKey, number>>(() => {
  const pool = deliveryDirScopedPool.value
  const counts: Record<FileVerifyKey, number> = {
    all: pool.length,
    attention: 0,
    associated_issue: 0,
    unread_failed: 0,
    manual_review: 0,
    pass_only: 0,
    uncited_readable: 0,
    raw_only: 0,
  }
  for (const f of pool) {
    if (!f.dispositionKey) continue
    counts[f.dispositionKey] += 1
    if (
      f.dispositionKey === 'associated_issue' ||
      f.dispositionKey === 'unread_failed' ||
      f.dispositionKey === 'manual_review'
    ) {
      counts.attention += 1
    }
  }
  return counts
})

const filteredPackageFiles = computed<PackageFileItem[]>(() => {
  if (pkgFilter.dir === OVERVIEW_DIR_KEY) return []
  const kw = pkgFilter.keyword.trim().toLowerCase()
  const sourcePool = isContractDirSelected.value ? contractFiles.value : deliveryFiles.value
  return sourcePool.filter((f) => {
    if (!withinDir(f.dirPath, pkgFilter.dir)) return false
    if (!isContractDirSelected.value) {
      if (pkgFilter.readability !== 'all' && f.readabilityKey !== pkgFilter.readability) return false
      if (!matchesVerifyFilter(f, pkgFilter.verify)) return false
    }
    if (kw) {
      const findingHay = f.scopedFindings.flatMap((sf) => [
        sf.code,
        sf.title,
        sf.reason,
        sf.fileCheck?.reason ?? '',
        sf.reasonDetail ?? '',
        sf.suggestion ?? '',
        sf.suggestionDetail ?? '',
        sf.relationLabel,
        sf.inFileSnippet,
        ...sf.inFileLocators,
      ])
      const basisHay = f.basisCitations.flatMap((bc) => [
        bc.pointCode,
        bc.pointTitle,
        bc.reason,
        bc.contractBasis,
        bc.citation.locator_label ?? '',
        bc.quoteFull,
      ])
      const hay = [
        f.name,
        f.dirPath,
        f.memberRelPath,
        f.archivePath,
        f.purposeLabel,
        ...f.warnings,
        ...findingHay,
        ...basisHay,
      ]
        .filter(Boolean)
        .join(' ')
        .toLowerCase()
      if (!hay.includes(kw)) return false
    }
    return true
  })
})

const filePage = useListPage(() => filteredPackageFiles.value, [
  auditId,
  () => pkgFilter.dir,
  () => pkgFilter.readability,
  () => pkgFilter.verify,
  () => pkgFilter.keyword,
])
watch(
  () => filePage.page,
  () => {
    directoryTableRef.value?.scrollToTop()
  },
)
function revealFileRow(uid: string): void {
  const index = filteredPackageFiles.value.findIndex((file) => file.uid === uid)
  if (index >= 0) filePage.page = Math.floor(index / filePage.size) + 1
}

const hasActiveCheckFilters = computed(
  () =>
    Boolean(activeSubDirLabel.value) ||
    pkgFilter.readability !== 'all' ||
    pkgFilter.verify !== 'all' ||
    Boolean(pkgFilter.keyword.trim()),
)

function resetPkgFilters(): void {
  pkgFilter.dir = isContractDirSelected.value ? CONTRACT_ROOT_KEY : DELIVERY_ROOT_KEY
  pkgFilter.readability = 'all'
  pkgFilter.verify = 'all'
  pkgFilter.keyword = ''
  selectedPkgUid.value = ''
  mobilePane.value = 'list'
  clearSelectedCheck()
  directoryTableRef.value?.scrollToTop()
  syncUrlWithDirectoryState()
}

watch(filteredPackageFiles, (list) => {
  if (selectedPkgUid.value && pkgFilter.dir !== OVERVIEW_DIR_KEY) {
    if (!list.some((f) => f.uid === selectedPkgUid.value)) {
      selectedPkgUid.value = ''
      mobilePane.value = 'list'
      clearSelectedCheck()
      syncUrlWithDirectoryState()
    }
  }
})

const selectedPkgFile = computed<PackageFileItem | null>(() =>
  selectedPkgUid.value ? (packageFileByUid.value.get(selectedPkgUid.value) ?? null) : null,
)

const selectedFilePosition = computed(() => {
  const list = filteredPackageFiles.value
  const cur = selectedPkgUid.value
  const idx = cur ? list.findIndex((f) => f.uid === cur) : -1
  return {
    index: idx,
    total: list.length,
    prevUid: idx > 0 ? (list[idx - 1]?.uid ?? '') : '',
    nextUid: idx >= 0 && idx < list.length - 1 ? (list[idx + 1]?.uid ?? '') : '',
  }
})

// ---- On-Demand Right Inspector & Deep-Link Share URL State ----
const selectedCheckUid = ref<string | null>(null)
const selectedCheckIndex = computed<number | null>({
  get() {
    const uid = selectedCheckUid.value
    if (!uid) return null
    const idx = selectedPkgFile.value?.scopedFindings.findIndex((item) => item.uid === uid) ?? -1
    return idx >= 0 ? idx : null
  },
  set(index) {
    selectedCheckUid.value =
      index === null ? null : (selectedPkgFile.value?.scopedFindings[index]?.uid ?? null)
  },
})
let syncingRouteQuery = false
let lastSyncedQuerySig = ''

function clearSelectedCheck(): void {
  selectedCheckIndex.value = null
}

function readQueryParam(val: unknown): string {
  if (Array.isArray(val)) return typeof val[0] === 'string' ? val[0].trim() : ''
  return typeof val === 'string' ? val.trim() : ''
}

function syncUrlWithDirectoryState(): void {
  if (!detail.value) return
  let desiredView = ''
  let desiredFile = ''
  let desiredPoint = ''

  if (activeTab.value === 'snapshots' && !isOverviewSelected.value) {
    desiredView = 'directory'
    const file = selectedPkgFile.value
    if (file) {
      desiredFile = file.fileId || file.uid
      if (file.bucket === 'material' && file.scopedFindings.length > 0) {
        const activeFinding = file.scopedFindings[selectedCheckIndex.value ?? 0] ?? file.scopedFindings[0]
        desiredPoint = activeFinding?.code || activeFinding?.pointId || ''
      }
    }
  }

  const curView = section.value
  const curFile = readQueryParam(route.query.file)
  const curPoint = readQueryParam(route.query.point)
  if (curView === desiredView && curFile === desiredFile && curPoint === desiredPoint) return

  const nextQuery: Record<string, string | (string | null)[] | null | undefined> = { ...route.query }
  delete nextQuery[sectionParam.value]
  delete nextQuery.file
  delete nextQuery.point
  if (desiredView) nextQuery[sectionParam.value] = desiredView
  if (desiredFile) nextQuery.file = desiredFile
  if (desiredPoint) nextQuery.point = desiredPoint

  lastSyncedQuerySig = `${desiredView}|${desiredFile}|${desiredPoint}`
  syncingRouteQuery = true
  void router
    .replace({ path: route.path, query: nextQuery })
    .catch(() => undefined)
    .finally(() => {
      syncingRouteQuery = false
    })
}

function applyRouteQuerySelection(): void {
  if (!detail.value) return
  const qView = section.value
  const qFile = readQueryParam(route.query.file)
  const qPoint = readQueryParam(route.query.point)

  if (!qView && !qFile && !qPoint) {
    activeTab.value = 'snapshots'
    pkgFilter.dir = OVERVIEW_DIR_KEY
    selectedPkgUid.value = ''
    selectedCheckIndex.value = null
    mobilePane.value = 'list'
    return
  }

  if (qView === 'directory' || qFile) {
    activeTab.value = 'snapshots'
    if (qFile) {
      pkgFilter.dir = DELIVERY_ROOT_KEY
      const targetFile = packageFileByFileId.value.get(qFile) ?? packageFileByUid.value.get(qFile)
      if (targetFile) {
        pkgFilter.dir = targetFile.bucket === 'contract' ? CONTRACT_ROOT_KEY : DELIVERY_ROOT_KEY
        pkgFilter.readability = 'all'
        pkgFilter.verify = 'all'
        pkgFilter.keyword = ''
        expandAncestorsOf(targetFile.dirPath)
        revealFileRow(targetFile.uid)
        selectedPkgUid.value = targetFile.uid
        mobilePane.value = 'detail'
        if (targetFile.bucket === 'material' && targetFile.scopedFindings.length > 0) {
          const pIdx = qPoint
            ? targetFile.scopedFindings.findIndex((sf) => sf.code === qPoint || sf.pointId === qPoint)
            : 0
          selectedCheckIndex.value = pIdx >= 0 ? pIdx : 0
        } else {
          selectedCheckIndex.value = null
        }
        return
      }
    }
    pkgFilter.dir = DELIVERY_ROOT_KEY
    expandAncestorsOf(DELIVERY_ROOT_KEY)
    selectedPkgUid.value = ''
    selectedCheckIndex.value = null
    mobilePane.value = 'list'
  }
}

function activatePackageFile(uid: string, findingIndex = 0, expandText = false): void {
  activeTab.value = 'snapshots'
  if (pkgFilter.dir === OVERVIEW_DIR_KEY) {
    pkgFilter.dir = uid.startsWith('contract:') ? CONTRACT_ROOT_KEY : DELIVERY_ROOT_KEY
  }
  const targetFile = packageFileByUid.value.get(uid)
  if (!targetFile) return
  if (
    (targetFile.bucket === 'contract' && !isContractDirSelected.value) ||
    (targetFile.bucket === 'material' && isContractDirSelected.value)
  ) {
    pkgFilter.dir = targetFile.bucket === 'contract' ? CONTRACT_ROOT_KEY : DELIVERY_ROOT_KEY
    expandAncestorsOf(targetFile.dirPath)
  }
  revealFileRow(uid)
  selectedPkgUid.value = uid
  if (targetFile.bucket === 'material' && targetFile.scopedFindings.length > 0) {
    selectedCheckIndex.value =
      findingIndex >= 0 && findingIndex < targetFile.scopedFindings.length ? findingIndex : 0
  } else {
    selectedCheckIndex.value = null
  }
  mobilePane.value = 'detail'
  if (expandText) void nextTick(() => detailPanelRef.value?.expandActiveText())
  if (typeof window !== 'undefined' && window.matchMedia('(max-width: 800px)').matches) {
    void nextTick(() => detailPanelRef.value?.focusHeader())
  }
  syncUrlWithDirectoryState()
}

function selectPkgFile(uid: string): void {
  activatePackageFile(uid, 0, false)
}

function openFileFinding(uid: string, findingIndex: number, expandText = false): void {
  activatePackageFile(uid, findingIndex, expandText)
}

function onSelectFinding(index: number): void {
  const file = selectedPkgFile.value
  if (!file || file.bucket !== 'material' || file.scopedFindings.length === 0) return
  selectedCheckIndex.value = index >= 0 && index < file.scopedFindings.length ? index : 0
  syncUrlWithDirectoryState()
}

function closeFileInspector(): void {
  const prevUid = selectedPkgUid.value
  selectedPkgUid.value = ''
  mobilePane.value = 'list'
  clearSelectedCheck()
  syncUrlWithDirectoryState()
  if (prevUid) {
    revealFileRow(prevUid)
    void nextTick(() => {
      surfaceRef.value?.querySelector<HTMLElement>(`[data-file-uid="${prevUid}"]`)?.focus({ preventScroll: true })
    })
  }
}

function stepSelectedFile(delta: -1 | 1): void {
  const targetUid = delta < 0 ? selectedFilePosition.value.prevUid : selectedFilePosition.value.nextUid
  if (targetUid) selectPkgFile(targetUid)
}

function openFileFromOverview(payload: {
  fileId: string
  uid: string
  pointCode?: string
  isContract?: boolean
}): void {
  const isContractTarget =
    payload.isContract ??
    (Boolean(payload.uid && payload.uid.startsWith('contract:')) ||
      Boolean(payload.fileId && snapshotIndexes.value.contractFileIdSet.has(payload.fileId)))
  activeTab.value = 'snapshots'
  pkgFilter.dir = isContractTarget ? CONTRACT_ROOT_KEY : DELIVERY_ROOT_KEY
  const target =
    (payload.uid ? packageFileByUid.value.get(payload.uid) : undefined) ??
    (payload.fileId ? packageFileByFileId.value.get(payload.fileId) : undefined)
  if (!target) {
    selectDirectory(isContractTarget ? CONTRACT_ROOT_KEY : DELIVERY_ROOT_KEY)
    return
  }
  if (target.bucket === 'material' && payload.pointCode && target.scopedFindings.length > 0) {
    const idx = target.scopedFindings.findIndex(
      (sf) => sf.code === payload.pointCode || sf.pointId === payload.pointCode,
    )
    openFileFinding(target.uid, idx >= 0 ? idx : 0)
    return
  }
  selectPkgFile(target.uid)
}

function onGlobalKeydown(e: KeyboardEvent): void {
  if (e.key !== 'Escape' || e.defaultPrevented || snapshotDrawerRef.value?.isVisible) return
  const target = e.target
  if (target instanceof Element) {
    if (target.matches('input, select, textarea')) return
    const openChooser = target.closest<HTMLDetailsElement>('details[data-finding-switcher][open]')
    if (openChooser) {
      e.preventDefault()
      openChooser.open = false
      return
    }
  }
  if (activeTab.value === 'snapshots' && !isOverviewSelected.value && selectedPkgUid.value) {
    e.preventDefault()
    closeFileInspector()
  }
}

const downloadingId = ref('')

async function downloadSnapshot(fileId: string, name: string): Promise<void> {
  if (!fileId) return
  downloadingId.value = fileId
  try {
    await downloadAuditSnapshotFile(auditId.value, fileId, name)
  } catch (e) {
    ElMessage.error(errMsg(e, '下载快照原件失败'))
  } finally {
    downloadingId.value = ''
  }
}

function openCitation(c: CitationItem, context?: OpenCitationContext): void {
  void snapshotDrawerRef.value?.openCitation(c, context)
}

function openOriginalCitation(row: AuditResultItem, c: CitationItem): void {
  snapshotDrawerRef.value?.openOriginalCitation(row, c)
}

function openSnapshot(item: AuditSnapshotFileRef): void {
  snapshotDrawerRef.value?.openSnapshot(item)
}

onMounted(() => {
  document.addEventListener('keydown', onGlobalKeydown)
})

watch(
  [auditId, combinedRequested],
  ([id]) => {
    lastSyncedQuerySig = ''
    resetState()
    loadAll(id)
  },
  { immediate: true },
)

watch(
  [section, () => route.query.file, () => route.query.point],
  () => {
    if (!detail.value) return
    const sig = `${section.value}|${readQueryParam(route.query.file)}|${readQueryParam(route.query.point)}`
    if (syncingRouteQuery || sig === lastSyncedQuerySig) {
      if (!syncingRouteQuery && sig === lastSyncedQuerySig) lastSyncedQuerySig = ''
      return
    }
    applyRouteQuerySelection()
  },
)

onBeforeUnmount(() => {
  reportEpoch++
  document.removeEventListener('keydown', onGlobalKeydown)
  stopProgressPolling()
})
</script>

<template>
  <div
    class="audit-report-page"
    :class="{ 'is-dir-check-mode': isDirCheckMode }"
    v-loading="loading && !detail"
  >
    <header class="report-head-block">
      <div class="crumb">
        <button type="button" class="crumb-back" @click="goBack">‹ 审核报告</button>
        <span>/</span>
        <span>{{ batchTitleMeta.batchModeLabel }}</span>
      </div>

      <div class="report-title-bar">
        <div class="report-title">
          <h1>{{ detail ? batchTitleMeta.displayTitle : '审核报告' }}</h1>

          <div v-if="detail" class="header-badges" data-report-header-badges>
            <span
              v-if="reviewStageMeta.value !== 'standard'"
              class="swiss-badge review-stage-badge"
              :class="reviewStageMeta.chipClass"
              :title="`审核阶段：${reviewStageMeta.label}（${reviewStageMeta.summary}）`"
            >
              <el-icon><component :is="reviewStageIcon(reviewStageMeta.value)" /></el-icon>
              <span>{{ reviewStageMeta.label }}</span>
            </span>
            <span class="swiss-badge tabular-nums" :class="taskRunBadge.chipClass" title="当前批次运行与核验摘要">
              <el-icon><component :is="swissToneIcon(taskRunBadge.tone, taskRunBadge.key)" /></el-icon>
              <span>{{ headerRunSummaryLabel }}</span>
            </span>
          </div>
        </div>

        <div class="report-actions">
          <el-button
            v-if="detail && !isBatchOverviewActive"
            size="small"
            plain
            :icon="Files"
            @click="openBatchOverview"
          >
            返回问题与改法
          </el-button>

          <el-button
            v-if="allowPointRetry && selectedPointIds.length > 0"
            size="small"
            type="primary"
            :icon="RefreshRight"
            :loading="retrying"
            :disabled="!detail || isLive"
            :title="`基于本报告快照局部重跑（沿用原阶段：${reviewStageMeta.label}）`"
            @click="retrySelected"
          >
            重跑已勾选审核点（<span class="tabular-nums">{{ selectedPointIds.length }}</span>）
          </el-button>

          <el-button
            v-if="allowPointRetry && needsRetry && !suppressLegacyResumeEntry"
            size="small"
            type="warning"
            plain
            :icon="RefreshRight"
            :loading="retrying"
            :disabled="!detail || isLive"
            :title="`基于本报告快照局部重跑未完成项（沿用原阶段：${reviewStageMeta.label}）`"
            @click="retryIncomplete"
          >
            局部重跑未完成项
          </el-button>

          <el-tooltip
            v-if="detail && standaloneReview"
            :content="`复用本报告当时保存的原件快照换规则重审（沿用原阶段：${reviewStageMeta.label}）`"
            placement="bottom"
            :show-after="200"
          >
            <el-button
              size="small"
              :disabled="!detail || isLive"
              data-context-reaudit-snapshot
              @click="goReaudit"
            >
              原件新规复审
            </el-button>
          </el-tooltip>

          <el-tooltip
            v-if="detail && standaloneReview"
            content="带入当前项目与资料库材料发起新版材料复核，可替换补件或上传签章终稿"
            placement="bottom"
            :show-after="200"
          >
            <el-button
              size="small"
              :type="selectedPointIds.length > 0 ? 'default' : 'primary'"
              :plain="selectedPointIds.length > 0"
              :disabled="!detail || isLive"
              data-context-reaudit-materials
              @click="goNewMaterialReaudit"
            >
              新版材料复核
            </el-button>
          </el-tooltip>

          <el-button
            v-if="detail && reportDeleteState.canDelete"
            size="small"
            type="danger"
            plain
            :icon="Delete"
            :loading="deleting"
            :disabled="deleting"
            data-report-detail-delete
            @click="onDeleteReport"
          >
            删除报告
          </el-button>

          <el-tooltip
            v-else-if="detail && reportDeleteState.blockReason"
            :content="reportDeleteState.blockReason"
            placement="bottom"
          >
            <span
              class="swiss-badge is-neutral report-delete-blocked"
              data-report-delete-blocked
              :title="reportDeleteState.blockReason"
            >
              <el-icon><Lock /></el-icon>
              <span class="report-delete-blocked-text">不可删除：{{ reportDeleteState.blockReason }}</span>
            </span>
          </el-tooltip>

          <el-dropdown trigger="click" @command="handleMoreCommand">
            <el-button size="small" :icon="MoreFilled" aria-label="更多操作">更多</el-button>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item command="refresh" :icon="Refresh">刷新报告</el-dropdown-item>
                <el-dropdown-item
                  v-if="allowPointRetry && !needsRetry && !suppressLegacyResumeEntry"
                  command="retryIncomplete"
                  :icon="RefreshRight"
                  :disabled="!detail || isLive || retrying"
                >
                  局部重跑未完成项
                </el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
        </div>
      </div>
    </header>

    <el-alert v-if="reportOffline" type="warning" title="报告暂未同步，正在重连" show-icon :closable="false" />
    <el-alert v-else-if="loadError && !detail" type="error" :title="loadError" show-icon :closable="false">
      <el-button size="small" @click="manualRefresh">重试</el-button>
    </el-alert>

    <template v-if="detail">
      <section
        v-if="detail.can_combine"
        class="report-scope tabular-nums"
        data-report-scope
        :data-combined="combined"
        aria-label="自检报告范围"
      >
        <template v-if="combined">
          <strong>完整自检报告（只读）</strong>
          <span>共 {{ detail.points.length }} 个审核点，本次重跑 {{ rerunIds.size }} 个，其余 {{ detail.points.length - rerunIds.size }} 个沿用原报告快照。</span>
          <span v-if="detail.can_reconcile && !fastReview">有 {{ detail.disagreement_count }} 个分歧项。请点「查看本次重跑」后发起综合复核。</span>
        </template>
        <template v-else>
          <strong>本次重跑</strong>
          <span>当前显示本次重跑的 {{ detail.points.length }} 个审核点。完整报告包含沿用快照的结果。</span>
        </template>
        <el-button
          type="primary"
          size="small"
          :plain="combined"
          :disabled="retrying"
          data-switch-report-view
          @click="switchReportView"
        >
          {{ combined ? '查看本次重跑' : '查看完整报告' }}
        </el-button>
      </section>

      <section
        v-if="legacySelfCheck || fastReview"
        class="report-scope tabular-nums"
        :data-fast-review-scope="fastReview || undefined"
        :data-strict-review-scope="legacySelfCheck || undefined"
        aria-label="自检范围"
      >
        <strong>{{ fastReview ? '历史初筛' : '仅自检' }} · 不送审</strong>
        <span v-if="fastReview">初筛按区间分类，无法确认每条规则已逐片核验。</span>
        <button
          v-if="detail.parent_audit_id && !detail.parent_audit?.is_deleted && !detail.parent_audit?.is_purged"
          class="report-link-btn"
          type="button"
          :title="detail.parent_audit?.title"
          @click="goAudit(detail.parent_audit_id)"
        >
          查看来源报告
        </button>
        <button
          v-if="comparisonCount"
          type="button"
          class="report-link-btn"
          data-show-comparisons
          @click="openComparisons"
        >
          对照原判断（{{ comparisonCount }} 项）
        </button>
        <el-button
          v-if="canContinueReview"
          data-continue-review
          type="primary"
          size="small"
          :loading="retrying"
          @click="confirmContinueReview"
        >
          {{ legacySelfCheck ? '继续审核' : '重新审核' }}
        </el-button>
      </section>

      <section v-if="uniformCount" class="report-scope uniform-note" data-uniform-notice>
        <span>有 {{ uniformCount }} 个审核点，区间展开后全部 {{ coverage?.rule_review?.total_units }} 个切片都显示同一分类。请结合原文核对这些结论。</span>
        <button type="button" class="report-link-btn" @click="openResultsWithVerdict('__uniform__')">
          查看这 {{ uniformCount }} 项
        </button>
      </section>

      <section
        v-if="canReconcile || reconciliation"
        class="report-scope tabular-nums"
        data-reconcile-scope
        aria-label="分歧项综合复核"
      >
        <template v-if="reconciliation">
          <strong>综合复核 · 仅自检</strong>
          <span>共 {{ detail.points.length }} 个审核点，仅复核分歧项，其余沿用原结果。不送审。</span>
          <span v-if="canReconcile">仍有 {{ detail.disagreement_count }} 项未完成。</span>
          <span v-else-if="detail.disagreement_count">本次复核 {{ detail.disagreement_count }} 项。</span>
          <button
            v-if="detail.parent_audit_id && !detail.parent_audit?.is_deleted && !detail.parent_audit?.is_purged"
            class="report-link-btn"
            type="button"
            :title="detail.parent_audit?.title"
            @click="goAudit(detail.parent_audit_id)"
          >
            查看来源报告
          </button>
          <button
            v-if="comparisonCount"
            type="button"
            class="report-link-btn"
            data-show-comparisons
            @click="openComparisons"
          >
            对照原判断（{{ comparisonCount }} 项）
          </button>
        </template>
        <template v-else>
          <strong>分批判断不一致</strong>
          <span>完整自检报告中有 {{ detail.disagreement_count }} 个分歧项，可用各批证据和原判断生成新的自检报告。</span>
        </template>
        <el-button
          v-if="canReconcile"
          data-reconcile-disagreements
          type="primary"
          size="small"
          :loading="retrying"
          @click="confirmReconciliation"
        >
          {{ reconciliation ? '继续复核未完成项' : '综合复核分歧项' }}
        </el-button>
      </section>

      <ApprovalSourceCard
        v-if="standaloneReview"
        :key="detail.id + ':' + approvalRefreshTick"
        kind="audit"
        :source-id="detail.id"
        :task-status="currentTaskStatus || detail.status"
        :ai-summary-label="conclusionBadges.map((b) => b.label).join(' · ')"
        :ai-detail-text="selectionCountsSummary"
        :review-stage="detail.review_stage"
        :initial-project-id="detail.project_id"
        :preferred-supersedes-id="detail.supersedes_id || undefined"
        :block-submit-reason="pendingTableSubmitBlockReason"
        :compact="isDirCheckMode"
        @updated="onApprovalSourceUpdated"
        @request-new-version="onRequestNewVersionFromApproval"
      />

      <TaskProgress v-if="isLive" :task="progress" :kind="detail.mode" :disconnected="progressOffline">
        <el-button type="danger" plain size="small" :icon="Close" :loading="cancelling" @click="onCancel">
          取消审核
        </el-button>
      </TaskProgress>
      <AuditCoveragePanel
        v-else
        :key="detail.id"
        :coverage="coverage"
        :snapshots="snapshotRows"
        :unfinished="needsRetry"
        :fast-review="fastReview"
        :per-point-review="perPointReview"
        :has-pending-tables="hasPendingTableGap"
        :table-review="detail.table_review"
        :synthesis-steps="detail"
        :retrying="retrying"
        :can-resume="canResumeFullText && !suppressLegacyResumeEntry"
        @resume="confirmFullText"
        @open-snapshot="openSnapshot"
      />

      <AuditResumePanel
        v-if="standaloneReview && !combined"
        :key="'resume-' + detail.id"
        :audit-id="detail.id"
        :can-resume-in-place="canResumeInPlace"
        :resume-block-reason="detail.resume_block_reason"
        :current-attempt-id="detail.current_attempt_id"
        :resume-root-id="detail.resume_root_id"
        :resume-attempts="detail.resume_attempts"
        :remaining-points="detail.remaining_points"
        :pending-tables="effectivePendingTables"
        :model-label="modelDisplayLabel"
        :is-live="isLive"
        :resuming="retrying"
        @resume="confirmResumeInPlace"
        @open-attempt="goAudit"
      />

      <AuditAppliedRulesPanel
        :key="'rules-' + detail.id + ':' + String(combined)"
        :report="detail"
        :is-live="isLive"
        :point-states="effectivePointStates"
        :progress-version="progress?.results_version ?? null"
        @inspect-result="openRuleInResults"
      />

      <AuditEvidenceIndexPanel
        v-if="detail.evidence_index && !isLive"
        :key="'eidx-' + detail.id"
        :evidence-index="detail.evidence_index"
        :points="detail.points"
        :results="detail.results"
        :materials="detail.materials"
        @select-rule="openRuleInResults"
        @open-material="openMaterialFromEvidenceIndex"
      />

      <AuditModelDiagnostics
        v-if="showModelDiagnostics"
        :key="'diag-' + detail.operation_id"
        :trace-id="detail.operation_id"
        :issues="detail.model_issues"
        :omitted="detail.model_issues_omitted"
        :retries="detail.model_retries"
        :default-open="modelDiagnosticsDefaultOpen"
      />
      <TableScorePanel
        v-if="detail.table_review && !isLive"
        :key="'score-' + detail.id"
        :review="detail.table_review"
        @citation="(ref, refs, title) => openCitation(ref, { title, citations: refs })"
      />

      <!-- Top Bar: Delivery-Only Readbar + View Switcher -->
      <div class="top-nav-row">
        <div
          v-if="activeTab === 'snapshots' && !isOverviewSelected && !isContractDirSelected"
          class="readbar"
          role="group"
          aria-label="按验收材料解析状态筛选（不含合同依据）"
        >
          <button
            v-for="rb in READBAR_ITEMS"
            :key="rb.key"
            type="button"
            :aria-pressed="!isOverviewSelected && pkgFilter.readability === rb.key"
            @click="selectReadability(rb.key)"
          >
            {{ rb.label }}
            <b>{{ deliveryReadabilityCountMap[rb.key] }}</b>
          </button>
        </div>
        <div v-else-if="activeTab === 'snapshots' && isContractDirSelected" class="view-context-hint muted">
          合同仅作条款依据，不计入交付统计。
        </div>
        <div v-else-if="activeTab === 'results'" class="view-context-hint muted">
          <span v-if="allowPointRetry">勾选审核点可局部重跑。</span>可展开详情或查看核验依据。
        </div>

        <nav class="view-switcher" aria-label="报告视图切换">
          <button
            type="button"
            class="view-tab"
            data-view-tab="overview"
            :class="{ active: activeTab === 'snapshots' && isOverviewSelected }"
            :aria-pressed="activeTab === 'snapshots' && isOverviewSelected"
            @click="openBatchOverview"
          >
            问题与改法
          </button>
          <button
            type="button"
            class="view-tab"
            data-view-tab="directory"
            :class="{ active: activeTab === 'snapshots' && !isOverviewSelected }"
            :aria-pressed="activeTab === 'snapshots' && !isOverviewSelected"
            @click="switchViewTab('snapshots')"
          >
            按目录核查
            <span class="tabular-nums">({{ effectiveMaterialCount }})</span>
          </button>
          <button
            type="button"
            class="view-tab"
            data-view-tab="results"
            :class="{ active: activeTab === 'results' }"
            :aria-pressed="activeTab === 'results'"
            @click="switchViewTab('results')"
          >
            逐点核验明细
            <span class="tabular-nums">({{ results.length }})</span>
          </button>
          <button
            type="button"
            class="view-tab"
            data-view-tab="cross"
            :class="{ active: activeTab === 'cross' }"
            :aria-pressed="activeTab === 'cross'"
            @click="switchViewTab('cross')"
          >
            跨材料矛盾
            <span class="tabular-nums">({{ crossTabCountLabel }})</span>
          </button>
          <button
            type="button"
            class="view-tab"
            data-view-tab="noncontract"
            :class="{ active: activeTab === 'noncontract' }"
            :aria-pressed="activeTab === 'noncontract'"
            @click="switchViewTab('noncontract')"
          >
            非合同项
            <span class="tabular-nums">({{ findingCount(detail.non_contract_items?.length) }})</span>
          </button>
        </nav>
      </div>

      <!-- VIEW 1: Overview OR Directory Review -->
      <div
        v-if="activeTab === 'snapshots'"
        ref="surfaceRef"
        class="surface"
        :class="{
          'is-overview': isOverviewSelected,
          'is-dir-check': !isOverviewSelected,
          'has-dir-tree': !isOverviewSelected && showDirTreeInCheck,
          'has-detail-open': !isOverviewSelected && Boolean(selectedPkgFile),
        }"
        :data-pane="mobilePane"
      >
        <ReportDirectoryPane
          v-if="!isOverviewSelected && showDirTreeInCheck"
          :nodes="visibleDirectoryNodes"
          :expanded-dirs="expandedDirs"
          :selected-dir="pkgFilter.dir"
          :is-overview-selected="isOverviewSelected"
          :all-dirs-expanded="allDirsExpanded"
          :has-expandable-dirs="expandableDirKeys.length > 0"
          @toggle-all="toggleAllDirs"
          @close="showDirTreeInCheck = false"
          @toggle-expand="toggleDirExpand"
          @select-node="onTreeNodeRowClick"
        />

        <ReportOverviewPanel
          v-if="isOverviewSelected"
          :report="detail"
          :read-only="!standaloneReview"
          :is-live="isLive"
          :needs-retry="needsRetry"
          :allow-point-retry="allowPointRetry && !suppressLegacyResumeEntry"
          :retrying="retrying"
          :task-run-label="taskRunBadge.label"
          :contract-count="effectiveContractCount"
          :delivery-count="effectiveMaterialCount"
          :contract-summary="contractSummary"
          :has-unreadable-contract-diagnostic="hasUnreadableContractDiagnostic"
          :effective-unreadable-contract-count="effectiveUnreadableContractCount"
          :file-meta-by-id="overviewFileMetaById"
          :contract-file-ids="snapshotIndexes.contractFileIdSet"
          :review-stage="reviewStageMeta.value"
          :review-stage-guidance="reviewStageMeta.guidance"
          :live-progress="isLive ? liveStageSummary : null"
          @open-citation="openCitation"
          @open-in-directory="openFileFromOverview"
          @open-directory-root="(part) => selectDirectory(part === 'contract' ? CONTRACT_ROOT_KEY : DELIVERY_ROOT_KEY)"
          @open-results="openResultsWithVerdict"
          @open-cross="switchViewTab('cross')"
          @open-rule="openRuleInResults"
          @retry-incomplete="retryIncomplete"
          @new-audit-current-materials="goNewAuditWithCurrentMaterials"
          @review-current-materials="goNewMaterialReaudit"
        />

        <template v-else>
          <ReportDirectoryTable
            ref="directoryTableRef"
            :is-contract-dir-selected="isContractDirSelected"
            :delivery-count="deliveryFiles.length"
            :contract-count="contractFiles.length"
            :show-dir-tree-in-check="showDirTreeInCheck"
            :active-sub-dir-label="activeSubDirLabel"
            :selected-dir="pkgFilter.dir"
            :filtered-count="filteredPackageFiles.length"
            :raw-zip-containers="rawZipContainers"
            :downloading-id="downloadingId"
            :keyword="pkgFilter.keyword"
            :verify-filter="pkgFilter.verify"
            :verify-filter-count-map="verifyFilterCountMap"
            :has-active-check-filters="hasActiveCheckFilters"
            :all-directory-nodes="allDirectoryNodes"
            :unlinked-package-findings="unlinkedPackageFindings"
            :page-rows="filePage.rows"
            :page="filePage.page"
            :size="filePage.size"
            :total="filePage.total"
            :selected-file-uid="selectedPkgFile?.uid ?? ''"
            :has-detail-open="Boolean(selectedPkgFile)"
            :duplicate-filename-count-map="duplicateFilenameCountMap"
            @switch-partition="switchCheckPartition"
            @toggle-dir-tree="toggleDirTreePanel"
            @clear-subdir="clearSubDirFilter"
            @download-snapshot="downloadSnapshot"
            @update:keyword="pkgFilter.keyword = $event"
            @update:verify-filter="pkgFilter.verify = $event"
            @reset-filters="resetPkgFilters"
            @select-directory="selectDirectory"
            @open-results="openResultsWithVerdict"
            @select-file="selectPkgFile"
            @open-file-finding="openFileFinding"
            @open-overview="openBatchOverview"
            @update:page="filePage.page = $event"
            @update:size="filePage.size = $event"
          />

          <FileReviewDetailPanel
            v-if="selectedPkgFile"
            ref="detailPanelRef"
            class="detail"
            :report="detail"
            :file="selectedPkgFile"
            :position="selectedFilePosition"
            :active-finding-index="selectedCheckIndex ?? 0"
            :contract-file-ids="snapshotIndexes.contractFileIdSet"
            :file-name-by-id="snapshotIndexes.allFileNameById"
            :downloading-id="downloadingId"
            :can-view-contract-snapshot="canViewContractSnapshot(selectedPkgFile)"
            :some-unreadable-some-readable="contractSummary.someUnreadableSomeReadable"
            @close="closeFileInspector"
            @step-file="stepSelectedFile"
            @select-finding="onSelectFinding"
            @open-snapshot="openSnapshot"
            @download-file="downloadSnapshot"
            @open-citation="openCitation"
          />
        </template>
      </div>

      <!-- VIEW 2: 逐点核验明细 -->
      <div v-else-if="activeTab === 'results'" ref="resultSurface" class="secondary-surface">
        <div class="results-toolbar">
          <label v-if="allowPointRetry && selectableFilteredPointIds.length" class="results-select-all">
            <input
              type="checkbox"
              class="point-select-checkbox"
              :checked="allFilteredPointsSelected"
              :indeterminate="someFilteredPointsSelected"
              aria-label="全选当前筛选审核点"
              @change="toggleSelectAllFilteredPoints"
            />
            <span>全选</span>
          </label>
          <el-checkbox
            v-if="reconciliation || ((fastReview || legacySelfCheck) && comparisonCount)"
            v-model="filters.reconciledOnly"
            size="small"
          >
            {{ reconciliation ? '只看复核项' : '只看有原判断的项' }}
          </el-checkbox>
          <el-select v-model="filters.verdict" size="small" placeholder="核验结论" clearable style="width: 144px">
            <el-option v-if="uniformCount" value="__uniform__" label="切片分类相同" />
            <el-option v-for="o in VERDICT_OPTIONS" :key="o.value" :label="o.label" :value="o.value" />
          </el-select>
          <el-select v-model="filters.rule_type" size="small" placeholder="规则类型" clearable style="width: 124px">
            <el-option label="必审点" value="mandatory" />
            <el-option label="自定义点" value="custom" />
          </el-select>
          <el-select v-model="filters.severity" size="small" placeholder="严重程度" clearable style="width: 144px">
            <el-option v-for="o in SEVERITY_OPTIONS" :key="o.value" :label="o.label" :value="o.value" />
          </el-select>
          <el-input
            v-model="filters.keyword"
            size="small"
            placeholder="搜索编号 / 标题 / 结论 / 改法"
            clearable
            :prefix-icon="Search"
            style="width: 240px"
            @input="filters.linkedPoint = ''"
            @clear="filters.linkedPoint = ''"
          />
          <button v-if="hasResultFilters" type="button" class="report-link-btn" @click="resetResultFilters">
            清空筛选
          </button>
          <span class="toolbar-count tabular-nums muted">
            显示 {{ filteredResultEntries.length }} 项
            <template v-if="selectedPointIds.length > 0"> · 已选 {{ selectedPointIds.length }} 项</template>
          </span>
        </div>

        <div
          v-if="resultsIncompleteSummary.hasSystemFailure"
          class="results-incomplete-notice tabular-nums"
          data-results-incomplete-notice
        >
          <span>{{ SYSTEM_VERIFICATION_FAILURE_NOTICE }}</span>
          <span
            v-for="entry in resultsIncompleteSummary.counts"
            :key="entry.category.key"
            class="point-failure-cat"
            :class="`is-${entry.category.key}`"
          >
            {{ entry.category.label }} {{ entry.count }}
          </span>
        </div>

        <div v-if="filteredResultEntries.length" class="results-list">
          <FindingCard
            v-for="entry in resultPage.rows"
            :key="`${auditId}:${entry.key}`"
            variant="result"
            :point-id="entry.row.point_id"
            :verdict="entry.row.verdict"
            :citation-title="formatCitationContextTitle(entry.row.code, entry.row.title)"
            :citation-verdict="entry.row.verdict"
            :resolved="entry.resolved"
            :contract-basis="entry.contractBasis"
            :citations="entry.citations"
            :show-extra-action="Boolean(allowPointRetry && pointNeedsRetry(entry.row) && entry.row.point_id)"
            empty-quote-fallback="点击右上角加载完整片段原文"
            @open-citation="openCitation"
          >
            <template #head>
              <strong v-if="fastReview" data-fast-origin>初筛结论</strong>
              <strong v-else-if="perPointReview" data-strict-origin>{{
                pointNeedsRetry(entry.row) ? '核验未完成' : entry.row.method === 'rule' ? '规则核验结论' : '跨材料综合结论'
              }}</strong>
              <strong v-else-if="reconciliation" data-reconcile-origin>
                {{ entry.row.original_result ? '综合复核结论' : '沿用原结果' }}
              </strong>
              <span v-if="(entry.row.omitted_related ?? 0) > 0" class="point-sev-tag" data-omitted-related>
                {{ entry.row.omitted_related }} 个同组原片未附入综合
              </span>
              <span v-if="entry.row.synthesis_review_required" class="point-sev-tag" data-synthesis-review>
                综合证据需人工复核
              </span>
              <span v-if="uniformCount && entry.row.uniform_check" class="point-sev-tag" data-uniform-check>
                全部切片标为「{{ uniformLabels[entry.row.uniform_check] }}」
              </span>
              <label v-if="allowPointRetry" class="point-check-wrap">
                <input
                  type="checkbox"
                  class="point-select-checkbox"
                  :checked="selectedPointIdSet.has(entry.row.point_id)"
                  :disabled="!entry.row.point_id"
                  :aria-label="`选择审核点 ${displayRuleTitle(entry.row.title, entry.row.code)}`"
                  @change="togglePointSelection(entry.row.point_id)"
                />
              </label>

              <span class="pill" :class="verdictPill(entry.row.verdict).cls">
                <el-icon class="pill-icon"><component :is="verdictPill(entry.row.verdict).icon" /></el-icon>
                <span>{{ verdictPill(entry.row.verdict).label }}</span>
              </span>

              <span v-if="entry.row.severity" class="point-sev-tag">{{ severityLabel(entry.row.severity) }}</span>
              <span v-if="combined" class="point-sev-tag" data-result-origin>
                {{ rerunIds.has(entry.row.point_id) ? '本次重跑' : '沿用快照' }}
              </span>
              <span v-if="visibleRuleCode(entry.row.code)" class="point-code mono-text tabular-nums muted">{{
                visibleRuleCode(entry.row.code)
              }}</span>
              <span v-if="entry.row.basis_scope" class="point-sev-tag">{{
                entry.row.basis_scope === 'project_contract' ? '项目合同规则' : '内部规则 · 合同未定位'
              }}</span>
              <span
                class="point-locator-title muted"
                :title="displayRuleTitle(entry.row.title, entry.row.code)"
              >{{ displayRuleTitle(entry.row.title, entry.row.code) }}</span>

              <span class="point-meta-inline muted">
                <span>{{ entry.row.rule_type === 'mandatory' ? '规则库必审' : '自定义' }}</span>
                <span
                  v-if="formatCheckMethodLabel(entry.row.check_method)"
                  data-result-check-method
                  :data-check-method="entry.row.check_method"
                >{{ formatCheckMethodLabel(entry.row.check_method) }}</span>
                <span v-else>{{ formatAuditMethod(entry.row.method).label }}</span>
                <span v-if="entry.reviewGroup" data-result-review-group>{{ entry.reviewGroup }}</span>
                <span v-if="entry.row.category && !isInternalRuleCode(entry.row.category)">{{
                  entry.row.category
                }}</span>
                <span v-if="formatDiagnosticCode(entry.row.diagnostic_code)" data-result-diagnostic-code>{{
                  formatDiagnosticCode(entry.row.diagnostic_code)
                }}</span>
                <span
                  v-if="(entry.row.verdict === 'incomplete' || pointNeedsRetry(entry.row)) && resolveResultDiagnostic(entry.row)"
                  class="point-failure-cat"
                  :class="`is-${resolveResultDiagnostic(entry.row)!.category.key}`"
                  :data-failure-category="resolveResultDiagnostic(entry.row)!.category.key"
                >{{ resolveResultDiagnostic(entry.row)!.category.label }}</span>
                <span
                  v-if="resolveResultDiagnostic(entry.row)?.distinctSectionErrorLabel"
                  class="point-section-error"
                  data-synthesis-section-error
                >分段原因：{{ resolveResultDiagnostic(entry.row)!.distinctSectionErrorLabel }}</span>
                <span
                  v-if="textSourceLabel(entry.resolved.textSource)"
                  class="point-source-tag"
                  data-text-source
                >{{ textSourceLabel(entry.resolved.textSource) }}</span>
              </span>
            </template>

            <template #body-prefix>
              <p v-if="(entry.row.synthesis_sections ?? 0) > 0" class="muted tabular-nums" data-synthesis-sections>
                分段综合 · 已核 {{ entry.row.synthesis_sections_done ?? '待统计' }} / {{ entry.row.synthesis_sections }} 段
                <span v-if="entry.row.synthesis_units != null"> · 计划核对 {{ entry.row.synthesis_units }} 个原片</span>
                <span v-if="entry.row.synthesis_direct_units != null"> · 终审直接附入 {{ entry.row.synthesis_direct_units }} 个原片</span>
                <span v-if="pointNeedsRetry(entry.row)"> · 综合未完成</span>
              </p>
              <p
                v-if="(entry.row.verdict === 'incomplete' || pointNeedsRetry(entry.row)) && resolveResultDiagnostic(entry.row)"
                class="result-failure-note"
                :class="resolveResultDiagnostic(entry.row)!.isSystemFailure ? 'is-system' : 'is-material'"
                data-result-failure-note
                :data-failure-category="resolveResultDiagnostic(entry.row)!.category.key"
              >
                <strong>{{ resolveResultDiagnostic(entry.row)!.category.label }}</strong>：{{
                  resolveResultDiagnostic(entry.row)!.category.description
                }}
              </p>
              <p v-if="pointEvidenceIndex(entry.row.point_id)" class="muted tabular-nums" data-point-evidence-index>
                证据索引 · 已核 {{ pointEvidenceIndex(entry.row.point_id)!.checkedUnits }} 个原片 · 相关 {{
                  pointEvidenceIndex(entry.row.point_id)!.relatedUnits
                }} 个（含同组上下文）<template v-if="pointEvidenceIndex(entry.row.point_id)!.conflictUnits > 0">
                  · 直接冲突 {{ pointEvidenceIndex(entry.row.point_id)!.conflictUnits }} 个</template
                ><template v-if="pointEvidenceIndex(entry.row.point_id)!.uncertainUnits > 0">
                  · 待核 {{ pointEvidenceIndex(entry.row.point_id)!.uncertainUnits }} 个</template
                >
              </p>
            </template>

            <template #actions-extra>
              <button
                v-if="allowPointRetry && pointNeedsRetry(entry.row) && entry.row.point_id"
                type="button"
                class="report-link-btn"
                data-rerun-point
                :disabled="isLive || retrying"
                @click="doRetry([entry.row.point_id])"
              >
                <el-icon><RefreshRight /></el-icon>
                <span>局部重跑</span>
              </button>
            </template>

            <template #after>
              <AuditOriginalResult
                v-if="entry.row.original_result"
                :original="entry.row.original_result"
                :diagnostic="formatOriginalDiagnostic(entry.row.original_result)"
                @open="openOriginalCitation(entry.row, $event)"
              />
            </template>
          </FindingCard>
        </div>
        <p v-else class="empty-placeholder pad-empty">暂无核验结果</p>
        <ListPagination v-model:page="resultPage.page" v-model:size="resultPage.size" :total="resultPage.total" />
      </div>

      <!-- VIEW 3: 跨材料矛盾 -->
      <div v-else-if="activeTab === 'cross'" class="secondary-surface pad-body">
        <div
          v-if="crossFindingEntries.length || crossBridgeLeads.length"
          class="cross-summary-strip tabular-nums"
          data-cross-summary-strip
        >
          <span class="cross-summary-badge is-confirmed" data-cross-confirmed-count>
            已确认跨材料矛盾：<strong>{{ crossFindingEntries.length }}</strong> 项
          </span>
          <span
            v-if="crossBridgeLeads.length"
            class="cross-summary-badge is-leads"
            data-cross-bridge-leads-count
          >
            待核跨材料桥接线索：<strong>{{ crossBridgeLeads.length }}</strong> 条
          </span>
        </div>

        <p
          v-if="findingProgress && (crossFindingEntries.length || crossBridgeLeads.length)"
          class="empty-placeholder is-inline-warn"
          data-cross-incomplete-empty
        >
          跨材料综合尚未完成，尚不能判定不存在矛盾（尚不能判断材料间是否存在矛盾）。
        </p>

        <section v-if="crossFindingEntries.length" class="cross-section-block" data-cross-confirmed-section>
          <h3 v-if="crossBridgeLeads.length" class="cross-section-heading">
            已确认跨材料矛盾（{{ crossFindingEntries.length }}）
          </h3>
          <div class="report-finding-cards">
            <FindingCard
              v-for="entry in crossPage.rows"
              :key="`${auditId}:${entry.key}`"
              variant="special"
              special-kind="cross"
              :code="entry.code"
              :title="entry.raw.title"
              :citation-title="formatCitationContextTitle(entry.code, entry.raw.title)"
              citation-verdict="fail"
              :resolved="entry.resolved"
              :citations="entry.citations"
              @open-citation="openCitation"
            />
          </div>
          <ListPagination v-model:page="crossPage.page" v-model:size="crossPage.size" :total="crossPage.total" />
        </section>

        <section v-if="crossBridgeLeads.length" class="cross-section-block" data-cross-bridge-leads>
          <h3 class="cross-section-heading">
            待核跨材料桥接线索（{{ crossBridgeLeads.length }}）
          </h3>
          <p v-if="!crossFindingEntries.length" class="cross-leads-hint">
            尚未形成已确认跨材料矛盾，但系统已检出以下跨材料冲突或待核桥接线索，请逐跳核对全链原文快照。
          </p>
          <div class="report-finding-cards">
            <article
              v-for="lead in crossBridgeLeads"
              :key="lead.key"
              class="report-basis-card is-bridge-lead"
              data-cross-bridge-lead
              :data-bridge-status="lead.status"
            >
              <div class="point-card-head">
                <span class="pill" :class="lead.status === 'conflict' ? 'fail' : 'review'">
                  <el-icon class="pill-icon">
                    <CircleCloseFilled v-if="lead.status === 'conflict'" />
                    <QuestionFilled v-else />
                  </el-icon>
                  <span>{{ lead.statusLabel }}</span>
                </span>
                <span class="point-locator-title">{{ lead.label }}</span>
                <span class="point-source-tag">待核桥接线索</span>
              </div>

              <div v-if="lead.hops.length" class="bridge-lead-chain" data-bridge-chain>
                <template v-for="(hop, hi) in lead.hops" :key="`${lead.key}-chain-${hop.fileId}-${hi}`">
                  <span v-if="hi > 0" class="bridge-chain-arrow" aria-hidden="true">→</span>
                  <button
                    type="button"
                    class="report-link-btn bridge-chain-file-btn"
                    :data-bridge-chain-file="hop.fileId"
                    @click="openCrossBridgeHopSnapshot(hop)"
                  >
                    {{ hop.fileName }}
                  </button>
                </template>
              </div>

              <p v-if="lead.quote" class="finding-verbatim-text is-reason" data-bridge-lead-quote>
                {{ lead.quote }}
              </p>

              <ol v-if="lead.hops.length" class="bridge-lead-hops" data-bridge-hops>
                <li
                  v-for="(hop, hi) in lead.hops"
                  :key="`${lead.key}-hop-${hop.fileId}-${hi}`"
                  class="bridge-lead-hop-card"
                  data-bridge-hop
                  :data-bridge-hop-file="hop.fileId"
                >
                  <div class="bridge-lead-hop-head">
                    <span class="bridge-hop-step">{{ hi + 1 }}</span>
                    <span v-if="hop.roleLabel" class="bridge-hop-role-tag">{{ hop.roleLabel }}</span>
                    <strong class="bridge-hop-filename">{{ hop.fileName }}</strong>
                    <span v-if="hop.locatorLabel" class="locator bridge-hop-locator" data-bridge-hop-locator>
                      {{ hop.locatorLabel }}
                    </span>
                    <button
                      type="button"
                      class="report-link-btn bridge-hop-jump-btn"
                      data-open-bridge-snapshot
                      @click="openCrossBridgeHopSnapshot(hop)"
                    >
                      查看快照原文 ›
                    </button>
                  </div>
                  <blockquote v-if="hop.quote" class="quote segment-text" data-bridge-hop-quote>
                    <mark class="quote-highlight">{{ hop.quote }}</mark>
                  </blockquote>
                </li>
              </ol>
            </article>
          </div>
        </section>

        <p
          v-if="!crossFindingEntries.length && !crossBridgeLeads.length && findingProgress"
          class="empty-placeholder"
          data-cross-incomplete-empty
        >
          跨材料综合尚未完成，尚不能判定不存在矛盾（尚不能判断材料间是否存在矛盾）。
        </p>
        <p v-else-if="!crossFindingEntries.length && !crossBridgeLeads.length" class="empty-placeholder">
          本报告未列出跨材料矛盾
        </p>
      </div>

      <!-- VIEW 4: 非合同项 -->
      <div v-else class="secondary-surface pad-body">
        <div v-if="nonContractEntries.length" class="report-finding-cards">
          <FindingCard
            v-for="entry in nonContractPage.rows"
            :key="`${auditId}:${entry.key}`"
            variant="special"
            special-kind="noncontract"
            :code="entry.code"
            :title="entry.raw.title"
            :citation-title="formatCitationContextTitle(entry.code, entry.raw.title)"
            citation-verdict="missing"
            :resolved="entry.resolved"
            :citations="entry.citations"
            @open-citation="openCitation"
          />
        </div>
        <p v-else-if="findingProgress" class="empty-placeholder">核验未完成，尚不能判断是否存在合同范围外的材料。</p>
        <p v-else class="empty-placeholder">本报告未列出非合同所需或冗余材料</p>
        <ListPagination
          v-model:page="nonContractPage.page"
          v-model:size="nonContractPage.size"
          :total="nonContractPage.total"
        />
      </div>

      <ReportParamsCollapse
        :detail="detail"
        :audit-id="auditId"
        :open="paramsCollapseOpen"
        :is-shared-workspace="authStore.isSharedWorkspace"
        :selection-counts-summary="selectionCountsSummary"
        :source-archive-names="sourceArchiveNames"
        :lineage="lineage"
        :effective-contract-count="effectiveContractCount"
        :effective-material-count="effectiveMaterialCount"
        :contract-files="contractFiles"
        :delivery-files="deliveryFiles"
        :raw-zip-containers="rawZipContainers"
        :downloading-id="downloadingId"
        @update:open="paramsCollapseOpen = $event"
        @go-audit="goAudit"
        @select-directory="selectDirectory"
        @open-snapshot="openSnapshot"
        @download-snapshot="downloadSnapshot"
        @select-file="selectPkgFile"
      />
    </template>

    <SnapshotTextDrawer
      ref="snapshotDrawerRef"
      :audit-id="auditId"
      :is-mobile="isMobile"
      :downloading-id="downloadingId"
      :fast-review="fastReview"
      :per-point-review="perPointReview"
      @download="downloadSnapshot"
    />
  </div>
</template>

<style scoped>
/* Report colors and layout */
.audit-report-page {
  --c-line: #dce2e7;
  --c-soft: #edf1f4;
  --c-muted: #586878;
  --c-ink: #233245;
  --c-blue: var(--brand-primary, #284b9a);
  --c-selected: #edf5fc;
  display: flex;
  flex-direction: column;
  gap: 10px;
  color: var(--c-ink);
  min-height: 100%;
  min-width: 0;
  max-width: 100%;
}

.audit-report-page h1,
.audit-report-page h2,
.audit-report-page h3,
.audit-report-page h4,
.audit-report-page p {
  margin: 0;
}

/* Header */
.report-head-block {
  display: flex;
  flex-direction: column;
}
.report-scope {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 12px;
  padding: 8px 14px;
  background: var(--c-selected);
  border-radius: var(--radius-md);
  font-size: 13px;
}
.report-scope.uniform-note {
  background: #fff8e8;
  color: #774909;
  border: 1px solid #efd9a7;
}
.report-scope strong {
  color: var(--c-blue);
}
.report-scope > .el-button {
  margin-left: auto;
}
.crumb {
  color: var(--c-muted);
  font-size: 12px;
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.crumb span {
  color: #99a6b1;
}
.crumb-back {
  appearance: none;
  border: 0;
  background: none;
  padding: 0;
  font: inherit;
  color: var(--c-blue);
  cursor: pointer;
}
.crumb-back:hover {
  text-decoration: underline;
}
.report-title-bar {
  margin-top: 8px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}
.report-title {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}
.report-title h1 {
  font-size: clamp(19px, 1.75vw, 25px);
  line-height: 1.3;
  letter-spacing: -0.02em;
  font-weight: 650;
  color: var(--text-primary, #18181b);
}
.header-badges {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}
.report-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.report-delete-blocked {
  max-width: 280px;
}
.report-delete-blocked-text {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* Top Bar: Delivery Readbar + View Switcher */
.top-nav-row {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  min-width: 0;
  max-width: 100%;
  border-bottom: 1px solid var(--c-line);
}
.readbar {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  min-width: 0;
  max-width: 100%;
  margin-bottom: -1px;
}
.readbar button {
  appearance: none;
  border: 0;
  border-bottom: 2px solid transparent;
  background: none;
  padding: 9px 12px 10px;
  font: inherit;
  color: #526170;
  font-size: 13px;
  white-space: nowrap;
  cursor: pointer;
}
.readbar button:first-child {
  padding-left: 6px;
}
.readbar b {
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  margin-left: 4px;
}
.readbar button:hover {
  background: #edf2f6;
}
.readbar [aria-pressed="true"] {
  color: var(--c-blue);
  border-bottom-color: var(--c-blue);
  font-weight: 650;
}
.view-context-hint {
  padding: 8px 2px;
  font-size: 12.5px;
  min-width: 0;
}
.view-switcher {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px;
  padding-bottom: 6px;
  min-width: 0;
  max-width: 100%;
}
.view-tab {
  appearance: none;
  border: 1px solid transparent;
  background: none;
  padding: 5px 10px;
  border-radius: 4px;
  font: inherit;
  font-size: 12.5px;
  color: var(--c-muted);
  cursor: pointer;
  white-space: nowrap;
}
.view-tab:hover {
  background: #edf2f6;
  color: var(--c-ink);
}
.view-tab.active {
  background: #ffffff;
  border-color: #ccd5dd;
  color: var(--c-blue);
  font-weight: 600;
}
.view-tab:focus:not(:focus-visible),
.readbar button:focus:not(:focus-visible),
.report-link-btn:focus:not(:focus-visible) {
  outline: none;
}

/* Main `.surface` Container */
.surface {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  height: clamp(460px, calc(100dvh - 228px), 1040px);
  min-width: 0;
  background: #ffffff;
  border: 1px solid #ccd5dd;
  border-radius: 5px;
  overflow: hidden;
}
.surface.is-overview {
  grid-template-columns: minmax(0, 1fr);
  height: auto;
  min-height: 280px;
  overflow: visible;
}
.surface.is-dir-check {
  grid-template-columns: minmax(0, 1fr);
  height: clamp(460px, calc(100dvh - 186px), 1040px);
}
.audit-report-page.is-dir-check-mode .report-title-bar {
  margin-top: 4px;
  gap: 8px;
}
.audit-report-page.is-dir-check-mode .report-title h1 {
  font-size: clamp(16.5px, 1.35vw, 19px);
  line-height: 1.25;
}
.audit-report-page.is-dir-check-mode .readbar button {
  padding: 6px 10px 7px;
  font-size: 12.5px;
}
.surface.is-dir-check.has-dir-tree:not(.has-detail-open) {
  grid-template-columns: clamp(200px, 17vw, 248px) minmax(0, 1fr);
}
.surface.is-dir-check.has-detail-open:not(.has-dir-tree) {
  grid-template-columns: minmax(0, 1fr) clamp(400px, 38vw, 520px);
}
.surface.is-dir-check.has-dir-tree.has-detail-open {
  grid-template-columns: clamp(188px, 15.5vw, 232px) minmax(0, 1fr) clamp(380px, 34vw, 480px);
}
.surface > * {
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
}
.surface.has-detail-open .files {
  border-right: 1px solid var(--c-line);
}

/* Secondary Views (`逐点核验明细` / `跨材料矛盾` / `非合同项`) */
.secondary-surface {
  background: #ffffff;
  border: 1px solid #ccd5dd;
  border-radius: 5px;
  overflow: hidden;
}
.secondary-surface.pad-body {
  padding: 18px;
}
.results-toolbar {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  padding: 12px 16px;
  border-bottom: 1px solid var(--c-line);
  background: #fafbfc;
}
.results-select-all {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--c-ink);
  cursor: pointer;
  user-select: none;
  padding-right: 4px;
}
.point-check-wrap {
  display: inline-flex;
  align-items: center;
  cursor: pointer;
  flex: none;
}
.point-select-checkbox {
  width: 14px;
  height: 14px;
  margin: 0;
  accent-color: var(--c-blue);
  cursor: pointer;
}
.toolbar-count {
  margin-left: auto;
  font-size: 12px;
}
.results-list {
  display: flex;
  flex-direction: column;
}
.point-sev-tag {
  display: inline-flex;
  align-items: center;
  padding: 0 6px;
  border-radius: 3px;
  font-size: 11px;
  line-height: 18px;
  color: var(--c-muted);
  background: #f3f5f7;
  border: 1px solid var(--c-line);
  white-space: nowrap;
}
.point-locator-title {
  font-size: 12.5px;
  font-weight: 520;
  line-height: 1.4;
  min-width: 0;
  overflow-wrap: anywhere;
  word-break: break-word;
}
.point-meta-inline {
  margin-left: auto;
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  font-size: 11.5px;
}
.point-meta-inline > span + span::before {
  content: "·";
  margin-right: 6px;
  color: #9aa7b3;
}
.point-meta-inline > .point-source-tag::before,
.point-meta-inline > .point-failure-cat::before,
.point-meta-inline > .point-section-error::before {
  content: none;
  margin-right: 0;
}
.results-incomplete-notice {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 8px;
  padding: 8px 12px;
  margin-bottom: 10px;
  border-radius: 5px;
  border: 1px solid #cddded;
  background: #eff5fb;
  color: #1e3a5f;
  font-size: 12.5px;
  line-height: 1.5;
}
.point-section-error {
  display: inline-flex;
  align-items: center;
  padding: 0 6px;
  border-radius: 3px;
  font-size: 11px;
  line-height: 17px;
  white-space: nowrap;
  color: #334155;
  background: #f1f5f9;
  border: 1px solid #d5dde7;
}
.result-failure-note {
  margin: 0;
  padding: 6px 9px;
  border-radius: 4px;
  font-size: 12px;
  line-height: 1.5;
  background: #f4f7fb;
  border: 1px solid #dce5f0;
  color: #334155;
}
.result-failure-note.is-material {
  background: #fdf8ee;
  border-color: #ebd1a7;
  color: #854d0e;
}
.pad-empty {
  padding: 24px 16px;
  color: var(--c-muted);
  font-size: 13px;
}

/* Cross-Material Bridge Leads */
.report-finding-cards {
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.cross-summary-strip {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  margin-bottom: 12px;
  padding: 8px 12px;
  border: 1px solid var(--c-line);
  border-radius: 5px;
  background: #f8fafc;
  font-size: 12.5px;
  color: var(--c-ink);
}
.cross-summary-badge {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}
.cross-summary-badge.is-leads {
  color: #925210;
}
.cross-section-block + .cross-section-block {
  margin-top: 16px;
}
.cross-section-heading {
  margin: 0 0 8px;
  font-size: 13.5px;
  font-weight: 600;
  color: var(--c-ink);
}
.cross-leads-hint {
  margin: 0 0 10px;
  font-size: 12.5px;
  color: var(--c-muted);
}
.empty-placeholder.is-inline-warn {
  margin: 0 0 12px;
  padding: 10px 12px;
  border-radius: 4px;
  background: #fdf8ee;
  border: 1px solid #ebd1a7;
  color: #925210;
  text-align: left;
}
.bridge-lead-chain {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  padding: 6px 10px;
  border-radius: 4px;
  background: #f8fafc;
  border: 1px solid var(--c-line);
  font-size: 12.5px;
}
.bridge-chain-arrow {
  color: var(--c-muted);
}
.bridge-chain-file-btn {
  font-weight: 600;
}
.bridge-lead-hops {
  list-style: none;
  margin: 2px 0 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.bridge-lead-hop-card {
  padding: 10px 12px;
  border: 1px solid var(--c-line);
  border-radius: 4px;
  background: #fafbfc;
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.bridge-lead-hop-head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  font-size: 12.5px;
}
.bridge-hop-step {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 18px;
  height: 18px;
  border-radius: 50%;
  background: #eef2f5;
  border: 1px solid var(--c-line);
  font-size: 11px;
  font-weight: 600;
  color: var(--c-ink);
  flex: none;
}
.bridge-hop-role-tag {
  font-size: 11px;
  font-weight: 600;
  padding: 0 6px;
  border-radius: 3px;
  color: var(--c-blue);
  background: #ebf0fa;
  line-height: 18px;
}
.bridge-hop-filename {
  font-weight: 600;
  color: var(--c-ink);
}
.bridge-hop-locator {
  margin: 0;
}
.bridge-hop-jump-btn {
  margin-left: auto;
}

/* Responsive Breakpoints */
@media (min-width: 801px) and (max-width: 1180px) {
  .surface.is-overview {
    grid-template-columns: minmax(0, 1fr);
  }
  .surface.is-dir-check.has-dir-tree:not(.has-detail-open) {
    grid-template-columns: 172px minmax(0, 1fr);
  }
  .surface.is-dir-check.has-detail-open:not(.has-dir-tree) {
    grid-template-columns: minmax(0, 1fr) 350px;
  }
  .surface.is-dir-check.has-dir-tree.has-detail-open {
    grid-template-columns: 156px minmax(0, 1fr) 320px;
  }
}

@media (max-width: 800px) {
  .report-title {
    gap: 8px;
  }
  .top-nav-row {
    flex-direction: column;
    align-items: stretch;
    gap: 8px;
  }
  .readbar {
    gap: 2px;
    margin-bottom: 0;
    border-bottom: 1px solid var(--c-soft);
  }
  .readbar button {
    padding: 7px 7px;
    font-size: 12px;
  }
  .view-switcher {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 6px;
    width: 100%;
    padding-bottom: 8px;
  }
  .view-tab {
    width: 100%;
    min-width: 0;
    padding: 6px 6px;
    font-size: 12px;
    text-align: center;
    white-space: normal;
    line-height: 1.3;
    border-color: var(--c-line);
    background: #fafbfc;
  }
  .view-tab.active {
    background: #ffffff;
    border-color: var(--c-blue);
  }
  .results-toolbar > * {
    max-width: 100%;
  }
  .surface {
    display: flex;
    flex-direction: column;
    height: clamp(420px, calc(100dvh - 210px), 960px);
  }
  .surface.is-overview {
    height: auto;
  }
  .surface > .folders,
  .surface:not(.is-overview)[data-pane="list"] > .detail,
  .surface:not(.is-overview)[data-pane="detail"] > .files {
    display: none;
  }
  .surface > .files,
  .surface > .detail {
    flex: 1;
    border: 0;
  }
}

@media (forced-colors: active) {
  .pill,
  .swiss-badge,
  .readbar [aria-pressed="true"],
  .quote-highlight {
    forced-color-adjust: none;
    border: 1px solid ButtonText;
  }
}
</style>
