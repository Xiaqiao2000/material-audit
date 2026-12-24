<script setup lang="ts">
import { DEFAULT_LIST_PAGE_SIZE, useListPage } from '@/utils/listPagination'
import ListPagination from '@/components/ListPagination.vue'
import PagedRows from '@/components/PagedRows.vue'
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import {
  ArrowRight,
  CopyDocument,
  Document,
  InfoFilled,
} from '@element-plus/icons-vue'
import type {
  AuditDetailResponse,
  AuditFileCheckItem,
  AuditSnapshotFileRef,
  CitationItem,
} from '@/api/types'
import { formatCheckMethodLabel, normalizeCheckMethod } from '@/utils/auditRules'
import {
  displayEvidenceFileName,
  displayEvidencePath,
  displayRuleTitle,
  formatCitationContextTitle,
  isHeaderOnlyCitation,
  textSourceTag,
  verdictPill,
  visibleRuleCode,
} from '@/utils/ruleDisplay'
import { resolveFindingText } from '@/utils/findingBrief'
import { fileCoverageNote } from '@/utils/auditCoverage'
import {
  formatContractPartialWarning,
  formatContractUnreadableWarning,
} from '@/utils/readability'
import type {
  InspectorBasisCitation,
  InspectorFileItem,
  InspectorFilePosition,
  InspectorFindingItem,
  OpenCitationContext,
} from './fileReviewTypes'

const props = defineProps<{
  report: AuditDetailResponse | null
  file: InspectorFileItem
  position: InspectorFilePosition
  activeFindingIndex: number
  contractFileIds: Set<string>
  fileNameById: Map<string, string>
  downloadingId: string
  canViewContractSnapshot: boolean
  someUnreadableSomeReadable: boolean
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'step-file', delta: -1 | 1): void
  (e: 'select-finding', index: number): void
  (e: 'open-snapshot', raw: AuditSnapshotFileRef): void
  (e: 'download-file', fileId: string, fileName: string): void
  (e: 'open-citation', citation: CitationItem, context: OpenCitationContext): void
}>()

const headRef = ref<HTMLElement | null>(null)
const bodyRef = ref<HTMLElement | null>(null)
const switcherRef = ref<HTMLDetailsElement | null>(null)
const chooserSummaryRef = ref<HTMLElement | null>(null)
const copiedPathUid = ref('')
let copyFeedbackTimer: ReturnType<typeof setTimeout> | null = null

const passSectionOpen = ref(false)
const expandedCollapsedItemDetails = ref<Record<string, boolean>>({})

defineExpose({
  focusHeader: () => headRef.value?.focus(),
  expandActiveText() {
    if (
      activeFinding.value &&
      !activeFinding.value.isActionable
    ) {
      passSectionOpen.value = true
    }
    if (activeFindingDetailKey.value) expandedFindingDetails.value[activeFindingDetailKey.value] = true
  },
})

const canViewMaterialSnapshot = computed(() =>
  Boolean(
    props.file.fileId &&
      props.file.readabilityKey !== 'failed' &&
      props.file.readabilityKey !== 'raw_only' &&
      props.file.resolvedReadability.state !== 'unreadable',
  ),
)

function emptyFileCheckMessage(file: InspectorFileItem): string {
  if (file.readabilityKey === 'failed' || file.resolvedReadability.state === 'unreadable') {
    return '该文件未能提取可读正文，自动核验未生成引文，请下载原件人工核查或补交可读文件。'
  }
  if (file.readabilityKey === 'raw_only') {
    return '该文件仅原件留档，未提取正文参与自动核验，请按需下载原件复核。'
  }
  return '本轮核验结果没有引用此文件。可点击「完整快照」审阅解析文本或下载原件。'
}
const coverage = computed(() =>
  props.report?.coverage?.files?.find(item => item.id === props.file.fileId),
)

// ---- Copy Full Archive Path ----
async function copyFullPath(): Promise<void> {
  const text = props.file.canonicalFullPath
  if (!text) return
  let copied = false
  try {
    if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text)
      copied = true
    }
  } catch {
    copied = false
  }
  if (!copied && typeof document !== 'undefined') {
    const ta = document.createElement('textarea')
    ta.value = text
    ta.setAttribute('readonly', 'true')
    ta.style.position = 'fixed'
    ta.style.opacity = '0'
    document.body.appendChild(ta)
    ta.select()
    try {
      copied = document.execCommand('copy')
    } catch {
      copied = false
    } finally {
      document.body.removeChild(ta)
    }
  }
  if (copied) {
    const targetUid = props.file.uid
    copiedPathUid.value = targetUid
    if (copyFeedbackTimer) clearTimeout(copyFeedbackTimer)
    copyFeedbackTimer = setTimeout(() => {
      if (copiedPathUid.value === targetUid) copiedPathUid.value = ''
    }, 1600)
    ElMessage.success('已复制完整路径')
  } else {
    ElMessage.warning('请选中上方完整路径手动复制')
  }
}

// ---- Contract Clause Locator Title ----
function contractClauseTitle(bc: InspectorBasisCitation): string {
  return displayRuleTitle(bc.pointTitle, bc.pointCode)
}

// ---- Delivery Actionable vs Collapsed Passed/N/A Findings ----
const actionableFindings = computed<InspectorFindingItem[]>(() =>
  props.file.bucket === 'material'
    ? props.file.scopedFindings.filter((sf) => sf.isActionable)
    : [],
)

// Keep an open, previously all-passed inspection mounted when its first
// issue arrives. Once the user switches findings, restore the usual grouping.
const keptPassUid = ref('')
const requestedFinding = computed(() => props.file.scopedFindings[props.activeFindingIndex])
const keptPass = computed(() =>
  requestedFinding.value?.uid === keptPassUid.value ? requestedFinding.value : undefined,
)
watch(
  [() => props.file.uid, () => requestedFinding.value?.uid, () => actionableFindings.value.length],
  ([file, uid, count], [oldFile, oldUid, oldCount]) => {
    if (file !== oldFile || uid !== oldUid || !count) {
      keptPassUid.value = ''
    } else if (!oldCount && uid && props.report?.results_version != null) {
      if (passSectionOpen.value) keptPassUid.value = uid
      else emit('select-finding', actionableFindings.value[0]!.indexInFile)
    }
  },
)

const collapsedPassNaFindings = computed<InspectorFindingItem[]>(() =>
  props.file.bucket === 'material'
    ? props.file.scopedFindings.filter(
        (sf) =>
          sf.uid !== keptPass.value?.uid &&
          !sf.isActionable,
      )
    : [],
)

const collapsedPassNaSummaryLabel = computed<string>(() => {
  const passCount = collapsedPassNaFindings.value.filter((sf) => sf.verdict === 'pass').length
  const naCount = collapsedPassNaFindings.value.filter((sf) => sf.verdict === 'not_applicable').length
  const parts: string[] = []
  const batch = collapsedPassNaFindings.value.some(sf => sf.hasFileScope)
  if (passCount > 0) parts.push(`${batch ? '全批通过' : '已通过'} ${passCount} 项`)
  if (naCount > 0) parts.push(`不适用 ${naCount} 项`)
  return parts.join(' · ') || '已通过项'
})

// Primary finding pool shown in the active stack:
// When actionable findings exist, focus strictly on actionable items on first screen;
// when ONLY pass/not_applicable exist, keep them inside the closed-by-default <details>.
const primaryPool = computed<InspectorFindingItem[]>(() => {
  if (keptPass.value) return [...actionableFindings.value, keptPass.value]
  return actionableFindings.value.length > 0 ? actionableFindings.value : collapsedPassNaFindings.value
})

// ---- Delivery Active Finding & Resolved Verbatim Text ----
const activeFinding = computed<InspectorFindingItem | null>(() => {
  if (props.file.bucket !== 'material' || props.file.scopedFindings.length === 0) return null
  const requested = requestedFinding.value
  if (keptPass.value) return keptPass.value
  if (actionableFindings.value.length > 0) {
    if (requested?.isActionable) {
      return requested
    }
    return actionableFindings.value[0] ?? null
  }
  return requested ?? collapsedPassNaFindings.value[0] ?? null
})

const activeResolvedText = computed(() => {
  const f = activeFinding.value
  if (!f) return null
  return resolveFindingText({
    verdict: f.verdict,
    reason: f.reason,
    suggestion: f.suggestion,
    reason_detail: f.reasonDetail,
    suggestion_detail: f.suggestionDetail,
    reason_needs_expand: f.reasonNeedsExpand,
    suggestion_needs_expand: f.suggestionNeedsExpand,
    text_source: f.textSource,
  })
})

const expandedFindingDetails = ref<Record<string, boolean>>({})

const activeFindingDetailKey = computed(() =>
  activeFinding.value ? `${props.file.uid}:${activeFinding.value.uid}` : '',
)

const isActiveFindingExpanded = computed(() =>
  Boolean(activeFindingDetailKey.value && expandedFindingDetails.value[activeFindingDetailKey.value]),
)

function toggleActiveFindingDetail(): void {
  const key = activeFindingDetailKey.value
  if (!key) return
  expandedFindingDetails.value[key] = !expandedFindingDetails.value[key]
}

const activeHasSupplementalDetail = computed(() => {
  const f = activeFinding.value
  const r = activeResolvedText.value
  if (!f || !r) return false
  return Boolean(
    r.reasonDetail ||
      r.suggestionDetail ||
      f.contractBasis ||
      f.extraReasons.length > 0,
  )
})

