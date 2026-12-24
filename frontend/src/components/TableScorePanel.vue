<script setup lang="ts">
import { computed, ref } from 'vue'
import { tableReviewIssues } from '@/utils/auditCoverage'
import {
  formatTableReviewProgress,
  hasPendingTables,
  isArithmeticScoreMode,
  isScoreLineIssue,
  isScoreLinePending,
  scoreLineSupportState,
} from '@/utils/tableReview'
import type { CitationItem, ScoreLine, TableReview, TableSymbol } from '@/api/types'

const props = defineProps<{ review: TableReview }>()
const emit = defineEmits<{ (e: 'citation', citation: CitationItem, references: CitationItem[], title: string): void }>()
function openSources(item: ScoreLine, ids: number[]) {
  const citations = item.citations ?? []
  const refs = ids.map(i => citations[i - 1]).filter((r): r is CitationItem => Boolean(r))
  if (refs[0]) emit('citation', refs[0], refs, '分批依据 · ' + item.cell)
}
function openSymbol(mark: TableSymbol, definition = false) {
  const refs = mark.legend ? [mark.legend, mark.example] : [mark.example]
  emit('citation', definition && mark.legend ? mark.legend : mark.example, refs, '第 ' + mark.column + ' 列 · ' + mark.symbol)
}
const onlyIssues = ref(false)
const single = computed(() => props.review.scope === 'document')
const arithmeticOnly = computed(() => isArithmeticScoreMode(props.review))
const types: Record<string, string> = {
  form: '表单', checklist: '检查表', ledger: '明细台账', other: '其他表格', score: '评分表', uncertain: '待核',
}
const tableHasPendingItems = (items?: ScoreLine[]) => Boolean(items?.some(i => isScoreLinePending(i)))
const nonScores = computed(() =>
  props.review.tables.filter(t => t.kind !== 'score' && t.state === 'complete' && !t.symbols?.length && !tableHasPendingItems(t.items)))
const visible = computed(() =>
  props.review.tables.filter(t => t.kind === 'score' || t.state !== 'complete' || t.symbols?.length || tableHasPendingItems(t.items)))
const rows = (lines: ScoreLine[] = []) => lines.filter(i => !onlyIssues.value || isScoreLineIssue(i, arithmeticOnly.value))
const checked = { support: '有佐证', conflict: '佐证矛盾', uncertain: '依据存疑' }
const counts = computed(() => tableReviewIssues(props.review))
const progress = computed(() => formatTableReviewProgress(props.review))
const hasPending = computed(() => hasPendingTables(props.review))
const hasAnyItems = computed(() => props.review.tables.some(t => Boolean(t.items?.length)))
const pendingAlertText = computed(() => {
  if (!hasPending.value) return ''
  if (progress.value.pendingTables > 0 && counts.value) return counts.value
  return counts.value ? `${counts.value} · 表格核验未完成` : '表格核验未完成'
})
</script>

