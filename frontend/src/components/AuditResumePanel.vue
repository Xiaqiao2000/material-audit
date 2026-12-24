<script setup lang="ts">
import { computed } from 'vue'
import type { AuditResumeAttempt } from '@/api/types'
import { TASK_STATUS_META, formatDateTime } from '@/utils/format'
import TraceNumber from './TraceNumber.vue'

const props = defineProps<{
  auditId: string
  canResumeInPlace?: boolean
  resumeBlockReason?: string
  currentAttemptId?: string
  resumeRootId?: string
  resumeAttempts?: AuditResumeAttempt[] | null
  remainingPoints?: number | null
  pendingTables?: number | null
  modelLabel?: string
  isLive?: boolean
  resuming?: boolean
}>()

const emit = defineEmits<{
  (e: 'resume'): void
  (e: 'open-attempt', auditId: string): void
}>()

const attempts = computed<AuditResumeAttempt[]>(() =>
  Array.isArray(props.resumeAttempts) ? props.resumeAttempts : [],
)

const currentAttemptId = computed(() => (props.currentAttemptId ?? '').trim())
const isHistoricalAttempt = computed(
  () => Boolean(currentAttemptId.value && currentAttemptId.value !== props.auditId),
)
const currentAttemptDeleted = computed(() =>
  Boolean(
    currentAttemptId.value &&
      attempts.value.some((a) => a.audit_id === currentAttemptId.value && a.is_deleted === true),
  ),
)

const blockedReasonText = computed(() => (props.resumeBlockReason ?? '').trim())
const modelName = computed(() => (props.modelLabel ?? '').trim())

const showResumeBar = computed(
  () => Boolean(props.canResumeInPlace && !isHistoricalAttempt.value && !props.isLive),
)
const showHistoricalBar = computed(() => isHistoricalAttempt.value)
const showBlockedReason = computed(
  () => !showResumeBar.value && Boolean(blockedReasonText.value),
)

const hasRemainingPoints = computed(
  () => typeof props.remainingPoints === 'number' && props.remainingPoints > 0,
)
const hasPendingTables = computed(
  () => typeof props.pendingTables === 'number' && props.pendingTables > 0,
)
const hasRemainingGaps = computed(() => hasRemainingPoints.value || hasPendingTables.value)

// First-try completed single-attempt reports do not need a 1-row history table.
const showAttemptsHistory = computed(() => {
  if (attempts.value.length === 0) return false
  if (
    attempts.value.length === 1 &&
    !showResumeBar.value &&
    !isHistoricalAttempt.value &&
    attempts.value[0]?.audit_id === props.auditId &&
    attempts.value[0]?.status === 'completed'
  ) {
    return false
  }
  return true
})

const visible = computed(
  () =>
    showResumeBar.value ||
    showHistoricalBar.value ||
    showBlockedReason.value ||
    showAttemptsHistory.value,
)

function statusMeta(status: string | null | undefined): {
  label: string
  tagType: 'info' | 'primary' | 'success' | 'warning' | 'danger'
} {
  if (!status) return { label: '未知状态', tagType: 'info' }
  return TASK_STATUS_META[status] ?? { label: status, tagType: 'info' }
}

function hasAttemptGapFields(item: AuditResumeAttempt): boolean {
  return typeof item.remaining_points === 'number' || typeof item.pending_tables === 'number'
}
</script>

