import type { ActorRef } from '@/api/types'

export function formatActorLabel(actor: ActorRef | null | undefined): string {
  if (!actor || typeof actor !== 'object') return ''
  const display = typeof actor.display_name === 'string' ? actor.display_name.trim() : ''
  if (display) return display
  const username = typeof actor.username === 'string' ? actor.username.trim() : ''
  return username
}

export function formatActorTitle(actor: ActorRef | null | undefined): string {
  if (!actor || typeof actor !== 'object') return ''
  const display = typeof actor.display_name === 'string' ? actor.display_name.trim() : ''
  const username = typeof actor.username === 'string' ? actor.username.trim() : ''
  if (display && username && display !== username) {
    return `${display} (${username})`
  }
  return display || username
}

export function formatDateTime(value: string | null | undefined): string {
  if (!value) return '—'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`
}

export function formatFileSize(bytes: number | null | undefined): string {
  if (bytes == null || bytes < 0) return '—'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
}

export function formatDurationMs(ms: number | null | undefined): string {
  if (ms == null || ms < 0) return '—'
  if (ms < 1000) return `${ms} ms`
  const sec = ms / 1000
  if (sec < 60) return `${sec.toFixed(1)} 秒`
  const min = Math.floor(sec / 60)
  const rem = Math.round(sec % 60)
  return `${min} 分 ${rem} 秒`
}

/**
 * Splits a segment text by Unicode code-point offsets [start, end)
 * as specified in docs/api-contract.md. Falls back to exact quote match if needed.
 */
export function splitByCodePointHighlight(
  text: string,
  start?: number | null,
  end?: number | null,
  quote?: string | null,
): { before: string; match: string; after: string } {
  const chars = Array.from(text)
  if (
    typeof start === 'number' &&
    typeof end === 'number' &&
    start >= 0 &&
    end > start &&
    end <= chars.length
  ) {
    return {
      before: chars.slice(0, start).join(''),
      match: chars.slice(start, end).join(''),
      after: chars.slice(end).join(''),
    }
  }
  if (quote) {
    const idx = text.indexOf(quote)
    if (idx >= 0) {
      return {
        before: text.slice(0, idx),
        match: text.slice(idx, idx + quote.length),
        after: text.slice(idx + quote.length),
      }
    }
  }
  return { before: text, match: '', after: '' }
}

export const TERMINAL_TASK_STATUSES = new Set([
  'completed',
  'partial_success',
  'failed',
  'cancelled',
  'interrupted',
])

export function isTerminalTaskStatus(status: string | undefined | null): boolean {
  return Boolean(status && TERMINAL_TASK_STATUSES.has(status))
}

export const TASK_STATUS_META: Record<
  string,
  { label: string; tagType: 'info' | 'primary' | 'success' | 'warning' | 'danger' }
> = {
  queued: { label: '排队中', tagType: 'info' },
  running: { label: '进行中', tagType: 'primary' },
  completed: { label: '已完成', tagType: 'success' },
  partial_success: { label: '部分成功', tagType: 'warning' },
  failed: { label: '失败', tagType: 'danger' },
  cancelled: { label: '已取消', tagType: 'info' },
  interrupted: { label: '已中断', tagType: 'danger' },
}

export const PARSE_STATUS_META: Record<
  string,
  { label: string; tagType: 'info' | 'primary' | 'success' | 'warning' | 'danger' }
> = {
  queued: { label: '排队中', tagType: 'info' },
  parsing: { label: '解析中', tagType: 'primary' },
  parsed: { label: '已解析', tagType: 'success' },
  parsed_with_warning: { label: '含警告', tagType: 'warning' },
  raw_only: { label: '仅原件', tagType: 'info' },
  failed: { label: '失败', tagType: 'danger' },
}

export const VERDICT_META: Record<
  string,
  { label: string; tagType: 'info' | 'primary' | 'success' | 'warning' | 'danger' }
> = {
  pass: { label: '通过', tagType: 'success' },
  fail: { label: '不符', tagType: 'danger' },
  missing: { label: '缺项', tagType: 'warning' },
  doubt: { label: '证据不足', tagType: 'primary' },
  not_applicable: { label: '不适用', tagType: 'info' },
  incomplete: { label: '核验未完成', tagType: 'info' },
}

export const SEVERITY_META: Record<
  string,
  { label: string; tagType: 'info' | 'warning' | 'danger' }
> = {
  critical: { label: '致命', tagType: 'danger' },
  major: { label: '重大', tagType: 'warning' },
  normal: { label: '一般', tagType: 'info' },
  info: { label: '提示', tagType: 'info' },
  致命: { label: '致命', tagType: 'danger' },
  重大: { label: '重大', tagType: 'warning' },
  一般: { label: '一般', tagType: 'info' },
  提示: { label: '提示', tagType: 'info' },
}

export const SEVERITY_OPTIONS = [
  { value: 'critical', label: '致命 (critical)' },
  { value: 'major', label: '重大 (major)' },
  { value: 'normal', label: '一般 (normal)' },
  { value: 'info', label: '提示 (info)' },
]

export const VERSION_STATUS_META: Record<
  string,
  { label: string; tagType: 'info' | 'primary' | 'success' | 'warning' | 'danger' }
> = {
  draft: { label: '草稿', tagType: 'warning' },
  published: { label: '已发布', tagType: 'success' },
  archived: { label: '历史归档', tagType: 'info' },
  disabled: { label: '已停用', tagType: 'danger' },
}

export const RECORD_TYPE_LABEL: Record<string, string> = {
  upload: '材料上传',
  reparse: '重新解析',
  audit: '完整审核',
  reaudit: '资料复审',
  retry: '局部重跑',
  change: '业务变更',
  doc_review: '文档提示词审核',
  contract_rules: '合同规则比对',
}

export const MATERIAL_PURPOSE_OPTIONS = [
  { value: 'contract', label: '合同主文' },
  { value: 'supplement', label: '补充协议 / 合同附件' },
  { value: 'delivery', label: '验收材料' },
  { value: 'service_summary', label: '服务总结报告' },
  { value: 'inspection_report', label: '巡检报告' },
  { value: 'service_checklist', label: '服务内容清单' },
  { value: 'evaluation_form', label: '评价 / 签字表' },
  { value: 'ticket_ledger', label: '工单 / 问题台账' },
  { value: 'meeting_minutes', label: '会议纪要' },
  { value: 'technical_doc', label: '技术资料 / 手册' },
]

export function materialPurposeLabel(purpose: string | null | undefined): string {
  if (!purpose) return '未分类'
  return MATERIAL_PURPOSE_OPTIONS.find((o) => o.value === purpose)?.label ?? purpose
}

export function isContractPurpose(purpose: string | null | undefined): boolean {
  return purpose === 'contract' || purpose === 'supplement'
}

export const AUDIT_METHOD_META: Record<
  string,
  { label: string; tagType: 'info' | 'primary' | 'success' | 'warning' }
> = {
  rule: { label: '规则校验', tagType: 'success' },
  ai: { label: 'AI 核验', tagType: 'primary' },
  unverified: { label: '未核验', tagType: 'info' },
}

export function formatAuditMethod(method: string | null | undefined): {
  label: string
  tagType: 'info' | 'primary' | 'success' | 'warning'
} {
  if (!method) return { label: '未核验', tagType: 'info' }
  return AUDIT_METHOD_META[method] ?? { label: method, tagType: 'info' }
}

export const PARSE_SOURCE_LABEL: Record<string, string> = {
  native: '原文提取',
  ocr: 'OCR 识别',
  vlm: 'VLM 视觉识别',
}

export function formatParseSource(source: string | null | undefined): string {
  if (!source) return '原文'
  return PARSE_SOURCE_LABEL[source] ?? source
}

export const RECORD_ACTION_META: Record<
  string,
  { label: string; tagType: 'info' | 'primary' | 'success' | 'warning' | 'danger' }
> = {
  created: { label: '新增入库', tagType: 'success' },
  reused: { label: '复用已有', tagType: 'info' },
  revised: { label: '新修订版', tagType: 'primary' },
  failed: { label: '失败', tagType: 'danger' },
}

export const ARCHIVE_FILENAME_RE = /\.(?:zip|rar|7z|tar\.gz|tgz|tar|gz)$/i

export function isArchiveFilename(name: string | null | undefined): boolean {
  if (!name) return false
  return ARCHIVE_FILENAME_RE.test(name.trim())
}

const PLAIN_TEXT_EXT_RE = /\.(?:txt|md|markdown|log)$/i
const SPREADSHEET_EXT_RE = /\.(?:xlsx|xls|csv|tsv|ods)$/i
const PLAIN_TEXT_LOCATOR_TYPES = new Set([
  'line',
  'lines',
  'paragraph',
  'para',
  'page',
  'text',
  'plain_text',
  'markdown',
  'heading',
  'section',
])
const TABLE_HEADER_LOCATOR_TYPES = new Set([
  'table_header',
  'sheet_header',
  'header_row',
  'column_header',
])
const TABLE_LOCATOR_TYPES = new Set([
  'table',
  'table_row',
  'table_cell',
  'sheet',
  'sheet_row',
  'sheet_cell',
  'cell',
  'row',
  'xlsx',
  'xls',
  'csv',
])

export interface CitationHeaderCheckInput {
  display_filename?: string | null
  archive_path?: string | null
  locator_type?: string | null
  locator_label?: string | null
  locator_meta?: Record<string, unknown> | null
}

/**
 * Only flag a citation as "table header only" when there is explicit table/spreadsheet
 * evidence AND the citation points strictly to a header / row 1.
 * Plain text / Markdown line 1 ("第 1 行") must NEVER be misreported as a table header.
 */
export function isTableHeaderOnlyCitation(c: CitationHeaderCheckInput | null | undefined): boolean {
  if (!c) return false
  const meta = c.locator_meta
  if (meta && typeof meta === 'object') {
    if (
      meta.is_header === true ||
      meta.header_only === true ||
      meta.is_table_header === true ||
      meta.row_type === 'header'
    ) {
      return true
    }
    if (
      meta.is_header === false ||
      meta.header_only === false ||
      meta.is_table_header === false ||
      (typeof meta.row_type === 'string' && meta.row_type && meta.row_type !== 'header')
    ) {
      return false
    }
  }

  const locType = (c.locator_type ?? '').trim().toLowerCase()
  if (TABLE_HEADER_LOCATOR_TYPES.has(locType)) return true

  const fileRef = ((c.archive_path || c.display_filename) ?? '').trim()
  if (PLAIN_TEXT_EXT_RE.test(fileRef)) return false
  if (PLAIN_TEXT_LOCATOR_TYPES.has(locType)) return false

  const label = (c.locator_label ?? '').trim()
  if (/(?:表头|列名|字段名|标题行|header\s*row)/i.test(label)) {
    return true
  }

  const hasMetaTableHint = Boolean(
    meta &&
      typeof meta === 'object' &&
      (meta.sheet != null ||
        meta.sheet_name != null ||
        meta.table_index != null ||
        meta.table_id != null ||
        meta.table != null ||
        meta.col != null ||
        meta.column != null),
  )
  const hasLabelTableHint =
    /(?:表块?\s*\d*|表格|工作表|sheet\b)/i.test(label) ||
    /(?:^|[!:\s])[A-Z]{1,3}1(?:\s*[:：-]\s*[A-Z]{1,3}1)?$/i.test(label)
  const hasTableContext =
    (TABLE_LOCATOR_TYPES.has(locType) && (locType !== 'row' || SPREADSHEET_EXT_RE.test(fileRef) || hasMetaTableHint || hasLabelTableHint)) ||
    SPREADSHEET_EXT_RE.test(fileRef) ||
    hasMetaTableHint ||
    hasLabelTableHint

  if (!hasTableContext) return false

  if (meta && typeof meta === 'object') {
    const rowEnd = typeof meta.row_end === 'number' ? meta.row_end : undefined
    const rowStart = typeof meta.row_start === 'number' ? meta.row_start : undefined
    const row = typeof meta.row === 'number' ? meta.row : typeof meta.row_index === 'number' ? meta.row_index : undefined
    if (rowStart !== undefined && rowEnd !== undefined) {
      return rowStart === 1 && rowEnd === 1
    }
    if (row !== undefined) {
      return row === 1 || (row === 0 && meta.zero_based === true)
    }
  }

  if (!label) return false
  // Multi-row spans like "第 1-5 行" or "A1:D5" include data rows and are not header-only
  if (/(?:第?\s*1\s*[-~～至到]\s*[2-9]\d*\s*行|[A-Z]{1,3}1\s*[:：-]\s*[A-Z]{1,3}(?:[2-9]|\d{2,})\b)/i.test(label)) {
    return false
  }
  if (/(?:^|[!:\s])[A-Z]{1,3}1(?:\s*[:：-]\s*[A-Z]{1,3}1)?$/i.test(label)) {
    return true
  }
  return /(?:第\s*1\s*行|行\s*1\b|row\s*1\b)/i.test(label)
}

const INTERNAL_BUILTIN_RULE_CODES = new Set([
  'completeness',
  'timeline',
  'contradiction',
  'scope',
  'consistency',
  'signature',
  'manual_review',
  'unverified',
  'contract_clause',
  'cross_finding',
  'non_contract',
])

/**
 * Returns true if a rule/item code is an internal engine identifier or opaque hash/key
 * that should be hidden from business-facing report and approval views.
 */
export function isInternalRuleCode(code: string | null | undefined): boolean {
  const trimmed = (code ?? '').trim()
  if (!trimmed) return true
  const lower = trimmed.toLowerCase()
  if (INTERNAL_BUILTIN_RULE_CODES.has(lower)) return true
  if (/^(?:point|result|file|cross_findings?|non_contract_items?|finding|manual_review|diag|item|pt|ver|op)[:_]/i.test(trimmed)) {
    return true
  }
  // Raw UUIDs or 16+ hex IDs
  if (/^[0-9a-f]{16,64}$/i.test(trimmed)) return true
  if (/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(trimmed)) return true
  // Lowercase snake_case internal tokens without digits or uppercase business prefixes
  if (/^[a-z]+(?:_[a-z]+)+$/.test(trimmed)) return true
  return false
}

export function formatSelectionCounts(counts: {
  material_count?: number | null
  contract_count?: number | null
  archive_count?: number | null
}): string {
  const parts: string[] = []
  if (typeof counts.material_count === 'number' && counts.material_count >= 0) {
    parts.push(`验收材料 ${counts.material_count} 份`)
  }
  if (typeof counts.contract_count === 'number' && counts.contract_count >= 0) {
    parts.push(counts.contract_count > 0 ? `合同依据 ${counts.contract_count} 份` : '无合同依据')
  }
  if (typeof counts.archive_count === 'number' && counts.archive_count > 0) {
    parts.push(`来源压缩包 ${counts.archive_count} 个`)
  }
  return parts.join(' · ')
}
