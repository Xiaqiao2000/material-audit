<script setup lang="ts">
import { computed, defineAsyncComponent, nextTick, reactive, ref, shallowRef } from 'vue'
import { ElMessage } from 'element-plus'
import { Document, Download, InfoFilled } from '@element-plus/icons-vue'
import { getAuditSnapshotText } from '@/api/audits'
import type { AuditResultItem, AuditSnapshotFileRef, CitationItem, SegmentItem } from '@/api/types'
import { resolveFindingText } from '@/utils/findingBrief'
import {
  formatParseSource,
  isTableHeaderOnlyCitation,
  splitByCodePointHighlight,
} from '@/utils/format'
import { DEFAULT_LIST_PAGE_SIZE, LIST_PAGE_SIZES } from '@/utils/listPagination'
import { getErrorMessage as errMsg } from '@/api/http'
import { formatCitationContextTitle, textSourceTag, verdictPill } from '@/utils/ruleDisplay'
import type { OpenCitationContext } from '@/components/fileReviewTypes'
import { snapshotFileId, snapshotName } from './reportPackageModel'

const TableCells = defineAsyncComponent(() => import('@/components/TableCells.vue'))
const AuditSegmentReview = defineAsyncComponent(() => import('@/components/AuditSegmentReview.vue'))

const props = defineProps<{
  auditId: string
  isMobile: boolean
  downloadingId: string
  fastReview: boolean
  perPointReview: boolean
}>()

const emit = defineEmits<{
  download: [fileId: string, name: string]
}>()

const SEGMENT_LOCATOR_TYPE_LABELS: Record<string, string> = {
  page: '页面片段',
  paragraph: '正文段落',
  para: '正文段落',
  table: '表格内容',
  table_row: '表格行',
  table_cell: '表格单元格',
  sheet: '工作表内容',
  line: '文本行',
  lines: '文本行',
  heading: '章节标题',
  section: '章节片段',
}

function formatSegmentLocatorLabel(seg: SegmentItem): string {
  const lbl = (seg.locator_label ?? '').trim()
  if (lbl) return lbl
  const lt = (seg.locator_type ?? '').trim().toLowerCase()
  return SEGMENT_LOCATOR_TYPE_LABELS[lt] || '原文片段'
}

function textSourceLabel(source: string | undefined): string {
  return textSourceTag(source, { includeModel: true })
}

const segmentCache = new Map<string, { segment: SegmentItem | null; parseVersionId?: string; page: number }>()
const fullDrawerContent = ref<HTMLElement | null>(null)
let drawerRequest = 0

const drawer = reactive({
  visible: false,
  mode: 'citation' as 'citation' | 'full',
  isContractBasis: false,
  loading: false,
  fileId: '',
  fileName: '',
  archivePath: '',
  parseVersionId: '',
  findingTitle: '',
  findingVerdict: '',
  findingTextSource: '',
  findingReason: '',
  findingReasonDetail: '',
  findingReasonNeedsExpand: false,
  findingSuggestion: '',
  findingSuggestionDetail: '',
  findingSuggestionNeedsExpand: false,
  findingDetailOpen: false,
  sourceIndex: 0,
  page: 1,
  pageSize: DEFAULT_LIST_PAGE_SIZE,
  total: 0,
  error: '',
})

const allCitations = shallowRef<CitationItem[]>([])
const citation = shallowRef<CitationItem | null>(null)
const segment = shallowRef<SegmentItem | null>(null)
const segments = shallowRef<SegmentItem[]>([])

const isVisible = computed(() => drawer.visible)

const highlightParts = computed(() => {
  const seg = segment.value
  const c = citation.value
  if (!seg) return null
  return splitByCodePointHighlight(seg.text, c?.start, c?.end, c?.quote)
})

function citationSegmentCacheKey(c: CitationItem): string {
  return `${props.auditId}::${c.snapshot_file_id}::${c.segment_id ?? ''}::${drawer.pageSize}`
}

