import type {
  ContractFileBrief,
  ImageGapItem,
  MaterialReadability,
  MaterialReadabilityState,
  SelectionInfo,
} from '../api/types'

export type { ImageGapItem, MaterialReadability, MaterialReadabilityState }

export type ImageLocatorStyle = 'embedded' | 'di_tu' | 'tu' | 'tupian'

export interface ParsedImageLocator {
  index: number
  style: ImageLocatorStyle
  label: string
  fullLabel: string
  rest: string
}

const wordDocument = /\.docx?$/i
const supportedEmbeddedReview = /\.(docx|xlsx|pptx)$/i
const imageLocatorPattern = /^(嵌入图片|图片|第|图)\s*(\d+)\s*(图)?(?:\s*[（(]([^）)]*)[）)])?\s*(.*)$/

const DEFAULT_IMAGE_GAP_REMEDIATION =
  '请下载原件核对，或在 Office 中将矢量图转为 PNG/JPG 或导出为 PDF 后重新上传解析。'

function normalizeImageGaps(raw: unknown): ImageGapItem[] {
  if (!Array.isArray(raw)) return []
  return raw.filter((item): item is ImageGapItem => Boolean(item && typeof item === 'object'))
}

function imageGapFigureIndex(gap: ImageGapItem): number {
  if (typeof gap.figure_index === 'number' && Number.isSafeInteger(gap.figure_index) && gap.figure_index > 0) {
    return gap.figure_index
  }
  const parsed = parseImageLocator(gap.locator_label)
  return parsed ? parsed.index : 0
}

function imageGapFormatTag(gap: ImageGapItem): string {
  const raw = typeof gap.format === 'string' ? gap.format.trim().replace(/^\./, '').toUpperCase() : ''
  if (raw) return raw
  if (gap.reason_code === 'unsupported_vector_emf') return 'EMF'
  if (gap.reason_code === 'unsupported_vector_wmf') return 'WMF'
  if (gap.reason_code === 'unsupported_vector_svg') return 'SVG'
  return ''
}

function formatImageGapSummary(gaps: ImageGapItem[], style: ImageLocatorStyle = 'embedded'): string {
  if (!gaps.length) return ''
  const indices = new Set<number>()
  const formats: string[] = []
  const seenFmt = new Set<string>()
  for (const gap of gaps) {
    const idx = imageGapFigureIndex(gap)
    if (idx > 0) indices.add(idx)
    const fmt = imageGapFormatTag(gap)
    if (fmt && !seenFmt.has(fmt)) {
      seenFmt.add(fmt)
      formats.push(fmt)
    }
  }
  const locLabel = indices.size > 0
    ? shortImages(indices, style)
    : gaps.length === 1 && (gaps[0].locator_label ?? '').trim()
      ? (gaps[0].locator_label ?? '').trim()
      : '部分嵌入图片'
  const fmtSuffix = formats.length ? `（${formats.join('/')}）` : ''
  return `${joinLocatorText(locLabel, '无法直接解码')}${fmtSuffix}`
}

function formatImageGapRemediation(gaps: ImageGapItem[]): string {
  if (!gaps.length) return ''
  for (const gap of gaps) {
    const text = typeof gap.remediation === 'string' ? gap.remediation.trim() : ''
    if (text) return text
  }
  return DEFAULT_IMAGE_GAP_REMEDIATION
}

function isEmbeddedOfficeDocument(
  item?: { name?: string | null; display_filename?: string | null; archive_path?: string | null } | null,
): boolean {
  const candidate = (item?.name || item?.display_filename || item?.archive_path || '').trim()
  return Boolean(candidate && (wordDocument.test(candidate) || supportedEmbeddedReview.test(candidate)))
}

export function isWordDocument(
  item?: { name?: string | null; display_filename?: string | null; archive_path?: string | null } | null,
): boolean {
  const candidate = (item?.name || item?.display_filename || item?.archive_path || '').trim()
  return Boolean(candidate && wordDocument.test(candidate))
}

export function parseImageLocator(text?: string | null): ParsedImageLocator | null {
  const trimmed = (text ?? '').trim()
  if (!trimmed) return null
  const match = imageLocatorPattern.exec(trimmed)
  if (!match) return null
  const [, prefix, numText, suffix, caption, rest] = match
  if (prefix === '第' && suffix !== '图') return null
  if (prefix !== '第' && suffix) return null
  const index = Number.parseInt(numText, 10)
  if (!Number.isSafeInteger(index) || index <= 0) return null
  let style: ImageLocatorStyle = 'embedded'
  let label = `嵌入图片 ${index}`
  if (prefix === '第') {
    style = 'di_tu'
    label = `第 ${index} 图`
  } else if (prefix === '图') {
    style = 'tu'
    label = `图 ${index}`
  } else if (prefix === '图片') {
    style = 'tupian'
    label = `图片 ${index}`
  }
  const cleanCaption = (caption ?? '').trim()
  const fullLabel = cleanCaption ? `${label}（${cleanCaption}）` : label
  return { index, style, label, fullLabel, rest: (rest ?? '').trim() }
}

function isSelectionImageRest(rest: string): boolean {
  return rest.includes('复选框待核')
}

