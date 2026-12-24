import type { ModelIssue } from '@/api/types'
import { formatDateTime, formatDurationMs } from './format'
import {
  LAYERED_DIAGNOSTIC_LABELS,
  SYNTHESIS_DIAGNOSTIC_LABELS,
  SYNTHESIS_FAILURE_CATEGORIES,
  SYNTHESIS_FAILURE_CATEGORY_LIST,
  SYNTHESIS_SECTION_ERROR_LABELS,
  formatSynthesisDiagnosticCode,
  formatSynthesisSectionError,
  resolveSynthesisFailureDiagnostic,
} from './synthesisDiagnostics'

export {
  LAYERED_DIAGNOSTIC_LABELS,
  SYNTHESIS_DIAGNOSTIC_LABELS,
  SYNTHESIS_FAILURE_CATEGORIES,
  SYNTHESIS_FAILURE_CATEGORY_LIST,
  SYNTHESIS_SECTION_ERROR_LABELS,
  formatSynthesisDiagnosticCode,
  formatSynthesisSectionError,
  resolveSynthesisFailureDiagnostic,
}

export const MODEL_STAGE_LABELS: Record<string, string> = {
  contract_rules: '合同条款提取',
  table_mapping: '表格结构与列含义核对',
  table_evidence: '评分逐项佐证核对',
  table_synthesis: '评分佐证综合复核',
  strict_review: '逐条原文核验',
  full_reading: '逐段事实核验',
  point_review: '审核点原文比对',
  fast_review: '历史初筛',
  reconcile: '跨材料综合核验',
  vision: '扫描页视觉识读',
  document_review: '单文档审核',
  doc_review: '单文档审核',
  test_model: '模型连接测试',
}

const NEXT_ACTION_LABELS: Record<string, string> = {
  without_json_mode: '移除 JSON 模式后重发',
  without_extra_params: '移除扩展参数后重发',
  shorter_reply: '要求精简后重发',
  check_split: '检查能否拆分条款',
  split_points: '拆分未完成的审核点补核',
  stop: '停止本次调用',
  exhausted: '无剩余重试次数',
}

const HTTP_ERROR_CATEGORY_LABELS: Record<string, string> = {
  context_length: '上下文长度超限',
  max_tokens_invalid: '输出上限无效或超限',
  unsupported_param: '不支持的请求参数',
  content_policy: '内容安全拦截',
  invalid_model: '模型标识无效',
  invalid_messages: '消息格式受限',
  request_too_large: '请求体过大',
  headers_too_large: '请求头或 Cookie 过大',
  malformed_json: '请求体格式异常',
  quota_or_billing: '额度或计费受限',
  auth_error: '鉴权或密钥异常',
  gateway_non_json: '网关非 JSON 拒绝',
  empty_error_body: '网关返回空错误',
}

export type DiagnosticCategoryKey =
  | 'explicit_unchecked'
  | 'unrecognized'
  | 'receipt_incomplete'
  | 'business_unfilled'

export interface DiagnosticStateGuideItem {
  key: DiagnosticCategoryKey
  label: string
  description: string
}

export const DIAGNOSTIC_STATE_GUIDE: readonly DiagnosticStateGuideItem[] = [
  {
    key: 'explicit_unchecked',
    label: '明确未勾选',
    description: '已识别为空选框（☐），不等同于未辨认、待核或回执故障',
  },
  {
    key: 'unrecognized',
    label: '未辨认',
    description: '视觉无法确认勾选状态，需人工对照原件核对，不按未勾选推定',
  },
  {
    key: 'receipt_incomplete',
    label: '回执不完整',
    description: '模型或解析返回的勾选或分组回执缺项、错位或校验未通过，不代表原件业务未填写',
  },
  {
    key: 'business_unfilled',
    label: '业务未填写',
    description: '表单或文本本身留空，属于原件内容现状，不是识读或回执故障',
  },
] as const

export const DIAGNOSTIC_CATEGORY_LABELS: Record<DiagnosticCategoryKey, string> = {
  explicit_unchecked: '明确未勾选',
  unrecognized: '未辨认',
  receipt_incomplete: '回执不完整',
  business_unfilled: '业务未填写',
}

