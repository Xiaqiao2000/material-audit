import type { Component } from 'vue'
import {
  CircleCheckFilled,
  CircleCloseFilled,
  Clock,
  Document,
  InfoFilled,
  Loading,
  QuestionFilled,
  RemoveFilled,
  WarnTriangleFilled,
  WarningFilled,
} from '@element-plus/icons-vue'
import type {
  ApprovalSummary,
  AuditCoverageState,
  OperationRecordDetail,
  OperationRecordItem,
} from '@/api/types'
import {
  hasMethodCounts,
  hasPointReview,
  hasValidGroupCount,
  pointReviewComplete,
  pointReviewCounts,
  reviewLabel,
  reviewUnitKind,
} from '@/utils/auditCoverage'
import { selectionIssue } from '@/utils/readability'
import type { ApprovalBadgeMeta } from '@/utils/approval'
import {
  getAuditConclusionBadges,
  type AuditConclusionMeta,
  type SwissBadgeTone,
} from '@/utils/batchTitle'
import {
  resolveAuditSoftDeleteState,
  type AuditSoftDeleteState,
} from '@/utils/reportDelete'

export function swissToneIcon(tone: SwissBadgeTone, key?: string): Component {
  if (key === 'running') return Loading
  if (key === 'queued' || key === 'incomplete') return Clock
  if (key === 'cancelled') return RemoveFilled
  if (key === 'interrupted') return WarnTriangleFilled
  if (key === 'completed' || key === 'pass') return CircleCheckFilled
  if (key === 'pending_detail') return Document
  switch (tone) {
    case 'pass':
      return CircleCheckFilled
    case 'fail':
      return CircleCloseFilled
    case 'missing':
      return WarningFilled
    case 'doubt':
      return QuestionFilled
    case 'brand':
      return Loading
    case 'incomplete':
      return Clock
    case 'neutral':
    default:
      return InfoFilled
  }
}

export function approvalBadgeIcon(meta: ApprovalBadgeMeta): Component {
  switch (meta.key) {
    case 'approved':
      return CircleCheckFilled
    case 'approved_with_exception':
      return WarningFilled
    case 'returned':
      return CircleCloseFilled
    case 'pending_approval':
      return Clock
    case 'pending_assignment':
      return WarnTriangleFilled
    case 'task_running':
      return Loading
    default:
      return InfoFilled
  }
}

export function isRowPointReviewIncomplete(
  row?: OperationRecordItem | OperationRecordDetail | null,
): boolean {
  if (!row || row.fast_full_text || row.rule_review_state === 'screening') return false
  if (reviewUnitKind(row) === 'unknown') return true
  return (hasPointReview(row) || reviewUnitKind(row) === 'group') && !pointReviewComplete(row)
}

export function effectiveRowRuleReviewState(
  row?: OperationRecordItem | OperationRecordDetail | null,
): AuditCoverageState | undefined {
  if (!row) return undefined
  if (row.rule_review_state === 'complete' && isRowPointReviewIncomplete(row)) return 'incomplete'
  return row.rule_review_state
}

export function formatPointReviewUnitSuffix(
  row: Pick<OperationRecordItem, 'review_unit' | 'total_groups' | 'total_pairs'>,
): string {
  const kind = reviewUnitKind(row)
  if (kind === 'group' && hasValidGroupCount(row.total_groups)) {
    return `每点 ${row.total_groups} 个证据组`
  }
  if (kind === 'group' && ((row.total_pairs ?? 0) > 0 || row.total_groups != null)) {
    return '证据组数待统计'
  }
  if (kind === 'unknown') {
    return '核验粒度未识别'
  }
  return ''
}

export function cleanSourceArchiveNames(
  row: Pick<OperationRecordItem, 'source_archive_names'>,
): string[] {
  return Array.isArray(row.source_archive_names)
    ? row.source_archive_names.map((s) => (typeof s === 'string' ? s.trim() : '')).filter(Boolean)
    : []
}

export function buildAuditRowConclusionBadges(row: OperationRecordItem): AuditConclusionMeta[] {
  return getAuditConclusionBadges({
    methodAware: hasMethodCounts(row),
    summary: row.summary,
    taskStatus: row.status,
    coverageState: row.coverage_state ?? 'legacy',
    ruleReviewState: effectiveRowRuleReviewState(row),
    tableState: row.table_state,
    hasUnreadableContract: row.has_unreadable_contract,
    hasPartialContract: row.has_partial_contract,
    contractCount: row.contract_count,
    unreadableContractCount: row.unreadable_contract_count,
  })
}