async function fetchDrawerCitationSegment(c: CitationItem): Promise<void> {
  const request = ++drawerRequest
  citation.value = c
  drawer.fileId = c.snapshot_file_id
  drawer.fileName = c.display_filename
  drawer.archivePath = c.archive_path
  drawer.parseVersionId = c.parse_version_id
  const cacheKey = citationSegmentCacheKey(c)
  drawer.page = 1
  const cached = segmentCache.get(cacheKey)
  if (cached !== undefined) {
    drawer.loading = false
    drawer.page = cached.page
    segment.value = cached.segment
    if (cached.parseVersionId) drawer.parseVersionId = cached.parseVersionId
    drawer.error = cached.segment ? '' : '未找到引用对应的快照片段'
    return
  }
  segment.value = null
  drawer.error = ''
  drawer.loading = true
  try {
    const res = await getAuditSnapshotText(props.auditId, c.snapshot_file_id, {
      segment_id: c.segment_id,
      page_size: drawer.pageSize,
    })
    const resolvedSeg = c.segment_id ? res.items.find((s) => s.id === c.segment_id) ?? null : res.items[0] ?? null
    if (request !== drawerRequest) return
    drawer.page = res.page || 1
    segmentCache.set(cacheKey, { segment: resolvedSeg, parseVersionId: res.parse_version_id, page: drawer.page })
    segment.value = resolvedSeg
    if (res.parse_version_id) drawer.parseVersionId = res.parse_version_id
    if (!segment.value) drawer.error = '未找到引用对应的快照片段'
  } catch (e) {
    if (request !== drawerRequest) return
    drawer.error = errMsg(e, '加载引用快照失败')
  } finally {
    if (request === drawerRequest) drawer.loading = false
  }
}

async function openCitation(c: CitationItem, context?: OpenCitationContext): Promise<void> {
  const list = context?.citations?.length ? context.citations : [c]
  const idx = Math.max(0, list.indexOf(c))
  const resolved = resolveFindingText({
    verdict: context?.verdict,
    reason: context?.reason,
    suggestion: context?.suggestion,
    reason_detail: context?.reasonDetail,
    suggestion_detail: context?.suggestionDetail,
    reason_needs_expand: context?.reasonNeedsExpand,
    suggestion_needs_expand: context?.suggestionNeedsExpand,
    text_source: context?.textSource,
  })
  allCitations.value = list
  segments.value = []
  Object.assign(drawer, {
    visible: true,
    mode: 'citation',
    isContractBasis: Boolean(context?.isContractBasis),
    findingTitle: context?.title ?? '',
    findingVerdict: context?.verdict ?? '',
    findingTextSource: resolved.textSource,
    findingReason: resolved.reason,
    findingReasonDetail: resolved.reasonDetail,
    findingReasonNeedsExpand: resolved.reasonNeedsExpand,
    findingSuggestion: resolved.suggestion,
    findingSuggestionDetail: resolved.suggestionDetail,
    findingSuggestionNeedsExpand: resolved.suggestionNeedsExpand,
    findingDetailOpen: false,
    sourceIndex: idx,
    page: 1,
    total: 0,
  })
  await fetchDrawerCitationSegment(c)
}

function openOriginalCitation(row: AuditResultItem, c: CitationItem): void {
  const original = row.original_result
  if (!original) return
  void openCitation(c, {
    title: '原判断 · ' + formatCitationContextTitle(row.code, row.title),
    verdict: original.verdict,
    reason: original.reason,
    reasonDetail: original.reason_detail,
    suggestion: original.suggestion,
    suggestionDetail: original.suggestion_detail,
    citations: original.citations,
  })
}

function selectDrawerSource(idx: number): void {
  const target = allCitations.value[idx]
  if (!target) return
  drawer.sourceIndex = idx
  drawer.mode = 'citation'
  void fetchDrawerCitationSegment(target)
}

