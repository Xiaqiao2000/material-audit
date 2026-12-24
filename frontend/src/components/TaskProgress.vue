<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { TaskProgressInfo } from '@/api/types'
import { resolveClockOffset, useSecondClock } from '@/composables/useSecondClock'
import {
  auditStageLabel,
  formatCrossMaterialStateLabel,
  formatLocalReadingNote,
  formatSourceCoverageText,
  hasPointReview,
  hasValidGroupCount,
  hasVisibleSynthesisSteps,
  isCrossMaterialBlocking,
  isSynthesisStepsLocallyFullButIncomplete,
  pointReviewComplete,
  pointReviewCounts,
  pointReviewMethodSplit,
  pointReviewSynthesisStepSummary,
  pointReviewSynthesisSteps,
  resolveCrossMaterialState,
  reviewUnitKind,
} from '@/utils/auditCoverage'
import { formatDateTime } from '@/utils/format'
import { selectionIssue } from '@/utils/readability'
import { formatSharedEvidenceSummary } from '@/utils/sharedEvidence'

const props = defineProps<{
  task?: TaskProgressInfo | null
  kind?: string
  materialId?: string
  fileName?: string
  compact?: boolean
  disconnected?: boolean
}>()

// The worker can move on to the next file in the same upload. Don't copy its
// page, model activity or timestamps onto another material's waiting row.
const kind = computed(() => props.kind || props.task?.type || '')
const parsing = computed(() => ['upload', 'reparse'].includes(kind.value))
const batch = computed(() => ['audit', 'reaudit', 'retry'].includes(kind.value))
const scan = computed(() => {
  const p = props.task?.parse_progress
  return !props.materialId || p?.material_id === props.materialId ? p : undefined
})
const queued = computed(() => props.task?.status === 'queued' || (props.materialId && !scan.value &&
  props.task?.files?.some(f => f.material_id === props.materialId && f.status === 'queued')))
