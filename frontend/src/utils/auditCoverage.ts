import type {
  AuditCoverage,
  AuditCoverageState,
  AuditDetailResponse,
  AuditFileCoverage,
  AuditProgressResponse,
  CrossMaterialBridgeEvidence,
  CrossMaterialCoverage,
  CrossMaterialState,
  CrossMaterialUnmatchedFile,
  PointReviewProgress,
  TableReview,
  TaskProgressInfo,
} from '@/api/types'
import {
  formatSynthesisStepSummary,
  resolveSynthesisSteps,
  type FormatSynthesisStepsOptions,
  type NormalizedSynthesisSteps,
  type SynthesisStepFields,
} from '@/utils/synthesisSteps'
import {
  auditTableState,
  hasPendingTables as checkPendingTables,
  isArithmeticScoreMode,
  pendingTableCount,
} from '@/utils/tableReview'
import { selectionIssue } from '@/utils/readability'

export function tableReviewIssues(review?: TableReview): string {
  if (!review) return ''
  const pendingTables = pendingTableCount(review)
  return [
    review.differences && '计分差异 ' + review.differences + ' 处',
    !isArithmeticScoreMode(review) && review.doubts && '佐证存疑 ' + review.doubts + ' 项',
    pendingTables && '待核 ' + pendingTables + ' 张表',
  ].filter(Boolean).join(' · ')
}

export function reviewModeLabel(
  report: Pick<AuditDetailResponse, 'fast_full_text' | 'strict_full_text' | 'reconcile_disagreements' | 'resume_full_text'>,
  fallback: string,
): string {
  if (report.fast_full_text) return '历史初筛'
  if (report.strict_full_text) return '材料自检'
  if (report.reconcile_disagreements) return '综合复核'
  return report.resume_full_text ? '全文核验' : fallback
}

export type ReviewUnitKind = 'unit' | 'group' | 'unknown'

export function reviewUnitKind(review?: Pick<PointReviewProgress, 'review_unit'> | null): ReviewUnitKind {
  const raw = review?.review_unit
  if (raw == null) return 'unit'
  if (typeof raw !== 'string') return 'unknown'
  const unit = raw.trim()
  if (!unit || unit === 'unit') return 'unit'
  if (unit === 'group') return 'group'
  return 'unknown'
}

// Historical self-checks also carry a flag. New reports expose their actual progress.
export function hasPointReview(
  review?: (PointReviewProgress & {
    strict_full_text?: boolean
    fast_full_text?: boolean
    state?: AuditCoverageState
    rule_review_state?: AuditCoverageState
  }) | null,
): boolean {
  if (review?.strict_full_text === true || !!review?.synthesis_state) return true
  const screening = review?.fast_full_text === true
    || review?.state === 'screening'
    || review?.rule_review_state === 'screening'
  return !screening && reviewUnitKind(review) === 'group'
}

export function pointReviewComplete(review?: PointReviewProgress): boolean {
  const kind = reviewUnitKind(review)
  if (kind === 'unknown') return false
  const totalPairs = review?.total_pairs ?? 0
  const totalPoints = review?.total_points ?? 0
  if (
    review?.synthesis_state !== 'complete'
    || totalPairs <= 0
    || review.checked_pairs !== totalPairs
    || totalPoints <= 0
    || review.synthesized_points !== totalPoints
  ) {
    return false
  }
  if (review.local_pairs != null && review.ai_pairs != null &&
    (!isValidNonNegativeInt(review.local_pairs) || !isValidNonNegativeInt(review.ai_pairs) ||
      review.local_pairs + review.ai_pairs !== review.checked_pairs)) return false
  if (kind === 'group') {
    const totalGroups = review.total_groups ?? 0
    return Number.isInteger(totalGroups) && totalGroups > 0 && totalPairs === totalGroups * totalPoints
  }
  return true
}

