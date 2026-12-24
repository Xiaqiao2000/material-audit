import { reactive, type Component } from 'vue'
import {
  CircleCheck, CircleClose, CirclePlus, Clock, Document, Finished, Loading, RefreshRight, Warning,
} from '@element-plus/icons-vue'
import type { ReadabilityFilterParam } from '@/api/materials'
import type { FolderItem, MaterialItem, MaterialRevisionItem, ParseStatus } from '@/api/types'
import { PARSE_STATUS_META, TASK_STATUS_META, formatFileSize, isArchiveFilename, isContractPurpose } from '@/utils/format'
import { resolveMaterialReadability, selectionIssue, selectionNote } from '@/utils/readability'
import type { BatchAdoptMode } from '@/utils/materialSuggestions'

export type FolderKind = 'folder' | 'collection'
export type ReadabilityFilterValue = '' | ReadabilityFilterParam
export type SwissChipVariant = 'is-pass' | 'is-fail' | 'is-missing' | 'is-doubt' | 'is-incomplete' | 'is-neutral' | 'is-brand'
export type ActiveFilterKey = 'q' | 'purpose' | 'parse_status' | 'readability' | 'tag_id' | 'archive_name' | 'dateRange'

export interface FolderTreeNode {
  id: string; label: string; kind: 'root' | FolderKind; parent_id: string; children: FolderTreeNode[]
}
export interface SelectOption { value: string; label: string }
export interface HighlightToken { text: string; hit: boolean }
export interface ActiveFilterChip { key: ActiveFilterKey; label: string; ariaName: string }
export interface FailedAdoptState {
  scopeKey: string; mode: BatchAdoptMode | 'single'; targetIds: string[]; count: number; message: string; isNotFound: boolean
}
export interface RevisionDisplayRow {
  isCurrent: boolean; versionNumber: number; versionCode: string; label: string
  revision_id: string; sha256: string; size?: number; parse_status?: ParseStatus | string; parse_version_id?: string
}
export interface MaterialStatusBadge {
  quietOk: boolean
  label: string
  variant: SwissChipVariant
  icon: Component
  spinning: boolean
  tabular?: boolean
  title?: string
}

export const ROOT_KEY = '__all__'
export const MATERIAL_CACHE_MAX_ENTRIES = 200
export const PARSE_STATUS_VALUES: ParseStatus[] = ['queued', 'parsing', 'parsed', 'parsed_with_warning', 'raw_only', 'failed']
export const READABILITY_FILTER_OPTIONS: Array<{ value: ReadabilityFilterParam; label: string; shortLabel: string }> = [
  { value: 'attention', label: '识读受限（零字/部分/失败）', shortLabel: '识读受限' },
  { value: 'unreadable', label: '未取得正文（0 字）', shortLabel: '未取得正文' },
  { value: 'partial', label: '部分内容待核', shortLabel: '部分内容待核' },
  { value: 'readable', label: '可读正文完整', shortLabel: '可读正文完整' },
]

const FILE_STATUS_META: Record<string, { label: string }> = {
  ...TASK_STATUS_META, ...PARSE_STATUS_META,
  accepted: { label: '已接收' }, pending: { label: '等待中' }, success: { label: '成功' },
}

/** Reactive bounded LRU cache (max 200 entries). Recency order lives in a plain Set so .get() inside computed() is pure. */
export class BoundedLruMap<K, V> implements ReadonlyMap<K, V> {
  private readonly store = reactive(new Map<K, V>()) as Map<K, V>
  private readonly order = new Set<K>()
  readonly maxEntries: number