const stages: Record<string, string> = {
  table_mapping: '核对表格结构与列含义', table_evidence: '逐项核对评分佐证', table_synthesis: '综合评分证据', table_review: '汇总计分结果',
  loading: '装载材料', extracting: '结构化提取', reading: 'AI 逐段核验事实', mandatory: '通用强制校验',
  verifying: 'AI 逐条比对原文', synthesizing: 'AI 跨材料综合', report: '生成审核报告', comparing: '比对合同条款', reviewing: '分段审核文档',
}
const title = computed(() => {
  if (!props.task) return '正在获取进度'
  if (queued.value) return parsing.value ? '排队中，等待解析' : '排队中'
  if (parsing.value) {
    const p = scan.value
    if (p?.stage === 'saving') return '正在保存识读结果'
    if (p?.page) return (props.compact ? '识读第 ' : '正在识读第 ') + p.page + (p.pages ? ' / ' + p.pages : '') + ' 页'
    return p?.stage === 'extracting' ? '正在提取文字和页面' : '正在准备解析'
  }
  const task = props.task
  if (task.fast_full_text && task.stage === 'verifying') return '历史初筛 · 区间分类'
  if (task.reconcile_disagreements && task.stage === 'verifying') return 'AI 综合复核分歧项'
  if (batch.value && task.stage === 'verifying' && task.rule_review_state === 'legacy') return '旧版摘要核验'
  if (!batch.value && task.total && task.done === task.total) return kind.value === 'doc_review' ? '生成文档审核报告' : '汇总合同规则'
  return auditStageLabel(task) || stages[task.stage || ''] || (task.stage !== 'queued' && task.stage_label) || '正在准备材料'
})
const counts = computed(() => {
  const task = props.task
  if (parsing.value) {
    const p = scan.value
    return { done: p?.processed_scans ?? 0, total: p?.scan_pages ?? 0, unit: p?.scan_pages === p?.pages ? '页' : '个扫描页' }
  }
  if (kind.value === 'contract_rules' || kind.value === 'doc_review') {
    return { done: task?.done ?? 0, total: task?.total ?? 0, unit: kind.value === 'contract_rules' ? '组正文' : '段正文' }
  }
  return { done: task?.done_points ?? 0, total: task?.total_points ?? 0, unit: '审核点' }
})
const methodSplit = computed(() => pointReviewMethodSplit(props.task))
const localReadingNote = computed(() => formatLocalReadingNote(props.task?.local_units))
const synthesisSteps = computed(() => pointReviewSynthesisSteps(props.task))
const showSynthesisSteps = computed(() => hasVisibleSynthesisSteps(synthesisSteps.value))
const isSynthesisRunning = computed(() =>
  props.task?.status === 'running'
  || props.task?.status === 'queued'
  || props.task?.synthesis_state === 'running',
)
const synthesisStepsLocallyFull = computed(() =>
  isSynthesisStepsLocallyFullButIncomplete(synthesisSteps.value, props.task),
)
const synthesisStepText = computed(() =>
  pointReviewSynthesisStepSummary(synthesisSteps.value, {
    totalPoints: props.task?.total_points,
    isRunning: isSynthesisRunning.value,
    compact: props.compact,
  }),
)
const synthesisStepTitle = computed(() =>
  pointReviewSynthesisStepSummary(synthesisSteps.value, {
    totalPoints: props.task?.total_points,
    isRunning: isSynthesisRunning.value,
    compact: false,
  }),
)
const sharedEvidenceEligible = computed(() => {
  const task = props.task
  if (!batch.value || !task || queued.value) return false
  if (task.fast_full_text || task.rule_review_state === 'screening' || task.coverage_state === 'screening') return false
  if (task.coverage_state === 'legacy' || task.rule_review_state === 'legacy') return false
  return true
})
const sharedEvidenceText = computed(() =>
  sharedEvidenceEligible.value
    ? formatSharedEvidenceSummary(props.task?.shared_evidence, { compact: props.compact })
    : '',
)
const sharedEvidenceTitle = computed(() =>
  sharedEvidenceEligible.value
    ? formatSharedEvidenceSummary(props.task?.shared_evidence, { compact: false })
    : '',
)
const sourceCoverageText = computed(() =>
  batch.value && props.task && props.task.coverage_state !== 'legacy' && props.task.total_files
    ? formatSourceCoverageText(props.task)
    : '',
)
const crossMaterialProgressText = computed(() => {
  const task = props.task
  if (!batch.value || !task || task.fast_full_text || task.coverage_state === 'legacy') return ''
  const state = resolveCrossMaterialState(task)
  const label = formatCrossMaterialStateLabel(state)
  const cm = task.cross_material
  const hasPairs = cm
    && typeof cm.total_pairs === 'number' && Number.isInteger(cm.total_pairs) && cm.total_pairs > 0
    && typeof cm.compared_pairs === 'number' && Number.isInteger(cm.compared_pairs) && cm.compared_pairs >= 0
  if (!label && !hasPairs) return ''
  const parts: string[] = []
  if (label) parts.push(label)
  if (hasPairs) parts.push(`配对 ${cm.compared_pairs} / ${cm.total_pairs}`)
  return parts.join(' · ')
})
const percent = computed(() => {
  const { done, total } = counts.value
  if (queued.value || props.task?.checkbox_state === 'legacy') return undefined
  if (batch.value) {
    const task = props.task
    if (!task || task.fast_full_text || task.rule_review_state === 'screening') return undefined
    if (task.coverage_state === 'legacy' || task.rule_review_state === 'legacy' || task.percent == null) return undefined
    if ((!task.coverage_state || !task.rule_review_state) && task.status !== 'running') return undefined
    const complete = !selectionIssue(task) && !isCrossMaterialBlocking(task) && task.table_state !== 'pending' && task.table_state !== 'running' && task.status === 'completed' && task.coverage_state === 'complete'
      && reviewUnitKind(task) !== 'unknown'
      && (reviewUnitKind(task) !== 'group' || pointReviewComplete(task))
      && (!hasPointReview(task) || pointReviewComplete(task))
      && (!task.synthesis_state || task.synthesis_state === 'complete')
      && (task.synthesized_points == null || (total > 0 && task.synthesized_points >= total))
      && task.rule_review_state === 'complete' && total > 0 && done === total
      && (task.total_segments ?? 0) > 0 && task.reviewed_segments === task.total_segments
      && (task.total_files ?? 0) > 0 && task.reviewed_files === task.total_files
    return Math.max(0, Math.min(complete ? 100 : 99, task.percent))
  }
  if (!total) return undefined
  const value = props.task?.percent ?? Math.floor(100 * done / total)
  const complete = props.task?.status === 'completed' && !selectionIssue(props.task) && !scan.value?.review_scans
    && props.task.table_state !== 'pending' && props.task.table_state !== 'running' && done === total
  return Math.max(0, Math.min(complete ? 100 : 99, value))
})
const updated = computed(() => {
  if (queued.value) return props.task?.created_at
  const times = [scan.value?.updated_at, props.task?.model_updated_at, props.task?.updated_at]
  return times.reduce((latest, t) => t && (!latest || Date.parse(t) > Date.parse(latest)) ? t : latest, undefined)
})
const clockNow = useSecondClock()
const offset = ref(0)
watch(() => props.task?.server_time, value => {
  offset.value = resolveClockOffset(value, offset.value)
}, { immediate: true })
const now = computed(() => clockNow.value + offset.value)
function elapsed(start?: string) {
  if (!start) return ''
  const startMs = Date.parse(start)
  if (!Number.isFinite(startMs)) return ''
  const seconds = Math.max(0, Math.floor((now.value - startMs) / 1000))
  if (!Number.isFinite(seconds)) return ''
  return seconds >= 60 ? Math.floor(seconds / 60) + ' 分 ' + seconds % 60 + ' 秒' : seconds + ' 秒'
}
const waitText = computed(() => {
  if (props.disconnected) return '进度暂未同步，正在重连'
  if (queued.value) return ''
  const task = props.task
  if (task?.model_running) return '等待模型返回 ' + elapsed(task.model_since) +
    (task.model_running > 1 ? '（' + task.model_running + ' 个请求）' : '')
  if (task?.model_waiting) return '等待可用模型资源'
  if (scan.value?.stage === 'ocr') return '等待文字识读 ' + elapsed(updated.value)
  if (scan.value?.stage === 'vision') return '等待模型识读扫描页'
  return ''
})
</script>

