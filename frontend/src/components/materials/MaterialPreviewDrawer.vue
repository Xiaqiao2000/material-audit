<template>
  <el-drawer
    :model-value="visible"
    :size="isCompactViewport ? '96%' : 'min(90%, 1150px)'"
    :title="material?.name ?? '提取文本'"
    destroy-on-close
    @update:model-value="emit('update:visible', $event)"
  >
    <div v-if="material" class="preview-wrap">
      <div v-if="isSharedWorkspace" class="preview-upload-meta">
        <span
          class="muted"
          data-preview-uploaded-by
          :title="formatActorTitle(material.uploaded_by) || undefined"
        >
          上传人 {{ formatActorLabel(material.uploaded_by) || '—' }}
        </span>
        <span class="dot-sep">·</span>
        <span class="muted" data-preview-uploaded-at>
          上传时间
          <span class="mono-text tabular-nums">
            {{ formatDateTime(material.uploaded_at || material.created_at) }}
          </span>
        </span>
      </div>
      <div class="preview-telemetry">
        <div class="preview-meta">
          <span v-if="statusBadge.quietOk" class="parse-quiet-ok">
            <el-icon><CircleCheck /></el-icon>
            <span>{{ statusBadge.label }}</span>
          </span>
          <span v-else class="swiss-chip" :class="statusBadge.variant">
            <el-icon :class="{ 'is-loading': statusBadge.spinning }">
              <component :is="statusBadge.icon" />
            </el-icon>
            <span :class="{ 'tabular-nums': statusBadge.tabular }">{{ statusBadge.label }}</span>
          </span>
          <span class="muted">{{ concisePurposeLabel(material.purpose) }}</span>
          <span class="dot-sep">·</span>
          <span class="muted mono-text tabular-nums">
            {{ formatMaterialVolumeSummary(material, isReparsing) }}
          </span>
          <span class="dot-sep">·</span>
          <span class="muted">
            解析版本
            <span class="mono-text">{{ data?.parse_version_id || material.parse_version_id || '—' }}</span>
          </span>
          <span class="dot-sep">·</span>
          <span class="muted mono-text tabular-nums">共 {{ data?.total ?? 0 }} 段</span>
        </div>

        <div class="preview-actions">
          <el-button size="small" :icon="Clock" @click="emit('open-revisions', material)">
            <span>修订历史</span>
            <span v-if="priorRevisionsNewestFirst(material).length > 0" class="mono-text tabular-nums ml-4">
              (v{{ revisionVersionNumber(material) }})
            </span>
          </el-button>
          <el-button size="small" :icon="Download" @click="emit('download', material)">下载原件</el-button>
          <el-button
            size="small"
            :icon="RefreshRight"
            :loading="isReparsing"
            :disabled="isReparseDisabled || Boolean(material.checkbox_review?.confirmed)"
            :title="material.checkbox_review?.confirmed ? '重新解析前需先撤销人工确认' : undefined"
            @click="emit('reparse', material)"
          >
            重新解析
          </el-button>
        </div>
      </div>

      <ParseProgress
        v-if="isParsing"
        :record="parseRecord"
        :material-id="material.id"
        :file-name="material.name"
        :disconnected="retryingOffline || isDisconnected"
      />
      <div class="preview-search-bar">
        <el-input
          v-model="previewKeyword"
          size="small"
          clearable
          :prefix-icon="Search"
          placeholder="搜索当前页片段"
        />
        <span v-if="previewKeyword.trim()" class="muted mono-text tabular-nums preview-hit-count">
          当前页命中 {{ previewHitCount }} 处
        </span>
      </div>

      <div v-if="selectionNote(material)" class="selection-note" data-checkbox-note>
        <strong>{{ selectionNote(material) }}</strong>
        <CheckboxReviewActions
          v-if="!isParsing || retryingBusy"
          :file="material"
          :busy="retryingBusy"
          :offline="retryingOffline"
          @open="emit('open-checkbox-review', $event)"
          @retry="emit('retry-checkbox', $event)"
        />
        <span v-if="material.checkbox_state === 'legacy'">请重新解析原件。原有报告保留旧快照。</span>
        <span v-else>☑ 已勾选，☐ 未勾选。请结合行列和选项核对，留空不代表否定。</span>
      </div>
      <el-alert
        v-if="material.warnings?.length"
        type="warning"
        :closable="false"
        show-icon
        title="解析警告"
      >
        <div v-for="(w, i) in material.warnings" :key="i">• {{ w }}</div>
      </el-alert>

      <div v-loading="loading" class="segment-list">
        <article v-for="(seg, idx) in data?.items ?? []" :key="seg.id" class="segment-item">
          <div class="segment-head">
            <div class="segment-head-left">
              <span class="segment-index mono-text tabular-nums">
                #{{ (page - 1) * pageSize + idx + 1 }}
              </span>
              <span class="segment-locator mono-text">
                {{ seg.locator_label || seg.locator_type || '片段' }}
              </span>
            </div>
            <span class="muted">{{ formatParseSource(seg.parse_source) }}</span>
          </div>
          <div class="segment-text">
            <template
              v-for="(token, tIdx) in highlightTextTokens(seg.text, previewKeyword)"
              :key="tIdx"
            >
              <mark v-if="token.hit" class="verbatim-mark">{{ token.text }}</mark>
              <template v-else>{{ token.text }}</template>
            </template>
          </div>
          <TableCells :segment="seg" />
        </article>
        <el-alert v-if="error" :title="error" type="error" :closable="false" />
        <div v-else-if="!loading && !(data?.items?.length)" class="empty-placeholder">
          暂无解析文本
        </div>
      </div>

      <div class="pagination-bar preview-pagination">
        <el-pagination
          small
          background
          layout="total, sizes, prev, pager, next"
          :page-sizes="LIST_PAGE_SIZES"
          :total="data?.total ?? 0"
          :current-page="page"
          :page-size="pageSize"
          @size-change="onPreviewSize"
          @current-change="onPreviewPage"
        />
      </div>
    </div>
  </el-drawer>