function isSelectionImageWarning(warning: string): boolean {
  const parsed = parseImageLocator(warning)
  return Boolean(parsed && isSelectionImageRest(parsed.rest))
}

function joinLocatorText(label: string, suffix: string): string {
  if (!label) return suffix
  return /\d$/.test(label) ? `${label} ${suffix}` : `${label}${suffix}`
}

type SelectionSummaryInput = SelectionInfo & {
  name?: string | null
  display_filename?: string | null
  archive_path?: string | null
  warnings?: string[] | null
  image_gaps?: ImageGapItem[] | null
}

const selectionPageWarning = /^第\s*(\d+)\s*页\s*复选框待核（识读）/
const otherPageWarning = /^第\s*(\d+)\s*页\s*(?:扫描内容待人工复核|需要视觉模型或 OCR 识读|解析异常)/

function inspectWarningLocators(item?: SelectionSummaryInput | null) {
  const warnings = normalizeWarnings(item?.warnings)
  const imageGaps = normalizeImageGaps(item?.image_gaps)
  const pageSelection = new Set<number>()
  const pageOther = new Set<number>()
  const imageSelection = new Set<number>()
  const imageOther = new Set<number>()
  let imageStyle: ImageLocatorStyle = 'embedded'
  let sawStyle = false

  for (const w of warnings) {
    const img = parseImageLocator(w)
    if (img) {
      if (!sawStyle) {
        imageStyle = img.style
        sawStyle = true
      }
      if (isSelectionImageRest(img.rest)) {
        imageSelection.add(img.index)
      } else {
        imageOther.add(img.index)
      }
      continue
    }
    const selPage = selectionPageWarning.exec(w)
    if (selPage && +selPage[1] > 0) {
      pageSelection.add(+selPage[1])
      continue
    }
    const otherPage = otherPageWarning.exec(w)
    if (otherPage && +otherPage[1] > 0) {
      pageOther.add(+otherPage[1])
    }
  }

  for (const gap of imageGaps) {
    const idx = imageGapFigureIndex(gap)
    if (idx > 0) imageOther.add(idx)
  }

  const isWord = isWordDocument(item)
  const hasImageWarnings = imageSelection.size > 0 || imageOther.size > 0
  const hasPendingFigures = Boolean(
    item?.checkbox_review?.pending_figures?.some(n => Number.isSafeInteger(n) && n > 0),
  )
  const usesImageLocators =
    isWord ||
    ((hasImageWarnings || hasPendingFigures || imageGaps.length > 0) &&
      pageSelection.size === 0 &&
      pageOther.size === 0)

  return {
    warnings,
    imageGaps,
    isWord,
    hasImageWarnings,
    usesImageLocators,
    imageStyle,
    pageSelection,
    pageOther,
    imageSelection,
    imageOther,
  }
}

export function selectionIssue(item?: SelectionSummaryInput | null): string {
  if (item?.checkbox_state === 'legacy') return '旧版未核对复选框'
  const review = item?.checkbox_review
  if (
    item?.checkbox_state === 'pending' ||
    review?.unknown ||
    review?.pending_images ||
    review?.pending_items ||
    review?.pending_figures?.length
  ) {
    return '复选框待核'
  }
  if (review?.pending_pages?.length) {
    const loc = inspectWarningLocators(item)
    if (loc.usesImageLocators && loc.imageSelection.size === 0 && loc.imageOther.size > 0) {
      if (review.pending_pages.every(n => loc.imageOther.has(n))) {
        return ''
      }
    }
    return '复选框待核'
  }
  return ''
}

function selectionPages(item?: SelectionSummaryInput | null) {
  const pages = new Set(item?.checkbox_review?.pending_pages?.filter(n => Number.isSafeInteger(n) && n > 0))
  for (const warning of item?.warnings ?? []) {
    const match = selectionPageWarning.exec(warning)
    if (match && +match[1] > 0) pages.add(+match[1])
  }
  return pages
}

function shortPages(pages: Set<number>): string {
  return pages.size > 3 ? `${pages.size} 页` : formatReviewPages([...pages])
}

function shortImages(images: Set<number>, style: ImageLocatorStyle = 'embedded'): string {
  if (images.size > 3) {
    return style === 'embedded' ? `${images.size} 幅嵌入图片` : `${images.size} 幅图`
  }
  return formatReviewImages([...images], style)
}