  constructor(maxEntries = MATERIAL_CACHE_MAX_ENTRIES) {
    this.maxEntries = Math.max(1, maxEntries)
  }
  get size(): number { return this.store.size }
  has(key: K): boolean { return this.store.has(key) }
  get(key: K): V | undefined {
    const val = this.store.get(key)
    if (val !== undefined) { this.order.delete(key); this.order.add(key) }
    return val
  }
  set(key: K, value: V): this {
    this.store.set(key, value)
    this.order.delete(key)
    this.order.add(key)
    while (this.order.size > this.maxEntries) {
      const oldest = this.order.values().next().value as K | undefined
      if (oldest === undefined) break
      this.order.delete(oldest)
      this.store.delete(oldest)
    }
    return this
  }
  delete(key: K): boolean { this.order.delete(key); return this.store.delete(key) }
  clear(): void { this.order.clear(); this.store.clear() }
  forEach(cb: (value: V, key: K, map: ReadonlyMap<K, V>) => void, thisArg?: unknown): void {
    this.store.forEach((v, k) => cb.call(thisArg, v, k, this))
  }
  entries(): MapIterator<[K, V]> { return this.store.entries() }
  keys(): MapIterator<K> { return this.store.keys() }
  values(): MapIterator<V> { return this.store.values() }
  [Symbol.iterator](): MapIterator<[K, V]> { return this.store[Symbol.iterator]() }
}

export const readabilityFilterShortLabel = (val: ReadabilityFilterValue): string =>
  READABILITY_FILTER_OPTIONS.find((o) => o.value === val)?.shortLabel ?? val
export const statusLabel = (s: string): string => FILE_STATUS_META[s]?.label ?? (s || '—')
export const isStatusSpinning = (status: string | undefined, isReparsing: boolean): boolean =>
  isReparsing || status === 'parsing' || status === 'running'

export function isNormalParsed(row: MaterialItem, isReparsing = false): boolean {
  const rd = resolveMaterialReadability(row)
  return rd.state === 'readable' && !isReparsing && rd.warnings.length === 0
}

export function hasUnconfirmedBlankCandidates(row: MaterialItem): boolean {
  const candidates = Array.isArray(row.blank_page_candidates) ? row.blank_page_candidates : []
  if (!candidates.length) return false
  const confirmed = new Set((row.blank_page_reviews ?? []).map((r) => r.page))
  return candidates.some((p) => !confirmed.has(p))
}

export function hasPendingManualReviewPages(row: MaterialItem): boolean {
  return (
    (row.readability?.manual_review_pages?.length ?? 0) > 0 ||
    Boolean(resolveMaterialReadability(row).manualReviewPageLabel) ||
    hasUnconfirmedBlankCandidates(row)
  )
}

export function formatPartialBadgeLabel(row: MaterialItem): string {
  if (selectionIssue(row)) return selectionIssue(row)
  const rd = resolveMaterialReadability(row)
  if (rd.manualReviewPageLabel || hasPendingManualReviewPages(row)) return '待人工复核'
  if (rd.pendingScanPages > 0) return `部分未识读（待识读 ${rd.pendingScanPages} 页）`
  return '部分未识读 · 含告警'
}

export const isNonArchiveRawOnly = (row: MaterialItem): boolean =>
  row.parse_status === 'raw_only' && !isArchiveFilename(row.name)

export function materialAnomalyTier(row: MaterialItem): 1 | 2 | 3 | 4 | 5 {
  const isProcessing = row.parse_status === 'parsing' || row.parse_status === 'queued' || row.readability?.state === 'processing'
  const rd = resolveMaterialReadability(row)
  if (row.parse_status === 'failed' || row.readability?.state === 'unreadable' || (!isProcessing && rd.state === 'unreadable')) return 1
  if (isProcessing) return 4
  if (hasPendingManualReviewPages(row) || row.readability?.state === 'partial' || rd.state === 'partial' || row.parse_status === 'parsed_with_warning') return 2
  return isNonArchiveRawOnly(row) ? 3 : 5
}

export function parseChipClass(status: string | undefined, isReparsing: boolean): SwissChipVariant {
  if (isReparsing || status === 'parsing' || status === 'running') return 'is-brand'
  if (status === 'parsed' || status === 'completed' || status === 'success') return 'is-pass'
  if (status === 'parsed_with_warning' || status === 'partial_success') return 'is-missing'
  if (status === 'failed' || status === 'interrupted') return 'is-fail'
  if (status === 'raw_only' || status === 'cancelled') return 'is-neutral'
  return 'is-incomplete'
}