</template>

<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { CircleCheck, Clock, Download, RefreshRight, Search } from '@element-plus/icons-vue'
import CheckboxReviewActions from '@/components/CheckboxReviewActions.vue'
import ParseProgress from '@/components/ParseProgress.vue'
import TableCells from '@/components/TableCells.vue'
import { getErrorMessage as errMsg } from '@/api/http'
import { getMaterialText } from '@/api/materials'
import type { ContractFileBrief, MaterialItem, MaterialTextPage, OperationRecordDetail } from '@/api/types'
import { formatActorLabel, formatActorTitle, formatDateTime, formatParseSource } from '@/utils/format'
import { DEFAULT_LIST_PAGE_SIZE, LIST_PAGE_SIZES } from '@/utils/listPagination'
import { concisePurposeLabel } from '@/utils/materialSuggestions'
import { selectionNote } from '@/utils/readability'
import {
  formatMaterialVolumeSummary,
  highlightTextTokens,
  priorRevisionsNewestFirst,
  resolveMaterialStatusBadge,
  revisionVersionNumber,
} from './materialsShared'

const props = defineProps<{
  visible: boolean
  material: MaterialItem | null
  isSharedWorkspace: boolean
  isCompactViewport: boolean
  isParsing: boolean
  isReparsing: boolean
  isReparseDisabled: boolean
  parseRecord?: OperationRecordDetail
  isDisconnected: boolean
  retryingBusy: boolean
  retryingOffline?: boolean
  refreshSeq: number
  resetPageOnRefresh: boolean
}>()

const emit = defineEmits<{
  'update:visible': [value: boolean]
  'open-revisions': [material: MaterialItem]
  download: [material: MaterialItem]
  reparse: [material: MaterialItem]
  'open-checkbox-review': [file: ContractFileBrief]
  'retry-checkbox': [file: ContractFileBrief]
}>()

const data = ref<MaterialTextPage | null>(null)
const error = ref('')
const loading = ref(false)
const page = ref(1)
const pageSize = ref(DEFAULT_LIST_PAGE_SIZE)
const previewKeyword = ref('')
let previewSeq = 0

