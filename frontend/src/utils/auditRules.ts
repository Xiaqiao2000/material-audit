import type {
  AuditCheckMethod,
  AuditDetailResponse,
  AuditFileCheckItem,
  AuditResultItem,
  RulePointItem,
  SeverityLevel,
  VerdictType,
} from '@/api/types'
import { isInternalRuleCode } from '@/utils/format'

export type AppliedRuleGroupKind = 'global' | 'specialty' | 'contract' | 'unrecorded'
export type AppliedRuleRerunTag = 'rerun' | 'inherited' | ''
export type AppliedRulesSourceMode = 'snapshot' | 'results_fallback' | 'empty'
export type AppliedRuleCheckMethod = AuditCheckMethod | ''

const methodLabels: Record<AuditCheckMethod, string> = { local: '本地分析', hybrid: '本地+模型', ai: '模型核验' }

export function normalizeCheckMethod(method?: string | null): AppliedRuleCheckMethod {
  const key = typeof method === 'string' ? method.trim().toLowerCase() : ''
  return Object.hasOwn(methodLabels, key) ? key as AuditCheckMethod : ''
}

export function formatCheckMethodLabel(method?: string | null): string {
  const key = normalizeCheckMethod(method)
  return key ? methodLabels[key] : ''
}

const verdictOrder: VerdictType[] = ['fail', 'missing', 'doubt', 'incomplete', 'pass', 'not_applicable']

export function verdictRank(verdict: string): number {
  const rank = verdictOrder.indexOf(verdict as VerdictType)
  return rank < 0 ? verdictOrder.length : rank
}

// Only explicit snapshot IDs establish a file verdict. Keep an issue visible
// if both an issue and a passing record arrive for the same file.
export function fileCheckFor(checks: AuditFileCheckItem[] | undefined, fileId: string): AuditFileCheckItem | null {
  let selected: AuditFileCheckItem | null = null
  if (!fileId || !Array.isArray(checks)) return null
  for (const check of checks) {
    if (check?.file_id !== fileId || !verdictOrder.includes(check.verdict)) continue
    if (!selected || verdictRank(check.verdict) < verdictRank(selected.verdict)) selected = check
  }
  return selected
}

export function hasFileConflict(row: Pick<AuditResultItem, 'verdict' | 'file_checks'>): boolean {
  return (row.verdict === 'pass' || row.verdict === 'not_applicable') && Array.isArray(row.file_checks) &&
    row.file_checks.some(check => !!check?.file_id && verdictRank(check.verdict) < verdictRank('pass'))
}

function cleanReviewGroup(value: string | null | undefined): string {
  return typeof value === 'string' ? value.trim() : ''
}

export type AppliedRulesReportInput = Pick<
  AuditDetailResponse,
  'points' | 'rule_versions' | 'results' | 'combined' | 'rerun_point_ids' | 'mode' | 'can_combine'
>

export interface AppliedRuleVersionSummary {
  versionId: string
  kind: AppliedRuleGroupKind
  label: string
  tagName: string
  versionName: string
  status: string
  selectionMode: 'explicit' | ''
  count: number
}

export interface AppliedRuleItem {
  uid: string
  pointId: string
  versionId: string
  groupKey: string
  groupKind: AppliedRuleGroupKind
  groupLabel: string
  code: string
  rawCode: string
  title: string
  category: string
  reviewGroup: string
  checkMethod: AppliedRuleCheckMethod
  severity: SeverityLevel | string
  standard: string
  evidenceGuidance: string
  contractBasis: string
  needsContract: boolean
  verdict: VerdictType | null
  synthesisIncomplete: boolean
  hasResult: boolean
  rerunTag: AppliedRuleRerunTag
  searchText: string
}

export interface AppliedRuleGroup {
  key: string
  kind: AppliedRuleGroupKind
  versionId: string
  label: string
  tagName: string
  versionName: string
  status: string
  selectionMode: 'explicit' | ''
  count: number
  note: string
  items: AppliedRuleItem[]
}