// Older snapshots may omit counts. An explicit missing passage takes
// precedence over a summary state, even with all group receipts present.
export function hasSourceGap(coverage?: AuditCoverage): boolean {
  if (!coverage || coverage.state === 'legacy') return false
  const gap = (total?: number, done?: number) => total != null && done != null && done < total
  if (gap(coverage.total_segments, coverage.reviewed_segments) ||
      coverage.files?.some(file => file.status === 'incomplete' || file.status === 'pending' ||
        !!file.pending_ranges?.length || gap(file.total_segments, file.reviewed_segments))) return true
  if (!gap(coverage.total_files, coverage.reviewed_files)) return false
  // A pending score table also removes this file from reviewed_files.
  // Only discount that difference when every original segment is accounted for.
  const tablesOnly = coverage.table_state === 'pending' && coverage.total_segments &&
    coverage.total_segments === coverage.reviewed_segments && coverage.files?.length === coverage.total_files &&
    coverage.files?.filter(file => file.status === 'manual' && file.table_state === 'pending' &&
      file.total_segments > 0 && file.reviewed_segments === file.total_segments).length ===
      (coverage.total_files ?? 0) - (coverage.reviewed_files ?? 0)
  return !tablesOnly
}

// New receipts include zero counters as well. A missing field keeps the legacy presentation.
export function hasMethodCounts(task?: Pick<TaskProgressInfo, 'local_units' | 'local_pairs' | 'ai_pairs'> | null): boolean {
  return task?.local_units != null || task?.local_pairs != null || task?.ai_pairs != null
}

export function auditStageLabel(task?: TaskProgressInfo | null): string {
  if (!hasMethodCounts(task)) return ''
  switch (task?.stage) {
    case 'reading': return '逐段核验原文'
    case 'verifying': return '逐条核对审核点'
    case 'synthesizing': return '跨材料综合判断'
    default: return ''
  }
}

export function pointReviewCounts(review: PointReviewProgress): string {
  const pairs = review.total_pairs ? `${review.checked_pairs ?? 0} / ${review.total_pairs}` : '待统计'
  const conclusions = review.total_points ? `${review.synthesized_points ?? 0} / ${review.total_points} 项` : '待统计'
  const kind = reviewUnitKind(review)
  const label = kind === 'group'
    ? '规则与证据组核验'
    : kind === 'unknown'
      ? '规则核验回执'
      : '逐点逐片回执'
  return `${label} ${pairs} · 跨材料综合 ${conclusions}`
}

function isValidNonNegativeInt(value: unknown): value is number {
  return typeof value === 'number' && Number.isInteger(value) && value >= 0
}

export function hasValidGroupCount(count?: unknown): count is number {
  return typeof count === 'number' && Number.isInteger(count) && count > 0
}

const VALID_CROSS_MATERIAL_STATES = new Set<CrossMaterialState>([
  'pending',
  'running',
  'complete',
  'incomplete',
  'not_applicable',
])

export function resolveCrossMaterialState(
  source?: {
    cross_material?: CrossMaterialCoverage | null
    cross_material_state?: CrossMaterialState | string | null
  } | null,
): CrossMaterialState | undefined {
  const raw = source?.cross_material?.state ?? source?.cross_material_state
  if (typeof raw !== 'string') return undefined
  const trimmed = raw.trim() as CrossMaterialState
  return VALID_CROSS_MATERIAL_STATES.has(trimmed) ? trimmed : undefined
}

export function isCrossMaterialBlocking(
  source?: {
    cross_material?: CrossMaterialCoverage | null
    cross_material_state?: CrossMaterialState | string | null
  } | null,
): boolean {
  const state = resolveCrossMaterialState(source)
  return Boolean(state && state !== 'complete' && state !== 'not_applicable')
}

export function formatCrossMaterialStateLabel(state?: CrossMaterialState | string | null): string {
  switch (state) {
    case 'pending': return '待跨材料核验'
    case 'running': return '跨材料核验中'
    case 'complete': return '跨材料关系核验完成'
    case 'incomplete': return '跨材料关系核验未完成'
    case 'not_applicable': return '无需跨材料比对'
    default: return ''
  }
}

export interface SourceCoverageTextInput {
  fast_full_text?: boolean
  reconcile_disagreements?: boolean
  reviewed_segments?: number
  total_segments?: number
  reviewed_files?: number
  total_files?: number
  file_batches_done?: number
  file_batches_total?: number
}

/**
 * Formats source reading coverage without conflating text reading with rule pass.
 * Omits file-batch counts on legacy payloads that do not provide them.
 */