function openSnapshot(item: AuditSnapshotFileRef): void {
  const fileId = snapshotFileId(item)
  if (!fileId) {
    ElMessage.warning('该快照缺少文件标识')
    return
  }
  allCitations.value = []
  citation.value = null
  segment.value = null
  segments.value = []
  Object.assign(drawer, {
    visible: true,
    mode: 'full',
    isContractBasis: false,
    fileId,
    fileName: snapshotName(item),
    archivePath: item.archive_path ?? '',
    parseVersionId: item.parse_version_id ?? '',
    findingTitle: '',
    findingVerdict: '',
    findingTextSource: '',
    findingReason: '',
    findingReasonDetail: '',
    findingReasonNeedsExpand: false,
    findingSuggestion: '',
    findingSuggestionDetail: '',
    findingSuggestionNeedsExpand: false,
    findingDetailOpen: false,
    sourceIndex: 0,
    page: 1,
    pageSize: DEFAULT_LIST_PAGE_SIZE,
    total: 0,
    error: '',
  })
  void loadFullPage()
}

function switchToFull(): void {
  drawer.mode = 'full'
  void loadFullPage(true)
}

function switchToCitation(): void {
  drawer.mode = 'citation'
  if (citation.value) void fetchDrawerCitationSegment(citation.value)
}

async function loadFullPage(focusCitation = false): Promise<void> {
  const request = ++drawerRequest
  const fileId = drawer.fileId
  const page = drawer.page
  drawer.loading = true
  drawer.error = ''
  try {
    const res = await getAuditSnapshotText(props.auditId, fileId, {
      page,
      page_size: drawer.pageSize,
    })
    if (request !== drawerRequest) return
    segments.value = res.items
    drawer.total = res.total
    if (res.parse_version_id) drawer.parseVersionId = res.parse_version_id
    if (focusCitation) {
      await nextTick()
      if (request === drawerRequest) {
        fullDrawerContent.value?.querySelector('.is-cited-seg')?.scrollIntoView({ block: 'center' })
      }
    }
  } catch (e) {
    if (request === drawerRequest) drawer.error = errMsg(e, '加载快照全文失败')
  } finally {
    if (request === drawerRequest) drawer.loading = false
  }
}

function isCitedSegment(seg: SegmentItem): boolean {
  return Boolean(citation.value && citation.value.segment_id === seg.id)
}

function onDrawerSize(size: number): void {
  const citedIndex = segments.value.findIndex(isCitedSegment)
  const absoluteIndex = citedIndex >= 0 ? (drawer.page - 1) * drawer.pageSize + citedIndex : 0
  drawer.pageSize = size
  drawer.page = Math.floor(absoluteIndex / size) + 1
  void loadFullPage(citedIndex >= 0)
}

function onDrawerPage(p: number): void {
  drawer.page = p
  void loadFullPage()
}

function clearCache(): void {
  segmentCache.clear()
}

function reset(): void {
  segmentCache.clear()
  drawerRequest++
  drawer.visible = false
}

defineExpose({
  openCitation,
  openOriginalCitation,
  openSnapshot,
  clearCache,
  reset,
  isVisible,
})
</script>

