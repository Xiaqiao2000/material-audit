import type {
  AuditDetailResponse,
  AuditResultItem,
  CitationItem,
  SpecialFindingItem,
  VerdictType,
} from '@/api/types'
import { resolveFindingText } from '@/utils/findingBrief'
import { GROUP_VALIDATION_LABELS } from '@/utils/modelDiagnostics'
import {
  resolveSynthesisFailureDiagnostic,
  summarizeIncompleteCategories,
  type IncompleteCategorySummary,
  type SynthesisFailureCategoryKey,
} from '@/utils/synthesisDiagnostics'

export interface OverviewFileMeta {
  fileId: string
  uid: string
  name: string
  bucket: 'contract' | 'material'
  canonicalFullPath: string
}

export interface OverviewEvidenceFileGroup {
  fileId: string
  uid: string
  fileName: string
  fullPath: string
  isContract: boolean
  citations: CitationItem[]
}

export interface OverviewExtraReason {
  tag: string
  text: string
}

export interface OverviewIssueItem {
  uid: string
  source: 'result' | 'cross' | 'noncontract'
  pointId?: string
  code: string
  verdict: VerdictType | string
  severity?: string
  title: string
  rawTitle: string
  specialTags: Array<'cross' | 'noncontract'>
  textSource: string
  reason: string
  reasonDetail: string
  reasonNeedsExpand: boolean
  suggestion: string
  suggestionDetail: string
  suggestionNeedsExpand: boolean
  hasTextDisclosure: boolean
  contractBasis: string
  diagnosticCode?: string
  synthesisSectionError?: string
  synthesisProblem?: string
  extraReasons: OverviewExtraReason[]
  citations: CitationItem[]
  deliveryEvidenceGroups: OverviewEvidenceFileGroup[]
  contractEvidenceGroups: OverviewEvidenceFileGroup[]
  evidenceFileCount: number
  citationCount: number
}

export interface OverviewIncompleteItem {
  uid: string
  pointId?: string
  code: string
  title: string
  textSource: string
  reason: string
  reasonDetail: string
  reasonNeedsExpand: boolean
  suggestion: string
  suggestionDetail: string
  suggestionNeedsExpand: boolean
  hasTextDisclosure: boolean
  diagnosticCode?: string
  synthesisSectionError?: string
  synthesisSections?: number
  synthesisSectionsDone?: number
  failureCategory: SynthesisFailureCategoryKey
  failureCategoryLabel: string
  isSystemVerificationFailure: boolean
}

export interface OverviewCollapsedItem {
  uid: string
  pointId?: string
  code: string
  verdict: 'pass' | 'not_applicable'
  title: string
  rawTitle: string
  textSource: string
  reason: string
  reasonDetail: string
  reasonNeedsExpand: boolean
  hasTextDisclosure: boolean
  contractBasis: string
  citations: CitationItem[]
  deliveryEvidenceGroups: OverviewEvidenceFileGroup[]
  contractEvidenceGroups: OverviewEvidenceFileGroup[]
  evidenceFileCount: number
  citationCount: number
}

export interface OverviewPendingCounts {
  total: number
  fail: number
  missing: number
  doubt: number
  crossIndependent: number
  noncontractIndependent: number
}

export interface ReportOverviewModel {
  pendingIssues: OverviewIssueItem[]
  pendingCounts: OverviewPendingCounts
  incompleteItems: OverviewIncompleteItem[]
  incompleteSummary: IncompleteCategorySummary
  passedItems: OverviewCollapsedItem[]
  notApplicableItems: OverviewCollapsedItem[]
  collapsedItems: OverviewCollapsedItem[]
  totalResults: number
}

const PENDING_VERDICTS = new Set<string>(['fail', 'missing', 'doubt'])

const SEVERITY_RANK: Record<string, number> = {
  critical: 1,
  major: 2,
  normal: 3,
  info: 4,
}

export function sameOverviewCitation(a: CitationItem, b: CitationItem): boolean {
  return (
    a.snapshot_file_id === b.snapshot_file_id &&
    a.parse_version_id === b.parse_version_id &&
    a.segment_id === b.segment_id &&
    a.start === b.start &&
    a.end === b.end &&
    a.quote === b.quote
  )
}

export function mergeUniqueCitations(target: CitationItem[], incoming: CitationItem[]): CitationItem[] {
  for (const c of incoming) {
    if (!target.some((x) => sameOverviewCitation(x, c))) {
      target.push(c)
    }
  }
  return target
}

