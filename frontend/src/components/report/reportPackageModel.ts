import { markRaw, type Component } from 'vue'
import {
  Box,
  Check,
  CircleCheckFilled,
  CircleCloseFilled,
  Clock,
  Document,
  InfoFilled,
  Loading,
  QuestionFilled,
  RemoveFilled,
  WarningFilled,
} from '@element-plus/icons-vue'
import type {
  AuditCoverage,
  AuditDetailResponse,
  AuditFileCheckItem,
  AuditResultItem,
  AuditSnapshotFileRef,
  CitationItem,
  CrossMaterialBridgeEvidence,
  SpecialFindingItem,
} from '@/api/types'
import { fileCheckFor, normalizeCheckMethod, verdictRank } from '@/utils/auditRules'
import { resolveFindingText, type ResolvedFindingText } from '@/utils/findingBrief'
import { isTableHeaderOnlyCitation, materialPurposeLabel } from '@/utils/format'
import { resolveMaterialReadability, type ResolvedReadability } from '@/utils/readability'
import { isSpecialMirror, type OverviewFileMeta } from '@/utils/reportOverview'
import { displayRuleTitle, visibleRuleCode } from '@/utils/ruleDisplay'

export type SnapshotExtended = AuditSnapshotFileRef & {
  folder_id?: string
  folder_names?: string[]
  archive_name?: string
  pages?: number | null
  char_count?: number | null
  size?: number
}

export interface SnapshotRow extends SnapshotExtended {
  bucket: 'contract' | 'material'
}

export type ReadabilityKey = 'all' | 'parsed' | 'parsed_with_warning' | 'raw_only' | 'failed'
export type DeliveryDispositionKey =
  | 'associated_issue'
  | 'unread_failed'
  | 'manual_review'
  | 'pass_only'
  | 'uncited_readable'
  | 'raw_only'
export type FileVerifyKey = 'all' | 'attention' | DeliveryDispositionKey
export type FileFindingRelation =
  | 'associated_fail'
  | 'associated_missing'
  | 'doubt'
  | 'incomplete'
  | 'pass'
  | 'not_applicable'
export type ViewMode = 'snapshots' | 'results' | 'cross' | 'noncontract'

export interface LinkedFinding {
  uid: string
  source: 'result' | 'cross' | 'noncontract'
  pointId?: string
  code: string
  title: string
  verdict: string
  severity?: string
  ruleType?: string
  method?: string
  reviewGroup?: string
  checkMethod?: string
  fileChecks?: AuditFileCheckItem[]
  diagnosticCode?: string
  textSource?: string
  reason: string
  reasonDetail?: string
  reasonNeedsExpand?: boolean
  extraReasons: Array<{ tag: string; text: string }>
  specialTags: Array<'cross' | 'noncontract'>
  suggestion?: string
  suggestionDetail?: string
  suggestionNeedsExpand?: boolean
  hasTextDisclosure: boolean
  contractBasis?: string
  citations: CitationItem[]
}

export interface FileScopedFinding extends LinkedFinding {
  indexInFile: number
  fileCheck?: AuditFileCheckItem | null
  hasFileScope: boolean
  priority: number
  relation: FileFindingRelation
  relationLabel: string
  relationCls: string
  relationIcon: Component
  isActionable: boolean
  inFileCitations: CitationItem[]
  inFileLocators: string[]
  inFileSnippet: string
  distinctDeliveryCount: number
}

export interface ContractBasisCitationEntry {
  uid: string
  pointId?: string
  pointCode: string
  pointTitle: string
  sourceLabel: string
  contractBasis: string
  reason: string
  citation: CitationItem
  quoteFull: string
  quotePreview: string
  allCitations: CitationItem[]
}

export interface PackageFileItem {
  uid: string
  fileId: string
  name: string
  bucket: 'contract' | 'material'
  extKey: 'PDF' | 'XLSX' | 'CSV' | 'DOCX' | 'TXT' | 'FILE'
  extLabel: string
  dirPath: string
  subPathDisplay: string
  shortDisambigDir: string
  canonicalFullPath: string
  memberRelPath: string
  isUnsavedDir: boolean
  archivePath: string
  purposeLabel: string
  parseStatus: string
  readabilityKey: Exclude<ReadabilityKey, 'all'>
  resolvedReadability: ResolvedReadability
  shortVolumeText: string
  readNote: string
  warnings: string[]
  scopedFindings: FileScopedFinding[]
  actionableFindings: FileScopedFinding[]
  passFindings: FileScopedFinding[]
  notApplicableCount: number
  basisCitations: ContractBasisCitationEntry[]
  dispositionKey: DeliveryDispositionKey | null
  dispositionBadge: { label: string; cls: string; icon: Component } | null
  sortRank: number
  raw: SnapshotRow
}

export interface DirectoryNode {
  key: string
  label: string
  parentLabel: string
  showParentHint: boolean
  depth: number
  hasChildren: boolean
  count: number | null
  kind: 'overview' | 'delivery_root' | 'contract_root' | 'folder'
  isContract: boolean
  isArchiveNode: boolean
  isArchiveInnerDir: boolean
  isSameNameInnerDir: boolean
  typeTag: string
  tooltip: string
}

export interface ResolvedResultEntry {
  key: string
  row: AuditResultItem
  resolved: ResolvedFindingText
  reviewGroup: string
  contractBasis: string
  citations: CitationItem[]
}

export interface ResolvedSpecialEntry {
  key: string
  kind: 'cross' | 'noncontract'
  raw: SpecialFindingItem
  code: string
  resolved: ResolvedFindingText
  citations: CitationItem[]
}

export interface SnapshotIndexes {
  snapshotByFileId: Map<string, AuditSnapshotFileRef>
  crossFileNameById: Map<string, string>
  deliveryFileNameById: Map<string, string>
  allFileNameById: Map<string, string>
  contractFileIdSet: Set<string>
}

export function buildSnapshotIndexes(
  detail: AuditDetailResponse | null,
  deliveryRows: SnapshotRow[],
  contractRows: SnapshotRow[],
  coverage: AuditCoverage | undefined,
): SnapshotIndexes {
  const snapshotByFileId = new Map<string, AuditSnapshotFileRef>()
  const deliveryFileNameById = new Map<string, string>()
  const allFileNameById = new Map<string, string>()
  const contractFileIdSet = new Set<string>()
  const indexRef = (item: AuditSnapshotFileRef | undefined) => {
    if (!item) return
    for (const k of [item.snapshot_file_id, item.id, item.material_id]) {
      if (k && !snapshotByFileId.has(k)) snapshotByFileId.set(k, item)
    }
  }
  for (const row of deliveryRows) {
    const id = snapshotFileId(row)
    if (id) {
      const name = snapshotName(row)
      deliveryFileNameById.set(id, name)
      allFileNameById.set(id, name)
    }
    indexRef(row)
  }
  for (const row of contractRows) {
    const id = snapshotFileId(row)
    if (id) {
      contractFileIdSet.add(id)
      allFileNameById.set(id, snapshotName(row))
    }
    indexRef(row)
  }
  for (const item of detail?.materials ?? []) indexRef(item)
  for (const item of detail?.contracts ?? []) indexRef(item)

  const crossFileNameById = new Map<string, string>()
  for (const f of coverage?.files ?? []) {
    if (f.id && f.name) crossFileNameById.set(f.id, f.name)
  }
  for (const [k, item] of snapshotByFileId.entries()) {
    const name = item.display_filename || item.name
    if (name && !crossFileNameById.has(k)) crossFileNameById.set(k, name)
  }
  return { snapshotByFileId, crossFileNameById, deliveryFileNameById, allFileNameById, contractFileIdSet }
}