export function selectionNote(item?: SelectionSummaryInput | null): string {
  const review = item?.checkbox_review
  const issue = selectionIssue(item)
  if (!review || !review.version) return issue
  const loc = inspectWarningLocators(item)
  const counts: string[] = []
  if (loc.usesImageLocators) {
    const images = new Set<number>()
    for (const n of review.pending_figures ?? []) {
      if (Number.isSafeInteger(n) && n > 0) images.add(n)
    }
    for (const n of review.pending_pages ?? []) {
      if (Number.isSafeInteger(n) && n > 0) images.add(n)
    }
    for (const idx of loc.imageSelection) images.add(idx)
    if (issue && images.size) {
      const label = shortImages(images, loc.imageStyle)
      if (review.pending_items) {
        counts.push(images.size > review.pending_items
          ? `${joinLocatorText(label, '待核')}，已定位 ${review.pending_items} 处，其余选项数量待确认`
          : `${joinLocatorText(label, `有 ${review.pending_items} 处选项待确认`)}`)
      } else if (review.pending_items == null && !review.pending_pages && !review.pending_figures) {
        counts.push(`旧版识读有 ${images.size} 幅图片需要重新核对，选项数量待确认`)
      } else {
        counts.push(joinLocatorText(label, '需要核对，选项数量待确认'))
      }
    } else {
      if (review.checked || review.unchecked) counts.push(`已勾选 ${review.checked}，未勾选 ${review.unchecked}`)
      if (review.pending_items) counts.push(`${review.pending_items} 处选项待确认`)
      if (review.pending_images) counts.push(`${review.pending_images} 幅图像待核`)
    }
  } else {
    const pages = selectionPages(item)
    if (issue && pages.size) {
      if (review.pending_items) {
        counts.push(pages.size > review.pending_items
          ? `${shortPages(pages)}待核，已定位 ${review.pending_items} 处，其余选项数量待确认`
          : `${shortPages(pages)}有 ${review.pending_items} 处选项待确认`)
      } else if (review.pending_items == null && !review.pending_pages) {
        counts.push(`旧版识读有 ${pages.size} 页需要重新核对，选项数量待确认`)
      } else {
        counts.push(`${shortPages(pages)}需要重新核对，选项数量待确认`)
      }
    } else {
      if (review.checked || review.unchecked) counts.push(`已勾选 ${review.checked}，未勾选 ${review.unchecked}`)
      if (review.pending_items) counts.push(`${review.pending_items} 处选项待确认`)
      if (review.pending_images) counts.push(`${review.pending_images} 幅图像待核`)
    }
  }
  if (review.unknown && review.unknown !== review.pending_items) counts.push(`状态不明 ${review.unknown}`)
  if (review.confirmed) counts.push(`人工确认 ${review.confirmed} 个`)
  return counts.length ? (issue || '复选框') + ' · ' + counts.join('，') : issue
}

// Older scans have only pending_images and machine warnings. A missing
// location must not turn a page count into a claimed number of options.
const supportedScan = /\.(pdf|png|jpe?g|bmp|tiff?|webp)$/i

export function canRetrySelections(file: ContractFileBrief): boolean {
  if (isWordDocument(file) || !supportedScan.test(file.name)) return false
  const review = file.checkbox_review
  if (typeof review?.can_redetect === 'boolean') return review.can_redetect
  return Boolean(review?.pending_images || file.warnings?.some(w => w.includes('复选框待核（识读）')))
}

export function hasSelectionReview(file: ContractFileBrief): boolean {
  const review = file.checkbox_review
  if (supportedEmbeddedReview.test(file.name)) {
    return Boolean(
      review?.confirmed ||
      review?.pending_items ||
      review?.pending_figures?.length ||
      review?.pending_images,
    )
  }
  if (isWordDocument(file) || !supportedScan.test(file.name)) return false
  return Boolean(review?.confirmed || review?.pending_items || review?.pending_pages?.length || canRetrySelections(file))
}

export function formatCheckboxItemLocation(
  item: { page?: number | null; locator_label?: string | null; figure_index?: number | null },
  file?: { name?: string | null; display_filename?: string | null; archive_path?: string | null; warnings?: string[] | null } | null,
): string {
  const explicit = (item.locator_label ?? '').trim()
  if (explicit) return explicit
  const fig =
    typeof item.figure_index === 'number' && Number.isSafeInteger(item.figure_index) && item.figure_index > 0
      ? item.figure_index
      : 0
  if (fig > 0) {
    for (const w of file?.warnings ?? []) {
      const parsed = parseImageLocator(w)
      if (parsed && parsed.index === fig) return parsed.fullLabel
    }
    return `嵌入图片 ${fig}`
  }
  const num = typeof item.page === 'number' && Number.isSafeInteger(item.page) && item.page > 0 ? item.page : 0
  if (isEmbeddedOfficeDocument(file)) {
    if (num > 0) {
      for (const w of file?.warnings ?? []) {
        const parsed = parseImageLocator(w)
        if (parsed && parsed.index === num) return parsed.fullLabel
      }
      return `嵌入图片 ${num}`
    }
    return '嵌入图片'
  }
  return num > 0 ? `第 ${num} 页` : '未定位页面'
}

export interface ReadabilityLikeItem extends SelectionInfo {
  name?: string | null
  display_filename?: string | null
  archive_path?: string | null
  readability?: MaterialReadability | null
  parse_status?: string | null
  pages?: number | null
  char_count?: number | null
  warnings?: string[] | null
  image_gaps?: ImageGapItem[] | null
}

export interface ResolvedReadability {
  state: MaterialReadabilityState
  pages: number | null
  charCount: number | null
  pendingScanPages: number
  manualReviewPageLabel: string
  usesImageLocators: boolean
  explicitReason: string
  reason: string
  warnings: string[]
  imageGaps: ImageGapItem[]
  imageGapHint: string
  isCompletedParse: boolean
  showZeroChars: boolean
  selectionWarning: string
  selectionHint: string
  statusLabel: string
  charCountText: string
  pagesText: string
  summaryText: string
}

export interface ReparseZeroDiagnosis {
  title: string
  reason: string
  nextStep: string
}

