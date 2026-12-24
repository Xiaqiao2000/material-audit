import type { RuleVersionItem } from '@/api/types'

export type DeletableRuleVersionKind = 'draft' | 'disabled'

export interface RuleVersionDeleteDialogSpec {
  kind: DeletableRuleVersionKind
  title: string
  message: string
  confirmButtonText: string
  successMessage: string
  errorFallback: string
}

/**
 * Deletion eligibility follows server `can_delete` first:
 * - `typeof version.can_delete === 'boolean' ? version.can_delete : version.status === 'draft'`
 * - Published, archived, and any current latest (`is_latest`) version cannot be deleted directly.
 * - Legacy responses without `can_delete` keep draft deletion only and do not expose disabled deletion.
 */
export function getDeletableRuleVersionKind(
  version: Pick<RuleVersionItem, 'status' | 'is_latest' | 'can_delete'> | null | undefined,
): DeletableRuleVersionKind | null {
  if (!version || version.is_latest) return null
  if (version.status !== 'draft' && version.status !== 'disabled') return null
  const allowed =
    typeof version.can_delete === 'boolean' ? version.can_delete : version.status === 'draft'
  if (!allowed) return null
  return version.status
}

export function canDeleteRuleVersion(
  version: Pick<RuleVersionItem, 'status' | 'is_latest' | 'can_delete'> | null | undefined,
): boolean {
  return getDeletableRuleVersionKind(version) !== null
}

export function buildRuleVersionDeleteSpec(
  version: Pick<RuleVersionItem, 'name' | 'status' | 'is_latest' | 'can_delete'>,
): RuleVersionDeleteDialogSpec | null {
  const kind = getDeletableRuleVersionKind(version)
  if (!kind) return null
  if (kind === 'draft') {
    return {
      kind,
      title: '删除草稿',
      message: `确定删除草稿「${version.name}」及其全部要点吗？`,
      confirmButtonText: '删除',
      successMessage: '草稿已删除',
      errorFallback: '删除草稿失败',
    }
  }
  return {
    kind,
    title: '删除停用版本',
    message: `确定删除停用版本「${version.name}」吗？删除后将从管理列表移除整版及下属全部审核点；原有历史审核报告与合同追溯记录将完整保留。`,
    confirmButtonText: '确认删除',
    successMessage: '停用版本已删除',
    errorFallback: '删除停用版本失败',
  }
}

/**
 * Picks the most reasonable remaining version within the same tag:
 * latest > published > draft > archived > first remaining.
 */
export function pickRecommendedRuleVersion(
  list: readonly RuleVersionItem[],
): RuleVersionItem | undefined {
  return (
    list.find((v) => v.is_latest) ??
    list.find((v) => v.status === 'published') ??
    list.find((v) => v.status === 'draft') ??
    list.find((v) => v.status === 'archived') ??
    list[0]
  )
}

/**
 * Computes the remaining versions and next selected version ID after removing
 * `deletedVersionId` from a tag's version list.
 */
export function resolveAfterRuleVersionDelete(
  currentList: readonly RuleVersionItem[],
  deletedVersionId: string,
  currentSelectedVersionId: string,
): { remaining: RuleVersionItem[]; nextSelectedVersionId: string } {
  const remaining = currentList.filter((v) => v.id !== deletedVersionId)
  if (currentSelectedVersionId !== deletedVersionId) {
    const stillExists = remaining.some((v) => v.id === currentSelectedVersionId)
    return {
      remaining,
      nextSelectedVersionId: stillExists
        ? currentSelectedVersionId
        : (pickRecommendedRuleVersion(remaining)?.id ?? ''),
    }
  }
  return {
    remaining,
    nextSelectedVersionId: pickRecommendedRuleVersion(remaining)?.id ?? '',
  }
}