export interface CrossBridgeHopItem {
  fileId: string
  fileName: string
  locatorLabel: string
  quote: string
  role: string
  roleLabel: string
  unit?: number
  snapshot?: AuditSnapshotFileRef
}

export interface CrossBridgeLeadEntry {
  key: string
  raw: CrossMaterialBridgeEvidence
  status: 'conflict' | 'uncertain'
  statusLabel: string
  label: string
  locatorLabel: string
  quote: string
  hops: CrossBridgeHopItem[]
}

export const OVERVIEW_DIR_KEY = '__overview__'
export const DELIVERY_ROOT_KEY = '验收材料'
export const CONTRACT_ROOT_KEY = '合同依据'
export const MAX_INLINE_ACTIONABLE_FINDINGS = 1

export const READBAR_ITEMS: Array<{ key: ReadabilityKey; label: string }> = [
  { key: 'all', label: '全部验收件' },
  { key: 'parsed', label: '已解析' },
  { key: 'parsed_with_warning', label: '解析受限' },
  { key: 'raw_only', label: '仅原件' },
  { key: 'failed', label: '读取失败' },
]

export const VERIFY_FILTER_OPTIONS: Array<{ key: FileVerifyKey; label: string }> = [
  { key: 'all', label: '全部核验状态' },
  { key: 'attention', label: '全部需关注' },
  { key: 'associated_issue', label: '关联不符/缺项' },
  { key: 'manual_review', label: '待人工核对' },
  { key: 'pass_only', label: '仅通过项引用' },
  { key: 'uncited_readable', label: '已解析未引用' },
  { key: 'unread_failed', label: '未读/读取失败' },
  { key: 'raw_only', label: '仅原件' },
]

const ARCHIVE_CONTAINER_EXT_RE = /\.(?:zip|rar|7z|tar\.gz|tgz)$/i
const MAX_INLINE_QUOTE_CPS = 48
const zhNaturalCollator = new Intl.Collator('zh-CN', { numeric: true, sensitivity: 'base' })

export function snapshotFileId(item: AuditSnapshotFileRef): string {
  return item.snapshot_file_id || item.id || item.material_id || ''
}

export function snapshotName(item: AuditSnapshotFileRef): string {
  return item.display_filename || item.name || snapshotFileId(item) || '未命名文件'
}

export function isRawZipContainer(item: AuditSnapshotFileRef): boolean {
  return ARCHIVE_CONTAINER_EXT_RE.test(snapshotName(item)) && (item.parse_status ?? '').trim() === 'raw_only'
}

export function splitCleanPath(raw: string | undefined): string[] {
  if (!raw) return []
  return raw.replace(/\\/g, '/').split('/').map((s) => s.trim()).filter(Boolean)
}

export function specialEntryId(pointId: string, index: number, hasResultsVersion: boolean): string | number {
  return pointId && hasResultsVersion ? pointId : index
}

export function withinDir(fileDir: string, targetDir: string): boolean {
  if (!targetDir || targetDir === OVERVIEW_DIR_KEY) return true
  return fileDir === targetDir || fileDir.startsWith(`${targetDir}/`)
}

export function matchesVerifyFilter(file: PackageFileItem, verifyKey: FileVerifyKey): boolean {
  if (verifyKey === 'all') return true
  if (verifyKey === 'attention') {
    return (
      file.dispositionKey === 'associated_issue' ||
      file.dispositionKey === 'unread_failed' ||
      file.dispositionKey === 'manual_review'
    )
  }
  return file.dispositionKey === verifyKey
}

export function contractReadBadgeMeta(file: PackageFileItem): {
  label: string
  cls: string
  icon: Component
} {
  const r = file.resolvedReadability
  if ((file.raw.parse_status ?? '').trim() === 'failed' || r.state === 'unreadable') {
    return { label: r.statusLabel, cls: 'read-failed', icon: WarningFilled }
  }
  if (r.state === 'partial') return { label: r.statusLabel, cls: 'read-partial', icon: WarningFilled }
  if (r.state === 'processing') return { label: r.statusLabel, cls: 'read-raw', icon: Loading }
  if (r.state === 'readable') return { label: r.statusLabel, cls: 'read-ok', icon: Check }
  return { label: r.statusLabel, cls: 'read-raw', icon: Document }
}

export function canViewContractSnapshot(file: PackageFileItem): boolean {
  if (!file.fileId) return false
  const st = file.resolvedReadability.state
  if (st === 'unreadable' || file.readabilityKey === 'failed' || file.readabilityKey === 'raw_only') return false
  return st === 'readable' || st === 'partial' || Boolean(file.raw.parse_version_id)
}

export function canViewDeliverySnapshot(file: PackageFileItem): boolean {
  return Boolean(
    file.fileId &&
      file.readabilityKey !== 'failed' &&
      file.readabilityKey !== 'raw_only' &&
      file.resolvedReadability.state !== 'unreadable',
  )
}

export function collectSourceArchiveNames(detail: AuditDetailResponse | null): string[] {
  const out: string[] = []
  const seen = new Set<string>()
  const push = (raw: string | undefined | null) => {
    const trimmed = (raw ?? '').trim()
    if (!trimmed || seen.has(trimmed)) return
    seen.add(trimmed)
    out.push(trimmed)
  }
  if (Array.isArray(detail?.source_archive_names)) {
    for (const name of detail.source_archive_names) {
      if (typeof name === 'string') push(name)
    }
  }
  for (const m of detail?.materials ?? []) {
    const explicitArchive = (m.archive_name ?? '').trim()
    if (explicitArchive) {
      push(explicitArchive)
      continue
    }
    const topArchiveSeg = splitCleanPath(m.archive_path)[0] ?? ''
    if (topArchiveSeg && ARCHIVE_CONTAINER_EXT_RE.test(topArchiveSeg)) {
      push(topArchiveSeg)
      continue
    }
    const fname = (m.display_filename || m.name || '').trim()
    if (fname && ARCHIVE_CONTAINER_EXT_RE.test(fname)) push(fname)
  }
  return out
}