export interface ContractReadabilityEntry<T> {
  item: T
  name: string
  resolved: ResolvedReadability
}

export interface ContractReadabilitySummary<T> {
  totalCount: number
  entries: Array<ContractReadabilityEntry<T>>
  unreadableItems: T[]
  partialItems: T[]
  readableItems: T[]
  processingItems: T[]
  unavailableItems: T[]
  unreadableEntries: Array<ContractReadabilityEntry<T>>
  partialEntries: Array<ContractReadabilityEntry<T>>
  allUnreadable: boolean
  someUnreadableSomeReadable: boolean
  hasUnreadable: boolean
  hasPartial: boolean
  hasProcessing: boolean
  requiresExplicitAck: boolean
  badgeLabel: '' | '合同依据不足' | '部分合同依据受限' | '部分页未识读' | '部分图片未识读' | '复选框待核'
  headline: string
  detailLines: string[]
  ackLabel: string
}

const VALID_STATES = new Set<MaterialReadabilityState>([
  'unreadable',
  'partial',
  'readable',
  'processing',
  'unavailable',
])

function toKnownNonNegativeInt(val: unknown): number | null {
  if (typeof val !== 'number' || !Number.isFinite(val) || val < 0) {
    return null
  }
  return Math.trunc(val)
}

function normalizeWarnings(raw: unknown): string[] {
  if (!Array.isArray(raw)) return []
  const out: string[] = []
  for (const item of raw) {
    if (typeof item === 'string') {
      const trimmed = item.trim()
      if (trimmed) out.push(trimmed)
    }
  }
  return out
}

function formatNumberRanges(values?: number[] | null): string[] {
  if (!Array.isArray(values)) return []
  const nums = [...new Set(values.filter(n => Number.isSafeInteger(n) && n > 0))].sort((a, b) => a - b)
  const ranges: string[] = []
  for (let i = 0; i < nums.length; i++) {
    const first = nums[i]
    while (i + 1 < nums.length && nums[i + 1] === nums[i] + 1) i++
    ranges.push(first === nums[i] ? String(first) : `${first}–${nums[i]}`)
  }
  return ranges
}

export function formatReviewPages(pages?: number[] | null): string {
  const ranges = formatNumberRanges(pages)
  return ranges.length ? `第 ${ranges.join('、')} 页` : ''
}

export function formatReviewImages(images?: number[] | null, style: ImageLocatorStyle = 'embedded'): string {
  const ranges = formatNumberRanges(images)
  if (!ranges.length) return ''
  const joined = ranges.join('、')
  switch (style) {
    case 'di_tu': return `第 ${joined} 图`
    case 'tu': return `图 ${joined}`
    case 'tupian': return `图片 ${joined}`
    case 'embedded':
    default: return `嵌入图片 ${joined}`
  }
}

export interface ManualReviewLocationInput {
  name?: string | null
  display_filename?: string | null
  archive_path?: string | null
  pages?: number[] | null
  manual_review_pages?: number[] | null
  warnings?: string[] | null
  image_gaps?: ImageGapItem[] | null
}

export function formatManualReviewLocations(item?: ManualReviewLocationInput | null): string {
  if (!item) return ''
  const rawPages = Array.isArray(item.manual_review_pages)
    ? item.manual_review_pages
    : Array.isArray(item.pages)
      ? item.pages
      : []
  const loc = inspectWarningLocators({
    name: item.name,
    display_filename: item.display_filename,
    archive_path: item.archive_path,
    warnings: item.warnings,
    image_gaps: item.image_gaps,
  })
  if (loc.usesImageLocators) {
    const imageIndices = new Set<number>([...loc.imageOther, ...loc.imageSelection])
    if (imageIndices.size > 0) {
      return shortImages(imageIndices, loc.imageStyle)
    }
    const hasPendingNumeric = rawPages.some(n => Number.isSafeInteger(n) && n > 0)
    return hasPendingNumeric || loc.imageGaps.length > 0 ? '部分嵌入图片' : ''
  }
  return formatReviewPages(rawPages)
}

function extractLegacyScanInfo(warnings: string[]): { pendingPages: number; scanReason: string } {
  const pendingPageSet = new Set<number>()
  let scanReason = ''

  for (const w of warnings) {
    const pageMatch = w.match(/第\s*(\d+)\s*页.*(?:视觉模型|OCR|扫描|未识读|识读)/i)
    if (pageMatch) {
      const pageNum = Number.parseInt(pageMatch[1], 10)
      if (Number.isFinite(pageNum) && pageNum > 0) {
        pendingPageSet.add(pageNum)
      }
      continue
    }
    if (!scanReason && w.startsWith('扫描识读')) {
      scanReason = w
    }
  }

  if (!scanReason) {
    for (const w of warnings) {
      if (/(?:视觉模型|OCR|扫描|未识读|模糊|损坏|加密)/i.test(w)) {
        scanReason = w
        break
      }
    }
  }

  return { pendingPages: pendingPageSet.size, scanReason }
}

function isResolvedReadability(
  val: ResolvedReadability | ReadabilityLikeItem | null | undefined,
): val is ResolvedReadability {
  return Boolean(
    val &&
      typeof val === 'object' &&
      'isCompletedParse' in val &&
      'showZeroChars' in val &&
      'state' in val,
  )
}

