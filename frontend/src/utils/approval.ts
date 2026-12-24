import type {
  ApprovalDecisionAction,
  ApprovalDecisionItem,
  ApprovalDetail,
  ApprovalExceptionItem,
  ApprovalFileItem,
  ApprovalItem,
  ApprovalStatus,
  ApprovalSummary,
  PriorExceptionAction,
  PriorExceptionDecisionItem,
  UserRole,
} from '@/api/types'
import { isArchiveFilename } from '@/utils/format'
import { getReviewStageMeta, normalizeReviewStage } from '@/utils/reviewStage'

export const OPEN_APPROVAL_STATUSES: ReadonlySet<string> = new Set<ApprovalStatus>([
  'pending_assignment',
  'pending_approval',
])

export const APPROVED_APPROVAL_STATUSES: ReadonlySet<string> = new Set<ApprovalStatus>([
  'approved',
  'approved_with_exception',
])

export function isApprovalOpen(status?: string | null): boolean {
  return Boolean(status && OPEN_APPROVAL_STATUSES.has(status))
}

export function isApprovedApprovalStatus(status?: string | null): boolean {
  return Boolean(status && APPROVED_APPROVAL_STATUSES.has(status))
}

export function isApprovalTerminal(status?: string | null): boolean {
  return Boolean(status && !OPEN_APPROVAL_STATUSES.has(status))
}

export function hasSuccessorApproval(
  approval?: Partial<Pick<ApprovalSummary, 'status' | 'next_id'>> | null,
): boolean {
  if (!approval) return false
  return Boolean((approval.next_id ?? '').trim()) || approval.status === 'superseded'
}

export function isActionableReturnedApproval(
  approval?: Partial<Pick<ApprovalSummary, 'status' | 'next_id' | 'replacement_pending'>> | null,
): boolean {
  if (!approval) return false
  return (
    approval.status === 'returned' &&
    !hasSuccessorApproval(approval) &&
    !approval.replacement_pending
  )
}

export function isSupersedableApproval(
  approval?: Partial<Pick<ApprovalSummary, 'status' | 'next_id' | 'replacement_pending'>> | null,
): boolean {
  if (!approval || hasSuccessorApproval(approval) || approval.replacement_pending) return false
  return (
    isApprovalOpen(approval.status) ||
    approval.status === 'returned' ||
    approval.status === 'withdrawn'
  )
}

export function formatUserRoleLabel(role?: UserRole | string | null): string {
  switch (role) {
    case 'admin':
      return '系统管理员'
    case 'manager':
      return '项目经理'
    case 'user':
    default:
      return '普通成员'
  }
}

export interface ApprovalBadgeMeta {
  key: string
  label: string
  shortLabel: string
  sealClass:
    | 'is-seal-approved'
    | 'is-seal-exception'
    | 'is-seal-returned'
    | 'is-seal-pending'
    | 'is-seal-assign'
    | 'is-seal-muted'
  chipClass: string
  nextStep: string
  assigneeText: string
}

