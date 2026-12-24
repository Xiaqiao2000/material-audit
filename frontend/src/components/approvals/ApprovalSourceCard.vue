<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch, type Component } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  ArrowRight,
  CircleCheckFilled,
  CircleCloseFilled,
  Clock,
  Cpu,
  DocumentChecked,
  InfoFilled,
  Lock,
  Promotion,
  RefreshLeft,
  RefreshRight,
  Stamp,
  UserFilled,
  WarningFilled,
} from '@element-plus/icons-vue'
import {
  getApprovalSource,
  listApprovalProjects,
  listApprovals,
  postApprovalAction,
  submitApprovalSource,
} from '@/api/approvals'
import { ApiError, getErrorMessage as errMsg } from '@/api/http'
import { useAuthStore } from '@/stores/auth'
import type {
  ApprovalDetail,
  ApprovalProjectItem,
  ApprovalSourceResponse,
  ApprovalSummary,
} from '@/api/types'
import { isTerminalTaskStatus } from '@/utils/format'
import {
  formatApprovalStageLabel,
  getApprovalStatusMeta,
  hasSuccessorApproval,
  isSupersedableApproval,
} from '@/utils/approval'

const props = defineProps<{
  kind: 'audit' | 'document'
  sourceId: string
  taskStatus: string
  aiSummaryLabel: string
  aiDetailText?: string
  reviewStage?: string
  initialProjectId?: string
  preferredSupersedesId?: string
  compact?: boolean
  blockSubmitReason?: string
}>()

const emit = defineEmits<{
  updated: [payload: ApprovalSourceResponse]
  requestNewVersion: [projectId: string, supersedesId?: string]
}>()

const router = useRouter()
const auth = useAuthStore()
const sourceUnavailable = ref(false)

const loading = ref(false)
const optionsLoading = ref(false)
const submitting = ref(false)
const withdrawing = ref(false)

const sourceData = ref<ApprovalSourceResponse | null>(null)
const projects = ref<ApprovalProjectItem[]>([])
const myApprovals = ref<ApprovalSummary[]>([])
const selectedProjectId = ref(props.initialProjectId || '')
const selectedSupersedesId = ref('')
const appliedPreferredKey = ref('')

let loadSeq = 0
let optionsSeq = 0

const approval = computed<ApprovalDetail | null>(() => sourceData.value?.approval ?? null)

// Scenario A: Self-check supplement report with backend-bound supersedes_id
const lockedSourceSupersedesId = computed<string>(() => {
  if (approval.value) return ''
  return (sourceData.value?.supersedes_id ?? '').trim()
})
const isLockedSupplementSource = computed<boolean>(() => Boolean(lockedSourceSupersedesId.value))

const statusMeta = computed(() =>
  getApprovalStatusMeta(approval.value, { taskStatus: props.taskStatus, hasApproval: sourceData.value?.has_approval, unavailable: sourceUnavailable.value }),
)

const stageLabel = computed(() =>
  formatApprovalStageLabel(approval.value?.scope_stage || props.reviewStage),
)

const isSubmittableTaskStatus = computed(() =>
  ['completed', 'partial_success'].includes(props.taskStatus),
)

// Scenario D: When approval has next_id (superseded) or replacement_pending, hide resubmit form
const isReturnedOrWithdrawnApproval = computed(
  () => approval.value?.status === 'returned' || approval.value?.status === 'withdrawn',
)
const isApprovalSupersededByNext = computed(
  () => Boolean(approval.value && hasSuccessorApproval(approval.value)),
)
const isApprovalReplacementPending = computed(
  () => Boolean(approval.value && !isApprovalSupersededByNext.value && approval.value.replacement_pending),
)

const submitBlockReason = computed(() => (props.blockSubmitReason ?? '').trim())
const isSubmitBlocked = computed(() => Boolean(submitBlockReason.value && !approval.value))

const showSubmitForm = computed(() => {
  if (isSubmitBlocked.value) return false
  if (!sourceData.value?.can_submit || !isSubmittableTaskStatus.value) return false
  if (isApprovalSupersededByNext.value || isApprovalReplacementPending.value) return false
  return true
})

