import type { AuditDetailResponse, ScoreLine, SelectionInfo, TableReview } from '@/api/types'

export interface ScoreLineSupportState {
  label: string
  alert: boolean
  pending: boolean
}

export interface TableReviewProgress {
  text: string
  denominatorKnown: boolean
  pendingTables: number
}

export function isArithmeticScoreMode(
  review?: Pick<TableReview, 'scope' | 'score_mode'> | null,
): boolean {
  return review?.scope === 'document' || review?.score_mode === 'arithmetic'
}

export function isScoreLinePending(line?: Pick<ScoreLine, 'pending'> | null): boolean {
  return line?.pending === true
}

export function hasPendingTableItems(review?: TableReview | null): boolean {
  if (!review || !Array.isArray(review.tables)) return false
  return review.tables.some((t) => Boolean(t.items?.some((i) => isScoreLinePending(i))))
}

// A current attempt can report a gap before a detailed table record is available.
export function auditTableState(
  report?: Pick<AuditDetailResponse, 'coverage' | 'table_state' | 'pending_tables'> | null,
): SelectionInfo['table_state'] {
  if ((report?.pending_tables ?? 0) > 0 || report?.table_state === 'pending') return 'pending'
  if (report?.table_state === 'running') return 'running'
  return report?.coverage?.table_state ?? report?.table_state
}

export function pendingTableCount(review?: TableReview | null): number {
  if (!review) return 0
  const reported =
    typeof review.pending_tables === 'number' &&
    Number.isInteger(review.pending_tables) &&
    review.pending_tables >= 0
      ? review.pending_tables
      : 0
  const detected = Array.isArray(review.tables)
    ? review.tables.filter((t) => t.state !== 'complete').length
    : 0
  return Math.max(reported, detected)
}

export function hasPendingTables(
  review?: TableReview | null,
  tableState?: SelectionInfo['table_state'],
): boolean {
  return (
    tableState === 'pending' ||
    tableState === 'running' ||
    review?.state === 'pending' ||
    review?.state === 'running' ||
    pendingTableCount(review) > 0 ||
    review?.total_items_known === false ||
    (typeof review?.reviewed_items === 'number' && typeof review.total_items === 'number' && review.reviewed_items < review.total_items) ||
    hasPendingTableItems(review)
  )
}

export function isScoreLineIssue(line: ScoreLine, arithmeticOnly: boolean): boolean {
  return Boolean(
    isScoreLinePending(line) ||
      line.differences?.length ||
      (line.levels?.length && !line.level) ||
      (!arithmeticOnly && line.judgment !== 'support'),
  )
}

export function scoreLineSupportState(line: ScoreLine): ScoreLineSupportState {
  if (isScoreLinePending(line)) {
    return { label: '待核', alert: true, pending: true }
  }
  switch (line.judgment) {
    case 'support':
      return { label: '有佐证', alert: false, pending: false }
    case 'conflict':
      return { label: '佐证矛盾', alert: true, pending: false }
    case 'uncertain':
      return { label: '依据存疑', alert: true, pending: false }
    default:
      return { label: '尚未核完', alert: true, pending: false }
  }
}

export function formatTableReviewProgress(review: TableReview): TableReviewProgress {
  const pendingTables = pendingTableCount(review)
  const denominatorKnown =
    (review.total_items_known ?? (pendingTables === 0)) &&
    typeof review.total_items === 'number' &&
    Number.isFinite(review.total_items) &&
    review.total_items > 0

  if (review.scope === 'document') {
    if (denominatorKnown) {
      return {
        text: `表内复算 ${review.total_items} 项`,
        denominatorKnown,
        pendingTables,
      }
    }
    const counted = review.reviewed_items ?? review.total_items ?? 0
    return {
      text: counted > 0 ? `已复算 ${counted} 项（总数待定）` : '',
      denominatorKnown,
      pendingTables,
    }
  }

  if (review.score_mode === 'arithmetic') {
    // An explicitly pending row cannot be counted by a stale progress total.
    const pendingRows = review.tables.reduce((n, table) =>
      n + (table.items?.filter(isScoreLinePending).length ?? 0), 0)
    const reviewed = review.reviewed_items ?? 0
    const counted = review.total_items != null && pendingRows > 0
      ? Math.min(reviewed, Math.max(0, review.total_items - pendingRows)) : reviewed
    if (denominatorKnown) {
      return {
        text: counted !== review.total_items
          ? `已核算 ${counted} / ${review.total_items} 项`
          : `表内核算 ${review.total_items} 项`,
        denominatorKnown,
        pendingTables,
      }
    }
    return {
      text: counted > 0 ? `已核算 ${counted} 项` : '',
      denominatorKnown,
      pendingTables,
    }
  }

  if (denominatorKnown) {
    return {
      text: `已核对佐证 ${review.reviewed_items ?? 0} / ${review.total_items} 项`,
      denominatorKnown,
      pendingTables,
    }
  }

  if (review.total_items_known === false) {
    const suffix = pendingTables === 0 ? '（总数待定）' : ''
    return {
      text: `已核对佐证 ${review.reviewed_items ?? 0} 项${suffix}`,
      denominatorKnown,
      pendingTables,
    }
  }

  if (typeof review.reviewed_items === 'number' && review.reviewed_items > 0) {
    return {
      text: `已核对佐证 ${review.reviewed_items} 项`,
      denominatorKnown,
      pendingTables,
    }
  }

  return {
    text: '',
    denominatorKnown,
    pendingTables,
  }
}

export function pendingTableBlockReason(
  review?: TableReview | null,
  tableState?: SelectionInfo['table_state'],
): string {
  if (!hasPendingTables(review, tableState)) return ''
  const pendingTables = pendingTableCount(review)
  if (pendingTables > 0) {
    return `存在 ${pendingTables} 张待核表格，请核清表格或续跑补齐后再送交项目经理审批；人工复核提示请查看下方「表格与评分核验」。`
  }
  if (review?.total_items_known === false) {
    return '表格评分指标总数待定，尚未确认完整核验，暂不可送交项目经理审批；请查看下方「表格与评分核验」。'
  }
  if (hasPendingTableItems(review)) {
    return '表格中存在待核评分项，请核清或续跑补齐后再送交项目经理审批；人工复核提示请查看下方「表格与评分核验」。'
  }
  return '表格核验尚未完成，暂不可送交项目经理审批；请查看下方「表格与评分核验」。'
}