export function getApprovalStatusMeta(
  approval?: Partial<ApprovalSummary> | null,
  options?: { taskStatus?: string | null; hasApproval?: boolean; unavailable?: boolean },
): ApprovalBadgeMeta {
  if (!approval && (options?.unavailable || options?.hasApproval)) {
    const failed = Boolean(options?.unavailable)
    const label = failed ? '审批状态暂不可用' : '已送审 · 详情限审批相关人员查看'
    return { key: failed ? 'unavailable' : 'restricted', label, shortLabel: failed ? label : '已送审',
      chipClass: 'is-neutral', sealClass: 'is-seal-muted', nextStep: failed ? '请刷新后重试。' : '该报告已进入人工审批流程。', assigneeText: '—' }
  }
  const taskStatus = (options?.taskStatus ?? '').trim()
  if (!approval || !approval.status) {
    if (taskStatus === 'queued' || taskStatus === 'running') {
      return {
        key: 'task_running',
        label: 'AI 核验进行中 · 尚未送审',
        shortLabel: '核验中未送审',
        sealClass: 'is-seal-muted',
        chipClass: 'is-incomplete',
        nextStep: '等待 AI 自动核验结束后可送交项目经理审批',
        assigneeText: '—',
      }
    }
    if (taskStatus === 'failed' || taskStatus === 'cancelled' || taskStatus === 'interrupted') {
      return {
        key: 'not_submittable',
        label: '任务未完成 · 不可送审',
        shortLabel: '未完成不可送审',
        sealClass: 'is-seal-muted',
        chipClass: 'is-incomplete',
        nextStep: '失败、取消或中断的任务不能送交审批，请重新执行审核',
        assigneeText: '—',
      }
    }
    return {
      key: 'not_submitted',
      label: '自检草稿 · 未送审',
      shortLabel: '未送审',
      sealClass: 'is-seal-muted',
      chipClass: 'is-neutral',
      nextStep: '当前仅为 AI 机审结果，不可作为正式送签依据；可选择正式项目送交经理审批',
      assigneeText: '未送审',
    }
  }

  const stage = normalizeReviewStage(approval.scope_stage)
  const isPreSig = stage === 'pre_signature'
  const assignee = (approval.assignee_name ?? '').trim()

  switch (approval.status) {
    case 'pending_assignment':
      return {
        key: 'pending_assignment',
        label: '待指派项目经理',
        shortLabel: '待指派经理',
        sealClass: 'is-seal-assign',
        chipClass: 'is-missing',
        nextStep: '请管理员指派在用经理。项目尚未指派且由经理本人创建时，该经理可在维保项目中点「由我负责」',
        assigneeText: '待指派',
      }
    case 'pending_approval':
      return {
        key: 'pending_approval',
        label: assignee ? `待项目经理审批（${assignee}）` : '待项目经理审批',
        shortLabel: '待经理审批',
        sealClass: 'is-seal-pending',
        chipClass: 'is-brand',
        nextStep: assignee
          ? `待项目经理 ${assignee} 逐项复核并签批（当前仅为 AI 机审结果，不可作为送签依据）`
          : '待项目经理逐项复核并签批（当前仅为 AI 机审结果，不可作为送签依据）',
        assigneeText: assignee || '待指派',
      }
    case 'approved':
      return {
        key: 'approved',
        label: isPreSig ? '已批准送签（初审 · 待签章后复核）' : '已批准送签',
        shortLabel: isPreSig ? '已批准送签（初审）' : '已批准送签',
        sealClass: 'is-seal-approved',
        chipClass: 'is-pass',
        nextStep: isPreSig
          ? '仅批准本次初审版本送签。取得盖章终稿后须重新上传并发起「新版材料复核」'
          : '人工签批已完成，当前送审快照已归档锁定',
        assigneeText: assignee || '已签批',
      }
    case 'approved_with_exception':
      return {
        key: 'approved_with_exception',
        label: isPreSig ? '含例外批准送签（初审 · 待签章后复核）' : '含例外批准送签',
        shortLabel: isPreSig ? '含例外批准（初审）' : '含例外批准送签',
        sealClass: 'is-seal-exception',
        chipClass: 'is-missing',
        nextStep: isPreSig
          ? '已含例外批准本次送签。签章后复核时须逐项处置未结例外。'
          : '项目经理已批准送签，未结例外已记入项目台账。',
        assigneeText: assignee || '已签批',
      }
    case 'returned':
      if (hasSuccessorApproval(approval)) {
        return {
          key: 'returned_superseded',
          label: '已退回（已关联新版）',
          shortLabel: '已退回·有新版',
          sealClass: 'is-seal-muted',
          chipClass: 'is-incomplete',
          nextStep: '该退回单已提交新版送审，请前往新版审批单查看最新签批进度',
          assigneeText: assignee || '已关联新版',
        }
      }
      if (approval.replacement_pending) {
        return {
          key: 'returned_replacing',
          label: '已退回（补件审核中）',
          shortLabel: '补件审核中',
          sealClass: 'is-seal-pending',
          chipClass: 'is-brand',
          nextStep: '已发起补件新审核并正在处理中，完成后将接替本退回单',
          assigneeText: assignee || '补件处理中',
        }
      }
      return {
        key: 'returned',
        label: '已退回整改',
        shortLabel: '已退回整改',
        sealClass: 'is-seal-returned',
        chipClass: 'is-fail',
        nextStep: '请提交人按签批意见补件或整改后重新发起审核送审（或核实后重送）',
        assigneeText: assignee || '已退回',
      }
    case 'withdrawn':
      if (hasSuccessorApproval(approval)) {
        return {
          key: 'withdrawn_superseded',
          label: '已撤回（已关联新版）',
          shortLabel: '已撤回·有新版',
          sealClass: 'is-seal-muted',
          chipClass: 'is-incomplete',
          nextStep: '该撤回单已提交新版送审，请前往新版审批单查看最新签批进度',
          assigneeText: '已关联新版',
        }
      }
      if (approval.replacement_pending) {
        return {
          key: 'withdrawn_replacing',
          label: '已撤回（补件审核中）',
          shortLabel: '补件审核中',
          sealClass: 'is-seal-pending',
          chipClass: 'is-brand',
          nextStep: '已发起补件新审核并正在处理中，完成后将接替本撤回单',
          assigneeText: '补件处理中',
        }
      }
      return {
        key: 'withdrawn',
        label: '已撤回送审',
        shortLabel: '已撤回',
        sealClass: 'is-seal-muted',
        chipClass: 'is-incomplete',
        nextStep: '提交人已主动撤回本次送审，可修改材料发起新审核或重新送审当前报告',
        assigneeText: '已撤回',
      }
    case 'superseded':
    default:
      return {
        key: 'superseded',
        label: '已被新版替代',
        shortLabel: '已被替代',
        sealClass: 'is-seal-muted',
        chipClass: 'is-incomplete',
        nextStep: '同一项目已提交更新版本送审，本旧版已自动归档终止',
        assigneeText: '已替代',
      }
  }
}