const selectedProject = computed<ApprovalProjectItem | null>(
  () => projects.value.find((p) => p.id === selectedProjectId.value) ?? null,
)

// A resubmitted snapshot stays on its original project and approval chain.
const resubmittingSnapshot = computed(
  () =>
    isReturnedOrWithdrawnApproval.value &&
    !isApprovalSupersededByNext.value &&
    !isApprovalReplacementPending.value,
)

const supersedableAllProjects = computed<ApprovalSummary[]>(() => {
  const currentApprovalId = approval.value?.id || ''
  const myUserId = String(auth.user?.id ?? '')
  return myApprovals.value.filter(
    (a) =>
      String(a.submitter?.id ?? '') === myUserId &&
      a.source_kind === props.kind &&
      isSupersedableApproval(a) &&
      a.id !== currentApprovalId,
  )
})

const supersedableProjectApprovals = computed<ApprovalSummary[]>(() => {
  if (!selectedProjectId.value || resubmittingSnapshot.value) return []
  return supersedableAllProjects.value.filter((a) => a.project_id === selectedProjectId.value)
})

const supersedesSelectOptions = computed<Array<{ id: string; label: string }>>(() => {
  const map = new Map<string, string>()
  if (isLockedSupplementSource.value) {
    const lockedId = lockedSourceSupersedesId.value
    const matched = myApprovals.value.find((a) => a.id === lockedId)
    map.set(
      lockedId,
      matched
        ? `${matched.title} (${getApprovalStatusMeta(matched).shortLabel})`
        : '原退回或撤回审批单',
    )
  }
  for (const oldApp of supersedableProjectApprovals.value) {
    if (!map.has(oldApp.id)) {
      map.set(
        oldApp.id,
        `${oldApp.title} (${getApprovalStatusMeta(oldApp).shortLabel})`,
      )
    }
  }
  return Array.from(map.entries()).map(([id, label]) => ({ id, label }))
})

const exceptionSummaryText = computed(() => {
  const list = approval.value?.exceptions ?? []
  if (!list.length) return ''
  const openCount = list.filter((e) => e.status === 'open').length
  if (openCount > 0) {
    return `关联未结例外 ${openCount} 项`
  }
  return `历史例外已结清 ${list.length} 项`
})

function shouldSkipSourceLoad(): boolean {
  if (!props.sourceId) return true
  if (props.taskStatus === 'queued' || props.taskStatus === 'running') return true
  return false
}

function syncLockedOrPreferredSelection(): void {
  // Scenario A: Self-check supplement report MUST lock project and supersedes_id
  if (isLockedSupplementSource.value) {
    const lockedId = lockedSourceSupersedesId.value
    const lockedProj =
      (sourceData.value?.project_id ?? '').trim() ||
      myApprovals.value.find((a) => a.id === lockedId)?.project_id ||
      ''
    if (lockedProj) {
      selectedProjectId.value = lockedProj
    }
    selectedSupersedesId.value = lockedId
    return
  }

  // Scenario B: Explicit preferredSupersedesId passed from approval detail (e.g. single-doc supplement)
  if (!approval.value) {
    const prefId = (props.preferredSupersedesId ?? '').trim()
    if (prefId && myApprovals.value.length > 0) {
      const key = `${props.kind}:${props.sourceId}:${prefId}`
      if (appliedPreferredKey.value !== key) {
        const matched = supersedableAllProjects.value.find((a) => a.id === prefId)
        if (matched) {
          appliedPreferredKey.value = key
          if (matched.project_id) {
            selectedProjectId.value = matched.project_id
          }
          selectedSupersedesId.value = matched.id
          return
        }
      }
    }
  }
}

