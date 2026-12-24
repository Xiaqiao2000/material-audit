<script setup lang="ts">
import { GROUP_VALIDATION_LABELS } from '@/utils/modelDiagnostics'
import {
  SYNTHESIS_FAILURE_CATEGORY_LIST,
  SYSTEM_VERIFICATION_FAILURE_NOTICE,
  resolveSynthesisFailureDiagnostic,
  type ResolvedSynthesisDiagnostic,
} from '@/utils/synthesisDiagnostics'
import {
  hasPointReview,
  isCrossMaterialBlocking,
  pointReviewComplete,
  reviewUnitKind,
  tableReviewIssues,
} from '@/utils/auditCoverage'
import { auditTableState, hasPendingTables, isArithmeticScoreMode } from '@/utils/tableReview'
import { hasFileConflict } from '@/utils/auditRules'
import PagedRows from '@/components/PagedRows.vue'
import { computed, ref, watch, type Component } from 'vue'
import {
  ArrowRight,
  CircleCheckFilled,
  CircleCloseFilled,
  Clock,
  InfoFilled,
  QuestionFilled,
  RefreshRight,
  RemoveFilled,
  WarningFilled,
} from '@element-plus/icons-vue'
import type {
  AuditDetailResponse,
  AuditSnapshotFileRef,
  CitationItem,
} from '@/api/types'
import { VERDICT_META } from '@/utils/format'
import {
  displayEvidenceFileName,
  displayEvidencePath,
  displayRuleTitle,
  formatCitationContextTitle,
  isHeaderOnlyCitation,
  textSourceTag,
  visibleRuleCode,
} from '@/utils/ruleDisplay'
import type { ContractReadabilitySummary } from '@/utils/readability'
import { formatManualReviewLocations, selectionIssue } from '@/utils/readability'
import type { ReviewStage } from '@/utils/reviewStage'
import {
  buildReportOverview,
  type OverviewCollapsedItem,
  type OverviewEvidenceFileGroup,
  type OverviewFileMeta,
  type OverviewIncompleteItem,
  type OverviewIssueItem,
} from '@/utils/reportOverview'
import type { OpenCitationContext } from '@/components/fileReviewTypes'
import type { LiveStageSummary } from '@/utils/liveAuditStream'

const props = defineProps<{
  report: AuditDetailResponse
  readOnly?: boolean
  isLive: boolean
  needsRetry: boolean
  allowPointRetry: boolean
  retrying: boolean
  taskRunLabel: string
  contractCount: number
  deliveryCount: number
  contractSummary: ContractReadabilitySummary<AuditSnapshotFileRef>
  hasUnreadableContractDiagnostic: boolean
  effectiveUnreadableContractCount: number
  fileMetaById: Map<string, OverviewFileMeta>
  contractFileIds: Set<string>
  reviewStage: ReviewStage
  reviewStageGuidance: string
  liveProgress?: LiveStageSummary | null
}>()

const emit = defineEmits<{
  (e: 'open-citation', citation: CitationItem, context: OpenCitationContext): void
  (
    e: 'open-in-directory',
    payload: { fileId: string; uid: string; pointCode?: string; isContract?: boolean },
  ): void
  (e: 'open-directory-root', partition: 'delivery' | 'contract'): void
  (e: 'open-results', verdict: string): void
  (e: 'open-cross'): void
  (e: 'open-rule', payload: { pointId: string; code: string; title: string }): void
  (e: 'retry-incomplete'): void
  (e: 'new-audit-current-materials'): void
  (e: 'review-current-materials'): void
}>()

const overview = computed(() =>
  buildReportOverview(props.report, props.fileMetaById, props.contractFileIds),
)
const incompleteSummary = computed(() => overview.value.incompleteSummary)
const pendingSynthesisCount = computed(() =>
  overview.value.pendingIssues.filter(item => item.synthesisProblem).length,
)
const tableIssues = computed(() => tableReviewIssues(props.report.table_review))
const tableGap = computed(() => hasPendingTables(props.report.table_review, auditTableState(props.report)))
const conflictingFiles = computed(() => props.report.results?.filter(hasFileConflict).length ?? 0)
const tableReviewRequired = computed(() => tableGap.value || Boolean(tableIssues.value))
const crossMaterialBlocking = computed(() => isCrossMaterialBlocking(props.report.coverage))
const crossBridgeLeads = computed(() =>
  (props.report.coverage?.cross_material?.bridge_evidence ?? []).filter(
    (item) => Boolean(item && (item.status === 'conflict' || item.status === 'uncertain')),
  ),
)
const crossManualReviewRequired = computed(() =>
  Boolean(
    crossBridgeLeads.value.length > 0 ||
      props.report.coverage?.cross_material?.manual_review_required === true ||
      props.report.coverage?.cross_material?.blocks_silent_pass === true,
  ),
)
const summaryManualReviewRequired = computed(() => props.report.summary?.manual_review_required === true)
const fileReviewRequired = computed(() => Boolean(props.report.manual_review_files?.length) ||
  (summaryManualReviewRequired.value && !tableReviewRequired.value &&
    !crossManualReviewRequired.value && !crossMaterialBlocking.value &&
    !props.report.summary?.synthesis_incomplete && !pendingSynthesisCount.value))
const contextGaps = computed(() => props.report.results?.filter(row => (row.omitted_related ?? 0) > 0).length ?? 0)
const segmentedPoints = computed(() => props.report.results?.filter(row => (row.synthesis_sections ?? 0) > 0).length ?? 0)
const synthesisReviews = computed(() => props.report.results?.filter(row => row.synthesis_review_required).length ?? 0)
const manualReviewRequired = computed(() =>
  conflictingFiles.value > 0 ||
  fileReviewRequired.value ||
  tableReviewRequired.value ||
  contextGaps.value > 0 ||
  synthesisReviews.value > 0 ||
  crossManualReviewRequired.value ||
  summaryManualReviewRequired.value,
)
const fullReviewComplete = computed(() =>
  !props.isLive && !props.needsRetry && !manualReviewRequired.value && !crossMaterialBlocking.value && !props.report.summary?.synthesis_incomplete && !selectionIssue(props.report.coverage) && !props.report.fast_full_text && props.report.coverage?.state === 'complete' && props.report.coverage.rule_review?.state === 'complete'
    && reviewUnitKind(props.report.coverage.rule_review) !== 'unknown'
    && (!(props.report.strict_full_text || hasPointReview(props.report.coverage.rule_review) || reviewUnitKind(props.report.coverage.rule_review) === 'group') || pointReviewComplete(props.report.coverage.rule_review))
    && props.report.status === 'completed',
)

// ---- Explicit Per-Item 「展开详情 / 收起」 Disclosure State ----
const expandedDetails = ref<Record<string, boolean>>({})

watch(
  () => props.report?.id,
  () => {
    expandedDetails.value = {}
  },
)

function isDetailExpanded(uid: string): boolean {
  return Boolean(expandedDetails.value[uid])
}

function toggleDetail(uid: string): void {
  expandedDetails.value[uid] = !expandedDetails.value[uid]
}

function hasIssueSupplementalDetail(issue: OverviewIssueItem): boolean {
  return Boolean(
    issue.reasonDetail ||
      issue.suggestionDetail ||
      issue.contractBasis ||
      issue.extraReasons.length > 0,
  )
}

function issueHasDisclosure(issue: OverviewIssueItem): boolean {
  return Boolean(
    issue.hasTextDisclosure ||
      issue.reasonNeedsExpand ||
      issue.suggestionNeedsExpand ||
      hasIssueSupplementalDetail(issue),
  )
}