export interface AppliedRulesSnapshot {
  sourceMode: AppliedRulesSourceMode
  groups: AppliedRuleGroup[]
  items: AppliedRuleItem[]
  reviewGroups: string[]
  versionSummaries: AppliedRuleVersionSummary[]
  totalPoints: number
  globalCount: number
  specialtyGroupCount: number
  specialtyCount: number
  contractCount: number
  unrecordedCount: number
  pendingVerdictCount: number
  hasUnrecordedVersions: boolean
  isResultsFallback: boolean
  isPartialRerun: boolean
  isCombined: boolean
}

type SnapshotRuleVersion = AuditDetailResponse['rule_versions'][number]

interface VersionBucket {
  key: string
  kind: 'global' | 'specialty' | 'contract'
  versionId: string
  label: string
  tagName: string
  versionName: string
  status: string
  selectionMode: 'explicit' | ''
  items: AppliedRuleItem[]
}

const GLOBAL_TAG_IDS = new Set([
  'global',
  'tag_global',
  'tag-global',
  'global_rules',
  'global-rules',
])

const BUILTIN_RULE_TITLE_MAP: Record<string, string> = {
  completeness: '材料齐备性',
  timeline: '时间链核查',
  contradiction: '跨材料矛盾',
  scope: '合同范围核查',
  consistency: '一致性核查',
  signature: '签章核查',
  manual_review: '人工复核项',
  unverified: '未核验项',
  contract_clause: '合同条款核查',
  cross_finding: '跨材料矛盾',
  non_contract: '合同范围外事项',
}

const UNRECORDED_GROUP_KEY = 'unrecorded'
const UNRECORDED_GROUP_LABEL = '未记录规则版本'

function cleanVisibleCode(code: string | null | undefined): string {
  const trimmed = (code ?? '').trim()
  return trimmed && !isInternalRuleCode(trimmed) ? trimmed : ''
}

function cleanRuleTitle(title: string | null | undefined, code?: string | null): string {
  const trimmed = (title ?? '').trim()
  if (trimmed && !isInternalRuleCode(trimmed)) return trimmed
  const lower = (trimmed || code || '').trim().toLowerCase()
  if (BUILTIN_RULE_TITLE_MAP[lower]) return BUILTIN_RULE_TITLE_MAP[lower]
  return cleanVisibleCode(code) || '核验规则'
}

function cleanBusinessLabel(value: string | null | undefined): string {
  const trimmed = (value ?? '').trim()
  return trimmed && !isInternalRuleCode(trimmed) ? trimmed : ''
}

function isGlobalNameHint(value: string): boolean {
  return Boolean(value) && /^(?:通用|全局)/.test(value) && !value.includes('专项')
}

function classifyRuleVersion(rv: SnapshotRuleVersion, hasBuiltin: boolean): VersionBucket['kind'] {
  // Project clauses are attached by the server, independently of the user's selection.
  if (rv.contract && rv.project_id) return 'contract'
  if (rv.is_global === true) return 'global'
  if (rv.is_global === false || rv.selection_mode === 'explicit') return 'specialty'
  const tag = (rv.tag_name ?? '').trim()
  const tagId = (rv.tag_id ?? '').trim().toLowerCase()
  if (hasBuiltin || GLOBAL_TAG_IDS.has(tagId)) return 'global'
  // lockRules stamps every selected specialty version with tag_name. A
  // user-named global release may have no "通用" prefix and no builtin left.
  if (tag) return tag === '通用' || tag === '全局' ? 'global' : 'specialty'
  if (tagId || isGlobalNameHint((rv.name ?? '').trim())) return 'global'
  return 'specialty'
}

function formatVersionGroupLabel(
  kind: 'global' | 'specialty' | 'contract',
  tagName: string,
  versionName: string,
): string {
  if (kind === 'contract') return versionName || '已确认的项目合同'
  if (tagName && versionName) {
    if (versionName === tagName || versionName.includes(tagName)) {
      return versionName
    }
    return `${tagName} · ${versionName}`
  }
  if (tagName) return tagName
  if (versionName) return versionName
  return kind === 'global' ? '通用规则' : '专项规则'
}

function makeEmptySnapshot(): AppliedRulesSnapshot {
  return {
    sourceMode: 'empty',
    groups: [],
    items: [],
    reviewGroups: [],
    versionSummaries: [],
    totalPoints: 0,
    globalCount: 0,
    specialtyGroupCount: 0,
    specialtyCount: 0,
    contractCount: 0,
    unrecordedCount: 0,
    pendingVerdictCount: 0,
    hasUnrecordedVersions: false,
    isResultsFallback: false,
    isPartialRerun: false,
    isCombined: false,
  }
}

