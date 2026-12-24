export type AuditMaterialRole = 'contract' | 'delivery'

export interface AuditMaterialSelectionInput {
  contractMaterialIds: readonly string[]
  acceptanceMaterialIds: readonly string[]
  folderIds?: readonly string[]
}

export interface AuditMaterialSelectionState {
  contractIds: string[]
  acceptanceIds: string[]
  folderIds: string[]
  hasContract: boolean
  hasAcceptanceMaterial: boolean
  hasOnlyContracts: boolean
  missingAcceptanceReason: string
}

export const MISSING_ACCEPTANCE_MATERIAL_MESSAGE = '请至少选择一份验收材料'
export const MISSING_ACCEPTANCE_OR_FOLDER_MESSAGE = '请至少选择一份验收材料或文件夹'
export const ONLY_CONTRACT_SELECTED_MESSAGE =
  '当前仅选择了合同文件，请至少加入一份验收材料后再继续'

export function isContractMaterialPurpose(purpose: string | null | undefined): boolean {
  return purpose === 'contract' || purpose === 'supplement'
}

export function defaultAuditMaterialRole(purpose: string | null | undefined): AuditMaterialRole {
  return isContractMaterialPurpose(purpose) ? 'contract' : 'delivery'
}

export function normalizeUniqueIds(ids: readonly string[] | undefined): string[] {
  if (!ids?.length) return []
  return Array.from(new Set(ids.map((id) => id.trim()).filter(Boolean)))
}

/**
 * Evaluates contract vs acceptance/evidence material selection with the same
 * invariant enforced by backend `selectedMaterials`:
 * - Contract IDs are deduplicated first; any overlapping ID is excluded from acceptance IDs.
 * - At least one acceptance material (or folder in folder-capable flows) is required.
 * - Selecting only contract files is never submittable.
 */
export function evaluateAuditMaterialSelection(
  input: AuditMaterialSelectionInput,
): AuditMaterialSelectionState {
  const contractIds = normalizeUniqueIds(input.contractMaterialIds)
  const contractSet = new Set(contractIds)
  const acceptanceIds = normalizeUniqueIds(input.acceptanceMaterialIds).filter(
    (id) => !contractSet.has(id),
  )
  const folderIds = normalizeUniqueIds(input.folderIds)

  const hasContract = contractIds.length > 0
  const hasAcceptanceMaterial = acceptanceIds.length > 0 || folderIds.length > 0
  const hasOnlyContracts = hasContract && !hasAcceptanceMaterial

  let missingAcceptanceReason = ''
  if (!hasAcceptanceMaterial) {
    if (hasOnlyContracts) {
      missingAcceptanceReason = ONLY_CONTRACT_SELECTED_MESSAGE
    } else if (input.folderIds !== undefined) {
      missingAcceptanceReason = MISSING_ACCEPTANCE_OR_FOLDER_MESSAGE
    } else {
      missingAcceptanceReason = MISSING_ACCEPTANCE_MATERIAL_MESSAGE
    }
  }

  return {
    contractIds,
    acceptanceIds,
    folderIds,
    hasContract,
    hasAcceptanceMaterial,
    hasOnlyContracts,
    missingAcceptanceReason,
  }
}

export function hasRequiredAcceptanceMaterial(input: AuditMaterialSelectionInput): boolean {
  return evaluateAuditMaterialSelection(input).hasAcceptanceMaterial
}
