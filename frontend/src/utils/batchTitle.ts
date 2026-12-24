import type { AuditCoverageState, AuditSummary, SelectionInfo } from '../api/types'
import { reviewLabel, summaryOnly } from './auditCoverage'

export type SwissBadgeTone =
  | 'pass'
  | 'fail'
  | 'missing'
  | 'doubt'
  | 'incomplete'
  | 'neutral'
  | 'brand'

export interface BatchTitleOptions {
  mode?: string | null
  resumeFullText?: boolean
  reconcileDisagreements?: boolean
  fastFullText?: boolean
  strictFullText?: boolean
  createdAt?: string | null
  id?: string | null
  materialCount?: number | null
  contractCount?: number | null
  sourceArchiveNames?: string[] | null
}

export interface ResolvedBatchTitle {
  displayTitle: string
  isCustom: boolean
  rawTitle: string
  shortId: string
  batchModeLabel: string
  shortTime: string
  subline: string
}

export interface TaskRunBadgeMeta {
  key: string
  label: string
  tone: SwissBadgeTone
  chipClass: string
  isTerminal: boolean
}

export interface AuditConclusionInput {
  summary?: AuditSummary | null
  methodAware?: boolean
  arithmeticOnly?: boolean
  fileConflict?: boolean
  coverageState?: AuditCoverageState
  ruleReviewState?: AuditCoverageState
  tableState?: SelectionInfo['table_state']
  taskStatus?: string | null
  hasUnreadableContract?: boolean
  hasPartialContract?: boolean
  contractCount?: number | null
  unreadableContractCount?: number | null
}

export interface AuditConclusionMeta {
  key:
    | 'insufficient_basis'
    | 'partial_basis_limited'
    | 'partial_scan_basis'
    | 'manual_review_pages'
    | 'table_review'
    | 'fail'
    | 'missing'
    | 'doubt'
    | 'pass'
    | 'incomplete'
    | 'running'
    | 'pending_detail'
  label:
    | '合同依据不足'
    | '部分合同依据受限'
    | '合同部分待核'
    | '原件待人工复核'
    | '计分存在差异'
    | '评分依据存疑'
    | '表格核验待补充'
    | '存在不符'
    | '存在缺项'
    | '待人工复核'
    | 'AI 初核无异常'
    | '初核未见异常'
    | '已核项未见异常'
    | '初筛未见异常'
    | '核验未完成'
    | '综合未完成'
    | '核验中'
    | '查看整批结论'
  tone: SwissBadgeTone
  chipClass: string
  reason: string
}

const FILE_EXT_RE =
  /\.(?:pdf|docx?|xlsx?|csv|txt|md|zip|rar|7z|tar|gz|png|jpe?g|webp|bmp|tiff?|wps|et)(?:$|\s|[)）】」』，,；;·])/i

const RECURSIVE_MODE_PREFIX_RE =
  /^(?:局部重跑|资料复审|重新审核|复审|重跑)\s*[·:：\-—]\s*(.+)$/

const GENERIC_AUTO_TITLE_RE =
  /^(?:未命名|默认|新建)?(?:AI)?(?:材料|资料|验收)?(?:自动)?(?:审核|复审|核验|重跑)(?:报告|任务|记录)?$/i

const SYSTEM_COUNT_TITLE_RE =
  /^(?:验收审核|材料审核|自动审核|执行审核|资料复审|局部重跑|审核|复审)\s*[·:：\-—]?\s*\d+\s*份(?:材料|文件|资料)$/

const MULTI_FILE_SUFFIX_RE = /等\s*\d+\s*份(?:材料|文件|资料)?$/

const GO_BATCH_ARCHIVE_TITLE_RE = /^验收审核\s*[·:：]\s*.+$/

const AUTO_SLUG_FILENAME_RE = /^[^\s]+_[0-9]{8}(?:[_-][0-9]{4,6})?$/