export function buildAppliedRulesSnapshot(
  report: AppliedRulesReportInput | null | undefined,
): AppliedRulesSnapshot {
  if (!report) return makeEmptySnapshot()

  const rawVersions = Array.isArray(report.rule_versions) ? report.rule_versions : []
  const rawPoints = Array.isArray(report.points) ? report.points : []
  const rawResults = Array.isArray(report.results) ? report.results : []

  const isPartialRerun = Boolean(report.mode === 'retry' && !report.combined && report.can_combine)
  const isCombined = Boolean(report.combined)
  const rerunPointIds = new Set(
    (Array.isArray(report.rerun_point_ids) ? report.rerun_point_ids : [])
      .map((id) => String(id ?? '').trim())
      .filter(Boolean),
  )

  const resolveRerunTag = (pointId: string): AppliedRuleRerunTag => {
    if (!isCombined || rerunPointIds.size === 0) return ''
    return pointId && rerunPointIds.has(pointId) ? 'rerun' : 'inherited'
  }

  // Index frozen rule_versions metadata only (never infer global from point.rule_type).
  const builtins = new Set(rawPoints.filter((pt) => pt?.builtin).map((pt) => pt.version_id))
  const versionBuckets: VersionBucket[] = []
  const versionLookup = new Map<string, VersionBucket>()

  rawVersions.forEach((rv, idx) => {
    if (!rv || typeof rv !== 'object') return
    const primaryVersionId = String(rv.version_id || rv.id || '').trim()
    const altId = String(rv.id || '').trim()
    const altVersionId = String(rv.version_id || '').trim()

    const existing =
      (primaryVersionId ? versionLookup.get(primaryVersionId) : undefined) ||
      (altId ? versionLookup.get(altId) : undefined) ||
      (altVersionId ? versionLookup.get(altVersionId) : undefined)

    if (existing) {
      if (primaryVersionId) versionLookup.set(primaryVersionId, existing)
      if (altId) versionLookup.set(altId, existing)
      if (altVersionId) versionLookup.set(altVersionId, existing)
      return
    }

    const kind = classifyRuleVersion(rv, builtins.has(primaryVersionId))
    const tagName = cleanBusinessLabel(rv.tag_name)
    const versionName = cleanBusinessLabel(rv.name)
    const label = formatVersionGroupLabel(kind, tagName, versionName)
    const status = typeof rv.status === 'string' ? rv.status.trim() : ''
    const selectionMode = rv.selection_mode === 'explicit' ? 'explicit' : ''
    const bucketKey = primaryVersionId ? `version:${primaryVersionId}` : `version:__idx_${idx}`

    const bucket: VersionBucket = {
      key: bucketKey,
      kind,
      versionId: primaryVersionId,
      label,
      tagName,
      versionName,
      status,
      selectionMode,
      items: [],
    }
    versionBuckets.push(bucket)
    if (primaryVersionId) versionLookup.set(primaryVersionId, bucket)
    if (altId) versionLookup.set(altId, bucket)
    if (altVersionId) versionLookup.set(altVersionId, bucket)
  })

  // Index results by point_id (primary match).
  const resultByPointId = new Map<string, AuditResultItem>()
  for (const res of rawResults) {
    if (!res || typeof res !== 'object') continue
    const pid = String(res.point_id ?? '').trim()
    if (pid && !resultByPointId.has(pid)) {
      resultByPointId.set(pid, res)
    }
  }

  const sourceMode: AppliedRulesSourceMode =
    rawPoints.length > 0 ? 'snapshot' : rawResults.length > 0 ? 'results_fallback' : 'empty'

  const unrecordedItems: AppliedRuleItem[] = []

  if (sourceMode === 'snapshot') {
    rawPoints.forEach((pt: RulePointItem, idx: number) => {
      if (!pt || typeof pt !== 'object') return
      const pointId = String(pt.id ?? '').trim()
      const versionId = String(pt.version_id ?? '').trim()
      const matchedBucket = versionId ? versionLookup.get(versionId) : undefined
      const matchedResult = pointId ? resultByPointId.get(pointId) : undefined

      const rawCode = String(pt.code ?? '').trim()
      const code = cleanVisibleCode(rawCode)
      const title = cleanRuleTitle(pt.title, rawCode)
      const category = cleanBusinessLabel(pt.category)
      const reviewGroup =
        cleanReviewGroup(pt.review_group) || cleanReviewGroup(matchedResult?.review_group)
      const checkMethod = normalizeCheckMethod(matchedResult?.check_method)
      const severity = typeof pt.severity === 'string' ? pt.severity.trim() : ''
      const standard = typeof pt.standard === 'string' ? pt.standard.trim() : ''
      const evidenceGuidance =
        typeof pt.evidence_guidance === 'string' ? pt.evidence_guidance.trim() : ''
      const contractBasis =
        (typeof pt.contract_basis === 'string' ? pt.contract_basis.trim() : '') ||
        (typeof matchedResult?.contract_basis === 'string'
          ? matchedResult.contract_basis.trim()
          : '')
      const verdict: VerdictType | null = matchedResult?.verdict ? matchedResult.verdict : null
      const hasResult = Boolean(matchedResult)
      const groupKey = matchedBucket ? matchedBucket.key : UNRECORDED_GROUP_KEY
      const groupKind: AppliedRuleGroupKind = matchedBucket ? matchedBucket.kind : 'unrecorded'
      const groupLabel = matchedBucket ? matchedBucket.label : UNRECORDED_GROUP_LABEL
      const uid = pointId || `pt-${idx}`

      const item: AppliedRuleItem = {
        uid,
        pointId,
        versionId,
        groupKey,
        groupKind,
        groupLabel,
        code,
        rawCode,
        title,
        category,
        reviewGroup,
        checkMethod,
        severity,
        standard,
        evidenceGuidance,
        contractBasis,
        needsContract: pt.requires_contract_basis || matchedResult?.diagnostic_code === 'contract_required',
        verdict,
        synthesisIncomplete: Boolean(matchedResult?.synthesis_incomplete),
        hasResult,
        rerunTag: resolveRerunTag(pointId),
        searchText: [code, title, standard, evidenceGuidance, contractBasis, category, reviewGroup, groupLabel]
          .filter(Boolean)
          .join('\n')
          .toLowerCase(),
      }

      if (matchedBucket) {
        matchedBucket.items.push(item)
      } else {
        unrecordedItems.push(item)
      }
    })
  } else if (sourceMode === 'results_fallback') {
    rawResults.forEach((res: AuditResultItem, idx: number) => {
      if (!res || typeof res !== 'object') return
      const pointId = String(res.point_id ?? '').trim()
      const resVersionId = String((res as { version_id?: string }).version_id ?? '').trim()
      const matchedBucket = resVersionId ? versionLookup.get(resVersionId) : undefined

      const rawCode = String(res.code ?? '').trim()
      const code = cleanVisibleCode(rawCode)
      const title = cleanRuleTitle(res.title, rawCode)
      const category = cleanBusinessLabel(res.category)
      const reviewGroup = cleanReviewGroup(res.review_group)
      const checkMethod = normalizeCheckMethod(res.check_method)
      const severity = typeof res.severity === 'string' ? res.severity.trim() : ''
      const contractBasis = typeof res.contract_basis === 'string' ? res.contract_basis.trim() : ''
      const verdict: VerdictType | null = res.verdict ? res.verdict : null
      const groupKey = matchedBucket ? matchedBucket.key : UNRECORDED_GROUP_KEY
      const groupKind: AppliedRuleGroupKind = matchedBucket ? matchedBucket.kind : 'unrecorded'
      const groupLabel = matchedBucket ? matchedBucket.label : UNRECORDED_GROUP_LABEL
      const uid = pointId || `res-${idx}`

      const item: AppliedRuleItem = {
        uid,
        pointId,
        versionId: resVersionId,
        groupKey,
        groupKind,
        groupLabel,
        code,
        rawCode,
        title,
        category,
        reviewGroup,
        checkMethod,
        severity,
        standard: '',
        evidenceGuidance: '',
        contractBasis,
        needsContract: res.diagnostic_code === 'contract_required',
        verdict,
        synthesisIncomplete: Boolean(res.synthesis_incomplete),
        hasResult: true,
        rerunTag: resolveRerunTag(pointId),
        searchText: [code, title, contractBasis, category, reviewGroup, groupLabel]
          .filter(Boolean)
          .join('\n')
          .toLowerCase(),
      }

      if (matchedBucket) {
        matchedBucket.items.push(item)
      } else {
        unrecordedItems.push(item)
      }
    })
  }

  const contractBuckets = versionBuckets.filter((b) => b.kind === 'contract')
  const globalBuckets = versionBuckets.filter((b) => b.kind === 'global')
  const specialtyBuckets = versionBuckets.filter((b) => b.kind === 'specialty')

  const activeGlobalBuckets =
    sourceMode === 'empty' ? [] : globalBuckets.filter((b) => b.items.length > 0)
  const activeSpecialtyBuckets =
    sourceMode === 'empty' ? [] : specialtyBuckets.filter((b) => b.items.length > 0)

  const toGroup = (bucket: VersionBucket): AppliedRuleGroup => ({
    key: bucket.key,
    kind: bucket.kind,
    versionId: bucket.versionId,
    label: bucket.label,
    tagName: bucket.tagName,
    versionName: bucket.versionName,
    status: bucket.status,
    selectionMode: bucket.selectionMode,
    count: bucket.items.length,
    note: '',
    items: bucket.items,
  })

  const groups: AppliedRuleGroup[] = [
    ...activeGlobalBuckets.map(toGroup),
    ...activeSpecialtyBuckets.map(toGroup),
    ...contractBuckets.filter((b) => b.items.length > 0).map(toGroup),
  ]

  if (unrecordedItems.length > 0) {
    groups.push({
      key: UNRECORDED_GROUP_KEY,
      kind: 'unrecorded',
      versionId: '',
      label: UNRECORDED_GROUP_LABEL,
      tagName: '',
      versionName: '',
      status: '',
      selectionMode: '',
      count: unrecordedItems.length,
      note:
        sourceMode === 'results_fallback'
          ? '旧记录仅保留结果快照，规则版本与标准未完整记录，未按规则类型推断通用或专项。'
          : '快照未记录对应的规则版本信息，未按规则类型推断通用或专项。',
      items: unrecordedItems,
    })
  }

  const versionSummaries: AppliedRuleVersionSummary[] = [...globalBuckets, ...specialtyBuckets, ...contractBuckets]
    .filter((bucket) => {
      if (sourceMode === 'empty') return true
      if (bucket.kind === 'specialty' && bucket.selectionMode === 'explicit' && bucket.items.length === 0) {
        return false
      }
      return bucket.items.length > 0
    })
    .map((bucket) => ({
      versionId: bucket.versionId,
      kind: bucket.kind,
      label: bucket.label,
      tagName: bucket.tagName,
      versionName: bucket.versionName,
      status: bucket.status,
      selectionMode: bucket.selectionMode,
      count: bucket.items.length,
    }))

  const items = groups.flatMap((g) => g.items)
  const reviewGroups: string[] = []
  const seenReviewGroups = new Set<string>()
  for (const item of items) {
    if (item.reviewGroup && !seenReviewGroups.has(item.reviewGroup)) {
      seenReviewGroups.add(item.reviewGroup)
      reviewGroups.push(item.reviewGroup)
    }
  }
  const totalPoints = items.length
  const globalCount = activeGlobalBuckets.reduce((sum, b) => sum + b.items.length, 0)
  const specialtyGroupCount = activeSpecialtyBuckets.length
  const specialtyCount = activeSpecialtyBuckets.reduce((sum, b) => sum + b.items.length, 0)
  const unrecordedCount = unrecordedItems.length
  const pendingVerdictCount = items.filter((item) => item.verdict === null).length

  return {
    sourceMode,
    groups,
    items,
    reviewGroups,
    versionSummaries,
    totalPoints,
    globalCount,
    specialtyGroupCount,
    specialtyCount,
    contractCount: contractBuckets.reduce((sum, b) => sum + b.items.length, 0),
    unrecordedCount,
    pendingVerdictCount,
    hasUnrecordedVersions: unrecordedCount > 0,
    isResultsFallback: sourceMode === 'results_fallback',
    isPartialRerun,
    isCombined,
  }
}