export function buildSpecialEntries(
  list: SpecialFindingItem[] | undefined,
  kind: 'cross' | 'noncontract',
  resultsByPointId: Map<string, AuditResultItem>,
  hasResultsVersion: boolean,
): ResolvedSpecialEntry[] {
  const verdict = kind === 'cross' ? 'fail' : 'missing'
  const prefix = kind === 'cross' ? 'cross' : 'extra'
  return (list ?? []).map((f, idx) => {
    const resolved = resolveFindingText({
      verdict,
      reason: f.reason,
      suggestion: f.suggestion,
      reason_detail: f.reason_detail,
      suggestion_detail: f.suggestion_detail,
      reason_needs_expand: f.reason_needs_expand,
      suggestion_needs_expand: f.suggestion_needs_expand,
      text_source: f.text_source,
    })
    const pid = (f.point_id ?? '').trim()
    const backed = pid ? resultsByPointId.get(pid) : undefined
    return {
      key: `${prefix}-${specialEntryId(pid, idx, hasResultsVersion)}`,
      kind,
      raw: f,
      code: visibleRuleCode(backed?.code),
      resolved,
      citations: f.citations ?? [],
    }
  })
}

function formatCrossBridgeHopRole(role: string, index: number, total: number): string {
  switch (role) {
    case 'contract': return '合同依据'
    case 'duplicate': return '疑似重交'
    case 'source':
    case 'claim':
    case 'obligation': return '起点依据'
    case 'alias':
    case 'bridge':
    case 'inventory':
    case 'intermediate':
    case 'hop': return '中间桥接'
    case 'target':
    case 'execution':
    case 'evidence':
    case 'conflict':
    case 'provided': return '对应材料'
    default:
      if (role) return role
      return total >= 3 && index > 0 && index < total - 1 ? '中间桥接' : ''
  }
}

export function buildCrossBridgeLeads(
  coverage: AuditCoverage | undefined,
  snapshotByFileId: Map<string, AuditSnapshotFileRef>,
  crossFileNameById: Map<string, string>,
): CrossBridgeLeadEntry[] {
  const list = coverage?.cross_material?.bridge_evidence ?? []
  const coverageFileIds = new Set((coverage?.files ?? []).map((f) => f.id).filter(Boolean))
  const resolveName = (fileId: string, explicitName?: string) =>
    explicitName?.trim() || crossFileNameById.get(fileId) || '关联材料'
  const resolveSnap = (fileId: string, fileName: string): AuditSnapshotFileRef | undefined =>
    snapshotByFileId.get(fileId) ??
    (fileId && coverageFileIds.has(fileId) ? { id: fileId, snapshot_file_id: fileId, name: fileName } : undefined)

  const makeHop = (
    fileId: string,
    role: string,
    locatorLabel = '',
    quote = '',
    explicitName?: string,
    unit?: number,
  ): Omit<CrossBridgeHopItem, 'roleLabel'> => {
    const fileName = resolveName(fileId, explicitName)
    return { fileId, fileName, locatorLabel, quote, role, unit, snapshot: resolveSnap(fileId, fileName) }
  }

  const out: CrossBridgeLeadEntry[] = []
  list.forEach((bridge, idx) => {
    if (!bridge || (bridge.status !== 'conflict' && bridge.status !== 'uncertain')) return
    const rawHops = Array.isArray(bridge.hops)
      ? bridge.hops.filter((h) => Boolean(h && typeof h.file_id === 'string' && h.file_id.trim()))
      : []
    const fromId = (bridge.from_file_id ?? '').trim()
    const toId = (bridge.to_file_id ?? '').trim()
    const bridgeLocator = (bridge.locator_label ?? '').trim()
    const chain = rawHops.map((h) =>
      makeHop(
        h.file_id.trim(),
        (h.role ?? '').trim(),
        (h.locator_label ?? '').trim(),
        (h.quote ?? '').trim(),
        h.file_name || h.name,
        typeof h.unit === 'number' ? h.unit : undefined,
      ),
    )
    if (fromId && chain[0]?.fileId !== fromId) {
      chain.unshift(makeHop(fromId, 'source', bridgeLocator))
    } else if (fromId && chain[0] && !chain[0].locatorLabel && bridgeLocator) {
      chain[0].locatorLabel = bridgeLocator
    }
    if (toId && toId !== fromId && chain[chain.length - 1]?.fileId !== toId) {
      chain.push(makeHop(toId, 'target'))
    }
    out.push({
      key: bridge.id || `bridge-lead-${idx}-${bridge.from_file_id}-${bridge.to_file_id}`,
      raw: bridge,
      status: bridge.status,
      statusLabel: bridge.status === 'conflict' ? '存在矛盾' : '待人工核实',
      label: bridge.label || '跨材料桥接线索',
      locatorLabel: bridgeLocator,
      quote: (bridge.quote ?? '').trim(),
      hops: chain.map((item, hi) => ({ ...item, roleLabel: formatCrossBridgeHopRole(item.role, hi, chain.length) })),
    })
  })
  return out
}

function stripArchiveExt(name: string): string {
  return name.replace(ARCHIVE_CONTAINER_EXT_RE, '').trim()
}

function archiveTypeLabel(name: string): string {
  const m = name.match(/\.(zip|rar|7z|tar\.gz|tgz)$/i)
  if (!m?.[1]) return 'ZIP'
  const ext = m[1].toUpperCase()
  return ext === 'TAR.GZ' || ext === 'TGZ' ? 'TAR' : ext
}

function extractArchiveSegs(row: SnapshotRow): { dirSegs: string[]; memberRelPath: string } {
  const archiveName = (row.archive_name ?? '').trim()
  const archiveParts = splitCleanPath(row.archive_path)
  const relParts = splitCleanPath(row.relative_path)
  const pathParts = archiveParts.length > 0 ? archiveParts : relParts
  const innerDirs = pathParts.length > 1 ? pathParts.slice(0, -1) : []
  const dirSegs: string[] = archiveName ? [archiveName] : []
  for (let i = 0; i < innerDirs.length; i += 1) {
    const seg = innerDirs[i]!
    if (i === 0 && archiveName && seg === archiveName) continue
    dirSegs.push(seg)
  }
  const memberRelPath =
    archiveParts.length > 0
      ? archiveName && archiveParts[0] !== archiveName
        ? `${archiveName}/${archiveParts.join('/')}`
        : archiveParts.join('/')
      : relParts.join('/')
  return { dirSegs, memberRelPath }
}

function buildSnapshotDirInfo(row: SnapshotRow): {
  dirPath: string
  subPathDisplay: string
  memberRelPath: string
  isUnsavedDir: boolean
} {
  const rootSeg = row.bucket === 'contract' ? CONTRACT_ROOT_KEY : DELIVERY_ROOT_KEY
  const { dirSegs: archiveSegs, memberRelPath } = extractArchiveSegs(row)
  let folderSegs: string[] = []
  let isUnsavedDir = false
  if (Array.isArray(row.folder_names)) {
    folderSegs = row.folder_names.map((s) => (typeof s === 'string' ? s.trim() : '')).filter(Boolean)
  } else {
    const recordedFolderPath = splitCleanPath(row.folder_path)
    const recordedFolderName = (row.folder_name ?? '').trim()
    folderSegs = recordedFolderPath.length > 0 ? recordedFolderPath : recordedFolderName ? [recordedFolderName] : []
    if (folderSegs.length === 0 && archiveSegs.length === 0) isUnsavedDir = true
  }
  const subSegs = isUnsavedDir ? ['目录未保存'] : [...folderSegs, ...archiveSegs]
  return {
    dirPath: [rootSeg, ...subSegs].join('/'),
    subPathDisplay: subSegs.length > 0 ? subSegs.join(' / ') : '根目录',
    memberRelPath,
    isUnsavedDir,
  }
}

