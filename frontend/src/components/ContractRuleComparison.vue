<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import ListPagination from '@/components/ListPagination.vue'
import { DEFAULT_LIST_PAGE_SIZE } from '@/utils/listPagination'
import { ArrowDown, ArrowRight, Search } from '@element-plus/icons-vue'
import {
  relationLabels,
  type ContractDraft,
  type ContractRow,
  type Decision,
} from '@/api/contractRules'

const props = defineProps<{ draft: ContractDraft }>()
const decisions = defineModel<Record<string, Decision>>('decisions', { required: true })
const emit = defineEmits<{ acceptCovered: [] }>()
const tab = ref<'clauses' | 'unmatched'>('clauses')
const category = ref('all')
const query = ref('')
const page = ref(1)
const expanded = ref('')
const tableScroll = ref<HTMLElement>()
const perPage = ref(DEFAULT_LIST_PAGE_SIZE)
const points = computed(() => new Map(props.draft.base_points.map((p) => [p.id, p])))
const actionLabels = { accept: '采纳', edit: '修改后采纳', ignore: '忽略' }
const actionButtons = [
  { key: 'accept', label: '采纳' },
  { key: 'edit', label: '修改' },
  { key: 'ignore', label: '忽略' },
] as const
const sourceRows = computed(() => props.draft.rows ?? [])
const rowNumbers = computed(() => new Map(sourceRows.value.map((row, i) => [row.id, i + 1])))
const resultCategory = (row: ContractRow) => row.verified ? row.relation : 'unverified'
const resultFilters = computed(() => {
  const choices = { ...relationLabels, unverified: '待核实' }
  return Object.entries(choices).map(([key, label]) => ({
    key, label, count: sourceRows.value.filter(row => resultCategory(row) === key).length,
  })).filter(item => item.count > 0)
})
const requestedRow = computed(() => /^#\d+$/.test(query.value.trim())
  ? Number(query.value.trim().slice(1)) : undefined)
const uncovered = computed(() =>
  (props.draft.unmatched ?? []).flatMap((id) => {
    const p = points.value.get(id)
    return p ? [p] : []
  }),
)
function linkedPoint(row: ContractRow) {
  return points.value.get(row.target_id ?? '')
}
function effectiveRelation(row: ContractRow) {
  const decision = decisions.value[row.id]
  return (decision?.action === 'edit' && decision.relation) || row.relation
}
function needsNote(row: ContractRow) {
  const action = decisions.value[row.id]?.action
  return (
    (action === 'accept' || action === 'edit') &&
    (row.relation === 'conflict' || effectiveRelation(row) === 'conflict')
  )
}
function matches(...values: (string | undefined)[]) {
  const term = query.value.trim().toLowerCase()
  return !term || values.some((value) => value?.toLowerCase().includes(term))
}
const filteredRows = computed(() =>
  sourceRows.value.filter((row) => {
    if (category.value !== 'all' && resultCategory(row) !== category.value) return false
    if (requestedRow.value !== undefined) return rowNumbers.value.get(row.id) === requestedRow.value
    const p = points.value.get(row.target_id ?? '')
    return matches(
      row.title,
      row.quote,
      row.standard,
      row.difference,
      row.citation?.locator_label,
      p?.code,
      p?.title,
      p?.standard,
    )
  }),
)
const filteredRules = computed(() =>
  uncovered.value.filter((p) => matches(p.code, p.title, p.standard)),
)
const total = computed(() =>
  tab.value === 'clauses' ? filteredRows.value.length : filteredRules.value.length,
)
const pageStart = computed(() => (page.value - 1) * perPage.value)
const pageRows = computed(() =>
  filteredRows.value.slice(pageStart.value, pageStart.value + perPage.value),
)
const pageRules = computed(() =>
  filteredRules.value.slice(pageStart.value, pageStart.value + perPage.value),
)
const availableCovered = computed(() =>
  sourceRows.value.some(
    (r) => r.verified && r.relation === 'covered' && !decisions.value[r.id]?.action,
  ),
)
watch([query, category, tab, perPage], () => {
  page.value = 1
}, { flush: 'sync' })
watch([page, query, category, tab, perPage], () => {
  expanded.value = ''
  tableScroll.value?.scrollTo({ top: 0 })
})
function toggle(id: string) {
  expanded.value = expanded.value === id ? '' : id
}
function changeDecision(row: ContractRow, action: Decision['action']) {
  const decision = decisions.value[row.id]
  if (!props.draft.can_confirm || !decision || (!row.verified && action !== 'ignore')) return
  decision.action = decision.action === action ? '' : action
  if (decision.action === 'edit' || needsNote(row)) expanded.value = row.id
  else if (expanded.value === row.id) expanded.value = ''
}
function toggleTab(next: 'clauses' | 'unmatched') {
  if (next !== tab.value) {
    tab.value = next
    query.value = ''
  }
}
</script>