function hasIncompleteSupplementalDetail(item: OverviewIncompleteItem): boolean {
  return Boolean(item.reasonDetail || item.suggestionDetail)
}

function incompleteHasDisclosure(item: OverviewIncompleteItem): boolean {
  return Boolean(
    item.hasTextDisclosure ||
      item.reasonNeedsExpand ||
      item.suggestionNeedsExpand ||
      hasIncompleteSupplementalDetail(item),
  )
}

function hasCollapsedSupplementalDetail(item: OverviewCollapsedItem): boolean {
  return Boolean(item.reasonDetail || item.contractBasis)
}

function collapsedHasDisclosure(item: OverviewCollapsedItem): boolean {
  return Boolean(
    item.hasTextDisclosure ||
      item.reasonNeedsExpand ||
      hasCollapsedSupplementalDetail(item),
  )
}

function incompleteDiag(item: OverviewIncompleteItem): ResolvedSynthesisDiagnostic {
  return resolveSynthesisFailureDiagnostic(
    {
      diagnostic_code: item.diagnosticCode,
      synthesis_section_error: item.synthesisSectionError,
    },
    GROUP_VALIDATION_LABELS,
  )
}

// ---- Top Single-Line Status Summary ----
const pendingBreakdownParts = computed<string[]>(() => {
  const c = overview.value.pendingCounts
  const parts: string[] = []
  if (c.fail > 0) parts.push(`不符 ${c.fail}`)
  if (c.missing > 0) parts.push(`缺项 ${c.missing}`)
  if (c.doubt > 0) parts.push(`待核对 ${c.doubt}`)
  if (c.crossIndependent > 0) parts.push(`跨材料矛盾 ${c.crossIndependent}`)
  if (c.noncontractIndependent > 0) parts.push(`合同范围外 ${c.noncontractIndependent}`)
  return parts
})

const summaryLineText = computed<string>(() => {
  if (props.isLive) {
    const ov = overview.value
    const lp = props.liveProgress
    if (lp && lp.hasStageResults) {
      const prefix = lp.isCombinedRerunScope ? '本次重跑进行中 · 本次已核定' : '审核进行中 · 已核定'
      const base = `${prefix} ${lp.doneCount} / ${lp.totalCount} 条`
      if (ov.pendingIssues.length > 0) {
        const detailText = pendingBreakdownParts.value.length
          ? `（${pendingBreakdownParts.value.join(' · ')}）`
          : ''
        return `${base} · 暂发现待处理 ${ov.pendingCounts.total} 项${detailText}`
      }
      return `${base} · 其余规则核验中`
    }
    return '审核中'
  }
  const ov = overview.value
  if (ov.totalResults === 0 && ov.pendingIssues.length === 0) {
    return `暂未生成审核结果（${props.taskRunLabel || '未完成'}）`
  }
  if (ov.pendingIssues.length > 0) {
    const detailText = pendingBreakdownParts.value.length
      ? `（${pendingBreakdownParts.value.join(' · ')}）`
      : ''
    const incSuffix =
      ov.incompleteItems.length > 0 ? ` · 另有 ${ov.incompleteItems.length} 项未完成` : ''
    const dual = pendingSynthesisCount.value ? ` · 其中 ${pendingSynthesisCount.value} 项综合未完成` : ''
    return `待处理 ${ov.pendingCounts.total} 项${detailText}${dual}${incSuffix}`
  }
  if (ov.incompleteItems.length > 0) {
    return ov.incompleteSummary.hasSystemFailure
      ? `${ov.incompleteItems.length} 项尚未完成核验（系统核验失败或未核完，不代表材料本身不通过）`
      : `${ov.incompleteItems.length} 项尚未完成核验（含材料依据问题）`
  }
  const passedPart = `已通过 ${ov.passedItems.length} 项`
  const naPart =
    ov.notApplicableItems.length > 0 ? ` · 不适用 ${ov.notApplicableItems.length} 项` : ''
  if (crossMaterialBlocking.value) {
    return `跨材料核验尚未完成，尚不能判定无异常（${passedPart}${naPart}）`
  }
  if (props.report.summary?.synthesis_incomplete) {
    return `跨材料综合尚未完成，尚不能判定无异常（${passedPart}${naPart}）`
  }
  if (contextGaps.value) return '有同组原文未附入综合，请核对原件'
  if (synthesisReviews.value) return `${synthesisReviews.value} 个审核点的综合证据需人工复核`
  if (conflictingFiles.value) return `${conflictingFiles.value} 个审核点的单文件结果仍需复核`
  if (crossManualReviewRequired.value) {
    return `存在待人工复核或跨材料冲突线索，请核对原文（${passedPart}${naPart}）`
  }
  if (manualReviewRequired.value) {
    const scope = fileReviewRequired.value
      ? (tableReviewRequired.value ? '原件及表格' : '原件')
      : (tableReviewRequired.value ? '表格' : '')
    if (scope) return `${scope}待人工复核（${passedPart}${naPart}）`
    return `存在待人工复核或跨材料冲突线索，请核对原文（${passedPart}${naPart}）`
  }
  if (props.report.fast_full_text) return `初筛结果 · ${passedPart}${naPart}`
  if (!fullReviewComplete.value) return `本次审核点结果 · ${passedPart}${naPart}`
  return `未发现待处理问题（${passedPart}${naPart}）`
})

// ---- Compact Single-Row Contract Basis Notice ----
interface ContractNoticeMeta {
  tone: 'warning' | 'doubt' | 'neutral'
  badge: string
  text: string
  showViewContract: boolean
  showNewAudit: boolean
}

const contractBasisNotice = computed<ContractNoticeMeta | null>(() => {
  if (props.contractCount === 0) {
    return {
      tone: 'neutral',
      badge: '无合同模式',
      text: '未提交合同依据，依赖合同条款的审核点已标证据不足或待核对。',
      showViewContract: false,
      showNewAudit: false,
    }
  }
  if (
    props.contractSummary.allUnreadable ||
    (props.hasUnreadableContractDiagnostic &&
      props.effectiveUnreadableContractCount >= props.contractCount)
  ) {
    return {
      tone: 'warning',
      badge: '合同依据不足',
      text:
        props.contractSummary.headline ||
        '合同未取得可读正文，本次仅按验收材料核查。',
      showViewContract: true,
      showNewAudit: true,
    }
  }
  if (
    props.contractSummary.someUnreadableSomeReadable ||
    (props.hasUnreadableContractDiagnostic &&
      props.effectiveUnreadableContractCount < props.contractCount)
  ) {
    return {
      tone: 'warning',
      badge: '部分合同依据受限',
      text:
        props.contractSummary.headline ||
        '部分合同未取得可读正文，其余合同的核查进度请查看全文核验范围。',
      showViewContract: true,
      showNewAudit: true,
    }
  }
  if (props.contractSummary.hasPartial) {
    return {
      tone: 'doubt',
      badge: props.contractSummary.badgeLabel || '部分页未识读',
      text:
        props.contractSummary.headline ||
        '合同存在部分扫描页未识读，建议核对原件。',
      showViewContract: true,
      showNewAudit: false,
    }
  }
  return null
})