const activeHasDetailDisclosure = computed(() => {
  const r = activeResolvedText.value
  if (!r) return false
  return Boolean(
    r.hasTextDisclosure ||
      r.reasonNeedsExpand ||
      r.suggestionNeedsExpand ||
      activeHasSupplementalDetail.value,
  )
})

const activeFileCheck = computed<AuditFileCheckItem | null>(() =>
  activeFinding.value?.fileCheck ?? null,
)

function findingTabTitle(sf: InspectorFindingItem): string {
  return displayRuleTitle(sf.title, sf.code)
}

function findingTabTooltip(sf: InspectorFindingItem): string {
  const fc = sf.fileCheck
  const fileCheckText = fc ? `本文件：${verdictPill(fc.verdict).shortLabel}` : ''
  return [
    verdictPill(sf.verdict).shortLabel,
    fileCheckText,
    visibleRuleCode(sf.code),
    findingTabTitle(sf),
    sf.reviewGroup?.trim(),
    formatCheckMethodLabel(sf.checkMethod),
  ]
    .filter(Boolean)
    .join(' · ')
}

function resolveCollapsedFindingText(sf: InspectorFindingItem) {
  return resolveFindingText({
    verdict: sf.verdict,
    reason: sf.reason,
    suggestion: sf.suggestion,
    reason_detail: sf.reasonDetail,
    suggestion_detail: sf.suggestionDetail,
    reason_needs_expand: sf.reasonNeedsExpand,
    suggestion_needs_expand: sf.suggestionNeedsExpand,
    text_source: sf.textSource,
  })
}

function isCollapsedFindingDetailOpen(uid: string): boolean {
  return Boolean(expandedCollapsedItemDetails.value[uid])
}

function toggleCollapsedFindingDetail(uid: string): void {
  expandedCollapsedItemDetails.value[uid] = !expandedCollapsedItemDetails.value[uid]
}

function collapsedFindingHasDisclosure(sf: InspectorFindingItem): boolean {
  const r = resolveCollapsedFindingText(sf)
  return Boolean(r.hasTextDisclosure || r.reasonNeedsExpand || r.reasonDetail || sf.contractBasis)
}

function onOpenCollapsedSubCitation(sf: InspectorFindingItem, c: CitationItem): void {
  const r = resolveCollapsedFindingText(sf)
  const isContract = Boolean(c.snapshot_file_id && props.contractFileIds.has(c.snapshot_file_id))
  emit('open-citation', c, {
    title: formatCitationContextTitle(sf.code, sf.title),
    verdict: sf.verdict,
    textSource: r.textSource || sf.textSource,
    reason: r.reason,
    reasonDetail: r.reasonDetail,
    reasonNeedsExpand: r.reasonNeedsExpand,
    citations: sf.citations,
    isContractBasis: isContract || undefined,
  })
}

// ---- Grouped Evidence Files (`按 snapshot_file_id 分组，合同单列，均默认收起`) ----
interface EvidenceFileGroup {
  fileId: string
  fileName: string
  fullPath: string
  isContract: boolean
  isCurrentFile: boolean
  citations: CitationItem[]
}

const groupedEvidence = computed<{
  deliveryGroups: EvidenceFileGroup[]
  contractGroups: EvidenceFileGroup[]
  totalFiles: number
}>(() => {
  const finding = activeFinding.value
  if (!finding || finding.citations.length === 0) {
    return { deliveryGroups: [], contractGroups: [], totalFiles: 0 }
  }

  const map = new Map<string, EvidenceFileGroup>()
  for (const c of finding.citations) {
    const key = c.snapshot_file_id || c.archive_path || c.display_filename
    if (!key) continue
    let grp = map.get(key)
    if (!grp) {
      const isContract = Boolean(c.snapshot_file_id && props.contractFileIds.has(c.snapshot_file_id)) ||
        props.contractFileIds.has(key)
      const rawName =
        (c.snapshot_file_id ? props.fileNameById.get(c.snapshot_file_id) : undefined) ||
        props.fileNameById.get(key) ||
        c.display_filename ||
        c.archive_path ||
        ''
      const resolvedName = displayEvidenceFileName(rawName)
      const resolvedPath = displayEvidencePath(c.archive_path || rawName)
      grp = {
        fileId: key,
        fileName: resolvedName,
        fullPath: resolvedPath,
        isContract,
        isCurrentFile: Boolean(!isContract && key && key === props.file.fileId),
        citations: [],
      }
      map.set(key, grp)
    }
    grp.citations.push(c)
  }

  const deliveryGroups: EvidenceFileGroup[] = []
  const contractGroups: EvidenceFileGroup[] = []
  for (const grp of map.values()) {
    if (grp.isContract) {
      contractGroups.push(grp)
    } else {
      deliveryGroups.push(grp)
    }
  }

  deliveryGroups.sort((a, b) => Number(b.isCurrentFile) - Number(a.isCurrentFile))
  return {
    deliveryGroups,
    contractGroups,
    totalFiles: deliveryGroups.length + contractGroups.length,
  }
})

function onOpenFindingCitation(c: CitationItem, isContract = false): void {
  const f = activeFinding.value
  const r = activeResolvedText.value
  if (!f || !r) return
  emit('open-citation', c, {
    title: formatCitationContextTitle(f.code, f.title),
    verdict: f.verdict,
    textSource: r.textSource || f.textSource,
    reason: r.reason,
    reasonDetail: r.reasonDetail,
    reasonNeedsExpand: r.reasonNeedsExpand,
    suggestion: r.suggestion,
    suggestionDetail: r.suggestionDetail,
    suggestionNeedsExpand: r.suggestionNeedsExpand,
    citations: f.citations,
    isContractBasis: isContract || undefined,
  })
}

function onOpenContractCitation(bc: InspectorBasisCitation): void {
  emit('open-citation', bc.citation, {
    title: formatCitationContextTitle(bc.pointCode, bc.pointTitle),
    reason: bc.contractBasis || bc.reason,
    citations: bc.allCitations,
    isContractBasis: true,
  })
}

const activeOrderIndex = computed<number>(() => {
  const f = activeFinding.value
  if (!f) return 0
  const idx = primaryPool.value.findIndex((sf) => sf.indexInFile === f.indexInFile)
  return idx >= 0 ? idx : 0
})

const findingPage = useListPage(() => primaryPool.value, [() => props.file.uid])
const collapsedPassPage = useListPage(() => collapsedPassNaFindings.value, [() => props.file.uid])
function revealActiveFinding(): void {
  findingPage.page = Math.floor(activeOrderIndex.value / findingPage.size) + 1
}
watch([activeOrderIndex, () => props.file.uid], revealActiveFinding, { immediate: true })

function onSelectChooserFinding(indexInFile: number): void {
  emit('select-finding', indexInFile)
  if (switcherRef.value) {
    switcherRef.value.open = false
  }
}

// ---- Keyboard Navigation on Closed Finding Chooser & Open List ----
function onChooserSummaryKeydown(e: KeyboardEvent): void {
  const list = primaryPool.value
  if (list.length <= 1) return

  if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
    e.preventDefault()
    const delta = e.key === 'ArrowRight' ? 1 : -1
    const nextOrderIdx = (activeOrderIndex.value + delta + list.length) % list.length
    const target = list[nextOrderIdx]
    if (target) {
      emit('select-finding', target.indexInFile)
    }
    return
  }

  if (e.key === 'ArrowDown') {
    e.preventDefault()
    revealActiveFinding()
    if (switcherRef.value) {
      switcherRef.value.open = true
    }
    void nextTick(() => {
      const f = activeFinding.value
      const targetTab = switcherRef.value?.querySelector<HTMLElement>(
        f ? `[data-finding-tab="${f.indexInFile}"]` : '[data-finding-tab]',
      )
      targetTab?.focus({ preventScroll: true })
      targetTab?.scrollIntoView({ block: 'nearest' })
    })
  }
}

function onFindingTabKeydown(e: KeyboardEvent, currentOrderIdx: number): void {
  const list = primaryPool.value
  if (list.length <= 1) return

  if (e.key === 'Escape') {
    e.preventDefault()
    e.stopPropagation()
    if (switcherRef.value) {
      switcherRef.value.open = false
    }
    chooserSummaryRef.value?.focus({ preventScroll: true })
    return
  }

  let nextOrderIdx = -1
  if (e.key === 'ArrowDown' || e.key === 'ArrowRight') {
    nextOrderIdx = (currentOrderIdx + 1) % list.length
  } else if (e.key === 'ArrowUp' || e.key === 'ArrowLeft') {
    nextOrderIdx = (currentOrderIdx - 1 + list.length) % list.length
  } else if (e.key === 'Home') {
    nextOrderIdx = 0
  } else if (e.key === 'End') {
    nextOrderIdx = list.length - 1
  } else {
    return
  }
  e.preventDefault()
  const target = list[nextOrderIdx]
  if (!target) return
  emit('select-finding', target.indexInFile)
  void nextTick(() => {
    const btn = switcherRef.value?.querySelector<HTMLElement>(
      `[data-finding-tab="${target.indexInFile}"]`,
    )
    btn?.focus({ preventScroll: true })
    btn?.scrollIntoView({ block: 'nearest' })
  })
}

watch(
  () => props.file.uid,
  () => {
    expandedFindingDetails.value = {}
    expandedCollapsedItemDetails.value = {}
    passSectionOpen.value = false
    if (bodyRef.value) bodyRef.value.scrollTop = 0
  },
)

