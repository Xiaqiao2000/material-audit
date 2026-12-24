<script setup lang="ts">
import { computed, ref } from 'vue'
import { ArrowDown, ArrowRight } from '@element-plus/icons-vue'
import type {
  AuditEvidenceIndex,
  AuditResultItem,
  AuditSnapshotFileRef,
  RulePointItem,
} from '@/api/types'
import {
  resolveEvidenceIndex,
  type ResolvedEvidenceIndexFileRef,
  type ResolvedEvidenceIndexRule,
} from '@/utils/evidenceIndex'

const props = withDefaults(
  defineProps<{
    evidenceIndex?: AuditEvidenceIndex | null
    points?: RulePointItem[]
    results?: AuditResultItem[]
    materials?: AuditSnapshotFileRef[]
  }>(),
  {
    evidenceIndex: null,
    points: () => [],
    results: () => [],
    materials: () => [],
  },
)

const emit = defineEmits<{
  (e: 'select-rule', payload: { pointId: string; code: string; title: string }): void
  (e: 'open-material', payload: { fileId: string; name: string }): void
}>()

const resolved = computed(() =>
  resolveEvidenceIndex(props.evidenceIndex, props.points, props.results, props.materials),
)

const expanded = ref(false)
const onlyIssueRules = ref(false)

const filteredRules = computed(() => {
  if (!onlyIssueRules.value) return resolved.value.rules
  return resolved.value.rules.filter((rule) => rule.hasIssue)
})

const issueRuleCount = computed(() =>
  resolved.value.rules.filter((rule) => rule.hasIssue).length,
)

function handleSelectRule(rule: ResolvedEvidenceIndexRule) {
  if (!rule.hasLink || !rule.pointId) return
  emit('select-rule', {
    pointId: rule.pointId,
    code: rule.code,
    title: rule.title,
  })
}

function handleOpenMaterial(fileRef: ResolvedEvidenceIndexFileRef) {
  if (!fileRef.resolved || !fileRef.fileId) return
  emit('open-material', {
    fileId: fileRef.fileId,
    name: fileRef.label,
  })
}
</script>