function detectFileExt(filename: string): { extKey: PackageFileItem['extKey']; extLabel: string } {
  const idx = filename.lastIndexOf('.')
  const ext = idx >= 0 ? filename.slice(idx + 1).toLowerCase() : ''
  if (ext === 'pdf') return { extKey: 'PDF', extLabel: 'PDF' }
  if (ext === 'xls' || ext === 'xlsx') return { extKey: 'XLSX', extLabel: 'X' }
  if (ext === 'csv') return { extKey: 'CSV', extLabel: 'CSV' }
  if (ext === 'doc' || ext === 'docx' || ext === 'wps') return { extKey: 'DOCX', extLabel: 'W' }
  if (['txt', 'md', 'json', 'log'].includes(ext)) return { extKey: 'TXT', extLabel: 'TXT' }
  return { extKey: 'FILE', extLabel: 'FILE' }
}

function normalizeReadability(row: SnapshotRow, resolved: ResolvedReadability): Exclude<ReadabilityKey, 'all'> {
  const s = (row.parse_status ?? '').trim()
  if (s === 'failed') return 'failed'
  if (s === 'raw_only') return 'raw_only'
  if (resolved.state === 'unreadable') return 'failed'
  if (resolved.state === 'partial' || s === 'parsed_with_warning' || (s === 'parsed' && (row.warnings?.length ?? 0) > 0)) {
    return 'parsed_with_warning'
  }
  if (s === 'parsed' || resolved.state === 'readable') return 'parsed'
  return row.parse_version_id ? 'parsed' : 'raw_only'
}

function buildShortDisambigDir(dirPath: string, isUnsavedDir: boolean): string {
  if (isUnsavedDir) return '根目录'
  const segs = dirPath.split('/').filter(Boolean).slice(1)
  if (!segs.length) return '根目录'
  return segs.length === 1 ? segs[0]! : segs.slice(-2).join(' / ')
}

function buildCanonicalFullPath(
  dirPath: string,
  name: string,
  isUnsavedDir: boolean,
  archivePath: string,
  memberRelPath: string,
  bucket: 'contract' | 'material',
): string {
  if (!isUnsavedDir) return `${dirPath}/${name}`
  if (archivePath.trim()) return archivePath.trim()
  if (memberRelPath.trim()) return memberRelPath.trim()
  return `${bucket === 'contract' ? CONTRACT_ROOT_KEY : DELIVERY_ROOT_KEY}/${name}`
}

export function buildOverviewFileMetaById(snapshotRows: SnapshotRow[]): Map<string, OverviewFileMeta> {
  const m = new Map<string, OverviewFileMeta>()
  snapshotRows.forEach((row, idx) => {
    const fileId = snapshotFileId(row)
    if (!fileId) return
    const name = snapshotName(row)
    const { dirPath, memberRelPath, isUnsavedDir } = buildSnapshotDirInfo(row)
    m.set(fileId, {
      fileId,
      uid: `${row.bucket}:${fileId || idx}`,
      name,
      bucket: row.bucket,
      canonicalFullPath: buildCanonicalFullPath(dirPath, name, isUnsavedDir, row.archive_path || '', memberRelPath, row.bucket),
    })
  })
  return m
}

function sameCitation(a: CitationItem, b: CitationItem): boolean {
  return (
    a.snapshot_file_id === b.snapshot_file_id &&
    a.segment_id === b.segment_id &&
    a.start === b.start &&
    a.end === b.end &&
    a.quote === b.quote
  )
}

function createFindingFromResult(
  r: AuditResultItem,
  uid: string,
  pointsById: Map<string, NonNullable<AuditDetailResponse['points']>[number]>,
): LinkedFinding {
  const resolved = resolveFindingText(r)
  const pt = r.point_id ? pointsById.get(r.point_id) : undefined
  return {
    uid,
    source: 'result',
    pointId: r.point_id,
    code: visibleRuleCode(r.code),
    title: displayRuleTitle(r.title, r.code),
    verdict: r.verdict,
    severity: r.severity,
    ruleType: r.rule_type,
    method: r.method,
    reviewGroup: (r.review_group ?? pt?.review_group ?? '').trim() || undefined,
    checkMethod: normalizeCheckMethod(r.check_method) || undefined,
    fileChecks: Array.isArray(r.file_checks) ? r.file_checks : undefined,
    diagnosticCode: r.diagnostic_code,
    textSource: resolved.textSource || undefined,
    reason: resolved.reason,
    reasonDetail: resolved.reasonDetail || undefined,
    reasonNeedsExpand: resolved.reasonNeedsExpand,
    extraReasons: [],
    specialTags: [],
    suggestion: resolved.suggestion || undefined,
    suggestionDetail: resolved.suggestionDetail || undefined,
    suggestionNeedsExpand: resolved.suggestionNeedsExpand,
    hasTextDisclosure: resolved.hasTextDisclosure,
    contractBasis: r.contract_basis,
    citations: [...(r.citations ?? [])],
  }
}

function createFindingFromSpecial(
  f: SpecialFindingItem,
  kind: 'cross' | 'noncontract',
  uid: string,
  backed?: AuditResultItem,
): LinkedFinding {
  const pid = f.point_id?.trim() || ''
  const fallbackVerdict = kind === 'cross' ? 'fail' : 'missing'
  const resolved = resolveFindingText({
    verdict: fallbackVerdict,
    reason: f.reason,
    suggestion: f.suggestion,
    reason_detail: f.reason_detail,
    suggestion_detail: f.suggestion_detail,
    reason_needs_expand: f.reason_needs_expand,
    suggestion_needs_expand: f.suggestion_needs_expand,
    text_source: f.text_source,
  })
  return {
    uid,
    source: kind,
    pointId: pid || undefined,
    code: visibleRuleCode(backed?.code),
    title: displayRuleTitle(f.title || backed?.title, backed?.code) || (kind === 'cross' ? '跨材料矛盾' : '非合同项'),
    verdict: fallbackVerdict,
    severity: backed?.severity,
    textSource: resolved.textSource || undefined,
    reason: resolved.reason,
    reasonDetail: resolved.reasonDetail || undefined,
    reasonNeedsExpand: resolved.reasonNeedsExpand,
    extraReasons: [],
    specialTags: [kind],
    suggestion: resolved.suggestion || undefined,
    suggestionDetail: resolved.suggestionDetail || undefined,
    suggestionNeedsExpand: resolved.suggestionNeedsExpand,
    hasTextDisclosure: resolved.hasTextDisclosure,
    contractBasis: undefined,
    citations: [...(f.citations ?? [])],
  }
}