export function formatDecisionActionLabel(action?: ApprovalDecisionAction | string | null): string {
  switch (action) {
    case 'verified':
      return '核实通过'
    case 'rectify':
      return '要求整改'
    case 'exception':
      return '例外放行'
    default:
      return '未处置'
  }
}

export function formatPriorExceptionActionLabel(action?: PriorExceptionAction | string | null): string {
  switch (action) {
    case 'close':
      return '已补齐核销关闭'
    case 'renew':
      return '例外续批'
    default:
      return '待核销处置'
  }
}

export function formatApprovalHistoryAction(action?: string | null): string {
  switch (action) {
    case 'submit':
      return '正式提交送审'
    case 'draft':
      return '保存处置草稿'
    case 'request_review':
      return '已提交独立复核（旧流程）'
    case 'resume_approval':
      return '转回项目经理签批'
    case 'approve':
      return '批准签批通过'
    case 'return':
      return '退回要求整改'
    case 'withdraw':
      return '提交人撤回送审'
    case 'reassign':
      return '更新项目经理指派'
    case 'superseded':
      return '被同项目新版报告替代'
    case 'open':
      return '登记项目例外承诺'
    case 'close':
      return '核实补齐并核销关闭'
    case 'renew':
      return '例外承诺续批更新'
    default:
      return action || '流转操作'
  }
}

export function formatApprovalStageLabel(stage?: string | null): string {
  if (!stage) return '材料审核'
  return getReviewStageMeta(stage).label
}

export function getLocalTodayIsoDate(): string {
  const now = new Date()
  const y = now.getFullYear()
  const m = String(now.getMonth() + 1).padStart(2, '0')
  const d = String(now.getDate()).padStart(2, '0')
  return `${y}-${m}-${d}`
}

export function isExceptionOverdue(
  ex: Pick<ApprovalExceptionItem, 'status' | 'due'>,
  todayIso = getLocalTodayIsoDate(),
): boolean {
  if (ex.status !== 'open') return false
  const due = (ex.due ?? '').trim()
  if (!/^\d{4}-\d{2}-\d{2}$/.test(due)) return false
  return due < todayIso
}

