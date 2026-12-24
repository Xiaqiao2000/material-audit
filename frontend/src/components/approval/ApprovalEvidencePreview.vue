<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { Reading } from '@element-plus/icons-vue'
import { getApprovalFileText } from '@/api/approvals'
import { ApiError } from '@/api/http'
import type { ApprovalCitationItem, ApprovalFileItem, SegmentItem } from '@/api/types'
import { formatParseSource, isTableHeaderOnlyCitation, splitByCodePointHighlight } from '@/utils/format'

const props = withDefaults(
  defineProps<{
    approvalId: string
    canViewEvidence: boolean
    selectionKey: string
    mode: 'prior' | 'item'
    citations?: ApprovalCitationItem[]
    itemKey?: string
    actualFiles: ApprovalFileItem[]
    isArchiveId: ReadonlySet<string>
    snapshotFileCount: number
    fileNameById: ReadonlyMap<string, string>
    preferredFileId?: string
  }>(),
  { citations: () => [], itemKey: '', preferredFileId: '' },
)

const emit = defineEmits<{
  'open-snapshot': [fileId?: string, citation?: ApprovalCitationItem | null]
}>()

const activeCitationIdx = ref(0)
const manualPreviewFileId = ref('')
const inlineSegments = ref<SegmentItem[]>([])
const inlineTextLoading = ref(false)
const inlineTextError = ref('')
const inlineSegmentCache = new Map<string, SegmentItem[]>()
let inlineTextReqSeq = 0

const hasCitations = computed(() => props.mode === 'item' && props.citations.length > 0)
const activeInlineCitation = computed<ApprovalCitationItem | null>(() =>
  hasCitations.value ? (props.citations[activeCitationIdx.value] ?? props.citations[0] ?? null) : null,
)
const headerTitle = computed(() =>
  props.mode === 'prior'
    ? '内联快照材料查阅（核对补件原文）'
    : hasCitations.value
      ? `原文引文定位预览（共 ${props.citations.length} 处引文）`
      : '快照材料原文查阅（当前条目无直接引文定位）',
)
const showSegmentsBox = computed(() => hasCitations.value || Boolean(manualPreviewFileId.value))
const emptyHintText = computed(() =>
  hasCitations.value
    ? '未找到可内联展示的文本片段，请点击右上角在完整快照抽屉中查看或下载原件。'
    : props.mode === 'prior'
      ? '该文件暂无提取文本片段，可点击右上角在快照抽屉中下载原件核查。'
      : '该文件暂无提取文本片段，请点击右上角打开快照抽屉下载原件。',
)

function clearInlinePreview(error = ''): void {
  inlineSegments.value = []
  inlineTextError.value = error
  inlineTextLoading.value = false
}

async function loadInlinePreviewText(fileId: string, segmentId?: string): Promise<void> {
  if (!props.approvalId || !fileId || !props.canViewEvidence) return clearInlinePreview()
  if (props.isArchiveId.has(fileId)) {
    return clearInlinePreview('当前所选为上传来源压缩包原件留档，请选择展开后的实际材料或合同查看正文。')
  }
  const cacheKey = `${props.approvalId}:${fileId}:${segmentId || '__p1__'}`
  const cached = inlineSegmentCache.get(cacheKey)
  if (cached) {
    inlineSegments.value = cached
    inlineTextError.value = ''
    inlineTextLoading.value = false
    return
  }

  const seq = ++inlineTextReqSeq
  inlineTextLoading.value = true
  inlineTextError.value = ''
  try {
    const res = await getApprovalFileText(
      props.approvalId,
      fileId,
      segmentId ? { segment_id: segmentId, page_size: 5 } : { page: 1, page_size: 8 },
    )
    if (seq !== inlineTextReqSeq) return
    const items = res.items ?? []
    inlineSegmentCache.set(cacheKey, items)
    inlineSegments.value = items
  } catch (e) {
    if (seq !== inlineTextReqSeq) return
    clearInlinePreview(
      e instanceof ApiError && e.message
        ? e.message
        : '加载快照原文片段失败，可在完整快照抽屉中下载原件核查。',
    )
  } finally {
    if (seq === inlineTextReqSeq) inlineTextLoading.value = false
  }
}

function selectInlineCitation(cIdx: number): void {
  activeCitationIdx.value = cIdx
  const cit = props.citations[cIdx]
  if (cit?.snapshot_file_id) void loadInlinePreviewText(cit.snapshot_file_id, cit.segment_id)
  else clearInlinePreview()
}

function handleManualPreviewFileChange(fileId: string): void {
  manualPreviewFileId.value = fileId
  if (fileId) void loadInlinePreviewText(fileId)
  else clearInlinePreview()
}