function extractCitationQuoteSnippet(rawQuote: string | undefined): { full: string; preview: string } {
  const raw = (rawQuote ?? '').trim()
  if (!raw) return { full: '', preview: '' }
  const full = raw.replace(/[\r\n\t]+/g, ' ').replace(/\s{2,}/g, ' ').trim()
  const lines = raw.split(/\r?\n/).map((l) => l.trim()).filter((l) => Boolean(l) && !/^[|\s\-:]+$/.test(l))
  if (!lines.length) return { full, preview: '' }
  const firstLine = lines[0] ?? ''
  const isLeadingTableHeader =
    lines.length >= 2 &&
    !/\d/.test(firstLine) &&
    /^(?:\|?\s*)?(?:序号|编号|项次|类别|分类|项目|检查项|巡检项|巡检内容|模块|名称|文件名称|材料名称)(?:\s*\||\s{2,}|\t)/.test(firstLine)
  const compact = (isLeadingTableHeader ? lines.slice(1) : lines).join(' ').replace(/\t+/g, ' ').replace(/\s{2,}/g, ' ').trim()
  const cps = Array.from(compact)
  const preview = cps.length > MAX_INLINE_QUOTE_CPS ? `${cps.slice(0, MAX_INLINE_QUOTE_CPS).join('').trimEnd()}…` : compact
  return { full, preview }
}

function relationVisualMeta(relation: FileFindingRelation): {
  label: string
  cls: string
  icon: Component
  isActionable: boolean
} {
  switch (relation) {
    case 'associated_fail': return { label: '关联不符项', cls: 'fail', icon: CircleCloseFilled, isActionable: true }
    case 'associated_missing': return { label: '关联缺项', cls: 'review', icon: WarningFilled, isActionable: true }
    case 'doubt': return { label: '关联待核项', cls: 'review', icon: QuestionFilled, isActionable: true }
    case 'incomplete': return { label: '未完成', cls: 'neutral', icon: Clock, isActionable: true }
    case 'pass': return { label: '仅通过项引用', cls: 'pass', icon: CircleCheckFilled, isActionable: false }
    default: return { label: '不适用', cls: 'neutral', icon: RemoveFilled, isActionable: false }
  }
}

export function buildUnlinkedPackageFindings(
  detail: AuditDetailResponse | null,
  deliveryFileNameById: Map<string, string>,
  pointsById: Map<string, NonNullable<AuditDetailResponse['points']>[number]>,
  resultsByPointId: Map<string, AuditResultItem>,
): LinkedFinding[] {
  const entries: Array<{ finding: LinkedFinding; record: SpecialFindingItem }> = []
  const allResults = detail?.results ?? []
  const hasDeliveryCitation = (citations: CitationItem[] | undefined): boolean =>
    (citations ?? []).some((c) => Boolean(c.snapshot_file_id && deliveryFileNameById.has(c.snapshot_file_id)))

  allResults.forEach((r, idx) => {
    if (r.verdict === 'pass' || r.verdict === 'not_applicable') return
    if (r.diagnostic_code === 'contract_unreadable') return
    if (hasDeliveryCitation(r.citations)) return
    entries.push({
      finding: createFindingFromResult(r, r.point_id ? `pkg-point:${r.point_id}` : `pkg-res:${idx}`, pointsById),
      record: r,
    })
  })

  const appendSpecial = (list: SpecialFindingItem[] | undefined, kind: 'cross' | 'noncontract') => {
    ;(list ?? []).forEach((f, idx) => {
      if (hasDeliveryCitation(f.citations)) return
      const existingUnlinked = entries.find((e) => isSpecialMirror(f, e.record))
      if (existingUnlinked) {
        if (!existingUnlinked.finding.specialTags.includes(kind)) existingUnlinked.finding.specialTags.push(kind)
        return
      }
      if (allResults.some((r) => isSpecialMirror(f, r))) return
      const pid = f.point_id?.trim() || ''
      entries.push({
        finding: createFindingFromSpecial(f, kind, `pkg-${kind}:${idx}`, pid ? resultsByPointId.get(pid) : undefined),
        record: f,
      })
    })
  }
  appendSpecial(detail?.cross_findings, 'cross')
  appendSpecial(detail?.non_contract_items, 'noncontract')
  return entries.map((e) => e.finding)
}

export function buildFindingsByFileId(
  detail: AuditDetailResponse | null,
  contractFileIdSet: Set<string>,
  pointsById: Map<string, NonNullable<AuditDetailResponse['points']>[number]>,
  resultsByPointId: Map<string, AuditResultItem>,
): Map<string, LinkedFinding[]> {
  type FileEntry = { finding: LinkedFinding; record: SpecialFindingItem }
  interface PerFileBucket {
    entries: FileEntry[]
    uids: Set<string>
    byPointId: Map<string, FileEntry>
  }
  const perFile = new Map<string, PerFileBucket>()
  const ensureBucket = (fileId: string): PerFileBucket => {
    let b = perFile.get(fileId)
    if (!b) {
      b = { entries: [], uids: new Set<string>(), byPointId: new Map<string, FileEntry>() }
      perFile.set(fileId, b)
    }
    return b
  }

  ;(detail?.results ?? []).forEach((r, rIdx) => {
    const uid = r.point_id ? `point:${r.point_id}` : `result-idx:${rIdx}`
    const citedFileIds = new Set<string>()
    for (const c of r.citations ?? []) {
      if (c.snapshot_file_id) citedFileIds.add(c.snapshot_file_id)
    }
    for (const fc of Array.isArray(r.file_checks) ? r.file_checks : []) {
      if (fc?.file_id && !contractFileIdSet.has(fc.file_id)) citedFileIds.add(fc.file_id)
    }
    const pid = (r.point_id ?? '').trim()
    for (const fileId of citedFileIds) {
      const bucket = ensureBucket(fileId)
      if (!bucket.uids.has(uid)) {
        const entry: FileEntry = { finding: createFindingFromResult(r, uid, pointsById), record: r }
        bucket.uids.add(uid)
        bucket.entries.push(entry)
        if (pid && !bucket.byPointId.has(pid)) bucket.byPointId.set(pid, entry)
      }
    }
  })

  const hasResultsVersion = detail?.results_version != null
  const mergeDerivedList = (list: SpecialFindingItem[] | undefined, kind: 'cross' | 'noncontract') => {
    ;(list ?? []).forEach((f, idx) => {
      const pid = f.point_id?.trim() || ''
      const backed = pid ? resultsByPointId.get(pid) : undefined
      const targetFileIds = new Set<string>()
      for (const c of f.citations ?? []) {
        if (c.snapshot_file_id) targetFileIds.add(c.snapshot_file_id)
      }
      for (const fileId of targetFileIds) {
        const bucket = ensureBucket(fileId)
        const pointMirror = pid ? bucket.byPointId.get(pid) : undefined
        const mirror =
          pointMirror && isSpecialMirror(f, pointMirror.record)
            ? pointMirror
            : bucket.entries.find((entry) => isSpecialMirror(f, entry.record))
        if (mirror) {
          if (!mirror.finding.specialTags.includes(kind)) mirror.finding.specialTags.push(kind)
          continue
        }
        const uid = `derived:${kind}:${specialEntryId(pid, idx, hasResultsVersion)}`
        if (!bucket.uids.has(uid)) {
          const entry: FileEntry = { finding: createFindingFromSpecial(f, kind, uid, backed), record: f }
          bucket.uids.add(uid)
          bucket.entries.push(entry)
          if (pid && !bucket.byPointId.has(pid)) bucket.byPointId.set(pid, entry)
        }
      }
    })
  }

  mergeDerivedList(detail?.cross_findings, 'cross')
  mergeDerivedList(detail?.non_contract_items, 'noncontract')

  const out = new Map<string, LinkedFinding[]>()
  for (const [fileId, bucket] of perFile.entries()) {
    out.set(fileId, bucket.entries.map((e) => e.finding))
  }
  return out
}