export const GROUP_VALIDATION_LABELS: Record<string, string> = {
  // 既有分组校验子码（保持完全兼容）
  checks_group_invalid: '证据组回执无效',
  group_source_range: '原片号无效或越组',
  group_source_duplicate: '同一审核点重复引用原片',
  // ENGINE-1223 分组核验 11 项
  checks_group_fields: '证据组回执字段不完整或多余',
  checks_group_reason: '证据组回执缺少核验理由',
  checks_group_arrays: '证据组回执列表结构无效',
  checks_group_missing: '证据组回执遗漏待核组号',
  checks_group_duplicate: '证据组回执组号重复',
  checks_group_unknown: '证据组回执包含无效组号',
  checks_group_empty: '相关证据组缺少引用原片',
  checks_group_class: '证据组结论分类无效',
  checks_group_type: '证据组回执字段类型无效',
  checks_group_source: '证据组引用原片无效或越组',
  checks_group_repair: '证据组补核回执与原窗口不一致',
  // ENGINE-1223 全文阅读勾选 3 项
  reading_selection_missing: '全文阅读缺少勾选回执',
  reading_selection_count: '全文阅读勾选回执数量不符',
  reading_selection_state: '全文阅读勾选状态与原文不符',
  // ENGINE-1223 视觉复选框 5 项
  vision_checkbox_label: '视觉复选框选项标签不符',
  vision_checkbox_count: '视觉复选框数量不符',
  vision_checkbox_state: '视觉复选框勾选状态不一致',
  vision_checkbox_location: '视觉复选框位置未对齐',
  vision_checkbox_uncertain: '视觉复选框勾选状态未辨认',
  // 既有视觉复选框回执子码兼容
  vision_checkboxes_missing: '视觉模型未返回复选框清单',
  vision_checkboxes_mismatch: '视觉复选框清单与原文不一致',
}

export const DIAGNOSTIC_VALIDATION_LABELS: Record<string, string> = {
  ...GROUP_VALIDATION_LABELS,
  ...SYNTHESIS_SECTION_ERROR_LABELS,
}

export const ALL_DIAGNOSTIC_CODE_LABELS: Record<string, string> = {
  ...SYNTHESIS_DIAGNOSTIC_LABELS,
  ...GROUP_VALIDATION_LABELS,
}

const VALIDATION_CODE_CATEGORIES: Record<string, DiagnosticCategoryKey> = {
  checks_group_invalid: 'receipt_incomplete',
  group_source_range: 'receipt_incomplete',
  group_source_duplicate: 'receipt_incomplete',
  checks_group_fields: 'receipt_incomplete',
  checks_group_reason: 'receipt_incomplete',
  checks_group_arrays: 'receipt_incomplete',
  checks_group_missing: 'receipt_incomplete',
  checks_group_duplicate: 'receipt_incomplete',
  checks_group_unknown: 'receipt_incomplete',
  checks_group_empty: 'receipt_incomplete',
  checks_group_class: 'receipt_incomplete',
  checks_group_type: 'receipt_incomplete',
  checks_group_source: 'receipt_incomplete',
  checks_group_repair: 'receipt_incomplete',
  reading_selection_missing: 'receipt_incomplete',
  reading_selection_count: 'receipt_incomplete',
  reading_selection_state: 'receipt_incomplete',
  vision_checkbox_label: 'receipt_incomplete',
  vision_checkbox_count: 'receipt_incomplete',
  vision_checkbox_state: 'receipt_incomplete',
  vision_checkbox_location: 'receipt_incomplete',
  vision_checkbox_uncertain: 'unrecognized',
  vision_checkboxes_missing: 'receipt_incomplete',
  vision_checkboxes_mismatch: 'receipt_incomplete',
  checkbox_mismatch: 'receipt_incomplete',
  explicit_unchecked: 'explicit_unchecked',
  business_unfilled: 'business_unfilled',
}