function previewFile(fileId: string): void {
  if (!fileId || hasCitations.value || props.isArchiveId.has(fileId)) return
  handleManualPreviewFileChange(fileId)
}

function isInlineSegmentCited(seg: SegmentItem, cit: ApprovalCitationItem | null): boolean {
  if (!cit) return false
  return Boolean((cit.segment_id && seg.id === cit.segment_id) || (!cit.segment_id && cit.quote && seg.text.includes(cit.quote)))
}

function renderInlineSegmentParts(seg: SegmentItem, cit: ApprovalCitationItem | null) {
  return !cit || !isInlineSegmentCited(seg, cit)
    ? { before: seg.text, match: '', after: '' }
    : splitByCodePointHighlight(seg.text, cit.start, cit.end, cit.quote)
}

function handleOpenDrawer(): void {
  if (props.mode === 'prior') {
    emit('open-snapshot', manualPreviewFileId.value || props.preferredFileId || undefined, null)
  } else {
    emit(
      'open-snapshot',
      activeInlineCitation.value?.snapshot_file_id || manualPreviewFileId.value || undefined,
      activeInlineCitation.value,
    )
  }
}

watch(() => props.approvalId, () => {
  inlineSegmentCache.clear()
  inlineTextReqSeq++
})

watch(
  () => props.selectionKey,
  () => {
    inlineTextReqSeq++
    activeCitationIdx.value = 0
    clearInlinePreview()
    const firstCit = hasCitations.value ? props.citations[0] : null
    if (firstCit?.snapshot_file_id) {
      void loadInlinePreviewText(firstCit.snapshot_file_id, firstCit.segment_id)
      return
    }
    const pref = props.preferredFileId
    const defaultActual =
      (pref && !props.isArchiveId.has(pref) ? pref : '') ||
      (props.actualFiles.length === 1 ? (props.actualFiles[0]?.id ?? '') : '')
    manualPreviewFileId.value = defaultActual
    if (defaultActual) void loadInlinePreviewText(defaultActual)
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  inlineTextReqSeq++
})

defineExpose({ previewFile })
</script>

