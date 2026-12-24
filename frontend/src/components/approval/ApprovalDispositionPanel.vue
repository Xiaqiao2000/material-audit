<script setup lang="ts">
import { computed, ref, type Component } from 'vue'
import {
  ArrowRight,
  CircleCheckFilled,
  CircleCloseFilled,
  DocumentChecked,
  EditPen,
  Refresh,
  RefreshLeft,
  View,
  WarnTriangleFilled,
  WarningFilled,
} from '@element-plus/icons-vue'
import type { ApprovalDecisionItem, ApprovalSubmitAction, PriorExceptionDecisionItem } from '@/api/types'
import {
  formatApprovalStageLabel,
  formatPriorExceptionActionLabel,
  isApprovalOpen,
  type ApprovalGateEvaluation,
  type ClassifiedApprovalFiles,
  type ManagerDispositionProgress,
} from '@/utils/approval'

export type DispositionField = 'note' | 'evidence_file_id' | 'stage' | 'owner' | 'due'
type AnyDecision = ApprovalDecisionItem | PriorExceptionDecisionItem

const STAGE_SELECT_OPTIONS = [
  { value: 'pre_signature', label: '送签前初审（最终签章前临时豁免）' },
  { value: 'post_signature', label: '签章后复核（终稿阶段例外）' },
  { value: 'standard', label: '常规阶段' },
]

const NOTE_FIELD_META: Record<string, { required: boolean; label: string; placeholder: string }> = {
  close: {
    required: true,
    label: '补件核实关闭说明（必填）',
    placeholder: '请写明补交材料的核实结论（如签章页已补齐并与正文一致）',
  },
  renew: {
    required: true,
    label: '历史例外续批理由（必填）',
    placeholder: '请写明本次仍需延续例外的客观原因及风险控制措施',
  },
  verified: {
    required: true,
    label: '人工核实依据与范围说明（必填）',
    placeholder: '请说明对照原件核实的具体位置与符合依据（如附件三第 4 页扫描件已含双方签字）',
  },
  rectify: {
    required: false,
    label: '补充具体退回整改要求（可选 · 选择此项后整份报告仅可退回整改或保存草稿）',
    placeholder: '可选：写明需补充或修正的具体材料要求',
  },
  exception: {
    required: true,
    label: '未满足事项与放行理由（必填）',
    placeholder: '请说明未满足事项的具体风险评估、临时接受理由及后续跟踪要求',
  },
}

const READONLY_ITEM_META: Record<string, { label: string; notePrefix: string; chipClass: string; icon: Component }> = {
  verified: { label: '经理复核：核实通过', notePrefix: '核实意见：', chipClass: 'is-pass', icon: CircleCheckFilled },
  rectify: { label: '经理复核：要求整改', notePrefix: '整改要求：', chipClass: 'is-fail', icon: CircleCloseFilled },
  exception: { label: '经理复核：例外放行', notePrefix: '例外理由：', chipClass: 'is-missing', icon: WarningFilled },
}

const props = withDefaults(
  defineProps<{
    section: 'progress' | 'entry' | 'submitter-bar' | 'sticky-bar'
    dispositionProgress?: ManagerDispositionProgress
    entryKind?: 'prior' | 'item'
    entryId?: string
    entryTitle?: string
    required?: boolean
    unverified?: boolean
    canEditDecision?: boolean
    approvalStatus?: string
    draftDecision?: AnyDecision
    recordedDecision?: AnyDecision
    isChallenged?: boolean
    isUnsaved?: boolean
    statusMeta?: { label: string; chipClass: string }
    classifiedFiles?: ClassifiedApprovalFiles
    fileNameById?: ReadonlyMap<string, string>
    overallNote?: string
    gates?: ApprovalGateEvaluation
    primaryApproveButtonLabel?: string
    isSelfSubmittingManager?: boolean
    canWithdraw?: boolean
    actionLoading?: ApprovalSubmitAction | 'resubmit' | ''
    conflictBannerMsg?: string
  }>(),
  {
    entryKind: 'item',
    entryId: '',
    entryTitle: '',
    required: false,
    unverified: false,
    canEditDecision: false,
    approvalStatus: '',
    isChallenged: false,
    isUnsaved: false,
    overallNote: '',
    primaryApproveButtonLabel: '批准送签',
    isSelfSubmittingManager: false,
    canWithdraw: false,
    actionLoading: '',
    conflictBannerMsg: '',
  },
)

