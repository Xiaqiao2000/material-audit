import type { Component } from 'vue'
import {
  CircleCheckFilled,
  CircleCloseFilled,
  Clock,
  QuestionFilled,
  RemoveFilled,
  WarningFilled,
} from '@element-plus/icons-vue'
import type { CitationItem } from '@/api/types'
import { VERDICT_META, isInternalRuleCode, isTableHeaderOnlyCitation } from '@/utils/format'

export const BUILTIN_RULE_TITLE_MAP: Record<string, string> = {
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

export function visibleRuleCode(code: string | null | undefined): string {
  const trimmed = (code ?? '').trim()
  return trimmed && !isInternalRuleCode(trimmed) ? trimmed : ''
}

export function displayRuleTitle(
  title: string | null | undefined,
  code?: string | null,
): string {
  const t = (title ?? '').trim()
  if (t && !isInternalRuleCode(t)) return t
  const lower = (t || code || '').trim().toLowerCase()
  if (BUILTIN_RULE_TITLE_MAP[lower]) return BUILTIN_RULE_TITLE_MAP[lower]
  return visibleRuleCode(code) || '核验事项'
}

export function formatCitationContextTitle(
  code: string | null | undefined,
  title: string | null | undefined,
): string {
  const c = visibleRuleCode(code)
  const t = displayRuleTitle(title, code)
  return c && c !== t ? `${c} · ${t}` : t
}

export function displayEvidenceFileName(name: string | null | undefined): string {
  const trimmed = (name ?? '').trim()
  if (!trimmed || isInternalRuleCode(trimmed)) return '快照文件'
  return trimmed
}

export function displayEvidencePath(path: string | null | undefined): string {
  const trimmed = (path ?? '').trim()
  if (!trimmed || isInternalRuleCode(trimmed)) return ''
  return trimmed
}

export function isHeaderOnlyCitation(
  c: CitationItem | null | undefined,
  fallbackFilename?: string,
  fallbackPath?: string,
): boolean {
  if (!c) return false
  return isTableHeaderOnlyCitation({
    ...c,
    display_filename: c.display_filename || fallbackFilename,
    archive_path: c.archive_path || fallbackPath,
  })
}

export function textSourceTag(
  source: string | null | undefined,
  options?: { includeModel?: boolean },
): string {
  switch ((source ?? '').trim()) {
    case 'rule':
      return '规则命中'
    case 'diagnostic':
      return '系统诊断'
    case 'model':
      return options?.includeModel ? '模型结论' : ''
    default:
      return ''
  }
}

export interface VerdictPillMeta {
  label: string
  shortLabel: string
  cls: string
  icon: Component
}

export function verdictPill(verdict: string | undefined): VerdictPillMeta {
  const v = verdict ?? ''
  const label = VERDICT_META[v]?.label ?? (v || '—')
  switch (v) {
    case 'pass':
      return { label, shortLabel: '通过', cls: 'pass', icon: CircleCheckFilled }
    case 'fail':
      return { label, shortLabel: '不符', cls: 'fail', icon: CircleCloseFilled }
    case 'missing':
      return { label, shortLabel: '缺项', cls: 'review', icon: WarningFilled }
    case 'doubt':
      return { label: '待核对', shortLabel: '待核对', cls: 'review', icon: QuestionFilled }
    case 'incomplete':
      return { label, shortLabel: '未完成', cls: 'neutral', icon: Clock }
    case 'not_applicable':
    default:
      return { label, shortLabel: label, cls: 'neutral', icon: RemoveFilled }
  }
}