export function formatSourceCoverageText(
  source?: SourceCoverageTextInput | null,
  options?: { fastReview?: boolean; includeBatches?: boolean },
): string {
  if (!source) return ''
  const fast = options?.fastReview ?? Boolean(source.fast_full_text)
  const parts: string[] = []
  if (source.total_segments != null) {
    const segPrefix = fast
      ? '初筛覆盖'
      : source.reconcile_disagreements
        ? '原报告逐段核验'
        : '逐段事实核验'
    parts.push(`${segPrefix} ${source.reviewed_segments ?? 0} / ${source.total_segments} 段`)
  }
  if (source.total_files != null) {
    const filePrefix = fast ? '覆盖' : '已读原文'
    parts.push(`${filePrefix} ${source.reviewed_files ?? 0} / ${source.total_files} 份文件`)
  }
  if (
    options?.includeBatches !== false &&
    isValidNonNegativeInt(source.file_batches_total) &&
    source.file_batches_total > 0 &&
    isValidNonNegativeInt(source.file_batches_done)
  ) {
    parts.push(`文件批次 ${source.file_batches_done} / ${source.file_batches_total}`)
  }
  return parts.join(' · ')
}

export function isCrossFindingsFinal(
  detail?: Pick<
    AuditDetailResponse,
    | 'status'
    | 'fast_full_text'
    | 'coverage'
    | 'table_review'
    | 'table_state'
    | 'pending_tables'
    | 'remaining_points'
    | 'summary'
    | 'results'
  > | null,
  progress?: Pick<
    AuditProgressResponse,
    | 'status'
    | 'fast_full_text'
    | 'coverage_state'
    | 'rule_review_state'
    | 'table_state'
    | 'pending_tables'
    | 'remaining_points'
    | 'checkbox_state'
    | 'checkbox_review'
    | 'cross_material_state'
    | 'cross_material'
  > | null,
  options?: { isLive?: boolean; hasPendingTables?: boolean },
): boolean {
  if (!detail) return false
  const effectiveStatus = progress?.status ?? detail.status
  const isLive = options?.isLive ?? (effectiveStatus === 'queued' || effectiveStatus === 'running')
  if (isLive) return false
  if (effectiveStatus !== 'completed') return false
  if (detail.fast_full_text || progress?.fast_full_text) return false

  const coverage = detail.coverage
  if (!coverage || coverage.state !== 'complete') return false
  if (progress?.coverage_state && progress.coverage_state !== 'complete') return false

  const ruleReview = coverage.rule_review
  if (!ruleReview || ruleReview.state !== 'complete') return false
  if (progress?.rule_review_state && progress.rule_review_state !== 'complete') return false
  if (!pointReviewComplete(ruleReview)) return false

  if (hasSourceGap(coverage)) return false

  const pendingTables = options?.hasPendingTables
    ?? (checkPendingTables(detail.table_review, auditTableState(detail))
      || progress?.table_state === 'pending'
      || progress?.table_state === 'running'
      || (progress?.pending_tables ?? 0) > 0)
  if (pendingTables) return false

  if (selectionIssue(coverage) || selectionIssue(progress)) return false
  if (detail.summary?.synthesis_incomplete) return false
  if ((detail.summary?.incomplete ?? 0) > 0) return false
  if ((detail.remaining_points ?? 0) > 0 || (progress?.remaining_points ?? 0) > 0) return false
  if (detail.results?.some((item) => item.synthesis_incomplete || item.verdict === 'incomplete')) return false

  const crossState = resolveCrossMaterialState(progress) ?? resolveCrossMaterialState(coverage)
  if (crossState && crossState !== 'complete' && crossState !== 'not_applicable') return false

  return true
}

export type CoverageTrackStatus = 'complete' | 'running' | 'incomplete' | 'pending' | 'not_applicable'

export interface CoverageTrackView {
  track1: {
    status: CoverageTrackStatus
    segmentsText: string
    filesText: string
    batchesText: string
    note: string
  }
  track2: {
    status: CoverageTrackStatus
    pairsLabel: string
    pairsText: string
    methodSplitText: string
    pointsText: string
  }
  track3: {
    status: CoverageTrackStatus
    synthesizedText: string
    stepsText: string
    crossState: CrossMaterialState | undefined
    crossStateLabel: string
    crossPairsText: string
    unmatchedFiles: CrossMaterialUnmatchedFile[]
    bridgeEvidence: CrossMaterialBridgeEvidence[]
  }
}