const emit = defineEmits<{
  challenge: [key: string]
  'cancel-decision': [idOrKey: string]
  'select-action': [action: string]
  'update-field': [field: DispositionField, value: string]
  'open-snapshot': [fileId?: string]
  'update:overallNote': [value: string]
  'reload-conflict': []
  withdraw: []
  'next-pending': []
  'submit-manager': [action: 'draft' | 'return' | 'approve']
}>()

const conflictBannerRef = ref<HTMLElement | null>(null)

const progressPercent = computed<number>(() => {
  const prog = props.dispositionProgress
  if (!prog || prog.totalMandatory <= 0) return 100
  return prog.completedMandatory >= prog.totalMandatory
    ? 100
    : Math.min(99, Math.round((prog.completedMandatory / prog.totalMandatory) * 100))
})

const isPrior = computed(() => props.entryKind === 'prior')
const currentAction = computed<string>(() => props.draftDecision?.action ?? '')
const recordedAction = computed<string>(() => props.recordedDecision?.action ?? '')

const actionChoices = computed<
  Array<{ value: string; label: string; tone: string; icon: Component; disabled?: boolean }>
>(() =>
  isPrior.value
    ? [
        { value: 'close', label: '核销关闭（已随本次补件核实）', tone: 'is-pass', icon: CircleCheckFilled },
        { value: 'renew', label: '例外续批（更新阶段例外）', tone: 'is-warn', icon: WarningFilled },
      ]
    : [
        { value: 'verified', label: '核实通过', tone: 'is-pass', icon: CircleCheckFilled },
        { value: 'rectify', label: '要求整改', tone: 'is-fail', icon: CircleCloseFilled },
        { value: 'exception', label: '例外放行', tone: 'is-warn', icon: WarningFilled, disabled: props.unverified },
      ],
)

const needsEvidenceFile = computed(() => currentAction.value === 'close' || currentAction.value === 'verified')
const needsStageAndOwner = computed(() => currentAction.value === 'renew' || currentAction.value === 'exception')
const noteFieldConfig = computed(() => NOTE_FIELD_META[currentAction.value] ?? NOTE_FIELD_META.exception!)
const readonlyItemMeta = computed(() => READONLY_ITEM_META[recordedAction.value] ?? READONLY_ITEM_META.exception!)

const hasPairedOwnerDueError = computed(
  () => Boolean((props.draftDecision?.owner ?? '').trim()) !== Boolean((props.draftDecision?.due ?? '').trim()),
)

function scrollToConflict(): void {
  conflictBannerRef.value?.scrollIntoView({ block: 'center', behavior: 'smooth' })
}

defineExpose({ scrollToConflict })
</script>