<template>
  <section
    v-if="resolved.state !== 'absent'"
    class="evidence-index"
    data-evidence-index-panel
    :data-evidence-index-state="resolved.state"
    aria-label="证据索引与同类材料对照"
  >
    <template v-if="resolved.state === 'unsupported'">
      <div class="unsupported" data-evidence-index-unsupported>
        <div class="head">
          <strong>证据索引与同类材料对照</strong>
          <span class="version-badge">版本暂未适配</span>
        </div>
        <p class="note">
          当前报告包含的证据索引版本（{{ resolved.version != null ? `v${resolved.version}` : '未知版本' }}）暂未适配，已跳过索引明细渲染，不影响原报告的全文核验覆盖范围与审核结论。
        </p>
      </div>
    </template>

    <template v-else>
      <div class="head" data-evidence-index-summary>
        <strong>证据索引与同类材料对照</strong>
        <div class="metrics tabular-nums">
          <span>纳入索引原片 <b>{{ resolved.sourceUnits }}</b> 个</span>
          <span class="sep" aria-hidden="true">·</span>
          <span>涉及文件 <b>{{ resolved.sourceFiles }}</b> 份</span>
          <span class="sep" aria-hidden="true">·</span>
          <span>规则归集 <b>{{ resolved.rules.length }}</b> 条</span>
          <span class="sep" aria-hidden="true">·</span>
          <span>同类交付分组 <b>{{ resolved.families.length }}</b> 组</span>
        </div>
        <div class="actions">
          <el-button
            data-evidence-index-toggle
            size="small"
            text
            type="primary"
            :aria-expanded="expanded"
            :icon="expanded ? ArrowDown : ArrowRight"
            @click="expanded = !expanded"
          >
            {{ expanded ? '收起索引明细' : '展开索引明细' }}
          </el-button>
        </div>
      </div>

      <p class="note" data-evidence-index-note>
        统计独立于全文核验覆盖率，仅反映证据索引与按规则归集、同类材料对照的分布情况，不作为审核结论或覆盖完成依据。
      </p>

      <div v-if="expanded" class="details">
        <div class="subsection" data-evidence-index-rules>
          <div class="subhead">
            <h4>按规则归集</h4>
            <span class="muted tabular-nums">
              共 {{ resolved.rules.length }} 条<template v-if="issueRuleCount > 0"> · 含冲突/待核 {{ issueRuleCount }} 条</template>
            </span>
            <div v-if="resolved.rules.length > 0" class="subhead-tools">
              <el-checkbox v-model="onlyIssueRules" size="small">只看冲突/待核</el-checkbox>
            </div>
          </div>

          <p v-if="resolved.rules.length === 0" class="empty-note">
            当前索引未记录按规则归集明细。
          </p>
          <p v-else-if="filteredRules.length === 0" class="empty-note">
            当前筛选条件下无含直接冲突或待核原片的规则。
          </p>
          <div v-else class="table-scroll">
            <table aria-label="按规则证据归集明细">
              <thead>
                <tr>
                  <th>审核规则</th>
                  <th class="num-col">已核原片</th>
                  <th class="num-col">相关原片（含同组上下文）</th>
                  <th class="num-col">直接冲突原片</th>
                  <th class="num-col">待核原片</th>
                  <th class="act-col">定位</th>
                </tr>
              </thead>
              <tbody>
                <tr
                  v-for="rule in filteredRules"
                  :key="rule.index"
                  data-evidence-index-rule
                >
                  <td>
                    <span v-if="rule.code" class="rule-code">{{ rule.code }}</span>
                    <span class="rule-title">{{ rule.title }}</span>
                  </td>
                  <td class="num-col tabular-nums">{{ rule.checkedUnits }}</td>
                  <td class="num-col tabular-nums">{{ rule.relatedUnits }}</td>
                  <td class="num-col tabular-nums">
                    <span :class="{ 'count-conflict': rule.conflictUnits > 0 }">
                      {{ rule.conflictUnits }}
                    </span>
                  </td>
                  <td class="num-col tabular-nums">
                    <span :class="{ 'count-uncertain': rule.uncertainUnits > 0 }">
                      {{ rule.uncertainUnits }}
                    </span>
                  </td>
                  <td class="act-col">
                    <el-button
                      v-if="rule.hasLink"
                      data-evidence-rule-jump
                      link
                      type="primary"
                      size="small"
                      @click="handleSelectRule(rule)"
                    >
                      定位明细
                    </el-button>
                    <span v-else class="muted">未关联结果</span>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>

        <div class="subsection" data-evidence-index-families>
          <div class="subhead">
            <h4>同类交付材料对照</h4>
            <span class="muted">仅统计交付材料各成员合计原片数，非业务结论</span>
          </div>

          <p v-if="resolved.families.length === 0" class="empty-note">
            当前报告未形成同类交付材料对照分组。
          </p>
          <div v-else class="family-list">
            <div
              v-for="family in resolved.families"
              :key="family.index"
              class="family-card"
              data-evidence-index-family
            >
              <div class="family-meta">
                <span class="family-index tabular-nums">分组 #{{ family.index }}</span>
                <div class="family-counts tabular-nums">
                  <span>共同原片 <b>{{ family.sharedUnits }}</b> 个</span>
                  <span class="sep" aria-hidden="true">·</span>
                  <span>差异原片 <b>{{ family.variantUnits }}</b> 个</span>
                </div>
              </div>
              <div class="family-files">
                <template v-for="(fileRef, idx) in family.fileRefs" :key="`${family.index}-${idx}-${fileRef.ref}`">
                  <button
                    v-if="fileRef.resolved && fileRef.fileId"
                    type="button"
                    class="material-chip interactive"
                    data-evidence-family-file
                    @click="handleOpenMaterial(fileRef)"
                  >
                    <span class="chip-ref tabular-nums">#{{ fileRef.ref }}</span>
                    <span class="chip-name">{{ fileRef.label }}</span>
                  </button>
                  <span
                    v-else-if="fileRef.resolved"
                    class="material-chip"
                  >
                    <span class="chip-ref tabular-nums">#{{ fileRef.ref }}</span>
                    <span class="chip-name">{{ fileRef.label }}</span>
                  </span>
                  <span
                    v-else
                    class="material-chip unresolved"
                  >
                    <span class="chip-name">{{ fileRef.label }}</span>
                  </span>
                </template>
                <span v-if="family.fileRefs.length === 0" class="muted">无关联交付材料成员</span>
              </div>
            </div>
          </div>
        </div>
      </div>
    </template>
  </section>
</template>

<style scoped>
.evidence-index {
  box-sizing: border-box;
  min-width: 0;
  max-width: 100%;
  border: 1px solid var(--border-light);
  border-radius: var(--radius-md);
  background: var(--bg-surface);
  font-size: 13px;
  padding: 8px 14px;
  color: var(--text-secondary);
}

.evidence-index[data-evidence-index-state='unsupported'] {
  border-left: 3px solid var(--status-incomplete);
}

.head,
.metrics,
.actions,
.subhead,
.family-meta,
.family-counts,
.family-files {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 12px;
}

.head strong {
  font-size: 14px;
  color: var(--text-primary);
  font-weight: 600;
}

.metrics {
  gap: 4px 8px;
  color: var(--text-secondary);
}