export function isExceptionStageExpired(
  ex: Pick<ApprovalExceptionItem, 'status' | 'stage'>,
  currentScopeStage?: string | null,
): boolean {
  if (ex.status !== 'open') return false
  const exStage = normalizeReviewStage(ex.stage)
  const curStage = normalizeReviewStage(currentScopeStage)
  return exStage === 'pre_signature' && curStage !== 'pre_signature'
}

export interface ApprovalGateEvaluation {
  canApprove: boolean
  hasExceptionOrRenew: boolean
  unhandledRequiredKeys: string[]
  unhandledPriorIds: string[]
  rectifyKeys: string[]
  fieldErrors: string[]
  blockingReasons: string[]
}

export function evaluateApprovalGates(params: {
  items: ApprovalItem[]
  files: ApprovalFileItem[]
  openPriorExceptions: ApprovalExceptionItem[]
  decisions: Record<string, ApprovalDecisionItem | undefined>
  priorDecisions: Record<string, PriorExceptionDecisionItem | undefined>
  note: string
}): ApprovalGateEvaluation {
  const {
    items,
    files,
    openPriorExceptions,
    decisions,
    priorDecisions,
    note,
  } = params

  const fileIds = new Set(files.map((f) => f.id))
  const unhandledRequiredKeys: string[] = []
  const unhandledPriorIds: string[] = []
  const rectifyKeys: string[] = []
  const fieldErrors: string[] = []
  let hasExceptionOrRenew = false

  for (const item of items) {
    const dec = decisions[item.key]
    if (!dec || !dec.action) {
      if (item.required) {
        unhandledRequiredKeys.push(item.key)
      }
      continue
    }
    if (dec.action === 'rectify') {
      rectifyKeys.push(item.key)
    } else if (dec.action === 'verified') {
      if (!(dec.note ?? '').trim()) {
        fieldErrors.push(`「${item.title}」选择核实通过时须填写核实意见`)
      }
      if (!dec.evidence_file_id || !fileIds.has(dec.evidence_file_id)) {
        fieldErrors.push(`「${item.title}」选择核实通过时须绑定本次送审快照内的依据文件`)
      }
    } else if (dec.action === 'exception') {
      hasExceptionOrRenew = true
      if (item.unverified) {
        fieldErrors.push(`「${item.title}」属于未核验项，严禁例外放行，请人工核实或退回重跑`)
      }
      if (!(dec.note ?? '').trim() || !(dec.stage ?? '').trim()) {
        fieldErrors.push(`「${item.title}」例外放行须填写接受理由及适用阶段`)
      }
      const hasOwner = Boolean((dec.owner ?? '').trim())
      const hasDue = Boolean((dec.due ?? '').trim())
      if (hasOwner !== hasDue) {
        fieldErrors.push(`「${item.title}」补件责任人与承诺期限须成对填写`)
      } else if (hasDue && !/^\d{4}-\d{2}-\d{2}$/.test((dec.due ?? '').trim())) {
        fieldErrors.push(`「${item.title}」承诺期限须为 YYYY-MM-DD 格式`)
      }
    }
  }

  for (const ex of openPriorExceptions) {
    const pDec = priorDecisions[ex.id]
    const label = ex.title || ex.id
    if (!pDec || !pDec.action) {
      unhandledPriorIds.push(ex.id)
      continue
    }
    if (pDec.action === 'close') {
      if (!(pDec.note ?? '').trim()) {
        fieldErrors.push(`历史例外「${label}」核销关闭须填写核实说明`)
      }
      if (!pDec.evidence_file_id || !fileIds.has(pDec.evidence_file_id)) {
        fieldErrors.push(`历史例外「${label}」核销关闭须选择本次送审快照内的补件证据`)
      }
    } else if (pDec.action === 'renew') {
      hasExceptionOrRenew = true
      if (!(pDec.note ?? '').trim() || !(pDec.stage ?? '').trim()) {
        fieldErrors.push(`历史例外「${label}」续批须填写理由及适用阶段`)
      }
      const hasOwner = Boolean((pDec.owner ?? '').trim())
      const hasDue = Boolean((pDec.due ?? '').trim())
      if (hasOwner !== hasDue) {
        fieldErrors.push(`历史例外「${label}」责任人与承诺期限须成对填写`)
      } else if (hasDue && !/^\d{4}-\d{2}-\d{2}$/.test((pDec.due ?? '').trim())) {
        fieldErrors.push(`历史例外「${label}」承诺期限须为 YYYY-MM-DD 格式`)
      }
    }
  }

  const blockingReasons: string[] = []
  if (unhandledRequiredKeys.length > 0) {
    blockingReasons.push(`仍有 ${unhandledRequiredKeys.length} 项必处理问题/未核验项尚未给出处置结论`)
  }
  if (unhandledPriorIds.length > 0) {
    blockingReasons.push(`项目仍有 ${unhandledPriorIds.length} 项未结历史例外待核销或续批`)
  }
  if (rectifyKeys.length > 0) {
    blockingReasons.push(`存在 ${rectifyKeys.length} 项标记为「要求整改」，不能批准（仅可退回整改或保存草稿）`)
  }
  blockingReasons.push(...fieldErrors)
  if (!note.trim()) {
    blockingReasons.push('请填写整份报告的签批意见')
  }

  return {
    canApprove: blockingReasons.length === 0,
    hasExceptionOrRenew,
    unhandledRequiredKeys,
    unhandledPriorIds,
    rectifyKeys,
    fieldErrors,
    blockingReasons,
  }
}

