<script setup lang="ts">
import { computed, ref } from 'vue'
import { ArrowDown, ArrowRight, Search } from '@element-plus/icons-vue'
import type { AuditCoverage, AuditSnapshotFileRef, TableReview } from '@/api/types'
import { isArithmeticScoreMode } from '@/utils/tableReview'
import {
  fileCoverageNote,
  formatLocalReadingNote,
  formatSourceCoverageText,
  fullTextAction,
  hasSourceGap,
  hasValidGroupCount,
  hasVisibleSynthesisSteps,
  isCrossMaterialBlocking,
  isSynthesisStepsLocallyFullButIncomplete,
  pointReviewComplete,
  pointReviewCounts,
  pointReviewMethodSplit,
  pointReviewScopeNote,
  pointReviewSynthesisStepSummary,
  pointReviewSynthesisSteps,
  reviewLabel,
  reviewUnitKind,
  summaryOnly,
} from '@/utils/auditCoverage'
import type { SynthesisStepFields } from '@/utils/synthesisSteps'
import { DEFAULT_LIST_PAGE_SIZE, useListPage } from '@/utils/listPagination'
import AuditCoverageTracks from './AuditCoverageTracks.vue'
import ListPagination from './ListPagination.vue'
import { isWordDocument, selectionIssue, selectionNote } from '@/utils/readability'
import { formatSharedEvidenceSummary } from '@/utils/sharedEvidence'

const props = defineProps<{
  coverage?: AuditCoverage
  snapshots: AuditSnapshotFileRef[]
  retrying: boolean
  canResume: boolean
  unfinished: boolean
  fastReview?: boolean
  perPointReview?: boolean
  hasPendingTables?: boolean
  tableReview?: TableReview
  synthesisSteps?: SynthesisStepFields | null
}>()
defineEmits<{
  (e: 'resume'): void
  (e: 'open-snapshot', snapshot: AuditSnapshotFileRef): void
}>()

const legacy = computed(() => !props.coverage || props.coverage.state === 'legacy')
const rules = computed(() => props.coverage?.rule_review)
const unitKind = computed(() => reviewUnitKind(rules.value))
const scopeNote = computed(() => pointReviewScopeNote(rules.value))
const methodSplit = computed(() => pointReviewMethodSplit(rules.value))
const localReadingNote = computed(() => formatLocalReadingNote(props.coverage?.local_units))
const oldSummary = computed(() => summaryOnly(props.coverage?.state, rules.value?.state))
const sharedEvidenceNote = computed(() =>
  legacy.value || oldSummary.value || props.fastReview || props.coverage?.state === 'screening' || rules.value?.state === 'screening' || rules.value?.state === 'legacy'
    ? ''
    : formatSharedEvidenceSummary(rules.value?.shared_evidence),
)
const sourceGap = computed(() => hasSourceGap(props.coverage))
const crossBlocking = computed(() => isCrossMaterialBlocking(props.coverage))
const sourceCoverageText = computed(() =>
  props.coverage?.total_segments != null
    ? formatSourceCoverageText(props.coverage, { fastReview: props.fastReview })
    : '',
)
const synthesisIncomplete = computed(() =>
  (rules.value?.synthesis_state != null && rules.value.synthesis_state !== 'complete')
  || (rules.value?.synthesized_points != null
    && (rules.value?.total_points ?? 0) > 0
    && rules.value.synthesized_points < (rules.value?.total_points ?? 0)),
)
const complete = computed(() => !sourceGap.value && !crossBlocking.value && !props.hasPendingTables && props.coverage?.table_state !== 'pending' && props.coverage?.table_state !== 'running' && !selectionIssue(props.coverage) && !props.fastReview && props.coverage?.state === 'complete' && rules.value?.state === 'complete'
  && !synthesisIncomplete.value
  && unitKind.value !== 'unknown'
  && (unitKind.value !== 'group' || pointReviewComplete(rules.value))
  && (!props.perPointReview || pointReviewComplete(rules.value)))