<template>
  <section
    v-if="visible"
    class="resume-panel"
    :class="{ resumable: showResumeBar }"
    data-resume-panel
    aria-label="续跑与尝试记录"
  >
    <div v-if="showResumeBar" class="resume-bar" data-resume-in-place-bar>
      <div class="resume-bar-main">
        <div class="resume-bar-head">
          <strong>可继续完成剩余审核项</strong>
          <div v-if="hasRemainingGaps" class="gap-pills tabular-nums">
            <span v-if="hasRemainingPoints" class="gap-pill">
              剩余 {{ remainingPoints }} 条规则
            </span>
            <span v-if="hasPendingTables" class="gap-pill">
              待核 {{ pendingTables }} 张表
            </span>
          </div>
        </div>
        <p class="resume-desc">
          只补审未完成或依据已变化的项目。按原配置调用模型{{ modelName ? `「${modelName}」` : '' }}，保留原报告快照且不自动送审。
        </p>
      </div>
      <div class="resume-bar-actions">
        <el-button
          data-resume-in-place
          type="primary"
          size="small"
          :loading="Boolean(resuming)"
          :disabled="Boolean(resuming || isLive)"
          @click="emit('resume')"
        >
          继续完成剩余项
        </el-button>
      </div>
    </div>

    <div v-if="showHistoricalBar" class="historical-bar" data-resume-historical-bar>
      <div class="historical-main">
        <strong>当前查看的是历史尝试</strong>
        <span>{{ currentAttemptDeleted ? '最新记录已在回收站，请先恢复。' : '请打开最新记录查看结果或继续审核。' }}</span>
      </div>
      <el-button
        v-if="currentAttemptId && !currentAttemptDeleted"
        data-goto-current-attempt
        type="primary"
        size="small"
        plain
        @click="emit('open-attempt', currentAttemptId)"
      >
        前往最新尝试
      </el-button>
    </div>

    <div v-if="showBlockedReason" class="blocked-bar" data-resume-block-reason>
      <span class="blocked-label">暂时无法继续审核</span>
      <span class="blocked-text">{{ blockedReasonText }}</span>
    </div>

    <details v-if="showAttemptsHistory" class="attempts" data-resume-attempts>
      <summary class="attempts-summary">
        续跑尝试记录（共 {{ attempts.length }} 次）
      </summary>
      <div class="attempt-table-wrap">
        <table class="attempt-table" aria-label="续跑尝试记录">
          <thead>
            <tr>
              <th class="col-seq">序号</th>
              <th class="col-status">状态</th>
              <th class="col-time">起止时间</th>
              <th class="col-gaps">剩余缺口</th>
              <th class="col-trace">排查编号</th>
              <th class="col-action">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="(item, index) in attempts"
              :key="`${item.audit_id}:${item.operation_id}:${index}`"
              data-resume-attempt
              :data-attempt-audit-id="item.audit_id"
              :class="{ 'is-current': item.audit_id === auditId }"
            >
              <td class="col-seq tabular-nums">#{{ index + 1 }}</td>
              <td class="col-status">
                <el-tag size="small" :type="statusMeta(item.status).tagType">
                  {{ statusMeta(item.status).label }}
                </el-tag>
              </td>
              <td class="col-time tabular-nums">
                <div class="time-row">
                  <span class="time-label">起</span>
                  <span>{{ formatDateTime(item.created_at) }}</span>
                </div>
                <div v-if="item.finished_at" class="time-row time-end">
                  <span class="time-label">止</span>
                  <span>{{ formatDateTime(item.finished_at) }}</span>
                </div>
              </td>
              <td class="col-gaps tabular-nums">
                <div v-if="hasAttemptGapFields(item)" class="attempt-gaps">
                  <span
                    v-if="typeof item.remaining_points === 'number'"
                    class="attempt-gap-item"
                    :class="{ pending: item.remaining_points > 0 }"
                  >
                    剩余 {{ item.remaining_points }} 条规则
                  </span>
                  <span
                    v-if="typeof item.pending_tables === 'number'"
                    class="attempt-gap-item"
                    :class="{ pending: item.pending_tables > 0 }"
                  >
                    待核 {{ item.pending_tables }} 张表
                  </span>
                </div>
                <span v-else class="muted">—</span>
              </td>
              <td class="col-trace">
                <TraceNumber v-if="item.operation_id" :value="item.operation_id" />
                <span v-else class="muted">—</span>
              </td>
              <td class="col-action">
                <span
                  v-if="item.is_deleted"
                  class="muted"
                  data-attempt-deleted="true"
                >
                  已删除
                </span>
                <el-tag
                  v-else-if="item.audit_id === auditId"
                  size="small"
                  type="primary"
                  effect="plain"
                  data-resume-attempt-current
                >
                  {{ currentAttemptId && item.audit_id === currentAttemptId ? '当前 · 最新' : '当前尝试' }}
                </el-tag>
                <el-button
                  v-else-if="item.audit_id"
                  data-resume-attempt-link
                  :data-attempt-is-latest="currentAttemptId && item.audit_id === currentAttemptId ? 'true' : undefined"
                  link
                  type="primary"
                  size="small"
                  @click="emit('open-attempt', item.audit_id)"
                >
                  {{ currentAttemptId && item.audit_id === currentAttemptId ? '前往最新尝试' : '查看此次尝试' }}
                </el-button>
                <span v-else class="muted">—</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </details>
  </section>
</template>

