export type SynthesisFailureCategoryKey =
  | 'material_issue'
  | 'facts_too_long'
  | 'evidence_too_large'
  | 'section_failed'
  | 'incomplete'

export interface SynthesisFailureCategoryMeta {
  key: SynthesisFailureCategoryKey
  label: string
  shortHint: string
  description: string
  isSystemFailure: boolean
}

export interface ResolvedSynthesisDiagnostic {
  diagnosticCode: string
  diagnosticLabel: string
  sectionErrorCode: string
  sectionErrorLabel: string
  distinctSectionErrorLabel: string
  category: SynthesisFailureCategoryMeta
  isSystemFailure: boolean
}

export interface SynthesisFailureCategoryCount {
  category: SynthesisFailureCategoryMeta
  count: number
}

export interface IncompleteCategorySummary {
  total: number
  hasSystemFailure: boolean
  systemFailureCount: number
  materialIssueCount: number
  counts: SynthesisFailureCategoryCount[]
}

export const SYSTEM_VERIFICATION_FAILURE_NOTICE =
  '系统核验失败或尚未核完，不代表材料本身不通过，也不代表已确认无问题。'

export const SYNTHESIS_FAILURE_CATEGORIES: Record<
  SynthesisFailureCategoryKey,
  SynthesisFailureCategoryMeta
> = {
  material_issue: {
    key: 'material_issue',
    label: '材料问题',
    shortHint: '材料缺失、不可读或缺少合同/跨材料依据',
    description:
      '材料本身缺失、未取得可读正文或缺少合同/跨材料依据，请对照原件核对或补充材料。',
    isSystemFailure: false,
  },
  facts_too_long: {
    key: 'facts_too_long',
    label: '说明超长',
    shortHint: '分段说明或模型单次输出超限（系统核验失败）',
    description:
      '分段事实说明或模型单次输出超出上限导致综合未完成，属于系统核验失败，不代表材料本身不通过。',
    isSystemFailure: true,
  },
  evidence_too_large: {
    key: 'evidence_too_large',
    label: '证据超限',
    shortHint: '单条/单段/终审证据超出模型容量（系统核验失败）',
    description:
      '单条完整证据、单段或终审汇总证据超出模型上下文容量上限，属于系统核验失败，不代表材料本身不通过。',
    isSystemFailure: true,
  },
  section_failed: {
    key: 'section_failed',
    label: '分段失败',
    shortHint: '分段核验、证据收齐或回执校验异常（系统核验失败）',
    description:
      '分段核验、证据收齐或综合回执格式校验未通过，属于系统核验失败，不代表材料本身不通过。',
    isSystemFailure: true,
  },
  incomplete: {
    key: 'incomplete',
    label: '未核完',
    shortHint: '核验中断、超时或尚未完成（尚未核完）',
    description:
      '核验流程尚未核完或中途超时中断，属于系统核验未完成，不代表材料本身不通过，也不代表已确认无问题。',
    isSystemFailure: true,
  },
}

export const SYNTHESIS_FAILURE_CATEGORY_LIST: readonly SynthesisFailureCategoryMeta[] = [
  SYNTHESIS_FAILURE_CATEGORIES.material_issue,
  SYNTHESIS_FAILURE_CATEGORIES.facts_too_long,
  SYNTHESIS_FAILURE_CATEGORIES.evidence_too_large,
  SYNTHESIS_FAILURE_CATEGORIES.section_failed,
  SYNTHESIS_FAILURE_CATEGORIES.incomplete,
] as const

/** LAYER-1223 new layered synthesis diagnostic codes */
export const LAYERED_DIAGNOSTIC_LABELS: Record<string, string> = {
  layered_evidence_incomplete: '证据未核齐',
  layered_final_invalid: '综合回执无效',
  layered_context_too_small: '单条完整证据超限',
}

/** LAYER-1223 & segmented synthesis `synthesis_section_error` subcodes */
export const SYNTHESIS_SECTION_ERROR_LABELS: Record<string, string> = {
  section_facts_long: '分段说明超长',
  section_schema_invalid: '分段返回格式异常',
  section_array_invalid: '分段原片列表格式异常',
  section_facts_empty: '分段事实说明缺失',
  section_id_mismatch: '分段回执编号不匹配',
  section_no_key: '分段未标出关键原文',
  section_number_mismatch: '分段序号不符',
  section_point_mismatch: '分段审核点不符',
  section_slot_invalid: '分段原片编号异常',
  section_slot_value: '分段原片分类异常',
  section_source_invalid: '分段原文定位无效',
  section_unit_duplicate: '分段原片重复',
  section_unit_range: '分段原片越界',
  section_unit_unchecked: '分段原片未核实',
  section_units_missing: '分段缺少原片回执',
  section_receipt_invalid: '分段核验回执无效',
  section_context_too_small: '单段证据超出模型容量',
  section_final_too_large: '终审证据超出模型容量',
  ...LAYERED_DIAGNOSTIC_LABELS,
}