const synthesisSteps = computed(() => pointReviewSynthesisSteps(props.synthesisSteps, rules.value))
const showSynthesisSteps = computed(() => !props.fastReview && hasVisibleSynthesisSteps(synthesisSteps.value))
const synthesisRunning = computed(() =>
  props.coverage?.state === 'running'
  || rules.value?.state === 'running'
  || rules.value?.synthesis_state === 'running',
)
const synthesisStepsLocallyFull = computed(() =>
  isSynthesisStepsLocallyFullButIncomplete(synthesisSteps.value, rules.value, {
    unfinished: props.unfinished || !complete.value,
  }),
)
const synthesisStepText = computed(() =>
  pointReviewSynthesisStepSummary(synthesisSteps.value, {
    totalPoints: rules.value?.total_points,
    isRunning: synthesisRunning.value,
  }),
)
const counts = computed(() => {
  const review = rules.value
  if (legacy.value || oldSummary.value || review?.total_points == null ||
    review.completed_points == null || review.local_points == null) return null
  const { total_points: total, completed_points: completed, local_points: local, total_units: units } = review
  const model = review.local_pairs == null ? completed : completed - local
  return { total, model, local, units, pending: total - model - local }
})
const expanded = ref(props.coverage?.state === 'incomplete' || sourceGap.value)
const query = ref('')
const pendingOnly = ref(false)
const files = computed(() => props.coverage?.files ?? [])
const wordOnlyCheckboxPending = computed(() => {
  const pending = files.value.filter(file => Boolean(selectionIssue(file)))
  return pending.length > 0 && pending.every(file => isWordDocument(file))
})
const needsManual = computed(() => files.value.some(file => file.status === 'manual'))
const snapshotsById = computed(() => new Map(props.snapshots.map(item =>
  [item.snapshot_file_id || item.id || item.material_id, item])))
const page = useListPage(() => {
  const term = query.value.trim().toLowerCase()
  return files.value.filter(file => (!pendingOnly.value || file.status !== 'complete')
    && (!term || file.name.toLowerCase().includes(term)))
}, [query, pendingOnly])
const fileLabels = { pending: '待核验', complete: '已逐段核验', incomplete: '未核完', manual: '需人工复核' }
</script>

