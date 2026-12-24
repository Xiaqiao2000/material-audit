import type { MaterialItem } from '../api/types'
import { MATERIAL_PURPOSE_OPTIONS, isContractPurpose } from './format'

export { isContractPurpose }

export type BatchAdoptMode = 'all' | 'selected'

export interface SuggestionEvalOptions {
  knownTagIds?: ReadonlySet<string>
  tagsLoaded?: boolean
  serverSuggestionIds?: ReadonlySet<string> | null
}

export interface BatchAdoptPlan {
  mode: BatchAdoptMode
  targetIds: string[]
  count: number
  label: string
}

export interface PurposeSuggestionInput {
  purpose?: MaterialItem['purpose'] | null
  suggested_purpose?: MaterialItem['suggested_purpose'] | null
}

export interface TagSuggestionInput {
  tag_ids?: readonly (string | null | undefined)[] | null
  suggested_tag_ids?: readonly (string | null | undefined)[] | null
}

export interface SuggestionRowInput extends PurposeSuggestionInput, TagSuggestionInput {
  id: string
}

export interface SuggestionTextRowInput extends PurposeSuggestionInput, TagSuggestionInput {
  id?: string
}

export interface ArchiveSublineRowInput {
  name?: MaterialItem['name'] | null
  archive_name?: MaterialItem['archive_name'] | null
  archive_path?: MaterialItem['archive_path'] | null
}

export interface ComputeBatchAdoptPlanParams {
  selection: readonly MaterialItem[]
  materialCache?: ReadonlyMap<string, MaterialItem>
  scopeSuggestionIds: readonly string[]
  serverProvidedSuggestionIds: boolean
  knownTagIds?: ReadonlySet<string>
  tagsLoaded?: boolean
}

export interface AdoptScopeKeyParams {
  accountKey: string
  folderId: string
  q: string
  purpose: string
  tagId: string
  parseStatus: string
  readability: string
  archiveName: string
  fromIso: string
  toIso: string
  page: number
  pageSize: number
  mode: BatchAdoptMode
  selectionIds: readonly string[]
}

const CONCISE_PURPOSE_OVERRIDES: Readonly<Record<string, string>> = {
  contract: '合同主文',
  supplement: '补充协议 / 合同附件',
  delivery: '验收材料',
}

export function concisePurposeLabel(purpose: string | null | undefined): string {
  const raw = typeof purpose === 'string' ? purpose.trim() : ''
  if (!raw) return '未分类'
  if (raw in CONCISE_PURPOSE_OVERRIDES) {
    return CONCISE_PURPOSE_OVERRIDES[raw]
  }
  const matched = MATERIAL_PURPOSE_OPTIONS.find((opt) => opt.value === raw)
  return matched ? matched.label : raw
}

export function hasPurposeSuggestion(
  row: Pick<MaterialItem, 'purpose' | 'suggested_purpose'> | PurposeSuggestionInput | null | undefined,
): boolean {
  if (!row) return false
  const currentPurpose = typeof row.purpose === 'string' ? row.purpose.trim() : ''
  if (isContractPurpose(currentPurpose)) {
    return false
  }
  const suggestedPurpose =
    typeof row.suggested_purpose === 'string' ? row.suggested_purpose.trim() : ''
  return Boolean(suggestedPurpose && suggestedPurpose !== currentPurpose)
}

function normalizeNonEmptyIds(
  ids: readonly (string | null | undefined)[] | null | undefined,
): string[] {
  if (!ids || ids.length === 0) return []
  const seen = new Set<string>()
  const out: string[] = []
  for (const raw of ids) {
    if (typeof raw !== 'string') continue
    const trimmed = raw.trim()
    if (!trimmed || seen.has(trimmed)) continue
    seen.add(trimmed)
    out.push(trimmed)
  }
  return out
}

export function missingSuggestedTagIds(
  row: Pick<MaterialItem, 'tag_ids' | 'suggested_tag_ids'> | TagSuggestionInput | null | undefined,
  knownTagIds?: ReadonlySet<string>,
  tagsLoaded = true,
): string[] {
  if (!row) return []
  const suggested = normalizeNonEmptyIds(row.suggested_tag_ids)
  if (suggested.length === 0) return []
  const existingSet = new Set(normalizeNonEmptyIds(row.tag_ids))
  const filterByKnown = Boolean(tagsLoaded && knownTagIds != null)

  const missing: string[] = []
  for (const id of suggested) {
    if (existingSet.has(id)) continue
    if (filterByKnown && !knownTagIds!.has(id)) continue
    missing.push(id)
  }
  return missing
}

export function hasActionableSuggestion(
  row:
    | Pick<MaterialItem, 'id' | 'purpose' | 'suggested_purpose' | 'tag_ids' | 'suggested_tag_ids'>
    | SuggestionRowInput
    | null
    | undefined,
  options?: SuggestionEvalOptions,
): boolean {
  if (!row) return false
  const id = typeof row.id === 'string' ? row.id.trim() : ''
  if (!id) return false
  if (options?.serverSuggestionIds != null) {
    return options.serverSuggestionIds.has(id)
  }
  return (
    hasPurposeSuggestion(row) ||
    missingSuggestedTagIds(row, options?.knownTagIds, options?.tagsLoaded ?? true).length > 0
  )
}

