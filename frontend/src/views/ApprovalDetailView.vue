<script setup lang="ts">
import ListPagination from '@/components/ListPagination.vue'
import { useListPage } from '@/utils/listPagination'
import { formatManualReviewLocations } from '@/utils/readability'
import { documentConclusionLabel } from '@/api/documentCenter'
import { computed, nextTick, onBeforeUnmount, reactive, ref, watch, type Component } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  ArrowLeft,
  CircleCheckFilled,
  CircleCloseFilled,
  Clock,
  Collection,
  Document,
  DocumentChecked,
  EditPen,
  FolderOpened,
  InfoFilled,
  QuestionFilled,
  Reading,
  Refresh,
  RefreshRight,
  Setting,
  Stamp,
  WarnTriangleFilled,
  WarningFilled,
} from '@element-plus/icons-vue'
import {
  getApprovalDetail,
  listAdminApprovalProjects,
  postApprovalAction,
  submitApprovalSource,
} from '@/api/approvals'
import { ApiError, getErrorMessage as errMsg } from '@/api/http'
import { useAuthStore } from '@/stores/auth'
import type {
  ApprovalActionPayload,
  ApprovalCitationItem,
  ApprovalDecisionAction,
  ApprovalDecisionItem,
  ApprovalDetail,
  ApprovalExceptionItem,
  ApprovalFileItem,
  ApprovalItem,
  ApprovalProjectItem,
  ApprovalSubmitAction,
  PriorExceptionAction,
  PriorExceptionDecisionItem,
} from '@/api/types'
import {
  SEVERITY_META,
  formatActorLabel,
  formatDateTime,
  isInternalRuleCode,
  isTableHeaderOnlyCitation,
} from '@/utils/format'
import { normalizeReviewStage } from '@/utils/reviewStage'
import {
  classifyApprovalFiles,
  evaluateApprovalGates,
  evaluateManagerDispositionProgress,
  extractOpenPriorExceptions,
  formatApprovalStageLabel,
  formatDecisionActionLabel,
  formatPriorExceptionActionLabel,
  getApprovalStatusMeta,
  hasSuccessorApproval,
  isApprovalOpen,
  isExceptionOverdue,
  isExceptionStageExpired,
} from '@/utils/approval'
import ApprovalSnapshotDrawer from '@/components/approvals/ApprovalSnapshotDrawer.vue'
import ProjectAssignmentDialog from '@/components/approvals/ProjectAssignmentDialog.vue'
import ApprovalEvidencePreview from '@/components/approval/ApprovalEvidencePreview.vue'
import ApprovalDispositionPanel, { type DispositionField } from '@/components/approval/ApprovalDispositionPanel.vue'
import ApprovalHistoryTimeline from '@/components/approval/ApprovalHistoryTimeline.vue'

type ItemFilterKey = 'all' | 'unhandled' | 'rectify' | 'exception' | 'verified'
type WorkbenchSelection = { kind: 'prior'; id: string } | { kind: 'item'; key: string } | null

const VALID_DECISION_ACTIONS = new Set<ApprovalDecisionAction>(['verified', 'rectify', 'exception'])
const VALID_PRIOR_ACTIONS = new Set<PriorExceptionAction>(['close', 'renew'])

const FILTER_PILL_OPTIONS: ReadonlyArray<{ key: ItemFilterKey; label: string }> = [
  { key: 'all', label: '全部' },
  { key: 'unhandled', label: '待处理' },
  { key: 'rectify', label: '要求整改' },
  { key: 'exception', label: '例外/续批' },
  { key: 'verified', label: '核实通过' },
]

const SEAL_ICON_MAP: Record<string, Component> = {
  'is-seal-approved': CircleCheckFilled,
  'is-seal-exception': WarningFilled,
  'is-seal-assign': WarningFilled,
  'is-seal-returned': CircleCloseFilled,
  'is-seal-pending': Clock,
}

const VERDICT_META_MAP: Record<string, { label: string; chipClass: string; icon: Component }> = {
  fail: { label: '不符', chipClass: 'is-fail', icon: CircleCloseFilled },
  missing: { label: '缺项', chipClass: 'is-missing', icon: WarningFilled },
  doubt: { label: '待核对', chipClass: 'is-doubt', icon: QuestionFilled },
  incomplete: { label: '未核验', chipClass: 'is-incomplete', icon: WarnTriangleFilled },
  pass: { label: 'AI 初核无异常', chipClass: 'is-neutral', icon: CircleCheckFilled },
  not_applicable: { label: '不适用', chipClass: 'is-neutral', icon: InfoFilled },
  review: { label: '待人工复核', chipClass: 'is-missing', icon: EditPen },
}

const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()

const loading = ref(false)
const loadError = ref('')
const detail = ref<ApprovalDetail | null>(null)

// Editable manager disposition state & saved snapshot baseline
const draftDecisions = reactive<Record<string, ApprovalDecisionItem>>({})
const draftPriorExceptions = reactive<Record<string, PriorExceptionDecisionItem>>({})
const challengedOptionalKeys = reactive<Record<string, boolean>>({})
const overallNote = ref('')
const savedDecisionsSnapshot = ref<Record<string, ApprovalDecisionItem>>({})
const savedPriorSnapshot = ref<Record<string, PriorExceptionDecisionItem>>({})
const savedNoteSnapshot = ref('')

// Two-column workbench selection & anti-disappear latch
const itemFilter = ref<ItemFilterKey>('all')
const activeSelection = ref<WorkbenchSelection>(null)
const latchedVisibleKeys = reactive(new Set<string>())
const leftIndexScrollRef = ref<HTMLElement | null>(null)
const rightDetailRef = ref<HTMLElement | null>(null)
const evidencePreviewRef = ref<InstanceType<typeof ApprovalEvidencePreview> | null>(null)
const submitterBarRef = ref<InstanceType<typeof ApprovalDispositionPanel> | null>(null)
const stickyBarRef = ref<InstanceType<typeof ApprovalDispositionPanel> | null>(null)

// Action submission, conflict banner, drawers & dispatch dialog state
const actionLoading = ref<ApprovalSubmitAction | 'resubmit' | ''>('')
const conflictBannerMsg = ref('')
const snapshotDrawerVisible = ref(false)
const snapshotDrawerFileId = ref('')
const snapshotDrawerCitation = ref<ApprovalCitationItem | null>(null)
const prevDrawerVisible = ref(false)
const assignDialogVisible = ref(false)
const assignLoading = ref(false)
const assigningProject = ref<ApprovalProjectItem | null>(null)

let viewEpoch = 0
let detailReqSeq = 0

const approvalId = computed(() => String(route.params.id ?? '').trim())
const isAdminRole = computed(() => String(authStore.user?.role || 'user') === 'admin')
const myId = computed(() => String(authStore.user?.id ?? ''))
const statusMeta = computed(() => getApprovalStatusMeta(detail.value))
const isEvidenceIsolatedAdmin = computed(() => isAdminRole.value && detail.value?.can_view_evidence === false)
const canEditDecision = computed(() => Boolean(detail.value?.can_decide) && detail.value?.status === 'pending_approval')
const isSelfSubmittingManager = computed(
  () => canEditDecision.value && Boolean(myId.value) && String(detail.value?.submitter?.id ?? '') === myId.value,
)
const canJumpToOriginalSource = computed(() => {
  const d = detail.value
  return Boolean(d && d.can_view_evidence !== false && (authStore.isSharedWorkspace || String(d.submitter?.id ?? '') === myId.value))
})

const snapshotFiles = computed<ApprovalFileItem[]>(() => detail.value?.files ?? [])
const classifiedFiles = computed(() => classifyApprovalFiles(snapshotFiles.value))
const fileNameById = computed(() => new Map(snapshotFiles.value.map((f) => [f.id, f.name])))
const validFileIdSet = computed(() => new Set(snapshotFiles.value.map((f) => f.id)))
const allItems = computed<ApprovalItem[]>(() => detail.value?.items ?? [])
const itemOrderMap = computed(() => new Map(allItems.value.map((it, idx) => [it.key, idx + 1])))
const openPriorExceptions = computed<ApprovalExceptionItem[]>(() => extractOpenPriorExceptions(detail.value))
const sealedExceptions = computed<ApprovalExceptionItem[]>(() =>
  detail.value && (!isApprovalOpen(detail.value.status) || openPriorExceptions.value.length === 0)
    ? (detail.value.exceptions ?? [])
    : [],
)
const requiredCount = computed(() => allItems.value.filter((it) => it.required).length)

const headerMetadataCells = computed(() => {
  const d = detail.value
  if (!d) return []
  return [
    { label: '项目', value: d.project_name || '—' },
    { label: '提交人', value: formatActorLabel(d.submitter) || '—' },
    { label: '审批人', value: statusMeta.value.assigneeText },
    { label: '更新', value: formatDateTime(d.updated_at || d.created_at), mono: true },
  ]
})

const adminMetaCells = computed(() => {
  const d = detail.value
  if (!d) return []
  return [
    { label: '正式项目', value: d.project_name || d.project_id },
    { label: '提交人', value: formatActorLabel(d.submitter) || '—' },
    { label: '当前流转状态', value: statusMeta.value.label },
    { label: '当前指派经理', value: d.assignee_name || '待指派' },
    { label: '记录版本', value: `v${d.version}`, mono: true },
    { label: '审核阶段', value: formatApprovalStageLabel(d.scope_stage) },
  ]
})

const docManualReviewLocations = computed(() => {
  const d = detail.value
  if (!d?.report) return ''
  return formatManualReviewLocations({
    name: d.files?.[0]?.name || d.title,
    manual_review_pages: d.report.manual_review_pages,
    warnings: d.report.warnings?.length ? d.report.warnings : d.files?.[0]?.warnings,
  })
})