async function loadSubmitOptions(): Promise<void> {
  const seq = ++optionsSeq
  optionsLoading.value = true
  try {
    const [projList, appList] = await Promise.all([
      listApprovalProjects().catch(() => [] as ApprovalProjectItem[]),
      listApprovals().catch(() => [] as ApprovalSummary[]),
    ])
    if (seq !== optionsSeq) return
    projects.value = projList.filter((p) => p.formal !== false)
    myApprovals.value = appList

    syncLockedOrPreferredSelection()

    if (
      !isLockedSupplementSource.value &&
      selectedProjectId.value &&
      projects.value.length > 0 &&
      !projects.value.some((p) => p.id === selectedProjectId.value)
    ) {
      // Preserve explicit id if still valid, otherwise clear invalid stale selection
      const matchFromSource = sourceData.value?.project_id || approval.value?.project_id || ''
      if (!matchFromSource || !projects.value.some((p) => p.id === matchFromSource)) {
        selectedProjectId.value = ''
      }
    }
    clearInvalidSupersedes()
  } finally {
    if (seq === optionsSeq) {
      optionsLoading.value = false
    }
  }
}

function clearInvalidSupersedes(): void {
  if (isLockedSupplementSource.value) {
    selectedSupersedesId.value = lockedSourceSupersedesId.value
    return
  }
  const list = supersedableProjectApprovals.value
  if (list.length === 0) {
    selectedSupersedesId.value = ''
    return
  }
  if (selectedSupersedesId.value && list.some((a) => a.id === selectedSupersedesId.value)) {
    return
  }
  // Scenario C: Independent new review keeps selectedSupersedesId empty '' by default!
  selectedSupersedesId.value = ''
}

async function loadSource(): Promise<void> {
  const seq = ++loadSeq
  sourceUnavailable.value = false
  if (shouldSkipSourceLoad()) { loading.value = false; return }
  loading.value = true
  try {
    const res = await getApprovalSource(props.kind, props.sourceId)
    if (seq !== loadSeq) return
    sourceData.value = res
    const lockedSup = !res.approval ? (res.supersedes_id ?? '').trim() : ''
    if (lockedSup) {
      if (res.project_id) {
        selectedProjectId.value = res.project_id
      }
      selectedSupersedesId.value = lockedSup
    } else {
      const defaultProj =
        res.project_id || res.approval?.project_id || props.initialProjectId || ''
      if (defaultProj && (!selectedProjectId.value || res.project_id || resubmittingSnapshot.value)) {
        selectedProjectId.value = defaultProj
      }
    }
    emit('updated', res)

    if (res.can_submit && ['completed', 'partial_success'].includes(props.taskStatus)) {
      void loadSubmitOptions()
    }
  } catch {
    if (seq !== loadSeq) return
    sourceData.value = null
    sourceUnavailable.value = true
  } finally {
    if (seq === loadSeq) {
      loading.value = false
    }
  }
}

let sourceEpoch = 0
function invalidateSource() {
  sourceEpoch++
  loadSeq++
  optionsSeq++
}
onBeforeUnmount(invalidateSource)
onMounted(() => {
  void loadSource()
})

watch(
  [() => props.kind, () => props.sourceId],
  () => {
    invalidateSource()
    submitting.value = false
    withdrawing.value = false
    optionsLoading.value = false
    myApprovals.value = []
    sourceData.value = null
    appliedPreferredKey.value = ''
    selectedProjectId.value = props.initialProjectId || ''
    selectedSupersedesId.value = ''
    void loadSource()
  },
)

watch(
  () => props.taskStatus,
  (nextStatus, prevStatus) => {
    if (nextStatus === prevStatus) return
    if (isTerminalTaskStatus(nextStatus)) {
      void loadSource()
    }
  },
)

watch(
  () => props.initialProjectId,
  (nextProj) => {
    if (nextProj && !selectedProjectId.value && !isLockedSupplementSource.value) {
      selectedProjectId.value = nextProj
    }
  },
)

watch(
  () => props.preferredSupersedesId,
  () => {
    syncLockedOrPreferredSelection()
    clearInvalidSupersedes()
  },
)

watch(selectedProjectId, () => {
  clearInvalidSupersedes()
})

function sealIcon(): Component {
  switch (statusMeta.value.sealClass) {
    case 'is-seal-approved':
      return CircleCheckFilled
    case 'is-seal-exception':
    case 'is-seal-assign':
      return WarningFilled
    case 'is-seal-returned':
      return CircleCloseFilled
    case 'is-seal-pending':
      return Clock
    case 'is-seal-muted':
    default:
      return InfoFilled
  }
}