<template>
  <!-- 1. Real-Time Mandatory Completeness Progress & Unsaved Status Strip -->
  <section
    v-if="section === 'progress' && dispositionProgress"
    class="surface-card manager-progress-card"
    data-manager-progress-bar
    aria-label="项目经理必填复核进度"
  >
    <div class="progress-top-row">
      <div class="progress-metrics-group">
        <span class="progress-primary-stat tabular-nums">
          必审项已完成
          <strong>{{ dispositionProgress.completedMandatory }} / {{ dispositionProgress.totalMandatory }}</strong>
        </span>
        <span
          class="swiss-chip tabular-nums"
          :class="dispositionProgress.incompleteSelectedCount > 0 ? 'is-missing' : 'is-neutral'"
        >
          待补全 {{ dispositionProgress.incompleteSelectedCount }}
        </span>
        <span
          class="swiss-chip tabular-nums"
          :class="dispositionProgress.unhandledMandatoryCount > 0 ? 'is-missing' : 'is-pass'"
        >
          未处理 {{ dispositionProgress.unhandledMandatoryCount }}
        </span>
      </div>

      <div class="progress-unsaved-group">
        <span
          v-if="dispositionProgress.totalUnsavedCount > 0"
          class="swiss-chip is-missing unsaved-amber-chip tabular-nums"
          data-unsaved-status
        >
          <span class="unsaved-dot" />
          <span>有 {{ dispositionProgress.totalUnsavedCount }} 处修改未保存</span>
        </span>
        <span v-else class="swiss-chip is-neutral" data-unsaved-status>无未保存修改</span>
      </div>
    </div>

    <div
      class="swiss-progress-track"
      role="progressbar"
      :aria-valuenow="progressPercent"
      aria-valuemin="0"
      aria-valuemax="100"
    >
      <div
        class="swiss-progress-fill"
        :class="{ 'is-complete': progressPercent >= 100 }"
        :style="{ width: `${progressPercent}%` }"
      />
    </div>
  </section>

  <!-- 2. Unified Per-Entry Disposition Editor & Read-Only View (Prior Exceptions & Audit Items) -->
  <div v-else-if="section === 'entry'" class="manager-review-layer">
    <template v-if="canEditDecision">
      <div v-if="!isPrior && !required && !draftDecision && !isChallenged" class="optional-default-bar">
        <span class="optional-default-text">默认采纳 AI 初核结论（无异议）</span>
        <el-button
          size="small"
          :icon="EditPen"
          :data-challenge-item="entryId"
          @click="emit('challenge', entryId)"
        >
          主动质疑 / 登记处置
        </el-button>
      </div>

      <div v-else class="manager-disposition-block">
        <div class="disposition-head">
          <span class="disposition-label">
            {{ isPrior ? '本次历史例外核销 / 续批处置' : '项目经理复核处置' }}
            <span v-if="statusMeta" class="swiss-chip" :class="statusMeta.chipClass">{{ statusMeta.label }}</span>
            <span v-if="!isPrior && isUnsaved" class="swiss-chip is-missing">未保存</span>
          </span>

          <el-button
            v-if="!isPrior && !required"
            size="small"
            link
            type="primary"
            :data-cancel-challenge="entryId"
            @click="emit('cancel-decision', entryId)"
          >
            取消质疑（恢复默认无异议）
          </el-button>
          <el-button
            v-else-if="draftDecision"
            size="small"
            link
            type="info"
            @click="emit('cancel-decision', entryId)"
          >
            清空此项选择
          </el-button>
        </div>

        <div
          class="radio-options-row"
          role="radiogroup"
          :aria-label="isPrior ? `历史例外 ${entryTitle} 处置` : `${entryTitle} 经理复核处置`"
        >
          <button
            v-for="opt in actionChoices"
            :key="opt.value"
            type="button"
            class="action-choice-btn"
            :class="currentAction === opt.value ? `is-selected ${opt.tone}` : ''"
            :disabled="Boolean(opt.disabled)"
            :aria-disabled="opt.disabled ? true : undefined"
            :data-prior-action="isPrior ? `${entryId}:${opt.value}` : undefined"
            :data-decision-action="!isPrior ? `${entryId}:${opt.value}` : undefined"
            @click="emit('select-action', opt.value)"
          >
            <el-icon><component :is="opt.icon" /></el-icon>
            <span>{{ opt.label }}</span>
          </button>
        </div>

        <div v-if="!isPrior && unverified" class="unverified-forbid-note" data-unverified-no-exception-note>
          <el-icon><WarnTriangleFilled /></el-icon>
          <span>未核验项只能对照原件人工核验通过（绑定快照文件）或要求整改/退回重跑，不可例外放行</span>
        </div>

        <div v-if="currentAction" class="disposition-fields-grid">
          <div v-if="needsEvidenceFile" class="field-group is-full">
            <label class="req-label">
              {{ isPrior ? '绑定本次送审快照补件证据（必填）' : '绑定本次送审快照依据文件（必填）' }}
            </label>
            <div class="file-bind-row">
              <el-select
                :model-value="draftDecision?.evidence_file_id ?? ''"
                filterable
                :placeholder="isPrior ? '选择本次送审快照内的补件文件' : '选择核实所依据的快照文件'"
                class="bind-file-select"
                :data-prior-evidence-select="isPrior ? entryId : undefined"
                :data-decision-file-select="!isPrior ? entryId : undefined"
                @update:model-value="(v: string) => emit('update-field', 'evidence_file_id', v)"
              >
                <el-option-group
                  v-if="classifiedFiles?.actualFiles.length"
                  label="实际材料与合同依据（推荐作为核实依据）"
                >
                  <el-option
                    v-for="f in classifiedFiles.actualFiles"
                    :key="f.id"
                    :value="f.id"
                    :label="`${f.name}（${f.type === 'contracts' ? '合同依据' : '验收材料'}${f.archive_name ? ` · 来源包：${f.archive_name}` : ''}）`"
                  />
                </el-option-group>
                <el-option-group
                  v-if="classifiedFiles?.archiveFiles.length"
                  label="来源压缩包（原包留档）"
                >
                  <el-option
                    v-for="f in classifiedFiles.archiveFiles"
                    :key="f.id"
                    :value="f.id"
                    :label="`${f.name}（原包留档 · 仅供下载核查）`"
                  />
                </el-option-group>
              </el-select>
              <el-button
                size="small"
                :icon="View"
                :disabled="!draftDecision?.evidence_file_id"
                @click="emit('open-snapshot', draftDecision?.evidence_file_id)"
              >
                在抽屉中查看
              </el-button>
            </div>
          </div>

          <template v-if="needsStageAndOwner">
            <div class="field-group">
              <label class="req-label">{{ isPrior ? '续批适用阶段（必选）' : '例外适用阶段（必选）' }}</label>
              <el-select
                :model-value="draftDecision?.stage ?? ''"
                class="stage-select"
                :data-prior-stage-select="isPrior ? entryId : undefined"
                :data-decision-stage-select="!isPrior ? entryId : undefined"
                @update:model-value="(v: string) => emit('update-field', 'stage', v)"
              >
                <el-option v-for="st in STAGE_SELECT_OPTIONS" :key="st.value" :value="st.value" :label="st.label" />
              </el-select>
            </div>

            <div class="field-group">
              <label class="opt-label">
                {{
                  isPrior
                    ? '补件责任人 & 承诺期限（成对选填）'
                    : '补件责任人 & 承诺期限（成对选填；不填代表无后补期限的阶段豁免）'
                }}
              </label>
              <div class="paired-owner-due-row">
                <el-input
                  :model-value="draftDecision?.owner ?? ''"
                  placeholder="补件责任人"
                  class="owner-input"
                  :data-prior-owner-input="isPrior ? entryId : undefined"
                  :data-decision-owner-input="!isPrior ? entryId : undefined"
                  @update:model-value="(v: string) => emit('update-field', 'owner', v)"
                />
                <input
                  :value="draftDecision?.due ?? ''"
                  type="date"
                  class="swiss-date-input mono-text"
                  aria-label="承诺期限"
                  :data-prior-due-input="isPrior ? entryId : undefined"
                  :data-decision-due-input="!isPrior ? entryId : undefined"
                  @input="emit('update-field', 'due', ($event.target as HTMLInputElement).value)"
                />
              </div>
              <span v-if="hasPairedOwnerDueError" class="inline-field-err">
                {{
                  isPrior
                    ? '责任人与承诺期限须成对填写（或同时留空代表阶段豁免）'
                    : '补件责任人与承诺期限须成对填写'
                }}
              </span>
            </div>
          </template>

          <div class="field-group is-full">
            <label :class="noteFieldConfig.required ? 'req-label' : 'opt-label'">{{ noteFieldConfig.label }}</label>
            <el-input
              :model-value="draftDecision?.note ?? ''"
              type="textarea"
              :rows="2"
              :placeholder="noteFieldConfig.placeholder"
              :data-prior-note-input="isPrior ? entryId : undefined"
              :data-decision-note-input="!isPrior ? entryId : undefined"
              @update:model-value="(v: string) => emit('update-field', 'note', v)"
            />
          </div>
        </div>
      </div>
    </template>

    <div v-else class="readonly-disposition-bar">
      <template v-if="recordedAction">
        <span
          class="swiss-chip"
          :class="isPrior ? (recordedAction === 'close' ? 'is-pass' : 'is-missing') : readonlyItemMeta.chipClass"
        >
          <el-icon v-if="!isPrior"><component :is="readonlyItemMeta.icon" /></el-icon>
          <span>{{ isPrior ? formatPriorExceptionActionLabel(recordedAction) : readonlyItemMeta.label }}</span>
        </span>

        <span
          v-if="(recordedAction === 'close' || recordedAction === 'verified') && recordedDecision?.evidence_file_id"
          class="readonly-file-ref"
        >
          {{ isPrior ? '依据文件：' : '核实依据原件：' }}
          <button
            type="button"
            class="inline-file-btn"
            @click="emit('open-snapshot', recordedDecision.evidence_file_id)"
          >
            {{ fileNameById?.get(recordedDecision.evidence_file_id) || recordedDecision.evidence_file_id }}
          </button>
        </span>

        <span v-if="recordedAction === 'renew' || recordedAction === 'exception'" class="readonly-meta-text">
          {{ isPrior ? '阶段：' : '适用阶段：' }}{{ formatApprovalStageLabel(recordedDecision?.stage) }}
          <template v-if="recordedDecision?.owner">
            · {{ isPrior ? '责任人：' : '补件责任人：' }}{{ recordedDecision.owner }}（{{
              isPrior ? '期限' : '承诺期限'
            }}
            {{ recordedDecision.due }}）
          </template>
          <template v-else-if="!isPrior"> · 无后补期限阶段豁免 </template>
        </span>

        <p v-if="recordedDecision?.note" class="readonly-note-text">
          {{ isPrior ? '处置说明：' : readonlyItemMeta.notePrefix }}{{ recordedDecision.note }}
        </p>
      </template>

      <span v-else-if="isPrior" class="muted-unhandled">尚未提交历史例外核销/续批处置</span>
      <span v-else-if="isApprovalOpen(approvalStatus) && required" class="muted-unhandled">待项目经理填写复核处置</span>
      <span v-else class="muted-default-pass">默认无异议（未改判）</span>
    </div>
  </div>

  <!-- 3. Unified Submitter Lifecycle Bar & Sticky Bottom Manager Signing Bar (Single 409 Banner) -->
  <section
    v-else-if="section === 'submitter-bar' || section === 'sticky-bar'"
    class="surface-card"
    :class="section === 'sticky-bar' ? 'sticky-signing-bar' : 'signing-action-panel'"
    data-approval-action-panel
    :aria-label="section === 'sticky-bar' ? '项目经理签批底部常驻操作栏' : undefined"
  >
    <div
      v-if="conflictBannerMsg"
      ref="conflictBannerRef"
      class="swiss-callout is-danger conflict-banner"
      data-version-conflict-banner
      role="alert"
    >
      <el-icon class="banner-icon"><WarnTriangleFilled /></el-icon>
      <div class="conflict-banner-body">
        <strong>签批版本或状态冲突（HTTP 409）</strong>
        <p>{{ conflictBannerMsg }}</p>
      </div>
      <el-button type="danger" size="small" :icon="Refresh" @click="emit('reload-conflict')">
        立即刷新最新审批状态
      </el-button>
    </div>

    <div v-if="section === 'submitter-bar' && canWithdraw" class="submitter-lifecycle-bar">
      <span class="submitter-bar-label">提交人送审管理：</span>
      <div class="submitter-bar-buttons">
        <el-button
          :icon="RefreshLeft"
          :loading="actionLoading === 'withdraw'"
          :disabled="Boolean(actionLoading)"
          data-action-withdraw
          @click="emit('withdraw')"
        >
          撤回本次送审
        </el-button>
      </div>
    </div>

    <div v-else-if="section === 'sticky-bar' && gates && dispositionProgress" class="sticky-bar-main">
      <div class="sticky-note-col">
        <div class="sticky-note-label-row">
          <label class="req-label" for="approval-overall-note-input">签批或退回意见（存草稿时选填）</label>
          <span v-if="dispositionProgress.noteUnsaved" class="index-unsaved-indicator">
            <span class="unsaved-dot" />
            <span>总体意见未保存</span>
          </span>
        </div>
        <textarea
          id="approval-overall-note-input"
          :value="overallNote"
          rows="2"
          class="swiss-textarea is-compact-sticky"
          placeholder="填写人工签批总体结论、送签范围说明或退回整改要求…"
          data-approval-overall-note
          @input="emit('update:overallNote', ($event.target as HTMLTextAreaElement).value)"
        />
      </div>

      <div class="sticky-actions-col">
        <div
          v-if="gates.blockingReasons.length > 0"
          class="gates-checklist is-blocked is-compact-gates"
          data-approval-gates-checklist
        >
          <div class="gates-head">
            <el-icon><WarningFilled /></el-icon>
            <span>批准前请完成以下 {{ gates.blockingReasons.length }} 项</span>
          </div>
          <ul class="gates-list">
            <li v-for="(reason, rIdx) in gates.blockingReasons" :key="rIdx">{{ reason }}</li>
          </ul>
        </div>
        <div v-else class="gates-checklist is-ready is-compact-gates" data-approval-gates-ready>
          <el-icon><CircleCheckFilled /></el-icon>
          <span>
            <template v-if="gates.hasExceptionOrRenew">批准后，例外与续批事项将记入项目台账。</template>
            <template v-else>已核对完成，可「{{ primaryApproveButtonLabel }}」。</template>
            <strong v-if="isSelfSubmittingManager" class="self-approve-inline-tag">（自审签批确认）</strong>
          </span>
        </div>

        <div class="decide-buttons-bar">
          <el-button
            v-if="canWithdraw"
            size="small"
            :icon="RefreshLeft"
            :loading="actionLoading === 'withdraw'"
            :disabled="Boolean(actionLoading)"
            data-action-withdraw
            @click="emit('withdraw')"
          >
            撤回送审
          </el-button>
          <el-button
            :icon="ArrowRight"
            :disabled="!dispositionProgress.nextPendingTarget || Boolean(actionLoading)"
            data-action-next-pending
            @click="emit('next-pending')"
          >
            {{ dispositionProgress.nextPendingTarget ? '下一项待处理' : '必处理项已全部填妥' }}
          </el-button>
          <el-button
            :loading="actionLoading === 'draft'"
            :disabled="Boolean(actionLoading)"
            data-action-draft
            @click="emit('submit-manager', 'draft')"
          >
            保存处置草稿
          </el-button>
          <el-button
            type="danger"
            plain
            :loading="actionLoading === 'return'"
            :disabled="Boolean(actionLoading)"
            data-action-return
            @click="emit('submit-manager', 'return')"
          >
            退回整改
          </el-button>
          <el-button
            type="primary"
            :icon="DocumentChecked"
            :loading="actionLoading === 'approve'"
            :disabled="!gates.canApprove || Boolean(actionLoading)"
            data-action-approve
            @click="emit('submit-manager', 'approve')"
          >
            {{ primaryApproveButtonLabel }}
          </el-button>
        </div>
      </div>
    </div>
  </section>