// ---- Verdict & Source Badge Helpers (Shown Once Per Card) ----
function issuePrimaryBadge(issue: OverviewIssueItem): {
  label: string
  cls: string
  icon: Component
} {
  if (issue.source === 'cross') {
    return { label: '跨材料矛盾', cls: 'fail', icon: CircleCloseFilled }
  }
  if (issue.source === 'noncontract') {
    return { label: '合同范围外', cls: 'review', icon: WarningFilled }
  }
  switch (issue.verdict) {
    case 'fail':
      return { label: VERDICT_META.fail?.label ?? '不符', cls: 'fail', icon: CircleCloseFilled }
    case 'missing':
      return { label: VERDICT_META.missing?.label ?? '缺项', cls: 'review', icon: WarningFilled }
    case 'doubt':
    default:
      return { label: '待核对', cls: 'review', icon: QuestionFilled }
  }
}

function collapsedBadge(verdict: 'pass' | 'not_applicable'): {
  label: string
  cls: string
  icon: Component
} {
  if (verdict === 'pass') {
    return { label: VERDICT_META.pass?.label ?? '通过', cls: 'pass', icon: CircleCheckFilled }
  }
  return {
    label: VERDICT_META.not_applicable?.label ?? '不适用',
    cls: 'neutral',
    icon: RemoveFilled,
  }
}

function collapsedSummaryLabel(): string {
  const p = overview.value.passedItems.length
  const na = overview.value.notApplicableItems.length
  if (p > 0 && na > 0) return `已通过 ${p} 项 · 不适用 ${na} 项`
  if (p > 0) return `已通过 ${p} 项`
  return `不适用 ${na} 项`
}

function onOpenIssueCitation(issue: OverviewIssueItem, c: CitationItem, isContract: boolean): void {
  emit('open-citation', c, {
    title: formatCitationContextTitle(issue.code, issue.title),
    verdict: issue.verdict,
    textSource: issue.textSource,
    reason: issue.reason,
    reasonDetail: issue.reasonDetail,
    reasonNeedsExpand: issue.reasonNeedsExpand,
    suggestion: issue.suggestion,
    suggestionDetail: issue.suggestionDetail,
    suggestionNeedsExpand: issue.suggestionNeedsExpand,
    citations: issue.citations,
    isContractBasis: isContract,
  })
}

function onOpenCollapsedCitation(item: OverviewCollapsedItem, c: CitationItem, isContract: boolean): void {
  emit('open-citation', c, {
    title: formatCitationContextTitle(item.code, item.title),
    verdict: item.verdict,
    textSource: item.textSource,
    reason: item.reason,
    reasonDetail: item.reasonDetail,
    reasonNeedsExpand: item.reasonNeedsExpand,
    citations: item.citations,
    isContractBasis: isContract,
  })
}

function onJumpToDirectory(grp: OverviewEvidenceFileGroup, pointCode?: string): void {
  emit('open-in-directory', {
    fileId: grp.fileId,
    uid: grp.uid,
    pointCode,
    isContract: grp.isContract,
  })
}
</script>