<template>
  <div class="inline-evidence-panel" data-inline-citation-preview>
    <div class="inline-evidence-head">
      <span class="inline-evidence-title">
        <el-icon><Reading /></el-icon>
        <span>{{ headerTitle }}</span>
      </span>

      <div class="inline-evidence-controls">
        <el-select
          v-if="mode === 'prior' && actualFiles.length > 0"
          :model-value="manualPreviewFileId"
          clearable
          filterable
          size="small"
          placeholder="选择实际材料或合同内联预览..."
          class="inline-manual-file-select"
          @update:model-value="handleManualPreviewFileChange"
        >
          <el-option
            v-for="f in actualFiles"
            :key="f.id"
            :value="f.id"
            :label="`${f.name}（${f.type === 'contracts' ? '合同依据' : '验收材料'}）`"
          />
        </el-select>

        <el-button
          size="small"
          :icon="Reading"
          :disabled="snapshotFileCount === 0"
          data-open-full-snapshot-drawer
          @click="handleOpenDrawer"
        >
          在完整快照抽屉中展开上下文 / 下载原件
        </el-button>
      </div>
    </div>

    <div v-if="hasCitations" class="citations-bar">
      <button
        v-for="(cit, cIdx) in citations"
        :key="`${itemKey}:cit:${cIdx}`"
        type="button"
        class="citation-pill-btn"
        :class="{ 'is-active': activeCitationIdx === cIdx }"
        :data-citation-btn="`${itemKey}:${cIdx}`"
        @click="selectInlineCitation(cIdx)"
      >
        <el-icon><Reading /></el-icon>
        <span class="cit-fname">{{ cit.display_filename || fileNameById.get(cit.snapshot_file_id) || '快照文件' }}</span>
        <span v-if="cit.locator_label" class="cit-loc mono-text">· {{ cit.locator_label }}</span>
        <span v-if="isTableHeaderOnlyCitation(cit)" class="cit-header-tag">仅表头</span>
      </button>
    </div>

    <div v-else-if="mode === 'item'" class="inline-manual-picker-row">
      <el-select
        v-if="actualFiles.length > 0"
        :model-value="manualPreviewFileId"
        clearable
        filterable
        size="small"
        placeholder="快速选择实际材料或合同内联查看正文..."
        class="inline-manual-file-select"
        @update:model-value="handleManualPreviewFileChange"
      >
        <el-option
          v-for="f in actualFiles"
          :key="f.id"
          :value="f.id"
          :label="`${f.name}（${f.type === 'contracts' ? '合同依据' : '验收材料'}）`"
        />
      </el-select>
      <span v-else class="inline-preview-hint">
        暂无可内联预览的实际文本材料，可打开完整快照抽屉下载原件核查。
      </span>
    </div>

    <div v-if="showSegmentsBox" v-loading="inlineTextLoading" class="inline-segments-box">
      <div
        v-if="hasCitations && activeInlineCitation?.quote && inlineSegments.length === 0 && !inlineTextLoading"
        class="quote-box"
      >
        <mark class="quote-highlight">{{ activeInlineCitation.quote }}</mark>
      </div>

      <div v-if="inlineTextError" class="inline-preview-hint is-warn">{{ inlineTextError }}</div>
      <div
        v-else-if="!inlineTextLoading && inlineSegments.length === 0 && (!hasCitations || !activeInlineCitation?.quote)"
        class="inline-preview-hint"
      >
        {{ emptyHintText }}
      </div>
      <div v-else-if="inlineSegments.length > 0" class="inline-segments-list">
        <div
          v-for="seg in inlineSegments"
          :key="seg.id"
          class="inline-segment-item"
          :class="{ 'is-hit': hasCitations && isInlineSegmentCited(seg, activeInlineCitation) }"
        >
          <div class="inline-seg-meta">
            <span>{{ seg.locator_label || seg.locator_type || (mode === 'prior' ? '原文段落' : `段落 #${seg.id}`) }}</span>
            <span v-if="hasCitations && isInlineSegmentCited(seg, activeInlineCitation)" class="swiss-chip is-brand">
              命中引文
            </span>
            <span v-if="seg.parse_source" class="swiss-chip is-neutral">
              {{ formatParseSource(seg.parse_source) }}
            </span>
          </div>
          <div class="inline-seg-text">
            <template v-if="hasCitations && isInlineSegmentCited(seg, activeInlineCitation)">
              <span>{{ renderInlineSegmentParts(seg, activeInlineCitation).before }}</span>
              <mark v-if="renderInlineSegmentParts(seg, activeInlineCitation).match" class="quote-highlight">
                {{ renderInlineSegmentParts(seg, activeInlineCitation).match }}
              </mark>
              <span>{{ renderInlineSegmentParts(seg, activeInlineCitation).after }}</span>
            </template>
            <template v-else>{{ seg.text }}</template>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.inline-evidence-panel { padding: 12px 16px; background: #FAFBFD; border-bottom: 1px solid var(--border-light); display: flex; flex-direction: column; gap: 9px; }
.inline-evidence-head, .inline-evidence-controls, .inline-manual-picker-row, .citations-bar { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.inline-evidence-head { justify-content: space-between; }
.citations-bar { gap: 6px; }
.inline-evidence-title { display: inline-flex; align-items: center; gap: 6px; font-size: 12.5px; font-weight: 700; color: var(--text-secondary); }
.inline-manual-file-select { width: 300px; max-width: 100%; }
.citation-pill-btn { appearance: none; display: inline-flex; align-items: center; gap: 4px; padding: 4px 10px; border-radius: var(--radius-sm); border: 1px solid var(--brand-primary-border); background: var(--bg-surface); color: var(--brand-primary); font: 600 12px inherit; cursor: pointer; }
.citation-pill-btn:hover { background: var(--brand-primary-soft); }
.citation-pill-btn.is-active { background: var(--brand-primary); border-color: var(--brand-primary); color: #FFFFFF; }
.citation-pill-btn.is-active .cit-loc { color: #E2E8F0; }
.cit-loc { color: var(--text-secondary); font-size: 11.5px; }
.cit-header-tag { padding: 0 5px; border-radius: 3px; font-size: 10.5px; background: var(--status-missing-bg); color: var(--status-missing); }
.inline-segments-box { max-height: 240px; overflow-y: auto; border: 1px solid var(--border-light); border-radius: var(--radius-sm); background: var(--bg-surface); padding: 8px 10px; }
.inline-preview-hint { font-size: 12px; color: var(--text-muted); padding: 6px 2px; }
.inline-preview-hint.is-warn { color: var(--status-missing); }
.inline-segments-list { display: flex; flex-direction: column; gap: 8px; }
.inline-segment-item { padding: 7px 9px; border: 1px solid var(--border-light); border-radius: var(--radius-sm); background: var(--bg-surface); }
.inline-segment-item.is-hit { border-color: var(--brand-primary); border-left: 3px solid var(--brand-primary); background: #F8FAFF; }
.inline-seg-meta { display: flex; align-items: center; gap: 6px; font-size: 11.5px; font-weight: 600; color: var(--text-muted); margin-bottom: 4px; }
.inline-seg-text { font-size: 12.5px; line-height: 1.6; color: var(--text-primary); white-space: pre-wrap; word-break: break-word; }
</style>