<template>
  <section class="comparison-panel" aria-label="合同条款与已有规则对照">
    <div class="table-tools">
      <div class="partition" role="group" aria-label="核查范围">
        <button type="button" :aria-pressed="tab === 'clauses'" @click="toggleTab('clauses')">
          合同条款 <b>{{ sourceRows.length }}</b>
        </button>
        <button type="button" :aria-pressed="tab === 'unmatched'" @click="toggleTab('unmatched')">
          合同未定位的规则 <b>{{ uncovered.length }}</b>
        </button>
      </div>
      <div class="filters">
        <el-input
          v-model="query"
          :prefix-icon="Search"
          clearable
          :placeholder="tab === 'clauses' ? '搜索条款、原文或 #序号' : '搜索规则编号或内容'"
          aria-label="搜索对照表"
          class="search"
        />
        <div v-if="tab === 'clauses' && resultFilters.length" class="partition results"
          role="group" aria-label="筛选比对结果">
          <button type="button" :aria-pressed="category === 'all'" @click="category = 'all'">全部</button>
          <button v-for="item in resultFilters" :key="item.key" type="button"
            :aria-pressed="category === item.key" @click="category = item.key">
            {{ item.label }} <b>{{ item.count }}</b>
          </button>
        </div>
      </div>
    </div>
    <div v-if="tab === 'clauses'" class="table-scroll" ref="tableScroll">
      <table class="comparison-table" aria-label="合同条款对照表">
        <colgroup>
          <col class="contract-col" />
          <col class="rule-col" />
          <col class="result-col" />
          <col class="action-col" />
        </colgroup>
        <thead>
          <tr>
            <th scope="col">合同条款与原文</th>
            <th scope="col">已有规则 / 拟用标准</th>
            <th scope="col">AI 比对结果</th>
            <th scope="col">经理处理</th>
          </tr>
        </thead>
        <tbody>
          <template v-for="row in pageRows" :key="row.id">
            <tr
              class="clause-row"
              :class="{ selected: expanded === row.id }"
              @click="toggle(row.id)"
            >
              <th scope="row">
                <button
                  class="open-row"
                  type="button"
                  :aria-expanded="expanded === row.id"
                  @click.stop="toggle(row.id)"
                >
                  <el-icon><ArrowDown v-if="expanded === row.id" /><ArrowRight v-else /></el-icon>
                  <span class="row-number">#{{ rowNumbers.get(row.id) }}</span>
                  <span>{{ row.title || '未命名条款' }}</span>
                </button>
                <div class="source-copy">
                  <span class="locator">{{ row.citation?.locator_label || '原文未定位' }}</span>
                  <p :class="{ clamp: expanded !== row.id }" class="quote">
                    {{ row.quote || '无可展示引文' }}
                  </p>
                </div>
              </th>
              <td class="rule-cell">
                <template v-if="linkedPoint(row)"
                  ><span class="code">{{ linkedPoint(row)?.code }}</span
                  ><strong>{{ linkedPoint(row)?.title }}</strong>
                  <p :class="{ clamp: expanded !== row.id }">
                    {{ linkedPoint(row)?.standard }}
                  </p></template
                >
                <template v-else>
                  <small class="muted">拟用标准</small>
                  <p :class="{ clamp: expanded !== row.id }">{{ row.standard || '未关联已有规则' }}</p>
                </template>
              </td>
              <td>
                <span class="relation" :class="row.verified ? row.relation : 'unverified'">
                  {{ row.verified ? relationLabels[row.relation] : '待核实' }}</span
                >
                <small v-if="!row.verified" class="validation">引用或关联未通过校验</small>
              </td>
              <td class="action-cell" @click.stop>
                <div v-if="draft.can_confirm && decisions[row.id]" class="decision-buttons"
                  role="group" :aria-label="row.title + '的经理处理'">
                  <button v-for="action in actionButtons" :key="action.key" type="button"
                    :class="action.key" :aria-pressed="decisions[row.id].action === action.key"
                    :disabled="!row.verified && action.key !== 'ignore'"
                    :title="!row.verified && action.key !== 'ignore' ? '引用或关联未通过校验' :
                      decisions[row.id].action === action.key ? '再次点击取消选择' : actionLabels[action.key]"
                    @click="changeDecision(row, action.key)">{{ action.label }}</button>
                </div>
                <span v-else>{{
                  row.decision?.action ? actionLabels[row.decision.action] : '待处理'
                }}</span>
              </td>
            </tr>
            <tr v-if="expanded === row.id" class="details-row">
              <td colspan="4">
                <div class="detail-form">
                  <details v-if="row.context">
                    <summary>查看原文上下文</summary>
                    <pre>{{ row.context }}</pre>
                  </details>
                  <dl>
                    <dt>差异说明</dt>
                    <dd>{{ row.difference || '未提供' }}</dd>
                    <dt>拟用标准</dt>
                    <dd>{{ row.standard || '未提供' }}</dd>
                  </dl>
                  <el-form v-if="draft.can_confirm && decisions[row.id]" label-position="top">
                    <template v-if="decisions[row.id].action === 'edit'">
                      <div class="edit-links">
                        <el-form-item label="比对关系">
                          <el-radio-group v-model="decisions[row.id].relation" size="small"
                            @change="(value: string | number | boolean) => { if (value === 'new') decisions[row.id].target_id = '' }">
                            <el-radio-button v-for="(label, key) in relationLabels" :key="key" :value="key">
                              {{ label }}
                            </el-radio-button>
                          </el-radio-group>
                        </el-form-item>
                        <el-form-item
                          v-if="decisions[row.id].relation !== 'new'"
                          label="关联已有规则"
                          ><el-select
                            v-model="decisions[row.id].target_id"
                            filterable
                            placeholder="请选择已有规则"
                          >
                            <el-option
                              v-for="p in draft.base_points"
                              :key="p.id"
                              :value="p.id"
                              :label="p.code + ' · ' + p.title"
                            /> </el-select
                        ></el-form-item>
                      </div>
                      <el-form-item label="修改后的项目核验标准"
                        ><el-input
                          v-model="decisions[row.id].standard"
                          type="textarea"
                          :autosize="{ minRows: 2, maxRows: 8 }"
                      /></el-form-item>
                    </template>
                    <el-form-item v-if="needsNote(row)" label="冲突处理依据"
                      ><el-input
                        v-model="decisions[row.id].note"
                        placeholder="说明采用的口径及依据"
                    /></el-form-item>
                  </el-form>
                  <dl v-if="row.decision?.action === 'edit' || row.decision?.note">
                    <template v-if="row.decision.relation"
                      ><dt>确认关系</dt>
                      <dd>{{ relationLabels[row.decision.relation] }}</dd></template
                    >
                    <template v-if="row.decision.target_id"
                      ><dt>确认关联</dt>
                      <dd>
                        {{ points.get(row.decision.target_id)?.code }} ·
                        {{ points.get(row.decision.target_id)?.title }}
                      </dd></template
                    >
                    <template v-if="row.decision.standard"
                      ><dt>确认标准</dt>
                      <dd>{{ row.decision.standard }}</dd></template
                    ><template v-if="row.decision.note"
                      ><dt>处理依据</dt>
                      <dd>{{ row.decision.note }}</dd></template
                    >
                  </dl>
                </div>
              </td>
            </tr>
          </template>
          <tr v-if="!pageRows.length">
            <td colspan="4" class="empty">当前条件下没有合同条款</td>
          </tr>
        </tbody>
      </table>
    </div>
    <template v-else>
      <p class="reverse-note">这些规则保留为内部检查项。判定供应商违约时需另有明确的合同依据。</p>
      <div class="table-scroll" ref="tableScroll">
      <table class="comparison-table unmatched-table" aria-label="合同未定位的已有规则">
        <thead>
          <tr>
            <th scope="col">合同原文</th>
            <th scope="col">已有审核规则</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="p in pageRules" :key="p.id">
            <td class="muted">本次比对未定位</td>
            <td class="rule-cell">
              <span class="code">{{ p.code }}</span><strong>{{ p.title }}</strong>
              <p>{{ p.standard }}</p>
            </td>
          </tr>
          <tr v-if="!pageRules.length">
            <td colspan="2" class="empty">当前条件下没有规则</td>
          </tr>
        </tbody>
      </table>
      </div>
    </template>
    <div class="table-bottom">
      <el-button
        v-if="draft.can_confirm && tab === 'clauses'"
        size="small"
        :disabled="!availableCovered"
        @click="emit('acceptCovered')"
        >采纳已覆盖项</el-button
      >
      <ListPagination v-model:page="page" v-model:size="perPage" :total="total" />
    </div>
  </section>