export function buildCoverageTracks(
  coverage?: AuditCoverage | null,
  options?: {
    synthesisSteps?: SynthesisStepFields | null
    fastReview?: boolean
    unfinished?: boolean
  },
): CoverageTrackView | null {
  if (!coverage || coverage.state === 'legacy') return null
  const rules = coverage.rule_review
  const kind = reviewUnitKind(rules)
  const sourceGap = hasSourceGap(coverage)

  const segmentsText =
    coverage.total_segments != null
      ? `${coverage.reviewed_segments ?? 0} / ${coverage.total_segments} 段`
      : '待统计'
  const filesText =
    coverage.total_files != null
      ? `已读原文 ${coverage.reviewed_files ?? 0} / ${coverage.total_files} 份`
      : ''
  const batchesText =
    isValidNonNegativeInt(coverage.file_batches_total) &&
    coverage.file_batches_total > 0 &&
    isValidNonNegativeInt(coverage.file_batches_done)
      ? `文件批次 ${coverage.file_batches_done} / ${coverage.file_batches_total}`
      : ''

  const track1Status: CoverageTrackStatus =
    coverage.state === 'running'
      ? 'running'
      : !sourceGap && coverage.state === 'complete'
        ? 'complete'
        : coverage.state === 'incomplete' || sourceGap
          ? 'incomplete'
          : 'pending'

  const pairsLabel =
    kind === 'group'
      ? '证据组回执'
      : kind === 'unknown'
        ? '规则核验回执'
        : '规则切片回执'
  const pairsText =
    rules?.total_pairs != null && rules.total_pairs > 0
      ? `${rules.checked_pairs ?? 0} / ${rules.total_pairs}`
      : '待统计'
  const methodSplitText = pointReviewMethodSplit(rules)
  const pointsText =
    rules?.total_points != null && rules.total_points > 0 && rules.completed_points != null
      ? `规则完成 ${rules.completed_points} / ${rules.total_points} 项`
      : ''
  const pairsComplete =
    kind !== 'unknown' &&
    (rules?.total_pairs ?? 0) > 0 &&
    rules?.checked_pairs === rules?.total_pairs &&
    (kind !== 'group' || (hasValidGroupCount(rules?.total_groups) && rules?.total_points != null && rules.total_pairs === rules.total_groups * rules.total_points))
  const track2Status: CoverageTrackStatus =
    rules?.state === 'running'
      ? 'running'
      : rules?.state === 'complete' && pairsComplete
        ? 'complete'
        : rules?.state === 'incomplete' || (rules != null && !pairsComplete)
          ? 'incomplete'
          : 'pending'

  const synthesizedText =
    rules?.total_points != null && rules.total_points > 0
      ? `综合结论 ${rules.synthesized_points ?? 0} / ${rules.total_points} 项`
      : '综合结论待统计'
  const steps = pointReviewSynthesisSteps(options?.synthesisSteps, rules)
  const stepsText = hasVisibleSynthesisSteps(steps)
    ? formatSynthesisStepSummary(steps, {
        totalPoints: rules?.total_points,
        isRunning: coverage.state === 'running' || rules?.state === 'running' || rules?.synthesis_state === 'running',
        compact: true,
      })
    : ''

  const cross = coverage.cross_material
  const crossState = resolveCrossMaterialState(coverage)
  const crossStateLabel = formatCrossMaterialStateLabel(crossState)
  const crossPairsText =
    cross &&
    isValidNonNegativeInt(cross.total_pairs) &&
    cross.total_pairs > 0 &&
    isValidNonNegativeInt(cross.compared_pairs)
      ? `跨材料配对 ${cross.compared_pairs} / ${cross.total_pairs}`
      : ''
  const unmatchedFiles = Array.isArray(cross?.unmatched_files)
    ? cross.unmatched_files.filter(
        (item): item is CrossMaterialUnmatchedFile =>
          Boolean(item && typeof item.file_id === 'string' && typeof item.reason === 'string'),
      )
    : []
  const bridgeEvidence = Array.isArray(cross?.bridge_evidence)
    ? cross.bridge_evidence.filter(
        (item): item is CrossMaterialBridgeEvidence =>
          Boolean(
            item &&
              typeof item.label === 'string' &&
              typeof item.from_file_id === 'string' &&
              typeof item.to_file_id === 'string',
          ),
      )
    : []

  const synthesisComplete =
    rules?.synthesis_state === 'complete' &&
    (rules.total_points ?? 0) > 0 &&
    rules.synthesized_points === rules.total_points
  let track3Status: CoverageTrackStatus = 'pending'
  if (crossState === 'not_applicable' && synthesisComplete) {
    track3Status = 'complete'
  } else if (
    rules?.synthesis_state === 'running' ||
    crossState === 'running' ||
    coverage.state === 'running'
  ) {
    track3Status = 'running'
  } else if (
    synthesisComplete &&
    (!crossState || crossState === 'complete' || crossState === 'not_applicable') &&
    !options?.unfinished
  ) {
    track3Status = 'complete'
  } else if (
    rules?.synthesis_state === 'incomplete' ||
    crossState === 'incomplete' ||
    (rules != null && !synthesisComplete) ||
    crossState === 'pending'
  ) {
    track3Status = 'incomplete'
  }

  return {
    track1: {
      status: track1Status,
      segmentsText,
      filesText,
      batchesText,
      note: '仅表示正文读取，不代表审核通过',
    },
    track2: {
      status: track2Status,
      pairsLabel,
      pairsText,
      methodSplitText,
      pointsText,
    },
    track3: {
      status: track3Status,
      synthesizedText,
      stepsText,
      crossState,
      crossStateLabel,
      crossPairsText,
      unmatchedFiles,
      bridgeEvidence,
    },
  }
}