export function buildBasisCitationsByFileId(
  detail: AuditDetailResponse | null,
  resultsByPointId: Map<string, AuditResultItem>,
): Map<string, ContractBasisCitationEntry[]> {
  const out = new Map<string, ContractBasisCitationEntry[]>()
  const pushBasis = (fileId: string, entry: ContractBasisCitationEntry) => {
    if (!fileId) return
    let arr = out.get(fileId)
    if (!arr) {
      arr = []
      out.set(fileId, arr)
    }
    if (!arr.some((x) => x.pointCode === entry.pointCode && sameCitation(x.citation, entry.citation))) {
      arr.push(entry)
    }
  }

  ;(detail?.results ?? []).forEach((r, rIdx) => {
    const fileCitations = r.citations ?? []
    fileCitations.forEach((c, cIdx) => {
      if (!c.snapshot_file_id) return
      const qm = extractCitationQuoteSnippet(c.quote)
      pushBasis(c.snapshot_file_id, {
        uid: `res:${r.point_id || rIdx}:${cIdx}`,
        pointId: r.point_id || undefined,
        pointCode: visibleRuleCode(r.code),
        pointTitle: displayRuleTitle(r.title, r.code),
        sourceLabel: '审核点条款对照',
        contractBasis: r.contract_basis || '',
        reason: r.reason || '',
        citation: c,
        quoteFull: qm.full,
        quotePreview: qm.preview,
        allCitations: fileCitations,
      })
    })
  })

  const appendSpecialBasis = (
    list: SpecialFindingItem[] | undefined,
    prefix: string,
    fallbackTitle: string,
    sourceLabel: string,
  ) => {
    ;(list ?? []).forEach((f, fIdx) => {
      const fileCitations = f.citations ?? []
      const pid = (f.point_id ?? '').trim()
      const backed = pid ? resultsByPointId.get(pid) : undefined
      fileCitations.forEach((c, cIdx) => {
        if (!c.snapshot_file_id) return
        const qm = extractCitationQuoteSnippet(c.quote)
        pushBasis(c.snapshot_file_id, {
          uid: `${prefix}:${fIdx}:${cIdx}`,
          pointId: pid || undefined,
          pointCode: visibleRuleCode(backed?.code),
          pointTitle: displayRuleTitle(f.title || backed?.title, backed?.code) || fallbackTitle,
          sourceLabel,
          contractBasis: '',
          reason: f.reason || '',
          citation: c,
          quoteFull: qm.full,
          quotePreview: qm.preview,
          allCitations: fileCitations,
        })
      })
    })
  }
  appendSpecialBasis(detail?.cross_findings, 'cross', '跨材料矛盾', '跨材料对照引用')
  appendSpecialBasis(detail?.non_contract_items, 'extra', '非合同项', '合同范围对照引用')
  return out
}

function buildFileScopedFinding(
  finding: LinkedFinding,
  fileId: string,
  indexInFile: number,
  contractFileIdSet: Set<string>,
  deliveryFileNameById: Map<string, string>,
): FileScopedFinding {
  const inFileCitations = finding.citations.filter((c) => c.snapshot_file_id === fileId)
  const locators: string[] = []
  for (const c of inFileCitations) {
    const lbl = (c.locator_label ?? '').trim()
    if (lbl && !locators.includes(lbl)) locators.push(lbl)
  }
  if (locators.length === 0 && inFileCitations.length > 0) locators.push('本文件片段')

  const preferred =
    inFileCitations.find((c) => !isTableHeaderOnlyCitation(c) && Boolean((c.quote ?? '').trim())) ??
    inFileCitations.find((c) => Boolean((c.quote ?? '').trim()))
  const quoteMeta = preferred ? extractCitationQuoteSnippet(preferred.quote) : { full: '', preview: '' }

  const citedDeliveryIds = new Set<string>()
  for (const c of finding.citations) {
    if (c.snapshot_file_id && !contractFileIdSet.has(c.snapshot_file_id) && deliveryFileNameById.has(c.snapshot_file_id)) {
      citedDeliveryIds.add(c.snapshot_file_id)
    }
  }

  const fileCheck = fileCheckFor(finding.fileChecks, fileId)
  const hasFileScope = Boolean(finding.fileChecks || finding.checkMethod || finding.reviewGroup)
  const verdict = fileCheck && verdictRank(fileCheck.verdict) < verdictRank(finding.verdict)
    ? fileCheck.verdict
    : finding.verdict
  const relation: FileFindingRelation =
    verdict === 'fail' ? 'associated_fail'
      : verdict === 'missing' ? 'associated_missing'
        : verdict === 'doubt' ? 'doubt'
          : verdict === 'incomplete' ? 'incomplete'
            : verdict === 'pass' ? 'pass'
              : 'not_applicable'

  const vis = relationVisualMeta(relation)
  return {
    ...finding,
    indexInFile,
    fileCheck,
    hasFileScope,
    priority: verdictRank(verdict),
    relation,
    relationLabel: vis.label,
    relationCls: vis.cls,
    relationIcon: vis.icon,
    isActionable: vis.isActionable,
    inFileCitations,
    inFileLocators: locators,
    inFileSnippet: quoteMeta.full,
    distinctDeliveryCount: citedDeliveryIds.size,
  }
}