export function parseStatusIcon(status: string | undefined, isReparsing: boolean): Component {
  if (isReparsing || status === 'parsing' || status === 'running') return Loading
  if (status === 'parsed' || status === 'completed' || status === 'success') return CircleCheck
  if (status === 'parsed_with_warning' || status === 'partial_success') return Warning
  if (status === 'failed' || status === 'interrupted') return CircleClose
  return status === 'raw_only' ? Document : Clock
}

export function resolveMaterialStatusBadge(
  row: MaterialItem,
  opts: { isReparsing?: boolean; checkPendingPages?: boolean; checkNonArchiveRaw?: boolean } = {},
): MaterialStatusBadge {
  const reparsing = Boolean(opts.isReparsing)
  const rd = resolveMaterialReadability(row)
  const pendingPages = Boolean(opts.checkPendingPages && hasPendingManualReviewPages(row))
  if (isNormalParsed(row, reparsing) && !pendingPages) {
    return { quietOk: true, label: PARSE_STATUS_META.parsed?.label ?? '已解析', variant: 'is-pass', icon: CircleCheck, spinning: false }
  }
  if (rd.state === 'unreadable' && !reparsing) {
    return { quietOk: false, label: '未取得正文', variant: 'is-fail', icon: Warning, spinning: false }
  }
  if ((rd.state === 'partial' || pendingPages) && !reparsing) {
    return { quietOk: false, label: formatPartialBadgeLabel(row), variant: 'is-missing', icon: Warning, spinning: false, tabular: true }
  }
  if (opts.checkNonArchiveRaw && isNonArchiveRawOnly(row)) {
    return {
      quietOk: false,
      label: PARSE_STATUS_META[row.parse_status]?.label ?? '仅原件',
      variant: 'is-missing',
      icon: Warning,
      spinning: false,
      title: '非压缩包文件仅存原件未提取正文，可点击重新解析',
    }
  }
  return {
    quietOk: false,
    label: PARSE_STATUS_META[row.parse_status]?.label ?? (reparsing ? row.parse_status : rd.statusLabel),
    variant: parseChipClass(row.parse_status, reparsing),
    icon: parseStatusIcon(row.parse_status, reparsing),
    spinning: isStatusSpinning(row.parse_status, reparsing),
  }
}

export function readabilityTooltipLines(row: MaterialItem): string[] {
  const rd = resolveMaterialReadability(row)
  const lines: string[] = []
  if (rd.manualReviewPageLabel) lines.push(`${rd.manualReviewPageLabel}待人工复核，请下载原件核对。`)
  if (rd.state === 'unreadable') {
    lines.push(
      isContractPurpose(row.purpose)
        ? rd.pages
          ? `合同共 ${rd.pages} 页，未取得可读正文（该份合同依据受限，建议重新解析或检查默认视觉模型）`
          : '合同未取得可读正文（该份合同依据受限，建议重新解析或检查默认视觉模型）'
        : rd.pages
          ? `共 ${rd.pages} 页，提取正文为 0 字，请点击「重新解析」或检查扫描件清晰度与默认视觉模型`
          : '未提取到可读正文，请点击「重新解析」或检查默认视觉模型',
    )
  }
  if (rd.reason && !lines.includes(rd.reason)) lines.push(rd.reason)
  for (const w of rd.warnings) if (!lines.includes(w)) lines.push(w)
  return lines
}

export function formatMaterialReadoutLine(row: MaterialItem, isReparsing = false): string {
  const rd = resolveMaterialReadability(row)
  if (isReparsing || rd.state === 'processing') return [rd.pagesText, '识读处理中'].filter(Boolean).join(' · ')
  if (rd.state === 'unreadable') return [rd.pagesText, rd.showZeroChars ? '0 字' : '未取得正文', selectionNote(row)].filter(Boolean).join(' · ')
  if (rd.state === 'partial' || rd.state === 'readable') return [rd.pagesText, rd.charCountText, selectionNote(row)].filter(Boolean).join(' · ') || rd.statusLabel
  if (row.parse_status === 'raw_only') return [rd.pagesText, '仅存原件'].filter(Boolean).join(' · ')
  if (row.parse_status === 'failed') return [rd.pagesText, '解析失败'].filter(Boolean).join(' · ')
  return rd.pagesText || '—'
}