export function resolveMaterialReadability(
  item: ReadabilityLikeItem | null | undefined,
): ResolvedReadability {
  const r = item?.readability ?? null
  const parseStatus = typeof item?.parse_status === 'string' ? item.parse_status.trim() : ''
  const loc = inspectWarningLocators(item)
  const warnings = loc.warnings
  const imageGaps = loc.imageGaps
  const { pendingPages: legacyPendingPages, scanReason } = extractLegacyScanInfo(warnings)
  const selectionWarning = selectionIssue(item)
  const review = item?.checkbox_review
  const usesImageLocators = loc.usesImageLocators
  const imageGapSummary = formatImageGapSummary(imageGaps, loc.imageStyle)
  const imageGapHint = formatImageGapRemediation(imageGaps)

  let manualReviewPageLabel = ''
  let selectionHint = ''
  let pendingImageCount = 0
  let otherImageCount = 0

  if (usesImageLocators) {
    const pendingImages = new Set<number>()
    if (selectionWarning) {
      for (const n of review?.pending_figures ?? []) {
        if (Number.isSafeInteger(n) && n > 0) pendingImages.add(n)
      }
      for (const n of review?.pending_pages ?? []) {
        if (Number.isSafeInteger(n) && n > 0) pendingImages.add(n)
      }
      for (const n of loc.imageSelection) pendingImages.add(n)
    }
    const otherImages = new Set<number>(loc.imageOther)
    for (const n of r?.manual_review_pages ?? []) {
      if (Number.isSafeInteger(n) && n > 0 && !pendingImages.has(n)) {
        otherImages.add(n)
      }
    }
    pendingImageCount = pendingImages.size
    otherImageCount = otherImages.size
    manualReviewPageLabel = shortImages(otherImages, loc.imageStyle)
    if (!manualReviewPageLabel && imageGaps.length > 0) {
      manualReviewPageLabel = '部分嵌入图片'
    }
    selectionHint = !selectionWarning || (!pendingImages.size && !review?.pending_items)
      ? ''
      : review?.pending_items
        ? '请点「查看并确认」对照嵌入图片核对选项。'
        : '请对照原件核对相关图片选项，必要时重新解析。'
  } else {
    const pending = selectionWarning ? selectionPages(item) : new Set<number>()
    // manual_review_pages is a union. Remove only checkbox-only pages, preserving
    // independent missing-text or rendering failures even on the same page.
    const otherPages = new Set(r?.manual_review_pages?.filter(page => !pending.has(page)))
    if (pending.size) {
      for (const warning of warnings) {
        const match = otherPageWarning.exec(warning)
        if (match) otherPages.add(+match[1])
      }
    }
    manualReviewPageLabel = pending.size ? shortPages(otherPages) : formatReviewPages(r?.manual_review_pages)
    selectionHint = !selectionWarning || !pending.size ? '' :
      review?.pending_items ? '请点「查看并确认」。' :
      review?.can_redetect === false ? '请核对原件。' : '请点「重新识读疑点」。'
  }

  const rawState =
    r && typeof r.state === 'string' && VALID_STATES.has(r.state as MaterialReadabilityState)
      ? (r.state as MaterialReadabilityState)
      : null

  const rawPages = toKnownNonNegativeInt(r?.pages) ?? toKnownNonNegativeInt(item?.pages)
  const rawChars = toKnownNonNegativeInt(r?.char_count) ?? toKnownNonNegativeInt(item?.char_count)
  const pendingScanPages = usesImageLocators
    ? 0
    : (toKnownNonNegativeInt(r?.pending_scan_pages) ?? legacyPendingPages)

  const sourceReason = typeof r?.reason === 'string' ? r.reason.trim() : ''
  const isSelWarning = usesImageLocators
    ? (w: string) => isSelectionImageWarning(w)
    : (w: string) => selectionPageWarning.test(w)
  const hasSelectionLoc = usesImageLocators ? pendingImageCount > 0 : Boolean(selectionWarning && selectionPages(item).size)
  const firstGapReason = imageGaps.map(g => (g.reason ?? '').trim()).find(Boolean) || ''
  const explicitReason = hasSelectionLoc && (!sourceReason || isSelWarning(sourceReason))
    ? warnings.find(w => !isSelWarning(w)) || firstGapReason || imageGapSummary
    : sourceReason || firstGapReason || imageGapSummary
  const reason = explicitReason || scanReason || warnings[0] || ''

  const isProcessingStatus =
    rawState === 'processing' || parseStatus === 'queued' || parseStatus === 'parsing'

  let state: MaterialReadabilityState
  if (isProcessingStatus) {
    state = 'processing'
  } else if (manualReviewPageLabel || selectionWarning || imageGaps.length > 0) {
    state = rawChars === 0 || rawState === 'unreadable' ? 'unreadable' : 'partial'
  } else if (rawState) {
    state = rawState
  } else if (parseStatus === 'parsed' || parseStatus === 'parsed_with_warning') {
    if (rawChars === 0) {
      state = 'unreadable'
    } else if (
      rawChars !== null &&
      rawChars > 0 &&
      (parseStatus === 'parsed_with_warning' || pendingScanPages > 0)
    ) {
      state = 'partial'
    } else if (rawChars !== null && rawChars > 0) {
      state = 'readable'
    } else {
      state = 'unavailable'
    }
  } else {
    state = 'unavailable'
  }

  const isCompletedParse = state !== 'processing'
  const suppressWordPages = loc.isWord && (
    loc.hasImageWarnings ||
    pendingImageCount > 0 ||
    otherImageCount > 0 ||
    imageGaps.length > 0 ||
    (r?.manual_review_pages?.length ?? 0) > 0 ||
    (r?.pending_scan_pages ?? 0) > 0
  )
  const pages = !suppressWordPages && rawPages !== null && rawPages > 0 ? rawPages : null

  // Only treat charCount = 0 as a known zero when parsing has completed and readability is not unavailable
  const charCount =
    !isCompletedParse || state === 'unavailable'
      ? rawChars !== null && rawChars > 0
        ? rawChars
        : null
      : rawChars

  const showZeroChars =
    isCompletedParse && state !== 'unavailable' && charCount === 0

  const pagesText = pages !== null && pages > 0 ? `${pages} 页` : ''
  const charCountText = showZeroChars
    ? '0 字'
    : charCount !== null && charCount > 0
      ? `${charCount.toLocaleString('en-US')} 个字符`
      : ''

  let statusLabel = '未取得统计'
  let summaryText = '未取得可读性统计'

  switch (state) {
    case 'processing':
      statusLabel = '解析识读中'
      summaryText = pagesText ? `${pagesText} · 正在解析识读` : '正在解析识读'
      break
    case 'unreadable':
      statusLabel = '未取得可读正文'
      summaryText = [
        pagesText,
        showZeroChars ? '0 字' : '',
        explicitReason || '未取得可读正文',
      ]
        .filter(Boolean)
        .join(' · ')
      break
    case 'partial':
      statusLabel =
        pendingScanPages > 0
          ? `${pendingScanPages} 页待识读`
          : usesImageLocators
            ? '部分内容含告警'
            : '部分页含告警'
      summaryText = [
        pagesText,
        charCountText,
        pendingScanPages > 0
          ? `${pendingScanPages} 页扫描待识读`
          : explicitReason || '部分内容存在识读告警',
      ]
        .filter(Boolean)
        .join(' · ')
      break
    case 'readable':
      statusLabel = '可读正文完整'
      summaryText = [pagesText, charCountText].filter(Boolean).join(' · ') || '可读正文完整'
      break
    case 'unavailable':
    default:
      if (parseStatus === 'failed') {
        statusLabel = '读取失败'
        summaryText = reason || '文件解析失败，未生成可读文本'
      } else if (parseStatus === 'raw_only') {
        statusLabel = '仅原件'
        summaryText = '仅保留原始附件，未提取正文'
      } else {
        statusLabel = '历史快照'
        summaryText = pagesText ? `${pagesText} · 历史快照` : '历史快照'
      }
      break
  }

  if (manualReviewPageLabel && !isProcessingStatus && state !== 'unreadable') {
    statusLabel = '待人工复核'
    const manualPart = imageGapSummary
      ? `${imageGapSummary} · 待人工复核`
      : joinLocatorText(manualReviewPageLabel, '待人工复核')
    summaryText = [pagesText, charCountText, manualPart].filter(Boolean).join(' · ')
  }
  const note = selectionNote(item)
  if (!isProcessingStatus && note) {
    if (selectionWarning && state !== 'unreadable') statusLabel = selectionWarning
    if (selectionWarning && state === 'partial' && !manualReviewPageLabel) {
      summaryText = [pagesText, charCountText].filter(Boolean).join(' · ')
    }
    summaryText = [summaryText, note].filter(Boolean).join(' · ')
  }

  return {
    state,
    pages,
    charCount,
    pendingScanPages,
    manualReviewPageLabel,
    usesImageLocators,
    explicitReason,
    reason,
    warnings,
    imageGaps,
    imageGapHint,
    isCompletedParse,
    showZeroChars,
    selectionWarning,
    selectionHint,
    statusLabel,
    charCountText,
    pagesText,
    summaryText,
  }
}