export function buildPackageFiles(
  snapshotRows: SnapshotRow[],
  findingsByFileId: Map<string, LinkedFinding[]>,
  basisCitationsByFileId: Map<string, ContractBasisCitationEntry[]>,
  contractFileIdSet: Set<string>,
  deliveryFileNameById: Map<string, string>,
): PackageFileItem[] {
  return snapshotRows.map((row, idx) => {
    const fileId = snapshotFileId(row)
    const name = snapshotName(row)
    const { extKey, extLabel } = detectFileExt(name)
    const { dirPath, subPathDisplay, memberRelPath, isUnsavedDir } = buildSnapshotDirInfo(row)
    const shortDisambigDir = buildShortDisambigDir(dirPath, isUnsavedDir)
    const canonicalFullPath = buildCanonicalFullPath(dirPath, name, isUnsavedDir, row.archive_path || '', memberRelPath, row.bucket)
    const resolvedReadability = resolveMaterialReadability(row)
    const readabilityKey = normalizeReadability(row, resolvedReadability)
    const warnings = resolvedReadability.warnings
    const statsParts = [resolvedReadability.pagesText, resolvedReadability.charCountText].filter(Boolean)

    if (row.bucket === 'contract') {
      const basisCitations = fileId ? [...(basisCitationsByFileId.get(fileId) ?? [])] : []
      const contractRank =
        resolvedReadability.state === 'unreadable' || readabilityKey === 'failed' ? 10
          : resolvedReadability.state === 'partial' ? 20
            : basisCitations.length > 0 ? 30 : 40
      return markRaw({
        uid: `contract:${fileId || idx}`,
        fileId,
        name,
        bucket: 'contract' as const,
        extKey,
        extLabel,
        dirPath,
        subPathDisplay,
        shortDisambigDir,
        canonicalFullPath,
        memberRelPath,
        isUnsavedDir,
        archivePath: row.archive_path || '',
        purposeLabel: '合同依据',
        parseStatus: row.parse_status || '',
        readabilityKey,
        resolvedReadability,
        shortVolumeText: statsParts.join(' · ') || resolvedReadability.statusLabel,
        readNote: resolvedReadability.summaryText,
        warnings,
        scopedFindings: [],
        actionableFindings: [],
        passFindings: [],
        notApplicableCount: 0,
        basisCitations,
        dispositionKey: null,
        dispositionBadge: null,
        sortRank: contractRank,
        raw: row,
      })
    }

    const baseFindings = fileId ? [...(findingsByFileId.get(fileId) ?? [])] : []
    const scopedFindings = baseFindings.map((f, fIdx) =>
      buildFileScopedFinding(f, fileId, fIdx, contractFileIdSet, deliveryFileNameById),
    )
    scopedFindings.sort((a, b) => a.priority - b.priority || verdictRank(a.fileCheck?.verdict ?? '') - verdictRank(b.fileCheck?.verdict ?? ''))
    scopedFindings.forEach((sf, newIdx) => { sf.indexInFile = newIdx })

    const actionableFindings = scopedFindings.filter((sf) => sf.isActionable)
    const passFindings = scopedFindings.filter((sf) => sf.relation === 'pass')
    const notApplicableCount = scopedFindings.filter((sf) => sf.relation === 'not_applicable').length

    const hasFail = actionableFindings.some((sf) => sf.relation === 'associated_fail')
    const hasMissing = actionableFindings.some((sf) => sf.relation === 'associated_missing')
    const hasDoubtOrIncomplete = actionableFindings.some((sf) => sf.relation === 'doubt' || sf.relation === 'incomplete')
    const isUnreadOrFailed = readabilityKey === 'failed' || resolvedReadability.state === 'unreadable'
    const isPartialRead = readabilityKey === 'parsed_with_warning' || resolvedReadability.state === 'partial' || warnings.length > 0

    let dispositionKey: DeliveryDispositionKey = 'uncited_readable'
    let dispositionBadge: { label: string; cls: string; icon: Component } = {
      label: notApplicableCount > 0 ? '仅关联不适用项' : '已解析未引用',
      cls: 'disp-neutral',
      icon: Document,
    }
    let sortRank = 40

    if (hasFail || hasMissing) {
      dispositionKey = 'associated_issue'
      const issue = actionableFindings.find((sf) => sf.fileCheck?.verdict === 'fail' || sf.fileCheck?.verdict === 'missing')
      if (!issue && actionableFindings.every((sf) => sf.hasFileScope)) {
        dispositionBadge = { label: '关联全批问题', cls: 'disp-neutral', icon: InfoFilled }
      } else {
        dispositionBadge = hasFail
          ? { label: '关联不符项', cls: 'disp-fail', icon: CircleCloseFilled }
          : { label: '关联缺项', cls: 'disp-missing', icon: WarningFilled }
      }
      sortRank = hasFail ? 10 : 12
    } else if (isUnreadOrFailed) {
      dispositionKey = 'unread_failed'
      dispositionBadge = { label: resolvedReadability.showZeroChars ? '未取得正文' : '读取失败', cls: 'disp-fail', icon: CircleCloseFilled }
      sortRank = 20
    } else if (hasDoubtOrIncomplete || isPartialRead) {
      dispositionKey = 'manual_review'
      dispositionBadge = { label: hasDoubtOrIncomplete ? '关联待核项' : '解析受限 · 待核', cls: 'disp-review', icon: QuestionFilled }
      sortRank = hasDoubtOrIncomplete ? 18 : 24
    } else if (readabilityKey === 'raw_only') {
      dispositionKey = 'raw_only'
      dispositionBadge = { label: '仅原件', cls: 'disp-raw', icon: Box }
      sortRank = 50
    } else if (passFindings.length > 0) {
      dispositionKey = 'pass_only'
      dispositionBadge = passFindings.some((sf) => sf.hasFileScope && !sf.fileCheck)
        ? { label: '仅全批结论', cls: 'disp-neutral', icon: InfoFilled }
        : { label: '仅通过项引用', cls: 'disp-pass', icon: Check }
      sortRank = 30
    }

    let shortVolumeText = statsParts.join(' · ')
    if (isUnreadOrFailed) {
      shortVolumeText = [resolvedReadability.pagesText, resolvedReadability.showZeroChars ? '0 字' : '读取失败'].filter(Boolean).join(' · ') || '未取得正文'
    } else if (readabilityKey === 'raw_only') {
      shortVolumeText = '仅保留原件'
    } else if (!shortVolumeText) {
      shortVolumeText = extKey === 'XLSX' || extKey === 'CSV' ? '表格已解析' : '正文已解析'
    }

    const purpose = materialPurposeLabel(row.purpose)
    let readNote = purpose
    if (resolvedReadability.showZeroChars) readNote = `${resolvedReadability.summaryText} · ${purpose}`
    else if (warnings.length > 0) readNote = warnings.join('；')
    else if (readabilityKey === 'failed') readNote = resolvedReadability.reason || '文件损坏或解析失败，无法读取正文'
    else if (readabilityKey === 'raw_only') readNote = '仅保留原件归档，未提取正文'
    else if (extKey === 'XLSX' || extKey === 'CSV') readNote = `表格正文已解析 · ${purpose}`
    else readNote = statsParts.length ? `${statsParts.join(' · ')} · ${purpose}` : `正文已解析 · ${purpose}`

    return markRaw({
      uid: `material:${fileId || idx}`,
      fileId,
      name,
      bucket: 'material' as const,
      extKey,
      extLabel,
      dirPath,
      subPathDisplay,
      shortDisambigDir,
      canonicalFullPath,
      memberRelPath,
      isUnsavedDir,
      archivePath: row.archive_path || '',
      purposeLabel: purpose,
      parseStatus: row.parse_status || (readabilityKey === 'parsed' ? 'parsed' : 'raw_only'),
      readabilityKey,
      resolvedReadability,
      shortVolumeText,
      readNote,
      warnings,
      scopedFindings,
      actionableFindings,
      passFindings,
      notApplicableCount,
      basisCitations: [],
      dispositionKey,
      dispositionBadge,
      sortRank,
      raw: row,
    })
  })
}