function openApprovalDetail(): void {
  if (!approval.value?.id) return
  void router.push(`/approvals/${encodeURIComponent(approval.value.id)}`)
}

async function handleWithdraw(): Promise<void> {
  const cur = approval.value
  if (!cur || withdrawing.value) return
  const epoch = sourceEpoch
  try {
    const promptRes = await ElMessageBox.prompt(
      '撤回后当前审批流程将终止，您可以修改材料发起新审核或重新送审本报告。可填写撤回原因（选填）：',
      '撤回本次送审',
      {
        confirmButtonText: '确认撤回',
        cancelButtonText: '取消',
        inputPlaceholder: '可选：说明撤回原因（如补充签章材料）',
        type: 'warning',
      },
    )
    if (epoch !== sourceEpoch || approval.value !== cur) return
    withdrawing.value = true
    await postApprovalAction(cur.id, {
      version: cur.version,
      action: 'withdraw',
      note: (promptRes.value ?? '').trim(),
    })
    if (epoch !== sourceEpoch) return
    ElMessage.success('已撤回本次送审')
    await loadSource()
  } catch (e) {
    if (epoch !== sourceEpoch || e === 'cancel' || e === 'close') return
    if (e instanceof ApiError && e.httpStatus === 409) {
      ElMessage.warning(e.message || '审批单状态或版本已更新，已为您同步最新状态')
      await loadSource()
      return
    }
    ElMessage.error(errMsg(e, '撤回送审失败'))
  } finally {
    if (epoch === sourceEpoch) withdrawing.value = false
  }
}

async function handleSubmitForApproval(): Promise<void> {
  if (submitting.value || !showSubmitForm.value) return
  const epoch = sourceEpoch
  if (!selectedProjectId.value) {
    ElMessage.warning('请先选择归属的正式维保项目')
    return
  }

  if (resubmittingSnapshot.value) {
    try {
      await ElMessageBox.confirm('将原报告和原材料再次提交给原项目经理。如需新增或替换材料，请选择“补件重送”。', '使用原快照重送？', {
        confirmButtonText: '确认重送', cancelButtonText: '取消',
      })
    } catch {
      return
    }
    if (epoch !== sourceEpoch || submitting.value || !showSubmitForm.value) return
  }
  const cur = approval.value
  let effectiveSupersedesId = isLockedSupplementSource.value
    ? lockedSourceSupersedesId.value
    : selectedSupersedesId.value.trim()
  if (
    !effectiveSupersedesId &&
    cur && cur.project_id === selectedProjectId.value &&
    (cur.status === 'returned' || cur.status === 'withdrawn')
  ) {
    effectiveSupersedesId = cur.id
  }

  submitting.value = true
  try {
    const created = await submitApprovalSource(props.kind, props.sourceId, {
      project_id: selectedProjectId.value,
      supersedes_id: effectiveSupersedesId || undefined,
    })
    if (epoch !== sourceEpoch) return
    const meta = getApprovalStatusMeta(created)
    ElMessage.success(`已送交审批（${meta.shortLabel}）`)
    await loadSource()
  } catch (e) {
    if (epoch !== sourceEpoch) return
    if (e instanceof ApiError && e.httpStatus === 409) {
      ElMessage.warning(e.message || '送审状态已变更，正在刷新最新审批信息')
      await loadSource()
      return
    }
    ElMessage.error(errMsg(e, '提交项目经理审批失败'))
  } finally {
    if (epoch === sourceEpoch) submitting.value = false
  }
}
</script>

