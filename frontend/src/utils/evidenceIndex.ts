import type {
  AuditEvidenceIndex,
  AuditResultItem,
  AuditSnapshotFileRef,
  RulePointItem,
} from '@/api/types'
import { isInternalRuleCode } from '@/utils/format'

export type EvidenceIndexState = 'absent' | 'v1' | 'unsupported'

export interface ResolvedEvidenceIndexRule {
  pointId: string
  index: number
  code: string
  title: string
  displayLabel: string
  checkedUnits: number
  relatedUnits: number
  conflictUnits: number
  uncertainUnits: number
  hasIssue: boolean
  hasLink: boolean
  matched: boolean
}

export interface ResolvedEvidenceIndexFileRef {
  ref: number
  label: string
  fileId: string
  resolved: boolean
}

export interface ResolvedEvidenceIndexFamily {
  index: number
  fileRefs: ResolvedEvidenceIndexFileRef[]
  sharedUnits: number
  variantUnits: number
}

export interface ResolvedEvidenceIndex {
  state: EvidenceIndexState
  version: number | null
  sourceUnits: number
  sourceFiles: number
  rules: ResolvedEvidenceIndexRule[]
  rulesByPointId: Map<string, ResolvedEvidenceIndexRule>
  families: ResolvedEvidenceIndexFamily[]
}

const FILE_EXTENSION_RE = /\.[a-z0-9]{1,8}$/i
const HEX_ID_RE = /^[0-9a-f]{16,64}$/i
const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i

function toNonNegativeInt(value: unknown): number {
  if (typeof value !== 'number' || !Number.isFinite(value) || value <= 0) return 0
  return Math.floor(value)
}

function sanitizeVisibleRuleText(value: unknown, forbiddenId?: string): string {
  if (typeof value !== 'string') return ''
  const trimmed = value.trim()
  if (!trimmed) return ''
  if (forbiddenId && trimmed === forbiddenId) return ''
  if (isInternalRuleCode(trimmed)) return ''
  return trimmed
}

function isInternalFilename(value: string): boolean {
  const trimmed = value.trim()
  if (!trimmed) return true
  if (FILE_EXTENSION_RE.test(trimmed)) {
    const stem = trimmed.replace(FILE_EXTENSION_RE, '')
    if (HEX_ID_RE.test(stem) || UUID_RE.test(stem)) return true
    return false
  }
  return isInternalRuleCode(trimmed)
}

function resolveMaterialLabel(material: AuditSnapshotFileRef | undefined, ref: number): string {
  if (material && typeof material === 'object') {
    const candidates = [material.display_filename, material.name, material.archive_path]
    for (const candidate of candidates) {
      if (typeof candidate !== 'string') continue
      const trimmed = candidate.trim()
      if (trimmed && !isInternalFilename(trimmed)) {
        return trimmed
      }
    }
  }
  return `交付材料 #${ref}`
}

function resolveMaterialFileId(material: AuditSnapshotFileRef | undefined): string {
  if (!material || typeof material !== 'object') return ''
  const raw = material.snapshot_file_id || material.id || material.material_id || ''
  return typeof raw === 'string' ? raw.trim() : ''
}

function resolveFileRef(
  rawRef: unknown,
  materials: ReadonlyArray<AuditSnapshotFileRef>,
): ResolvedEvidenceIndexFileRef {
  if (typeof rawRef !== 'number' || !Number.isFinite(rawRef)) {
    return {
      ref: 0,
      label: '交付材料（未定位）',
      fileId: '',
      resolved: false,
    }
  }
  if (!Number.isInteger(rawRef) || rawRef < 1 || rawRef > materials.length) {
    return {
      ref: rawRef,
      label: `交付材料 #${rawRef}（未定位）`,
      fileId: '',
      resolved: false,
    }
  }
  const material = materials[rawRef - 1]
  return {
    ref: rawRef,
    label: resolveMaterialLabel(material, rawRef),
    fileId: resolveMaterialFileId(material),
    resolved: true,
  }
}