export function formatContractUnreadableWarning(
  input: ResolvedReadability | ReadabilityLikeItem | null | undefined,
): string {
  const resolved = isResolvedReadability(input)
    ? input
    : resolveMaterialReadability(input)
  if (resolved.pages !== null && resolved.pages > 0) {
    return `合同 ${resolved.pages} 页，未取得可读正文；本次只能按验收材料核查`
  }
  return '合同未取得可读正文；本次只能按验收材料核查'
}

export function formatContractPartialWarning(
  input: ResolvedReadability | ReadabilityLikeItem | null | undefined,
): string {
  const resolved = isResolvedReadability(input)
    ? input
    : resolveMaterialReadability(input)
  if (resolved.selectionWarning) {
    const hints = [
      resolved.selectionHint || '请对照原件核对选项，必要时重新解析。',
      resolved.imageGapHint,
    ].filter(Boolean)
    return resolved.summaryText + '。' + hints.join(' ')
  }
  const charNote =
    resolved.charCount !== null && resolved.charCount > 0
      ? `（已读取正文 ${resolved.charCount.toLocaleString('en-US')} 个字符）`
      : ''

  if (resolved.imageGaps.length > 0) {
    const gapSummary = formatImageGapSummary(resolved.imageGaps)
    return `合同${gapSummary}（待人工复核）${charNote}。${resolved.imageGapHint}`
  }

  if (resolved.manualReviewPageLabel) {
    if (resolved.usesImageLocators) {
      return `合同${joinLocatorText(resolved.manualReviewPageLabel, '待人工复核')}${charNote}，请对照原件核实相关图片。`
    }
    return `合同${resolved.manualReviewPageLabel}待人工复核${charNote}，请对照原件核实这些页面。`
  }
  if (resolved.usesImageLocators) {
    return `合同部分嵌入图片存在识读告警${charNote}，受限内容暂无法作为核查依据`
  }
  if (resolved.pages !== null && resolved.pages > 0 && resolved.pendingScanPages > 0) {
    return `合同共 ${resolved.pages} 页，其中 ${resolved.pendingScanPages} 页扫描页未识读${charNote}，未识读页暂无法作为核查依据`
  }
  if (resolved.pendingScanPages > 0) {
    return `合同有 ${resolved.pendingScanPages} 页扫描页未识读${charNote}，未识读页暂无法作为核查依据`
  }
  if (resolved.pages !== null && resolved.pages > 0) {
    return `合同共 ${resolved.pages} 页，部分页面存在识读告警${charNote}，受限页暂无法作为核查依据`
  }
  return `合同部分页面存在识读告警${charNote}，受限内容暂无法作为核查依据`
}