// Older special-finding projections omitted optional text fields. When a
// projection supplies a value, it must match its source record verbatim.
export function isSpecialMirror(item: SpecialFindingItem, source: SpecialFindingItem): boolean {
  if (item.point_id && item.point_id !== source.point_id) return false
  if (!item.reason || item.reason !== source.reason || item.title !== source.title) return false
  const optional = ['suggestion', 'reason_detail', 'suggestion_detail', 'text_source'] as const
  if (!optional.every(key => item[key] === undefined || item[key] === (source[key] ?? ''))) {
    return false
  }
  const refs = mergeUniqueCitations([], item.citations ?? [])
  const sourceRefs = mergeUniqueCitations([], source.citations ?? [])
  return refs.length === sourceRefs.length &&
    refs.every(ref => sourceRefs.some(candidate => sameOverviewCitation(ref, candidate)))
}

export function groupOverviewCitations(
  citations: CitationItem[],
  fileMetaById?: Map<string, OverviewFileMeta>,
  contractFileIds?: Set<string>,
): {
  deliveryEvidenceGroups: OverviewEvidenceFileGroup[]
  contractEvidenceGroups: OverviewEvidenceFileGroup[]
  evidenceFileCount: number
  citationCount: number
} {
  if (!citations.length) {
    return {
      deliveryEvidenceGroups: [],
      contractEvidenceGroups: [],
      evidenceFileCount: 0,
      citationCount: 0,
    }
  }

  const map = new Map<string, OverviewEvidenceFileGroup>()
  for (const c of citations) {
    const key = c.snapshot_file_id || c.archive_path || c.display_filename
    if (!key) continue
    let grp = map.get(key)
    if (!grp) {
      const meta =
        (c.snapshot_file_id ? fileMetaById?.get(c.snapshot_file_id) : undefined) ??
        fileMetaById?.get(key)
      const isContract = Boolean(
        meta?.bucket === 'contract' ||
          (c.snapshot_file_id && contractFileIds?.has(c.snapshot_file_id)) ||
          contractFileIds?.has(key),
      )
      const fileName =
        meta?.name || c.display_filename || c.archive_path || key
      const fullPath =
        meta?.canonicalFullPath || c.archive_path || c.display_filename || key
      grp = {
        fileId: c.snapshot_file_id || key,
        uid: meta?.uid || '',
        fileName,
        fullPath,
        isContract,
        citations: [],
      }
      map.set(key, grp)
    }
    grp.citations.push(c)
  }

  const deliveryEvidenceGroups: OverviewEvidenceFileGroup[] = []
  const contractEvidenceGroups: OverviewEvidenceFileGroup[] = []
  for (const grp of map.values()) {
    if (grp.isContract) {
      contractEvidenceGroups.push(grp)
    } else {
      deliveryEvidenceGroups.push(grp)
    }
  }

  return {
    deliveryEvidenceGroups,
    contractEvidenceGroups,
    evidenceFileCount: deliveryEvidenceGroups.length + contractEvidenceGroups.length,
    citationCount: citations.length,
  }
}

function issueSortRank(issue: OverviewIssueItem): number {
  if (issue.source === 'result') {
    if (issue.verdict === 'fail') return 1
    if (issue.verdict === 'missing') return 3
    if (issue.verdict === 'doubt') return 4
    return 6
  }
  if (issue.source === 'cross') return 2
  return 5
}

