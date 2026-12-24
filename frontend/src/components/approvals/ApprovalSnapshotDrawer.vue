<script setup lang="ts">
import ListPagination from '@/components/ListPagination.vue'
import { DEFAULT_LIST_PAGE_SIZE } from '@/utils/listPagination'
import { computed, nextTick, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import {
  Document,
  Download,
  FolderOpened,
  Reading,
  Search,
  Stamp,
  WarningFilled,
} from '@element-plus/icons-vue'
import {
  downloadApprovalFile,
  getApprovalFileText,
} from '@/api/approvals'
import { getErrorMessage as errMsg } from '@/api/http'
import type { ApprovalCitationItem, ApprovalFileItem, SegmentItem } from '@/api/types'
import { classifyApprovalFiles } from '@/utils/approval'
import { formatParseSource, splitByCodePointHighlight } from '@/utils/format'

const pageSize = ref(DEFAULT_LIST_PAGE_SIZE)

const props = defineProps<{
  modelValue: boolean
  approvalId: string
  files: ApprovalFileItem[]
  initialFileId?: string
  initialCitation?: ApprovalCitationItem | null
}>()

const emit = defineEmits<{
  'update:modelValue': [value: boolean]
}>()

const visible = computed({
  get: () => props.modelValue,
  set: (val: boolean) => emit('update:modelValue', val),
})

const activeFileId = ref('')
const page = ref(1)
const total = ref(0)
const segments = ref<SegmentItem[]>([])
const pinnedCitedSegment = ref<SegmentItem | null>(null)
const textLoading = ref(false)
const textError = ref('')
const downloading = ref(false)
const segmentListRef = ref<HTMLElement | null>(null)

let textReqSeq = 0

const classifiedFiles = computed(() => classifyApprovalFiles(props.files))

const activeFile = computed<ApprovalFileItem | null>(() => {
  if (!props.files.length) return null
  return (
    props.files.find((f) => f.id === activeFileId.value) ??
    classifiedFiles.value.actualFiles[0] ??
    props.files[0] ??
    null
  )
})

const isActiveFileArchive = computed<boolean>(() =>
  Boolean(activeFile.value && classifiedFiles.value.isArchiveId.has(activeFile.value.id)),
)

const archiveMemberFiles = computed<ApprovalFileItem[]>(() => {
  if (!activeFile.value || !isActiveFileArchive.value) return []
  const archName = (activeFile.value.name ?? '').trim()
  const matched = classifiedFiles.value.actualFiles.filter(
    (f) => (f.archive_name ?? '').trim() === archName,
  )
  return matched.length > 0 ? matched : classifiedFiles.value.actualFiles
})

const activeCitationForFile = computed<ApprovalCitationItem | null>(() => {
  const c = props.initialCitation
  if (!c) return null
  if (!c.snapshot_file_id) return c
  return c.snapshot_file_id === activeFile.value?.id ? c : null
})

const citationBelongsToOtherFile = computed<ApprovalFileItem | null>(() => {
  const c = props.initialCitation
  if (!c?.snapshot_file_id) return null
  if (c.snapshot_file_id === activeFile.value?.id) return null
  return props.files.find((f) => f.id === c.snapshot_file_id) ?? null
})

function fileBucketLabel(file: ApprovalFileItem): string {
  if (classifiedFiles.value.isArchiveId.has(file.id)) {
    return '来源压缩包（仅原件下载）'
  }
  return file.type === 'contracts' ? '合同依据' : '验收材料'
}

function fileBucketChipClass(file: ApprovalFileItem): string {
  if (classifiedFiles.value.isArchiveId.has(file.id)) {
    return 'is-incomplete'
  }
  return file.type === 'contracts' ? 'is-brand' : 'is-neutral'
}

function isSegmentCited(seg: SegmentItem): boolean {
  const c = activeCitationForFile.value
  if (!c) return false
  if (c.segment_id && seg.id === c.segment_id) return true
  if (!c.segment_id && c.quote && seg.text.includes(c.quote)) return true
  return false
}

function renderSegmentParts(seg: SegmentItem): { before: string; match: string; after: string } {
  const c = activeCitationForFile.value
  if (!c || !isSegmentCited(seg)) {
    return { before: seg.text, match: '', after: '' }
  }
  return splitByCodePointHighlight(seg.text, c.start, c.end, c.quote)
}

const showPinnedSegment = computed(() => {
  const pinned = pinnedCitedSegment.value
  if (!pinned || !activeCitationForFile.value) return false
  return !segments.value.some((s) => s.id === pinned.id)
})

async function scrollToHighlightedSegment(): Promise<void> {
  await nextTick()
  const container = segmentListRef.value
  if (!container) return
  const target = container.querySelector<HTMLElement>('[data-segment-highlighted="true"]')
  if (target) {
    target.scrollIntoView({ block: 'center', behavior: 'smooth' })
  }
}

async function loadTextPage(targetPage: number, useCitationAnchor = false, size = pageSize.value): Promise<void> {
  const file = activeFile.value
  if (!props.modelValue || !props.approvalId || !file?.id) {
    segments.value = []
    total.value = 0
    pinnedCitedSegment.value = null
    return
  }

  if (classifiedFiles.value.isArchiveId.has(file.id) && (file.parse_status === 'raw_only' || !file.parse_version_id)) {
    textReqSeq++
    segments.value = []
    total.value = 0
    pinnedCitedSegment.value = null
    textError.value = ''
    textLoading.value = false
    return
  }

  const seq = ++textReqSeq
  textLoading.value = true
  textError.value = ''

  try {
    const cit = useCitationAnchor ? activeCitationForFile.value : null
    if (cit?.segment_id) {
      const segRes = await getApprovalFileText(props.approvalId, file.id, {
        segment_id: cit.segment_id,
        page_size: size,
      })
      if (seq !== textReqSeq) return

      pinnedCitedSegment.value = segRes.items.find((s) => s.id === cit.segment_id) ?? null
      // The anchor response contains only its neighbors; fetch the complete containing page.
      targetPage = segRes.page || 1
    }

    const res = await getApprovalFileText(props.approvalId, file.id, {
      page: targetPage,
      page_size: size,
    })
    if (seq !== textReqSeq) return
    segments.value = res.items ?? []
    total.value = res.total ?? segments.value.length
    pageSize.value = size
    page.value = res.page || targetPage
    if (useCitationAnchor && cit) {
      void scrollToHighlightedSegment()
    }
  } catch (e) {
    if (seq !== textReqSeq) return
    segments.value = []
    total.value = 0
    textError.value = errMsg(e, '加载送审快照提取文本失败，可下载原件核查。')
  } finally {
    if (seq === textReqSeq) {
      textLoading.value = false
    }
  }
}

function initializeDrawerSelection(): void {
  if (!props.modelValue) return
  const fallbackFirstId = classifiedFiles.value.actualFiles[0]?.id || props.files[0]?.id || ''
  const desiredFileId =
    props.initialFileId ||
    props.initialCitation?.snapshot_file_id ||
    fallbackFirstId
  const exists = props.files.some((f) => f.id === desiredFileId)
  activeFileId.value = exists ? desiredFileId : fallbackFirstId
  page.value = 1
  pinnedCitedSegment.value = null
  void loadTextPage(1, true)
}

watch(
  () => [props.modelValue, props.initialFileId, props.initialCitation] as const,
  ([open]) => {
    if (open) {
      initializeDrawerSelection()
    }
  },
  { immediate: true },
)

function handleFileChange(nextFileId: string): void {
  if (!nextFileId || nextFileId === activeFileId.value) return
  activeFileId.value = nextFileId
  page.value = 1
  pinnedCitedSegment.value = null
  void loadTextPage(1, Boolean(activeCitationForFile.value))
}

function handlePageChange(nextPage: number): void {
  void loadTextPage(nextPage, false)
}

async function handleDownload(): Promise<void> {
  const file = activeFile.value
  if (!props.approvalId || !file?.id) return
  downloading.value = true
  try {
    await downloadApprovalFile(props.approvalId, file.id, file.name || 'snapshot-file')
  } catch (e) {
    ElMessage.error(errMsg(e, '下载送审快照原件失败'))
  } finally {
    downloading.value = false
  }
}
</script>

<template>
  <el-drawer
    v-model="visible"
    size="880px"
    append-to-body
    destroy-on-close
    class="approval-snapshot-drawer"
    data-approval-snapshot-drawer
  >
    <template #header>
      <div class="drawer-header-wrap">
        <div class="drawer-title-row">
          <span class="swiss-chip is-brand">
            <el-icon><Reading /></el-icon>
            <span>送审固化快照证据</span>
          </span>
          <span class="drawer-main-title">
            {{ activeFile?.name || '送审快照文件审阅' }}
          </span>
        </div>
        <p class="drawer-subtitle">
          当前查阅的是提交送审时刻锁定的不可篡改文件快照，与提交人个人资料库后续变更严格隔离。
        </p>
      </div>
    </template>

    <div class="drawer-body-layout">
      <!-- Snapshot File Switcher & Download Bar -->
      <div class="snapshot-toolbar" data-snapshot-file-bar>
        <div class="toolbar-file-picker">
          <label class="picker-label" for="approval-snapshot-file-select">快照文件</label>
          <el-select
            id="approval-snapshot-file-select"
            :model-value="activeFile?.id || ''"
            filterable
            placeholder="选择本次送审快照文件"
            class="snapshot-file-select"
            data-snapshot-file-select
            :disabled="files.length === 0"
            @update:model-value="handleFileChange"
          >
            <el-option-group
              v-if="classifiedFiles.actualFiles.length > 0"
              :label="`实际材料/合同（${classifiedFiles.actualFiles.length} 份）`"
            >
              <el-option
                v-for="f in classifiedFiles.actualFiles"
                :key="f.id"
                :value="f.id"
                :label="`${f.name}（${fileBucketLabel(f)}${f.archive_name ? ` · 来源包：${f.archive_name}` : ''}）`"
              >
                <div class="file-option-row">
                  <span class="swiss-chip" :class="fileBucketChipClass(f)">
                    {{ fileBucketLabel(f) }}
                  </span>
                  <span class="file-option-name" :title="f.archive_path || f.name">
                    {{ f.name }}
                  </span>
                  <span v-if="f.archive_name" class="file-option-pkg">
                    来源包：{{ f.archive_name }}
                  </span>
                </div>
              </el-option>
            </el-option-group>

            <el-option-group
              v-if="classifiedFiles.archiveFiles.length > 0"
              :label="`来源压缩包（仅原件下载 · ${classifiedFiles.archiveFiles.length} 个）`"
            >
              <el-option
                v-for="f in classifiedFiles.archiveFiles"
                :key="f.id"
                :value="f.id"
                :label="`${f.name}（原包留档 · 仅原件下载）`"
              >
                <div class="file-option-row">
                  <span class="swiss-chip is-incomplete">原包留档</span>
                  <span class="file-option-name" :title="f.name">{{ f.name }}</span>
                </div>
              </el-option>
            </el-option-group>
          </el-select>

          <span
            v-if="activeFile"
            class="swiss-chip"
            :class="fileBucketChipClass(activeFile)"
          >
            <el-icon>
              <FolderOpened v-if="isActiveFileArchive" />
              <Stamp v-else-if="activeFile.type === 'contracts'" />
              <Document v-else />
            </el-icon>
            <span>{{ fileBucketLabel(activeFile) }}</span>
          </span>
        </div>

        <el-button
          size="small"
          :icon="Download"
          :loading="downloading"
          :disabled="!activeFile"
          data-download-snapshot-file
          @click="handleDownload"
        >
          {{ isActiveFileArchive ? '下载原压缩包' : '下载送审快照原件' }}
        </el-button>
      </div>

      <div class="drawer-workspace-split" :class="{ 'has-rail': files.length > 1 }">
        <!-- Left Categorized File List Rail -->
        <aside
          v-if="files.length > 1"
          class="drawer-file-rail"
          data-snapshot-file-rail
          aria-label="快照文件分类目录"
        >
          <div v-if="classifiedFiles.actualFiles.length > 0" class="rail-group">
            <div class="rail-group-title">
              实际材料/合同 ({{ classifiedFiles.actualFiles.length }})
            </div>
            <button
              v-for="f in classifiedFiles.actualFiles"
              :key="f.id"
              type="button"
              class="rail-file-btn"
              :class="{ 'is-active': activeFile?.id === f.id }"
              :data-rail-file-item="f.id"
              @click="handleFileChange(f.id)"
            >
              <div class="rail-file-head">
                <span class="rail-kind-tag" :class="f.type === 'contracts' ? 'is-contract' : 'is-material'">
                  {{ f.type === 'contracts' ? '合同依据' : '验收材料' }}
                </span>
                <span class="rail-file-name" :title="f.archive_path || f.name">{{ f.name }}</span>
              </div>
              <div v-if="f.archive_name" class="rail-file-sub" :title="f.archive_name">
                来源包：{{ f.archive_name }}
              </div>
            </button>
          </div>

          <div v-if="classifiedFiles.archiveFiles.length > 0" class="rail-group is-archive-group">
            <div class="rail-group-title">
              来源压缩包（仅原件下载） ({{ classifiedFiles.archiveFiles.length }})
            </div>
            <button
              v-for="f in classifiedFiles.archiveFiles"
              :key="f.id"
              type="button"
              class="rail-file-btn is-archive-btn"
              :class="{ 'is-active': activeFile?.id === f.id }"
              :data-rail-file-item="f.id"
              @click="handleFileChange(f.id)"
            >
              <div class="rail-file-head">
                <span class="rail-kind-tag is-archive">原包留档</span>
                <span class="rail-file-name" :title="f.name">{{ f.name }}</span>
              </div>
              <div class="rail-file-sub">仅供下载原包核查</div>
            </button>
          </div>
        </aside>

        <!-- Right Evidence Content Column -->
        <div class="drawer-content-col">
          <div
            v-if="activeFile && (!isActiveFileArchive && (activeFile.archive_name || activeFile.archive_path))"
            class="archive-path-bar mono-text"
          >
            <span v-if="activeFile.archive_name">来源包：{{ activeFile.archive_name }}</span>
            <span v-if="activeFile.archive_name && activeFile.archive_path"> · </span>
            <span v-if="activeFile.archive_path">归档路径：{{ activeFile.archive_path }}</span>
          </div>

          <!-- Cross-file citation return prompt -->
          <div
            v-if="citationBelongsToOtherFile"
            class="swiss-callout"
            data-citation-other-file-notice
          >
            <span>
              当前点击的引文位于文件「<strong>{{ citationBelongsToOtherFile.name }}</strong>」。
            </span>
            <el-button
              size="small"
              type="primary"
              link
              @click="handleFileChange(citationBelongsToOtherFile.id)"
            >
              切回引文所在文件
            </el-button>
          </div>

          <!-- Active Citation Evidence Card -->
          <div
            v-if="activeCitationForFile"
            class="citation-anchor-card"
            data-snapshot-citation-card
          >
            <div class="citation-anchor-head">
              <span class="swiss-chip is-brand">
                <el-icon><Search /></el-icon>
                <span>当前定位引文</span>
              </span>
              <span v-if="activeCitationForFile.locator_label" class="mono-text locator-pill">
                {{ activeCitationForFile.locator_label }}
              </span>
              <span v-if="activeCitationForFile.segment_id" class="mono-text muted-seg-id">
                段号 {{ activeCitationForFile.segment_id }}
              </span>
              <span v-if="activeCitationForFile.parse_source" class="swiss-chip is-neutral">
                {{ formatParseSource(activeCitationForFile.parse_source) }}
              </span>
            </div>
            <div v-if="activeCitationForFile.quote" class="quote-box">
              <mark class="quote-highlight">{{ activeCitationForFile.quote }}</mark>
            </div>
          </div>

          <!-- Empty files fallback -->
          <div v-if="!activeFile" class="empty-placeholder">
            本次送审快照暂无关联文件记录。
          </div>

          <!-- Dedicated Raw-Only Source Archive Notice & Member List -->
          <section
            v-else-if="isActiveFileArchive"
            class="archive-raw-only-panel"
            data-archive-raw-only-notice
            aria-label="来源压缩包原件留档说明"
          >
            <div class="swiss-callout archive-callout">
              <el-icon class="archive-callout-icon"><FolderOpened /></el-icon>
              <div class="archive-callout-body">
                <strong>此项为上传来源压缩包原件留档，正文请查看下方展开的实际成员文件，或直接下载原压缩包</strong>
                <div class="archive-callout-actions">
                  <el-button
                    type="primary"
                    size="small"
                    :icon="Download"
                    :loading="downloading"
                    @click="handleDownload"
                  >
                    下载原压缩包（{{ activeFile.name }}）
                  </el-button>
                </div>
              </div>
            </div>

            <div v-if="archiveMemberFiles.length > 0" class="archive-members-box">
              <div class="archive-members-head">
                展开的实际成员文件（{{ archiveMemberFiles.length }} 份 · 点击直接查阅提取正文）
              </div>
              <div class="archive-members-list">
                <button
                  v-for="m in archiveMemberFiles"
                  :key="m.id"
                  type="button"
                  class="archive-member-item"
                  @click="handleFileChange(m.id)"
                >
                  <span
                    class="swiss-chip"
                    :class="m.type === 'contracts' ? 'is-brand' : 'is-neutral'"
                  >
                    {{ m.type === 'contracts' ? '合同依据' : '验收材料' }}
                  </span>
                  <span class="archive-member-name">{{ m.name }}</span>
                  <span v-if="m.archive_path" class="mono-text archive-member-path">
                    {{ m.archive_path }}
                  </span>
                </button>
              </div>
            </div>
          </section>

          <section v-else class="snapshot-text" aria-label="提取文本与引文">
            <div ref="segmentListRef" v-loading="textLoading" class="text-pane-scroll">
              <!-- Pinned cited segment when segment is outside current page -->
              <div
                v-if="showPinnedSegment && pinnedCitedSegment"
                class="segment-card is-highlighted is-pinned"
                data-pinned-cited-segment
              >
                <div class="segment-head">
                  <span class="swiss-chip is-brand">引文命中原段</span>
                  <span class="segment-locator">
                    {{ pinnedCitedSegment.locator_label || pinnedCitedSegment.locator_type || '命中片段' }}
                  </span>
                  <span class="mono-text muted-seg-id">#{{ pinnedCitedSegment.id }}</span>
                  <span v-if="pinnedCitedSegment.parse_source" class="swiss-chip is-neutral">
                    {{ formatParseSource(pinnedCitedSegment.parse_source) }}
                  </span>
                </div>
                <div class="segment-body">
                  <span>{{ renderSegmentParts(pinnedCitedSegment).before }}</span>
                  <mark
                    v-if="renderSegmentParts(pinnedCitedSegment).match"
                    class="quote-highlight"
                  >{{ renderSegmentParts(pinnedCitedSegment).match }}</mark>
                  <span>{{ renderSegmentParts(pinnedCitedSegment).after }}</span>
                </div>
              </div>

              <div v-if="textError" class="swiss-callout is-warning" role="alert">
                <el-icon><WarningFilled /></el-icon>
                <div class="error-callout-body">
                  <div>{{ textError }}</div>
                  <div class="error-callout-actions">
                    <el-button size="small" :icon="Download" :loading="downloading" @click="handleDownload">
                      下载送审快照原件
                    </el-button>
                  </div>
                </div>
              </div>

              <div
                v-else-if="!textLoading && segments.length === 0"
                class="empty-placeholder"
              >
                <p>该快照文件暂无可展示的提取文本片段（可能为纯扫描件或仅原件留档）。</p>
                <div class="empty-actions">
                  <el-button size="small" :icon="Download" :loading="downloading" @click="handleDownload">
                    下载送审快照原件
                  </el-button>
                </div>
              </div>

              <div v-else class="segments-stack">
                <article
                  v-for="(seg, idx) in segments"
                  :key="seg.id || idx"
                  class="segment-card"
                  :class="{ 'is-highlighted': isSegmentCited(seg) }"
                  :data-segment-id="seg.id"
                  :data-segment-highlighted="isSegmentCited(seg) ? 'true' : undefined"
                >
                  <div class="segment-head">
                    <span class="segment-locator">
                      {{
                        seg.locator_label ||
                        seg.locator_type ||
                        `片段 #${(page - 1) * pageSize + idx + 1}`
                      }}
                    </span>
                    <span v-if="isSegmentCited(seg)" class="swiss-chip is-brand">
                      当前引文命中
                    </span>
                    <span v-if="seg.parse_source" class="swiss-chip is-neutral">
                      {{ formatParseSource(seg.parse_source) }}
                    </span>
                    <span class="mono-text muted-seg-id">#{{ seg.id }}</span>
                  </div>
                  <div class="segment-body">
                    <template v-if="isSegmentCited(seg)">
                      <span>{{ renderSegmentParts(seg).before }}</span>
                      <mark
                        v-if="renderSegmentParts(seg).match"
                        class="quote-highlight"
                      >{{ renderSegmentParts(seg).match }}</mark>
                      <span>{{ renderSegmentParts(seg).after }}</span>
                    </template>
                    <template v-else>{{ seg.text }}</template>
                  </div>
                </article>
              </div>
            </div>

            <ListPagination :page="page" :size="pageSize" :total="total"
              @update:page="handlePageChange" @update:size="loadTextPage(1, segments.some(isSegmentCited), $event)" />
          </section>
        </div>
      </div>
    </div>
  </el-drawer>
</template>

<style scoped>
.drawer-header-wrap {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.drawer-title-row {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.drawer-main-title {
  font-size: 15.5px;
  font-weight: 600;
  color: var(--text-primary);
  word-break: break-all;
}

.drawer-subtitle {
  margin: 0;
  font-size: 12px;
  font-weight: 400;
  color: var(--text-muted);
}

.drawer-body-layout {
  display: flex;
  flex-direction: column;
  gap: 12px;
  height: calc(100dvh - 118px);
  min-height: 420px;
}

.snapshot-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  flex-wrap: wrap;
  padding: 10px 12px;
  background: var(--bg-subtle);
  border: 1px solid var(--border-light);
  border-radius: var(--radius-sm);
}

.toolbar-file-picker {
  display: flex;
  align-items: center;
  gap: 8px;
  flex: 1;
  min-width: 240px;
  flex-wrap: wrap;
}

.picker-label {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--text-secondary);
  white-space: nowrap;
}

.snapshot-file-select {
  flex: 1;
  min-width: 220px;
  max-width: 400px;
}

.file-option-row {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.file-option-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 13px;
}

.file-option-pkg {
  margin-left: auto;
  font-size: 11.5px;
  color: var(--text-muted);
  white-space: nowrap;
}

.drawer-workspace-split {
  display: flex;
  flex-direction: column;
  flex: 1;
  min-height: 0;
  gap: 12px;
}

.drawer-workspace-split.has-rail {
  display: grid;
  grid-template-columns: 220px minmax(0, 1fr);
  gap: 12px;
}

.drawer-file-rail {
  border: 1px solid var(--border-light);
  border-radius: var(--radius-sm);
  background: var(--bg-subtle);
  padding: 8px;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: 10px;
  min-height: 0;
}

.rail-group {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.rail-group.is-archive-group {
  padding-top: 8px;
  border-top: 1px dashed var(--border-light);
}

.rail-group-title {
  font-size: 11px;
  font-weight: 700;
  color: var(--text-muted);
  padding: 2px 4px;
  letter-spacing: 0.01em;
}

.rail-file-btn {
  appearance: none;
  border: 1px solid transparent;
  background: var(--bg-surface);
  border-radius: var(--radius-sm);
  padding: 6px 8px;
  text-align: left;
  cursor: pointer;
  display: flex;
  flex-direction: column;
  gap: 3px;
  font-family: inherit;
  transition: border-color 0.12s ease, background-color 0.12s ease;
}

.rail-file-btn:hover {
  border-color: var(--border-strong);
}

.rail-file-btn.is-active {
  background: var(--brand-primary-soft);
  border-color: var(--brand-primary);
}

.rail-file-btn.is-archive-btn {
  background: #F7F8FA;
}

.rail-file-head {
  display: flex;
  align-items: center;
  gap: 5px;
  min-width: 0;
}

.rail-kind-tag {
  font-size: 10.5px;
  font-weight: 700;
  padding: 1px 5px;
  border-radius: 3px;
  flex-shrink: 0;
}

.rail-kind-tag.is-contract {
  background: var(--brand-primary-soft);
  color: var(--brand-primary);
}

.rail-kind-tag.is-material {
  background: var(--bg-subtle);
  color: var(--text-secondary);
}

.rail-kind-tag.is-archive {
  background: var(--status-incomplete-bg);
  color: var(--status-incomplete);
}

.rail-file-name {
  font-size: 12px;
  font-weight: 600;
  color: var(--text-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rail-file-sub {
  font-size: 11px;
  color: var(--text-muted);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.drawer-content-col {
  display: flex;
  flex-direction: column;
  gap: 10px;
  min-height: 0;
  min-width: 0;
  flex: 1;
}

.archive-raw-only-panel {
  display: flex;
  flex-direction: column;
  gap: 12px;
  flex: 1;
  min-height: 0;
  overflow-y: auto;
}

.archive-callout {
  align-items: flex-start;
  background: var(--bg-subtle);
  border-color: var(--border-strong);
  border-left: 3px solid var(--brand-primary);
}

.archive-callout-icon {
  font-size: 18px;
  color: var(--brand-primary);
  margin-top: 2px;
  flex-shrink: 0;
}

.archive-callout-body {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.archive-callout-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.archive-members-box {
  border: 1px solid var(--border-light);
  border-radius: var(--radius-sm);
  background: var(--bg-surface);
  overflow: hidden;
}

.archive-members-head {
  padding: 8px 12px;
  background: var(--bg-subtle);
  border-bottom: 1px solid var(--border-light);
  font-size: 12.5px;
  font-weight: 700;
  color: var(--text-secondary);
}

.archive-members-list {
  display: flex;
  flex-direction: column;
}

.archive-member-item {
  appearance: none;
  border: none;
  border-bottom: 1px solid var(--border-light);
  background: var(--bg-surface);
  padding: 8px 12px;
  display: flex;
  align-items: center;
  gap: 8px;
  cursor: pointer;
  text-align: left;
  font-family: inherit;
}

.archive-member-item:last-child {
  border-bottom: none;
}

.archive-member-item:hover {
  background: var(--table-row-hover);
}

.archive-member-name {
  font-size: 13px;
  font-weight: 600;
  color: var(--brand-primary);
}

.archive-member-path {
  margin-left: auto;
  font-size: 11.5px;
  color: var(--text-muted);
}

@media (max-width: 720px) {
  .drawer-workspace-split.has-rail {
    grid-template-columns: 1fr;
  }

  .drawer-file-rail {
    max-height: 150px;
  }
}

.archive-path-bar {
  font-size: 12px;
  color: var(--text-muted);
  padding: 4px 10px;
  background: var(--bg-canvas);
  border: 1px solid var(--border-light);
  border-radius: var(--radius-sm);
  word-break: break-all;
}

.citation-anchor-card {
  padding: 10px 12px;
  background: var(--brand-primary-soft);
  border: 1px solid var(--brand-primary-border);
  border-radius: var(--radius-sm);
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.citation-anchor-head {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.locator-pill {
  padding: 1px 7px;
  background: var(--bg-surface);
  border: 1px solid var(--border-light);
  border-radius: var(--radius-sm);
  color: var(--text-primary);
  font-weight: 600;
}

.muted-seg-id {
  color: var(--text-muted);
  font-size: 12px;
  margin-left: auto;
}

.snapshot-text {
  display: flex;
  flex-direction: column;
  flex: 1;
  min-height: 0;
}

.text-pane-scroll {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding-right: 4px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.segments-stack {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.segment-card {
  background: var(--bg-surface);
  border: 1px solid var(--border-light);
  border-radius: var(--radius-sm);
  padding: 10px 12px;
}

.segment-card.is-highlighted {
  border-color: var(--brand-primary);
  border-left: 3px solid var(--brand-primary);
  background: #FAFBFD;
}

.segment-card.is-pinned {
  background: var(--brand-primary-soft);
}

.segment-head {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  margin-bottom: 6px;
  padding-bottom: 6px;
  border-bottom: 1px dashed var(--border-light);
}

.segment-locator {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--text-secondary);
}

.segment-body {
  font-size: 13px;
  line-height: 1.65;
  color: var(--text-primary);
  white-space: pre-wrap;
  word-break: break-word;
}

.drawer-pagination {
  margin-top: 10px;
  padding-top: 8px;
  border-top: 1px solid var(--border-light);
}

.error-callout-body {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.error-callout-actions,
.empty-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  justify-content: center;
  flex-wrap: wrap;
  margin-top: 8px;
}
</style>