const dispositionProgress = computed(() =>
  evaluateManagerDispositionProgress({
    items: allItems.value,
    files: snapshotFiles.value,
    openPriorExceptions: openPriorExceptions.value,
    decisions: draftDecisions,
    savedDecisions: savedDecisionsSnapshot.value,
    priorDecisions: draftPriorExceptions,
    savedPriorDecisions: savedPriorSnapshot.value,
    note: overallNote.value,
    savedNote: savedNoteSnapshot.value,
  }),
)

function matchesFilter(kind: 'prior' | 'item', entry: ApprovalExceptionItem | ApprovalItem, filter: ItemFilterKey): boolean {
  if (filter === 'all') return true
  if (kind === 'prior') {
    const ex = entry as ApprovalExceptionItem
    const act = (canEditDecision.value ? draftPriorExceptions[ex.id]?.action : detail.value?.prior_exceptions?.[ex.id]?.action) ?? ''
    if (filter === 'unhandled') {
      return canEditDecision.value
        ? !dispositionProgress.value.completePriorIds.has(ex.id)
        : isApprovalOpen(detail.value?.status) && !detail.value?.prior_exceptions?.[ex.id]?.action
    }
    return filter === 'exception' ? act === 'renew' : filter === 'verified' ? act === 'close' : false
  }
  const it = entry as ApprovalItem
  const act = (canEditDecision.value ? draftDecisions[it.key]?.action : detail.value?.decisions?.[it.key]?.action) ?? ''
  if (filter === 'unhandled') {
    return canEditDecision.value
      ? (it.required && !dispositionProgress.value.completeItemKeys.has(it.key)) ||
          dispositionProgress.value.incompleteSelectedItemKeys.has(it.key)
      : isApprovalOpen(detail.value?.status) && it.required && !detail.value?.decisions?.[it.key]?.action
  }
  return act === filter
}

const filterCounts = computed<Record<ItemFilterKey, number>>(() => {
  const count = (fk: ItemFilterKey) =>
    openPriorExceptions.value.filter((ex) => matchesFilter('prior', ex, fk)).length +
    allItems.value.filter((it) => matchesFilter('item', it, fk)).length
  return {
    all: openPriorExceptions.value.length + allItems.value.length,
    unhandled: count('unhandled'),
    rectify: count('rectify'),
    exception: count('exception'),
    verified: count('verified'),
  }
})

const visiblePriorExceptions = computed<ApprovalExceptionItem[]>(() =>
  itemFilter.value === 'all'
    ? openPriorExceptions.value
    : openPriorExceptions.value.filter(
        (ex) =>
          matchesFilter('prior', ex, itemFilter.value) ||
          latchedVisibleKeys.has(`prior:${ex.id}`) ||
          (activeSelection.value?.kind === 'prior' && activeSelection.value.id === ex.id),
      ),
)

const filteredItems = computed<ApprovalItem[]>(() =>
  itemFilter.value === 'all'
    ? allItems.value
    : allItems.value.filter(
        (it) =>
          matchesFilter('item', it, itemFilter.value) ||
          latchedVisibleKeys.has(`item:${it.key}`) ||
          (activeSelection.value?.kind === 'item' && activeSelection.value.key === it.key),
      ),
)

const findingsPage = useListPage(() => filteredItems.value, [approvalId, itemFilter])

const activePriorException = computed<ApprovalExceptionItem | null>(() => {
  const sel = activeSelection.value
  return sel?.kind === 'prior' ? (openPriorExceptions.value.find((ex) => ex.id === sel.id) ?? null) : null
})
const activeItem = computed<ApprovalItem | null>(() => {
  const sel = activeSelection.value
  return sel?.kind === 'item' ? (allItems.value.find((it) => it.key === sel.key) ?? null) : null
})
const activeSelectionKey = computed(() =>
  !activeSelection.value
    ? ''
    : activeSelection.value.kind === 'prior'
      ? `prior:${activeSelection.value.id}`
      : `item:${activeSelection.value.key}`,
)
const activeItemCitations = computed<ApprovalCitationItem[]>(() => activeItem.value?.citations ?? [])
const activeItemHasHeaderOnlyCitation = computed(() =>
  activeItemCitations.value.some((c) => isTableHeaderOnlyCitation(c)),
)
const activeItemVerbatimRows = computed(() => {
  const it = activeItem.value
  if (!it) return []
  const rows: Array<{ label: string; value: string }> = [{ label: '机审判定依据：', value: it.reason || '—' }]
  if (it.reason_detail && it.reason_detail !== it.reason) rows.push({ label: '详细判定说明：', value: it.reason_detail })
  if (it.suggestion) rows.push({ label: '机审整改建议：', value: it.suggestion })
  if (it.suggestion_detail && it.suggestion_detail !== it.suggestion) {
    rows.push({ label: '详细建议说明：', value: it.suggestion_detail })
  }
  if (it.basis) rows.push({ label: '合同/规则基准：', value: it.basis })
  return rows
})

const activePreferredFileId = computed(() => {
  if (activePriorException.value) {
    const id = activePriorException.value.id
    return draftPriorExceptions[id]?.evidence_file_id || detail.value?.prior_exceptions?.[id]?.evidence_file_id || ''
  }
  if (activeItem.value) {
    const key = activeItem.value.key
    return draftDecisions[key]?.evidence_file_id || detail.value?.decisions?.[key]?.evidence_file_id || ''
  }
  return ''
})

const allPendingTargets = computed<Array<Exclude<WorkbenchSelection, null>>>(() => [
  ...openPriorExceptions.value
    .filter((ex) => !dispositionProgress.value.completePriorIds.has(ex.id))
    .map((ex) => ({ kind: 'prior' as const, id: ex.id })),
  ...allItems.value
    .filter(
      (it) =>
        (it.required && !dispositionProgress.value.completeItemKeys.has(it.key)) ||
        dispositionProgress.value.incompleteSelectedItemKeys.has(it.key),
    )
    .map((it) => ({ kind: 'item' as const, key: it.key })),
])

const showZeroIssueEfficiencyHint = computed(
  () =>
    allItems.value.length > 0 &&
    requiredCount.value === 0 &&
    !detail.value?.report?.manual_review_pages?.length &&
    !snapshotFiles.value.some((f) => f.manual_review_pages?.length) &&
    openPriorExceptions.value.length === 0,
)

const gates = computed(() =>
  evaluateApprovalGates({
    items: allItems.value,
    files: snapshotFiles.value,
    openPriorExceptions: openPriorExceptions.value,
    decisions: draftDecisions,
    priorDecisions: draftPriorExceptions,
    note: overallNote.value,
  }),
)

const primaryApproveButtonLabel = computed(() =>
  gates.value.hasExceptionOrRenew
    ? '含例外批准送签'
    : normalizeReviewStage(detail.value?.scope_stage) === 'pre_signature'
      ? '批准送签（初审）'
      : '批准送签',
)

const isReturnedOrWithdrawn = computed(
  () => detail.value?.status === 'returned' || detail.value?.status === 'withdrawn',
)
const canResubmitActive = computed(() =>
  Boolean(detail.value?.can_resubmit && !hasSuccessorApproval(detail.value) && !detail.value.replacement_pending),
)

const clearReactiveRecord = (rec: Record<string, unknown>) => {
  for (const k of Object.keys(rec)) delete rec[k]
}
const selKey = (s: WorkbenchSelection) => (!s ? '' : s.kind === 'prior' ? `prior:${s.id}` : `item:${s.key}`)
const latchEntry = (kind: 'prior' | 'item', idOrKey: string) => {
  if (itemFilter.value !== 'all') latchedVisibleKeys.add(`${kind}:${idOrKey}`)
}

function syncSavedSnapshotsFromDraft(): void {
  savedDecisionsSnapshot.value = Object.fromEntries(
    Object.entries(draftDecisions).map(([k, v]) => [k, { ...v }]),
  )
  savedPriorSnapshot.value = Object.fromEntries(
    Object.entries(draftPriorExceptions).map(([k, v]) => [k, { ...v }]),
  )
  savedNoteSnapshot.value = overallNote.value
}

function syncPageForItemKey(itemKey: string): void {
  const idx = filteredItems.value.findIndex((it) => it.key === itemKey)
  if (idx < 0) return
  const targetPage = Math.floor(idx / findingsPage.size) + 1
  if (findingsPage.page !== targetPage) findingsPage.page = targetPage
}

function setSelection(sel: WorkbenchSelection): void {
  activeSelection.value = sel
  if (!sel) return
  if (itemFilter.value !== 'all') latchedVisibleKeys.add(selKey(sel))
  if (sel.kind === 'item') syncPageForItemKey(sel.key)
}

function ensureValidActiveSelection(preferPending = false): void {
  const cur = activeSelection.value
  if (cur?.kind === 'prior' && openPriorExceptions.value.some((e) => e.id === cur.id)) {
    if (itemFilter.value !== 'all') latchedVisibleKeys.add(selKey(cur))
    return
  }
  if (cur?.kind === 'item' && allItems.value.some((it) => it.key === cur.key)) {
    if (itemFilter.value !== 'all') latchedVisibleKeys.add(selKey(cur))
    syncPageForItemKey(cur.key)
    return
  }
  if (preferPending && canEditDecision.value && dispositionProgress.value.nextPendingTarget) {
    return setSelection(dispositionProgress.value.nextPendingTarget)
  }
  const fallback: WorkbenchSelection =
    visiblePriorExceptions.value[0]
      ? { kind: 'prior', id: visiblePriorExceptions.value[0].id }
      : filteredItems.value[0]
        ? { kind: 'item', key: filteredItems.value[0].key }
        : openPriorExceptions.value[0]
          ? { kind: 'prior', id: openPriorExceptions.value[0].id }
          : allItems.value[0]
            ? { kind: 'item', key: allItems.value[0].key }
            : null
  setSelection(fallback)
}