export function summarizeContractReadability<
  T extends ReadabilityLikeItem & { id?: string; name?: string; display_filename?: string },
>(contracts: T[] | null | undefined): ContractReadabilitySummary<T> {
  const list = Array.isArray(contracts) ? contracts : []
  const entries: Array<ContractReadabilityEntry<T>> = list.map((item, idx) => {
    const rawName = (item.name || item.display_filename || '').trim()
    return {
      item,
      name: rawName || `合同 ${idx + 1}`,
      resolved: resolveMaterialReadability(item),
    }
  })

  // Failed parses use 'unavailable' on the wire. They still provide no
  // contract text. ZIP containers and legacy unknown states stay separate.
  const failedParse = (e: ContractReadabilityEntry<T>) =>
    e.resolved.state === 'unavailable' && e.item.parse_status === 'failed'
  const unreadableEntries = entries.filter((e) => e.resolved.state === 'unreadable' || failedParse(e))
  const partialEntries = entries.filter((e) => e.resolved.state === 'partial')
  const readableEntries = entries.filter((e) => e.resolved.state === 'readable')
  const processingEntries = entries.filter((e) => e.resolved.state === 'processing')
  const unavailableEntries = entries.filter((e) => e.resolved.state === 'unavailable' && !failedParse(e))

  const totalCount = entries.length
  const unreadableCount = unreadableEntries.length
  const hasUnreadable = unreadableCount > 0
  const hasPartial = partialEntries.length > 0
  const hasProcessing = processingEntries.length > 0
  const allUnreadable = totalCount > 0 && unreadableCount === totalCount
  const someUnreadableSomeReadable = unreadableCount > 0 && unreadableCount < totalCount

  const detailLines: string[] = []
  for (const entry of unreadableEntries) {
    const pagePart = entry.resolved.pages ? `${entry.resolved.pages} 页，` : ''
    const reasonPart = entry.resolved.explicitReason
      ? `（识读失败原因：${entry.resolved.explicitReason}）`
      : entry.resolved.reason
        ? `（${entry.resolved.reason}）`
        : ''
    detailLines.push(`《${entry.name}》：${pagePart}未取得可读正文${reasonPart}`)
  }
  for (const entry of partialEntries) {
    const reasonPart = entry.resolved.explicitReason
      ? `（${entry.resolved.explicitReason}）`
      : ''
    detailLines.push(`《${entry.name}》：${formatContractPartialWarning(entry.resolved)}${reasonPart}`)
  }

  let badgeLabel: '' | '合同依据不足' | '部分合同依据受限' | '部分页未识读' | '部分图片未识读' | '复选框待核' = ''
  let headline = ''
  let ackLabel = ''
  let requiresExplicitAck = false

  if (allUnreadable) {
    badgeLabel = '合同依据不足'
    requiresExplicitAck = true
    if (totalCount === 1) {
      headline = formatContractUnreadableWarning(unreadableEntries[0].resolved)
    } else {
      const allPagesKnown = unreadableEntries.every(
        (e) => e.resolved.pages !== null && e.resolved.pages > 0,
      )
      const sumPages = allPagesKnown
        ? unreadableEntries.reduce((acc, e) => acc + (e.resolved.pages ?? 0), 0)
        : 0
      headline =
        sumPages > 0
          ? `全部 ${totalCount} 份合同（共 ${sumPages} 页）未取得可读正文；本次只能按验收材料核查`
          : `全部 ${totalCount} 份合同未取得可读正文；本次只能按验收材料核查`
    }
    ackLabel = '我已知晓当前合同未取得可读正文，同意本次仅按验收材料继续核查'
  } else if (someUnreadableSomeReadable) {
    badgeLabel = '部分合同依据受限'
    requiresExplicitAck = true
    const limitedDesc = unreadableEntries
      .map((e) =>
        e.resolved.pages ? `《${e.name}》（${e.resolved.pages} 页）` : `《${e.name}》`,
      )
      .join('、')
    const usableCount = totalCount - unreadableCount
    const usableNote =
      readableEntries.length > 0
        ? `其余 ${readableEntries.length} 份合同已读取可读正文，仍可参考已读合同条款与验收材料核查`
        : `其余 ${usableCount} 份合同仍参与核查，该受限合同条款暂无法引用`
    headline = `部分合同依据受限：${limitedDesc}未取得可读正文；${usableNote}`
    ackLabel = '我已知晓上述受限合同未取得可读正文，同意在缺失该份合同依据的情况下继续核查'
  } else if (hasPartial) {
    const hasSelectionIssue = partialEntries.some(e => e.resolved.selectionWarning)
    const imageOnlyPartial = !hasSelectionIssue && partialEntries.every(e => e.resolved.usesImageLocators)
    badgeLabel = hasSelectionIssue ? '复选框待核' : imageOnlyPartial ? '部分图片未识读' : '部分页未识读'
    requiresExplicitAck = false
    headline =
      partialEntries.length === 1
        ? formatContractPartialWarning(partialEntries[0].resolved)
        : hasSelectionIssue
          ? `共 ${partialEntries.length} 份合同有识读告警，含未核实的选项，请逐份核对原件。`
          : imageOnlyPartial
            ? `共 ${partialEntries.length} 份合同存在嵌入图片未完整识读，受限内容暂无法作为核查依据`
            : `共 ${partialEntries.length} 份合同存在扫描页未识读，未识读页暂无法作为核查依据`
  }

  return {
    totalCount,
    entries,
    unreadableItems: unreadableEntries.map((e) => e.item),
    partialItems: partialEntries.map((e) => e.item),
    readableItems: readableEntries.map((e) => e.item),
    processingItems: processingEntries.map((e) => e.item),
    unavailableItems: unavailableEntries.map((e) => e.item),
    unreadableEntries,
    partialEntries,
    allUnreadable,
    someUnreadableSomeReadable,
    hasUnreadable,
    hasPartial,
    hasProcessing,
    requiresExplicitAck,
    badgeLabel,
    headline,
    detailLines,
    ackLabel,
  }
}