export function formatLocalReadingNote(localUnits?: number | null): string {
  if (typeof localUnits === 'number' && Number.isInteger(localUnits) && localUnits > 0) {
    return `含本地结构化取证 ${localUnits} 个原片（非模型审核）`
  }
  return ''
}

export function hasVisibleSynthesisSteps(steps?: NormalizedSynthesisSteps | null): boolean {
  if (!steps?.hasAny) return false
  return (steps.done ?? 0) > 0 || (steps.total ?? 0) > 0 || (steps.plannedPoints ?? 0) > 0
}

export function pointReviewSynthesisSteps(
  primary?: SynthesisStepFields | PointReviewProgress | null,
  fallback?: SynthesisStepFields | PointReviewProgress | null,
): NormalizedSynthesisSteps {
  return resolveSynthesisSteps(primary, fallback)
}

export function pointReviewSynthesisStepSummary(
  steps: NormalizedSynthesisSteps,
  options?: FormatSynthesisStepsOptions,
): string {
  if (!hasVisibleSynthesisSteps(steps)) return ''
  return formatSynthesisStepSummary(steps, options)
}

export function isSynthesisStepsLocallyFullButIncomplete(
  steps: NormalizedSynthesisSteps,
  review?: (PointReviewProgress & {
    status?: string
    state?: AuditCoverageState
    rule_review_state?: AuditCoverageState
  }) | null,
  options?: { unfinished?: boolean },
): boolean {
  if (!hasVisibleSynthesisSteps(steps)) return false
  if (steps.done === null || steps.total === null || steps.total <= 0 || steps.done < steps.total) {
    return false
  }
  if (!review) return Boolean(options?.unfinished)
  // A pending table or checkbox can keep the task open after every rule
  // has a conclusion. Prefer the rule counters over the task status.
  const total = review.total_points
  if (isValidNonNegativeInt(total) && total > 0 && isValidNonNegativeInt(review.synthesized_points)) {
    return review.synthesized_points < total
  }
  if (review.synthesis_state) return review.synthesis_state !== 'complete'
  if (total && steps.plannedPoints != null && steps.plannedPoints < total && review.state !== 'complete') {
    return true
  }
  return Boolean(options?.unfinished ||
    (review.status && review.status !== 'completed') ||
    (review.state && review.state !== 'complete') ||
    (review.rule_review_state && review.rule_review_state !== 'complete'))
}

export function pointReviewMethodSplit(
  review?: Pick<PointReviewProgress, 'local_pairs' | 'ai_pairs'> | null,
): string {
  if (!review) return ''
  const hasLocal = isValidNonNegativeInt(review.local_pairs)
  const hasAi = isValidNonNegativeInt(review.ai_pairs)
  if (!hasLocal && !hasAi) return ''
  const total = (hasLocal ? review.local_pairs! : 0) + (hasAi ? review.ai_pairs! : 0)
  if (total <= 0 && !(hasLocal && hasAi)) return ''
  const parts: string[] = []
  if (hasLocal) parts.push(`本地分析 ${review.local_pairs}`)
  if (hasAi) parts.push(`模型核验 ${review.ai_pairs}`)
  return parts.join(' · ')
}