<template>
  <section class="overview-panel" data-report-default-view data-report-overview aria-label="默认报告视图：问题与改法">
    <!-- 1. Compact Single-Line Status Summary Bar -->
    <div class="summary-bar" data-overview-summary-bar
      :data-no-issues-state="fullReviewComplete && !manualReviewRequired && !crossMaterialBlocking && overview.totalResults > 0 && !overview.pendingIssues.length && !overview.incompleteItems.length ? true : undefined"
      :data-audit-live-state="isLive ? true : undefined">
      <div class="summary-bar-main">
        <span
          class="summary-dot"
          :class="{
            'is-live': isLive,
            'is-issue': !isLive && (overview.pendingIssues.length > 0 || manualReviewRequired),
            'is-warning': !isLive && overview.pendingIssues.length === 0 && !manualReviewRequired && (crossMaterialBlocking || Boolean(report.summary?.synthesis_incomplete)),
            'is-pass':
              fullReviewComplete &&
              !manualReviewRequired &&
              !crossMaterialBlocking &&
              overview.pendingIssues.length === 0 &&
              overview.incompleteItems.length === 0 &&
              overview.totalResults > 0,
            'is-neutral':
              !isLive &&
              overview.pendingIssues.length === 0 &&
              !manualReviewRequired &&
              !crossMaterialBlocking &&
              !report.summary?.synthesis_incomplete &&
              (!fullReviewComplete || overview.incompleteItems.length > 0 || overview.totalResults === 0),
          }"
          aria-hidden="true"
        />
        <strong class="summary-text tabular-nums">{{ summaryLineText }}</strong>
      </div>
      <details class="report-info">
        <summary>报告信息</summary>
        <div class="summary-quick-links">
          <button
            type="button"
            class="overview-link-btn"
            data-goto-directory
            @click="emit('open-directory-root', 'delivery')"
          >
            按目录核查（{{ deliveryCount }} 份）›
          </button>
          <button
            v-if="contractCount > 0"
            type="button"
            class="overview-link-btn"
            data-goto-contracts
            @click="emit('open-directory-root', 'contract')"
          >
            合同依据（{{ contractCount }} 份）›
          </button>
          <button
            type="button"
            class="overview-link-btn"
            data-goto-results
            @click="emit('open-results', '')"
          >
            逐点明细 ›
          </button>
        </div>
    <div
          v-if="reviewStage === 'pre_signature' && !isLive"
          class="stage-compact-bar"
          data-pre-signature-notice
        >
          <span class="stage-compact-text">{{ reviewStageGuidance }}</span>
          <button
            v-if="!readOnly"
            type="button"
            class="overview-link-btn"
            @click="emit('review-current-materials')"
          >
            新版材料复核 ›
          </button>
        </div>
      </details>
    </div>

    <div
      v-if="isLive && liveProgress?.hasStageResults"
      class="live-stage-banner tabular-nums"
      data-live-stage-banner
      role="status"
    >
      <span>
        {{ liveProgress.isCombinedRerunScope ? '本次重跑进行中（本次已核定' : '审核进行中（已核定' }} {{ liveProgress.doneCount }} / {{ liveProgress.totalCount }} 条<template v-if="liveProgress.remainingPoints > 0"> · 剩余 {{ liveProgress.remainingPoints }} 条</template><template v-if="liveProgress.pendingTables > 0"> · 待核表格 {{ liveProgress.pendingTables }} 张</template>），以下为已核定规则的阶段结果，未核定项不计入通过。
      </span>
    </div>

    <el-alert v-if="crossMaterialBlocking && !isLive" type="warning" :closable="false" data-cross-material-incomplete-warning
      title="跨材料核验尚未完成，尚不能判定无异常">
      <p>当前跨材料关系核验尚未全部完成，单点通过不代表材料间不存在矛盾或遗漏，请待跨材料核验完成后再作最终判断。</p>
    </el-alert>
    <el-alert v-if="report.summary?.synthesis_incomplete && !crossMaterialBlocking && !isLive" type="warning" :closable="false" data-synthesis-incomplete-warning
      title="跨材料综合尚未完成，尚不能判定无异常">
      <p>当前存在尚未完成的跨材料综合步骤，单点通过不代表整体无异常，请待综合完成后再作最终判断或提交审批。</p>
    </el-alert>
    <el-alert v-if="crossManualReviewRequired && !isLive" type="warning" :closable="false" data-cross-bridge-warning
      title="存在待人工复核或跨材料冲突线索，请核对原文">
      <p>
        <template v-if="crossBridgeLeads.length > 0">
          检测到 {{ crossBridgeLeads.length }} 条待核跨材料桥接线索（含矛盾或待核实关联），请在「跨材料矛盾」页签核对完整多文件原文链。
        </template>
        <template v-else>
          跨材料筛查已标记需人工复核（含重复/改名重交或待核关联），请核对相关原件后再作判断。
        </template>
        <button type="button" class="overview-link-btn" data-goto-cross @click="emit('open-cross')">
          查看跨材料线索 ›
        </button>
      </p>
    </el-alert>
    <el-alert v-if="contextGaps && !isLive" type="warning" :closable="false" data-context-warning
      :title="contextGaps + ' 个审核点有同组原文未附入综合，请打开审核点对照原件。'" />
    <el-alert v-if="(segmentedPoints || synthesisReviews) && !isLive" :type="synthesisReviews ? 'warning' : 'info'"
      :closable="false" data-synthesis-summary>
      <template #title>
        <span v-if="segmentedPoints">{{ segmentedPoints }} 个审核点采用分段综合。系统先分段核对原文，终审时合并各段事实和关键原文。</span>
        <span v-if="synthesisReviews">{{ synthesisReviews }} 个审核点需人工复核，请在逐点明细中核对相关原件。</span>
      </template>
    </el-alert>
    <el-alert v-if="tableReviewRequired && !isLive" type="warning" :closable="false" data-score-review-note
      :title="tableGap ? '表格核验待补充' : '评分需要复核'">
      <p><span v-if="tableIssues">{{ tableIssues }}。 </span>请展开「表格与评分核验」，{{ isArithmeticScoreMode(report.table_review) ? '核对表内分值、档位和公式。' : '对照原表和相关明细核实。' }}</p>
    </el-alert>

    <el-alert v-if="conflictingFiles && !isLive" type="warning" :closable="false" data-file-check-conflict
      title="单文件核验有待处理项">
      <p>全批结论为通过或不适用，但单文件记录仍有问题。请在「按目录核查」中查看对应文件。</p>
    </el-alert>

    <el-alert v-if="fileReviewRequired" type="warning" :closable="false" data-manual-review-files
      title="部分原件需要人工复核">
      <p>请核对原件中未能完整识读的内容，再判断相关审核点是否满足要求。</p>
      <PagedRows :key="report.id" :items="report.manual_review_files ?? []" v-slot="{ rows }">
        <div v-for="file in rows" :key="file.id">
          <button type="button" class="overview-link-btn"
            @click="emit('open-in-directory', { fileId: file.id, uid: '', isContract: contractFileIds.has(file.id) })">
            {{ file.name }}
          </button>
          {{ formatManualReviewLocations(file) }}
          <details v-if="file.warnings?.length">
            <summary>识读提示</summary>
            <div v-for="(warning, i) in file.warnings" :key="i">{{ warning }}</div>
          </details>
        </div>
      </PagedRows>
    </el-alert>

    <!-- 2. Compact Single-Row Contract Basis Notice (Only when restricted or absent) -->
    <div
      v-if="contractBasisNotice"
      class="basis-notice-bar"
      :class="`is-${contractBasisNotice.tone}`"
      data-contract-basis-notice
      role="alert"
    >
      <div class="basis-notice-left">
        <span class="pill" :class="contractBasisNotice.tone === 'neutral' ? 'neutral' : 'review'">
          <el-icon aria-hidden="true" class="pill-icon">
            <InfoFilled v-if="contractBasisNotice.tone === 'neutral'" />
            <QuestionFilled v-else-if="contractBasisNotice.tone === 'doubt'" />
            <WarningFilled v-else />
          </el-icon>
          <span>{{ contractBasisNotice.badge }}</span>
        </span>
        <span class="basis-notice-text">{{ contractBasisNotice.text }}</span>
      </div>
      <div
        v-if="contractBasisNotice.showViewContract || (contractBasisNotice.showNewAudit && !readOnly)"
        class="basis-notice-actions"
      >
        <button
          v-if="contractBasisNotice.showViewContract"
          type="button"
          class="overview-link-btn"
          @click="emit('open-directory-root', 'contract')"
        >
          查看合同依据 ›
        </button>
        <el-button
          v-if="contractBasisNotice.showNewAudit && !readOnly"
          size="small"
          type="primary"
          plain
          :disabled="isLive"
          @click="emit('new-audit-current-materials')"
        >
          用资料库当前材料发起审核
        </el-button>
      </div>
    </div>

    <!-- 3B. Failed / Cancelled / Interrupted with Zero Results -->
    <div
      v-if="allowPointRetry && overview.totalResults === 0 && overview.pendingIssues.length === 0"
      class="state-card is-incomplete-run"
      data-audit-incomplete-run-state
    >
      <div class="state-actions">
        <el-button
          size="small"
          type="warning"
          plain
          :icon="RefreshRight"
          :loading="retrying"
          data-overview-retry-incomplete
          @click="emit('retry-incomplete')"
        >
          重跑未完成项
        </el-button>
      </div>
    </div>

    <!-- 3C. Main Completed / Partial / Live Stage Report Body -->
    <template v-else-if="!isLive || overview.pendingIssues.length > 0 || overview.collapsedItems.length > 0">
      <!-- Pending Issues & Concrete Actions -->
      <section
        v-if="overview.pendingIssues.length > 0"
        class="pending-section"
        data-pending-issues-section
        aria-label="待处理问题与具体改法"
      >
        <PagedRows :key="report.id" :items="overview.pendingIssues" v-slot="{ rows: pageRows }">
          <div class="issue-list">
            <article
              v-for="issue in pageRows"
              :key="issue.uid"
              class="issue-card"
              :class="`is-source-${issue.source}`"
              data-issue-card
              data-overview-issue
              :data-issue-source="issue.source"
              :data-issue-verdict="issue.verdict"
              :data-point-code="issue.code"
            >
              <!-- Compact locator metadata only (rule code + title as muted locator, never competing conclusion) -->
              <header class="issue-card-head">
                <div class="issue-head-main">
                  <span
                    class="pill"
                    :class="issuePrimaryBadge(issue).cls"
                    data-issue-badge
                  >
                    <el-icon aria-hidden="true" class="pill-icon">
                      <component :is="issuePrimaryBadge(issue).icon" />
                    </el-icon>
                    <span>{{ issuePrimaryBadge(issue).label }}</span>
                  </span>
                  <span
                    v-for="tag in issue.source === 'result' ? issue.specialTags : []"
                    :key="tag"
                    class="secondary-tag"
                    :data-special-tag="tag"
                  >
                    {{ tag === 'cross' ? '跨材料' : '非合同项' }}
                  </span>
                  <span
                    v-if="textSourceTag(issue.textSource)"
                    class="secondary-tag"
                    :data-text-source="issue.textSource"
                  >
                    {{ textSourceTag(issue.textSource) }}
                  </span>
                  <span class="issue-locator-meta">
                    <span
                      v-if="visibleRuleCode(issue.code)"
                      class="issue-code mono-text"
                      data-issue-code
                    >{{ visibleRuleCode(issue.code) }}</span>
                    <span class="issue-title" data-issue-title>{{
                      displayRuleTitle(issue.title, issue.code)
                    }}</span>
                  </span>
                </div>
              </header>
  
              <div v-if="issue.synthesisProblem" class="incomplete-system-notice" data-pending-synthesis>
                综合未完成 · {{ issue.synthesisProblem }}。下方为已发现的问题，补核后才能送审。
                <button type="button" class="overview-link-btn" @click="emit('open-rule', { pointId: issue.pointId || '', code: issue.code, title: issue.title })">
                  查看逐点明细 ›
                </button>
              </div>
              <!-- Exact verbatim model/rule/diagnostic reason (CSS-clamped only when collapsed & needs expand) -->
              <p
                v-if="issue.reason"
                class="finding-reason"
                :class="{ 'is-clamped': issue.reasonNeedsExpand && !isDetailExpanded(issue.uid) }"
                data-finding-reason
              >{{ issue.reason }}</p>
  
              <!-- Exact verbatim suggestion (only when non-empty; never fabricated) -->
              <div v-if="issue.suggestion" class="finding-suggestion-block">
                <span class="suggestion-label">改法</span>
                <p
                  class="finding-suggestion"
                  :class="{ 'is-clamped': issue.suggestionNeedsExpand && !isDetailExpanded(issue.uid) }"
                  data-finding-suggestion
                >{{ issue.suggestion }}</p>
              </div>
  
              <!-- Expanded supplemental details (never duplicates reason/suggestion) -->
              <div
                v-if="isDetailExpanded(issue.uid) && hasIssueSupplementalDetail(issue)"
                class="detail-body-box"
                data-detail-body
              >
                <div v-if="issue.reasonDetail" class="detail-field">
                  <span class="detail-label">补充说明</span>
                  <p class="detail-text" data-reason-detail>{{ issue.reasonDetail }}</p>
                </div>
                <div v-if="issue.suggestionDetail" class="detail-field">
                  <span class="detail-label">补充改法</span>
                  <p class="detail-text" data-suggestion-detail>{{ issue.suggestionDetail }}</p>
                </div>
                <div v-for="(er, ei) in issue.extraReasons" :key="ei" class="detail-field">
                  <span class="detail-label">{{ er.tag }}补充</span>
                  <p class="detail-text" data-extra-reason>{{ er.text }}</p>
                </div>
                <div v-if="issue.contractBasis" class="detail-field">
                  <span class="detail-label">合同依据</span>
                  <p class="detail-text" data-contract-basis>{{ issue.contractBasis }}</p>
                </div>
              </div>
  
              <!-- Explicit 「展开详情 / 收起」 toggle + independently collapsed evidence -->
              <div
                v-if="issueHasDisclosure(issue) || issue.citationCount > 0"
                class="issue-disclosures"
              >
                <button
                  v-if="issueHasDisclosure(issue)"
                  type="button"
                  class="detail-toggle-btn"
                  data-toggle-detail
                  :aria-expanded="isDetailExpanded(issue.uid)"
                  @click="toggleDetail(issue.uid)"
                >
                  {{ isDetailExpanded(issue.uid) ? '收起' : '展开详情' }}
                </button>
  
                <details
                  v-if="issue.citationCount > 0"
                  class="issue-disclosure"
                  data-issue-evidence-disclosure
                >
                  <summary class="issue-disclosure-summary" data-toggle-evidence>
                    <el-icon aria-hidden="true" class="disclosure-chevron"><ArrowRight /></el-icon>
                    <span class="tabular-nums">
                      证据文件（{{ issue.evidenceFileCount }}）
                    </span>
                  </summary>
  
                  <div class="issue-disclosure-body">
                    <!-- Delivery materials -->
                    <template v-if="issue.deliveryEvidenceGroups.length > 0">
                      <div class="ev-bucket-head">
                        <span>交付材料</span>
                        <span class="tabular-nums muted">{{ issue.deliveryEvidenceGroups.length }} 份</span>
                      </div>
                      <div class="ev-file-list">
                        <details
                          v-for="grp in issue.deliveryEvidenceGroups"
                          :key="`${issue.uid}:del:${grp.fileId}`"
                          class="ev-file-row"
                          data-evidence-file
                          data-evidence-bucket="delivery"
                          :data-snapshot-file-id="grp.fileId"
                        >
                          <summary class="ev-file-summary">
                            <el-icon aria-hidden="true" class="disclosure-chevron"><ArrowRight /></el-icon>
                            <span
                              class="ev-file-name"
                              :title="displayEvidencePath(grp.fullPath) || displayEvidenceFileName(grp.fileName)"
                            >{{ displayEvidenceFileName(grp.fileName) }}</span>
                            <span class="ev-citation-count tabular-nums">{{ grp.citations.length }} 处引文</span>
                            <button
                              type="button"
                              class="overview-link-btn ev-jump-btn"
                              data-jump-directory
                              @click.stop.prevent="onJumpToDirectory(grp, issue.code)"
                            >
                              在按目录核查中查看 ›
                            </button>
                          </summary>
                          <div class="ev-file-body">
                            <div v-if="displayEvidencePath(grp.fullPath)" class="ev-path-row">
                              <span class="ev-path-label">归档路径</span>
                              <code class="ev-path-code mono-text" data-evidence-full-path>{{
                                displayEvidencePath(grp.fullPath)
                              }}</code>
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
                                  class="overview-link-btn"
                                  data-open-citation
                                  @click="onOpenIssueCitation(issue, c, false)"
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
  
                    <!-- Contract basis separated -->
                    <template v-if="issue.contractEvidenceGroups.length > 0">
                      <div class="ev-bucket-head is-contract" data-contract-evidence-head>
                        <span>合同依据</span>
                        <span class="tabular-nums muted">{{ issue.contractEvidenceGroups.length }} 份</span>
                      </div>
                      <div class="ev-file-list">
                        <details
                          v-for="grp in issue.contractEvidenceGroups"
                          :key="`${issue.uid}:con:${grp.fileId}`"
                          class="ev-file-row is-contract-row"
                          data-evidence-file
                          data-evidence-bucket="contract"
                          :data-snapshot-file-id="grp.fileId"
                        >
                          <summary class="ev-file-summary">
                            <el-icon aria-hidden="true" class="disclosure-chevron"><ArrowRight /></el-icon>
                            <span
                              class="ev-file-name"
                              :title="displayEvidencePath(grp.fullPath) || displayEvidenceFileName(grp.fileName)"
                            >{{ displayEvidenceFileName(grp.fileName) }}</span>
                            <span class="ev-citation-count tabular-nums">{{ grp.citations.length }} 处引文</span>
                            <button
                              type="button"
                              class="overview-link-btn ev-jump-btn"
                              data-jump-directory
                              @click.stop.prevent="onJumpToDirectory(grp, issue.code)"
                            >
                              在按目录核查中查看 ›
                            </button>
                          </summary>
                          <div class="ev-file-body">
                            <div v-if="displayEvidencePath(grp.fullPath)" class="ev-path-row">
                              <span class="ev-path-label">归档路径</span>
                              <code class="ev-path-code mono-text" data-evidence-full-path>{{
                                displayEvidencePath(grp.fullPath)
                              }}</code>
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
                                  class="overview-link-btn"
                                  data-open-citation
                                  @click="onOpenIssueCitation(issue, c, true)"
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
            </article>
          </div>
        </PagedRows>
      </section>

      <!-- 4. Dedicated Incomplete Items Section (NEVER mixed into fulfillment failures!) -->
      <section
        v-if="overview.incompleteItems.length > 0"
        class="incomplete-section"
        data-incomplete-section
        aria-label="未完成审核点提示"
      >
        <div class="incomplete-head">
          <div class="incomplete-lead">
            <span class="pill neutral">
              <el-icon aria-hidden="true" class="pill-icon"><Clock /></el-icon>
              <span>核验未完成</span>
            </span>
            <p class="incomplete-desc tabular-nums">
              {{ overview.incompleteItems.length }} 项
            </p>
          </div>
          <el-button
            v-if="allowPointRetry && (needsRetry || overview.incompleteItems.length > 0)"
            size="small"
            type="warning"
            plain
            :icon="RefreshRight"
            :loading="retrying"
            data-overview-retry-incomplete
            @click="emit('retry-incomplete')"
          >
            重跑未完成项
          </el-button>
        </div>

        <p
          v-if="incompleteSummary.hasSystemFailure"
          class="incomplete-system-notice"
          data-system-failure-notice
        >
          {{ SYSTEM_VERIFICATION_FAILURE_NOTICE }}以下条目属于系统核验受限或尚未核完，并非材料本身不符（不计入材料不通过）。
        </p>

        <div
          v-if="incompleteSummary.counts.length > 0"
          class="incomplete-category-bar tabular-nums"
          data-failure-category-summary
        >
          <span class="incomplete-category-label">原因归类：</span>
          <span
            v-for="entry in incompleteSummary.counts"
            :key="entry.category.key"
            class="failure-cat-chip"
            :class="`is-${entry.category.key}`"
            :data-failure-category-count="entry.category.key"
          >
            {{ entry.category.label }} {{ entry.count }} 项
          </span>
        </div>

        <details class="incomplete-disclosure" data-incomplete-disclosure>
          <summary class="incomplete-summary">
            <el-icon aria-hidden="true" class="disclosure-chevron"><ArrowRight /></el-icon>
            <span class="tabular-nums">
              查看原因
            </span>
          </summary>
          <div class="failure-category-guide" data-failure-category-guide>
            <span
              v-for="cat in SYNTHESIS_FAILURE_CATEGORY_LIST"
              :key="cat.key"
              class="failure-guide-item"
              :data-failure-guide="cat.key"
            >
              <strong>{{ cat.label }}</strong>：{{ cat.shortHint }}
            </span>
          </div>
          <PagedRows :key="report.id" :items="overview.incompleteItems" v-slot="{ rows: pageRows }">
            <ul class="incomplete-list">
              <li
                v-for="item in pageRows"
                :key="item.uid"
                class="incomplete-item"
                data-incomplete-item
                data-overview-incomplete
                :data-point-code="item.code"
                :data-failure-category="incompleteDiag(item).category.key"
              >
                <div class="incomplete-item-head">
                  <span v-if="visibleRuleCode(item.code)" class="issue-code mono-text">{{
                    visibleRuleCode(item.code)
                  }}</span>
                  <span class="issue-title">{{ displayRuleTitle(item.title, item.code) }}</span>
                  <span
                    class="failure-cat-chip"
                    :class="`is-${incompleteDiag(item).category.key}`"
                    :data-failure-category-badge="incompleteDiag(item).category.key"
                  >
                    {{ incompleteDiag(item).category.label }}
                  </span>
                  <span
                    v-if="textSourceTag(item.textSource)"
                    class="secondary-tag"
                    :data-text-source="item.textSource"
                  >
                    {{ textSourceTag(item.textSource) }}
                  </span>
                  <span
                    v-if="incompleteDiag(item).diagnosticLabel"
                    class="diag-tag"
                    data-diagnostic-code
                  >
                    {{ incompleteDiag(item).diagnosticLabel }}
                  </span>
                  <span
                    v-if="incompleteDiag(item).distinctSectionErrorLabel"
                    class="diag-tag is-section-error"
                    data-synthesis-section-error
                  >
                    分段原因：{{ incompleteDiag(item).distinctSectionErrorLabel }}
                  </span>
                </div>
                <p
                  class="incomplete-item-cat-note"
                  :class="incompleteDiag(item).isSystemFailure ? 'is-system' : 'is-material'"
                  data-failure-category-desc
                >
                  {{ incompleteDiag(item).category.description }}
                </p>
                <p
                  v-if="item.reason"
                  class="incomplete-item-reason"
                  :class="{ 'is-clamped': item.reasonNeedsExpand && !isDetailExpanded(item.uid) }"
                  data-finding-reason
                >{{ item.reason }}</p>
                <div v-if="item.suggestion" class="finding-suggestion-block is-compact">
                  <span class="suggestion-label">建议</span>
                  <p
                    class="finding-suggestion"
                    :class="{ 'is-clamped': item.suggestionNeedsExpand && !isDetailExpanded(item.uid) }"
                    data-finding-suggestion
                  >{{ item.suggestion }}</p>
                </div>
                <div
                  v-if="isDetailExpanded(item.uid) && hasIncompleteSupplementalDetail(item)"
                  class="detail-body-box"
                  data-detail-body
                >
                  <div v-if="item.reasonDetail" class="detail-field">
                    <span class="detail-label">补充说明</span>
                    <p class="detail-text" data-reason-detail>{{ item.reasonDetail }}</p>
                  </div>
                  <div v-if="item.suggestionDetail" class="detail-field">
                    <span class="detail-label">补充改法</span>
                    <p class="detail-text" data-suggestion-detail>{{ item.suggestionDetail }}</p>
                  </div>
                </div>
                <div v-if="incompleteHasDisclosure(item)" class="item-control-row">
                  <button
                    type="button"
                    class="detail-toggle-btn"
                    data-toggle-detail
                    :aria-expanded="isDetailExpanded(item.uid)"
                    @click="toggleDetail(item.uid)"
                  >
                    {{ isDetailExpanded(item.uid) ? '收起' : '展开详情' }}
                  </button>
                </div>
              </li>
            </ul>
          </PagedRows>
        </details>
      </section>

      <!-- 5. Collapsed Passed & Not-Applicable Section (CLOSED by Default, ZERO Remediation Actions!) -->
      <details
        v-if="overview.collapsedItems.length > 0"
        class="collapsed-passed-section"
        data-collapsed-passed-section
        data-overview-collapsed-group
      >
        <summary class="collapsed-passed-summary" data-collapsed-passed-summary>
          <el-icon aria-hidden="true" class="disclosure-chevron"><ArrowRight /></el-icon>
          <span class="tabular-nums">{{ collapsedSummaryLabel() }}</span>
          <span class="collapsed-hint muted">默认收起，点击按需查看核验依据</span>
        </summary>

        <PagedRows :key="report.id" :items="overview.collapsedItems" v-slot="{ rows: pageRows }">
          <div class="collapsed-list">
            <div
              v-for="item in pageRows"
              :key="item.uid"
              class="collapsed-row"
              data-collapsed-item
              :data-collapsed-verdict="item.verdict"
              :data-point-code="item.code"
            >
              <div class="collapsed-row-main">
                <span class="pill" :class="collapsedBadge(item.verdict).cls">
                  <el-icon aria-hidden="true" class="pill-icon">
                    <component :is="collapsedBadge(item.verdict).icon" />
                  </el-icon>
                  <span>{{ collapsedBadge(item.verdict).label }}</span>
                </span>
                <span
                  v-if="textSourceTag(item.textSource)"
                  class="secondary-tag"
                  :data-text-source="item.textSource"
                >
                  {{ textSourceTag(item.textSource) }}
                </span>
                <span class="issue-locator-meta">
                  <span v-if="visibleRuleCode(item.code)" class="issue-code mono-text">{{
                    visibleRuleCode(item.code)
                  }}</span>
                  <span class="collapsed-title">{{ displayRuleTitle(item.title, item.code) }}</span>
                </span>
              </div>
  
              <p
                v-if="item.reason"
                class="collapsed-reason"
                :class="{ 'is-clamped': item.reasonNeedsExpand && !isDetailExpanded(item.uid) }"
                data-finding-reason
              >{{ item.reason }}</p>
  
              <div
                v-if="isDetailExpanded(item.uid) && hasCollapsedSupplementalDetail(item)"
                class="detail-body-box"
                data-detail-body
              >
                <div v-if="item.reasonDetail" class="detail-field">
                  <span class="detail-label">补充说明</span>
                  <p class="detail-text" data-reason-detail>{{ item.reasonDetail }}</p>
                </div>
                <div v-if="item.contractBasis" class="detail-field">
                  <span class="detail-label">合同依据</span>
                  <p class="detail-text" data-contract-basis>{{ item.contractBasis }}</p>
                </div>
              </div>
  
              <div
                v-if="collapsedHasDisclosure(item) || item.citationCount > 0"
                class="collapsed-row-controls"
              >
                <button
                  v-if="collapsedHasDisclosure(item)"
                  type="button"
                  class="detail-toggle-btn"
                  data-toggle-detail
                  :aria-expanded="isDetailExpanded(item.uid)"
                  @click="toggleDetail(item.uid)"
                >
                  {{ isDetailExpanded(item.uid) ? '收起' : '展开详情' }}
                </button>
  
                <details
                  v-if="item.citationCount > 0"
                  class="collapsed-detail-disclosure"
                  data-collapsed-item-evidence
                >
                  <summary class="collapsed-detail-summary" data-toggle-evidence>
                    <el-icon aria-hidden="true" class="disclosure-chevron"><ArrowRight /></el-icon>
                    <span class="tabular-nums">
                      证据文件（{{ item.evidenceFileCount }}，{{ item.citationCount }} 处引文）
                    </span>
                  </summary>
                  <div class="collapsed-detail-body">
                    <div class="collapsed-citations">
                      <div
                        v-for="grp in [...item.deliveryEvidenceGroups, ...item.contractEvidenceGroups]"
                        :key="`${item.uid}:ev:${grp.fileId}`"
                        class="collapsed-ev-file"
                      >
                        <div class="collapsed-ev-head">
                          <span class="raw-path-bucket">{{ grp.isContract ? '合同' : '材料' }}</span>
                          <span
                            class="collapsed-ev-name"
                            :title="displayEvidencePath(grp.fullPath) || displayEvidenceFileName(grp.fileName)"
                          >{{ displayEvidenceFileName(grp.fileName) }}</span>
                          <span class="muted tabular-nums">{{ grp.citations.length }} 处</span>
                        </div>
                        <div class="collapsed-ev-links">
                          <button
                            v-for="(c, ci) in grp.citations"
                            :key="ci"
                            type="button"
                            class="overview-link-btn"
                            data-open-citation
                            @click="onOpenCollapsedCitation(item, c, grp.isContract)"
                          >
                            {{ c.locator_label || `引文 #${ci + 1}` }} ›
                          </button>
                        </div>
                      </div>
                    </div>
                  </div>
                </details>
              </div>
            </div>
          </div>
        </PagedRows>
      </details>
    </template>
  </section>