const RETRY_REASON_LABELS: Record<string, string> = {
  ...GROUP_VALIDATION_LABELS,
  ...SYNTHESIS_SECTION_ERROR_LABELS,
  validation_failed: '校验失败',
  result_json: '结果非有效 JSON',
  missing_items: '缺少条款数组',
  checkbox_mismatch: '复选框校验未通过',
  citation_mismatch: '引文校验未通过',
  evidence_mismatch: '证据校验未通过',
  id_mismatch: '编号校验未通过',
  batch_mismatch: '批次校验未通过',
  duplicate: '返回重复项',
  timeout: '请求超时',
  stream_idle: '流式响应超时',
  stream_incomplete: '流式响应中断',
  stream_unfinished: '流式响应未结束',
  invalid_sse: '流式格式异常',
  stream_error: '流式返回错误',
  stream_mismatch: '流式数据异常',
  response_too_large: '响应体超限',
  rate_limited: '网关限流',
  gateway_timeout: '网关超时',
  gateway_error: '网关服务异常',
  http_rejected: '网关拒绝请求',
  payment_required: '网关额度或计费受限',
  stream_param_400: '扩展参数被拒',
  output_limit: '输出超长',
  empty_body: '网关返回空响应',
  empty_choices: '网关响应缺少候选结果',
  empty_content: '模型返回空内容',
  reasoning_only: '模型仅返回推理内容',
  dns_error: '域名解析失败',
  certificate_error: '证书校验失败',
  connection_refused: '网关连接被拒绝',
  connection_reset: '连接重置',
  unreachable: '网关网络不可达',
  unexpected_eof: '连接提前关闭',
  read_failed: '响应读取失败',
  transport_error: '网络传输异常',
}

export interface IssueDetailLines {
  requestMeta: string
  errorCategory: string
  validationCode: string
  diagnosticCategory: string
  retryOrigin: string
}

export function resolveDiagnosticCategory(
  issue: Pick<ModelIssue, 'validation_code' | 'reason' | 'retry_of_code' | 'retry_of_reason'>,
): DiagnosticCategoryKey | '' {
  for (const raw of [issue.validation_code, issue.reason, issue.retry_of_code, issue.retry_of_reason]) {
    const key = (raw ?? '').trim()
    if (key && VALIDATION_CODE_CATEGORIES[key]) {
      return VALIDATION_CODE_CATEGORIES[key]
    }
  }
  return ''
}

export function formatDiagnosticCategory(
  issue: Pick<ModelIssue, 'validation_code' | 'reason' | 'retry_of_code' | 'retry_of_reason'>,
): string {
  const category = resolveDiagnosticCategory(issue)
  return category ? `状态归类：${DIAGNOSTIC_CATEGORY_LABELS[category]}` : ''
}

export function formatIssueMessage(
  issue: Pick<ModelIssue, 'message' | 'validation_code' | 'reason'>,
): string {
  const msg = (issue.message ?? '').trim()
  if (msg) return msg
  const code = (issue.validation_code ?? '').trim()
  if (code && DIAGNOSTIC_VALIDATION_LABELS[code]) return DIAGNOSTIC_VALIDATION_LABELS[code]
  const reason = (issue.reason ?? '').trim()
  if (reason && RETRY_REASON_LABELS[reason]) return RETRY_REASON_LABELS[reason]
  return '单次模型调用异常'
}

export function isSelectionOrGroupDiagnostic(
  issue: Pick<ModelIssue, 'validation_code' | 'reason' | 'retry_of_code' | 'retry_of_reason'>,
): boolean {
  return Boolean(resolveDiagnosticCategory(issue))
}

export function formatModelStage(stage?: string | null): string {
  const key = (stage ?? '').trim()
  if (!key) return '模型调用'
  return MODEL_STAGE_LABELS[key] ?? key
}

export function formatIssueGroup(issue: Pick<ModelIssue, 'group' | 'groups' | 'part'>): string {
  if (!issue.group && !issue.groups) return ''
  const part = issue.part?.replaceAll('L', '左').replaceAll('R', '右') || ''
  return '第 ' + (issue.group ?? 0) + '/' + (issue.groups ?? 0) + ' 组' + (part ? ' · ' + part + '段' : '')
}

export function formatIssueTime(at?: string | null): string {
  const formatted = formatDateTime(at)
  return formatted === '—' ? formatted : formatted.slice(-8)
}