export function approvalDisplayPriority(
  item?: Partial<Pick<ApprovalSummary, 'status' | 'next_id' | 'replacement_pending'>> | null,
): number {
  if (!item || !item.status) return -1
  // Associated approved conclusions always take top priority in list views
  if (isApprovedApprovalStatus(item.status)) return 4
  if (isApprovalOpen(item.status)) return 3
  if (!hasSuccessorApproval(item) && !item.replacement_pending && (item.status === 'returned' || item.status === 'withdrawn')) {
    return 2
  }
  if (!hasSuccessorApproval(item) && item.replacement_pending) return 1
  return 0
}

export function buildLatestApprovalBySourceMap(
  approvals: ApprovalSummary[],
  kind: 'audit' | 'document',
): Map<string, ApprovalSummary> {
  const map = new Map<string, ApprovalSummary>()
  for (const item of approvals) {
    if (item.source_kind !== kind || !item.source_id) continue
    const existing = map.get(item.source_id)
    // listApprovals is ordered updated_at DESC; keep approved conclusions prioritized over non-approved
    if (!existing || approvalDisplayPriority(item) > approvalDisplayPriority(existing)) {
      map.set(item.source_id, item)
    }
  }
  return map
}

export function resolveDocumentPreferredApproval(
  doc: { latest_review_id?: string; reviews?: Array<{ id: string }> },
  docApprovalMap: Map<string, ApprovalSummary>,
): ApprovalSummary | undefined {
  const candidateReviewIds: string[] = []
  if (doc.latest_review_id) candidateReviewIds.push(doc.latest_review_id)
  for (const r of doc.reviews ?? []) {
    if (r?.id && !candidateReviewIds.includes(r.id)) {
      candidateReviewIds.push(r.id)
    }
  }
  let best: ApprovalSummary | undefined
  for (const revId of candidateReviewIds) {
    const candidate = docApprovalMap.get(revId)
    if (!candidate) continue
    if (!best || approvalDisplayPriority(candidate) > approvalDisplayPriority(best)) {
      best = candidate
    }
  }
  return best
}

export interface ClassifiedApprovalFiles {
  actualFiles: ApprovalFileItem[]
  archiveFiles: ApprovalFileItem[]
  contractFiles: ApprovalFileItem[]
  materialFiles: ApprovalFileItem[]
  isArchiveId: Set<string>
}