<template>
  <section
    v-loading="loading"
    class="approval-source-card"
    :class="{ 'is-compact': compact }"
    data-approval-source-card
    aria-label="机审快照与项目经理人工签批双轨结论"
  >
    <!-- Left Track: AI Automated Verification Snapshot (Strictly Neutral/Slate — Never Approval Green) -->
    <div class="track-col ai-track-col" data-ai-track-col>
      <div class="track-col-head">
        <span class="track-kicker ai-kicker">
          <el-icon><Cpu /></el-icon>
          <span>AI 核验结果</span>
        </span>
        <span class="swiss-chip is-neutral">{{ stageLabel }}</span>
      </div>

      <div class="ai-summary-box">
        <div class="ai-summary-label">{{ aiSummaryLabel || 'AI 自动核验摘要' }}</div>
        <p v-if="aiDetailText" class="ai-detail-text">{{ aiDetailText }}</p>
      </div>

      <p class="ai-disclaimer">
        AI 结果仅供参考，签批以经理意见为准。
      </p>
    </div>

    <!-- Right Track: Project Manager Human Signing Decision (Primary Visual Anchor) -->
    <div class="track-col human-track-col" data-human-track-col>
      <div class="track-col-head">
        <span class="track-kicker human-kicker">
          <el-icon><Stamp /></el-icon>
          <span>经理签批</span>
        </span>
        <div class="human-head-tags">
          <span
            v-if="approval?.self_approved"
            class="self-approved-badge"
            data-self-approved-tag
            title="报告由提交人以项目经理身份签批"
          >
            自审签批
          </span>
        </div>
      </div>

      <!-- Stage-Aware Approval Status Seal -->
      <div class="seal-banner-row">
        <div
          class="approval-status-seal"
          :class="statusMeta.sealClass"
          data-approval-status-seal
        >
          <el-icon class="seal-icon"><component :is="sealIcon()" /></el-icon>
          <span class="seal-label">{{ statusMeta.label }}</span>
        </div>

        <div v-if="approval?.previous_id || approval?.next_id" class="lineage-links">
          <router-link
            v-if="approval?.previous_id"
            :to="`/approvals/${encodeURIComponent(approval.previous_id)}`"
            class="lineage-link"
          >
            上一版审批
          </router-link>
          <router-link
            v-if="approval?.next_id"
            :to="`/approvals/${encodeURIComponent(approval.next_id)}`"
            class="lineage-link is-next"
            data-view-next-approval
          >
            查看替代新版
            <el-icon><ArrowRight /></el-icon>
          </router-link>
        </div>
      </div>

      <!-- Bound Project & Assignee Metadata -->
      <div v-if="approval" class="approval-meta-strip">
        <span class="meta-kv">
          <span class="meta-k">正式项目：</span>
          <strong class="meta-v">{{ approval.project_name || '—' }}</strong>
        </span>
        <span class="meta-sep">·</span>
        <span class="meta-kv">
          <span class="meta-k">审批责任：</span>
          <strong class="meta-v">{{ statusMeta.assigneeText }}</strong>
        </span>
        <template v-if="exceptionSummaryText">
          <span class="meta-sep">·</span>
          <span class="swiss-chip is-missing">{{ exceptionSummaryText }}</span>
        </template>
      </div>

      <!-- Next-Step Guidance -->
      <p v-if="!approval || (!approval.note && !approval.next_id && !approval.can_resubmit)" class="next-step-line">{{ statusMeta.key === 'not_submitted' && !showSubmitForm
        ? '当前为自检草稿，暂不可送审。'
        : statusMeta.nextStep }} <el-button v-if="sourceUnavailable" link @click="loadSource">重新读取</el-button></p>

      <!-- Overall Manager Note -->
      <div v-if="approval?.note?.trim()" class="manager-note-box">
        <span class="note-prefix">签批意见：</span>
        <span>{{ approval.note }}</span>
      </div>

      <!-- Scenario D: Replacement Pending Notice -->
      <div
        v-if="isApprovalReplacementPending"
        class="swiss-callout replacement-pending-notice"
        data-replacement-pending-notice
        role="status"
      >
        <el-icon class="notice-icon"><Clock /></el-icon>
        <span>补件审核中，成功送审后将接替本单</span>
      </div>

      <!-- Submit Blocked Notice -->
      <div
        v-if="isSubmitBlocked"
        class="swiss-callout submit-blocked-notice"
        data-approval-submit-blocked
        role="alert"
      >
        <el-icon class="notice-icon"><WarningFilled /></el-icon>
        <span>{{ submitBlockReason }}</span>
      </div>

      <!-- Existing Approval Actions -->
      <div v-if="approval" class="human-actions-row">
        <el-button
          :type="approval.can_decide ? 'primary' : 'default'"
          size="small"
          :icon="DocumentChecked"
          data-open-approval-detail
          @click="openApprovalDetail"
        >
          {{ approval.can_decide ? '前往签批工作台' : '查看审批详情' }}
        </el-button>

        <el-button
          v-if="approval.can_withdraw"
          size="small"
          :icon="RefreshLeft"
          :loading="withdrawing"
          data-withdraw-approval
          @click="handleWithdraw"
        >
          撤回送审
        </el-button>

        <el-button
          v-if="approval.can_resubmit && !isApprovalSupersededByNext && !isApprovalReplacementPending"
          size="small"
          :icon="RefreshRight"
          type="primary"
          data-request-new-version
          @click="emit('requestNewVersion', sourceData?.project_id || approval.project_id || '', approval.id)"
        >
          补件重送
        </el-button>
        <el-button
          v-if="showSubmitForm && resubmittingSnapshot"
          size="small"
          :disabled="!selectedProjectId"
          :loading="submitting"
          data-submit-for-approval
          @click="handleSubmitForApproval"
        >
          原快照重送
        </el-button>
      </div>

      <!-- Submit / Resubmit to Formal Project Form -->
      <div
        v-if="showSubmitForm && !resubmittingSnapshot"
        class="submit-approval-form"
        data-approval-submit-form
      >
        <div
          v-if="isLockedSupplementSource"
          class="locked-supplement-banner"
          data-locked-supplement-hint
        >
          <el-icon><Lock /></el-icon>
          <span>本报告为补件自检报告，送审将锁定原项目并接替原退回/撤回审批单</span>
        </div>

        <div class="submit-fields-row">
          <div class="submit-field">
            <label class="field-label">
              {{
                isLockedSupplementSource
                  ? '送审归属正式项目（已锁定原退回/撤回项目）'
                  : '送审归属正式项目'
              }}
            </label>
            <el-select
              v-model="selectedProjectId"
              :disabled="isLockedSupplementSource || submitting"
              filterable
              :loading="optionsLoading"
              placeholder="选择正式维保项目（绑定项目经理）"
              size="small"
              class="project-select"
              data-submit-project-select
            >
              <el-option
                v-if="
                  isLockedSupplementSource &&
                  selectedProjectId &&
                  !projects.some((p) => p.id === selectedProjectId)
                "
                :key="selectedProjectId"
                :value="selectedProjectId"
                :label="`原关联正式项目（${selectedProjectId}）`"
              />
              <el-option
                v-for="p in projects"
                :key="p.id"
                :value="p.id"
                :label="`${p.name}（经理：${p.manager_name || '待指派'}）`"
              >
                <div class="proj-opt-row">
                  <span class="proj-opt-name">{{ p.name }}</span>
                  <span class="proj-opt-mgr">
                    <el-icon><UserFilled /></el-icon>
                    <span>{{ p.manager_name || '待指派' }}</span>
                  </span>
                </div>
              </el-option>
            </el-select>
          </div>

          <div
            v-if="isLockedSupplementSource || supersedableProjectApprovals.length > 0"
            class="submit-field"
          >
            <label class="field-label">
              {{
                isLockedSupplementSource
                  ? '接替原退回/撤回审批单（已锁定）'
                  : '接替同项目审批单（可选）'
              }}
            </label>
            <el-select
              v-model="selectedSupersedesId"
              :disabled="isLockedSupplementSource || submitting"
              :clearable="!isLockedSupplementSource"
              placeholder="可选：默认不关联（独立新审），或手动选择替代旧单"
              size="small"
              class="supersedes-select"
              data-supersedes-select
            >
              <el-option
                v-for="opt in supersedesSelectOptions"
                :key="opt.id"
                :value="opt.id"
                :label="opt.label"
              />
            </el-select>
          </div>

          <div class="submit-btn-wrap">
            <el-button
              type="primary"
              size="small"
              :icon="Promotion"
              :loading="submitting"
              :disabled="!selectedProjectId || optionsLoading"
              data-submit-for-approval
              @click="handleSubmitForApproval"
            >
              送交项目经理审批
            </el-button>
          </div>
        </div>

        <div class="submit-helper-row">
          <span v-if="selectedProject" class="bound-manager-hint">
            当前项目绑定审批经理：
            <strong>{{ selectedProject.manager_name || '待指派（提交后进入待派单队列）' }}</strong>
          </span>
          <span v-else-if="!optionsLoading && projects.length === 0" class="bound-manager-hint">
            暂无已登记的正式维保项目，请联系系统管理员前往
            <router-link to="/document-center/projects" class="inline-route-link">维保项目</router-link>
            登记正式项目并指派项目经理。
          </span>
        </div>
      </div>
    </div>
  </section>