/** Shared report-level diagnostic code -> Chinese label map */
export const SYNTHESIS_DIAGNOSTIC_LABELS: Record<string, string> = {
  ...SYNTHESIS_SECTION_ERROR_LABELS,
  group_context_incomplete: '同组原文未全部附入综合',
  unresolved_group_evidence: '同组疑点未消除',
  batch_disagreement: '分批判断不一致',
  strict_incomplete: '核验未完成',
  fast_review_incomplete: '初筛未完成',
  contract_unreadable: '合同未取得可读正文',
  no_contract: '无合同依据',
  missing_contract_basis: '缺少合同条款依据',
  unreadable_material: '部分原件需人工核对',
  unknown_source: '引文编号与本次原文不符',
  context_too_small: '综合输入超出模型容量',
  contract_required: '缺少必需的合同依据',
  reconciliation_error: '综合核验请求未完成',
  insufficient_cross_evidence: '跨材料证据不足两份',
  invalid_citation: '引文定位校验未通过',
  citation_mismatch: '引文与原文不匹配',
  quote_mismatch: '模型引文与原文不符',
  invalid_result: '模型返回内容不完整',
  synthesis_id_mismatch: '综合回执编号不匹配',
  citation_out_of_range: '引文范围越界',
  missing_citation: '缺少有效原文引文',
  output_limit: '模型输出超长',
  max_tokens_invalid: '输出上限无效或超限',
  response_too_large: '响应体超限',
  context_length: '上下文长度超限',
  request_too_large: '请求体过大',
  model_error: '模型调用异常',
  model_timeout: '模型响应超时',
  timeout: '请求超时',
  invalid_json: '模型返回格式异常',
  cancelled: '任务已取消',
  interrupted: '服务中断未完成',
  unverified: '尚未完成核验',
}

const CODE_TO_FAILURE_CATEGORY: Record<string, SynthesisFailureCategoryKey> = {
  // 1. 材料问题
  contract_unreadable: 'material_issue',
  contract_required: 'material_issue',
  context_too_small: 'evidence_too_large',
  unknown_source: 'section_failed',
  reconciliation_error: 'incomplete',
  no_contract: 'material_issue',
  missing_contract_basis: 'material_issue',
  unreadable_material: 'material_issue',
  insufficient_cross_evidence: 'material_issue',
  // 2. 说明超长
  section_facts_long: 'facts_too_long',
  output_limit: 'facts_too_long',
  max_tokens_invalid: 'facts_too_long',
  response_too_large: 'facts_too_long',
  // 3. 证据超限
  layered_context_too_small: 'evidence_too_large',
  section_context_too_small: 'evidence_too_large',
  section_final_too_large: 'evidence_too_large',
  context_length: 'evidence_too_large',
  request_too_large: 'evidence_too_large',
  // 4. 分段失败
  section_receipt_invalid: 'section_failed',
  section_schema_invalid: 'section_failed',
  layered_final_invalid: 'section_failed',
  layered_evidence_incomplete: 'section_failed',
  group_context_incomplete: 'section_failed',
  unresolved_group_evidence: 'section_failed',
  invalid_json: 'section_failed',
  invalid_citation: 'section_failed',
  citation_mismatch: 'section_failed',
  quote_mismatch: 'section_failed',
  invalid_result: 'section_failed',
  synthesis_id_mismatch: 'section_failed',
  citation_out_of_range: 'section_failed',
  missing_citation: 'section_failed',
  checkbox_mismatch: 'section_failed',
  // 5. 未核完
  strict_incomplete: 'incomplete',
  fast_review_incomplete: 'incomplete',
  unverified: 'incomplete',
  cancelled: 'incomplete',
  interrupted: 'incomplete',
  model_timeout: 'incomplete',
  model_error: 'incomplete',
  timeout: 'incomplete',
  batch_disagreement: 'incomplete',
}

function normalizeCode(raw?: string | null): string {
  return (raw ?? '').trim().toLowerCase()
}

export function classifyDiagnosticCode(
  code?: string | null,
): SynthesisFailureCategoryKey | null {
  const key = normalizeCode(code)
  if (!key) return null
  if (CODE_TO_FAILURE_CATEGORY[key]) {
    return CODE_TO_FAILURE_CATEGORY[key]
  }
  if (
    Object.prototype.hasOwnProperty.call(SYNTHESIS_SECTION_ERROR_LABELS, key) ||
    key.startsWith('checks_group_') ||
    key.startsWith('group_source_') ||
    key.startsWith('reading_selection_') ||
    key.startsWith('vision_checkbox')
  ) {
    return 'section_failed'
  }
  return null
}