</template>

<style scoped>
.comparison-panel {
  min-width: 0;
  border: 1px solid var(--border-light);
  border-radius: 6px;
  background: var(--bg-surface);
  overflow: hidden;
}
.table-tools,
.table-bottom,
.filters,
.partition {
  display: flex;
  align-items: center;
  gap: 8px;
}
.table-tools,
.table-bottom {
  padding: 10px 14px;
  justify-content: space-between;
  flex-wrap: wrap;
}
.partition {
  gap: 2px;
  padding: 2px;
  background: #f4f7f9;
  border: 1px solid var(--border-light);
  border-radius: 4px;
}
.partition button,
.open-row {
  color: var(--text-primary);
  font: inherit;
  cursor: pointer;
  background: none;
  border: 0;
}
.partition button {
  padding: 5px 9px;
  font-size: 13px;
  border: 1px solid transparent;
  border-radius: 3px;
  white-space: nowrap;
}
.partition button[aria-pressed='true'] {
  color: var(--brand-primary);
  border-color: var(--border-light);
  background: #fff;
  font-weight: 600;
}
.partition b,
.code,
.locator {
  font-variant-numeric: tabular-nums;
}
.partition b {
  margin-left: 2px;
}
.search {
  width: 210px;
}
.filters, .results {
  flex-wrap: wrap;
}
.results button {
  padding-inline: 7px;
  font-size: 12px;
}
.row-number {
  color: var(--text-muted);
  font-size: 12px;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.table-scroll {
  overflow: auto;
  scroll-padding-top: 40px;
  max-height: clamp(320px, 55vh, 720px);
}
.table-scroll thead th {
  position: sticky;
  top: 0;
  background: #f4f7fa;
  z-index: 1;
  box-shadow: 0 1px var(--border-light);
}
.comparison-table {
  width: 100%;
  table-layout: fixed;
  border-collapse: collapse;
  font-size: 13px;
  line-height: 1.55;
  color: var(--text-primary);
}
.comparison-table:not(.unmatched-table) { min-width: 790px; }
.result-col { width: 134px; }
.action-col { width: 178px; }
.comparison-table thead {
  background: #f4f7fa;
}
.comparison-table th,
.comparison-table td {
  text-align: left;
  vertical-align: top;
  border-top: 1px solid var(--border-light);
  padding: 11px 14px;
  overflow-wrap: anywhere;
}
.comparison-table thead th {
  font-size: 12px;
  letter-spacing: 0.02em;
  color: var(--text-secondary);
  padding-block: 8px;
  font-weight: 600;
}
.comparison-table td + td,
.comparison-table th + td,
.comparison-table th + th {
  border-left: 1px solid #e6ebf0;
}
.clause-row {
  cursor: pointer;
}
.clause-row:hover {
  background: #f8fafd;
}
.clause-row.selected {
  background: #f3f6fc;
}
.clause-row.selected th:first-child {
  box-shadow: inset 3px 0 var(--brand-primary);
}
.clause-row.selected .quote,
.clause-row.selected .rule-cell p {
  max-height: 9em;
  overflow: auto;
}
.open-row {
  display: flex;
  align-items: baseline;
  text-align: left;
  padding: 0;
  font-weight: 650;
  gap: 6px;
  line-height: 1.5;
}
.open-row .el-icon {
  flex: none;
  align-self: flex-start;
  margin-top: 4px;
  font-size: 11px;
  color: var(--brand-primary);
}
.source-copy {
  margin-left: 17px;
}
.locator,
.code {
  color: var(--brand-primary);
  font-size: 11.5px;
  font-weight: 550;
}
.rule-cell strong {
  display: block;
  font-weight: 600;
}
.code {
  display: block;
}
.comparison-table p {
  margin: 3px 0 0;
  color: var(--text-secondary);
  font-weight: 400;
  white-space: pre-line;
}
.clamp {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
.relation {
  display: inline-block;
  font-size: 12px;
  font-weight: 550;
  border-radius: 3px;
  padding: 1px 6px;
  background: #edf1f5;
  color: #475467;
}
.relation.covered {
  background: #eaf4ee;
  color: #23724b;
}
.relation.partial {
  background: #edf1fa;
  color: #3c5287;
}
.relation.new {
  background: #f1edfa;
  color: #654592;
}
.relation.conflict,
.relation.unverified {
  background: #fff2dd;
  color: #875313;
}
.validation,
.muted,
.reverse-note {
  color: var(--text-muted);
}
.validation {
  display: block;
  margin-top: 4px;
  font-size: 11px;
}
.action-cell { cursor: default; }
.decision-buttons { display: flex; gap: 5px; }
.decision-buttons button {
  flex: 1;
  border: 1px solid #cbd3df;
  background: #fff;
  color: var(--text-secondary);
  border-radius: 4px;
  font: inherit;
  font-size: 12px;
  font-weight: 550;
  line-height: 26px;
  padding: 0 4px;
  cursor: pointer;
  white-space: nowrap;
}
.decision-buttons button:enabled:hover,
.decision-buttons button:focus-visible {
  border-color: var(--brand-primary);
  color: var(--brand-primary);
  background: var(--brand-primary-soft);
}
.decision-buttons button:disabled { color: #838993; background: #f4f5f7; cursor: not-allowed; }
.decision-buttons button[aria-pressed="true"] {
  background: var(--brand-primary);
  border-color: var(--brand-primary);
  color: #fff;
}
.decision-buttons .accept[aria-pressed="true"] { background: #20744b; border-color: #20744b; }
.decision-buttons .ignore[aria-pressed="true"] { background: #526074; border-color: #526074; }
.decision-buttons button[aria-pressed="true"]:hover { color: #fff; filter: brightness(.93); }
.details-row > td {
  padding: 0;
}
.detail-form {
  padding: 14px 20px 14px 31px;
  border-left: 3px solid var(--brand-primary-border);
  background: #f8fafd;
}
.detail-form dl {
  display: grid;
  grid-template-columns: 80px minmax(0, 1fr);
  gap: 7px 12px;
  margin: 8px 0;
}
.detail-form dt {
  color: var(--text-muted);
}
.detail-form dd {
  margin: 0;
  white-space: pre-wrap;
}
.detail-form summary {
  cursor: pointer;
  color: var(--brand-primary);
  font-size: 12px;
}
.detail-form pre {
  max-height: 250px;
  overflow: auto;
  white-space: pre-wrap;
  font: inherit;
}
.detail-form .el-form-item {
  margin: 12px 0 4px;
}
.edit-links {
  display: grid;
  grid-template-columns: max-content minmax(0, 1fr);
  gap: 12px;
}
.reverse-note {
  padding: 8px 14px;
  margin: 0;
  background: #f8fafd;
  border-top: 1px solid var(--border-light);
  font-size: 13px;
}
.unmatched-table thead th:first-child {
  width: 39%;
}
.comparison-table .empty {
  text-align: center;
  color: var(--text-muted);
  padding: 26px;
}
.table-bottom {
  border-top: 1px solid var(--border-light);
}
.paging {
  margin-left: auto;
  font-size: 12px;
}
</style>