export function classifyApprovalFiles(files: ApprovalFileItem[] | null | undefined): ClassifiedApprovalFiles {
  const list = Array.isArray(files) ? files : []
  const memberArchiveNames = new Set(
    list.map((f) => (f.archive_name ?? '').trim()).filter(Boolean),
  )
  const actualFiles: ApprovalFileItem[] = []
  const archiveFiles: ApprovalFileItem[] = []
  const contractFiles: ApprovalFileItem[] = []
  const materialFiles: ApprovalFileItem[] = []
  const isArchiveId = new Set<string>()

  for (const f of list) {
    const isTopLevelArchive =
      f.is_archive === true ||
      (typeof f.snapshot_member_count === 'number' && f.snapshot_member_count > 0) ||
      (!(f.archive_path ?? '').trim() &&
        isArchiveFilename(f.name) &&
        (f.parse_status === 'raw_only' || memberArchiveNames.has((f.name ?? '').trim())))

    if (isTopLevelArchive) {
      archiveFiles.push(f)
      if (f.id) isArchiveId.add(f.id)
    } else {
      actualFiles.push(f)
      if (f.type === 'contracts') {
        contractFiles.push(f)
      } else {
        materialFiles.push(f)
      }
    }
  }

  return {
    actualFiles,
    archiveFiles,
    contractFiles,
    materialFiles,
    isArchiveId,
  }
}

export function isItemDecisionFieldComplete(
  item: ApprovalItem,
  dec: ApprovalDecisionItem | undefined | null,
  validFileIds: ReadonlySet<string>,
): boolean {
  if (!dec || !dec.action) return false
  if (dec.action === 'rectify') return true
  if (dec.action === 'verified') {
    return Boolean((dec.note ?? '').trim() && dec.evidence_file_id && validFileIds.has(dec.evidence_file_id))
  }
  if (dec.action === 'exception') {
    if (item.unverified) return false
    if (!(dec.note ?? '').trim() || !(dec.stage ?? '').trim()) return false
    const hasOwner = Boolean((dec.owner ?? '').trim())
    const hasDue = Boolean((dec.due ?? '').trim())
    if (hasOwner !== hasDue) return false
    if (hasDue && !/^\d{4}-\d{2}-\d{2}$/.test((dec.due ?? '').trim())) return false
    return true
  }
  return false
}

export function isPriorDecisionFieldComplete(
  pDec: PriorExceptionDecisionItem | undefined | null,
  validFileIds: ReadonlySet<string>,
): boolean {
  if (!pDec || !pDec.action) return false
  if (pDec.action === 'close') {
    return Boolean((pDec.note ?? '').trim() && pDec.evidence_file_id && validFileIds.has(pDec.evidence_file_id))
  }
  if (pDec.action === 'renew') {
    if (!(pDec.note ?? '').trim() || !(pDec.stage ?? '').trim()) return false
    const hasOwner = Boolean((pDec.owner ?? '').trim())
    const hasDue = Boolean((pDec.due ?? '').trim())
    if (hasOwner !== hasDue) return false
    if (hasDue && !/^\d{4}-\d{2}-\d{2}$/.test((pDec.due ?? '').trim())) return false
    return true
  }
  return false
}

function normalizeDecisionSnapshot(
  d?: { action?: string; note?: string; evidence_file_id?: string; stage?: string; owner?: string; due?: string } | null,
): string {
  if (!d || !d.action) return ''
  return JSON.stringify({
    action: d.action || '',
    note: (d.note ?? '').trim(),
    evidence_file_id: d.evidence_file_id || '',
    stage: (d.stage ?? '').trim(),
    owner: (d.owner ?? '').trim(),
    due: (d.due ?? '').trim(),
  })
}

export interface ManagerDispositionProgress {
  totalMandatory: number
  completedMandatory: number
  incompleteSelectedCount: number
  unhandledMandatoryCount: number
  completeItemKeys: Set<string>
  incompleteSelectedItemKeys: Set<string>
  completePriorIds: Set<string>
  incompleteSelectedPriorIds: Set<string>
  unsavedItemKeys: Set<string>
  unsavedPriorIds: Set<string>
  noteUnsaved: boolean
  totalUnsavedCount: number
  nextPendingTarget:
    | { kind: 'prior'; id: string }
    | { kind: 'item'; key: string }
    | null
}

