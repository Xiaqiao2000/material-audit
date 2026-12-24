<script setup lang="ts">
import { computed } from 'vue'
import TraceNumber from './TraceNumber.vue'
import type { ModelIssue } from '@/api/types'
import { formatDateTime } from '@/utils/format'
import {
  DIAGNOSTIC_STATE_GUIDE,
  formatIssueDecision,
  formatIssueDetailLines,
  formatIssueGroup,
  formatIssueMessage,
  formatIssueTime,
  formatIssueTiming,
  formatModelStage,
  hasIssueDetailLines,
  isSelectionOrGroupDiagnostic,
  resolveDiagnosticCategory,
} from '@/utils/modelDiagnostics'

const props = withDefaults(
  defineProps<{
    traceId: string
    issues?: ModelIssue[] | null
    omitted?: number | null
    retries?: number | null
    defaultOpen?: boolean
    ariaLabel?: string
  }>(),
  {
    defaultOpen: false,
    ariaLabel: '审核排查信息',
  },
)

const rows = computed(() =>
  (props.issues ?? []).map((issue) => {
    const details = formatIssueDetailLines(issue)
    return {
      issue,
      stageLabel: formatModelStage(issue.stage),
      groupLabel: formatIssueGroup(issue),
      timingLabel: formatIssueTiming(issue),
      messageLabel: formatIssueMessage(issue),
      decisionLabel: formatIssueDecision(issue),
      categoryKey: resolveDiagnosticCategory(issue),
      details,
      hasDetails: hasIssueDetailLines(details),
    }
  }),
)

const hasSelectionOrGroupRows = computed(() =>
  rows.value.some((row) => isSelectionOrGroupDiagnostic(row.issue)),
)
</script>