export function formatConciseSuggestionText(
  row:
    | Pick<MaterialItem, 'purpose' | 'suggested_purpose' | 'tag_ids' | 'suggested_tag_ids'>
    | SuggestionTextRowInput
    | null
    | undefined,
  tagNameResolver: (id: string) => string,
  options?: SuggestionEvalOptions,
): string {
  if (!row) return ''
  if (options?.serverSuggestionIds != null) {
    const id = 'id' in row && typeof row.id === 'string' ? row.id.trim() : ''
    if (!id || !options.serverSuggestionIds.has(id)) {
      return ''
    }
  }

  const purposeText = hasPurposeSuggestion(row) ? concisePurposeLabel(row.suggested_purpose) : ''
  const tagsLoaded = options?.tagsLoaded ?? true
  const tagIds = missingSuggestedTagIds(row, options?.knownTagIds, tagsLoaded)

  const seenTagNames = new Set<string>()
  const tagNames: string[] = []
  for (const id of tagIds) {
    const resolved = tagNameResolver(id)
    const clean = typeof resolved === 'string' ? resolved.trim() : ''
    const display = clean || (!tagsLoaded ? id : '')
    if (!display || seenTagNames.has(display)) continue
    seenTagNames.add(display)
    tagNames.push(display)
  }

  if (purposeText && tagNames.length > 0) {
    return `${purposeText} · ${tagNames.join('、')}`
  }
  if (purposeText) {
    return purposeText
  }
  if (tagNames.length > 0) {
    return `标签 ${tagNames.join('、')}`
  }
  return ''
}

function normalizeComparePath(value: string | null | undefined): string {
  if (typeof value !== 'string') return ''
  let normalized = value.replace(/\\/g, '/').trim()
  while (normalized.startsWith('./')) {
    normalized = normalized.slice(2)
  }
  normalized = normalized.replace(/^\/+|\/+$/g, '').trim()
  return normalized
}

export function shouldShowArchiveSubline(
  row: Pick<MaterialItem, 'name' | 'archive_name' | 'archive_path'> | ArchiveSublineRowInput | null | undefined,
): boolean {
  if (!row) return false
  const archiveName = typeof row.archive_name === 'string' ? row.archive_name.trim() : ''
  if (archiveName) return true

  const normalizedPath = normalizeComparePath(row.archive_path)
  if (!normalizedPath) return false

  const normalizedName = normalizeComparePath(row.name)
  return normalizedPath !== normalizedName
}

export function dedupeMaterialIds(
  ids: Iterable<string | null | undefined> | null | undefined,
): string[] {
  if (!ids) return []
  const seen = new Set<string>()
  const out: string[] = []
  for (const raw of ids) {
    if (typeof raw !== 'string') continue
    const id = raw.trim()
    if (!id || seen.has(id)) continue
    seen.add(id)
    out.push(id)
  }
  return out
}

export function computeBatchAdoptPlan(params: ComputeBatchAdoptPlanParams): BatchAdoptPlan {
  const selection = params.selection ?? []
  if (selection.length === 0) {
    const targetIds = dedupeMaterialIds(params.scopeSuggestionIds)
    const count = targetIds.length
    return {
      mode: 'all',
      targetIds,
      count,
      label: `采纳全部建议（${count} 份）`,
    }
  }

  const serverSet = params.serverProvidedSuggestionIds
    ? new Set(dedupeMaterialIds(params.scopeSuggestionIds))
    : null
  const evalOptions: SuggestionEvalOptions = {
    knownTagIds: params.knownTagIds,
    tagsLoaded: params.tagsLoaded ?? true,
    serverSuggestionIds: serverSet,
  }

  const seenSelected = new Set<string>()
  const targetIds: string[] = []
  for (const item of selection) {
    const rawId = typeof item?.id === 'string' ? item.id.trim() : ''
    if (!rawId || seenSelected.has(rawId)) continue
    seenSelected.add(rawId)
    const latest = params.materialCache?.get(rawId) ?? item
    if (hasActionableSuggestion(latest, evalOptions)) {
      targetIds.push(rawId)
    }
  }

  const count = targetIds.length
  return {
    mode: 'selected',
    targetIds,
    count,
    label: `采纳所选建议（${count} 份）`,
  }
}

export function buildAdoptScopeKey(params: AdoptScopeKeyParams): string {
  const normalizedSelectionIds = dedupeMaterialIds(params.selectionIds).sort()
  return JSON.stringify([
    (params.accountKey ?? '').trim(),
    (params.folderId ?? '').trim(),
    (params.q ?? '').trim(),
    (params.purpose ?? '').trim(),
    (params.tagId ?? '').trim(),
    (params.parseStatus ?? '').trim(),
    (params.readability ?? '').trim(),
    (params.archiveName ?? '').trim(),
    (params.fromIso ?? '').trim(),
    (params.toIso ?? '').trim(),
    Number.isFinite(params.page) ? Math.trunc(params.page) : 1,
    Number.isFinite(params.pageSize) ? Math.trunc(params.pageSize) : 20,
    params.mode === 'selected' ? 'selected' : 'all',
    normalizedSelectionIds,
  ])
}