function switchItemFilter(nextFilter: ItemFilterKey): void {
  latchedVisibleKeys.clear()
  itemFilter.value = nextFilter
  const cur = activeSelection.value
  const stillVisible =
    (cur?.kind === 'prior' && openPriorExceptions.value.some((ex) => ex.id === cur.id && matchesFilter('prior', ex, nextFilter))) ||
    (cur?.kind === 'item' && allItems.value.some((it) => it.key === cur.key && matchesFilter('item', it, nextFilter)))
  if (stillVisible && cur) return setSelection(cur)

  const nextPrior = openPriorExceptions.value.find((ex) => matchesFilter('prior', ex, nextFilter))
  if (nextPrior) return setSelection({ kind: 'prior', id: nextPrior.id })
  const nextItem = allItems.value.find((it) => matchesFilter('item', it, nextFilter))
  setSelection(nextItem ? { kind: 'item', key: nextItem.key } : null)
}

async function goToNextPendingTarget(): Promise<void> {
  const pendingList = allPendingTargets.value
  if (pendingList.length === 0) return
  const fullOrder: Array<Exclude<WorkbenchSelection, null>> = [
    ...openPriorExceptions.value.map((ex) => ({ kind: 'prior' as const, id: ex.id })),
    ...allItems.value.map((it) => ({ kind: 'item' as const, key: it.key })),
  ]
  const pendingKeySet = new Set(pendingList.map(selKey))
  const curIdx = fullOrder.findIndex((entry) => selKey(entry) === selKey(activeSelection.value))
  let nextTarget: Exclude<WorkbenchSelection, null> | undefined
  if (curIdx >= 0) {
    for (let offset = 1; offset <= fullOrder.length; offset++) {
      const candidate = fullOrder[(curIdx + offset) % fullOrder.length]!
      if (pendingKeySet.has(selKey(candidate))) {
        nextTarget = candidate
        break
      }
    }
  }
  nextTarget = nextTarget ?? dispositionProgress.value.nextPendingTarget ?? pendingList[0]
  if (!nextTarget) return

  const visibleInFilter =
    nextTarget.kind === 'prior'
      ? visiblePriorExceptions.value.some((e) => e.id === nextTarget!.id)
      : filteredItems.value.some((it) => it.key === nextTarget!.key)
  if (!visibleInFilter && itemFilter.value !== 'all' && itemFilter.value !== 'unhandled') {
    latchedVisibleKeys.clear()
    itemFilter.value = 'unhandled'
  }
  setSelection(nextTarget)
  await nextTick()

  const selector =
    nextTarget.kind === 'prior'
      ? `[data-prior-index-row="${CSS.escape(nextTarget.id)}"]`
      : `[data-item-index-row="${CSS.escape(nextTarget.key)}"]`
  leftIndexScrollRef.value?.querySelector<HTMLElement>(selector)?.scrollIntoView({ block: 'nearest', behavior: 'smooth' })
  rightDetailRef.value?.scrollIntoView({ block: 'nearest', behavior: 'smooth' })
}

function hydrateEditorFromDetail(res: ApprovalDetail, isInitialOrReload = false): void {
  clearReactiveRecord(draftDecisions)
  clearReactiveRecord(draftPriorExceptions)
  clearReactiveRecord(challengedOptionalKeys)

  const copyFields = <T extends { action: string; note?: string; evidence_file_id?: string; stage?: string; owner?: string; due?: string }>(d: T): T => ({
    ...d,
    note: d.note ?? '',
    evidence_file_id: d.evidence_file_id ?? '',
    stage: d.stage ?? '',
    owner: d.owner ?? '',
    due: d.due ?? '',
  })

  if (res.decisions && typeof res.decisions === 'object') {
    for (const [key, dec] of Object.entries(res.decisions)) {
      if (dec && VALID_DECISION_ACTIONS.has(dec.action)) draftDecisions[key] = copyFields(dec)
    }
  }
  if (res.prior_exceptions && typeof res.prior_exceptions === 'object') {
    const openIds = new Set(extractOpenPriorExceptions(res).map((ex) => ex.id))
    for (const [exId, pDec] of Object.entries(res.prior_exceptions)) {
      if (openIds.has(exId) && pDec && VALID_PRIOR_ACTIONS.has(pDec.action)) {
        draftPriorExceptions[exId] = copyFields(pDec)
      }
    }
  }

  overallNote.value = res.note ?? ''
  syncSavedSnapshotsFromDraft()
  if (isInitialOrReload) latchedVisibleKeys.clear()
  ensureValidActiveSelection(isInitialOrReload)
}

async function loadDetail(): Promise<boolean> {
  const id = approvalId.value
  if (!id) return false
  const seq = ++detailReqSeq
  loading.value = true
  loadError.value = ''
  try {
    const res = await getApprovalDetail(id)
    if (seq !== detailReqSeq || id !== approvalId.value) return false
    detail.value = res
    conflictBannerMsg.value = ''
    hydrateEditorFromDetail(res, true)
    return true
  } catch (e) {
    if (seq !== detailReqSeq || id !== approvalId.value) return false
    loadError.value = errMsg(e, '加载审批单详情失败')
    if (detail.value) ElMessage.error(loadError.value)
    return false
  } finally {
    if (seq === detailReqSeq) loading.value = false
  }
}

function invalidateView(): void {
  viewEpoch++
  detailReqSeq++
}
onBeforeUnmount(invalidateView)

watch(
  approvalId,
  (id) => {
    invalidateView()
    detail.value = null
    loadError.value = ''
    actionLoading.value = ''
    conflictBannerMsg.value = ''
    overallNote.value = ''
    savedDecisionsSnapshot.value = {}
    savedPriorSnapshot.value = {}
    savedNoteSnapshot.value = ''
    for (const rec of [draftDecisions, draftPriorExceptions, challengedOptionalKeys]) clearReactiveRecord(rec)
    latchedVisibleKeys.clear()
    itemFilter.value = 'all'
    activeSelection.value = null
    prevDrawerVisible.value = false
    snapshotDrawerVisible.value = false
    snapshotDrawerFileId.value = ''
    snapshotDrawerCitation.value = null
    assigningProject.value = null
    assignDialogVisible.value = false
    assignLoading.value = false
    if (id) void loadDetail()
  },
  { immediate: true, flush: 'sync' },
)

async function reloadAfterConflict(): Promise<void> {
  if (await loadDetail()) ElMessage.success('已同步最新审批状态与版本号')
}

const sourceKindLabel = (kind?: string) => (kind === 'document' ? '单文档审核' : '批量验收报告')
const sealIcon = (sealClass: string): Component => SEAL_ICON_MAP[sealClass] ?? InfoFilled
const verdictBadgeMeta = (verdict: string) =>
  VERDICT_META_MAP[verdict] ?? { label: verdict || '核验项', chipClass: 'is-neutral', icon: InfoFilled }
const priorDisplayTitle = (ex: ApprovalExceptionItem) =>
  ex.title?.trim() || (ex.item_key && !isInternalRuleCode(ex.item_key) ? ex.item_key : '历史未结例外承诺')

function itemDispositionStatusMeta(item: ApprovalItem): { label: string; chipClass: string } {
  if (canEditDecision.value) {
    const dec = draftDecisions[item.key]
    if (!dec?.action) {
      return item.required ? { label: '待处理', chipClass: 'is-missing' } : { label: '默认无异议', chipClass: 'is-neutral' }
    }
    const label = formatDecisionActionLabel(dec.action)
    if (dispositionProgress.value.incompleteSelectedItemKeys.has(item.key)) {
      return { label: `待补全 · ${label}`, chipClass: 'is-missing' }
    }
    return dec.action === 'verified'
      ? { label: `已填妥 · ${label}`, chipClass: 'is-pass' }
      : dec.action === 'rectify'
        ? { label, chipClass: 'is-fail' }
        : { label: `已填妥 · ${label}`, chipClass: 'is-doubt' }
  }
  const recorded = detail.value?.decisions?.[item.key]
  if (recorded?.action) {
    return {
      label: formatDecisionActionLabel(recorded.action),
      chipClass: recorded.action === 'verified' ? 'is-pass' : recorded.action === 'rectify' ? 'is-fail' : 'is-missing',
    }
  }
  return isApprovalOpen(detail.value?.status) && item.required
    ? { label: '待经理处置', chipClass: 'is-missing' }
    : { label: '默认无异议', chipClass: 'is-neutral' }
}

function priorDispositionStatusMeta(ex: ApprovalExceptionItem): { label: string; chipClass: string } {
  if (canEditDecision.value) {
    const pDec = draftPriorExceptions[ex.id]
    if (!pDec?.action) return { label: '待核销/续批', chipClass: 'is-missing' }
    const shortAct = pDec.action === 'close' ? '核销关闭' : '例外续批'
    if (dispositionProgress.value.incompleteSelectedPriorIds.has(ex.id)) {
      return { label: `待补全 · ${shortAct}`, chipClass: 'is-missing' }
    }
    return { label: `已填妥 · ${shortAct}`, chipClass: pDec.action === 'close' ? 'is-pass' : 'is-doubt' }
  }
  const recorded = detail.value?.prior_exceptions?.[ex.id]
  return recorded?.action
    ? { label: formatPriorExceptionActionLabel(recorded.action), chipClass: recorded.action === 'close' ? 'is-pass' : 'is-missing' }
    : { label: '待核销/续批', chipClass: 'is-missing' }
}