export function comparePackageFiles(a: PackageFileItem, b: PackageFileItem): number {
  if (a.sortRank !== b.sortRank) return a.sortRank - b.sortRank
  const byName = zhNaturalCollator.compare(a.name, b.name)
  return byName !== 0 ? byName : zhNaturalCollator.compare(a.dirPath, b.dirPath)
}

export function buildDirectoryNodes(
  deliveryFiles: PackageFileItem[],
  contractFiles: PackageFileItem[],
): DirectoryNode[] {
  const deliveryDirCounts = new Map<string, number>()
  const contractDirCounts = new Map<string, number>()
  const parentDirsWithChildren = new Set<string>()
  const knownArchiveNodeKeys = new Set<string>()

  const registerFiles = (files: PackageFileItem[], countsMap: Map<string, number>) => {
    for (const f of files) {
      const parts = f.dirPath.split('/').filter(Boolean)
      const explicitArchive = (f.raw.archive_name ?? '').trim()
      let acc = ''
      for (let i = 0; i < parts.length; i += 1) {
        const seg = parts[i]!
        const prev = acc
        acc = acc ? `${acc}/${seg}` : seg
        if (i >= 1) {
          countsMap.set(acc, (countsMap.get(acc) ?? 0) + 1)
          if (i >= 2 && prev) parentDirsWithChildren.add(prev)
          if (explicitArchive && seg === explicitArchive) knownArchiveNodeKeys.add(acc)
        }
      }
    }
  }
  registerFiles(deliveryFiles, deliveryDirCounts)
  registerFiles(contractFiles, contractDirCounts)

  const sortedDeliveryPaths = Array.from(deliveryDirCounts.keys()).sort((a, b) => a.localeCompare(b, 'zh-CN', { numeric: true }))
  const sortedContractPaths = Array.from(contractDirCounts.keys()).sort((a, b) => a.localeCompare(b, 'zh-CN', { numeric: true }))

  const leafFreq = new Map<string, number>()
  for (const path of [...sortedDeliveryPaths, ...sortedContractPaths]) {
    const segs = path.split('/')
    const leaf = segs[segs.length - 1] ?? path
    leafFreq.set(leaf, (leafFreq.get(leaf) ?? 0) + 1)
  }

  const buildFolderNode = (path: string, countsMap: Map<string, number>, isContract: boolean): DirectoryNode => {
    const segs = path.split('/')
    const leaf = segs[segs.length - 1] || path
    const rootFallback = isContract ? CONTRACT_ROOT_KEY : DELIVERY_ROOT_KEY
    const parentLabel = segs.length > 2 ? segs.slice(1, -1).join('/') : rootFallback
    const parentSeg = segs.length > 2 ? segs[segs.length - 2] || '' : ''
    const fullDisplayPath = path.replace(/\//g, ' / ')
    const isArchiveNode = ARCHIVE_CONTAINER_EXT_RE.test(leaf) || knownArchiveNodeKeys.has(path)

    let ancestorArchiveName = ''
    let parentIsArchive = false
    for (let i = 1; i < segs.length - 1; i += 1) {
      const seg = segs[i]!
      const prefix = segs.slice(0, i + 1).join('/')
      if (ARCHIVE_CONTAINER_EXT_RE.test(seg) || knownArchiveNodeKeys.has(prefix)) {
        ancestorArchiveName = seg
        if (i === segs.length - 2) parentIsArchive = true
      }
    }

    const isArchiveInnerDir = !isArchiveNode && Boolean(ancestorArchiveName)
    const parentArchiveStem = parentIsArchive ? stripArchiveExt(parentSeg) : ''
    const isSameNameInnerDir =
      isArchiveInnerDir && parentIsArchive && Boolean(parentArchiveStem) && (leaf === parentSeg || leaf === parentArchiveStem)

    let typeTag = ''
    let tooltip = `目录：${fullDisplayPath}`
    if (isArchiveNode) {
      const fmt = archiveTypeLabel(leaf)
      typeTag = fmt
      tooltip = `${fmt} 压缩包：${fullDisplayPath}`
    } else if (isArchiveInnerDir) {
      const fmt = archiveTypeLabel(ancestorArchiveName)
      typeTag = isSameNameInnerDir ? '包内目录' : ''
      tooltip = `${fmt} 内层目录：${fullDisplayPath}`
    }

    return markRaw({
      key: path,
      label: leaf,
      parentLabel,
      showParentHint: !isSameNameInnerDir && (leafFreq.get(leaf) ?? 0) > 1,
      depth: segs.length,
      hasChildren: parentDirsWithChildren.has(path),
      count: countsMap.get(path) ?? 0,
      kind: 'folder' as const,
      isContract,
      isArchiveNode,
      isArchiveInnerDir,
      isSameNameInnerDir,
      typeTag,
      tooltip,
    })
  }

  const nodes: DirectoryNode[] = [
    markRaw({
      key: OVERVIEW_DIR_KEY,
      label: '本次审核（总览）',
      parentLabel: '',
      showParentHint: false,
      depth: 0,
      hasChildren: true,
      count: null,
      kind: 'overview',
      isContract: false,
      isArchiveNode: false,
      isArchiveInnerDir: false,
      isSameNameInnerDir: false,
      typeTag: '',
      tooltip: '本次审核（总览）',
    }),
    markRaw({
      key: DELIVERY_ROOT_KEY,
      label: `验收材料（${deliveryFiles.length}）`,
      parentLabel: '',
      showParentHint: false,
      depth: 1,
      hasChildren: sortedDeliveryPaths.length > 0,
      count: null,
      kind: 'delivery_root',
      isContract: false,
      isArchiveNode: false,
      isArchiveInnerDir: false,
      isSameNameInnerDir: false,
      typeTag: '',
      tooltip: `验收材料（${deliveryFiles.length}）`,
    }),
  ]
  for (const path of sortedDeliveryPaths) nodes.push(buildFolderNode(path, deliveryDirCounts, false))
  nodes.push(
    markRaw({
      key: CONTRACT_ROOT_KEY,
      label: `合同依据（${contractFiles.length}）`,
      parentLabel: '',
      showParentHint: false,
      depth: 1,
      hasChildren: sortedContractPaths.length > 0,
      count: null,
      kind: 'contract_root',
      isContract: true,
      isArchiveNode: false,
      isArchiveInnerDir: false,
      isSameNameInnerDir: false,
      typeTag: '',
      tooltip: `合同依据（${contractFiles.length}）`,
    }),
  )
  for (const path of sortedContractPaths) nodes.push(buildFolderNode(path, contractDirCounts, true))
  return nodes
}