</template>

<style scoped>
.overview-panel {
  --c-line: #dce2e7;
  --c-soft: #eef2f5;
  --c-ink: #233245;
  --c-muted: #586878;
  --c-blue: var(--brand-primary, #284b9a);

  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 16px 20px 24px;
  background: #ffffff;
  color: var(--c-ink);
  min-width: 0;
}

.overview-panel h2,
.overview-panel h3,
.overview-panel p {
  margin: 0;
}

/* Top Compact Single-Line Summary Bar */
.report-info > summary { cursor: pointer; color: var(--c-blue); font-size: 13px; }
.report-info[open] > summary { margin-bottom: 6px; }

.summary-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  padding: 10px 14px;
  background: #f8fafc;
  border: 1px solid var(--c-line);
  border-radius: 5px;
}

.summary-bar-main {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.summary-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  flex: none;
  background: #64748b;
}
.summary-dot.is-issue {
  background: #b42b25;
}
.summary-dot.is-warning {
  background: #d97706;
}
.summary-dot.is-pass {
  background: #16653e;
}
.summary-dot.is-live {
  background: var(--c-blue);
}

.live-stage-banner {
  padding: 8px 12px;
  border-radius: 5px;
  border: 1px solid #bfdbfe;
  background: #eff6ff;
  color: #1e3a8a;
  font-size: 12.5px;
  line-height: 1.5;
}