<template>
  <section class="diagnostics" :aria-label="ariaLabel" data-model-diagnostics>
    <div class="diagnosis-head">
      <TraceNumber :value="traceId" />
      <span v-if="retries">实际重发 {{ retries }} 次</span>
    </div>
    <details v-if="rows.length" :key="traceId + ':' + defaultOpen" :open="defaultOpen">
      <summary data-diagnostics-summary>
        调用异常与重试过程明细 · {{ rows.length }} 条
        <span class="summary-hint">（单次调用过程记录，不代表整份审核最终失败）</span>
      </summary>
      <p class="process-note" data-diagnostics-process-note>
        此处仅记录单次模型调用异常或校验重试的过程明细，不代表整份审核最终失败；审核最终状态请以报告顶部结论为准。
      </p>
      <div v-if="hasSelectionOrGroupRows" class="state-guide" data-diagnostics-state-guide>
        <span v-for="item in DIAGNOSTIC_STATE_GUIDE" :key="item.key" class="state-guide-item" :data-state-guide="item.key">
          <strong>{{ item.label }}</strong>：{{ item.description }}
        </span>
      </div>
      <div class="issue-scroll">
        <table>
          <thead>
            <tr>
              <th>时间</th>
              <th>阶段</th>
              <th>尝试</th>
              <th>耗时 / 时限</th>
              <th>原因</th>
              <th>处理</th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="(row, index) in rows"
              :key="index"
              :data-validation-code="row.issue.validation_code || undefined"
              :data-diagnostic-category="row.categoryKey || undefined"
              :class="{ cancelled: row.issue.reason === 'other_group_failed' }"
            >
              <td :title="formatDateTime(row.issue.at)">{{ formatIssueTime(row.issue.at) }}</td>
              <td>
                <div>{{ row.stageLabel }}</div>
                <div v-if="row.groupLabel" class="stage-sub">{{ row.groupLabel }}</div>
              </td>
              <td>第 {{ row.issue.attempt }} 次</td>
              <td>{{ row.timingLabel }}</td>
              <td>
                <div class="issue-main">
                  <span v-if="row.issue.status" class="http">HTTP {{ row.issue.status }}</span>
                  {{ row.messageLabel }}
                </div>
                <div v-if="row.hasDetails" class="issue-details">
                  <span v-if="row.details.requestMeta" class="issue-meta">{{ row.details.requestMeta }}</span>
                  <span v-if="row.details.errorCategory" class="issue-tag">{{ row.details.errorCategory }}</span>
                  <span v-if="row.details.validationCode" class="issue-tag">{{ row.details.validationCode }}</span>
                  <span
                    v-if="row.details.diagnosticCategory"
                    class="issue-tag"
                    :class="row.categoryKey ? 'category-' + row.categoryKey : ''"
                  >
                    {{ row.details.diagnosticCategory }}
                  </span>
                  <span v-if="row.details.retryOrigin" class="issue-meta">{{ row.details.retryOrigin }}</span>
                </div>
              </td>
              <td>{{ row.decisionLabel }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <p v-if="omitted">更早的 {{ omitted }} 条请按排查编号查服务端日志。</p>
    </details>
  </section>
</template>

<style scoped>
.diagnostics {
  min-width: 0;
  width: 100%;
  max-width: 100%;
  box-sizing: border-box;
  overflow: hidden;
  background: var(--bg-surface, #fff);
  border: 1px solid var(--border-light, #dce2e9);
  border-radius: var(--radius-md, 6px);
  font-size: 13px;
}
.diagnosis-head {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 16px;
  align-items: center;
  justify-content: space-between;
  padding: 9px 14px;
  color: var(--text-muted);
}
summary {
  padding: 8px 14px;
  cursor: pointer;
  font-weight: 600;
  color: var(--text-primary, #18181b);
  border-top: 1px solid var(--border-light, #e4e8ed);
}
.summary-hint {
  font-weight: 400;
  font-size: 12px;
  color: var(--text-muted);
}
.process-note {
  margin: 0;
  padding: 8px 14px;
  font-size: 12px;
  line-height: 1.5;
  color: var(--text-secondary, #3f3f46);
  background: var(--bg-subtle, #f7f9fc);
  border-top: 1px solid var(--border-light, #e4e8ed);
}
.state-guide {
  display: flex;
  flex-wrap: wrap;
  gap: 6px 14px;
  padding: 7px 14px;
  font-size: 12px;
  line-height: 1.5;
  color: var(--text-muted);
  border-top: 1px solid var(--border-light, #e4e8ed);
  background: var(--bg-surface, #fff);
}
.state-guide-item strong {
  color: var(--text-secondary, #3f3f46);
  font-weight: 600;
}
.issue-tag.category-unrecognized {
  color: var(--status-missing, #925210);
  border-color: #e6c69c;
  background: #fdf6ec;
}
.issue-tag.category-receipt_incomplete {
  color: var(--text-secondary, #3f3f46);
}
.issue-scroll {
  max-height: 320px;
  overflow: auto;
}
table {
  width: 100%;
  border-spacing: 0;
  text-align: left;
  line-height: 1.55;
  font-variant-numeric: tabular-nums;
}
th,
td {
  padding: 9px 12px;
  vertical-align: top;
}
th {
  position: sticky;
  top: 0;
  background: var(--table-head-bg, #f5f7fa);
  color: var(--text-muted);
  font-weight: 500;
  white-space: nowrap;
}
td {
  border-top: 1px solid var(--border-light, #e4e8ed);
}
td:nth-child(1),
td:nth-child(3),
td:nth-child(4) {
  white-space: nowrap;
}
td:nth-child(2) {
  min-width: 9em;
  white-space: nowrap;
}
td:nth-child(5) {
  min-width: 12em;
  overflow-wrap: anywhere;
}
.stage-sub {
  font-size: 12px;
  color: var(--text-muted);
}
.http {
  color: var(--text-muted);
  white-space: nowrap;
  margin-right: 3px;
}
.issue-details {
  display: flex;
  flex-wrap: wrap;
  gap: 3px 8px;
  margin-top: 3px;
  font-size: 12px;
  line-height: 1.45;
  color: var(--text-muted);
}
.issue-tag {
  display: inline-flex;
  align-items: center;
  padding: 0 6px;
  border-radius: 3px;
  background: var(--bg-subtle, #f0f2f5);
  border: 1px solid var(--border-light, #dce2e9);
  color: var(--text-secondary, #3f3f46);
  overflow-wrap: anywhere;
}
.issue-meta {
  overflow-wrap: anywhere;
}
.cancelled,
.cancelled .issue-tag,
p {
  color: var(--text-muted);
}
p {
  margin: 8px 14px;
}
</style>