export function buildReportOverview(
  report: AuditDetailResponse | null | undefined,
  fileMetaById?: Map<string, OverviewFileMeta>,
  contractFileIds?: Set<string>,
): ReportOverviewModel {
  if (!report) {
    return {
      pendingIssues: [],
      pendingCounts: {
        total: 0,
        fail: 0,
        missing: 0,
        doubt: 0,
        crossIndependent: 0,
        noncontractIndependent: 0,
      },
      incompleteItems: [],
      incompleteSummary: {
        total: 0,
        hasSystemFailure: false,
        systemFailureCount: 0,
        materialIssueCount: 0,
        counts: [],
      },
      passedItems: [],
      notApplicableItems: [],
      collapsedItems: [],
      totalResults: 0,
    }
  }

  const results = report.results ?? []
  const allResultsByPointId = new Map<string, AuditResultItem>()
  for (const r of results) {
    const pid = (r.point_id ?? '').trim()
    if (pid) allResultsByPointId.set(pid, r)
  }

  const pendingWithOrder: Array<{ issue: OverviewIssueItem; record: SpecialFindingItem; order: number }> = []
  const incompleteItems: OverviewIncompleteItem[] = []
  const passedItems: OverviewCollapsedItem[] = []
  const notApplicableItems: OverviewCollapsedItem[] = []

  let orderCounter = 0

  results.forEach((r, idx) => {
    const pid = (r.point_id ?? '').trim()
    const code = r.code || pid || `P-${idx + 1}`
    const title = r.title || code
    const resolved = resolveFindingText(r)

    if (PENDING_VERDICTS.has(r.verdict)) {
      const citations = mergeUniqueCitations([], r.citations ?? [])
      const issue: OverviewIssueItem = {
        uid: pid ? `point:${pid}` : `result:${idx}`,
        source: 'result',
        pointId: pid || undefined,
        code,
        verdict: r.verdict,
        severity: r.severity,
        title,
        rawTitle: r.title ?? '',
        specialTags: [],
        textSource: resolved.textSource,
        reason: resolved.reason,
        reasonDetail: resolved.reasonDetail,
        reasonNeedsExpand: resolved.reasonNeedsExpand,
        suggestion: resolved.suggestion,
        suggestionDetail: resolved.suggestionDetail,
        suggestionNeedsExpand: resolved.suggestionNeedsExpand,
        hasTextDisclosure: resolved.hasTextDisclosure,
        contractBasis: r.contract_basis ?? '',
        diagnosticCode: r.diagnostic_code,
        synthesisSectionError: r.synthesis_section_error,
        synthesisProblem: r.synthesis_incomplete
          ? resolveSynthesisFailureDiagnostic(r, GROUP_VALIDATION_LABELS).sectionErrorLabel || '请查看逐点明细'
          : undefined,
        extraReasons: [],
        citations,
        deliveryEvidenceGroups: [],
        contractEvidenceGroups: [],
        evidenceFileCount: 0,
        citationCount: 0,
      }
      pendingWithOrder.push({ issue, record: r, order: orderCounter++ })
      return
    }

    if (r.verdict === 'incomplete') {
      const diag = resolveSynthesisFailureDiagnostic(
        {
          diagnostic_code: r.diagnostic_code,
          synthesis_section_error: r.synthesis_section_error,
        },
        GROUP_VALIDATION_LABELS,
      )
      incompleteItems.push({
        uid: pid ? `incomplete:${pid}` : `incomplete:${idx}`,
        pointId: pid || undefined,
        code,
        title,
        textSource: resolved.textSource,
        reason: resolved.reason,
        reasonDetail: resolved.reasonDetail,
        reasonNeedsExpand: resolved.reasonNeedsExpand,
        suggestion: resolved.suggestion,
        suggestionDetail: resolved.suggestionDetail,
        suggestionNeedsExpand: resolved.suggestionNeedsExpand,
        hasTextDisclosure: resolved.hasTextDisclosure,
        diagnosticCode: r.diagnostic_code,
        synthesisSectionError: r.synthesis_section_error,
        synthesisSections: r.synthesis_sections,
        synthesisSectionsDone: r.synthesis_sections_done,
        failureCategory: diag.category.key,
        failureCategoryLabel: diag.category.label,
        isSystemVerificationFailure: diag.isSystemFailure,
      })
      return
    }

    if (r.verdict === 'pass' || r.verdict === 'not_applicable') {
      const citations = mergeUniqueCitations([], r.citations ?? [])
      const grouped = groupOverviewCitations(citations, fileMetaById, contractFileIds)
      const item: OverviewCollapsedItem = {
        uid: pid ? `collapsed:${pid}` : `collapsed:${r.verdict}:${idx}`,
        pointId: pid || undefined,
        code,
        verdict: r.verdict,
        title,
        rawTitle: r.title ?? '',
        textSource: resolved.textSource,
        reason: resolved.reason,
        reasonDetail: resolved.reasonDetail,
        reasonNeedsExpand: resolved.reasonNeedsExpand,
        hasTextDisclosure: resolved.hasTextDisclosure,
        contractBasis: r.contract_basis ?? '',
        citations,
        ...grouped,
      }
      if (r.verdict === 'pass') {
        passedItems.push(item)
      } else {
        notApplicableItems.push(item)
      }
    }
  })

  const absorbSpecialList = (
    list: SpecialFindingItem[] | undefined,
    kind: 'cross' | 'noncontract',
  ) => {
    const tagLabel = kind === 'cross' ? '跨材料矛盾' : '合同范围外'

    ;(list ?? []).forEach((item, idx) => {
      const pid = (item.point_id ?? '').trim()
      const mirror = pendingWithOrder.find(entry => isSpecialMirror(item, entry.record))
      if (mirror) {
        if (!mirror.issue.specialTags.includes(kind)) mirror.issue.specialTags.push(kind)
        return
      }

      const linkedResult = pid ? allResultsByPointId.get(pid) : undefined
      const sameFinding = Boolean(linkedResult && isSpecialMirror(item, linkedResult))
      const effectiveVerdict = sameFinding && linkedResult ? linkedResult.verdict : ''
      const code =
        linkedResult?.code ||
        pid ||
        (kind === 'cross' ? `CROSS-${idx + 1}` : `EXTRA-${idx + 1}`)

      // Standalone/independent special findings display ONLY their own exact fields —
      // never substitute or fabricate problem/action text from another record.
      const resolved = resolveFindingText({ ...item, verdict: effectiveVerdict })

      const citations = mergeUniqueCitations([], item.citations ?? [])
      const created: OverviewIssueItem = {
        uid: `${kind}:${idx}`,
        source: kind,
        pointId: pid || undefined,
        code,
        verdict: effectiveVerdict,
        severity: linkedResult?.severity,
        title: item.title || (sameFinding ? linkedResult?.title : '') || tagLabel,
        rawTitle: item.title ?? '',
        specialTags: [kind],
        textSource: resolved.textSource,
        reason: resolved.reason,
        reasonDetail: resolved.reasonDetail,
        reasonNeedsExpand: resolved.reasonNeedsExpand,
        suggestion: resolved.suggestion,
        suggestionDetail: resolved.suggestionDetail,
        suggestionNeedsExpand: resolved.suggestionNeedsExpand,
        hasTextDisclosure: resolved.hasTextDisclosure,
        contractBasis: linkedResult?.contract_basis ?? '',
        extraReasons: [],
        citations,
        deliveryEvidenceGroups: [],
        contractEvidenceGroups: [],
        evidenceFileCount: 0,
        citationCount: 0,
      }
      pendingWithOrder.push({ issue: created, record: item, order: orderCounter++ })
    })
  }

  absorbSpecialList(report.cross_findings, 'cross')
  absorbSpecialList(report.non_contract_items, 'noncontract')

  for (const entry of pendingWithOrder) {
    const grouped = groupOverviewCitations(entry.issue.citations, fileMetaById, contractFileIds)
    entry.issue.deliveryEvidenceGroups = grouped.deliveryEvidenceGroups
    entry.issue.contractEvidenceGroups = grouped.contractEvidenceGroups
    entry.issue.evidenceFileCount = grouped.evidenceFileCount
    entry.issue.citationCount = grouped.citationCount
  }

  pendingWithOrder.sort((a, b) => {
    const rankDiff = issueSortRank(a.issue) - issueSortRank(b.issue)
    if (rankDiff !== 0) return rankDiff
    const sevA = SEVERITY_RANK[a.issue.severity ?? ''] ?? 5
    const sevB = SEVERITY_RANK[b.issue.severity ?? ''] ?? 5
    if (sevA !== sevB) return sevA - sevB
    return a.order - b.order
  })

  const pendingIssues = pendingWithOrder.map((x) => x.issue)

  const pendingCounts: OverviewPendingCounts = {
    total: pendingIssues.length,
    fail: pendingIssues.filter((i) => i.source === 'result' && i.verdict === 'fail').length,
    missing: pendingIssues.filter((i) => i.source === 'result' && i.verdict === 'missing').length,
    doubt: pendingIssues.filter((i) => i.source === 'result' && i.verdict === 'doubt').length,
    crossIndependent: pendingIssues.filter((i) => i.source === 'cross').length,
    noncontractIndependent: pendingIssues.filter((i) => i.source === 'noncontract').length,
  }

  const incompleteSummary = summarizeIncompleteCategories(
    incompleteItems,
    GROUP_VALIDATION_LABELS,
  )

  return {
    pendingIssues,
    pendingCounts,
    incompleteItems,
    incompleteSummary,
    passedItems,
    notApplicableItems,
    collapsedItems: [...passedItems, ...notApplicableItems],
    totalResults: results.length,
  }
}