<template>
  <details
    v-if="review.tables.length"
    class="score"
    data-score-panel
    :data-table-score-mode="review.score_mode || (single ? 'document' : 'evidence')"
  >
    <summary>
      <strong>表格与评分核验</strong>
      <span>{{ review.tables.length }} 张表</span>
      <span v-if="progress.text" data-table-review-progress>{{ progress.text }}</span>
      <b v-if="hasPending" class="alert" data-table-pending-alert>{{ pendingAlertText }}</b>
      <b v-else-if="counts" class="alert">{{ counts }}</b>
      <span class="show">查看明细</span>
    </summary>
    <div class="toolbar">
      <span v-if="single">单文档只核对表内分值。核实履约依据时，请将评分表与相关明细一起发起批量审核。</span>
      <span v-else-if="arithmeticOnly">本次只核对表内分值、档位与公式。按得分推导的等级仅供对照，不能证明原件已勾选该等级。</span>
      <span v-else>各表独立计算。按得分推导的等级仅供对照，不能证明原件已勾选该等级。</span>
      <el-checkbox v-if="review.total_items || hasAnyItems" v-model="onlyIssues" size="small">只看差异和疑点</el-checkbox>
    </div>
    <div v-for="t in visible" :key="t.file_id + t.id" class="group">
      <div class="line">
        <strong>{{ t.name }}</strong>
        <span>{{ t.position }}</span>
        <span v-if="t.symbols?.length">{{ types[t.kind || 'other'] }} · 符号作答</span>
        <span v-if="t.items?.length">{{ t.items.length }} 项</span>
        <strong v-if="t.computed != null">复算 {{ t.computed }} 分</strong>
        <span v-if="t.state !== 'complete' || tableHasPendingItems(t.items)" class="alert">待核</span>
      </div>
      <p v-for="warning in t.pending" :key="warning" class="alert">{{ warning }}</p>
      <p v-if="t.reason">{{ t.reason }}</p>
      <div v-if="t.symbols?.length" class="symbols" data-table-symbols>
        <p>按原表列和合并起点统计，图例中的示例不计入作答。符号含义以本表为准。</p>
        <div v-for="mark in t.symbols" :key="mark.column + mark.symbol" class="symbol" data-table-symbol>
          <strong>第 {{ mark.column }} 列「{{ mark.symbol }}」 · {{ mark.rows.length }} 处</strong>
          <span v-if="!mark.legend" class="alert">图例待核</span>
          <span v-else-if="single">图例 {{ mark.legend.cell }} · {{ mark.legend.quote }}</span>
          <button v-else type="button" @click="openSymbol(mark, true)">图例 {{ mark.legend.cell }} · {{ mark.legend.quote }}</button>
          <button v-if="!single" type="button" @click="openSymbol(mark)">查看首处 {{ mark.example.cell }}</button>
          <details>
            <summary>全部行号</summary>
            <p>{{ mark.rows.join('、') }}</p>
          </details>
        </div>
      </div>
      <details v-if="t.columns?.length" class="mapping" data-score-columns>
        <summary>{{ t.calculation === 'weighted' ? '按权重折算' : '按实得分累加' }} · {{ t.columns.length }} 组计分列 · 查看对应关系</summary>
        <p v-if="t.headers?.length">表头在第 {{ t.headers.join('、') }} 行</p>
        <p v-for="col in t.columns" :key="col.actual">第 {{ col.item }} 列「{{ col.item_header }}」 → 第 {{ col.actual }} 列「{{ col.actual_header }}」 · {{ col.count }} 项</p>
        <p v-if="t.other_numeric_columns?.length">未参加计分的数值列为第 {{ t.other_numeric_columns.join('、') }} 列</p>
      </details>
      <div v-if="t.totals?.length" class="totals">
        <template v-for="v in t.totals" :key="v.cell">
          <span v-if="single">{{ v.kind }} {{ v.cell }}　填报 {{ v.recorded || '待核' }} / 复算 {{ v.computed }}
            <span v-if="v.formula"> · {{ v.formula_matches ? '引用一致' : '引用有误' }}</span>
          </span>
          <button v-else-if="v.citation" type="button" :class="{ error: v.differences?.length }"
            @click="$emit('citation', v.citation, [v.citation], v.kind + ' · ' + v.cell)">
            {{ v.kind }} {{ v.cell }}　填报 {{ v.recorded || '待核' }} / 复算 {{ v.computed }}
            <span v-if="v.formula"> · {{ v.formula_matches ? '引用一致' : '引用有误' }}</span>
          </button>
        </template>
      </div>
      <p v-for="msg in t.differences" :key="msg" class="alert">{{ msg }}</p>
      <div v-if="rows(t.items).length" class="scroll">
        <table aria-label="分项评分核验">
          <thead><tr><th>指标与条件</th><th>实得 / 上限</th><th>等级及来源</th><th v-if="!arithmeticOnly">佐证核对</th><th>定位</th></tr></thead>
          <tbody>
            <tr
              v-for="item in rows(t.items)"
              :key="item.cell"
              data-score-line
              :data-score-line-pending="isScoreLinePending(item) ? 'true' : undefined"
            >
              <td><small v-if="item.group">{{ item.group }} · {{ item.group_cell }}</small>{{ item.item }}</td>
              <td>
                <strong>{{ item.actual }} / {{ item.limit }}</strong>
                <small>{{ item.cell }}</small>
                <small v-if="item.limit_quote">上限原文 {{ item.limit_quote }}</small>
                <small v-if="item.deduction">扣 {{ item.deduction }} 分</small>
                <small v-if="item.weight">权重 {{ item.weight }}% · 折算 {{ item.weighted }}</small>
              </td>
              <td>
                <span v-if="item.level">{{ item.level }} · {{ item.level_source === 'selected' ? '原表填写' : '按分推导' }}</span>
                <span v-else>{{ item.levels?.length ? '无法唯一对应' : '按指标计分' }}</span>
                <small v-if="item.levels?.length">{{ item.levels.map(x => x.label + ' ' + x.score).join(' / ') }}</small>
                <small v-for="msg in item.differences" :key="msg" class="alert">{{ msg }}</small>
                <small v-if="arithmeticOnly && isScoreLinePending(item)" class="alert" data-score-line-pending-badge>
                  待核{{ item.reason ? ' · ' + item.reason : '' }}
                </small>
              </td>
              <td v-if="!arithmeticOnly">
                <strong v-if="scoreLineSupportState(item).pending" class="alert" data-score-line-pending-badge>{{ scoreLineSupportState(item).label }}</strong>
                <strong v-else :class="{ alert: scoreLineSupportState(item).alert }">{{ scoreLineSupportState(item).label }}</strong>
                <div>{{ item.reason }}</div>
                <details v-if="item.observations?.length" data-score-observations>
                  <summary>查看 {{ item.observations.length }} 批原判断</summary>
                  <p v-for="o in item.observations" :key="o.batch">
                    第 {{ o.batch }} 批 · {{ checked[o.judgment] }}　{{ o.reason }}
                    <button v-if="o.evidence_refs.length" type="button" @click="openSources(item, o.evidence_refs)">本批依据</button>
                  </p>
                </details>
              </td>
              <td>
                <template v-if="item.citations?.length">
                  <details v-if="single">
                    <summary>表内原文</summary>
                    <p v-for="ref in item.citations" :key="ref.cell">{{ ref.cell }} · {{ ref.quote }}</p>
                  </details>
                  <el-button v-else size="small" text type="primary" @click="$emit('citation', item.citations[0]!, item.citations, (arithmeticOnly ? '表内原文 · ' : '评分依据 · ') + item.cell)">
                    原文 {{ item.citations.length }} 处
                  </el-button>
                </template>
                <span v-else>—</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <p v-else-if="t.items?.length">没有符合筛选条件的分项。</p>
    </div>
    <details v-if="nonScores.length" class="mapping">
      <summary>查看未计分的 {{ nonScores.length }} 张表及判断依据</summary>
      <p v-for="t in nonScores" :key="t.file_id + t.id">{{ t.name }} · {{ t.position }} · {{ types[t.kind || 'other'] }} · {{ t.reason }}
        <span v-if="t.other_numeric_columns?.length">（数值列 {{ t.other_numeric_columns.join('、') }}）</span>
      </p>
    </details>
  </details>
