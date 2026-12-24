<script setup lang="ts">
import { computed } from 'vue'
import TraceNumber from './TraceNumber.vue'
import type { ContractDraft } from '@/api/contractRules'
import { formatDateTime } from '@/utils/format'
import {
  formatIssueDecision,
  formatIssueDetailLines,
  formatIssueGroup,
  formatIssueTime,
  formatIssueTiming,
  formatModelStage,
  hasIssueDetailLines,
} from '@/utils/modelDiagnostics'

const props = defineProps<{ draft: ContractDraft }>()
const failed = computed(() => ['failed', 'interrupted'].includes(props.draft.status))
const rows = computed(() =>
  (props.draft.model_issues ?? []).map((issue) => {
    const details = formatIssueDetailLines(issue)
    return {
      issue,
      positionLabel: formatIssueGroup(issue) || formatModelStage(issue.stage),
      timingLabel: formatIssueTiming(issue),
      decisionLabel: formatIssueDecision(issue),
      details,
      hasDetails: hasIssueDetailLines(details),
    }
  }),
)
</script>

<template>
  <section class="diagnostics" aria-label="生成规则排查信息">
    <div class="diagnosis-head">
      <TraceNumber :value="draft.id" />
      <span v-if="draft.model_retries">实际重发 {{ draft.model_retries }} 次</span>
    </div>
    <details v-if="rows.length" :key="draft.id + failed" :open="failed">
      <summary>失败与重试明细 · {{ rows.length }} 条</summary>
      <div class="issue-scroll">
        <table>
          <thead>
            <tr><th>时间</th><th>条款组</th><th>尝试</th><th>耗时 / 时限</th><th>原因</th><th>处理</th></tr>
          </thead>
          <tbody>
            <tr v-for="(row, index) in rows" :key="index" :class="{ cancelled: row.issue.reason === 'other_group_failed' }">
              <td :title="formatDateTime(row.issue.at)">{{ formatIssueTime(row.issue.at) }}</td>
              <td>{{ row.positionLabel }}</td>
              <td>第 {{ row.issue.attempt }} 次</td>
              <td>{{ row.timingLabel }}</td>
              <td>
                <div class="issue-main">
                  <span v-if="row.issue.status" class="http">HTTP {{ row.issue.status }}</span>
                  {{ row.issue.message }}
                </div>
                <div v-if="row.hasDetails" class="issue-details">
                  <span v-if="row.details.requestMeta" class="issue-meta">{{ row.details.requestMeta }}</span>
                  <span v-if="row.details.errorCategory" class="issue-tag">{{ row.details.errorCategory }}</span>
                  <span v-if="row.details.validationCode" class="issue-tag">{{ row.details.validationCode }}</span>
                  <span v-if="row.details.retryOrigin" class="issue-meta">{{ row.details.retryOrigin }}</span>
                </div>
              </td>
              <td>{{ row.decisionLabel }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <p v-if="draft.model_issues_omitted">更早的 {{ draft.model_issues_omitted }} 条请按排查编号查服务端日志。</p>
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
  background: var(--bg-surface, var(--surface, #fff));
  border: 1px solid var(--border-light, var(--border-color, #dce2e9));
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
  border-top: 1px solid var(--border-light, var(--border-color, #e4e8ed));
}
.issue-scroll { max-height: 320px; overflow: auto; }
table {
  width: 100%;
  border-spacing: 0;
  text-align: left;
  line-height: 1.55;
  font-variant-numeric: tabular-nums;
}
th, td { padding: 9px 12px; vertical-align: top; }
th {
  position: sticky;
  top: 0;
  background: var(--table-head-bg, var(--surface-muted, #f5f7fa));
  color: var(--text-muted);
  font-weight: 500;
  white-space: nowrap;
}
td { border-top: 1px solid var(--border-light, var(--border-color, #e4e8ed)); }
td:nth-child(-n+3) { white-space: nowrap; }
td:nth-child(4) { white-space: nowrap; }
td:nth-child(5) { min-width: 11em; overflow-wrap: anywhere; }
.http { color: var(--text-muted); white-space: nowrap; margin-right: 3px; }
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
.issue-meta { overflow-wrap: anywhere; }
.cancelled, .cancelled .issue-tag, p { color: var(--text-muted); }
p { margin: 8px 14px; }
</style>