export function resolveEvidenceIndex(
  index: AuditEvidenceIndex | null | undefined,
  points?: ReadonlyArray<RulePointItem> | null,
  results?: ReadonlyArray<AuditResultItem> | null,
  materials?: ReadonlyArray<AuditSnapshotFileRef> | null,
): ResolvedEvidenceIndex {
  const emptyRulesByPointId = new Map<string, ResolvedEvidenceIndexRule>()

  if (index == null) {
    return {
      state: 'absent',
      version: null,
      sourceUnits: 0,
      sourceFiles: 0,
      rules: [],
      rulesByPointId: emptyRulesByPointId,
      families: [],
    }
  }

  if (typeof index !== 'object' || Array.isArray(index)) {
    return {
      state: 'unsupported',
      version: null,
      sourceUnits: 0,
      sourceFiles: 0,
      rules: [],
      rulesByPointId: emptyRulesByPointId,
      families: [],
    }
  }

  const rawVersion = (index as { version?: unknown }).version
  const safeVersion =
    typeof rawVersion === 'number' && Number.isFinite(rawVersion) ? rawVersion : null

  if (rawVersion !== 1) {
    return {
      state: 'unsupported',
      version: safeVersion,
      sourceUnits: 0,
      sourceFiles: 0,
      rules: [],
      rulesByPointId: emptyRulesByPointId,
      families: [],
    }
  }

  const pointById = new Map<string, RulePointItem>()
  for (const pt of points ?? []) {
    if (pt && typeof pt.id === 'string' && pt.id.trim()) {
      pointById.set(pt.id.trim(), pt)
    }
  }

  const resultByPointId = new Map<string, AuditResultItem>()
  for (const res of results ?? []) {
    if (res && typeof res.point_id === 'string' && res.point_id.trim()) {
      resultByPointId.set(res.point_id.trim(), res)
    }
  }

  const rawRules = Array.isArray(index.rules) ? index.rules : []
  const resolvedRules: ResolvedEvidenceIndexRule[] = []
  const rulesByPointId = new Map<string, ResolvedEvidenceIndexRule>()

  for (const rawRule of rawRules) {
    if (!rawRule || typeof rawRule !== 'object') continue
    const displayIndex = resolvedRules.length + 1
    const pointId = typeof rawRule.point_id === 'string' ? rawRule.point_id.trim() : ''
    const point = pointId ? pointById.get(pointId) : undefined
    const result = pointId ? resultByPointId.get(pointId) : undefined
    const hasLink = Boolean(result)
    const matched = Boolean(point || result)

    const code =
      sanitizeVisibleRuleText(point?.code, pointId) ||
      sanitizeVisibleRuleText(result?.code, pointId)
    const title =
      sanitizeVisibleRuleText(point?.title, pointId) ||
      sanitizeVisibleRuleText(result?.title, pointId) ||
      `审核点 #${displayIndex}`
    const displayLabel = code ? `${code} ${title}` : title

    const checkedUnits = toNonNegativeInt(rawRule.checked_units)
    const relatedUnits = toNonNegativeInt(rawRule.related_units)
    const conflictUnits = toNonNegativeInt(rawRule.conflict_units)
    const uncertainUnits = toNonNegativeInt(rawRule.uncertain_units)

    const resolvedRule: ResolvedEvidenceIndexRule = {
      pointId,
      index: displayIndex,
      code,
      title,
      displayLabel,
      checkedUnits,
      relatedUnits,
      conflictUnits,
      uncertainUnits,
      hasIssue: conflictUnits > 0 || uncertainUnits > 0,
      hasLink,
      matched,
    }
    resolvedRules.push(resolvedRule)
    if (pointId && !rulesByPointId.has(pointId)) {
      rulesByPointId.set(pointId, resolvedRule)
    }
  }

  const deliveryMaterials = Array.isArray(materials) ? materials : []
  const rawFamilies = Array.isArray(index.families) ? index.families : []
  const resolvedFamilies: ResolvedEvidenceIndexFamily[] = []

  for (const rawFamily of rawFamilies) {
    if (!rawFamily || typeof rawFamily !== 'object') continue
    const familyIndex = resolvedFamilies.length + 1
    const rawRefs = Array.isArray(rawFamily.file_refs) ? rawFamily.file_refs : []
    const fileRefs = rawRefs.map((rawRef) => resolveFileRef(rawRef, deliveryMaterials))
    resolvedFamilies.push({
      index: familyIndex,
      fileRefs,
      sharedUnits: toNonNegativeInt(rawFamily.shared_units),
      variantUnits: toNonNegativeInt(rawFamily.variant_units),
    })
  }

  return {
    state: 'v1',
    version: 1,
    sourceUnits: toNonNegativeInt(index.source_units),
    sourceFiles: toNonNegativeInt(index.source_files),
    rules: resolvedRules,
    rulesByPointId,
    families: resolvedFamilies,
  }
}