.summary-text {
  font-size: 13.5px;
  font-weight: 600;
  color: var(--c-ink);
  line-height: 1.45;
}

.summary-quick-links {
  display: inline-flex;
  align-items: center;
  gap: 14px;
  flex-wrap: wrap;
}

/* Compact Single-Row Contract Basis Notice */
.basis-notice-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  padding: 9px 14px;
  border-radius: 5px;
  border: 1px solid var(--c-line);
  background: #f8fafc;
  font-size: 12.5px;
}
.basis-notice-bar.is-warning {
  background: #fdf8ee;
  border-color: #ebd1a7;
}
.basis-notice-bar.is-doubt {
  background: #fefcf0;
  border-color: #f3df99;
}
.basis-notice-left {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  min-width: 0;
}
.basis-notice-text {
  color: var(--c-ink);
  line-height: 1.45;
}
.basis-notice-actions {
  display: inline-flex;
  align-items: center;
  gap: 10px;
  flex: none;
}

.stage-compact-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  padding: 8px 14px;
  border-radius: 5px;
  border: 1px solid #d5e0f0;
  background: #f4f7fc;
  font-size: 12.5px;
  color: #324660;
}
.stage-compact-text {
  line-height: 1.45;
}

/* Overview-sized Status Pills (extends report-primitives.css .pill) */
.pill {
  gap: 4px;
  padding: 2px 8px;
  border-radius: 4px;
  font-size: 12px;
  font-weight: 600;
  line-height: 18px;
}
.pill-icon {
  font-size: 12.5px;
}
.pill.fail {
  background: #fceceb;
  color: #b42b25;
  border: 1px solid #f0c0bd;
}
.pill.review {
  background: #fdf4e6;
  color: #925210;
  border: 1px solid #ebd1a7;
}
.pill.pass {
  background: #eaf6ef;
  color: #16653e;
  border: 1px solid #b6dfc7;
}
.pill.neutral {
  background: #eef1f4;
  color: #475569;
  border: 1px solid #cbd2dc;
}