watch(
  () => props.activeFindingIndex,
  (nextIdx) => {
    const requested = props.file.scopedFindings[nextIdx]
    if (
      actionableFindings.value.length > 0 &&
      requested &&
      !requested.isActionable
    ) {
      passSectionOpen.value = true
    }
  },
)

onBeforeUnmount(() => {
  if (copyFeedbackTimer) {
    clearTimeout(copyFeedbackTimer)
    copyFeedbackTimer = null
  }
})
</script>

<template>
  <section class="detail" aria-labelledby="detail-head" data-file-inspector>
    <!-- 1. Header Bar -->
    <div class="panel-head detail-panel-head">
      <div class="detail-head-left">
        <button
          type="button"
          class="detail-close-btn"
          data-close-inspector
          @click="emit('close')"
        >
          ‹ 返回文件清单
        </button>
        <h2 id="detail-head" ref="headRef" tabindex="-1">
          {{ file.bucket === 'contract' ? '合同依据详情' : '文件核查详情' }}
        </h2>
      </div>

      <div v-if="position.index >= 0" class="detail-head-nav">
        <span class="detail-pos-text mono-text tabular-nums">{{ position.index + 1 }} / {{ position.total }}</span>
        <button
          type="button"
          class="detail-step-btn"
          data-prev-file
          :disabled="!position.prevUid"
          @click="emit('step-file', -1)"
        >
          上一份
        </button>
        <button
          type="button"
          class="detail-step-btn"
          data-next-file
          :disabled="!position.nextUid"
          @click="emit('step-file', 1)"
        >
          下一份
        </button>
      </div>
    </div>

    <div ref="bodyRef" class="detail-body">
      <div :key="file.uid" class="detail-inner-wrap">
        <!-- 2. Persistent File Identity + Entrances + Collapsed Full Path -->
        <div class="detail-file">
          <span aria-hidden="true" class="file-icon" :class="'ext-' + file.extKey">
            {{ file.extLabel }}
          </span>
          <div class="detail-file-main">
            <h3>{{ file.name }}</h3>
          </div>
        </div>

        <div v-if="file.bucket === 'contract'" class="file-info">
          <span class="pill is-basis-pill">
            <el-icon aria-hidden="true" class="pill-icon"><Document /></el-icon>
            <span>合同依据</span>
          </span>
          <span class="tabular-nums">{{ file.resolvedReadability.summaryText }}</span>
          <span v-if="canViewContractSnapshot">
            <button
              type="button"
              class="report-link-btn"
              data-open-snapshot
              @click="emit('open-snapshot', file.raw)"
            >
              查看全文快照
            </button>
          </span>
          <span>
            <button
              type="button"
              class="report-link-btn"
              data-download-file
              :disabled="!file.fileId || downloadingId === file.fileId"
              @click="emit('download-file', file.fileId, file.name)"
            >
              下载原件
            </button>
          </span>
        </div>

        <div v-else class="file-info">
          <span v-if="canViewMaterialSnapshot">
            <button
              type="button"
              class="report-link-btn"
              data-open-snapshot
              @click="emit('open-snapshot', file.raw)"
            >
              完整快照
            </button>
          </span>
          <span>
            <button
              type="button"
              class="report-link-btn"
              data-download-file
              :disabled="!file.fileId || downloadingId === file.fileId"
              @click="emit('download-file', file.fileId, file.name)"
            >
              下载原件
            </button>
          </span>
        </div>

        <!-- Full Path Collapsed by Default -->
        <div v-if="report && !['running', 'queued'].includes(report.status)" class="file-info">
          <template v-if="coverage">
            <strong v-if="coverage.total_segments" class="tabular-nums">
              {{ report?.fast_full_text ? '初筛覆盖' : '逐段事实核验' }} {{ coverage.reviewed_segments }} / {{ coverage.total_segments }} 段
            </strong>
            <strong v-else>无可核验正文</strong>
            <span v-if="coverage.status !== 'complete'">{{ fileCoverageNote(coverage) }}</span>
          </template>
          <span v-else>本报告未记录该文件的全文核验范围。</span>
        </div>
        <details :key="file.uid + ':path'" class="detail-path-disclosure" data-path-disclosure>
          <summary class="detail-path-summary">
            <el-icon aria-hidden="true" class="disclosure-chevron"><ArrowRight /></el-icon>
            <span>完整归档路径</span>
          </summary>
          <div class="detail-path-body">
            <code class="detail-path-code mono-text" data-full-path>{{
              file.canonicalFullPath
            }}</code>
            <button
              type="button"
              class="copy-path-btn"
              data-copy-path
              @click="copyFullPath"
            >
              <el-icon aria-hidden="true"><CopyDocument /></el-icon>
              <span>{{ copiedPathUid === file.uid ? '已复制' : '复制路径' }}</span>
            </button>
          </div>
        </details>

        <!-- Abnormal Readability Alerts -->
        <template v-if="file.bucket === 'contract'">
          <div
            v-if="
              file.resolvedReadability.state === 'unreadable' ||
              file.readabilityKey === 'failed'
            "
            class="unreadable restriction-box"
            data-readability-alert
            role="alert"
          >
            <strong>
              {{
                someUnreadableSomeReadable
                  ? '该份合同依据受限 · 未取得可读正文'
                  : '合同依据不足 · 未取得可读正文'
              }}
            </strong>
            <p v-if="someUnreadableSomeReadable">
              本合同{{
                file.resolvedReadability.pages
                  ? `共 ${file.resolvedReadability.pages} 页，`
                  : ''
              }}未取得可读正文，其条款暂无法作为自动核查依据；其余合同的核查进度请查看全文核验范围。
            </p>
            <p v-else>
              {{ formatContractUnreadableWarning(file.resolvedReadability) }}
            </p>
            <p
              v-if="
                file.resolvedReadability.explicitReason || file.resolvedReadability.reason
              "
            >
              识读原因：{{
                file.resolvedReadability.explicitReason || file.resolvedReadability.reason
              }}
            </p>
          </div>

          <div
            v-else-if="file.resolvedReadability.state === 'partial'"
            class="unreadable restriction-box"
            data-readability-alert
            role="alert"
          >
            <strong>{{ file.resolvedReadability.selectionWarning || '部分扫描页未识读' }}</strong>
            <p v-if="file.resolvedReadability.selectionWarning">
              {{ file.resolvedReadability.summaryText }}。请到资料管理核实当前材料，再发起新审核。此报告保留原快照。
            </p>
            <p v-else>{{ formatContractPartialWarning(file.resolvedReadability) }}</p>
            <p v-if="file.resolvedReadability.explicitReason">
              说明：{{ file.resolvedReadability.explicitReason }}
            </p>
          </div>
        </template>

        <template v-else>
          <div
            v-if="file.readabilityKey !== 'parsed' || file.warnings.length > 0"
            class="unreadable restriction-box"
            :class="{ 'is-failed': file.readabilityKey === 'failed' }"
            data-readability-alert
            role="alert"
          >
            <strong>
              {{
                file.readabilityKey === 'failed' ||
                file.resolvedReadability.state === 'unreadable'
                  ? '待人工核对 · 文件未取得可读正文'
                  : file.readabilityKey === 'raw_only'
                    ? '仅原件留存 · 未提取正文'
                    : '待人工核对 · 部分内容读取受限'
              }}
            </strong>
            <p v-if="file.warnings.length">
              {{ file.warnings.join('；') }}
            </p>
            <p
              v-else-if="
                file.readabilityKey === 'failed' ||
                file.resolvedReadability.state === 'unreadable'
              "
            >
              {{
                file.resolvedReadability.explicitReason ||
                file.resolvedReadability.reason ||
                '此处原件损坏或未能提取正文，请下载原件人工核查或补交可读文件。'
              }}
            </p>
            <p v-else>该附件未提取正文文本，仅参与目录留档，请按需下载原件复核。</p>
          </div>
        </template>

        <!-- =================================================================
             3. Contract File Body (Collapsed Clauses by Default)
             ================================================================= -->
        <template v-if="file.bucket === 'contract'">
          <div class="results-caption">
            <h4>作为依据被引用</h4>
            <span class="tabular-nums">{{ file.basisCitations.length }} 处</span>
          </div>

          <PagedRows v-if="file.basisCitations.length" :key="file.uid" :items="file.basisCitations" v-slot="{ rows: pageRows }">
            <div class="contract-clause-list">
              <details
                v-for="bc in pageRows"
                :key="file.uid + ':' + bc.uid"
                class="contract-clause-row"
                data-contract-clause
              >
                <summary class="contract-clause-summary">
                  <el-icon aria-hidden="true" class="disclosure-chevron"><ArrowRight /></el-icon>
                  <span class="clause-locator mono-text tabular-nums">
                    {{ bc.citation.locator_label || '合同条款片段' }}
                  </span>
                  <span v-if="visibleRuleCode(bc.pointCode)" class="clause-point-code mono-text muted">{{
                    visibleRuleCode(bc.pointCode)
                  }}</span>
                  <span class="clause-point-title" :title="contractClauseTitle(bc)">
                    {{ contractClauseTitle(bc) }}
                  </span>
                </summary>
  
                <div class="contract-clause-body">
                  <p v-if="isHeaderOnlyCitation(bc.citation, file.name, file.canonicalFullPath)" class="header-only-note">
                    <el-icon aria-hidden="true"><InfoFilled /></el-icon>
                    <span>
                      该引文仅定位到表格表头。请查阅完整快照或下载原件核对具体数据行，仅凭表头无法判断供应商是否缺少数据行。
                    </span>
                  </p>
                  <blockquote
                    v-if="bc.citation.quote"
                    class="verbatim-quote"
                    data-verbatim-quote
                  >{{ bc.citation.quote }}</blockquote>
                  <div class="clause-actions-row">
                    <button
                      type="button"
                      class="report-link-btn"
                      data-open-citation
                      @click="onOpenContractCitation(bc)"
                    >
                      查看原文上下文 ›
                    </button>
                  </div>
                </div>
              </details>
            </div>
          </PagedRows>

          <p v-else class="empty-check" data-empty-check>
            {{
              file.resolvedReadability.state === 'unreadable' || file.readabilityKey === 'failed'
                ? '未提取到可读正文，可下载原件查阅。'
                : '本轮未引用该合同段落，可查看快照或下载原件。'
            }}
          </p>
        </template>

        <!-- =================================================================
             4. Delivery File Body (Closed Finding Chooser + Streamlined Brief Stack)
             ================================================================= -->
        <template v-else>
          <p v-if="file.scopedFindings.length === 0" class="empty-check" data-empty-check>
            {{ emptyFileCheckMessage(file) }}
          </p>

          <template v-else-if="activeFinding && activeResolvedText">
            <!-- When file has ZERO actionable issues, keep pass / not_applicable collapsed by default -->
            <div
              v-if="actionableFindings.length === 0"
              class="file-clean-summary"
              data-file-clean-summary
            >
              {{ file.scopedFindings.some(sf => sf.hasFileScope && !sf.fileCheck) ? '部分审核点仅有全批结论，未单独判定本文件。' : '引用该文件的审核点均为通过或不适用，默认收起。' }}
            </div>

            <component
              :is="actionableFindings.length === 0 || keptPass ? 'details' : 'div'"
              :class="
                actionableFindings.length === 0
                  ? 'file-collapsed-passed'
                  : 'file-actionable-section'
              "
              :data-file-collapsed-passed="actionableFindings.length === 0 ? '' : undefined"
              :open="keptPass ? true : actionableFindings.length === 0 ? passSectionOpen : undefined"
              @toggle="
                actionableFindings.length === 0
                  ? (passSectionOpen = ($event.target as HTMLDetailsElement).open)
                  : undefined
              "
            >
              <summary
                v-if="actionableFindings.length === 0"
                class="file-collapsed-passed-summary"
                data-file-collapsed-passed-summary
              >
                <el-icon aria-hidden="true" class="disclosure-chevron"><ArrowRight /></el-icon>
                <span class="tabular-nums">{{ collapsedPassNaSummaryLabel }}</span>
                <span class="collapsed-hint muted">默认收起，点击查看核验依据</span>
              </summary>
              <summary v-else-if="keptPass" hidden>当前查看的审核点</summary>

              <!-- Closed-by-Default Finding Chooser -->
              <details
                v-if="primaryPool.length > 1"
                :key="file.uid + ':chooser'"
                ref="switcherRef"
                class="finding-chooser"
                data-finding-switcher
              >
                <summary
                  ref="chooserSummaryRef"
                  class="finding-chooser-summary"
                  data-finding-chooser-trigger
                  @keydown="onChooserSummaryKeydown"
                >
                  <el-icon aria-hidden="true" class="disclosure-chevron"><ArrowRight /></el-icon>
                  <span class="chooser-trigger-label">切换事项（{{ primaryPool.length }}）</span>
                </summary>

                <div class="finding-chooser-list" role="listbox" aria-label="切换核查事项">
                  <button
                    v-for="(sf, orderIdx) in findingPage.rows"
                    :key="sf.uid"
                    type="button"
                    role="option"
                    class="finding-switch-tab"
                    :class="{ 'is-active': activeFinding.indexInFile === sf.indexInFile }"
                    :data-finding-tab="sf.indexInFile"
                    :data-point-code="sf.code"
                    :aria-selected="activeFinding.indexInFile === sf.indexInFile"
                    :title="findingTabTooltip(sf)"
                    @click="onSelectChooserFinding(sf.indexInFile)"
                    @keydown="onFindingTabKeydown($event, (findingPage.page - 1) * findingPage.size + orderIdx)"
                  >
                    <span class="tab-verdict-tag" :class="verdictPill(sf.verdict).cls">{{
                      (sf.hasFileScope ? '全批' : '') + verdictPill(sf.verdict).shortLabel
                    }}</span>
                    <span
                      v-if="sf.fileCheck"
                      class="tab-file-check-chip"
                      :class="verdictPill(sf.fileCheck.verdict).cls"
                      data-file-check-chip
                      :data-file-check-status="sf.fileCheck.verdict"
                    >本文件：{{ verdictPill(sf.fileCheck.verdict).shortLabel }}</span>
                    <span v-if="visibleRuleCode(sf.code)" class="tab-point-code mono-text muted">{{
                      visibleRuleCode(sf.code)
                    }}</span>
                    <span class="tab-finding-title">{{ findingTabTitle(sf) }}</span>
                    <span
                      v-if="sf.reviewGroup?.trim()"
                      class="tab-meta-tag is-review-group"
                      data-finding-review-group
                    >{{ sf.reviewGroup.trim() }}</span>
                    <span
                      v-if="formatCheckMethodLabel(sf.checkMethod)"
                      class="tab-meta-tag is-check-method"
                      data-finding-check-method
                      :data-check-method="normalizeCheckMethod(sf.checkMethod)"
                    >{{ formatCheckMethodLabel(sf.checkMethod) }}</span>
                  </button>
                </div>
                <ListPagination v-if="findingPage.total > DEFAULT_LIST_PAGE_SIZE" v-model:page="findingPage.page" v-model:size="findingPage.size" :total="findingPage.total" />
              </details>

              <!-- Direct Streamlined Finding Stack (Exact Verbatim Text + Explicit Disclosure) -->
              <div
                :key="file.uid + ':' + activeFinding.uid"
                class="finding-brief-stack"
                :class="{ 'no-switcher': primaryPool.length <= 1 }"
                :data-finding-idx="activeFinding.indexInFile"
                :data-point-code="activeFinding.code"
              >
                <!-- Per-File Verdict Card (only rendered when backend file_checks includes this file) -->
                <div
                  v-if="activeFileCheck"
                  class="file-check-verdict-card"
                  :class="'is-' + verdictPill(activeFileCheck.verdict).cls"
                  data-file-check-verdict
                  :data-file-check-status="activeFileCheck.verdict"
                >
                  <div class="file-check-verdict-head">
                    <span class="file-check-verdict-title">本文件核验结论</span>
                    <span
                      class="pill"
                      :class="verdictPill(activeFileCheck.verdict).cls"
                      data-file-check-pill
                    >
                      <el-icon aria-hidden="true" class="pill-icon">
                        <component :is="verdictPill(activeFileCheck.verdict).icon" />
                      </el-icon>
                      <span>{{ verdictPill(activeFileCheck.verdict).label }}</span>
                    </span>
                  </div>
                  <p
                    v-if="activeFileCheck.reason?.trim()"
                    class="file-check-verdict-reason"
                    data-file-check-reason
                  >{{ activeFileCheck.reason.trim() }}</p>
                </div>

                <!-- Compact locator metadata only (rule code + title muted, never competing conclusion) -->
                <div class="finding-head-row">
                  <span
                    v-if="activeFileCheck"
                    class="batch-verdict-label"
                    data-batch-verdict-label
                  >全批综合结论</span>
                  <span v-else-if="activeFinding.hasFileScope" class="batch-verdict-label" data-batch-only>仅全批结论 · 本文件未单独判定</span>
                  <span
                    class="pill"
                    :class="verdictPill(activeFinding.verdict).cls"
                    data-finding-verdict
                  >
                    <el-icon aria-hidden="true" class="pill-icon">
                      <component :is="verdictPill(activeFinding.verdict).icon" />
                    </el-icon>
                    <span>{{ verdictPill(activeFinding.verdict).label }}</span>
                  </span>
                  <span
                    v-for="tag in activeFinding.specialTags"
                    :key="tag"
                    class="secondary-tag"
                    :data-special-tag="tag"
                  >
                    {{ tag === 'cross' ? '跨材料' : '非合同项' }}
                  </span>
                  <span
                    v-if="textSourceTag(activeResolvedText.textSource)"
                    class="secondary-tag"
                    :data-text-source="activeResolvedText.textSource"
                  >
                    {{ textSourceTag(activeResolvedText.textSource) }}
                  </span>
                  <span
                    v-if="activeFinding.reviewGroup?.trim()"
                    class="secondary-tag is-review-group"
                    data-finding-review-group
                  >
                    {{ activeFinding.reviewGroup.trim() }}
                  </span>
                  <span
                    v-if="formatCheckMethodLabel(activeFinding.checkMethod)"
                    class="secondary-tag is-check-method"
                    data-finding-check-method
                    :data-check-method="normalizeCheckMethod(activeFinding.checkMethod)"
                  >
                    {{ formatCheckMethodLabel(activeFinding.checkMethod) }}
                  </span>
                  <span class="finding-locator-meta">
                    <span
                      v-if="visibleRuleCode(activeFinding.code)"
                      class="finding-code-subtle mono-text"
                      data-finding-code
                    >{{ visibleRuleCode(activeFinding.code) }}</span>
                    <span class="finding-locator-title" data-finding-title>{{
                      displayRuleTitle(activeFinding.title, activeFinding.code)
                    }}</span>
                  </span>
                </div>

              <!-- Exact verbatim reason -->
              <p
                v-if="activeResolvedText.reason"
                class="finding-reason"
                :class="{ 'is-clamped': activeResolvedText.reasonNeedsExpand && !isActiveFindingExpanded }"
                data-finding-reason
              >{{ activeResolvedText.reason }}</p>
              <p
                v-else-if="activeFinding.verdict === 'incomplete'"
                class="finding-empty-hint"
              >
                该审核点尚未返回核验说明，请先查看全文核验范围和任务状态。
              </p>

              <!-- Exact verbatim suggestion (suppressed for pass/not_applicable; never fabricated when empty) -->
              <div v-if="activeResolvedText.suggestion" class="finding-suggestion-block">
                <span class="suggestion-label">改法</span>
                <p
                  class="finding-suggestion"
                  :class="{
                    'is-clamped': activeResolvedText.suggestionNeedsExpand && !isActiveFindingExpanded,
                  }"
                  data-finding-suggestion
                >{{ activeResolvedText.suggestion }}</p>
              </div>

              <!-- Expanded supplemental details (never duplicates reason/suggestion) -->
              <div
                v-if="isActiveFindingExpanded && activeHasSupplementalDetail"
                class="detail-body-box"
                data-detail-body
              >
                <div v-if="activeResolvedText.reasonDetail" class="detail-field">
                  <span class="detail-label">补充说明</span>
                  <p class="detail-text" data-reason-detail>{{ activeResolvedText.reasonDetail }}</p>
                </div>
                <div v-if="activeResolvedText.suggestionDetail" class="detail-field">
                  <span class="detail-label">补充改法</span>
                  <p class="detail-text" data-suggestion-detail>{{ activeResolvedText.suggestionDetail }}</p>
                </div>
                <div
                  v-for="(er, ei) in activeFinding.extraReasons"
                  :key="ei"
                  class="detail-field"
                >
                  <span class="detail-label">{{ er.tag }}补充</span>
                  <p class="detail-text" data-extra-reason>{{ er.text }}</p>
                </div>
                <div v-if="activeFinding.contractBasis" class="detail-field">
                  <span class="detail-label">合同依据</span>
                  <p class="detail-text" data-contract-basis>{{ activeFinding.contractBasis }}</p>
                </div>
              </div>

              <!-- Explicit 「展开详情 / 收起」 toggle (shown only when needed) -->
              <div v-if="activeHasDetailDisclosure" class="finding-detail-controls">
                <button
                  type="button"
                  class="detail-toggle-btn"
                  data-toggle-detail
                  :aria-expanded="isActiveFindingExpanded"
                  @click="toggleActiveFindingDetail"
                >
                  {{ isActiveFindingExpanded ? '收起' : '展开详情' }}
                </button>
              </div>

              <!-- Independently Collapsed Evidence Disclosure (Closed by Default) -->
              <details
                v-if="groupedEvidence.totalFiles > 0"
                :key="`${file.uid}:${activeFinding.uid}:evidence`"
                class="evidence-disclosure"
                data-evidence-disclosure
              >
                <summary class="evidence-disclosure-summary" data-toggle-evidence>
                  <el-icon aria-hidden="true" class="disclosure-chevron"><ArrowRight /></el-icon>
                  <span class="tabular-nums">
                    证据文件（{{ groupedEvidence.totalFiles }} 份，{{ activeFinding.citations.length }} 处引文）
                  </span>
                </summary>

                <div class="evidence-groups-section">
                  <template v-if="groupedEvidence.deliveryGroups.length > 0">
                    <div class="ev-group-caption">
                      <span class="ev-group-label" data-evidence-section-label>交付材料</span>
                      <span class="tabular-nums muted">
                        {{ groupedEvidence.deliveryGroups.length }} 份材料
                      </span>
                    </div>
                    <div class="ev-file-list">
                      <details
                        v-for="grp in groupedEvidence.deliveryGroups"
                        :key="`${file.uid}:${activeFinding.uid}:ev:${grp.fileId}`"
                        class="ev-file-row"
                        data-evidence-file
                        :data-evidence-bucket="grp.isContract ? 'contract' : 'delivery'"
                        :data-snapshot-file-id="grp.fileId"
                      >
                        <summary class="ev-file-summary">
                          <el-icon aria-hidden="true" class="disclosure-chevron">
                            <ArrowRight />
                          </el-icon>
                          <span class="ev-file-name" :title="grp.fullPath">{{ grp.fileName }}</span>
                          <span
                            v-if="!grp.isContract && grp.fileId && grp.fileId === file.fileId"
                            class="ev-current-hint"
                          >当前文件</span>
                          <span class="ev-citation-count tabular-nums">{{ grp.citations.length }} 处引文</span>
                        </summary>

                        <div class="ev-file-body">
                          <div v-if="grp.fullPath" class="ev-path-row">
                            <span class="ev-path-label">归档路径</span>
                            <code class="ev-path-code mono-text" data-evidence-full-path>{{ grp.fullPath }}</code>
                          </div>
                          <div
                            v-for="(c, ci) in grp.citations"
                            :key="ci"
                            class="ev-citation-card"
                          >
                            <div class="ev-citation-head">
                              <span class="ev-locator mono-text tabular-nums">
                                {{ c.locator_label || '原文片段' }}
                              </span>
                              <button
                                type="button"
                                class="report-link-btn"
                                data-open-citation
                                @click="onOpenFindingCitation(c, false)"
                              >
                                原文定位 ›
                              </button>
                            </div>
                            <p v-if="isHeaderOnlyCitation(c, grp.fileName, grp.fullPath)" class="header-only-note">
                              <el-icon aria-hidden="true"><InfoFilled /></el-icon>
                              <span>
                                该引文仅定位到表格表头。请查阅完整快照或下载原件核对具体数据行，仅凭表头无法判断供应商是否缺少数据行。
                              </span>
                            </p>
                            <blockquote
                              v-if="c.quote"
                              class="verbatim-quote"
                              data-verbatim-quote
                            >{{ c.quote }}</blockquote>
                          </div>
                        </div>
                      </details>
                    </div>
                  </template>

                  <template v-if="groupedEvidence.contractGroups.length > 0">
                    <div class="ev-group-caption is-contract" data-contract-evidence-head>
                      <span class="ev-group-label">合同依据</span>
                      <span class="tabular-nums muted">
                        {{ groupedEvidence.contractGroups.length }} 份合同
                      </span>
                    </div>
                    <div class="ev-file-list">
                      <details
                        v-for="grp in groupedEvidence.contractGroups"
                        :key="`${file.uid}:${activeFinding.uid}:ev:${grp.fileId}`"
                        class="ev-file-row is-contract-row"
                        data-evidence-file
                        :data-evidence-bucket="grp.isContract ? 'contract' : 'delivery'"
                        :data-snapshot-file-id="grp.fileId"
                      >
                        <summary class="ev-file-summary">
                          <el-icon aria-hidden="true" class="disclosure-chevron">
                            <ArrowRight />
                          </el-icon>
                          <span class="ev-file-name" :title="grp.fullPath || grp.fileName">{{ grp.fileName }}</span>
                          <span class="ev-citation-count tabular-nums">{{ grp.citations.length }} 处引文</span>
                        </summary>

                        <div class="ev-file-body">
                          <div v-if="grp.fullPath" class="ev-path-row">
                            <span class="ev-path-label">归档路径</span>
                            <code class="ev-path-code mono-text" data-evidence-full-path>{{ grp.fullPath }}</code>
                          </div>
                          <div
                            v-for="(c, ci) in grp.citations"
                            :key="ci"
                            class="ev-citation-card"
                          >
                            <div class="ev-citation-head">
                              <span class="ev-locator mono-text tabular-nums">
                                {{ c.locator_label || '合同条款片段' }}
                              </span>
                              <button
                                type="button"
                                class="report-link-btn"
                                data-open-citation
                                @click="onOpenFindingCitation(c, true)"
                              >
                                原文定位 ›
                              </button>
                            </div>
                            <p v-if="isHeaderOnlyCitation(c, grp.fileName, grp.fullPath)" class="header-only-note">
                              <el-icon aria-hidden="true"><InfoFilled /></el-icon>
                              <span>
                                该引文仅定位到表格表头。请查阅完整快照或下载原件核对具体数据行，仅凭表头无法判断供应商是否缺少数据行。
                              </span>
                            </p>
                            <blockquote
                              v-if="c.quote"
                              class="verbatim-quote"
                              data-verbatim-quote
                            >{{ c.quote }}</blockquote>
                          </div>
                        </div>
                      </details>
                    </div>
                  </template>
                </div>
              </details>
            </div>
            </component>

            <!-- Secondary Collapsed Pass / Not-Applicable Section when File Also Has Actionable Findings -->
            <details
              v-if="actionableFindings.length > 0 && collapsedPassNaFindings.length > 0"
              class="file-collapsed-passed"
              data-file-collapsed-passed
              :open="passSectionOpen"
              @toggle="passSectionOpen = ($event.target as HTMLDetailsElement).open"
            >
              <summary
                class="file-collapsed-passed-summary"
                data-file-collapsed-passed-summary
              >
                <el-icon aria-hidden="true" class="disclosure-chevron"><ArrowRight /></el-icon>
                <span class="tabular-nums">{{ collapsedPassNaSummaryLabel }}</span>
                <span class="collapsed-hint muted">默认收起</span>
              </summary>

              <div class="file-collapsed-passed-list">
                <div
                  v-for="pf in collapsedPassPage.rows"
                  :key="pf.uid"
                  class="file-collapsed-passed-item"
                  data-collapsed-item
                  :data-collapsed-verdict="pf.verdict"
                  :data-point-code="pf.code"
                >
                  <div
                    v-if="pf.fileCheck"
                    class="file-check-verdict-card is-compact"
                    :class="'is-' + verdictPill(pf.fileCheck.verdict).cls"
                    data-collapsed-file-check-verdict
                    :data-file-check-status="pf.fileCheck.verdict"
                  >
                    <div class="file-check-verdict-head">
                      <span class="file-check-verdict-title">本文件核验结论</span>
                      <span
                        class="pill"
                        :class="verdictPill(pf.fileCheck.verdict).cls"
                      >
                        <el-icon aria-hidden="true" class="pill-icon">
                          <component :is="verdictPill(pf.fileCheck.verdict).icon" />
                        </el-icon>
                        <span>{{ verdictPill(pf.fileCheck.verdict).label }}</span>
                      </span>
                    </div>
                    <p
                      v-if="pf.fileCheck.reason?.trim()"
                      class="file-check-verdict-reason"
                    >{{ pf.fileCheck.reason.trim() }}</p>
                  </div>

                  <div class="finding-head-row">
                    <span
                      v-if="pf.fileCheck"
                      class="batch-verdict-label"
                    >全批综合结论</span>
                    <span v-else-if="pf.hasFileScope" class="batch-verdict-label">仅全批结论 · 本文件未单独判定</span>
                    <span class="pill" :class="verdictPill(pf.verdict).cls">
                      <el-icon aria-hidden="true" class="pill-icon">
                        <component :is="verdictPill(pf.verdict).icon" />
                      </el-icon>
                      <span>{{ verdictPill(pf.verdict).label }}</span>
                    </span>
                    <span
                      v-if="pf.reviewGroup?.trim()"
                      class="secondary-tag is-review-group"
                    >
                      {{ pf.reviewGroup.trim() }}
                    </span>
                    <span
                      v-if="formatCheckMethodLabel(pf.checkMethod)"
                      class="secondary-tag is-check-method"
                      :data-check-method="normalizeCheckMethod(pf.checkMethod)"
                    >
                      {{ formatCheckMethodLabel(pf.checkMethod) }}
                    </span>
                    <span class="finding-locator-meta">
                      <span
                        v-if="visibleRuleCode(pf.code)"
                        class="finding-code-subtle mono-text"
                      >{{ visibleRuleCode(pf.code) }}</span>
                      <span class="finding-locator-title">{{
                        displayRuleTitle(pf.title, pf.code)
                      }}</span>
                    </span>
                  </div>

                  <p
                    v-if="resolveCollapsedFindingText(pf).reason"
                    class="finding-reason is-compact-reason"
                    :class="{
                      'is-clamped':
                        resolveCollapsedFindingText(pf).reasonNeedsExpand &&
                        !isCollapsedFindingDetailOpen(pf.uid),
                    }"
                  >{{ resolveCollapsedFindingText(pf).reason }}</p>

                  <div
                    v-if="
                      isCollapsedFindingDetailOpen(pf.uid) &&
                      (resolveCollapsedFindingText(pf).reasonDetail || pf.contractBasis)
                    "
                    class="detail-body-box"
                  >
                    <div v-if="resolveCollapsedFindingText(pf).reasonDetail" class="detail-field">
                      <span class="detail-label">补充说明</span>
                      <p class="detail-text">{{ resolveCollapsedFindingText(pf).reasonDetail }}</p>
                    </div>
                    <div v-if="pf.contractBasis" class="detail-field">
                      <span class="detail-label">合同依据</span>
                      <p class="detail-text">{{ pf.contractBasis }}</p>
                    </div>
                  </div>

                  <div
                    v-if="collapsedFindingHasDisclosure(pf) || pf.inFileCitations.length > 0"
                    class="collapsed-sub-actions"
                  >
                    <button
                      v-if="collapsedFindingHasDisclosure(pf)"
                      type="button"
                      class="detail-toggle-btn"
                      @click="toggleCollapsedFindingDetail(pf.uid)"
                    >
                      {{ isCollapsedFindingDetailOpen(pf.uid) ? '收起' : '展开详情' }}
                    </button>
                    <button
                      v-for="(c, ci) in pf.inFileCitations"
                      :key="ci"
                      type="button"
                      class="report-link-btn"
                      data-open-citation
                      @click="onOpenCollapsedSubCitation(pf, c)"
                    >
                      {{ c.locator_label || `原文定位 #${ci + 1}` }} ›
                    </button>
                  </div>
                </div>
                <ListPagination
                  v-if="collapsedPassPage.total > DEFAULT_LIST_PAGE_SIZE"
                  v-model:page="collapsedPassPage.page"
                  v-model:size="collapsedPassPage.size"
                  :total="collapsedPassPage.total"
                />
              </div>
            </details>
          </template>
        </template>
      </div>
    </div>
  </section>