</template>

<style scoped>
.approval-source-card {
  display: grid;
  grid-template-columns: minmax(0, 3fr) minmax(260px, 2fr);
  background: var(--bg-surface);
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-md);
  box-shadow: var(--shadow-sm);
  overflow: hidden;
}

.approval-source-card.is-compact .track-col {
  padding: 12px 14px;
}

.track-col {
  padding: 10px 14px;
  display: flex;
  flex-direction: column;
  gap: 6px;
  min-width: 0;
}

.ai-track-col {
  background: #F4F6F9;
  border-left: 1px solid var(--border-light);
}

.human-track-col {
  order: -1;
  background: var(--bg-surface);
}

.track-col-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  flex-wrap: wrap;
}

.track-kicker {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12.5px;
  font-weight: 700;
  letter-spacing: 0.01em;
}

.ai-kicker {
  color: #475569;
}

.human-kicker {
  color: var(--text-primary);
}

.human-head-tags {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.self-approved-badge {
  display: inline-flex;
  align-items: center;
  padding: 1px 7px;
  border-radius: var(--radius-sm);
  font-size: 11.5px;
  font-weight: 700;
  color: var(--brand-primary);
  background: var(--brand-primary-soft);
  border: 1px solid var(--brand-primary-border);
}

.ai-summary-box {
  padding: 10px 12px;
  background: var(--bg-surface);
  border: 1px solid #CBD5E1;
  border-left: 3px solid #64748B;
  border-radius: var(--radius-sm);
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.ai-summary-label {
  font-size: 14px;
  font-weight: 600;
  color: #1E293B;
  line-height: 1.4;
}

.ai-detail-text {
  margin: 0;
  font-size: 12.5px;
  color: #475569;
  line-height: 1.5;
}

.ai-disclaimer {
  margin: auto 0 0;
  font-size: 12px;
  color: var(--text-muted);
  line-height: 1.45;
}

.seal-banner-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  flex-wrap: wrap;
}

.approval-status-seal {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  padding: 6px 13px;
  border-radius: var(--radius-sm);
  font-size: 14px;
  font-weight: 700;
  line-height: 1.35;
  border: 1.5px solid var(--border-light);
}

.seal-icon {
  font-size: 16px;
  flex-shrink: 0;
}

/* Solid green ONLY for human approved */
.approval-status-seal.is-seal-approved {
  background: #16653E;
  color: #FFFFFF;
  border-color: #114F31;
}

/* Amber for approved_with_exception, pending_assignment */
.approval-status-seal.is-seal-exception {
  background: #FEF3C7;
  color: #92400E;
  border-color: #D97706;
}

.approval-status-seal.is-seal-assign {
  background: var(--status-missing-bg);
  color: var(--status-missing);
  border-color: var(--status-missing-bd);
}

/* Cobalt/blue for pending_approval */
.approval-status-seal.is-seal-pending {
  background: var(--brand-primary-soft);
  color: var(--brand-primary);
  border-color: var(--brand-primary-border);
}

/* Red for returned */
.approval-status-seal.is-seal-returned {
  background: var(--status-fail-bg);
  color: var(--status-fail);
  border-color: var(--status-fail-bd);
}

/* Muted gray for not_submitted, withdrawn, superseded */
.approval-status-seal.is-seal-muted {
  background: var(--bg-subtle);
  color: var(--text-muted);
  border-color: var(--border-light);
}

.lineage-links {
  display: inline-flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}

.lineage-link {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  font-size: 12.5px;
  font-weight: 600;
  color: var(--brand-primary);
  text-decoration: none;
}

.lineage-link:hover {
  text-decoration: underline;
}

.lineage-link.is-next {
  padding: 3px 10px;
  border-radius: var(--radius-sm);
  border: 1px solid var(--status-missing-bd);
  background: var(--status-missing-bg);
  color: var(--status-missing);
  font-weight: 700;
}

.lineage-link.is-next:hover {
  background: #FAEBCD;
  text-decoration: underline;
}

.replacement-pending-notice {
  align-items: center;
  padding: 8px 11px;
  font-size: 12.5px;
  font-weight: 600;
  color: var(--brand-primary);
  background: var(--brand-primary-soft);
  border-color: var(--brand-primary-border);
  border-left: 3px solid var(--brand-primary);
}

.submit-blocked-notice {
  display: flex;
  align-items: flex-start;
  gap: 7px;
  padding: 8px 11px;
  border: 1px solid var(--status-missing-bd);
  border-left: 3px solid var(--status-missing);
  border-radius: var(--radius-sm);
  font-size: 12.5px;
  font-weight: 600;
  line-height: 1.5;
  color: var(--status-missing);
  background: var(--status-missing-bg);
}

.submit-blocked-notice .notice-icon {
  margin-top: 2px;
}

.notice-icon {
  font-size: 15px;
  flex-shrink: 0;
}

.locked-supplement-banner {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 6px 10px;
  border-radius: var(--radius-sm);
  background: var(--brand-primary-soft);
  border: 1px solid var(--brand-primary-border);
  color: var(--brand-primary);
  font-size: 12px;
  font-weight: 600;
}

.approval-meta-strip {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  font-size: 12.5px;
  color: var(--text-secondary);
}

.meta-k {
  color: var(--text-muted);
}

.meta-v {
  color: var(--text-primary);
  font-weight: 600;
}

.meta-sep {
  color: var(--border-strong);
}

.next-step-line {
  margin: 0;
  font-size: 12.5px;
  color: var(--text-secondary);
  line-height: 1.5;
}

.manager-note-box {
  padding: 8px 11px;
  background: var(--bg-subtle);
  border: 1px solid var(--border-light);
  border-left: 3px solid var(--brand-primary);
  border-radius: 0 var(--radius-sm) var(--radius-sm) 0;
  font-size: 12.5px;
  color: var(--text-primary);
  line-height: 1.55;
  word-break: break-word;
}

.note-prefix {
  font-weight: 600;
  color: var(--text-secondary);
}

.human-actions-row {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.human-actions-row .el-button + .el-button {
  margin-left: 0;
}

.submit-approval-form {
  margin-top: 2px;
  padding: 10px 12px;
  background: #FAFBFD;
  border: 1px solid var(--border-light);
  border-radius: var(--radius-sm);
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.submit-fields-row {
  display: flex;
  align-items: flex-end;
  gap: 10px;
  flex-wrap: wrap;
}

.submit-field {
  display: flex;
  flex-direction: column;
  gap: 4px;
  flex: 1;
  min-width: 210px;
}

.field-label {
  font-size: 11.5px;
  font-weight: 600;
  color: var(--text-secondary);
}

.project-select,
.supersedes-select {
  width: 100%;
}

.submit-btn-wrap {
  display: flex;
  align-items: center;
}

.proj-opt-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.proj-opt-name {
  font-weight: 500;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.proj-opt-mgr {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 12px;
  color: var(--text-muted);
  flex-shrink: 0;
}

.submit-helper-row {
  font-size: 12px;
  color: var(--text-muted);
  line-height: 1.45;
}

.bound-manager-hint strong {
  color: var(--text-primary);
}

.inline-route-link {
  color: var(--brand-primary);
  font-weight: 600;
  text-decoration: none;
}

.inline-route-link:hover {
  text-decoration: underline;
}

@media (max-width: 960px) {
  .approval-source-card {
    grid-template-columns: 1fr;
  }

  .ai-track-col {
    border-right: none;
    border-bottom: 1px solid var(--border-light);
  }
}
</style>