function formatCodeWithMaps(
  raw: string | null | undefined,
  primaryMap: Record<string, string>,
  extraLabels?: Record<string, string>,
): string {
  const trimmed = (raw ?? '').trim()
  if (!trimmed) return ''
  const lower = trimmed.toLowerCase()
  const mapped = primaryMap[lower] ?? extraLabels?.[lower]
  if (mapped) return mapped
  if (/^[a-z0-9_:-]+$/i.test(trimmed)) return ''
  return trimmed
}

export function formatSynthesisDiagnosticCode(
  code?: string | null,
  extraLabels?: Record<string, string>,
): string {
  return formatCodeWithMaps(code, SYNTHESIS_DIAGNOSTIC_LABELS, extraLabels)
}

export function formatSynthesisSectionError(
  code?: string | null,
  extraLabels?: Record<string, string>,
): string {
  return formatCodeWithMaps(code, SYNTHESIS_DIAGNOSTIC_LABELS, extraLabels)
}

function pickSpecificCategory(
  diagCategory: SynthesisFailureCategoryKey | null,
  sectionCategory: SynthesisFailureCategoryKey | null,
): SynthesisFailureCategoryKey {
  // Specific root causes from synthesis_section_error (e.g. section_facts_long under
  // layered_evidence_incomplete) take precedence over generic section failure.
  if (
    sectionCategory === 'facts_too_long' ||
    sectionCategory === 'evidence_too_large' ||
    sectionCategory === 'material_issue'
  ) {
    return sectionCategory
  }
  if (
    diagCategory === 'material_issue' ||
    diagCategory === 'facts_too_long' ||
    diagCategory === 'evidence_too_large'
  ) {
    return diagCategory
  }
  if (sectionCategory === 'section_failed') return 'section_failed'
  if (diagCategory === 'section_failed') return 'section_failed'
  return sectionCategory ?? diagCategory ?? 'incomplete'
}

export function resolveSynthesisFailureDiagnostic(
  input: {
    diagnostic_code?: string | null
    synthesis_section_error?: string | null
    synthesis_incomplete?: boolean
  },
  extraLabels?: Record<string, string>,
): ResolvedSynthesisDiagnostic {
  const diagnosticCode = (input.diagnostic_code ?? '').trim()
  const sectionErrorCode = (input.synthesis_section_error ?? '').trim()
  const diagnosticLabel = formatSynthesisDiagnosticCode(diagnosticCode, extraLabels)
  const sectionErrorLabel = formatSynthesisSectionError(sectionErrorCode, extraLabels)
  const distinctSectionErrorLabel =
    sectionErrorLabel && sectionErrorLabel !== diagnosticLabel ? sectionErrorLabel : ''

  const primary = classifyDiagnosticCode(diagnosticCode)
  const secondary = classifyDiagnosticCode(sectionErrorCode)
  // A local material issue can coexist with a failed synthesis. The
  // secondary code describes the unfinished work, not the local verdict.
  const categoryKey = input.synthesis_incomplete && primary === 'material_issue'
    ? secondary ?? 'incomplete'
    : pickSpecificCategory(primary, secondary)
  const category = SYNTHESIS_FAILURE_CATEGORIES[categoryKey]

  return {
    diagnosticCode,
    diagnosticLabel,
    sectionErrorCode,
    sectionErrorLabel,
    distinctSectionErrorLabel,
    category,
    isSystemFailure: category.isSystemFailure,
  }
}

export function summarizeIncompleteCategories(
  items: ReadonlyArray<{
    diagnosticCode?: string | null
    synthesisSectionError?: string | null
  }>,
  extraLabels?: Record<string, string>,
): IncompleteCategorySummary {
  const counter = new Map<SynthesisFailureCategoryKey, number>()
  let systemFailureCount = 0
  let materialIssueCount = 0

  for (const item of items) {
    const resolved = resolveSynthesisFailureDiagnostic(
      {
        diagnostic_code: item.diagnosticCode,
        synthesis_section_error: item.synthesisSectionError,
      },
      extraLabels,
    )
    counter.set(resolved.category.key, (counter.get(resolved.category.key) ?? 0) + 1)
    if (resolved.isSystemFailure) {
      systemFailureCount += 1
    } else {
      materialIssueCount += 1
    }
  }

  const counts: SynthesisFailureCategoryCount[] = []
  for (const meta of SYNTHESIS_FAILURE_CATEGORY_LIST) {
    const count = counter.get(meta.key) ?? 0
    if (count > 0) {
      counts.push({ category: meta, count })
    }
  }

  return {
    total: items.length,
    hasSystemFailure: systemFailureCount > 0,
    systemFailureCount,
    materialIssueCount,
    counts,
  }
}