<template>
  <div class="task-progress" :class="{ compact }" data-task-progress>
    <div class="progress-heading">
      <strong>{{ title }}</strong>
      <span v-if="scan?.file_name && scan.file_name !== fileName" class="progress-file" :title="scan.file_name">{{ scan.file_name }}</span>
      <b v-if="percent !== undefined">{{ percent }}%</b>
      <slot />
    </div>
    <progress v-if="!(queued && materialId)"
      :value="parsing && counts.total ? (counts.done < counts.total || percent === 100 ? counts.done : undefined) : percent"
      :max="parsing && counts.total ? counts.total : 100" :aria-label="title" />
    <div v-if="task?.stage?.startsWith('table_') && task.table_total" class="progress-count">
      {{ task.table_done || 0 }} / {{ task.table_total }} {{ task.stage === 'table_review' ? '项' : '批' }}
    </div>
    <div v-if="task?.table_state === 'pending'" class="progress-count">表格待核，请核对原表、合并范围和计分规则。</div>
    <div v-if="selectionIssue(task)" class="progress-count" data-checkbox-task>{{ selectionIssue(task) }}，请核对原件。</div>
    <div v-if="sourceCoverageText" class="progress-count tabular-nums">
      {{ sourceCoverageText }}
    </div>
    <div v-if="crossMaterialProgressText" class="progress-count tabular-nums" data-cross-material-progress>
      {{ crossMaterialProgressText }}
    </div>
    <div v-if="batch && localReadingNote" class="progress-count tabular-nums" data-task-local-units>{{ localReadingNote }}</div>
    <div v-if="task && hasPointReview(task)" class="progress-count tabular-nums" data-strict-counts>
      {{ pointReviewCounts(task) }}<template v-if="reviewUnitKind(task) === 'group' && hasValidGroupCount(task.total_groups)"> · 每点 {{ task.total_groups }} 个证据组</template><template v-else-if="reviewUnitKind(task) === 'group' && ((task.total_pairs ?? 0) > 0 || task.total_groups != null)"> · 证据组数待统计</template><template v-else-if="reviewUnitKind(task) === 'unknown'"> · 核验粒度未识别</template><template v-if="methodSplit"> · <span data-task-method-split>{{ methodSplit }}</span></template>
    </div>
    <div v-else-if="counts.total || (counts.done && kind === 'contract_rules')" class="progress-count">
      {{ kind === 'contract_rules' ? '已比对' : '已处理' }} {{ counts.done }} / {{ counts.total || '待确定' }} {{ counts.unit }}<span v-if="scan?.review_scans">，其中 {{ scan.review_scans }} 页待复核</span>
    </div>
    <div v-if="task && !hasPointReview(task) && reviewUnitKind(task) === 'unknown'" class="progress-count">
      核验粒度未识别，请结合原文核对。
    </div>
    <div
      v-if="task && !parsing && showSynthesisSteps"
      class="progress-count tabular-nums synthesis-steps"
      data-synthesis-steps
      :data-synthesis-steps-done="synthesisSteps.done ?? ''"
      :data-synthesis-steps-total="synthesisSteps.total ?? ''"
      :data-synthesis-planned-points="synthesisSteps.plannedPoints ?? ''"
      :data-synthesis-locally-full="synthesisStepsLocallyFull ? 'true' : 'false'"
      :title="synthesisStepTitle"
    >
      <span>{{ synthesisStepText }}</span><template v-if="compact"> · 步骤可增长，非最终结论</template><span v-if="synthesisStepsLocallyFull" class="synthesis-steps-note">（当前已规划步骤已走完，仍有规则未出最终结论）</span>
    </div>
    <div
      v-if="sharedEvidenceText"
      class="progress-count tabular-nums shared-evidence"
      data-shared-evidence
      :title="sharedEvidenceTitle"
    >
      {{ sharedEvidenceText }}
    </div>
    <div v-if="batch && task?.stage === 'verifying' && !task.fast_full_text && !hasPointReview(task) && !task.reconcile_disagreements && task.checked_batches != null"
      class="progress-count tabular-nums" data-checked-batches>
      原文比对已校验 {{ task.checked_batches }} 批（含复用）
    </div>
    <div class="progress-meta">
      <span v-if="task?.created_at">已用 {{ elapsed(task.created_at) }}</span>
      <span v-if="waitText" :class="{ interrupted: disconnected }">{{ waitText }}</span>
      <span v-if="task?.model_retries && !queued">模型累计重试 {{ task.model_retries }} 次</span>
      <span v-if="updated" :title="formatDateTime(updated)">{{ queued ? '提交' : '最近进展' }} {{ formatDateTime(updated).slice(-8) }}</span>
    </div>
  </div>
