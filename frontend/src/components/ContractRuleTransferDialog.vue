<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { Search } from '@element-plus/icons-vue'
import {
  commitContractTransfer, previewContractTransfer, relationLabels, reviewTierLabels,
  type ContractCitation, type ContractDraft, type ContractTransferInput,
  type ContractTransferPreview, type ContractTransferReceipt, type ReviewTier,
} from '@/api/contractRules'
import { listRuleVersions, listTags, listVersionPoints } from '@/api/rules'
import type { RulePointItem, RuleVersionItem, TagItem } from '@/api/types'
import { useAuthStore } from '@/stores/auth'
import { useListPage } from '@/utils/listPagination'
import ListPagination from './ListPagination.vue'

const props = defineProps<{ draft: ContractDraft }>()
const auth = useAuthStore()
const visible = ref(false)
const loading = ref(false)
const loadingPoints = ref(false)
const reading = ref(false)
const saving = ref(false)
const error = ref('')
const tags = ref<TagItem[]>([])
const drafts = ref<RuleVersionItem[]>([])
const points = ref<RulePointItem[]>([])
const pointsReady = ref(false)
const tag = ref('')
const version = ref('')
const name = ref('')
const query = ref('')
const editing = ref('')
// Only selected rows are stored. An empty target means a new point.
const selected = ref(new Map<string, string>())
const plan = ref<{ input: ContractTransferInput; result: ContractTransferPreview }>()
const preview = computed(() => plan.value?.result)
const receipt = ref<ContractTransferReceipt>()
const labels = { create: '新增', merge: '合并', skip: '跳过' }
const versions = computed(() => drafts.value.filter(v => v.tag_id === tag.value))
const pointsByID = computed(() => new Map(points.value.map(p => [p.id, p])))
function mergePoint(id: string) {
  return pointsByID.value.get(selected.value.get(id) ?? '')
}
const accepted = computed(() => (props.draft.rows ?? []).flatMap((r, i) => {
  const d = r.decision
  const citations: ContractCitation[] = r.citations?.length
    ? r.citations
    : r.citation
      ? [r.citation]
      : []
  const hasMatchingCitation =
    !!r.quote && (r.citation?.quote === r.quote || citations.some(c => c.quote === r.quote))
  if (!r.verified || !hasMatchingCitation ||
    !d || (d.action !== 'accept' && d.action !== 'edit')) return []
  const citationCount = Math.max(citations.length, r.merged_count ?? 0)
  const tier: ReviewTier | undefined = r.review_tier
  return [{
    id: r.id,
    row: i + 1,
    title: r.title,
    quote: r.quote,
    locator: r.citation?.locator_label || citations[0]?.locator_label,
    citations,
    citationCount,
    tier,
    tierLabel: tier ? reviewTierLabels[tier] : '',
    decision: r.manual ? '人工补录' : d.action === 'edit' ? '修改后采纳' : '采纳',
    standard: d.action === 'edit' ? d.standard : r.standard,
    relation: relationLabels[d.action === 'edit' && d.relation ? d.relation : r.relation],
    note: d.note,
  }]
}))
const filtered = computed(() => {
  const term = query.value.trim().toLowerCase()
  if (!term) return accepted.value
  if (/^#\d+$/.test(term)) return accepted.value.filter(r => r.row === Number(term.slice(1)))
  return accepted.value.filter(r => [
    r.title,
    r.quote,
    r.locator,
    r.standard,
    r.decision,
    r.relation,
    r.tierLabel,
    ...r.citations.flatMap(c => [c.locator_label, c.quote, c.display_filename, c.context]),
  ].some(value => value?.toLowerCase().includes(term)))
})
const page = useListPage(() => filtered.value, [query])
const previewPage = useListPage(() => preview.value?.rows ?? [], [preview])
const selectedCount = computed(() => filtered.value.filter(r => selected.value.has(r.id)).length)
const ready = computed(() => !!tag.value && selected.value.size > 0 &&
  (version.value ? pointsReady.value : !!name.value.trim()) && !loading.value && !loadingPoints.value)
let generation = 0

function invalidate() {
  generation++
  reading.value = false
  plan.value = undefined
  error.value = ''
}
onBeforeUnmount(invalidate)
function open() {
  visible.value = true
  receipt.value = undefined
  selected.value.clear()
  name.value = ''
  query.value = ''
  page.page = 1
  if (accepted.value.length) void loadTargets()
  else invalidate()
}
async function loadTargets() {
  invalidate()
  const seq = generation
  loading.value = true
  tags.value = []
  drafts.value = []
  tag.value = ''
  void chooseVersion('')
  try {
    const [allTags, allVersions] = await Promise.all([listTags(), listRuleVersions()])
    if (seq !== generation) return
    tags.value = allTags.filter(t => t.status === 'active' && !t.is_global)
    drafts.value = allVersions.filter(v => v.status === 'draft')
  } catch (e) {
    if (seq === generation) error.value = e instanceof Error ? e.message : '未能加载组件标签和草稿'
  } finally {
    if (seq === generation) loading.value = false
  }
}

let pointRequest = 0
async function chooseVersion(id: string) {
  const seq = ++pointRequest
  version.value = id
  error.value = ''
  editing.value = ''
  points.value = []
  pointsReady.value = false
  if ([...selected.value.values()].some(Boolean)) {
    for (const row of selected.value.keys()) selected.value.set(row, '')
    ElMessage.warning('目标已切换，原合并设置已清除。请重新核对转入方式。')
  }
  loadingPoints.value = !!id
  if (!id) return
  try {
    const items = await listVersionPoints(id)
    if (seq !== pointRequest || !visible.value) return
    points.value = items
    pointsReady.value = true
  } catch (e) {
    if (seq === pointRequest && visible.value) error.value = e instanceof Error ? e.message : '未能加载草稿审核点'
  } finally {
    if (seq === pointRequest) loadingPoints.value = false
  }
}

function toggle(id: string, checked: boolean) {
  if (!checked) {
    if (editing.value === id) editing.value = ''
    selected.value.delete(id)
  } else if (!selected.value.has(id)) selected.value.set(id, '')
}
function toggleAll(checked: boolean) {
  for (const r of filtered.value) toggle(r.id, checked)
}
watch([query, () => page.page, () => page.size], () => { editing.value = '' })
watch([tag, version, name], () => {
  if (reading.value || plan.value) invalidate()
}, { flush: 'sync' })
async function inspect() {
  if (!ready.value || reading.value || saving.value || plan.value) return
  invalidate()
  const seq = generation
  const input = {
    tag_id: tag.value,
    ...(version.value ? { version_id: version.value } : { version_name: name.value.trim() }),
    rows: accepted.value.filter(r => selected.value.has(r.id)).map(r =>
      ({ id: r.id, merge_point_id: selected.value.get(r.id) || undefined })),
  }
  reading.value = true
  try {
    const result = await previewContractTransfer(props.draft.id, input)
    if (seq === generation) plan.value = { input, result }
  } catch (e) {
    if (seq === generation) error.value = e instanceof Error ? e.message : '预览失败，请核对所选条款和目标草稿'
  } finally {
    if (seq === generation) reading.value = false
  }
}
async function commit() {
  const current = plan.value
  if (!current?.result.preview_key || saving.value || receipt.value) return
  const seq = generation
  saving.value = true
  try {
    const result = await commitContractTransfer(props.draft.id, current.input, current.result.preview_key)
    if (seq === generation) receipt.value = result
  } catch (e) {
    if (seq !== generation) return
    plan.value = undefined
    error.value = e instanceof Error ? e.message : '请检查目标草稿后重新预览'
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <el-button class="transfer-entry" type="primary" @click="open">转入审核规则库</el-button>
  <el-dialog v-model="visible" title="转入审核规则库" width="min(1120px, 94vw)" top="3vh"
    append-to-body destroy-on-close :show-close="!saving" :close-on-click-modal="false"
    :close-on-press-escape="!saving" @close="invalidate">
    <div class="transfer">
      <el-alert v-if="error" type="error" :title="error" :closable="false" />
      <div class="source">
        <strong>{{ draft.contract.name }}</strong>
        <span>{{ auth.isSharedWorkspace ? '团队共享工作区' : '个人工作区' }}</span>
      </div>
      <template v-if="receipt && preview">
        <el-alert type="success" show-icon :closable="false" title="已转入草稿，尚未发布" />
        <p><strong>{{ preview.tag_name }} / {{ preview.version_name }}</strong></p>
        <p>新增 {{ receipt.created }} 条 · 合并 {{ receipt.merged }} 条 · 跳过 {{ receipt.skipped }} 条</p>
      </template>
      <template v-else-if="preview">
        <div class="summary">
          <strong>{{ preview.tag_name }} / {{ preview.version_name }}</strong>
          <span>原有 {{ preview.existing }} 条 · 新增 {{ preview.created }} 条 · 合并 {{ preview.merged }} 条 · 跳过 {{ preview.skipped }} 条</span>
        </div>
        <p v-if="!preview.preview_key" class="warning">本次没有可写入的变动，请返回调整。</p>
        <div class="scroll preview-scroll" :key="'preview-' + previewPage.page + '-' + previewPage.size">
          <table aria-label="合同规则转入预览">
            <thead><tr><th>原序号</th><th>审核点</th><th>最终判定标准</th><th>转入结果</th></tr></thead>
            <tbody>
              <tr v-for="r in previewPage.rows" :key="r.id">
                <td>#{{ r.row }}</td>
                <td><small>{{ r.code }}</small><strong>{{ r.title }}</strong></td>
                <td>{{ r.standard }}</td>
                <td><b>{{ labels[r.action] }}</b><p v-if="r.message" class="warning">{{ r.message }}</p></td>
              </tr>
            </tbody>
          </table>
        </div>
        <ListPagination v-model:page="previewPage.page" v-model:size="previewPage.size" :total="previewPage.total" />
      </template>
      <template v-else-if="accepted.length">
        <el-form class="targets" label-position="top" :disabled="loading || reading">
          <el-form-item label="组件标签">
            <el-select v-model="tag" filterable placeholder="选择启用中的组件" @change="chooseVersion('')">
              <el-option v-for="t in tags" :key="t.id" :value="t.id" :label="t.name" />
            </el-select>
          </el-form-item>
          <el-form-item label="转入到">
            <el-select :model-value="version" :disabled="!tag || reading || loading" :empty-values="[undefined, null]"
              placeholder="新建空白草稿" @change="chooseVersion">
              <el-option value="" label="新建空白草稿" />
              <el-option v-for="v in versions" :key="v.id" :value="v.id" :label="'已有草稿 · ' + v.name" />
            </el-select>
          </el-form-item>
          <el-form-item v-if="!version" label="新版本名称">
            <el-input v-model="name" maxlength="64" placeholder="填写新草稿的版本名称" />
          </el-form-item>
          <p v-else-if="loadingPoints">正在读取已有审核点…</p>
          <p v-else-if="pointsReady">已有 {{ points.length }} 个审核点。合并会保留原标准并追加已采纳标准。</p>
          <el-button v-else @click="chooseVersion(version)">重试加载审核点</el-button>
          <el-button :loading="loading" :disabled="reading" title="刷新后请重新选择目标" @click="loadTargets">刷新目标</el-button>
        </el-form>
        <p v-if="!loading && !error && !tags.length" class="warning">
          当前没有可用组件，请先在<router-link to="/rules">审核规则管理</router-link>新建或启用非全局组件标签。
        </p>
        <div class="toolbar">
          <el-checkbox :model-value="!!filtered.length && selectedCount === filtered.length"
            :indeterminate="selectedCount > 0 && selectedCount < filtered.length" :disabled="reading || !filtered.length"
            @change="toggleAll(!!$event)">{{ query.trim() ? '全选筛选结果' : '全选' }}（{{ filtered.length }}）</el-checkbox>
          <strong>已选 {{ selected.size }} / {{ accepted.length }}</strong>
          <el-input v-model="query" :prefix-icon="Search" clearable aria-label="搜索已采纳条款" placeholder="搜索条款、层级、原文或 #序号" />
        </div>
        <div class="scroll" :key="[page.page, page.size, query].join('-')">
          <table aria-label="可转入的合同规则">
            <thead><tr><th>原序号</th><th>已采纳条款</th><th>确认后的标准与引文</th><th>转入方式</th></tr></thead>
            <tbody>
              <tr v-for="r in page.rows" :key="r.id" :class="{ selected: selected.has(r.id) }">
                <td><el-checkbox :model-value="selected.has(r.id)" :disabled="reading"
                  @change="toggle(r.id, !!$event)">#{{ r.row }}</el-checkbox></td>
                <td>
                  <strong>{{ r.title }}</strong>
                  <div v-if="r.tier || r.citationCount > 1" class="row-tags">
                    <span v-if="r.tier" class="tier-badge" :class="r.tier">{{ r.tierLabel }}</span>
                    <span v-if="r.citationCount > 1" class="citation-count">含 {{ r.citationCount }} 处引文</span>
                  </div>
                  <small>{{ r.decision }} · {{ r.relation }}</small>
                </td>
                <td>{{ r.standard }}
                  <details>
                    <summary>合同引文 · {{ r.locator || '查看原文' }}<template v-if="r.citationCount > 1">（含 {{ r.citationCount }} 处引文）</template></summary>
                    <template v-if="r.citations.length > 1">
                      <div v-for="(c, idx) in r.citations" :key="idx" class="citation-item">
                        <small class="citation-locator">引文 {{ idx + 1 }} · {{ c.locator_label || '原文未定位' }}<template v-if="c.display_filename">（{{ c.display_filename }}）</template></small>
                        <p>{{ c.quote }}</p>
                        <p v-if="c.context" class="citation-context">{{ c.context }}</p>
                      </div>
                    </template>
                    <p v-else>{{ r.quote }}</p>
                    <p v-if="r.note">处理依据　{{ r.note }}</p>
                  </details>
                </td>
                <td>
                  <template v-if="version && selected.has(r.id) && points.length">
                    <el-select v-if="editing === r.id" :model-value="selected.get(r.id)"
                      :disabled="reading" filterable :empty-values="[undefined, null]" aria-label="合并到审核点"
                      @change="selected.set(r.id, $event); editing = ''">
                      <el-option value="" label="新增审核点" />
                      <el-option v-for="p in points" :key="p.id" :value="p.id" :label="p.code + ' · ' + p.title" />
                    </el-select>
                    <template v-else>
                      <details v-if="selected.get(r.id)">
                        <summary>合并到 {{ mergePoint(r.id)?.code }}</summary>
                        <strong>{{ mergePoint(r.id)?.title }}</strong>
                        <p>{{ mergePoint(r.id)?.standard }}</p>
                      </details>
                      <span v-else>新增审核点</span>
                      <el-button link type="primary" :disabled="reading" @click="editing = r.id">
                        {{ selected.get(r.id) ? '更改方式' : '合并到已有点' }}
                      </el-button>
                    </template>
                  </template>
                  <span v-else>{{ selected.has(r.id) ? '新增审核点' : '未勾选' }}</span>
                </td>
              </tr>
              <tr v-if="!page.total"><td colspan="4">没有符合条件的条款</td></tr>
            </tbody>
          </table>
        </div>
        <ListPagination v-model:page="page.page" v-model:size="page.size" :total="page.total" />
      </template>
      <el-empty v-else description="本版没有已通过校验且被采纳的条款" />
    </div>
    <template #footer>
      <div class="actions">
        <span v-if="!receipt">仅写入草稿，保留来源并要求合同依据。新增审核点为自定义可选，严重程度为重大。</span>
        <el-button :disabled="saving" @click="visible = false">{{ receipt ? '关闭' : '取消' }}</el-button>
        <el-button v-if="receipt" type="primary" @click="$router.push({
          name: 'rules', query: { tag_id: receipt.tag_id, version_id: receipt.version_id },
        })">查看目标草稿</el-button>
        <template v-else-if="preview">
          <el-button :disabled="saving" @click="invalidate">返回调整</el-button>
          <el-button type="primary" :disabled="!preview.preview_key" :loading="saving" @click="commit">确认转入</el-button>
        </template>
        <el-button v-else type="primary" :loading="reading" :disabled="!ready" @click="inspect">预览转入</el-button>
      </div>
    </template>
  </el-dialog>
</template>

<style scoped>
.transfer-entry { margin-left: auto; }
.transfer { display: grid; grid-template-columns: minmax(0, 1fr); gap: 10px; max-height: calc(94vh - 205px); overflow: auto; font-size: 13px; }
.source, .summary, .toolbar, .actions { display: flex; align-items: center; gap: 12px; }
.source, .summary { justify-content: space-between; }
.source strong, .summary strong, p, td { overflow-wrap: anywhere; }
.source span, .summary span, small, .actions span { color: var(--text-muted); }
.source span, .summary span { flex: none; }
.targets { display: grid; grid-template-columns: 1fr 1fr 1.15fr auto; align-items: end; gap: 14px; }
.targets :deep(.el-form-item) { margin: 0; min-width: 0; }
.targets p { align-self: center; }
.toolbar :deep(.el-input) { width: 260px; margin-left: auto; }
.scroll { max-height: calc(94vh - 448px); min-height: 135px; overflow: auto; border: 1px solid var(--border-light); border-radius: 4px; }
.preview-scroll { max-height: calc(94vh - 365px); }
table { width: 100%; table-layout: fixed; border-collapse: collapse; line-height: 1.55; text-align: left; }
th, td { padding: 9px; vertical-align: top; white-space: pre-wrap; border-bottom: 1px solid var(--border-light); }
th { position: sticky; top: 0; z-index: 2; background: var(--table-head-bg); color: var(--text-muted); font-size: 12px; }
th:first-child { width: 86px; }
th:nth-child(2) { width: 22%; }
th:last-child { width: 24%; }
.selected { background: var(--brand-primary-soft); }
small { display: block; font-size: 12px; margin-top: 3px; }
p { margin: 0; line-height: 1.6; }
summary { cursor: pointer; color: var(--brand-primary); margin: 3px 0; }
.warning { color: var(--status-missing); }
.actions { justify-content: flex-end; }
.actions span { margin-right: auto; text-align: left; font-size: 13px; }
.actions .el-button { margin: 0; }
td :deep(.el-checkbox) { height: auto; }
td .el-button { margin-left: 8px; font-size: 13px; }
.row-tags { display: flex; flex-wrap: wrap; gap: 4px; margin-top: 4px; }
.tier-badge, .citation-count { display: inline-flex; align-items: center; padding: 1px 6px; border-radius: 3px; font-size: 11px; font-weight: 550; line-height: 1.45; }
.tier-badge.mandatory { background: var(--status-mandatory-bg); color: var(--status-mandatory); border: 1px solid var(--status-mandatory-bd); }
.tier-badge.conditional { background: var(--brand-primary-soft); color: var(--brand-primary); border: 1px solid var(--brand-primary-border); }
.tier-badge.review_needed { background: var(--status-missing-bg); color: var(--status-missing); border: 1px solid var(--status-missing-bd); }
.tier-badge.reference { background: var(--status-incomplete-bg); color: var(--status-incomplete); border: 1px solid var(--status-incomplete-bd); }
.citation-count { background: var(--bg-subtle); color: var(--text-secondary); border: 1px solid var(--border-light); font-variant-numeric: tabular-nums; }
.citation-item { padding: 6px 8px; margin: 4px 0; border-left: 2px solid var(--brand-primary-border); background: var(--bg-subtle); border-radius: 0 3px 3px 0; }
.citation-locator { margin-top: 0; color: var(--brand-primary); font-weight: 550; }
.citation-context { margin-top: 3px; font-size: 12px; color: var(--text-muted); }
</style>