</template>

<style scoped>
.detail {
  --c-line: #dce2e7;
  --c-soft: #eef2f5;
  --c-ink: #233245;
  --c-muted: #586878;
  --c-blue: var(--brand-primary, #284b9a);

  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
  background: #ffffff;
  color: var(--c-ink);
}

/* Header Bar */
.panel-head {
  height: 51px;
  flex: none;
  border-bottom: 1px solid var(--c-line);
  padding: 0 14px;
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 8px;
}
.detail-head-left {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}
.detail-head-left h2 {
  margin: 0;
  font-size: 14px;
  font-weight: 650;
  color: var(--c-ink);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.detail-head-left h2:focus {
  outline: none;
}
.detail-close-btn {
  appearance: none;
  border: 1px solid var(--c-line);
  background: #f6f9fb;
  border-radius: 4px;
  padding: 3px 8px;
  font: inherit;
  font-size: 12px;
  color: var(--c-blue);
  font-weight: 560;
  cursor: pointer;
  white-space: nowrap;
  -webkit-tap-highlight-color: transparent;
}
.detail-close-btn:hover {
  border-color: var(--c-blue);
  background: #edf5fc;
}
.detail-head-nav {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  flex: none;
}
.detail-pos-text {
  font-size: 11.5px;
  color: var(--c-muted);
  margin-right: 2px;
}
.detail-step-btn {
  appearance: none;
  border: 1px solid var(--c-line);
  background: #ffffff;
  border-radius: 3px;
  padding: 2px 7px;
  font: inherit;
  font-size: 11.5px;
  color: var(--c-ink);
  cursor: pointer;
  white-space: nowrap;
  -webkit-tap-highlight-color: transparent;
}
.detail-step-btn:hover:not(:disabled) {
  border-color: var(--c-blue);
  color: var(--c-blue);
}
.detail-step-btn:disabled {
  opacity: 0.42;
  cursor: not-allowed;
}

/* Scroll Body */
.detail-body {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  overflow-x: hidden;
  padding: 15px 16px 22px;
}
.detail-inner-wrap {
  display: flex;
  flex-direction: column;
}

/* Persistent File Identity */
.detail-file {
  display: flex;
  align-items: flex-start;
  gap: 10px;
}
.detail-file-main {
  flex: 1;
  min-width: 0;
}
.detail-file h3 {
  margin: 0;
  font-size: 15px;
  line-height: 1.42;
  font-weight: 650;
  color: var(--c-ink);
  overflow-wrap: anywhere;
  word-break: break-word;
}

/* Larger Folded-Corner File Icon inside Inspector Header (extends report-primitives.css) */
.file-icon {
  width: 30px;
  height: 36px;
  font-size: 10px;
}
.file-icon.ext-XLSX,
.file-icon.ext-DOCX {
  font-size: 13px;
}

/* Compact File Info Strip */
.file-info {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  font-size: 12px;
  color: var(--c-muted);
  margin-top: 10px;
}
.file-info > span + span {
  padding-left: 8px;
  border-left: 1px solid var(--c-line);
}

/* Collapsed Full Path Disclosure */
.detail-path-disclosure {
  margin-top: 8px;
}
.detail-path-summary {
  list-style: none;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 0;
  font-size: 12px;
  color: var(--c-muted);
  cursor: pointer;
  user-select: none;
}
.detail-path-summary::-webkit-details-marker {
  display: none;
}
.detail-path-summary:hover {
  color: var(--c-blue);
}
.detail-path-disclosure[open] > .detail-path-summary .disclosure-chevron {
  transform: rotate(90deg);
}
.detail-path-body {
  margin-top: 5px;
  padding: 7px 10px;
  border: 1px solid var(--c-line);
  border-radius: 4px;
  background: #f8fafc;
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 8px;
}
.detail-path-code {
  flex: 1;
  min-width: 0;
  font-size: 11.5px;
  line-height: 1.48;
  color: var(--c-ink);
  overflow-wrap: anywhere;
  word-break: break-all;
  user-select: all;
}
.copy-path-btn {
  appearance: none;
  flex: none;
  border: 1px solid #cbd6e0;
  background: #ffffff;
  border-radius: 3px;
  padding: 2px 7px;
  font: inherit;
  font-size: 11.5px;
  color: var(--c-blue);
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  white-space: nowrap;
  -webkit-tap-highlight-color: transparent;
}
.copy-path-btn:hover {
  border-color: var(--c-blue);
  background: #edf5fc;
}

/* Abnormal Readability Alerts */
.unreadable {
  margin: 0;
  padding: 9px 11px;
  border-radius: 3px;
  font-size: 12.5px;
  line-height: 1.6;
}
.unreadable p {
  margin: 0;
}
.restriction-box {
  margin-top: 12px;
  background: #fdf4e6;
  border-left: 2px solid #b08432;
  color: #5c430d;
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.restriction-box.is-failed {
  background: #fceceb;
  border-left-color: #bd6755;
  color: #7d2818;
}
.restriction-box strong {
  font-size: 12.5px;
}

/* Contract Basis Section */
.results-caption {
  margin: 14px 0 8px;
  border-top: 1px solid var(--c-line);
  padding-top: 12px;
  display: flex;
  align-items: center;
  justify-content: space-between;
}
.results-caption h4 {
  margin: 0;
  font-size: 13px;
  font-weight: 650;
  color: var(--c-ink);
}
.results-caption > span {
  font-size: 12px;
  color: var(--c-muted);
}

.contract-clause-list {
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.contract-clause-row {
  border: 1px solid var(--c-line);
  border-radius: 4px;
  background: #fbfcfd;
  overflow: hidden;
}
.contract-clause-row[open] {
  background: #ffffff;
  border-color: #c5d3e0;
}
.contract-clause-summary {
  list-style: none;
  display: flex;
  align-items: center;
  flex-wrap: nowrap;
  gap: 6px;
  min-width: 0;
  padding: 8px 10px;
  font-size: 12.5px;
  cursor: pointer;
  user-select: none;
}
.contract-clause-summary::-webkit-details-marker {
  display: none;
}
.contract-clause-summary:hover {
  background: #f3f7fb;
}
.contract-clause-row[open] > .contract-clause-summary {
  border-bottom: 1px solid var(--c-soft);
  background: #f6f9fc;
}
.contract-clause-row[open] > .contract-clause-summary .disclosure-chevron {
  transform: rotate(90deg);
}
.clause-locator {
  flex: none;
  max-width: 150px;
  padding: 0 5px;
  border-radius: 3px;
  font-size: 11px;
  line-height: 18px;
  color: #304457;
  background: #ffffff;
  border: 1px solid #ced8e2;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.clause-point-code {
  flex: none;
  font-size: 11.5px;
}
.clause-point-title {
  flex: 1 1 auto;
  min-width: 0;
  font-weight: 560;
  color: var(--c-ink);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.contract-clause-body {
  padding: 9px 10px 10px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.clause-actions-row {
  display: flex;
  align-items: center;
  justify-content: flex-end;
}

/* Delivery Empty State & Collapsed Passed Findings */
.file-clean-summary {
  margin-top: 12px;
  padding: 9px 11px;
  border-radius: 4px;
  border: 1px solid #cde2d5;
  background: #f5fbf7;
  font-size: 12.5px;
  line-height: 1.55;
  color: #1e5638;
}
.file-collapsed-passed {
  margin-top: 12px;
  border: 1px solid var(--c-line);
  border-radius: 4px;
  background: #fbfcfd;
  overflow: hidden;
}
.file-collapsed-passed[open] {
  background: #ffffff;
}
.file-collapsed-passed-summary {
  list-style: none;
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 9px 11px;
  font-size: 12.5px;
  font-weight: 600;
  color: var(--c-ink);
  cursor: pointer;
  user-select: none;
}
.file-collapsed-passed-summary::-webkit-details-marker {
  display: none;
}
.file-collapsed-passed-summary:hover {
  background: #f3f7fb;
}
.file-collapsed-passed[open] > .file-collapsed-passed-summary {
  border-bottom: 1px solid var(--c-soft);
  background: #f8fafc;
}
.file-collapsed-passed[open] > .file-collapsed-passed-summary .disclosure-chevron {
  transform: rotate(90deg);
}
.file-collapsed-passed .collapsed-hint {
  margin-left: auto;
  font-size: 11.5px;
  font-weight: 400;
}
.file-collapsed-passed > .finding-chooser,
.file-collapsed-passed > .finding-brief-stack {
  padding-left: 11px;
  padding-right: 11px;
}
.file-collapsed-passed > .finding-brief-stack {
  padding-bottom: 11px;
}
.file-collapsed-passed-list {
  display: flex;
  flex-direction: column;
}
.file-collapsed-passed-item {
  padding: 10px 11px;
  border-bottom: 1px solid var(--c-soft);
  display: flex;
  flex-direction: column;
  gap: 5px;
}
.file-collapsed-passed-item:last-child {
  border-bottom: 0;
}
.finding-reason.is-compact-reason {
  margin-top: 2px;
  font-size: 13px;
}
.collapsed-sub-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 2px;
}

.empty-check {
  margin: 14px 0 0;
  padding-top: 12px;
  border-top: 1px solid var(--c-line);
  font-size: 13px;
  line-height: 1.65;
  color: var(--c-muted);
}

/* Closed-by-Default Finding Chooser */
.finding-chooser {
  margin-top: 12px;
  padding-top: 10px;
  border-top: 1px solid var(--c-line);
}
.finding-chooser-summary {
  list-style: none;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 4px 9px;
  border: 1px solid var(--c-line);
  border-radius: 4px;
  background: #f8fafc;
  font-size: 12px;
  color: var(--c-ink);
  cursor: pointer;
  user-select: none;
}
.finding-chooser-summary::-webkit-details-marker {
  display: none;
}
.finding-chooser-summary:hover {
  border-color: var(--c-blue);
  color: var(--c-blue);
  background: #f1f6fb;
}
.finding-chooser[open] > .finding-chooser-summary {
  border-color: var(--c-blue);
  background: #edf4fc;
  color: var(--c-blue);
}
.finding-chooser[open] > .finding-chooser-summary .disclosure-chevron {
  transform: rotate(90deg);
}
.chooser-trigger-label {
  font-weight: 580;
}
.finding-chooser-list {
  margin-top: 6px;
  padding: 5px;
  border: 1px solid var(--c-line);
  border-radius: 4px;
  background: #ffffff;
  display: flex;
  flex-direction: column;
  gap: 3px;
  max-height: 210px;
  overflow-y: auto;
}
.finding-switch-tab {
  appearance: none;
  width: 100%;
  min-width: 0;
  border: 1px solid transparent;
  background: transparent;
  border-radius: 3px;
  padding: 5px 8px;
  font: inherit;
  font-size: 12px;
  color: var(--c-ink);
  cursor: pointer;
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  row-gap: 3px;
  column-gap: 6px;
  text-align: left;
  -webkit-tap-highlight-color: transparent;
}
.finding-switch-tab:hover {
  background: #f2f6fb;
}
.finding-switch-tab[aria-selected="true"] {
  border-color: #c5d8ee;
  background: #edf4fc;
  color: var(--c-blue);
  font-weight: 620;
}
.tab-point-code {
  flex: none;
  font-size: 11px;
}
.tab-verdict-tag {
  flex: none;
  font-size: 10.5px;
  font-weight: 600;
  line-height: 16px;
  padding: 0 4px;
  border-radius: 2px;
}
.tab-verdict-tag.fail {
  color: #8b371b;
  background: #f8e7dd;
}
.tab-verdict-tag.pass {
  color: #2f5b49;
  background: #eaf2ed;
}
.tab-verdict-tag.review {
  color: #725410;
  background: #f6efd9;
}
.tab-verdict-tag.neutral {
  color: #4b5b6b;
  background: #e9eef2;
}
.tab-finding-title {
  flex: 1 1 120px;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.tab-file-check-chip {
  flex: none;
  font-size: 10.5px;
  font-weight: 600;
  line-height: 16px;
  padding: 0 5px;
  border-radius: 2px;
  white-space: nowrap;
  border: 1px solid transparent;
}
.tab-file-check-chip.pass {
  color: #2f5b49;
  background: #eaf2ed;
  border-color: #c8dfd1;
}
.tab-file-check-chip.fail {
  color: #8b371b;
  background: #f8e7dd;
  border-color: #ebc9b7;
}
.tab-file-check-chip.review {
  color: #725410;
  background: #f6efd9;
  border-color: #e6d6a3;
}
.tab-file-check-chip.neutral {
  color: #4b5b6b;
  background: #e9eef2;
  border-color: #d3dce3;
}
.tab-meta-tag {
  flex: none;
  max-width: 140px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  padding: 0 5px;
  border-radius: 2px;
  font-size: 10.5px;
  font-weight: 550;
  line-height: 16px;
  color: #475569;
  background: #f1f5f9;
  border: 1px solid #d6dde6;
}
.tab-meta-tag.is-review-group {
  color: var(--c-blue);
  background: var(--brand-primary-soft, #ebf0fa);
  border-color: var(--brand-primary-border, #bac8e8);
}
.tab-meta-tag.is-check-method[data-check-method='local'] {
  color: #2f5b49;
  background: #eaf2ed;
  border-color: #c8dfd1;
}
.tab-meta-tag.is-check-method[data-check-method='hybrid'] {
  color: var(--c-blue);
  background: var(--brand-primary-soft, #ebf0fa);
  border-color: var(--brand-primary-border, #bac8e8);
}
.tab-meta-tag.is-check-method[data-check-method='ai'] {
  color: #725410;
  background: #f6efd9;
  border-color: #e6d6a3;
}

/* Direct Streamlined Finding Stack */
.finding-brief-stack {
  margin-top: 10px;
  display: flex;
  flex-direction: column;
}
.finding-brief-stack.no-switcher {
  margin-top: 12px;
  padding-top: 12px;
  border-top: 1px solid var(--c-line);
}
/* Per-File Verdict Card vs Batch Verdict Label */
.file-check-verdict-card {
  margin-bottom: 10px;
  padding: 8px 10px;
  border-radius: 4px;
  border: 1px solid var(--c-line);
  border-left: 3px solid var(--c-blue);
  background: #f7fafd;
  display: flex;
  flex-direction: column;
  gap: 5px;
  min-width: 0;
}
.file-check-verdict-card.is-compact {
  margin-bottom: 4px;
  padding: 6px 9px;
}
.file-check-verdict-card.is-pass {
  background: #f4faf6;
  border-color: #cde2d5;
  border-left-color: #2f5b49;
}
.file-check-verdict-card.is-fail {
  background: #fdf6f3;
  border-color: #ecd0c2;
  border-left-color: #8b371b;
}
.file-check-verdict-card.is-review {
  background: #fcfaf1;
  border-color: #eadcb0;
  border-left-color: #725410;
}
.file-check-verdict-card.is-neutral {
  background: #f6f8fa;
  border-color: var(--c-line);
  border-left-color: #586878;
}
.file-check-verdict-head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}
.file-check-verdict-title {
  font-size: 11.5px;
  font-weight: 650;
  color: var(--c-ink);
  white-space: nowrap;
}
.file-check-verdict-reason {
  margin: 0;
  font-size: 13px;
  line-height: 1.56;
  color: var(--c-ink);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  word-break: break-word;
}
.batch-verdict-label {
  display: inline-flex;
  align-items: center;
  padding: 0 6px;
  border-radius: 3px;
  font-size: 11px;
  font-weight: 620;
  line-height: 19px;
  color: #334155;
  background: #eef2f6;
  border: 1px solid #cbd5e1;
  white-space: nowrap;
  flex: none;
}

.finding-head-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}
.secondary-tag {
  display: inline-flex;
  align-items: center;
  padding: 0 6px;
  border-radius: 3px;
  font-size: 11px;
  font-weight: 550;
  line-height: 18px;
  color: #475569;
  background: #f1f5f9;
  border: 1px solid #d6dde6;
  white-space: nowrap;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
}
.secondary-tag.is-review-group {
  color: var(--c-blue);
  background: var(--brand-primary-soft, #ebf0fa);
  border-color: var(--brand-primary-border, #bac8e8);
}
.secondary-tag.is-check-method[data-check-method='local'] {
  color: #2f5b49;
  background: #eaf2ed;
  border-color: #c8dfd1;
}
.secondary-tag.is-check-method[data-check-method='hybrid'] {
  color: var(--c-blue);
  background: var(--brand-primary-soft, #ebf0fa);
  border-color: var(--brand-primary-border, #bac8e8);
}
.secondary-tag.is-check-method[data-check-method='ai'] {
  color: #725410;
  background: #f6efd9;
  border-color: #e6d6a3;
}
.finding-locator-meta {
  display: inline-flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 5px;
  min-width: 0;
  color: var(--c-muted);
}
.finding-code-subtle {
  font-size: 11.5px;
  color: var(--c-muted);
  flex: none;
}
.finding-locator-title {
  font-size: 12.5px;
  line-height: 1.45;
  font-weight: 500;
  color: var(--c-muted);
  min-width: 0;
  overflow-wrap: anywhere;
  word-break: break-word;
}

.finding-reason {
  margin: 9px 0 0;
  font-size: 14px;
  font-weight: 500;
  line-height: 1.62;
  color: var(--c-ink);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  word-break: break-word;
}

.finding-empty-hint {
  margin: 9px 0 0;
  font-size: 12.5px;
  line-height: 1.55;
  color: var(--c-muted);
}

.finding-suggestion-block {
  margin-top: 9px;
  padding: 8px 10px;
  border-radius: 0 4px 4px 0;
  border-left: 3px solid var(--c-blue);
  background: #f8fafc;
  display: flex;
  flex-direction: column;
  gap: 3px;
}
.suggestion-label {
  font-size: 11.5px;
  font-weight: 600;
  color: var(--c-blue);
  line-height: 1.3;
}
.finding-suggestion {
  margin: 0;
  font-size: 13px;
  line-height: 1.58;
  color: var(--c-ink);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  word-break: break-word;
}

.finding-detail-controls {
  margin-top: 9px;
  display: flex;
  align-items: center;
  gap: 8px;
}
.detail-body-box {
  margin-top: 9px;
  padding: 9px 11px;
  border-color: #dfe6ee;
}
.detail-label {
  font-size: 11px;
}

/* Independently Collapsed Evidence Disclosure */
.evidence-disclosure {
  margin-top: 12px;
  padding-top: 10px;
  border-top: 1px solid var(--c-line);
}
.evidence-disclosure-summary {
  list-style: none;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 3px 0;
  font-size: 12.5px;
  font-weight: 560;
  color: var(--c-muted);
  cursor: pointer;
  user-select: none;
}
.evidence-disclosure-summary::-webkit-details-marker {
  display: none;
}
.evidence-disclosure-summary:hover {
  color: var(--c-blue);
}
.evidence-disclosure[open] > .evidence-disclosure-summary .disclosure-chevron {
  transform: rotate(90deg);
}

/* Grouped Collapsible Evidence Files */
.evidence-groups-section {
  margin-top: 8px;
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.ev-group-caption {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: 12px;
}
.ev-group-caption.is-contract {
  margin-top: 6px;
}
.ev-group-label {
  font-weight: 620;
  color: var(--c-muted);
}
.ev-file-list {
  gap: 5px;
}
.ev-file-row {
  border: 1px solid var(--c-line);
  border-radius: 4px;
  background: #fbfcfd;
  overflow: hidden;
}
.ev-file-row.is-contract-row {
  background: #f9fbfe;
  border-color: #d3dfec;
}
.ev-file-row[open] {
  background: #ffffff;
  border-color: #c3d2e0;
}
.ev-file-summary {
  list-style: none;
  display: flex;
  align-items: center;
  flex-wrap: nowrap;
  gap: 6px;
  min-width: 0;
  padding: 7px 10px;
  font-size: 12.5px;
  cursor: pointer;
  user-select: none;
}
.ev-file-summary::-webkit-details-marker {
  display: none;
}
.ev-file-summary:hover {
  background: #f2f6fa;
}
.ev-file-row[open] > .ev-file-summary {
  border-bottom: 1px solid var(--c-soft);
  background: #f6f9fc;
}
.ev-file-row[open] > .ev-file-summary .disclosure-chevron {
  transform: rotate(90deg);
}
.ev-file-name {
  flex: 1 1 auto;
  min-width: 0;
  font-weight: 560;
  color: var(--c-ink);
  line-height: 1.45;
  overflow-wrap: anywhere;
  white-space: normal;
}
.ev-current-hint {
  flex: none;
  padding: 0 5px;
  border-radius: 3px;
  font-size: 10.5px;
  font-weight: 580;
  line-height: 17px;
  color: var(--c-blue);
  background: var(--brand-primary-soft, #ebf0fa);
  border: 1px solid var(--brand-primary-border, #bac8e8);
}
.ev-file-body {
  padding: 8px 10px 10px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.ev-citation-card {
  display: flex;
  flex-direction: column;
  gap: 5px;
}
.ev-citation-card + .ev-citation-card {
  padding-top: 8px;
  border-top: 1px dashed var(--c-line);
}
.ev-citation-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  flex-wrap: wrap;
}
.ev-locator {
  font-size: 11.5px;
  font-weight: 600;
  color: var(--c-ink);
}

/* Verbatim Quote (header-only-note shared via report-primitives.css) */
.verbatim-quote {
  margin: 0;
  padding: 8px 10px;
  background: #f4f7fa;
  border-left: 2px solid #aabfd0;
  color: var(--c-ink);
  font-size: 12.5px;
  line-height: 1.62;
  white-space: pre-wrap;
  word-break: break-word;
}

/* Focus & Reduced Motion */
.detail-close-btn:focus:not(:focus-visible),
.detail-step-btn:focus:not(:focus-visible),
.copy-path-btn:focus:not(:focus-visible),
.report-link-btn:focus:not(:focus-visible),
.detail-toggle-btn:focus:not(:focus-visible),
.finding-switch-tab:focus:not(:focus-visible),
.finding-chooser-summary:focus:not(:focus-visible),
.detail-path-summary:focus:not(:focus-visible),
.contract-clause-summary:focus:not(:focus-visible),
.evidence-disclosure-summary:focus:not(:focus-visible),
.ev-file-summary:focus:not(:focus-visible) {
  outline: none;
}

@media (max-width: 1180px) {
  .detail-body {
    padding: 14px 12px 18px;
  }
  .panel-head {
    padding: 0 12px;
  }
}

@media (prefers-reduced-motion: reduce) {
  .disclosure-chevron {
    transition: none;
  }
}

@media (forced-colors: active) {
  .pill,
  .disp-badge,
  .finding-switch-tab[aria-selected="true"],
  .ev-current-hint,
  .detail-toggle-btn {
    forced-color-adjust: none;
    border: 1px solid ButtonText;
  }
}
</style>