</template>

<style scoped>
.score { font-size: 13px; color: var(--text-secondary); border: 1px solid var(--border-light); background: var(--bg-surface);
  border-radius: var(--radius-md); padding: 8px 14px; min-width: 0; overflow-wrap: anywhere; font-variant-numeric: tabular-nums; }
.mapping { max-height: 230px; overflow: auto; margin-top: 4px; font-size: 12px; }
.symbols { margin: 6px 0; max-height: 260px; overflow: auto; }
.symbol { display: flex; align-items: baseline; flex-wrap: wrap; gap: 5px 14px; margin: 6px 0; }
.symbol button { white-space: normal; overflow-wrap: anywhere; text-align: left; }
.symbol details { max-width: 100%; }
.symbol summary, .mapping summary, td summary { color: var(--brand-primary); }
summary { cursor: pointer; line-height: 24px; }
summary > * { margin-right: 14px; }
strong { color: var(--text-primary); font-weight: 600; }
.show { color: var(--brand-primary); }
.score[open] .show { display: none; }
.toolbar, .line, .totals { display: flex; flex-wrap: wrap; align-items: center; gap: 5px 14px; }
.toolbar { justify-content: space-between; font-size: 12px; }
.group { margin-top: 8px; padding: 10px 0 4px; border-top: 1px solid var(--border-light); }
p { margin: 4px 0; }
.totals { gap: 6px; margin: 8px 0; }
button { cursor: pointer; font: inherit; border: 1px solid var(--border-light); border-radius: 4px;
  color: var(--brand-primary); padding: 4px 8px; background: var(--bg-surface); }
button:hover { border-color: currentColor; }
.scroll { max-height: min(52vh, 540px); overflow: auto; margin: 8px 0; }
table { width: 100%; min-width: 750px; table-layout: fixed; border-spacing: 0; line-height: 1.55; }
th, td { text-align: left; padding: 7px; vertical-align: top; border-bottom: 1px solid var(--border-light); white-space: pre-line; }
th { background: var(--el-fill-color-light); position: sticky; top: 0; z-index: 1; }
th:nth-child(1) { width: 28%; }
th:nth-child(2) { width: 14%; }
th:nth-child(3) { width: 20%; }
th:last-child { width: 105px; }
small { display: block; font-size: 12px; color: var(--text-secondary); }
.alert, button.error { color: var(--status-missing); }
</style>