export function buildRowCountsSummary(
  row: OperationRecordItem,
  options: { includeCoverageBanner?: boolean; includeSourceArchives?: boolean } = {},
): string {
  const parts: string[] = []
  const effectiveRuleState = effectiveRowRuleReviewState(row)

  if (options.includeCoverageBanner) {
    if (row.table_state === 'pending') parts.push('表格待核')
    const issue = selectionIssue(row)
    if (issue) parts.push(issue)
    if (row.coverage_state === 'complete' || row.coverage_state === 'incomplete') {
      if (
        row.table_state !== 'pending' &&
        !row.fast_full_text &&
        !hasPointReview(row) &&
        (row.status !== 'completed' || effectiveRuleState === 'complete')
      ) {
        parts.push(reviewLabel(row.coverage_state, effectiveRuleState))
      }
      if (row.total_segments && row.reviewed_segments != null) {
        parts.push(
          `${row.fast_full_text ? '初筛覆盖' : '事实核验'} ${row.reviewed_segments} / ${row.total_segments} 段`,
        )
      }
    }
  }

  if (hasPointReview(row)) {
    if (!options.includeCoverageBanner && row.total_segments) {
      parts.push(`事实核验 ${row.reviewed_segments ?? 0} / ${row.total_segments} 段`)
    }
    parts.push(pointReviewCounts(row))
    const unitSuffix = formatPointReviewUnitSuffix(row)
    if (unitSuffix) parts.push(unitSuffix)
  } else if (reviewUnitKind(row) === 'unknown') {
    parts.push('核验粒度未识别')
  }

  if (typeof row.material_count === 'number' && row.material_count >= 0) {
    parts.push(`验收 ${row.material_count} 份`)
  }
  if (typeof row.contract_count === 'number' && row.contract_count >= 0) {
    parts.push(row.contract_count > 0 ? `合同 ${row.contract_count} 份` : '无合同依据')
  }

  const archives = cleanSourceArchiveNames(row)
  if (options.includeSourceArchives && archives.length > 0) {
    parts.push(
      archives.length === 1
        ? `来源包 ${archives[0]}`
        : `来源包 ${archives[0]} 等 ${archives.length} 个`,
    )
  } else if (
    typeof row.archive_count === 'number' &&
    row.archive_count > 0 &&
    archives.length === 0
  ) {
    parts.push(`原包 ${row.archive_count} 个`)
  }
  return parts.join(' · ')
}

export function formatPointSummaryBrief(summary: OperationRecordItem['summary']): string {
  if (!summary || typeof summary !== 'object') return ''
  const pass = typeof summary.pass === 'number' ? summary.pass : 0
  const fail = typeof summary.fail === 'number' ? summary.fail : 0
  const missing = typeof summary.missing === 'number' ? summary.missing : 0
  const doubt = typeof summary.doubt === 'number' ? summary.doubt : 0
  const incomplete = typeof summary.incomplete === 'number' ? summary.incomplete : 0
  const na = typeof summary.not_applicable === 'number' ? summary.not_applicable : 0
  const totalPoints =
    typeof summary.total === 'number'
      ? summary.total
      : pass + fail + missing + doubt + incomplete + na
  if (totalPoints <= 0) return ''

  const detailParts: string[] = []
  if (fail > 0) detailParts.push(`不符 ${fail}`)
  if (missing > 0) detailParts.push(`缺项 ${missing}`)
  if (doubt > 0) detailParts.push(`待核对 ${doubt}`)
  if (incomplete > 0) detailParts.push(`未完成 ${incomplete}`)
  if (pass > 0) detailParts.push(`通过 ${pass}`)
  if (detailParts.length === 0 && na > 0) detailParts.push(`不适用 ${na}`)

  return detailParts.length > 0
    ? `共 ${totalPoints} 项 · ${detailParts.join(' / ')}`
    : `共 ${totalPoints} 项`
}

export function resolveRecordAuditDeleteState(
  record: Pick<
    OperationRecordItem,
    'id' | 'status' | 'can_delete' | 'delete_block_reason' | 'retention_reason' | 'has_approval'
  >,
  approval?: ApprovalSummary | null,
): AuditSoftDeleteState {
  return resolveAuditSoftDeleteState({
    operationId: record.id,
    status: record.status,
    canDelete: record.can_delete,
    deleteBlockReason: record.delete_block_reason,
    retentionReason: record.retention_reason,
    hasApproval: record.has_approval,
    approval: approval ?? null,
  })
}