.metrics b,
.family-counts b {
  color: var(--text-primary);
  font-weight: 600;
}

.sep {
  color: var(--text-muted);
}

.actions {
  margin-left: auto;
  gap: 8px;
}

.actions .el-button {
  margin: 0;
}

.version-badge {
  display: inline-flex;
  align-items: center;
  padding: 1px 7px;
  font-size: 12px;
  border-radius: var(--radius-sm);
  color: var(--status-incomplete);
  background: var(--status-incomplete-bg);
  border: 1px solid var(--status-incomplete-bd);
}

.note {
  margin: 5px 0 0;
  font-size: 12px;
  color: var(--text-muted);
  line-height: 1.5;
}

.details {
  margin-top: 10px;
  padding-top: 10px;
  border-top: 1px solid var(--border-light);
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.subsection {
  min-width: 0;
}

.subhead {
  margin-bottom: 6px;
}

.subhead h4 {
  margin: 0;
  font-size: 13px;
  font-weight: 600;
  color: var(--text-primary);
}

.subhead-tools {
  margin-left: auto;
}

.muted {
  color: var(--text-muted);
  font-size: 12px;
}

.empty-note {
  margin: 4px 0 0;
  font-size: 12px;
  color: var(--text-muted);
  padding: 8px 10px;
  background: var(--bg-subtle);
  border-radius: var(--radius-sm);
}

.table-scroll {
  max-height: 280px;
  overflow: auto;
  max-width: 100%;
  border: 1px solid var(--border-light);
  border-radius: var(--radius-sm);
}

table {
  border-collapse: collapse;
  width: 100%;
  text-align: left;
  table-layout: fixed;
}

th,
td {
  padding: 6px 10px;
  overflow-wrap: anywhere;
  border-bottom: 1px solid var(--border-light);
  vertical-align: top;
  line-height: 1.45;
}

tbody tr:last-child td {
  border-bottom: none;
}

tbody tr:hover {
  background: var(--table-row-hover);
}

th {
  position: sticky;
  top: 0;
  z-index: 1;
  background: var(--table-head-bg);
  color: var(--text-muted);
  font-size: 12px;
  font-weight: 600;
}

th:nth-child(1) {
  width: 34%;
}
th:nth-child(2) {
  width: 11%;
}
th:nth-child(3) {
  width: 19%;
}
th:nth-child(4) {
  width: 12%;
}
th:nth-child(5) {
  width: 11%;
}
th:nth-child(6) {
  width: 13%;
}

.num-col {
  text-align: right;
}

.act-col {
  text-align: center;
}

.rule-code {
  display: inline-block;
  margin-right: 6px;
  padding: 0 5px;
  font-family: var(--font-mono);
  font-size: 12px;
  color: var(--brand-primary);
  background: var(--brand-primary-soft);
  border: 1px solid var(--brand-primary-border);
  border-radius: var(--radius-sm);
}

.rule-title {
  color: var(--text-primary);
}

.count-conflict {
  color: var(--status-fail);
  font-weight: 600;
}

.count-uncertain {
  color: var(--status-missing);
  font-weight: 600;
}

.family-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.family-card {
  border: 1px solid var(--border-light);
  border-radius: var(--radius-sm);
  padding: 8px 10px;
  background: var(--bg-canvas);
  min-width: 0;
}

.family-meta {
  justify-content: space-between;
  margin-bottom: 6px;
}

.family-index {
  font-size: 12px;
  font-weight: 600;
  color: var(--text-primary);
}

.family-counts {
  gap: 4px 8px;
  font-size: 12px;
}

.family-files {
  gap: 6px 8px;
}

.material-chip {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  max-width: 100%;
  padding: 3px 8px;
  border-radius: var(--radius-sm);
  border: 1px solid var(--border-light);
  background: var(--bg-surface);
  color: var(--text-secondary);
  font: inherit;
  font-size: 12px;
  line-height: 1.4;
  text-align: left;
  white-space: normal;
  overflow-wrap: anywhere;
}

.material-chip.interactive {
  cursor: pointer;
  color: var(--brand-primary);
  border-color: var(--brand-primary-border);
  background: var(--brand-primary-soft);
}

.material-chip.interactive:hover {
  border-color: var(--brand-primary);
  color: var(--brand-primary-hover);
}

.material-chip.interactive:focus-visible {
  outline: 2px solid var(--brand-primary);
  outline-offset: 1px;
}

.material-chip.unresolved {
  border-style: dashed;
  color: var(--text-muted);
  background: var(--bg-subtle);
}

.chip-ref {
  font-family: var(--font-mono);
  font-weight: 600;
  flex-shrink: 0;
}

.tabular-nums {
  font-variant-numeric: tabular-nums;
}
</style>