// Legacy single-file auto-generated format: "<合同文件名去扩展名> 验收审核 YYYYMMDD-HHmm"
const LEGACY_SINGLE_FILE_AUDIT_TS_RE =
  /^.+\s+(?:验收审核|材料审核|资料复审|局部重跑|自动审核|复审|审核)\s+(\d{4})(\d{2})(\d{2})[-_](\d{2})(\d{2})(?:\d{2})?$/

export function formatBatchShortId(id: string | undefined | null): string {
  const trimmed = (id ?? '').trim().replace(/^#+/, '')
  if (!trimmed) return ''
  return `#${trimmed.slice(0, 8)}`
}

export function formatBatchShortTime(createdAt: string | undefined | null): string {
  const raw = (createdAt ?? '').trim()
  if (!raw) return ''
  const dt = new Date(raw)
  if (Number.isNaN(dt.getTime())) {
    const fallback = raw.match(/(\d{2}-\d{2})[T\s](\d{2}:\d{2})/)
    return fallback ? `${fallback[1]} ${fallback[2]}` : ''
  }
  const pad = (n: number) => String(n).padStart(2, '0')
  const nowYear = new Date().getFullYear()
  const year = dt.getFullYear()
  const md = `${pad(dt.getMonth() + 1)}-${pad(dt.getDate())} ${pad(dt.getHours())}:${pad(dt.getMinutes())}`
  return year !== nowYear ? `${year}-${md}` : md
}

export function getBatchModeLabel(mode: string | undefined | null): string {
  const normalized = (mode ?? '').trim().toLowerCase()
  if (normalized === 'reaudit') return '整批复审'
  if (normalized === 'retry') return '局部重跑'
  return '整批审核'
}

export function buildDefaultBatchAuditTitle(options: {
  projectHint?: string | null
  mode?: string | null
  now?: Date
} = {}): string {
  const dt = options.now ?? new Date()
  const pad = (n: number) => String(n).padStart(2, '0')
  const stamp = `${pad(dt.getMonth() + 1)}-${pad(dt.getDate())} ${pad(dt.getHours())}:${pad(dt.getMinutes())}`
  const modeLabel = getBatchModeLabel(options.mode)
  const rawHint = (options.projectHint ?? '')
    .trim()
    .replace(/\.(?:zip|rar|7z|tar|gz|pdf|docx?|xlsx?|csv|txt|md)$/i, '')
    .trim()
  if (rawHint) {
    return `${rawHint.slice(0, 80)} · ${modeLabel} ${stamp}`
  }
  return `${modeLabel} · ${stamp}`
}

export function isSystemSingleFileTitle(rawTitle: string | undefined | null): boolean {
  const trimmed = (rawTitle ?? '').trim()
  if (!trimmed) return true

  const unwrapped = trimmed.match(RECURSIVE_MODE_PREFIX_RE)
  if (unwrapped && unwrapped[1]) {
    return isSystemSingleFileTitle(unwrapped[1])
  }

  if (LEGACY_SINGLE_FILE_AUDIT_TS_RE.test(trimmed)) return true
  if (GENERIC_AUTO_TITLE_RE.test(trimmed)) return true
  if (SYSTEM_COUNT_TITLE_RE.test(trimmed)) return true
  if (GO_BATCH_ARCHIVE_TITLE_RE.test(trimmed)) return true
  if (FILE_EXT_RE.test(trimmed)) return true
  if (MULTI_FILE_SUFFIX_RE.test(trimmed)) return true
  if (AUTO_SLUG_FILENAME_RE.test(trimmed)) return true

  const prefixed = trimmed.match(
    /^(?:材料审核|自动审核|执行审核|审核|复审)\s*[·:：\-—\s]\s*(.+)$/,
  )
  if (prefixed && prefixed[1]) {
    const rest = prefixed[1].trim()
    if (
      FILE_EXT_RE.test(rest) ||
      MULTI_FILE_SUFFIX_RE.test(rest) ||
      AUTO_SLUG_FILENAME_RE.test(rest) ||
      rest.includes('/') ||
      rest.includes('\\')
    ) {
      return true
    }
  }

  return false
}

function extractLegacyTitleShortTime(rawTitle: string): string {
  const m = rawTitle.trim().match(LEGACY_SINGLE_FILE_AUDIT_TS_RE)
  if (!m) return ''
  const [, yearStr, monthStr, dayStr, hourStr, minStr] = m
  const nowYear = String(new Date().getFullYear())
  const md = `${monthStr}-${dayStr} ${hourStr}:${minStr}`
  return yearStr !== nowYear ? `${yearStr}-${md}` : md
}

function normalizeSourceArchiveNames(names: string[] | undefined | null): string[] {
  if (!Array.isArray(names)) return []
  const out: string[] = []
  const seen = new Set<string>()
  for (const raw of names) {
    if (typeof raw !== 'string') continue
    const trimmed = raw.trim()
    if (!trimmed || seen.has(trimmed)) continue
    seen.add(trimmed)
    out.push(trimmed)
  }
  return out
}

function stripArchiveExtension(name: string): string {
  return name.replace(/\.(?:zip|rar|7z|tar\.gz|tgz|tar|gz)$/i, '').trim()
}

export function resolveBatchDisplayTitle(
  rawTitle: string | undefined | null,
  options: BatchTitleOptions = {},
): ResolvedBatchTitle {
  const trimmed = (rawTitle ?? '').trim()
  const batchModeLabel = options.strictFullText ? '材料自检' : options.fastFullText ? '历史初筛'
    : options.reconcileDisagreements ? '综合复核'
    : options.resumeFullText ? '全文核验' : getBatchModeLabel(options.mode)
  const shortTime =
    formatBatchShortTime(options.createdAt) || extractLegacyTitleShortTime(trimmed)
  const shortId = formatBatchShortId(options.id)
  const isCustom = !isSystemSingleFileTitle(trimmed)

  const countParts: string[] = []
  if (typeof options.materialCount === 'number' && options.materialCount >= 0) {
    countParts.push(`验收 ${options.materialCount} 份`)
  }
  if (typeof options.contractCount === 'number' && options.contractCount > 0) {
    countParts.push(`合同 ${options.contractCount} 份`)
  }

  const archives = normalizeSourceArchiveNames(options.sourceArchiveNames)
  const primaryArchive = archives[0] ?? ''
  const primaryPackageBase = primaryArchive
    ? stripArchiveExtension(primaryArchive) || primaryArchive
    : ''
  const archiveSubPart =
    archives.length === 1
      ? `来源包 ${archives[0]}`
      : archives.length > 1
        ? `来源包 ${archives[0]} 等 ${archives.length} 个`
        : ''

  let displayTitle: string
  let subline: string

  if (isCustom) {
    displayTitle = trimmed
    subline = [batchModeLabel, shortTime, shortId, ...countParts, archiveSubPart]
      .filter(Boolean)
      .join(' · ')
  } else if (primaryPackageBase) {
    const pkgLabel =
      archives.length > 1 ? `${primaryPackageBase} 等 ${archives.length} 包` : primaryPackageBase
    if (shortTime) {
      displayTitle = `${pkgLabel} · ${batchModeLabel} ${shortTime}`
    } else if (shortId) {
      displayTitle = `${pkgLabel} · ${batchModeLabel} ${shortId}`
    } else {
      displayTitle = `${pkgLabel} · ${batchModeLabel}`
    }
    subline = [shortId ? `批次 ${shortId}` : '', ...countParts, archiveSubPart]
      .filter(Boolean)
      .join(' · ')
  } else {
    if (shortTime) {
      displayTitle = `${batchModeLabel} · ${shortTime}`
    } else if (shortId) {
      displayTitle = `${batchModeLabel} · ${shortId}`
    } else {
      displayTitle = batchModeLabel
    }
    subline = [shortId ? `批次 ${shortId}` : '', ...countParts].filter(Boolean).join(' · ')
  }

  return {
    displayTitle,
    isCustom,
    rawTitle: trimmed,
    shortId,
    batchModeLabel,
    shortTime,
    subline,
  }
}

export function getTaskRunBadgeMeta(
  status: string | undefined | null,
  coverageState?: AuditCoverageState,
  ruleReviewState?: AuditCoverageState,
  tableState?: SelectionInfo['table_state'],
  methodAware = false,
): TaskRunBadgeMeta {
  const s = (status ?? '').trim()
  if (s === 'completed' && tableState === 'pending') {
    return { key: 'incomplete', label: '表格核验待补充', tone: 'incomplete', chipClass: 'is-incomplete', isTerminal: true }
  }
  if (s === 'completed' && (coverageState !== 'complete' || ruleReviewState !== 'complete')) {
    const legacy = !coverageState || coverageState === 'legacy' || summaryOnly(coverageState, ruleReviewState)
    return {
      key: legacy ? 'legacy' : 'incomplete',
      label: reviewLabel(coverageState, ruleReviewState),
      tone: 'incomplete', chipClass: 'is-incomplete', isTerminal: true,
    }
  }
  switch (s) {
    case 'completed':
      return {
        key: 'completed',
        label: methodAware ? '核验已完成' : 'AI 核验已完成',
        tone: 'neutral',
        chipClass: 'is-neutral',
        isTerminal: true,
      }
    case 'running':
      return {
        key: 'running',
        label: '任务进行中',
        tone: 'brand',
        chipClass: 'is-brand',
        isTerminal: false,
      }
    case 'queued':
      return {
        key: 'queued',
        label: '任务排队中',
        tone: 'incomplete',
        chipClass: 'is-incomplete',
        isTerminal: false,
      }
    case 'partial_success':
      return {
        key: 'partial_success',
        label: '任务部分完成',
        tone: 'missing',
        chipClass: 'is-missing',
        isTerminal: true,
      }
    case 'failed':
      return {
        key: 'failed',
        label: '任务执行失败',
        tone: 'fail',
        chipClass: 'is-fail',
        isTerminal: true,
      }
    case 'cancelled':
      return {
        key: 'cancelled',
        label: '任务已取消',
        tone: 'incomplete',
        chipClass: 'is-incomplete',
        isTerminal: true,
      }
    case 'interrupted':
      return {
        key: 'interrupted',
        label: '任务已中断',
        tone: 'missing',
        chipClass: 'is-missing',
        isTerminal: true,
      }
    default:
      return {
        key: s || 'unknown',
        label: '任务状态未知',
        tone: 'incomplete',
        chipClass: 'is-incomplete',
        isTerminal: false,
      }
  }
}

function resolveContractBasisBadge(input: AuditConclusionInput): AuditConclusionMeta | null {
  const rawUnreadable =
    typeof input.unreadableContractCount === 'number' &&
    Number.isFinite(input.unreadableContractCount) &&
    input.unreadableContractCount >= 0
      ? Math.trunc(input.unreadableContractCount)
      : null
  const rawContracts =
    typeof input.contractCount === 'number' &&
    Number.isFinite(input.contractCount) &&
    input.contractCount >= 0
      ? Math.trunc(input.contractCount)
      : null

  const unreadableCnt =
    rawUnreadable !== null ? rawUnreadable : input.hasUnreadableContract ? 1 : 0
  const anyUnreadable = Boolean(input.hasUnreadableContract) || unreadableCnt > 0

  if (anyUnreadable) {
    if (rawContracts !== null && rawContracts > 0 && unreadableCnt > 0 && unreadableCnt < rawContracts) {
      return {
        key: 'partial_basis_limited',
        label: '部分合同依据受限',
        tone: 'missing',
        chipClass: 'is-missing',
        reason: `共 ${rawContracts} 份合同中 ${unreadableCnt} 份未取得可读正文，该部分合同依据受限`,
      }
    }
    return {
      key: 'insufficient_basis',
      label: '合同依据不足',
      tone: 'missing',
      chipClass: 'is-missing',
      reason: '合同依据未取得可读正文，本次仅能按验收材料核查',
    }
  }

  if (input.hasPartialContract) {
    return {
      key: 'partial_scan_basis',
      label: '合同部分待核',
      tone: 'doubt',
      chipClass: 'is-doubt',
      reason: '合同仍有内容未能核实，请对照识读提示和原件复核相关条款。',
    }
  }

  return null
}

export function getAuditConclusionBadges(
  input: AuditConclusionInput = {},
): AuditConclusionMeta[] {
  const badges = pointConclusionBadges(input)
  const discrepancies = Number(input.summary?.score_differences || 0)
  const doubts = input.arithmeticOnly ? 0 : Number(input.summary?.score_doubts || 0)
  const gap = input.tableState === 'pending'
  if (discrepancies || doubts || gap) {
    return [...badges.filter(b => b.key !== 'pass' && b.key !== 'pending_detail'), {
      key: 'table_review',
      label: gap ? '表格核验待补充' : discrepancies ? '计分存在差异' : '评分依据存疑',
      tone: discrepancies ? 'fail' : 'doubt',
      chipClass: discrepancies ? 'is-fail' : 'is-doubt',
      reason: input.arithmeticOnly ? '请查看表内分值、档位和公式的核算记录。'
        : gap ? '请查看表格结构、计分和佐证的待核原因。' : '请查看报告中的计分复算和评分依据。',
    }]
  }
  if (input.summary?.manual_review_required !== true && !input.fileConflict) return badges
  const remaining = badges.filter(b => b.key !== 'pass' && b.key !== 'pending_detail')
  if (input.summary?.synthesis_incomplete) {
    return [...remaining.filter(b => b.key !== 'incomplete'), {
      key: 'incomplete',
      label: '综合未完成',
      tone: 'incomplete',
      chipClass: 'is-incomplete',
      reason: '已有核验发现，仍需补齐综合判断。请在报告中查看具体原因。',
    }]
  }
  return [...remaining, {
    key: 'manual_review_pages',
    label: '原件待人工复核',
    tone: 'doubt',
    chipClass: 'is-doubt',
    reason: input.fileConflict ? '有单文件结果与全批结论不一致，请按目录核查。' : '部分原件仍有未核验内容，请在报告中查看文件、页码或解析提示。',
  }]
}

function pointConclusionBadges(input: AuditConclusionInput): AuditConclusionMeta[] {
  const status = (input.taskStatus ?? '').trim()
  const basisBadge = resolveContractBasisBadge(input)

  if (status === 'queued' || status === 'running') {
    const runningBadge: AuditConclusionMeta = {
      key: 'running',
      label: '核验中',
      tone: 'brand',
      chipClass: 'is-brand',
      reason: '整批材料核验任务正在执行中',
    }
    return basisBadge ? [runningBadge, basisBadge] : [runningBadge]
  }

  const s = input.summary ?? null
  const failCount = typeof s?.fail === 'number' ? s.fail : 0
  const missingCount = typeof s?.missing === 'number' ? s.missing : 0
  const doubtCount = typeof s?.doubt === 'number' ? s.doubt : 0
  const incompleteCount = typeof s?.incomplete === 'number' ? s.incomplete : 0
  const passCount = typeof s?.pass === 'number' ? s.pass : 0
  const naCount = typeof s?.not_applicable === 'number' ? s.not_applicable : 0
  const knownTotal =
    failCount + missingCount + doubtCount + incompleteCount + passCount + naCount

  if (failCount > 0) {
    const failBadge: AuditConclusionMeta = {
      key: 'fail',
      label: '存在不符',
      tone: 'fail',
      chipClass: 'is-fail',
      reason: `整批核验发现 ${failCount} 项不符合要求`,
    }
    return basisBadge ? [failBadge, basisBadge] : [failBadge]
  }

  if (missingCount > 0) {
    const missingBadge: AuditConclusionMeta = {
      key: 'missing',
      label: '存在缺项',
      tone: 'missing',
      chipClass: 'is-missing',
      reason: `整批核验发现 ${missingCount} 项材料缺失或要素不全`,
    }
    return basisBadge ? [missingBadge, basisBadge] : [missingBadge]
  }

  if (status === 'failed' || status === 'cancelled' || status === 'interrupted') {
    const haltedBadge: AuditConclusionMeta = {
      key: 'incomplete',
      label: '核验未完成',
      tone: 'incomplete',
      chipClass: 'is-incomplete',
      reason: '审核任务未完整结束，尚无完整整批结论',
    }
    return basisBadge ? [haltedBadge, basisBadge] : [haltedBadge]
  }

  if (incompleteCount > 0 || status === 'partial_success' || input.coverageState === 'incomplete'
    || input.ruleReviewState === 'incomplete') {
    const incBadge: AuditConclusionMeta = {
      key: 'incomplete',
      label: '核验未完成',
      tone: 'incomplete',
      chipClass: 'is-incomplete',
      reason:
        incompleteCount > 0
          ? `仍有 ${incompleteCount} 项审核点未完成核验`
          : '请查看全文核验范围和未完成原因',
    }
    return basisBadge ? [incBadge, basisBadge] : [incBadge]
  }

  if (basisBadge) {
    if (doubtCount > 0 && basisBadge.key !== 'partial_scan_basis') {
      return [
        basisBadge,
        {
          key: 'doubt',
          label: '待人工复核',
          tone: 'doubt',
          chipClass: 'is-doubt',
          reason: `存在 ${doubtCount} 项存疑或证据不足需人工复核`,
        },
      ]
    }
    return [basisBadge]
  }

  if (doubtCount > 0) {
    return [
      {
        key: 'doubt',
        label: '待人工复核',
        tone: 'doubt',
        chipClass: 'is-doubt',
        reason: `存在 ${doubtCount} 项存疑或证据不足需人工复核`,
      },
    ]
  }

  if (passCount > 0) {
    if (input.ruleReviewState === 'screening') {
      return [{
        key: 'pass', label: '初筛未见异常', tone: 'neutral', chipClass: 'is-neutral',
        reason: '区间分类仅供初筛，未逐点逐片核验，不可送审。',
      }]
    }
    const limited = input.coverageState === 'legacy' || summaryOnly(input.coverageState, input.ruleReviewState)
    return [
      {
        key: 'pass',
        label: limited ? '已核项未见异常' : input.methodAware ? '初核未见异常' : 'AI 初核无异常',
        tone: 'brand',
        chipClass: 'is-brand',
        reason: limited
          ? '历史报告未记录每条规则与全部原文的比对结果'
          : `全部适用审核点${input.methodAware ? '初核未见异常' : ' AI 初核无异常'}（共 ${passCount} 项），正式送签须经项目经理人工签批`,
      },
    ]
  }

  if (knownTotal > 0 && naCount > 0) {
    return [
      {
        key: 'doubt',
        label: '待人工复核',
        tone: 'neutral',
        chipClass: 'is-neutral',
        reason: '本批次审核点均判定为不适用，请人工复核适用规则范围',
      },
    ]
  }

  return [
    {
      key: 'pending_detail',
      label: '查看整批结论',
      tone: 'neutral',
      chipClass: 'is-neutral',
      reason: '进入报告查看本批次完整核验结论',
    },
  ]
}

export function getAuditConclusionMeta(
  input: AuditConclusionInput = {},
): AuditConclusionMeta {
  const badges = getAuditConclusionBadges(input)
  if (badges.length === 1) {
    return badges[0]
  }
  const [primary] = badges
  return {
    ...primary,
    reason: badges.map(b => b.reason).join('；'),
  }
}