function defaultEvidenceFileForItem(item?: ApprovalItem): string {
  const cites = item?.citations ?? []
  const citedActual = cites.find(
    (c) => c.snapshot_file_id && validFileIdSet.value.has(c.snapshot_file_id) && !classifiedFiles.value.isArchiveId.has(c.snapshot_file_id),
  )
  if (citedActual) return citedActual.snapshot_file_id
  const citedAny = cites.find((c) => c.snapshot_file_id && validFileIdSet.value.has(c.snapshot_file_id))
  if (citedAny) return citedAny.snapshot_file_id
  if (classifiedFiles.value.actualFiles.length === 1) return classifiedFiles.value.actualFiles[0]?.id ?? ''
  return snapshotFiles.value.length === 1 ? (snapshotFiles.value[0]?.id ?? '') : ''
}

function challengeOptionalItem(key: string): void {
  latchEntry('item', key)
  challengedOptionalKeys[key] = true
}

function cancelItemDecision(key: string): void {
  latchEntry('item', key)
  delete draftDecisions[key]
  delete challengedOptionalKeys[key]
}

function selectItemDecisionAction(item: ApprovalItem, action: ApprovalDecisionAction): void {
  if (action === 'exception' && item.unverified) {
    ElMessage.warning('未核验项严禁例外放行，请对照原件人工核实通过或要求整改')
    return
  }
  latchEntry('item', item.key)
  const existing = draftDecisions[item.key]
  const fallbackFile =
    action === 'verified'
      ? existing?.evidence_file_id && validFileIdSet.value.has(existing.evidence_file_id)
        ? existing.evidence_file_id
        : defaultEvidenceFileForItem(item)
      : ''
  draftDecisions[item.key] = {
    action,
    note: existing?.note ?? '',
    evidence_file_id: fallbackFile,
    stage: action === 'exception' ? existing?.stage || normalizeReviewStage(detail.value?.scope_stage) : '',
    owner: action === 'exception' ? (existing?.owner ?? '') : '',
    due: action === 'exception' ? (existing?.due ?? '') : '',
  }
}

function selectPriorExceptionAction(ex: ApprovalExceptionItem, action: PriorExceptionAction): void {
  latchEntry('prior', ex.id)
  const existing = draftPriorExceptions[ex.id]
  draftPriorExceptions[ex.id] = {
    action,
    note: existing?.note ?? '',
    evidence_file_id:
      action === 'close'
        ? existing?.evidence_file_id && validFileIdSet.value.has(existing.evidence_file_id)
          ? existing.evidence_file_id
          : defaultEvidenceFileForItem()
        : '',
    stage: action === 'renew' ? existing?.stage || normalizeReviewStage(detail.value?.scope_stage) : '',
    owner: action === 'renew' ? (existing?.owner ?? ex.owner ?? '') : '',
    due: action === 'renew' ? (existing?.due ?? ex.due ?? '') : '',
  }
}

function clearPriorExceptionDecision(exId: string): void {
  latchEntry('prior', exId)
  delete draftPriorExceptions[exId]
}

function updateDraftField(kind: 'prior' | 'item', idOrKey: string, field: DispositionField, val: string): void {
  latchEntry(kind, idOrKey)
  const cur = kind === 'prior' ? draftPriorExceptions[idOrKey] : draftDecisions[idOrKey]
  if (!cur) return
  cur[field] = val ?? ''
  if (field === 'evidence_file_id' && val) evidencePreviewRef.value?.previewFile(val)
}

function buildCleanActionPayload(action: ApprovalSubmitAction, noteOverride?: string): ApprovalActionPayload {
  const cur = detail.value!
  const finalNote = (noteOverride !== undefined ? noteOverride : overallNote.value).trim()
  if (action === 'withdraw') return { version: cur.version, action, note: finalNote }

  const defaultStage = normalizeReviewStage(cur.scope_stage)
  const cleanEntry = <T extends ApprovalDecisionItem | PriorExceptionDecisionItem>(raw: T): T => {
    const base = { action: raw.action, note: (raw.note ?? '').trim() }
    if (raw.action === 'verified' || raw.action === 'close') {
      return { ...base, evidence_file_id: (raw.evidence_file_id ?? '').trim() } as T
    }
    if (raw.action === 'exception' || raw.action === 'renew') {
      return {
        ...base,
        stage: (raw.stage ?? '').trim() || defaultStage,
        owner: (raw.owner ?? '').trim(),
        due: (raw.due ?? '').trim(),
      } as T
    }
    return base as T
  }

  const cleanDecisions: Record<string, ApprovalDecisionItem> = {}
  for (const [k, raw] of Object.entries(draftDecisions)) {
    if (raw && VALID_DECISION_ACTIONS.has(raw.action)) cleanDecisions[k] = cleanEntry(raw)
  }
  const cleanPrior: Record<string, PriorExceptionDecisionItem> = {}
  for (const [exId, raw] of Object.entries(draftPriorExceptions)) {
    if (raw && VALID_PRIOR_ACTIONS.has(raw.action)) cleanPrior[exId] = cleanEntry(raw)
  }

  return {
    version: cur.version,
    action,
    note: finalNote,
    ledger_revision: cur.ledger_revision,
    decisions: cleanDecisions,
    prior_exceptions: cleanPrior,
  }
}

async function handleConflictError(err: ApiError): Promise<void> {
  conflictBannerMsg.value =
    err.message || '当前审批单状态或版本已被更新（HTTP 409 版本冲突），请点击刷新获取最新状态后再操作。'
  await nextTick()
  ;(stickyBarRef.value ?? submitterBarRef.value)?.scrollToConflict()
}

async function applyActionResult(updated: ApprovalDetail): Promise<boolean> {
  detailReqSeq++
  loading.value = false
  conflictBannerMsg.value = ''
  if (Array.isArray(updated.items) || updated.can_view_evidence === false) {
    detail.value = updated
    hydrateEditorFromDetail(updated, false)
    return true
  }
  return loadDetail()
}

async function submitManagerAction(action: 'draft' | 'return' | 'approve'): Promise<void> {
  const cur = detail.value
  if (!cur || cur.id !== approvalId.value || actionLoading.value || loading.value) return
  const epoch = viewEpoch

  if (action === 'return' && !overallNote.value.trim()) {
    ElMessage.warning('退回整改时请填写总体退回意见，以便提交人按要求补件或整改')
    return
  }
  if (action === 'approve' && !gates.value.canApprove) {
    ElMessage.warning(gates.value.blockingReasons[0] || '请先完成必审项处置')
    return
  }

  actionLoading.value = action
  try {
    const updated = await postApprovalAction(cur.id, buildCleanActionPayload(action))
    if (epoch !== viewEpoch || !(await applyActionResult(updated))) return
    ElMessage.success(
      action === 'draft' ? '已保存当前处置草稿' : action === 'return' ? '已退回提交人整改' : '已完成正式签批批准',
    )
  } catch (e) {
    if (epoch !== viewEpoch) return
    if (e instanceof ApiError && e.httpStatus === 409) return handleConflictError(e)
    ElMessage.error(errMsg(e, '提交签批操作失败'))
  } finally {
    if (epoch === viewEpoch) actionLoading.value = ''
  }
}

async function handleWithdrawAction(): Promise<void> {
  const cur = detail.value
  if (!cur || cur.id !== approvalId.value || actionLoading.value || loading.value) return
  const epoch = viewEpoch
  try {
    const promptRes = await ElMessageBox.prompt(
      '撤回后本次送审将终止，可补充材料发起新审核或重新送审当前快照。可填写撤回说明（选填）：',
      '撤回本次送审',
      { confirmButtonText: '确认撤回', cancelButtonText: '取消', inputPlaceholder: '可选：填写撤回原因', type: 'warning' },
    )
    if (epoch !== viewEpoch || cur !== detail.value || actionLoading.value || loading.value) return
    actionLoading.value = 'withdraw'
    const updated = await postApprovalAction(cur.id, buildCleanActionPayload('withdraw', promptRes.value ?? ''))
    if (epoch !== viewEpoch || !(await applyActionResult(updated))) return
    ElMessage.success('已撤回本次送审')
  } catch (e) {
    if (epoch !== viewEpoch || e === 'cancel' || e === 'close') return
    if (e instanceof ApiError && e.httpStatus === 409) return handleConflictError(e)
    ElMessage.error(errMsg(e, '撤回送审失败'))
  } finally {
    if (epoch === viewEpoch) actionLoading.value = ''
  }
}

async function handleResubmitSameSnapshot(): Promise<void> {
  const cur = detail.value
  if (!cur || cur.id !== approvalId.value || actionLoading.value || loading.value) return
  const epoch = viewEpoch
  let locked = false
  try {
    await ElMessageBox.confirm(
      '原材料和报告不会改变。如需新增或替换材料，请选择“补件重送”。',
      '确认使用原快照重送？',
      { confirmButtonText: '确认重送', cancelButtonText: '取消' },
    )
    if (
      epoch !== viewEpoch ||
      cur !== detail.value ||
      actionLoading.value ||
      loading.value ||
      !canResubmitActive.value
    )
      return
    actionLoading.value = 'resubmit'
    locked = true
    const created = await submitApprovalSource(cur.source_kind, cur.source_id, {
      project_id: cur.project_id,
      supersedes_id: cur.id,
    })
    if (epoch !== viewEpoch) return
    ElMessage.success('已使用原快照重新送审')
    await router.push(`/approvals/${encodeURIComponent(created.id)}`)
  } catch (e) {
    if (epoch !== viewEpoch || e === 'cancel' || e === 'close') return
    if (e instanceof ApiError && e.httpStatus === 409) return handleConflictError(e)
    ElMessage.error(errMsg(e, '重新送审失败'))
  } finally {
    if (locked && epoch === viewEpoch) actionLoading.value = ''
  }
}