/* State Cards (Live / Incomplete Run / Clean) */
.state-card {
  padding: 20px 18px;
  border-radius: 5px;
  border: 1px solid var(--c-line);
  background: #ffffff;
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.state-card.is-clean {
  border-color: #b6dfc7;
  background: #f6fbf8;
}
.state-card.is-incomplete-run {
  border-color: #cbd2dc;
  background: #f8fafc;
}
.state-actions {
  margin-top: 4px;
}

/* Pending Issue Cards */
.pending-section {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.issue-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.issue-card {
  border: 1px solid var(--c-line);
  border-radius: 5px;
  background: #ffffff;
  padding: 14px 16px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.issue-card-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 10px;
}

.issue-head-main {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  min-width: 0;
}

.issue-locator-meta {
  display: inline-flex;
  align-items: baseline;
  gap: 6px;
  flex-wrap: wrap;
  min-width: 0;
  color: var(--c-muted);
}

.issue-code {
  font-size: 12px;
  color: var(--c-muted);
  white-space: nowrap;
}

.issue-title {
  font-size: 12.5px;
  font-weight: 500;
  line-height: 1.45;
  color: var(--c-muted);
  overflow-wrap: anywhere;
}

.finding-reason {
  font-size: 14px;
  font-weight: 500;
  line-height: 1.62;
  color: var(--c-ink);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  word-break: break-word;
}

.finding-suggestion-block {
  padding: 9px 12px;
  background: #f8fafc;
  border-left: 3px solid var(--c-blue);
  border-radius: 0 4px 4px 0;
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.finding-suggestion-block.is-compact {
  padding: 7px 10px;
}

.suggestion-label {
  font-size: 11.5px;
  font-weight: 600;
  color: var(--c-blue);
  line-height: 1.3;
}

.finding-suggestion {
  font-size: 13px;
  line-height: 1.58;
  color: var(--c-ink);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  word-break: break-word;
}

.item-control-row {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 2px;
}

/* On-Demand Disclosures Inside Issue Card */
.issue-disclosures {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 12px;
}
.issue-disclosure[open] {
  flex-basis: 100%;
  min-width: 0;
  border: 1px solid var(--c-line);
  border-radius: 4px;
}

.issue-disclosure-summary {
  list-style: none;
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 7px 10px;
  font-size: 12.5px;
  font-weight: 550;
  color: var(--c-muted);
  cursor: pointer;
  user-select: none;
}
.issue-disclosure-summary::-webkit-details-marker {
  display: none;
}
.issue-disclosure-summary:hover {
  color: var(--c-blue);
  background: #f4f7fa;
}

details[open] > summary > .disclosure-chevron {
  transform: rotate(90deg);
}

.issue-disclosure-body {
  padding: 10px 12px 12px;
  border-top: 1px solid #edf1f4;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

/* Evidence File Rows */
.ev-bucket-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 12px;
  font-weight: 600;
  color: var(--c-ink);
}
.ev-bucket-head.is-contract {
  margin-top: 4px;
  color: #3b4f68;
}

.ev-file-row {
  border: 1px solid var(--c-line);
  border-radius: 4px;
  background: #ffffff;
}
.ev-file-row.is-contract-row {
  background: #fafbfd;
}

.ev-file-summary {
  list-style: none;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 7px 10px;
  font-size: 12.5px;
  cursor: pointer;
  user-select: none;
}
.ev-file-summary::-webkit-details-marker {
  display: none;
}
.ev-file-summary:hover {
  background: #f5f8fb;
}

.ev-file-name {
  flex: 1;
  min-width: 0;
  font-weight: 560;
  color: var(--c-ink);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.ev-jump-btn {
  font-size: 12px;
  margin-left: 6px;
  flex: none;
}

.ev-file-body {
  padding: 8px 10px 10px;
  border-top: 1px solid #edf1f4;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.ev-citation-card {
  padding: 8px 10px;
  border: 1px solid #e7ecf0;
  border-radius: 4px;
  background: #fafbfc;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.ev-citation-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.ev-locator {
  font-size: 12px;
  color: var(--c-muted);
}

.verbatim-quote {
  margin: 0;
  padding: 6px 10px;
  border-left: 2px solid #cbd5e1;
  background: #ffffff;
  font-size: 12.5px;
  line-height: 1.55;
  color: var(--c-ink);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

/* Dedicated Incomplete Section (Distinct Neutral Slate Tone) */
.incomplete-section {
  border: 1px solid #cbd2dc;
  border-radius: 5px;
  background: #f8fafc;
  padding: 12px 14px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.incomplete-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}

.incomplete-lead {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  min-width: 0;
}

.incomplete-desc {
  font-size: 13px;
  color: #334155;
  line-height: 1.5;
}

.incomplete-system-notice {
  font-size: 12.5px;
  line-height: 1.55;
  color: #1e3a5f;
  background: #eff5fb;
  border: 1px solid #cddded;
  border-radius: 4px;
  padding: 7px 10px;
}

.incomplete-category-bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 8px;
  font-size: 12px;
}

.incomplete-category-label {
  color: var(--c-muted);
  font-weight: 550;
}

.failure-cat-chip {
  padding: 1px 7px;
  line-height: 18px;
}

.failure-category-guide {
  margin-top: 8px;
  padding: 7px 10px;
  border-radius: 4px;
  background: #f1f5f9;
  border: 1px solid #dfe5ec;
  display: flex;
  flex-wrap: wrap;
  gap: 4px 14px;
  font-size: 11.5px;
  line-height: 1.5;
  color: var(--c-muted);
}
.failure-guide-item strong {
  color: var(--c-ink);
  font-weight: 600;
}

.incomplete-item-cat-note {
  font-size: 12px;
  line-height: 1.48;
  color: #475569;
}
.incomplete-item-cat-note.is-material {
  color: #854d0e;
}

.diag-tag.is-section-error {
  background: #f1f5f9;
  color: #334155;
  border: 1px solid #d5dde7;
}

.incomplete-disclosure {
  border-top: 1px solid #e2e8f0;
  padding-top: 8px;
}

.incomplete-summary {
  list-style: none;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12.5px;
  font-weight: 550;
  color: var(--c-blue);
  cursor: pointer;
  user-select: none;
}
.incomplete-summary::-webkit-details-marker {
  display: none;
}

.incomplete-list {
  margin: 8px 0 0;
  padding: 0;
  list-style: none;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.incomplete-item {
  padding: 8px 10px;
  background: #ffffff;
  border: 1px solid #dfe5ec;
  border-radius: 4px;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.incomplete-item-head {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  font-size: 13px;
}

.diag-tag {
  font-size: 11px;
  padding: 1px 6px;
  border-radius: 3px;
  background: #eef1f4;
  color: #475569;
}

.incomplete-item-reason {
  font-size: 12.5px;
  line-height: 1.5;
  color: var(--c-muted);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

/* Collapsed Passed & Not-Applicable Section */
.collapsed-passed-section {
  border: 1px solid var(--c-line);
  border-radius: 5px;
  background: #ffffff;
}

.collapsed-passed-summary {
  list-style: none;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 11px 14px;
  font-size: 13px;
  font-weight: 600;
  color: var(--c-ink);
  cursor: pointer;
  user-select: none;
}
.collapsed-passed-summary::-webkit-details-marker {
  display: none;
}
.collapsed-passed-summary:hover {
  background: #f8fafc;
}

.collapsed-hint {
  font-size: 12px;
  font-weight: 400;
  margin-left: auto;
}

.collapsed-list {
  border-top: 1px solid var(--c-line);
  display: flex;
  flex-direction: column;
}

.collapsed-row {
  padding: 10px 14px;
  border-bottom: 1px solid #edf1f4;
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.collapsed-row:last-child {
  border-bottom: 0;
}

.collapsed-row-main {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.collapsed-title {
  font-size: 12.5px;
  font-weight: 500;
  color: var(--c-muted);
}

.collapsed-reason {
  font-size: 13px;
  line-height: 1.58;
  color: var(--c-ink);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  word-break: break-word;
}

.collapsed-row-controls {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 12px;
}

.collapsed-detail-disclosure {
  margin-left: 0;
}
.collapsed-detail-disclosure[open] {
  flex-basis: 100%;
  min-width: 0;
}

.collapsed-detail-summary {
  list-style: none;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 12px;
  color: var(--c-muted);
  cursor: pointer;
  user-select: none;
}
.collapsed-detail-summary::-webkit-details-marker {
  display: none;
}
.collapsed-detail-summary:hover {
  color: var(--c-blue);
}

.collapsed-detail-body {
  margin-top: 6px;
  padding: 8px 10px;
  background: #f8fafc;
  border-radius: 4px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.collapsed-citations {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.collapsed-ev-file {
  display: flex;
  flex-direction: column;
  gap: 4px;
  font-size: 12px;
}

.collapsed-ev-head {
  display: flex;
  align-items: center;
  gap: 6px;
}

.collapsed-ev-name {
  font-weight: 550;
  color: var(--c-ink);
}

.collapsed-ev-links {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
  padding-left: 36px;
}
</style>