</template>

<style scoped>
.manager-progress-card { padding: 13px 18px; display: flex; flex-direction: column; gap: 9px; border-color: var(--brand-primary-border); background: #FAFBFD; }
.progress-top-row, .progress-metrics-group, .disposition-head, .radio-options-row, .decide-buttons-bar, .submitter-bar-buttons, .submitter-lifecycle-bar, .sticky-note-label-row { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.progress-top-row, .disposition-head, .submitter-lifecycle-bar, .sticky-note-label-row { justify-content: space-between; }
.progress-metrics-group { gap: 10px; }
.progress-top-row, .submitter-lifecycle-bar { gap: 12px; }
.progress-primary-stat { font-size: 13.5px; color: var(--text-primary); font-weight: 600; }
.progress-primary-stat strong { font-family: var(--font-mono); font-size: 15px; color: var(--brand-primary); margin-left: 3px; }
.unsaved-amber-chip { font-weight: 700; }
.unsaved-dot { width: 7px; height: 7px; border-radius: 50%; background: #D97706; display: inline-block; flex-shrink: 0; }
.index-unsaved-indicator { display: inline-flex; align-items: center; gap: 4px; font-size: 11px; font-weight: 700; color: #B45309; }
.swiss-progress-track { width: 100%; height: 7px; border-radius: 999px; background: var(--border-light); overflow: hidden; }
.swiss-progress-fill { height: 100%; background: var(--brand-primary); transition: width 0.18s ease, background-color 0.18s ease; }
.swiss-progress-fill.is-complete { background: var(--status-pass); }

.manager-review-layer { background: var(--bg-surface); }
.optional-default-bar { padding: 10px 16px; display: flex; align-items: center; justify-content: space-between; gap: 10px; flex-wrap: wrap; }
.optional-default-text { font-size: 12.5px; color: var(--text-muted); font-weight: 500; }
.manager-disposition-block { padding: 13px 16px; display: flex; flex-direction: column; gap: 10px; }
.disposition-label { display: inline-flex; align-items: center; gap: 8px; font-size: 13px; font-weight: 700; color: var(--text-primary); flex-wrap: wrap; }
.action-choice-btn { appearance: none; display: inline-flex; align-items: center; gap: 6px; padding: 6px 13px; border-radius: var(--radius-sm); border: 1px solid var(--border-strong); background: var(--bg-surface); color: var(--text-primary); font: 600 13px inherit; cursor: pointer; transition: all 0.12s ease; }
.action-choice-btn:hover:not(:disabled) { background: var(--bg-subtle); }
.action-choice-btn:disabled { opacity: 0.48; cursor: not-allowed; background: var(--bg-subtle); color: var(--text-muted); border-color: var(--border-light); }
.action-choice-btn.is-selected.is-pass { background: var(--status-pass-bg); border-color: var(--status-pass); color: var(--status-pass); }
.action-choice-btn.is-selected.is-fail { background: var(--status-fail-bg); border-color: var(--status-fail); color: var(--status-fail); }
.action-choice-btn.is-selected.is-warn { background: var(--status-missing-bg); border-color: var(--status-missing); color: var(--status-missing); }
.unverified-forbid-note { display: inline-flex; align-items: center; gap: 6px; padding: 6px 10px; border-radius: var(--radius-sm); background: var(--status-mandatory-bg); border: 1px solid var(--status-mandatory-bd); color: var(--status-mandatory); font-size: 12px; font-weight: 600; }
.disposition-fields-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px; padding: 10px 12px; background: #FAFBFD; border: 1px solid var(--border-light); border-radius: var(--radius-sm); }
.field-group { display: flex; flex-direction: column; gap: 5px; min-width: 0; }
.field-group.is-full { grid-column: 1 / -1; }
.req-label, .opt-label { font-size: 12px; font-weight: 600; color: var(--text-secondary); }
.file-bind-row, .paired-owner-due-row { display: flex; align-items: center; gap: 8px; }
.bind-file-select, .stage-select { flex: 1; width: 100%; }
.owner-input { flex: 1; }
.swiss-date-input { height: 32px; padding: 0 9px; border: 1px solid var(--border-light); border-radius: var(--radius-sm); background: var(--bg-surface); color: var(--text-primary); font-size: 12.5px; }
.swiss-date-input:focus { outline: none; border-color: var(--brand-primary); }
.inline-field-err { font-size: 12px; color: var(--status-fail); font-weight: 600; }
.readonly-disposition-bar { padding: 12px 16px; display: flex; align-items: center; gap: 10px; flex-wrap: wrap; font-size: 13px; }
.readonly-file-ref, .readonly-meta-text { font-size: 12.5px; color: var(--text-secondary); }
.inline-file-btn { appearance: none; border: none; background: transparent; padding: 0; font: 600 12.5px inherit; color: var(--brand-primary); cursor: pointer; }
.inline-file-btn:hover { text-decoration: underline; }
.readonly-note-text { width: 100%; margin: 2px 0 0; font-size: 13px; color: var(--text-primary); line-height: 1.55; white-space: pre-wrap; word-break: break-word; }
.muted-unhandled { font-size: 12.5px; color: var(--status-missing); font-weight: 600; }
.muted-default-pass { font-size: 12.5px; color: var(--text-muted); }

.banner-icon { font-size: 17px; flex-shrink: 0; margin-top: 2px; }
.signing-action-panel { border-color: var(--border-strong); display: flex; flex-direction: column; gap: 12px; }
.sticky-signing-bar { position: sticky; bottom: 0; z-index: 30; padding: 12px 16px; border: 1.5px solid var(--brand-primary-border); box-shadow: 0 -4px 16px rgba(24, 24, 27, 0.08); background: var(--bg-surface); display: flex; flex-direction: column; gap: 10px; }
.sticky-bar-main { display: grid; grid-template-columns: minmax(260px, 5fr) minmax(340px, 7fr); gap: 14px; align-items: end; }
.sticky-note-col, .sticky-actions-col { display: flex; flex-direction: column; min-width: 0; gap: 5px; }
.sticky-actions-col { gap: 8px; }
.conflict-banner { align-items: center; }
.conflict-banner-body { flex: 1; min-width: 0; }
.conflict-banner-body p { margin: 3px 0 0; font-size: 12.5px; }
.swiss-textarea { width: 100%; padding: 8px 11px; border: 1px solid var(--border-strong); border-radius: var(--radius-sm); background: var(--bg-surface); color: var(--text-primary); font: 13px/1.5 inherit; resize: vertical; }
.swiss-textarea.is-compact-sticky { min-height: 54px; max-height: 120px; }
.swiss-textarea:focus { outline: none; border-color: var(--brand-primary); box-shadow: 0 0 0 2px var(--brand-primary-soft); }
.gates-checklist { padding: 7px 11px; border-radius: var(--radius-sm); font-size: 12px; line-height: 1.5; }
.gates-checklist.is-compact-gates { max-height: 68px; overflow-y: auto; }
.gates-checklist.is-blocked { background: var(--status-missing-bg); border: 1px solid var(--status-missing-bd); color: var(--status-missing); }
.gates-checklist.is-ready { display: flex; align-items: center; gap: 7px; background: var(--status-pass-bg); border: 1px solid var(--status-pass-bd); color: var(--status-pass); font-weight: 600; }
.self-approve-inline-tag { color: var(--brand-primary); margin-left: 4px; }
.gates-head { display: flex; align-items: center; gap: 5px; font-weight: 700; margin-bottom: 2px; }
.gates-list { margin: 0; padding-left: 18px; }
.decide-buttons-bar { justify-content: flex-end; }
.decide-buttons-bar .el-button + .el-button, .submitter-bar-buttons .el-button + .el-button { margin-left: 0; }
.submitter-bar-label { font-size: 13px; font-weight: 600; color: var(--text-secondary); }

@media (max-width: 980px) {
  .sticky-bar-main, .disposition-fields-grid { grid-template-columns: 1fr; }
  .sticky-signing-bar { position: static; }
}
</style>