<template>
  <el-drawer
    v-model="drawer.visible"
    :size="isMobile ? '100%' : '50%'"
    class="audit-evidence-drawer"
    :title="
      drawer.mode === 'full'
        ? '完整快照'
        : drawer.isContractBasis
          ? '合同依据引用'
          : '核验依据'
    "
  >
    <div class="report-drawer-body">
      <div class="drawer-top-links">
        <p class="evidence-file">{{ drawer.fileName || '—' }}</p>
        <div class="drawer-btn-group">
          <button
            v-if="drawer.mode === 'citation'"
            type="button"
            class="report-link-btn"
            :disabled="drawer.loading"
            @click="switchToFull"
          >
            浏览完整快照分页 ›
          </button>
          <button
            v-else-if="citation"
            type="button"
            class="report-link-btn"
            @click="switchToCitation"
          >
            ‹ 返回引文定位
          </button>
          <button
            type="button"
            class="report-link-btn"
            :disabled="downloadingId === drawer.fileId"
            @click="emit('download', drawer.fileId, drawer.fileName)"
          >
            <el-icon><Download /></el-icon>
            下载原件
          </button>
        </div>
      </div>

      <template v-if="drawer.mode === 'citation'">
        <template v-if="drawer.findingTitle || drawer.findingReason">
          <div class="finding">
            <span v-if="drawer.isContractBasis" class="pill is-basis-pill">
              <el-icon class="pill-icon"><Document /></el-icon>
              <span>合同依据</span>
            </span>
            <span v-else class="pill" :class="verdictPill(drawer.findingVerdict).cls">
              <el-icon class="pill-icon">
                <component :is="verdictPill(drawer.findingVerdict).icon" />
              </el-icon>
              <span>{{ verdictPill(drawer.findingVerdict).label }}</span>
            </span>
            <h3 v-if="drawer.findingTitle">{{ drawer.findingTitle }}</h3>
            <span
              v-if="textSourceLabel(drawer.findingTextSource)"
              class="point-source-tag"
              data-text-source
            >{{ textSourceLabel(drawer.findingTextSource) }}</span>
          </div>
          <p
            v-if="drawer.findingReason"
            class="finding-verbatim-text is-reason drawer-reason"
            data-finding-reason
          >{{ drawer.findingReason }}</p>
          <div v-if="drawer.findingSuggestion" class="finding-suggestion-row drawer-suggestion">
            <span class="finding-field-label">改法</span>
            <p class="finding-verbatim-text is-suggestion" data-finding-suggestion>{{
              drawer.findingSuggestion
            }}</p>
          </div>
          <div
            v-if="drawer.findingReasonDetail || drawer.findingSuggestionDetail"
            class="point-card-actions"
          >
            <button
              type="button"
              class="disclosure-toggle-btn"
              data-toggle-detail
              :aria-expanded="drawer.findingDetailOpen"
              @click="drawer.findingDetailOpen = !drawer.findingDetailOpen"
            >
              {{ drawer.findingDetailOpen ? '收起' : '展开详情' }}
            </button>
          </div>
          <div
            v-if="
              drawer.findingDetailOpen &&
              (drawer.findingReasonDetail || drawer.findingSuggestionDetail)
            "
            class="finding-detail-body"
            data-detail-body
          >
            <div v-if="drawer.findingReasonDetail" class="detail-field" data-reason-detail>
              <span class="detail-field-label">补充说明</span>
              <p class="detail-field-text">{{ drawer.findingReasonDetail }}</p>
            </div>
            <div
              v-if="drawer.findingSuggestionDetail"
              class="detail-field is-advice"
              data-suggestion-detail
            >
              <span class="detail-field-label">补充改法</span>
              <p class="detail-field-text">{{ drawer.findingSuggestionDetail }}</p>
            </div>
          </div>
        </template>

        <div class="results-caption">
          <h4>证据定位</h4>
          <span class="tabular-nums">{{ allCitations.length || 1 }} 处</span>
        </div>

        <div
          v-if="allCitations.length > 1"
          class="sources"
          role="group"
          aria-label="切换证据来源"
        >
          <button
            v-for="(c, ci) in allCitations"
            :key="ci"
            type="button"
            :aria-pressed="drawer.sourceIndex === ci"
            @click="selectDrawerSource(ci)"
          >
            {{ c.display_filename }} · {{ c.locator_label }}
          </button>
        </div>

        <div v-loading="drawer.loading" class="excerpt">
          <p class="source-path">{{ drawer.archivePath || drawer.fileName || '—' }}</p>
          <p class="locator">
            {{ citation?.locator_label || '原文片段' }}
            <span v-if="citation?.parse_source" class="locator-src">
              · {{ formatParseSource(citation.parse_source) }}
            </span>
          </p>

          <p v-if="isTableHeaderOnlyCitation(citation)" class="header-only-note">
            <el-icon><InfoFilled /></el-icon>
            <span>
              该引文仅定位到表格表头。请查阅完整快照或下载原件核对具体数据行，仅凭表头无法判断供应商是否缺少数据行。
            </span>
          </p>

          <p v-if="drawer.error" class="unreadable">{{ drawer.error }}</p>
          <blockquote v-else-if="highlightParts" class="quote segment-text">{{ highlightParts.before }}<mark
              v-if="highlightParts.match"
              class="quote-highlight"
            >{{ highlightParts.match }}</mark>{{ highlightParts.after }}</blockquote>
          <blockquote
            v-if="highlightParts && !highlightParts.match && citation?.quote"
            class="quote segment-text quote-fallback"
          >
            <mark class="quote-highlight">{{ citation.quote }}</mark>
          </blockquote>
        </div>
      </template>

      <div v-else ref="fullDrawerContent" v-loading="drawer.loading" class="drawer-segments">
        <p v-if="drawer.error" class="unreadable">{{ drawer.error }}</p>
        <p v-else-if="!drawer.loading && !segments.length" class="empty-check">
          该快照暂无可展示的解析文本，请点击右上角下载原件。
        </p>
        <div
          v-for="seg in segments"
          :key="seg.id"
          class="excerpt"
          :class="{ 'is-cited-seg': isCitedSegment(seg) }"
        >
          <p class="locator">
            {{ formatSegmentLocatorLabel(seg) }}
            <span v-if="seg.parse_source" class="locator-src">
              · {{ formatParseSource(seg.parse_source) }}
            </span>
          </p>
          <blockquote class="quote segment-text">{{ seg.text }}</blockquote>
          <TableCells :segment="seg" />
          <AuditSegmentReview
            v-if="seg.review_parts?.length"
            :parts="seg.review_parts"
            :screening="fastReview"
            :per-point-review="perPointReview"
          />
        </div>
        <div v-if="drawer.total > 0" class="pagination-bar">
          <el-pagination
            layout="total, sizes, prev, pager, next"
            :total="drawer.total"
            :page-size="drawer.pageSize"
            :current-page="drawer.page"
            :page-sizes="LIST_PAGE_SIZES"
            @current-change="onDrawerPage"
            @size-change="onDrawerSize"
          />
        </div>
      </div>
    </div>
  </el-drawer>