<template>
  <section class="coverage" data-audit-coverage :class="{ limited: !complete || unfinished }"
    aria-label="全文核验范围">
    <div class="coverage-head">
      <strong v-if="fastReview">{{ unfinished ? '初筛未完成' : '初筛结束 · 未逐片核验' }}</strong>
      <strong v-else-if="sourceGap">原文核验未完成</strong>
      <strong v-else-if="(coverage?.table_state === 'pending' || hasPendingTables) && coverage?.total_segments && coverage.reviewed_segments === coverage.total_segments">表格核验待补充</strong>
      <strong v-else-if="perPointReview">{{ complete && !unfinished ? '核验完成' : '核验未完成' }}</strong>
      <strong v-else-if="unitKind === 'unknown' || (unitKind === 'group' && !complete)">核验未完成</strong>
      <strong v-else-if="complete && unfinished">审核点未全部完成</strong>
      <strong v-else-if="complete && counts?.total && counts.local === counts.total">审核点均由本地判定</strong>
      <strong v-else>{{ reviewLabel(coverage?.state, rules?.state) }}</strong>
      <span v-if="legacy">历史报告未记录每段的核验结果，无法确认模型审阅了哪些内容。</span>
      <span v-else-if="sourceCoverageText" class="tabular-nums">
        {{ sourceCoverageText }}
      </span>
      <span v-else>任务在生成分段统计前结束，尚无可查验的全文记录。</span>
      <div class="actions">
        <el-button v-if="!legacy && files.length" size="small" text type="primary"
          :aria-expanded="expanded" :icon="expanded ? ArrowDown : ArrowRight"
          @click="expanded = !expanded">{{ expanded ? '收起明细' : '查看逐份明细' }}</el-button>
        <el-button v-if="canResume" data-resume-full-text type="primary" size="small"
          :loading="retrying" @click="$emit('resume')">{{ (coverage?.table_state === 'pending' || hasPendingTables) ? '补审表格与全文' : fullTextAction(coverage?.state, rules?.state) }}</el-button>
      </div>
    </div>
    <p v-if="coverage?.table_state === 'pending' || hasPendingTables" class="alert">表格核验未完成，请查看下方待核原因。{{ isArithmeticScoreMode(tableReview) ? '请核对原表的分值、档位与公式。' : '仅核对可读文字不能证明分值和佐证完整。' }}</p>
    <p v-if="fastReview">覆盖段数只表示初筛范围。快照中的分类含区间展开结果，不能计为独立逐片回执。</p>
    <p v-else-if="perPointReview && rules" data-strict-counts class="rule-counts tabular-nums">
      <span>{{ pointReviewCounts(rules) }}</span>
      <span v-if="methodSplit" data-rule-review-split>{{ methodSplit }}</span>
      <span v-if="scopeNote">{{ scopeNote }}</span>
      <span>待核和缺项也是有效结论。请结合原文核实判断。</span>
    </p>
    <p v-else-if="oldSummary" data-summary-only>
      <template v-if="(coverage?.reviewed_segments ?? 0) < (coverage?.total_segments ?? 0)">
        这份报告还有未核验段落，尚未进入逐条比对。发起逐条原文比对后，系统会先补审缺失段落，再核对全部审核点。
      </template>
      <template v-else>旧版仅使用逐段摘要和检索到的部分原文核对审核点，未记录每条规则与全部原文的比对结果。</template>
    </p>
    <p v-else-if="counts" data-rule-review class="rule-counts tabular-nums">
      <span>共 {{ counts.total }} 个审核点</span>
      <span>{{ unitKind === 'unit' ? '模型已逐片比对' : '模型已完成比对' }} {{ counts.model }} 个</span>
      <span>本地判定 {{ counts.local }} 个</span>
      <span v-if="methodSplit" data-rule-review-split>{{ methodSplit }}</span>
      <span v-if="counts.pending > 0" class="alert">未完成 {{ counts.pending }} 个</span>
      <span v-if="unitKind === 'unit' && counts.units && counts.total > counts.local">
        每个模型审核点需核对全部 {{ counts.units }} 个原文切片
      </span>
      <span v-else-if="unitKind === 'group' && hasValidGroupCount(rules?.total_groups) && counts.total > counts.local">
        每个模型审核点需核对全部 {{ rules?.total_groups }} 个证据组<template v-if="counts.units">（覆盖 {{ counts.units }} 个原文切片）</template>
      </span>
      <span v-else-if="unitKind === 'group' && counts.total > counts.local">证据组数待统计</span>
    </p>
    <p
      v-if="showSynthesisSteps"
      class="synthesis-steps tabular-nums"
      :class="{ alert: synthesisStepsLocallyFull }"
      data-coverage-synthesis-steps
      :data-synthesis-steps-done="synthesisSteps.done ?? ''"
      :data-synthesis-steps-total="synthesisSteps.total ?? ''"
      :data-synthesis-planned-points="synthesisSteps.plannedPoints ?? ''"
      :data-synthesis-locally-full="synthesisStepsLocallyFull ? 'true' : 'false'"
    >
      {{ synthesisStepText }}<template v-if="synthesisStepsLocallyFull">（当前已规划步骤已走完，但尚有规则未形成最终结论，不可视为已完成或无问题）</template>
    </p>
    <AuditCoverageTracks
      v-if="!legacy && !fastReview && !oldSummary"
      :coverage="coverage"
      :synthesis-steps="props.synthesisSteps"
      :fast-review="fastReview"
      :unfinished="unfinished"
      :snapshots="snapshots"
      @open-snapshot="$emit('open-snapshot', $event)"
    />
    <p v-if="localReadingNote" class="muted tabular-nums" data-coverage-local-units>{{ localReadingNote }}</p>
    <p v-if="sharedEvidenceNote" class="muted shared-evidence tabular-nums" data-coverage-shared-evidence>{{ sharedEvidenceNote }}</p>
    <p v-if="!fastReview && unitKind === 'unknown'" class="alert" data-unknown-review-unit>
      当前核验粒度未识别，尚未通过完成门槛，请结合原文核对审核结论。
    </p>
    <p v-if="selectionIssue(coverage)" class="alert" data-checkbox-warning>
      <template v-if="wordOnlyCheckboxPending">
        {{ selectionIssue(coverage) }}。补审沿用原快照。请到<router-link to="/materials">资料管理</router-link>对照原件核对 Word 嵌入图片中的选项，必要时重新解析原件，再发起新审核。
      </template>
      <template v-else>
        {{ selectionIssue(coverage) }}。补审沿用原快照。请到<router-link to="/materials">资料管理</router-link>查看并确认扫描选项，必要时重新识读疑点或重新解析原件，再发起新审核。
      </template>
    </p>
    <p v-else-if="needsManual">
      有原件需要人工复核。补审仅使用原快照，缺失正文请先到<router-link to="/materials">资料管理</router-link>重新解析，再用最新材料审核。
    </p>
    <template v-if="expanded && !legacy && files.length">
      <div class="toolbar">
        <span>段号按快照非空正文顺序计数，压缩包分成员统计。查看快照可展开每段的{{ fastReview ? '初筛分类' : '核验记录' }}。</span>
        <el-checkbox v-model="pendingOnly" size="small">只看未核完</el-checkbox>
        <el-input v-model="query" size="small" clearable :prefix-icon="Search" placeholder="搜索文件名" aria-label="搜索全文核验文件" />
      </div>
      <div class="table-scroll" :key="[query, pendingOnly, page.page, page.size].join('-')">
        <table aria-label="逐份全文核验明细">
          <thead>
            <tr><th>材料或合同</th><th>{{ fastReview ? '已覆盖' : '已核验' }} / 总段数</th><th>{{ fastReview ? '正文覆盖状态' : '逐段核验状态与未审范围' }}</th><th>原文</th></tr>
          </thead>
          <tbody>
            <tr v-for="file in page.rows" :key="file.id" :data-coverage-file="file.id">
              <td><span class="muted">{{ file.contract ? '合同' : '材料' }}</span> {{ file.name }}</td>
              <td class="tabular-nums">{{ file.total_segments ? file.reviewed_segments + ' / ' + file.total_segments : '无可核验正文' }}</td>
              <td>
                <b :class="{ alert: file.status !== 'complete' }">{{ fastReview && file.status === 'complete' ? '已覆盖' : fileLabels[file.status] }}</b>
                <div v-if="selectionNote(file)" :class="{ alert: selectionIssue(file) }" data-checkbox-note>{{ selectionNote(file) }}</div>
                {{ fileCoverageNote(file) }}
              </td>
              <td>
                <el-button v-if="file.total_segments && snapshotsById.has(file.id)" link type="primary" size="small"
                  @click="$emit('open-snapshot', snapshotsById.get(file.id)!)">查看快照</el-button>
                <router-link v-else to="/materials">资料管理</router-link>
              </td>
            </tr>
            <tr v-if="!page.total"><td colspan="4">没有符合条件的文件</td></tr>
          </tbody>
        </table>
      </div>
      <ListPagination v-if="files.length > DEFAULT_LIST_PAGE_SIZE" v-model:page="page.page" v-model:size="page.size" :total="page.total" />
    </template>
  </section>