export function pointReviewScopeNote(review?: PointReviewProgress & { total_units?: number }): string {
  if (!review?.total_points || review.total_points <= 0) return ''
  const kind = reviewUnitKind(review)
  if (kind === 'group') {
    const totalGroups = review.total_groups ?? 0
    if (Number.isInteger(totalGroups) && totalGroups > 0) {
      return (review.total_units ?? 0) > 0
        ? `共 ${review.total_points} 个审核点，每点 ${totalGroups} 个证据组（覆盖 ${review.total_units} 个原文切片）`
        : `共 ${review.total_points} 个审核点，每点 ${totalGroups} 个证据组`
    }
    return `共 ${review.total_points} 个审核点，证据组数待统计`
  }
  if (kind === 'unknown') {
    return `共 ${review.total_points} 个审核点，核验粒度未识别，请以原文核对为准`
  }
  return (review.total_units ?? 0) > 0
    ? `共 ${review.total_points} 个审核点，每点 ${review.total_units} 个切片`
    : ''
}

export function resumeReviewNotice(model?: string, resume = false, reviewUnit?: string): string {
  let scope: string
  if (resume) {
    scope = '将复用通过校验的记录，继续未完成的核验或综合。'
  } else {
    const kind = reviewUnitKind({ review_unit: reviewUnit })
    scope = kind === 'group'
      ? '每条规则按连续证据组核对全部可读原文，再结合各批原文证据作跨材料综合。'
      : kind === 'unknown'
        ? '每条规则核对全部可读原文，再结合各批原文证据作跨材料综合。'
        : '每条规则逐片核对全部可读原文，再结合各批原文证据作跨材料综合。'
  }
  return `${scope}系统会向模型${model ? '「' + model + '」' : ''}分批发送所需的材料和合同原文、规则与证据，可能产生多次模型费用。仅生成自检报告，不送审。`
}

export function segmentReviewUnitKind(
  parts?: ReadonlyArray<{ point_checks?: ReadonlyArray<{ review_unit?: string }> }> | null,
): ReviewUnitKind {
  let hasGroup = false
  for (const part of parts ?? []) {
    for (const check of part.point_checks ?? []) {
      const kind = reviewUnitKind(check)
      if (kind === 'unknown') return 'unknown'
      if (kind === 'group') hasGroup = true
    }
  }
  return hasGroup ? 'group' : 'unit'
}

export function summaryOnly(text?: AuditCoverageState, rules?: AuditCoverageState): boolean {
  return !!text && text !== 'legacy' && (!rules || rules === 'legacy')
}

export function reviewLabel(text?: AuditCoverageState, rules?: AuditCoverageState): string {
  if (rules === 'screening') return '仅初筛 · 未逐片核验'
  if (!text || text === 'legacy') return '全文覆盖未知'
  if (summaryOnly(text, rules)) return '旧版摘要核验'
  if (text === 'running') return '逐段核验中'
  if (text === 'incomplete') return '逐段核验未完成'
  if (rules === 'running') return '逐条比对中'
  if (rules !== 'complete') return '逐条比对未完成'
  return '逐条原文比对完成'
}

export function fullTextAction(text?: AuditCoverageState, rules?: AuditCoverageState): string {
  if (!text || text === 'legacy') return '发起全文核验'
  return summaryOnly(text, rules) ? '发起逐条原文比对' : '补审全文'
}

export function fileCoverageNote(file: AuditFileCoverage): string {
  const notes: string[] = []
  if (file.pending_ranges?.length) notes.push('未审段号 ' + file.pending_ranges.join('、'))
  if (file.message) notes.push(file.message)
  if (file.status === 'manual' && !file.message) notes.push('请核对原件，必要时重新解析')
  return notes.join('。')
}

export function canRetryPoints(
  state?: AuditCoverageState, rules?: AuditCoverageState, total?: number, reviewed?: number,
): boolean {
  if (!rules || rules === 'legacy' || rules === 'screening') return false
  if (state === 'complete') return true
  return state === 'incomplete' && total !== undefined && total > 0 && reviewed === total
}