export function evaluateManagerDispositionProgress(params: {
  items: ApprovalItem[]
  files: ApprovalFileItem[]
  openPriorExceptions: ApprovalExceptionItem[]
  decisions: Record<string, ApprovalDecisionItem | undefined>
  savedDecisions?: Record<string, ApprovalDecisionItem | undefined> | null
  priorDecisions: Record<string, PriorExceptionDecisionItem | undefined>
  savedPriorDecisions?: Record<string, PriorExceptionDecisionItem | undefined> | null
  note: string
  savedNote?: string | null
}): ManagerDispositionProgress {
  const {
    items,
    files,
    openPriorExceptions,
    decisions,
    savedDecisions,
    priorDecisions,
    savedPriorDecisions,
    note,
    savedNote,
  } = params

  const validFileIds = new Set(files.map((f) => f.id))
  const completeItemKeys = new Set<string>()
  const incompleteSelectedItemKeys = new Set<string>()
  const completePriorIds = new Set<string>()
  const incompleteSelectedPriorIds = new Set<string>()
  const unsavedItemKeys = new Set<string>()
  const unsavedPriorIds = new Set<string>()

  let totalMandatory = 0
  let completedMandatory = 0
  let incompleteSelectedCount = 0
  let unhandledMandatoryCount = 0
  let nextPendingTarget: ManagerDispositionProgress['nextPendingTarget'] = null

  for (const ex of openPriorExceptions) {
    totalMandatory += 1
    const cur = priorDecisions[ex.id]
    const saved = savedPriorDecisions?.[ex.id]
    if (normalizeDecisionSnapshot(cur) !== normalizeDecisionSnapshot(saved)) {
      unsavedPriorIds.add(ex.id)
    }
    if (!cur || !cur.action) {
      unhandledMandatoryCount += 1
      if (!nextPendingTarget) nextPendingTarget = { kind: 'prior', id: ex.id }
    } else if (isPriorDecisionFieldComplete(cur, validFileIds)) {
      completedMandatory += 1
      completePriorIds.add(ex.id)
    } else {
      incompleteSelectedCount += 1
      incompleteSelectedPriorIds.add(ex.id)
      if (!nextPendingTarget) nextPendingTarget = { kind: 'prior', id: ex.id }
    }
  }

  for (const item of items) {
    const cur = decisions[item.key]
    const saved = savedDecisions?.[item.key]
    if (normalizeDecisionSnapshot(cur) !== normalizeDecisionSnapshot(saved)) {
      unsavedItemKeys.add(item.key)
    }
    if (item.required) totalMandatory += 1

    if (!cur || !cur.action) {
      if (item.required) {
        unhandledMandatoryCount += 1
        if (!nextPendingTarget) nextPendingTarget = { kind: 'item', key: item.key }
      }
    } else if (isItemDecisionFieldComplete(item, cur, validFileIds)) {
      completeItemKeys.add(item.key)
      if (item.required) completedMandatory += 1
    } else {
      incompleteSelectedItemKeys.add(item.key)
      incompleteSelectedCount += 1
      if (item.required && !nextPendingTarget) {
        nextPendingTarget = { kind: 'item', key: item.key }
      }
    }
  }

  const noteUnsaved = note.trim() !== (savedNote ?? '').trim()
  const totalUnsavedCount =
    unsavedItemKeys.size + unsavedPriorIds.size + (noteUnsaved ? 1 : 0)

  return {
    totalMandatory,
    completedMandatory,
    incompleteSelectedCount,
    unhandledMandatoryCount,
    completeItemKeys,
    incompleteSelectedItemKeys,
    completePriorIds,
    incompleteSelectedPriorIds,
    unsavedItemKeys,
    unsavedPriorIds,
    noteUnsaved,
    totalUnsavedCount,
    nextPendingTarget,
  }
}

export function extractOpenPriorExceptions(detail: ApprovalDetail | null | undefined): ApprovalExceptionItem[] {
  if (!detail) return []
  if (isApprovalOpen(detail.status)) {
    return (detail.exceptions ?? []).filter((e) => e.status === 'open')
  }
  return []
}