</template>

<style scoped>
.task-progress {
  display: grid;
  width: 100%;
  min-width: 0;
  box-sizing: border-box;
  gap: 6px;
  padding: 12px 14px;
  border-radius: var(--radius-sm, 4px);
  background: var(--brand-primary-soft, #ebf0fa);
  font-size: 13px;
  line-height: 1.45;
  color: var(--brand-primary, #284b9a);
  font-variant-numeric: tabular-nums;
  white-space: normal;
}
.compact { background: none; padding: 3px 0; font-size: 12px; gap: 3px; }
.progress-count { min-width: 0; overflow-wrap: anywhere; }
.synthesis-steps-note { color: var(--el-color-warning-dark-2, #985a10); font-weight: 500; }
.progress-heading, .progress-meta { display: flex; flex-wrap: wrap; gap: 2px 12px; align-items: center; min-width: 0; }
.progress-file { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; }
.progress-meta, .progress-file { color: var(--text-muted, #646973); }
.interrupted { color: var(--el-color-warning-dark-2, #985a10); }
progress { appearance: none; width: 100%; height: 5px; overflow: hidden; border: 0; border-radius: 3px; background: var(--brand-primary-border, #c4d2eb); }
progress::-webkit-progress-bar { background: transparent; }
progress::-webkit-progress-value { background: var(--brand-primary, #284b9a); }
progress::-moz-progress-bar { background: var(--brand-primary, #284b9a); }
.progress-heading strong { flex: 1; min-width: fit-content; }
.progress-heading b { font-size: 14px; }
.progress-file { max-width: 100%; }
progress:indeterminate { background: linear-gradient(90deg, #c4d2eb 20%, var(--brand-primary, #284b9a), #c4d2eb 80%); background-size: 200% 100%; animation: working 2s linear infinite; }
progress:indeterminate::-webkit-progress-bar { background: transparent; }
@keyframes working { to { background-position: -200% 0; } }
@media (prefers-reduced-motion: reduce) { progress:indeterminate { animation: none; } }
</style>