export function formatMaterialVolumeSummary(row: MaterialItem, isReparsing = false): string {
  const readout = formatMaterialReadoutLine(row, isReparsing)
  return readout && readout !== '—' ? `${formatFileSize(row.size)} · ${readout}` : formatFileSize(row.size)
}

export function actionChipClass(action: string | undefined): SwissChipVariant {
  if (action === 'created') return 'is-pass'
  if (action === 'revised') return 'is-brand'
  return action === 'failed' ? 'is-fail' : 'is-neutral'
}

export function actionIcon(action: string | undefined): Component {
  if (action === 'created') return CirclePlus
  if (action === 'revised') return RefreshRight
  return action === 'failed' ? CircleClose : Finished
}

export const formatArchiveSource = (row: MaterialItem): string =>
  row.archive_name && row.archive_path ? `${row.archive_name} / ${row.archive_path}` : row.archive_name || row.archive_path || ''

export const priorRevisionsNewestFirst = (row: MaterialItem): MaterialRevisionItem[] =>
  [...(row.revisions ?? []).filter((r) => !row.revision_id || r.revision_id !== row.revision_id)].reverse()

export const revisionVersionNumber = (row: MaterialItem): number => priorRevisionsNewestFirst(row).length + 1

export function highlightTextTokens(text: string, rawKeyword: string): HighlightToken[] {
  const kw = rawKeyword.trim()
  if (!kw || !text) return [{ text, hit: false }]
  const lowerText = text.toLowerCase()
  const lowerKw = kw.toLowerCase()
  const out: HighlightToken[] = []
  let cursor = 0
  while (cursor < text.length) {
    const hitIdx = lowerText.indexOf(lowerKw, cursor)
    if (hitIdx < 0) { out.push({ text: text.slice(cursor), hit: false }); break }
    if (hitIdx > cursor) out.push({ text: text.slice(cursor, hitIdx), hit: false })
    out.push({ text: text.slice(hitIdx, hitIdx + kw.length), hit: true })
    cursor = hitIdx + kw.length
  }
  return out.length ? out : [{ text, hit: false }]
}

export function buildFolderTree(folders: FolderItem[]): FolderTreeNode[] {
  const nodes = new Map<string, FolderTreeNode>()
  for (const f of folders) {
    nodes.set(f.id, { id: f.id, label: f.name, kind: f.kind, parent_id: f.parent_id || '', children: [] })
  }
  const roots: FolderTreeNode[] = []
  for (const node of nodes.values()) {
    const parent = node.parent_id ? nodes.get(node.parent_id) : undefined
    if (parent && parent !== node) parent.children.push(node)
    else roots.push(node)
  }
  const sortRec = (list: FolderTreeNode[]): void => {
    list.sort((a, b) => (a.kind === b.kind ? a.label.localeCompare(b.label, 'zh-CN') : a.kind === 'folder' ? -1 : 1))
    list.forEach((n) => sortRec(n.children))
  }
  sortRec(roots)
  return [{ id: ROOT_KEY, label: '全部资料', kind: 'root', parent_id: '', children: roots }]
}

export function flattenFolderOptions(tree: FolderTreeNode[], exclude?: Set<string>): SelectOption[] {
  const out: SelectOption[] = []
  const walk = (list: FolderTreeNode[], depth: number): void => {
    for (const n of list) {
      if (exclude?.has(n.id)) continue
      out.push({
        value: n.id,
        label: `${depth > 0 ? '\u3000'.repeat(depth) + '└ ' : ''}${n.label}${n.kind === 'collection' ? '（材料集）' : ''}`,
      })
      walk(n.children, depth + 1)
    }
  }
  walk(tree[0]?.children ?? [], 0)
  return out
}