function goToSupplementResubmit(): void {
  const cur = detail.value
  if (!cur) return
  if (cur.source_kind === 'document') {
    const docParam = cur.document_id ? `&document_id=${encodeURIComponent(cur.document_id)}` : ''
    void router.push(
      `/document-center/documents?project_id=${encodeURIComponent(cur.project_id)}&supersedes_id=${encodeURIComponent(cur.id)}${docParam}&review_id=${encodeURIComponent(cur.source_id)}`,
    )
  } else {
    void router.push(
      `/audits/new?supersedes_id=${encodeURIComponent(cur.id)}&project_id=${encodeURIComponent(cur.project_id)}`,
    )
  }
}

function jumpToOriginalSource(): void {
  const cur = detail.value
  if (!cur) return
  if (cur.source_kind === 'document') {
    const params = [
      cur.project_id && `project_id=${encodeURIComponent(cur.project_id)}`,
      cur.document_id && `document_id=${encodeURIComponent(cur.document_id)}`,
      cur.source_id && `review_id=${encodeURIComponent(cur.source_id)}`,
    ].filter(Boolean)
    void router.push(`/document-center/documents${params.length ? `?${params.join('&')}` : ''}`)
  } else {
    void router.push(`/audits/${encodeURIComponent(cur.source_id)}`)
  }
}

function openSnapshotFile(fileId?: string, citation?: ApprovalCitationItem | null): void {
  if (!snapshotFiles.value.length) {
    ElMessage.info('本次送审快照暂无文件记录')
    return
  }
  const fallbackId = classifiedFiles.value.actualFiles[0]?.id || snapshotFiles.value[0]?.id || ''
  snapshotDrawerFileId.value = fileId || citation?.snapshot_file_id || fallbackId
  snapshotDrawerCitation.value = citation ?? null
  snapshotDrawerVisible.value = true
}

function openPreviousVersionCompare(): void {
  if (detail.value?.previous_id) prevDrawerVisible.value = true
}

async function openAdminAssignDialog(): Promise<void> {
  const cur = detail.value
  if (!cur || !isAdminRole.value || assignLoading.value) return
  const epoch = viewEpoch
  assignLoading.value = true
  try {
    const projects = await listAdminApprovalProjects()
    if (epoch !== viewEpoch || cur !== detail.value) return
    assigningProject.value = projects.find((p) => p.id === cur.project_id) ?? {
      id: cur.project_id,
      name: cur.project_name || cur.project_id,
      formal: true,
      manager_id: cur.assignee_id || '',
      manager_name: cur.assignee_name || '',
    }
    assignDialogVisible.value = true
  } catch (e) {
    if (epoch === viewEpoch) ElMessage.error(errMsg(e, '加载项目经理指派信息失败'))
  } finally {
    if (epoch === viewEpoch) assignLoading.value = false
  }
}
</script>

