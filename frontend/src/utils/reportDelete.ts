import type { ApprovalSummary } from '@/api/types'
import { isApprovalOpen } from '@/utils/approval'

export const AUDIT_RECORD_TYPES: ReadonlySet<string> = new Set(['audit', 'reaudit', 'retry'])

export const APPROVAL_HISTORY_SOFT_DELETE_NOTICE =
  '移入回收站后可在记录管理恢复；审批链与已签快照永久保留，且不可彻底清理'

export const APPROVAL_PURGE_LOCK_TOOLTIP =
  '该记录存在审批历史，审批链与已签快照永久保留，受审计锁定保护不可彻底清理'

export function isAuditRecordType(type?: string | null): boolean {
  return Boolean(type && AUDIT_RECORD_TYPES.has(type))
}

export function isActiveTaskStatus(status?: string | null): boolean {
  return status === 'queued' || status === 'running'
}

export interface AuditDeleteStateInput {
  operationId?: string | null
  status?: string | null
  canDelete?: boolean | null
  deleteBlockReason?: string | null
  retentionReason?: string | null
  hasApproval?: boolean | null
  approval?: Partial<Pick<ApprovalSummary, 'id' | 'status'>> | null
}

export interface AuditSoftDeleteState {
  canDelete: boolean
  blockReason: string
  hasApprovalHistory: boolean
  operationId: string
}

/**
 * Resolves executable soft-delete permission and non-deletable hint for audit/reaudit/retry
 * records. Defaults to non-deletable unless server explicitly grants `can_delete === true`
 * and the record is neither queued/running nor in an open approval stage.
 */
export function resolveAuditSoftDeleteState(input: AuditDeleteStateInput): AuditSoftDeleteState {
  const operationId = (input.operationId ?? '').trim()
  const trimmedReason = (input.deleteBlockReason ?? '').trim()
  const retentionReason = (input.retentionReason ?? '').trim()
  const hasApprovalHistory = Boolean(
    input.hasApproval || input.approval?.id || input.approval?.status,
  )

  if (isActiveTaskStatus(input.status)) {
    return {
      canDelete: false,
      blockReason: trimmedReason || (input.canDelete === true ? '任务排队或运行中，不可删除' : ''),
      hasApprovalHistory,
      operationId,
    }
  }

  if (isApprovalOpen(input.approval?.status)) {
    return {
      canDelete: false,
      blockReason:
        trimmedReason || (input.canDelete === true ? '待分派或待审批中的报告不可删除' : ''),
      hasApprovalHistory,
      operationId,
    }
  }

  if (retentionReason) {
    return {
      canDelete: false,
      blockReason: trimmedReason || retentionReason,
      hasApprovalHistory,
      operationId,
    }
  }

  if (input.canDelete === true && operationId) {
    return {
      canDelete: true,
      blockReason: '',
      hasApprovalHistory,
      operationId,
    }
  }

  return {
    canDelete: false,
    blockReason: trimmedReason,
    hasApprovalHistory,
    operationId,
  }
}

export function buildAuditSoftDeleteConfirmMessage(
  displayTitle: string | null | undefined,
  hasApprovalHistory: boolean,
): { title: string; message: string } {
  const safeTitle = (displayTitle ?? '').trim() || '该审核报告'
  if (hasApprovalHistory) {
    return {
      title: '移入回收站',
      message: `确定将「${safeTitle}」移入回收站？${APPROVAL_HISTORY_SOFT_DELETE_NOTICE}。`,
    }
  }
  return {
    title: '移入回收站',
    message: `确定将「${safeTitle}」移入回收站？移入回收站后可在记录管理回收站中恢复。`,
  }
}