const statusBadge = computed(() =>
  resolveMaterialStatusBadge(props.material ?? ({} as MaterialItem), { isReparsing: props.isReparsing }),
)

const previewHitCount = computed<number>(() => {
  const kw = previewKeyword.value.trim().toLowerCase()
  if (!kw || !data.value?.items?.length) return 0
  let count = 0
  for (const seg of data.value.items) {
    const src = (seg.text || '').toLowerCase()
    let pos = 0
    while (pos < src.length) {
      const idx = src.indexOf(kw, pos)
      if (idx < 0) break
      count += 1
      pos = idx + kw.length
    }
  }
  return count
})

async function loadPreviewText(): Promise<void> {
  const m = props.material
  if (!m) return
  const seq = ++previewSeq
  loading.value = true
  error.value = ''
  try {
    const res = await getMaterialText(m.id, { page: page.value, page_size: pageSize.value })
    if (seq === previewSeq) data.value = res
  } catch (e) {
    if (seq === previewSeq) {
      data.value = null
      error.value = errMsg(e, '加载提取文本失败，可下载原件核查。')
    }
  } finally {
    if (seq === previewSeq) loading.value = false
  }
}

function onPreviewSize(size: number): void {
  pageSize.value = size
  onPreviewPage(1)
}

function onPreviewPage(p: number): void {
  page.value = p
  void loadPreviewText()
}

watch(
  [() => props.visible, () => props.material?.id],
  ([open, id], prev) => {
    const [prevOpen, prevId] = prev ?? [false, undefined]
    if (!open) {
      previewSeq += 1
      loading.value = false
      return
    }
    if (id && (!prevOpen || id !== prevId)) {
      previewSeq += 1
      loading.value = false
      data.value = null
      page.value = 1
      previewKeyword.value = ''
      void loadPreviewText()
    }
  },
  { immediate: true },
)

watch(
  () => props.refreshSeq,
  () => {
    if (!props.visible || !props.material) return
    if (props.resetPageOnRefresh) page.value = 1
    data.value = null
    void loadPreviewText()
  },
)

onUnmounted(() => {
  previewSeq += 1
  loading.value = false
})
</script>

<style scoped>
.selection-note {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 4px 14px;
  font-size: 13px;
  line-height: 1.6;
}
.preview-wrap { display: flex; flex-direction: column; gap: 12px; height: 100%; }
.preview-upload-meta { display: inline-flex; align-items: center; flex-wrap: wrap; gap: 8px; }
.preview-telemetry {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  padding-bottom: 10px;
  border-bottom: 1px solid var(--border-light, #d8dce3);
}
.preview-meta,
.preview-actions { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; }
.preview-actions .el-button + .el-button { margin-left: 0; }
.preview-search-bar { display: flex; align-items: center; gap: 10px; }
.preview-hit-count { flex-shrink: 0; }
.segment-list {
  flex: 1;
  min-height: 180px;
  overflow: auto;
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.segment-item {
  border: 1px solid var(--border-light, #d8dce3);
  border-radius: var(--radius-sm, 4px);
  padding: 10px 12px;
  background: var(--bg-surface, #ffffff);
}
.segment-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
  padding-bottom: 6px;
  margin-bottom: 6px;
  border-bottom: 1px solid var(--border-light, #d8dce3);
}
.segment-head-left { display: inline-flex; align-items: center; gap: 8px; min-width: 0; }
.segment-index { font-size: 11.5px; color: var(--text-muted, #646973); }
.segment-locator { font-size: 12px; font-weight: 600; color: var(--brand-primary, #284b9a); }
.segment-text { font-size: 13px; line-height: 1.72; color: var(--text-primary, #18181b); }
.verbatim-mark {
  background: var(--highlight-bg, #fef08a);
  color: var(--highlight-ink, #543b0b);
  padding: 1px 3px;
  border-radius: 2px;
  font-weight: 600;
}
.preview-pagination { margin-top: 4px; }

@media (forced-colors: active) {
  .segment-item { border: 1px solid CanvasText; }
  .verbatim-mark { background: Highlight; color: HighlightText; outline: 1px solid CanvasText; }
}
</style>