<template>
  <div class="page-container approval-detail-page" data-approval-detail-view>
    <!-- Top Navigation & Utility Bar -->
    <div class="top-breadcrumb-bar">
      <router-link to="/approvals" class="back-link" data-back-to-approvals>
        <el-icon><ArrowLeft /></el-icon>
        <span>返回审批中心</span>
      </router-link>

      <div v-if="detail" class="top-utility-actions">
        <el-button
          v-if="detail.previous_id"
          size="small"
          :icon="Collection"
          data-compare-previous-btn
          @click="openPreviousVersionCompare"
        >
          对照上一版审批记录
        </el-button>

        <el-button
          v-if="canJumpToOriginalSource"
          size="small"
          :icon="FolderOpened"
          data-open-original-source
          @click="jumpToOriginalSource"
        >
          {{ detail.source_kind === 'document' ? '打开文档审核台' : '查看原始机审报告' }}
        </el-button>
        <span
          v-else-if="detail.can_view_evidence !== false"
          class="swiss-chip is-neutral"
          title="跨账号送审证据已完整固化于本审批工作台，无需访问提交人个人工作区"
        >
          仅查看本次送审快照
        </span>

        <el-button
          v-if="isAdminRole && !isEvidenceIsolatedAdmin"
          size="small"
          :icon="Setting"
          :loading="assignLoading"
          data-dispatch-assign
          @click="openAdminAssignDialog"
        >
          指派 / 更换项目审批经理
        </el-button>

        <el-button size="small" :icon="Refresh" :loading="loading" :disabled="!!actionLoading" @click="loadDetail">
          刷新
        </el-button>
      </div>
    </div>

    <!-- Load Error Fallback -->
    <div v-if="loadError && !detail" class="surface-card">
      <div class="swiss-callout is-danger" role="alert">
        <el-icon><CircleCloseFilled /></el-icon>
        <div class="error-block">
          <strong>无法打开该审批单</strong>
          <p>{{ loadError }}</p>
          <div class="error-actions">
            <el-button size="small" type="primary" @click="loadDetail">重试</el-button>
            <el-button size="small" @click="router.push('/approvals')">返回审批中心</el-button>
          </div>
        </div>
      </div>
    </div>

    <div v-else v-loading="loading" class="workbench-stack">
      <template v-if="detail">
        <!-- Superseded / Newer Version Banner -->
        <div v-if="detail.next_id" class="swiss-callout is-warning" data-next-approval-banner role="status">
          <el-icon class="banner-icon"><WarningFilled /></el-icon>
          <div class="superseded-banner-body">
            <span>此单已由新版接替，下方保留原审批记录。</span>
            <router-link
              :to="`/approvals/${encodeURIComponent(detail.next_id)}`"
              class="goto-next-link"
              data-goto-next-approval
            >
              查看新版审批单 ›
            </router-link>
          </div>
        </div>

        <!-- Header & Dual-Track Stage-Aware Summary Card -->
        <section class="surface-card detail-header-card" data-approval-header-card>
          <div class="header-main-grid">
            <div class="header-left-info">
              <div class="header-badges-row">
                <span class="swiss-chip is-neutral">
                  <el-icon><Document /></el-icon>
                  <span>{{ sourceKindLabel(detail.source_kind) }}</span>
                </span>
                <span
                  class="swiss-chip"
                  :class="
                    detail.scope_stage === 'pre_signature'
                      ? 'is-brand'
                      : detail.scope_stage === 'post_signature'
                        ? 'is-pass'
                        : 'is-neutral'
                  "
                >
                  {{ formatApprovalStageLabel(detail.scope_stage) }}
                </span>
                <span v-if="detail.self_approved" class="self-approved-badge" data-self-approved-tag>
                  自审签批
                </span>
              </div>

              <h1 class="detail-title">{{ detail.title || detail.id }}</h1>

              <div class="metadata-kv-grid">
                <div v-for="cell in headerMetadataCells" :key="cell.label" class="kv-cell">
                  <span class="kv-label">{{ cell.label }}</span>
                  <strong class="kv-value" :class="{ 'mono-text tabular-nums': cell.mono }">{{ cell.value }}</strong>
                </div>
              </div>
            </div>

            <div class="header-right-seal-box">
              <span class="seal-kicker">
                <el-icon><Stamp /></el-icon>
                <span>经理签批</span>
              </span>
              <div class="detail-status-seal" :class="statusMeta.sealClass" data-approval-status-seal>
                <el-icon><component :is="sealIcon(statusMeta.sealClass)" /></el-icon>
                <span>{{ statusMeta.label }}</span>
              </div>
              <p class="seal-next-step">{{ statusMeta.nextStep }}</p>
            </div>
          </div>

          <!-- Recorded decision / return note WITH adjacent supplement resubmit action -->
          <div
            v-if="!canEditDecision && (detail.note?.trim() || isReturnedOrWithdrawn)"
            class="recorded-overall-note"
            :class="{ 'is-returned-box': detail.status === 'returned' }"
            data-recorded-overall-note
          >
            <div class="recorded-note-main">
              <span class="note-tag">
                {{
                  detail.status === 'returned'
                    ? '退回整改意见：'
                    : detail.status === 'withdrawn'
                      ? '撤回送审说明：'
                      : '签批总体意见：'
                }}
              </span>
              <span class="note-content">
                {{
                  detail.note?.trim() ||
                  (detail.status === 'withdrawn'
                    ? '提交人已主动撤回本次送审'
                    : '请对照逐项复核要求补件或整改后重送')
                }}
              </span>
            </div>

            <div v-if="isReturnedOrWithdrawn && !detail.next_id" class="returned-note-actions">
              <span v-if="detail.replacement_pending" class="swiss-chip is-brand" data-replacement-pending-tag>
                <el-icon><Clock /></el-icon>
                <span>补件新审核处理中</span>
              </span>
              <template v-else-if="canResubmitActive">
                <el-button
                  type="primary"
                  size="small"
                  :icon="RefreshRight"
                  :disabled="Boolean(actionLoading)"
                  data-resubmit-supplement-btn
                  @click="goToSupplementResubmit"
                >
                  补件重送
                </el-button>
                <el-button
                  size="small"
                  :loading="actionLoading === 'resubmit'"
                  :disabled="Boolean(actionLoading)"
                  data-action-resubmit
                  @click="handleResubmitSameSnapshot"
                >
                  原快照重送
                </el-button>
              </template>
            </div>
          </div>

          <div v-if="detail.report && detail.can_view_evidence !== false" class="doc-ai-snapshot-strip">
            <div class="doc-ai-strip-head">
              <span class="swiss-chip is-neutral">AI 单文档机审摘要（非送签批文）</span>
              <strong v-if="detail.report.conclusion" class="doc-ai-conclusion">
                {{ documentConclusionLabel(detail.report) }}
              </strong>
            </div>
            <p v-if="detail.report.summary" class="doc-ai-summary">{{ detail.report.summary }}</p>
            <p v-if="docManualReviewLocations" class="doc-ai-summary">
              {{ docManualReviewLocations }}待人工复核，请下载送审原件核对。
            </p>
          </div>
        </section>

        <!-- Minimal-Privilege Admin Dispatch Metadata Card (When Evidence is Isolated) -->
        <section v-if="isEvidenceIsolatedAdmin" class="surface-card admin-dispatch-card" data-admin-dispatch-card>
          <div class="surface-card-header">
            <h2 class="surface-card-title">
              <el-icon><Setting /></el-icon>
              <span>管理员派单元数据（最小权限证据隔离）</span>
            </h2>
            <el-button
              type="primary"
              :icon="Setting"
              :loading="assignLoading"
              data-dispatch-assign
              @click="openAdminAssignDialog"
            >
              指派 / 更换项目审批经理
            </el-button>
          </div>
          <div class="swiss-callout">
            <el-icon class="banner-icon"><InfoFilled /></el-icon>
            <span>
              管理员可登记项目、指派和更换经理。查看他人提交的审批单时只显示派单信息，送审原件和逐项核验明细仅向提交人和获指派的项目经理开放。
            </span>
          </div>
          <div class="admin-meta-table">
            <div v-for="cell in adminMetaCells" :key="cell.label" class="admin-meta-item">
              <span class="am-k">{{ cell.label }}</span>
              <strong class="am-v" :class="{ 'mono-text': cell.mono }">{{ cell.value }}</strong>
            </div>
          </div>
        </section>

        <!-- Main Evidence & Two-Column Disposition Workbench -->
        <template v-else>
          <div v-if="isSelfSubmittingManager" class="swiss-callout" data-self-approval-banner role="note">
            <el-icon class="banner-icon"><InfoFilled /></el-icon>
            <span>
              您是本报告的提交人和项目经理，可直接签批或退回整改。批准后记录为「自审签批」，放行或续批的例外将记入项目台账。
            </span>
          </div>

          <ApprovalDispositionPanel
            v-if="canEditDecision"
            section="progress"
            :disposition-progress="dispositionProgress"
          />

          <ApprovalHistoryTimeline
            section="snapshot-meta"
            :detail="detail"
            :approval-id="approvalId"
            :classified-files="classifiedFiles"
            :sealed-exceptions="sealedExceptions"
            @open-snapshot="openSnapshotFile"
          />

          <section class="surface-card items-workbench-card" data-approval-items-section>
            <div class="surface-card-header workbench-top-header">
              <h2 class="surface-card-title">
                <el-icon><DocumentChecked /></el-icon>
                <span>逐项复核</span>
              </h2>
              <div class="item-filter-pills" data-items-filter-tabs role="tablist">
                <button
                  v-for="pill in FILTER_PILL_OPTIONS"
                  :key="pill.key"
                  type="button"
                  class="filter-pill-btn"
                  :class="{
                    'is-active': itemFilter === pill.key,
                    'is-warn': pill.key === 'unhandled' && filterCounts.unhandled > 0,
                  }"
                  :data-item-filter="pill.key"
                  @click="switchItemFilter(pill.key)"
                >
                  {{ pill.label }} ({{ filterCounts[pill.key] }})
                </button>
              </div>
            </div>

            <div v-if="showZeroIssueEfficiencyHint" class="swiss-callout zero-issue-hint" data-zero-issue-hint>
              <el-icon class="banner-icon"><CircleCheckFilled /></el-icon>
              <span>
                本报告 AI 初核 0 异常、0 未核验且无待核销历史例外：如无异议可直接填写下方总体签批意见一键「批准送签」；如需质疑某通过项，可在左侧选中后点「主动质疑 / 登记处置」。
              </span>
            </div>

            <div class="workbench-dual-grid" data-manager-dual-workbench>
              <!-- LEFT COLUMN: Issue & Open Prior Exception Index -->
              <aside
                ref="leftIndexScrollRef"
                class="workbench-left-col"
                data-workbench-left-index
                aria-label="问题与历史例外索引"
              >
                <div
                  v-if="visiblePriorExceptions.length > 0"
                  class="index-group prior-index-group"
                  data-prior-exceptions-panel
                >
                  <div class="index-group-label is-prior-label">
                    <el-icon><WarningFilled /></el-icon>
                    <span>待核销历史例外 ({{ visiblePriorExceptions.length }})</span>
                  </div>
                  <button
                    v-for="ex in visiblePriorExceptions"
                    :key="ex.id"
                    type="button"
                    class="index-entry-btn is-prior-entry"
                    :class="{ 'is-active': activeSelection?.kind === 'prior' && activeSelection.id === ex.id }"
                    :data-prior-index-row="ex.id"
                    @click="setSelection({ kind: 'prior', id: ex.id })"
                  >
                    <div class="index-entry-top">
                      <span class="swiss-chip is-mandatory">历史例外</span>
                      <span v-if="isExceptionOverdue(ex)" class="swiss-chip is-fail">超期</span>
                      <span v-else-if="isExceptionStageExpired(ex, detail.scope_stage)" class="swiss-chip is-fail">
                        跨阶段
                      </span>
                      <span class="swiss-chip index-status-chip" :class="priorDispositionStatusMeta(ex).chipClass">
                        {{ priorDispositionStatusMeta(ex).label }}
                      </span>
                      <span
                        v-if="canEditDecision && dispositionProgress.unsavedPriorIds.has(ex.id)"
                        class="index-unsaved-indicator"
                        title="此项修改尚未保存草稿"
                      >
                        <span class="unsaved-dot" />
                        <span>未保存</span>
                      </span>
                    </div>
                    <div class="index-entry-title">{{ priorDisplayTitle(ex) }}</div>
                  </button>
                </div>

                <div class="index-group">
                  <div v-if="openPriorExceptions.length > 0 && filteredItems.length > 0" class="index-group-label">
                    审核问题与核验项 ({{ filteredItems.length }})
                  </div>
                  <div v-if="visiblePriorExceptions.length === 0 && filteredItems.length === 0" class="index-empty-box">
                    当前筛选分类下暂无待查看条目
                  </div>
                  <button
                    v-for="item in findingsPage.rows"
                    :key="item.key"
                    type="button"
                    class="index-entry-btn"
                    :class="{
                      'is-active': activeSelection?.kind === 'item' && activeSelection.key === item.key,
                      'is-unhandled-accent':
                        canEditDecision && item.required && !dispositionProgress.completeItemKeys.has(item.key),
                    }"
                    :data-item-index-row="item.key"
                    @click="setSelection({ kind: 'item', key: item.key })"
                  >
                    <div class="index-entry-top">
                      <span class="mono-text index-seq">#{{ itemOrderMap.get(item.key) }}</span>
                      <span class="swiss-chip" :class="verdictBadgeMeta(item.verdict).chipClass">
                        {{ verdictBadgeMeta(item.verdict).label }}
                      </span>
                      <span v-if="item.unverified" class="swiss-chip is-mandatory">未核验</span>
                      <span class="swiss-chip index-status-chip" :class="itemDispositionStatusMeta(item).chipClass">
                        {{ itemDispositionStatusMeta(item).label }}
                      </span>
                      <span
                        v-if="canEditDecision && dispositionProgress.unsavedItemKeys.has(item.key)"
                        class="index-unsaved-indicator"
                        title="此项修改尚未保存草稿"
                      >
                        <span class="unsaved-dot" />
                        <span>未保存</span>
                      </span>
                    </div>
                    <div class="index-entry-title">
                      <span>{{ item.title }}</span>
                      <span v-if="!isInternalRuleCode(item.key)" class="mono-text index-biz-code">{{ item.key }}</span>
                    </div>
                  </button>
                </div>

                <ListPagination
                  v-if="filteredItems.length > findingsPage.size"
                  v-model:page="findingsPage.page"
                  v-model:size="findingsPage.size"
                  :total="findingsPage.total"
                />
              </aside>

              <!-- RIGHT COLUMN: Selected Entry Detail, Unified Evidence Preview & Disposition -->
              <div ref="rightDetailRef" class="workbench-right-col" data-workbench-right-detail>
                <article
                  v-if="activePriorException"
                  class="right-detail-card is-prior-detail"
                  :data-prior-exception-card="activePriorException.id"
                >
                  <div class="prior-ex-top">
                    <div class="prior-ex-title-row">
                      <span class="swiss-chip is-mandatory">待核销历史例外承诺</span>
                      <span
                        v-if="isExceptionOverdue(activePriorException)"
                        class="swiss-chip is-fail"
                        data-prior-exception-overdue
                      >
                        已超期未核销
                      </span>
                      <span
                        v-if="isExceptionStageExpired(activePriorException, detail.scope_stage)"
                        class="swiss-chip is-fail"
                        data-prior-exception-stage-expired
                      >
                        送签前初审例外已跨阶段，请补件核销或按当前阶段重新签批
                      </span>
                      <span
                        v-if="canEditDecision && dispositionProgress.unsavedPriorIds.has(activePriorException.id)"
                        class="swiss-chip is-missing"
                      >
                        未保存修改
                      </span>
                    </div>
                    <h3 class="finding-title">{{ priorDisplayTitle(activePriorException) }}</h3>
                    <div class="prior-ex-meta">
                      <span>原适用阶段：<strong>{{ formatApprovalStageLabel(activePriorException.stage) }}</strong></span>
                      <span v-if="activePriorException.owner">
                        补件责任人：<strong>{{ activePriorException.owner }}</strong>
                      </span>
                      <span v-if="activePriorException.due">
                        承诺期限：<strong class="mono-text">{{ activePriorException.due }}</strong>
                      </span>
                    </div>
                    <div v-if="activePriorException.note" class="prior-ex-orig-note">
                      原例外说明：{{ activePriorException.note }}
                    </div>
                  </div>

                  <ApprovalEvidencePreview
                    ref="evidencePreviewRef"
                    :approval-id="detail.id"
                    :can-view-evidence="detail.can_view_evidence !== false"
                    :selection-key="activeSelectionKey"
                    mode="prior"
                    :actual-files="classifiedFiles.actualFiles"
                    :is-archive-id="classifiedFiles.isArchiveId"
                    :snapshot-file-count="snapshotFiles.length"
                    :file-name-by-id="fileNameById"
                    :preferred-file-id="activePreferredFileId"
                    @open-snapshot="openSnapshotFile"
                  />

                  <ApprovalDispositionPanel
                    section="entry"
                    entry-kind="prior"
                    :entry-id="activePriorException.id"
                    :entry-title="priorDisplayTitle(activePriorException)"
                    :required="true"
                    :can-edit-decision="canEditDecision"
                    :approval-status="detail.status"
                    :draft-decision="draftPriorExceptions[activePriorException.id]"
                    :recorded-decision="detail.prior_exceptions?.[activePriorException.id]"
                    :is-unsaved="dispositionProgress.unsavedPriorIds.has(activePriorException.id)"
                    :status-meta="priorDispositionStatusMeta(activePriorException)"
                    :classified-files="classifiedFiles"
                    :file-name-by-id="fileNameById"
                    @cancel-decision="clearPriorExceptionDecision"
                    @select-action="(a) => selectPriorExceptionAction(activePriorException!, a as PriorExceptionAction)"
                    @update-field="(f, v) => updateDraftField('prior', activePriorException!.id, f, v)"
                    @open-snapshot="openSnapshotFile"
                  />
                </article>

                <article v-else-if="activeItem" class="right-detail-card" :data-approval-item="activeItem.key">
                  <div class="ai-frozen-layer">
                    <div class="finding-head-row">
                      <span class="mono-text detail-seq-pill">#{{ itemOrderMap.get(activeItem.key) }}</span>
                      <span class="swiss-chip" :class="verdictBadgeMeta(activeItem.verdict).chipClass">
                        <el-icon><component :is="verdictBadgeMeta(activeItem.verdict).icon" /></el-icon>
                        <span>{{ verdictBadgeMeta(activeItem.verdict).label }}</span>
                      </span>
                      <span v-if="activeItem.unverified" class="swiss-chip is-mandatory">未核验，须核实或退回</span>
                      <span v-else-if="activeItem.required" class="swiss-chip is-missing">必审处置</span>
                      <span v-else class="swiss-chip is-neutral">默认无异议</span>
                      <span v-if="activeItem.severity && SEVERITY_META[activeItem.severity]" class="swiss-chip is-neutral">
                        严重度：{{ SEVERITY_META[activeItem.severity]?.label }}
                      </span>
                      <span v-if="!isInternalRuleCode(activeItem.key)" class="mono-text muted-key">
                        {{ activeItem.key }}
                      </span>
                    </div>

                    <h3 class="finding-title">{{ activeItem.title }}</h3>

                    <div class="finding-verbatim-body">
                      <div v-for="row in activeItemVerbatimRows" :key="row.label" class="verbatim-row">
                        <span class="verbatim-k">{{ row.label }}</span>
                        <span class="verbatim-v">{{ row.value }}</span>
                      </div>
                    </div>

                    <div
                      v-if="activeItemHasHeaderOnlyCitation"
                      class="table-header-citation-hint"
                      data-table-header-citation-hint
                    >
                      <el-icon><InfoFilled /></el-icon>
                      <span>
                        提示：部分引文仅定位到表格表头行，请结合下方内联段落或展开完整快照抽屉核对后续实际数据行。
                      </span>
                    </div>
                  </div>

                  <ApprovalEvidencePreview
                    ref="evidencePreviewRef"
                    :approval-id="detail.id"
                    :can-view-evidence="detail.can_view_evidence !== false"
                    :selection-key="activeSelectionKey"
                    mode="item"
                    :citations="activeItemCitations"
                    :item-key="activeItem.key"
                    :actual-files="classifiedFiles.actualFiles"
                    :is-archive-id="classifiedFiles.isArchiveId"
                    :snapshot-file-count="snapshotFiles.length"
                    :file-name-by-id="fileNameById"
                    :preferred-file-id="activePreferredFileId"
                    @open-snapshot="openSnapshotFile"
                  />

                  <ApprovalDispositionPanel
                    section="entry"
                    entry-kind="item"
                    :entry-id="activeItem.key"
                    :entry-title="activeItem.title"
                    :required="Boolean(activeItem.required)"
                    :unverified="Boolean(activeItem.unverified)"
                    :can-edit-decision="canEditDecision"
                    :approval-status="detail.status"
                    :draft-decision="draftDecisions[activeItem.key]"
                    :recorded-decision="detail.decisions?.[activeItem.key]"
                    :is-challenged="Boolean(challengedOptionalKeys[activeItem.key])"
                    :is-unsaved="dispositionProgress.unsavedItemKeys.has(activeItem.key)"
                    :status-meta="itemDispositionStatusMeta(activeItem)"
                    :classified-files="classifiedFiles"
                    :file-name-by-id="fileNameById"
                    @challenge="challengeOptionalItem"
                    @cancel-decision="cancelItemDecision"
                    @select-action="(a) => selectItemDecisionAction(activeItem!, a as ApprovalDecisionAction)"
                    @update-field="(f, v) => updateDraftField('item', activeItem!.key, f, v)"
                    @open-snapshot="openSnapshotFile"
                  />
                </article>

                <div v-else class="right-empty-card">
                  <template v-if="allItems.length === 0 && openPriorExceptions.length === 0">
                    <p class="right-empty-title">本次送审无异常问题项与待核销历史例外</p>
                    <p class="right-empty-sub">您可直接在上方快照清单或打开快照抽屉核查送审材料原文后完成签批。</p>
                    <el-button
                      v-if="snapshotFiles.length > 0"
                      size="small"
                      type="primary"
                      plain
                      :icon="Reading"
                      @click="openSnapshotFile()"
                    >
                      打开完整快照抽屉核查材料
                    </el-button>
                  </template>
                  <p v-else class="right-empty-title">请从左侧列表选择一条问题或历史例外进行查阅与处置</p>
                </div>
              </div>
            </div>
          </section>
        </template>

        <ApprovalDispositionPanel
          v-if="!canEditDecision && (detail.can_withdraw || conflictBannerMsg)"
          ref="submitterBarRef"
          section="submitter-bar"
          :can-withdraw="Boolean(detail.can_withdraw)"
          :action-loading="actionLoading"
          :conflict-banner-msg="conflictBannerMsg"
          @reload-conflict="reloadAfterConflict"
          @withdraw="handleWithdrawAction"
        />

        <ApprovalHistoryTimeline
          v-model:prev-drawer-open="prevDrawerVisible"
          section="history"
          :detail="detail"
          :approval-id="approvalId"
        />

        <ApprovalDispositionPanel
          v-if="canEditDecision"
          ref="stickyBarRef"
          v-model:overall-note="overallNote"
          section="sticky-bar"
          :disposition-progress="dispositionProgress"
          :gates="gates"
          :primary-approve-button-label="primaryApproveButtonLabel"
          :is-self-submitting-manager="isSelfSubmittingManager"
          :can-withdraw="Boolean(detail.can_withdraw)"
          :action-loading="actionLoading"
          :conflict-banner-msg="conflictBannerMsg"
          @reload-conflict="reloadAfterConflict"
          @withdraw="handleWithdrawAction"
          @next-pending="goToNextPendingTarget"
          @submit-manager="submitManagerAction"
        />
      </template>
    </div>

    <ApprovalSnapshotDrawer
      v-if="detail"
      v-model="snapshotDrawerVisible"
      :approval-id="detail.id"
      :files="snapshotFiles"
      :initial-file-id="snapshotDrawerFileId"
      :initial-citation="snapshotDrawerCitation"
    />

    <ProjectAssignmentDialog
      v-if="isAdminRole"
      v-model="assignDialogVisible"
      :project="assigningProject"
      :legacy-manager-hint="assigningProject?.manager"
      @saved="loadDetail"
    />
  </div>