</template>

<style scoped>
.report-drawer-body {
  --c-line: #dce2e7;
  --c-muted: #586878;
  --c-ink: #233245;
  --c-blue: var(--brand-primary, #284b9a);
  display: flex;
  flex-direction: column;
  color: var(--c-ink);
}
.report-drawer-body h3,
.report-drawer-body h4,
.report-drawer-body p {
  margin: 0;
}
.drawer-top-links {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  margin-bottom: 6px;
}
.drawer-btn-group {
  display: flex;
  align-items: center;
  gap: 14px;
}
.finding {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  margin-top: 5px;
}
.finding h3 {
  font-size: 15.5px;
  line-height: 1.45;
  font-weight: 650;
  color: var(--c-ink);
  overflow-wrap: anywhere;
}
.drawer-reason {
  margin-top: 10px;
}
.drawer-suggestion,
.point-card-actions,
.finding-detail-body {
  margin-top: 8px;
}
.results-caption {
  margin: 22px 0 6px;
  border-top: 1px solid var(--c-line);
  padding-top: 16px;
  display: flex;
  align-items: center;
  justify-content: space-between;
}
.results-caption h4 {
  font-size: 14px;
  font-weight: 650;
  color: var(--c-ink);
}
.results-caption > span {
  font-size: 12px;
  color: var(--c-muted);
}
.excerpt.is-cited-seg {
  border-color: #a6c5de;
  background: #fdfcf5;
}
.empty-check {
  font-size: 13px;
  line-height: 1.7;
  margin-top: 10px;
  color: var(--c-muted);
  white-space: pre-wrap;
}
.quote-fallback {
  margin-top: 8px;
}
.drawer-segments {
  display: flex;
  flex-direction: column;
  gap: 8px;
}
@media (max-width: 800px) {
  .report-drawer-body {
    max-width: 100%;
    min-width: 0;
  }
  .drawer-btn-group {
    flex-wrap: wrap;
    gap: 10px;
  }
}
:global(.audit-evidence-drawer) {
  max-width: 100vw !important;
}
</style>