export function canRetryContractReadability(
  item: ReadabilityLikeItem | null | undefined,
): boolean {
  if (!item) return false
  const parseStatus = typeof item.parse_status === 'string' ? item.parse_status.trim() : ''
  if (parseStatus === 'queued' || parseStatus === 'parsing') {
    return false
  }
  const resolved = resolveMaterialReadability(item)
  if (resolved.state === 'processing') {
    return false
  }
  if (resolved.state === 'unreadable' || resolved.state === 'partial') {
    return true
  }
  return (
    parseStatus === 'failed' ||
    parseStatus === 'raw_only' ||
    parseStatus === 'parsed_with_warning' ||
    parseStatus === 'parsed'
  )
}

export function needsContractReadabilityAttention(
  item: ReadabilityLikeItem | null | undefined,
): boolean {
  if (!item) return false
  const parseStatus = typeof item.parse_status === 'string' ? item.parse_status.trim() : ''
  const resolved = resolveMaterialReadability(item)
  return (
    resolved.state === 'unreadable' ||
    resolved.state === 'partial' ||
    parseStatus === 'failed' ||
    parseStatus === 'raw_only'
  )
}

export function formatReparseStillZeroDiagnosis(
  item: ResolvedReadability | ReadabilityLikeItem | null | undefined,
  opErrorMessage?: string | null,
): ReparseZeroDiagnosis {
  const resolved = isResolvedReadability(item)
    ? item
    : resolveMaterialReadability(item)
  const explicitErr = typeof opErrorMessage === 'string' ? opErrorMessage.trim() : ''

  let reason = ''
  if (explicitErr) {
    reason = explicitErr
  } else if (resolved.explicitReason) {
    reason = resolved.explicitReason
  } else if (resolved.reason && resolved.reason.startsWith('扫描识读')) {
    reason = resolved.reason
  } else if (
    resolved.warnings.some((w) => /(?:视觉模型|OCR|扫描)/i.test(w)) ||
    resolved.pendingScanPages > 0
  ) {
    reason =
      '合同包含纯图像扫描页，当前未配置可用的默认视觉识图模型或识图服务未提取出有效正文字符。'
  } else if (
    !isResolvedReadability(item) &&
    typeof item?.parse_status === 'string' &&
    item.parse_status === 'failed'
  ) {
    reason = resolved.reason || '合同文件结构损坏、加密受限或格式异常，解析器未能读取正文。'
  } else {
    reason =
      resolved.reason ||
      '重跑识读已完成，但提取到的可读正文仍为 0 字（可能为纯扫描图片、加密文档或空白影像）。'
  }

  const nextStep =
    '请前往「模型管理」确认已启用可用的默认视觉模型后再次点击「识读合同」，或在「资料管理」替换为带文字层的可检索 PDF / Word 合同；若确认暂不替换，可显式勾选确认后带受限依据继续。'

  return {
    title: '识读后仍未取得可读正文',
    reason,
    nextStep,
  }
}