</template>

<style scoped>
.top-breadcrumb-bar, .superseded-banner-body { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; }
.superseded-banner-body { width: 100%; }
.back-link { display: inline-flex; align-items: center; gap: 5px; font-size: 13.5px; font-weight: 600; color: var(--brand-primary); text-decoration: none; }
.back-link:hover, .goto-next-link:hover { text-decoration: underline; }
.top-utility-actions, .returned-note-actions, .prior-ex-title-row { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.returned-note-actions { flex-shrink: 0; }
.top-utility-actions .el-button + .el-button, .returned-note-actions .el-button + .el-button { margin-left: 0; }
.workbench-stack, .admin-dispatch-card { display: flex; flex-direction: column; gap: 14px; }
.banner-icon { font-size: 17px; flex-shrink: 0; margin-top: 2px; }
.goto-next-link { font-weight: 700; color: var(--status-missing); text-decoration: none; }

.detail-header-card { padding: 12px 16px; display: flex; flex-direction: column; gap: 14px; }
.header-main-grid { display: grid; grid-template-columns: minmax(0, 7fr) minmax(300px, 5fr); gap: 18px; align-items: stretch; }
.header-left-info { display: flex; flex-direction: column; gap: 10px; min-width: 0; }
.header-badges-row, .finding-head-row { display: flex; align-items: center; gap: 7px; flex-wrap: wrap; }
.self-approved-badge { display: inline-flex; align-items: center; padding: 2px 8px; border-radius: var(--radius-sm); font-size: 12px; font-weight: 700; color: var(--brand-primary); background: var(--brand-primary-soft); border: 1px solid var(--brand-primary-border); }
.detail-title { margin: 0; font-size: 19px; font-weight: 700; color: var(--text-primary); line-height: 1.35; word-break: break-word; }
.metadata-kv-grid { display: flex; gap: 4px 16px; flex-wrap: wrap; }
.kv-cell { display: flex; gap: 6px; align-items: baseline; }
.kv-label { font-size: 11.5px; color: var(--text-muted); }
.kv-value { font-size: 13px; color: var(--text-primary); word-break: break-word; }

.header-right-seal-box { padding: 8px 12px; background: #FAFBFD; border: 1px solid var(--border-strong); border-radius: var(--radius-md); display: flex; flex-direction: column; gap: 4px; justify-content: center; }
.seal-kicker { display: inline-flex; align-items: center; gap: 5px; font-size: 12px; font-weight: 700; color: var(--text-secondary); }
.detail-status-seal { display: inline-flex; align-items: center; gap: 8px; align-self: flex-start; padding: 7px 14px; border-radius: var(--radius-sm); font-size: 14.5px; font-weight: 700; line-height: 1.35; border: 1.5px solid var(--border-light); }
.detail-status-seal.is-seal-approved { background: #16653E; color: #FFFFFF; border-color: #114F31; }
.detail-status-seal.is-seal-exception { background: #FEF3C7; color: #92400E; border-color: #D97706; }
.detail-status-seal.is-seal-assign { background: var(--status-missing-bg); color: var(--status-missing); border-color: var(--status-missing-bd); }
.detail-status-seal.is-seal-pending { background: var(--brand-primary-soft); color: var(--brand-primary); border-color: var(--brand-primary-border); }
.detail-status-seal.is-seal-returned { background: var(--status-fail-bg); color: var(--status-fail); border-color: var(--status-fail-bd); }
.detail-status-seal.is-seal-muted { background: var(--bg-subtle); color: var(--text-muted); border-color: var(--border-light); }
.seal-next-step { margin: 0; font-size: 12.5px; color: var(--text-secondary); line-height: 1.5; }

.recorded-overall-note { display: flex; align-items: center; justify-content: space-between; gap: 14px; flex-wrap: wrap; padding: 11px 14px; background: var(--bg-subtle); border: 1px solid var(--border-light); border-left: 3px solid var(--brand-primary); border-radius: 0 var(--radius-sm) var(--radius-sm) 0; font-size: 13px; line-height: 1.6; word-break: break-word; }
.recorded-overall-note.is-returned-box { background: var(--status-fail-bg); border-color: var(--status-fail-bd); border-left-color: var(--status-fail); }
.recorded-note-main { flex: 1; min-width: 240px; }
.note-tag { font-weight: 700; color: var(--text-secondary); }
.recorded-overall-note.is-returned-box .note-tag { color: var(--status-fail); }

.doc-ai-snapshot-strip { padding: 10px 12px; background: #F4F6F9; border: 1px solid #CBD5E1; border-left: 3px solid #64748B; border-radius: var(--radius-sm); display: flex; flex-direction: column; gap: 5px; }
.doc-ai-strip-head { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
.doc-ai-conclusion { font-size: 13.5px; color: #1E293B; }
.doc-ai-summary { margin: 0; font-size: 12.5px; color: #475569; line-height: 1.55; }

.admin-meta-table { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 10px; }
.admin-meta-item { padding: 10px 12px; background: var(--bg-subtle); border: 1px solid var(--border-light); border-radius: var(--radius-sm); display: flex; flex-direction: column; gap: 4px; }
.am-k { font-size: 12px; color: var(--text-muted); }
.am-v { font-size: 13.5px; color: var(--text-primary); }

.workbench-top-header, .zero-issue-hint { margin-bottom: 12px; }
.item-filter-pills { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
.filter-pill-btn { appearance: none; border: 1px solid var(--border-light); background: var(--bg-subtle); color: var(--text-secondary); padding: 4px 10px; border-radius: var(--radius-sm); font: 600 12.5px inherit; cursor: pointer; }
.filter-pill-btn:hover { border-color: var(--border-strong); color: var(--text-primary); }
.filter-pill-btn.is-active { background: var(--brand-primary); border-color: var(--brand-primary); color: #FFFFFF; }
.filter-pill-btn.is-warn:not(.is-active) { border-color: var(--status-missing-bd); color: var(--status-missing); background: var(--status-missing-bg); }

.workbench-dual-grid { display: grid; grid-template-columns: minmax(290px, 370px) minmax(0, 1fr); gap: 14px; align-items: start; }
.workbench-left-col { border: 1px solid var(--border-light); border-radius: var(--radius-md); background: var(--bg-subtle); padding: 8px; max-height: 760px; overflow-y: auto; display: flex; flex-direction: column; gap: 10px; }
.index-group { display: flex; flex-direction: column; gap: 6px; }
.prior-index-group { padding-bottom: 8px; border-bottom: 1px dashed var(--border-strong); }
.index-group-label { display: inline-flex; align-items: center; gap: 5px; font-size: 11.5px; font-weight: 700; color: var(--text-muted); padding: 2px 4px; }
.index-group-label.is-prior-label { color: var(--status-mandatory); }
.index-empty-box { padding: 28px 12px; text-align: center; font-size: 12.5px; color: var(--text-muted); }
.index-entry-btn { appearance: none; border: 1px solid var(--border-light); background: var(--bg-surface); border-radius: var(--radius-sm); padding: 8px 10px; text-align: left; cursor: pointer; display: flex; flex-direction: column; gap: 5px; font-family: inherit; transition: border-color 0.12s ease, background-color 0.12s ease; }
.index-entry-btn:hover { border-color: var(--border-strong); background: #FAFBFD; }
.index-entry-btn.is-unhandled-accent { border-left: 3px solid var(--status-missing); }
.index-entry-btn.is-prior-entry { border-left: 3px solid var(--status-mandatory); }
.index-entry-btn.is-active { background: var(--brand-primary-soft); border-color: var(--brand-primary); border-left: 3px solid var(--brand-primary); box-shadow: var(--shadow-sm); }
.index-entry-top { display: flex; align-items: center; gap: 5px; flex-wrap: wrap; }
.index-seq { font-size: 11.5px; font-weight: 700; color: var(--text-muted); }
.index-status-chip { margin-left: auto; }
.unsaved-dot { width: 7px; height: 7px; border-radius: 50%; background: #D97706; display: inline-block; flex-shrink: 0; }
.index-unsaved-indicator { display: inline-flex; align-items: center; gap: 4px; font-size: 11px; font-weight: 700; color: #B45309; }
.index-entry-title { font-size: 13px; font-weight: 600; color: var(--text-primary); line-height: 1.4; display: flex; align-items: baseline; justify-content: space-between; gap: 6px; word-break: break-word; }
.index-biz-code { font-size: 11px; color: var(--text-muted); flex-shrink: 0; }

.workbench-right-col { min-width: 0; }
.right-detail-card { border: 1px solid var(--border-strong); border-radius: var(--radius-md); overflow: hidden; background: var(--bg-surface); }
.right-detail-card.is-prior-detail { border-color: var(--status-missing-bd); border-left: 4px solid var(--status-missing); }
.right-empty-card { border: 1px dashed var(--border-strong); border-radius: var(--radius-md); padding: 36px 20px; text-align: center; background: #FAFBFD; display: flex; flex-direction: column; align-items: center; gap: 8px; }
.right-empty-title { margin: 0; font-size: 14px; font-weight: 700; color: var(--text-primary); }
.right-empty-sub { margin: 0 0 4px; font-size: 12.5px; color: var(--text-muted); }

.prior-ex-top { padding: 13px 15px; background: #FFFDF9; border-bottom: 1px solid var(--border-light); display: flex; flex-direction: column; gap: 7px; }
.prior-ex-meta { display: flex; align-items: center; gap: 14px; flex-wrap: wrap; font-size: 12.5px; color: var(--text-secondary); }
.prior-ex-orig-note { font-size: 12.5px; color: var(--text-secondary); line-height: 1.5; }
.ai-frozen-layer { padding: 14px 16px; background: #F7F8FA; border-bottom: 1px solid var(--border-light); display: flex; flex-direction: column; gap: 9px; }
.detail-seq-pill { padding: 1px 6px; border-radius: var(--radius-sm); background: var(--bg-surface); border: 1px solid var(--border-light); font-weight: 700; color: var(--text-secondary); }
.finding-title { margin: 0; font-size: 15px; font-weight: 700; color: var(--text-primary); line-height: 1.4; }
.muted-key { margin-left: auto; font-size: 12px; color: var(--text-muted); }
.finding-verbatim-body { display: flex; flex-direction: column; gap: 6px; font-size: 13px; line-height: 1.65; }
.verbatim-row { display: flex; align-items: baseline; gap: 4px; flex-wrap: wrap; }
.verbatim-k { font-weight: 600; color: var(--text-secondary); white-space: nowrap; }
.verbatim-v { color: var(--text-primary); white-space: pre-wrap; word-break: break-word; }
.table-header-citation-hint { display: inline-flex; align-items: center; gap: 6px; padding: 6px 10px; border-radius: var(--radius-sm); background: var(--status-missing-bg); border: 1px solid var(--status-missing-bd); color: var(--status-missing); font-size: 12px; font-weight: 600; }
.error-block p { margin: 4px 0 10px; }
.error-actions { display: flex; gap: 8px; }

@media (max-width: 980px) {
  .header-main-grid, .workbench-dual-grid, .admin-meta-table { grid-template-columns: 1fr; }
  .workbench-left-col { max-height: 320px; }
}
</style>