</template>

<style scoped>
.coverage {
  border: 1px solid var(--border-light);
  border-radius: var(--radius-md);
  background: var(--bg-surface);
  font-size: 13px;
  padding: 8px 14px;
  color: var(--text-secondary);
}
.coverage.limited { border-left: 3px solid var(--status-missing); }
.coverage-head, .actions, .toolbar, .rule-counts { display: flex; align-items: center; gap: 8px 14px; flex-wrap: wrap; }
.coverage-head strong { font-size: 14px; }
.limited strong, .alert { color: var(--status-missing); }
.actions { margin-left: auto; gap: 8px; }
.actions .el-button { margin: 0; }
a { color: var(--brand-primary); }
p { margin: 5px 0 0; }
.synthesis-steps, .shared-evidence { overflow-wrap: anywhere; }
.toolbar { margin: 8px 0; }
.toolbar span { margin-right: auto; }
.toolbar, .muted { color: var(--text-muted); font-size: 12px; }
.toolbar .el-input { width: 190px; }
.table-scroll { max-height: 230px; overflow: auto; }
table { border-collapse: collapse; width: 100%; text-align: left; table-layout: fixed; }
td, th { padding: 6px 10px; overflow-wrap: anywhere; border-bottom: 1px solid var(--border-light); vertical-align: top; }
th { position: sticky; top: 0; background: var(--table-head-bg); color: var(--text-muted); font-size: 12px; }
th:first-child { width: 30%; }
th:nth-child(2) { width: 152px; }
th:last-child { width: 88px; }
</style>