<style scoped>
.resume-panel {
  width: 100%;
  max-width: 100%;
  min-width: 0;
  box-sizing: border-box;
  border: 1px solid var(--border-light);
  border-radius: var(--radius-md);
  background: var(--bg-surface);
  font-size: 13px;
  color: var(--text-secondary);
  overflow: hidden;
}

.resume-panel.resumable {
  border-left: 3px solid var(--brand-primary);
}

.resume-panel > * + * {
  border-top: 1px solid var(--border-light);
}

.resume-bar {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 10px 16px;
  flex-wrap: wrap;
  padding: 10px 14px;
}

.resume-bar-main {
  flex: 1 1 420px;
  min-width: 0;
}

.resume-bar-head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 10px;
}

.resume-bar-head strong {
  font-size: 14px;
  color: var(--text-primary);
}

.gap-pills {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.gap-pill {
  display: inline-flex;
  align-items: center;
  padding: 1px 8px;
  border-radius: var(--radius-sm);
  background: var(--status-missing-bg);
  border: 1px solid var(--status-missing-bd);
  color: var(--status-missing);
  font-size: 12px;
  font-weight: 500;
  line-height: 1.5;
}

.resume-desc {
  margin: 5px 0 0;
  line-height: 1.55;
  color: var(--text-secondary);
  overflow-wrap: anywhere;
}

.resume-bar-actions {
  flex: 0 0 auto;
  display: flex;
  align-items: center;
}

.resume-bar-actions .el-button {
  margin: 0;
}

.blocked-bar {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 4px 10px;
  padding: 9px 14px;
  background: var(--bg-subtle);
  color: var(--text-secondary);
  line-height: 1.55;
}

.historical-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 14px;
  padding: 9px 14px;
  background: var(--brand-primary-soft);
  color: var(--text-secondary);
  line-height: 1.5;
}

.historical-main {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 4px 10px;
  min-width: 0;
}

.historical-main strong {
  color: var(--brand-primary);
  font-size: 13.5px;
}

.blocked-label {
  font-weight: 600;
  color: var(--text-primary);
  white-space: nowrap;
}

.blocked-text {
  min-width: 0;
  overflow-wrap: anywhere;
}

.attempts {
  min-width: 0;
}

.attempts-summary {
  padding: 9px 14px;
  cursor: pointer;
  font-weight: 600;
  color: var(--text-primary);
  user-select: none;
}

.attempts-summary:hover {
  background: var(--table-row-hover);
}

.attempts-summary:focus-visible {
  outline: 2px solid var(--brand-primary);
  outline-offset: -2px;
}

.attempt-table-wrap {
  width: 100%;
  max-width: 100%;
  max-height: 320px;
  overflow: auto;
  border-top: 1px solid var(--border-light);
}

.attempt-table {
  width: 100%;
  border-collapse: collapse;
  table-layout: fixed;
  text-align: left;
  line-height: 1.5;
}

.attempt-table th,
.attempt-table td {
  padding: 8px 10px;
  vertical-align: top;
  overflow-wrap: anywhere;
  border-bottom: 1px solid var(--border-light);
}

.attempt-table tbody tr:last-child td {
  border-bottom: 0;
}

.attempt-table th {
  position: sticky;
  top: 0;
  z-index: 1;
  background: var(--table-head-bg);
  color: var(--text-muted);
  font-size: 12px;
  font-weight: 500;
  white-space: nowrap;
}

.attempt-table tbody tr.is-current {
  background: var(--table-row-selected);
}

.col-seq {
  width: 54px;
  color: var(--text-muted);
  font-weight: 600;
  white-space: nowrap;
}

.col-status {
  width: 96px;
  white-space: nowrap;
}

.col-time {
  width: 23%;
}

.col-gaps {
  width: 18%;
}

.col-trace {
  width: auto;
}

.col-action {
  width: 108px;
  text-align: right;
  white-space: nowrap;
}

.attempt-table th.col-action {
  text-align: right;
}

.time-row {
  display: flex;
  align-items: baseline;
  gap: 5px;
  flex-wrap: wrap;
}

.time-end {
  margin-top: 2px;
  color: var(--text-muted);
}

.time-label {
  font-size: 11px;
  color: var(--text-muted);
}

.attempt-gaps {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.attempt-gap-item {
  font-size: 12px;
  color: var(--text-muted);
}

.attempt-gap-item.pending {
  color: var(--status-missing);
  font-weight: 500;
}

.col-trace :deep(.trace-number) {
  font-size: 12px;
  line-height: 1.5;
}

.muted {
  color: var(--text-muted);
}
</style>