export function formatIssueTiming(issue: Pick<ModelIssue, 'duration_ms' | 'timeout_sec'>): string {
  const duration = formatDurationMs(issue.duration_ms)
  if (typeof issue.timeout_sec === 'number' && issue.timeout_sec > 0) {
    return `${duration} / ${issue.timeout_sec} 秒`
  }
  return duration
}

export function formatIssueDecision(issue: Pick<ModelIssue, 'reason' | 'next' | 'phase' | 'delay_ms'>): string {
  if (issue.reason === 'payment_required') return '已停止后续批次'
  if (issue.reason === 'other_group_failed') return '已取消'
  if (issue.next === 'stop' && issue.phase === 'read_body') return '已收到响应头，不重发'
  if (issue.next === 'stop' && issue.phase === 'validate') return '校验失败，不重发'
  if (issue.next === 'retry') return '计划 ' + formatDurationMs(issue.delay_ms) + ' 后重试'
  return NEXT_ACTION_LABELS[issue.next] ?? '停止本次调用'
}

export function formatApproxBytes(bytes?: number | null): string {
  if (typeof bytes !== 'number' || !Number.isFinite(bytes) || bytes <= 0) return ''
  if (bytes < 1024) return `${Math.round(bytes)} B`
  const kb = bytes / 1024
  if (kb < 1024) {
    const rounded = kb >= 10 ? Math.round(kb) : Number(kb.toFixed(1))
    return `约 ${rounded} KB`
  }
  const mb = kb / 1024
  return `约 ${Number(mb.toFixed(1))} MB`
}

export function formatHttpErrorCategory(category?: string | null, message?: string | null): string {
  const code = (category ?? '').trim()
  if (!code || code === 'unknown') return ''
  const label = HTTP_ERROR_CATEGORY_LABELS[code]
  if (!label) return `分类：${code}`
  if (message && message.includes(label)) return `分类：${code}`
  return `分类：${label}（${code}）`
}

function validationDescription(code?: string | null): string {
  const key = (code ?? '').trim()
  const label = DIAGNOSTIC_VALIDATION_LABELS[key]
  return label ? `${label} · ${key}` : key
}

export function formatRetryOrigin(reason?: string | null, code?: string | null): string {
  const key = (reason ?? '').trim()
  const sub = validationDescription(code)
  if (!key && !sub) return ''
  if (key === 'json_mode_400') return '上次请求返回 HTTP 400，本次已移除 JSON 模式'
  const label = key ? (RETRY_REASON_LABELS[key] ?? key) : '校验失败'
  return sub ? `因上次${label}重试（${sub}）` : `因上次${label}重试`
}

export function formatIssueDetailLines(issue: ModelIssue): IssueDetailLines {
  const metaParts: string[] = []
  if (typeof issue.stream === 'boolean') {
    metaParts.push(issue.stream ? '流式' : '非流式')
  }
  if (issue.json_mode === true) {
    metaParts.push('JSON 模式')
  }
  const size = formatApproxBytes(issue.request_bytes)
  if (size) {
    metaParts.push(size)
  }
  if (typeof issue.max_tokens === 'number' && issue.max_tokens > 0) {
    metaParts.push(`输出上限 ${issue.max_tokens}`)
  }
  const param = (issue.rejected_param ?? '').trim()
  if (param) {
    metaParts.push(`参数 ${param}`)
  }

  const validationCode = validationDescription(issue.validation_code)
  return {
    requestMeta: metaParts.join(' / '),
    errorCategory: formatHttpErrorCategory(issue.http_error_category, issue.message),
    validationCode: validationCode ? `校验子码：${validationCode}` : '',
    diagnosticCategory: formatDiagnosticCategory(issue),
    retryOrigin: formatRetryOrigin(issue.retry_of_reason, issue.retry_of_code),
  }
}

export function hasIssueDetailLines(lines: IssueDetailLines): boolean {
  return Boolean(
    lines.requestMeta ||
      lines.errorCategory ||
      lines.validationCode ||
      lines.diagnosticCategory ||
      lines.retryOrigin,
  )
}
