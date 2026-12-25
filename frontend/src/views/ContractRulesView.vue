<script setup lang="ts">
import ContractDiagnostics from '@/components/ContractDiagnostics.vue'
import TaskProgress from '@/components/TaskProgress.vue'
import { pollTaskRead, retryableProgressError } from '@/utils/parseProgress'
import { startPoller } from '@/utils/polling'
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { useRoute, useRouter } from 'vue-router'
import { triggerBlobDownload } from '@/utils/download'
import { fetchAllPages, getErrorMessage, requestBlob } from '@/api/http'
import {
  createContractDraft,
  confirmContractDraft,
  getContractDraft,
  listContractDrafts,
} from '@/api/contractRules'
import type {
  ContractDraft,
  DraftSummary,
  ContractOptions,
  Decision,
  ManualClause,
} from '@/api/contractRules'
import type { MaterialItem } from '@/api/types'
import ContractRuleOptions from '@/components/ContractRuleOptions.vue'
import ContractRuleComparison from '@/components/ContractRuleComparison.vue'
import ContractRuleTransferDialog from '@/components/ContractRuleTransferDialog.vue'
import { FolderOpened, Folder } from '@element-plus/icons-vue'
import ListPagination from '@/components/ListPagination.vue'
import { useListPage } from '@/utils/listPagination'
import { formatActorLabel, formatDateTime } from '@/utils/format'

const route = useRoute()
const router = useRouter()
const manual = ref<ManualClause[]>([])
function addManual() {
  manual.value.push({ title: '', standard: '', quote: '', locator: '', target_id: '' })
}
const list = ref<DraftSummary[]>([]),
  detail = ref<ContractDraft>(),
  selected = ref('')
const directoryPage = useListPage(() => list.value)
const createOpen = ref(false),
  busy = ref(false),
  error = ref('')
const directoryOpen = ref(false)
const materialId = ref(''),
  materials = ref<MaterialItem[]>([])
const promptOptions = ref<InstanceType<typeof ContractRuleOptions>>()
const options = ref<ContractOptions>({ project_id: '', model_id: '', version_ids: [] })
const decisions = ref<Record<string, Decision>>({}),
  restoredReferenceIds = ref<Set<string>>(new Set()),
  warningsReviewed = ref(false)
const status: Record<string, string> = {
  queued: '等待生成',
  running: '正在比对',
  comparing: '正在比对',
  review: '待经理确认',
  confirmed: '已确认',
  failed: '生成失败',
  interrupted: '已中断',
}
const activeRows = computed(() =>
  (detail.value?.rows ?? []).filter(
    (r) =>
      r.review_tier !== 'reference' ||
      restoredReferenceIds.value.has(r.id) ||
      decisions.value[r.id]?.action === 'accept' ||
      decisions.value[r.id]?.action === 'edit',
  ),
)
const foldedReferenceRows = computed(() => {
  const activeIdSet = new Set(activeRows.value.map((r) => r.id))
  return (detail.value?.rows ?? []).filter((r) => !activeIdSet.has(r.id))
})
const activeDecided = computed(
  () => activeRows.value.filter((r) => !!decisions.value[r.id]?.action).length,
)
const confirmButtonLabel = computed(() => {
  const x = activeDecided.value
  const m = activeRows.value.length
  const k = foldedReferenceRows.value.length
  return k > 0
    ? `确认项目规则（已处理 ${x} / ${m}，另 ${k} 条参考默认跳过）`
    : `确认项目规则（${x} / ${m}）`
})
function failure(e: unknown) {
  return getErrorMessage(e, '请求失败，请重试')
}
const disconnected = ref(false)
let stopDetail: (() => void) | undefined
let generation = 0
let stopList: (() => void) | undefined
const listOffline = ref(false)
let createSeq = 0
function clearDetailPoller() {
  stopDetail?.()
  stopDetail = undefined
}
onUnmounted(() => {
  stopList?.()
  clearDetailPoller()
  createSeq++
  generation++
})
async function select(id: string) {
  disconnected.value = false
  const version = ++generation
  clearDetailPoller()
  manual.value = []
  selected.value = id
  const index = list.value.findIndex((draft) => draft.id === id)
  if (index >= 0) directoryPage.page = Math.floor(index / directoryPage.size) + 1
  detail.value = undefined
  error.value = ''
  decisions.value = {}
  restoredReferenceIds.value = new Set()
  warningsReviewed.value = false
  await new Promise<void>((resolve) => {
    let settled = false
    const settle = () => {
      if (!settled) {
        settled = true
        resolve()
      }
    }
    const stop = startPoller({
      intervalMs: 2200,
      onTick: async () => {
        try {
          const d = await getContractDraft(id)
          if (version !== generation) {
            settle()
            return false
          }
          disconnected.value = false
          detail.value = d
          const summary = list.value.find((x) => x.id === id)
          if (summary) {
            summary.status = d.status
            summary.stage = d.stage
          }
          if (['running', 'queued'].includes(d.status)) {
            settle()
            return 2200
          }
          decisions.value = Object.fromEntries(
            (d.rows ?? []).map((r) => [
              r.id,
              {
                action: r.decision?.action ?? '',
                standard: r.decision?.standard ?? r.standard,
                note: r.decision?.note ?? '',
                relation: r.decision?.relation ?? r.relation,
                target_id: r.decision?.target_id ?? r.target_id ?? '',
              },
            ]),
          )
          warningsReviewed.value = !!d.warnings_reviewed
          settle()
          return false
        } catch (e) {
          if (version !== generation) {
            settle()
            return false
          }
          if (retryableProgressError(e)) {
            disconnected.value = true
            settle()
            return 4000
          }
          disconnected.value = false
          error.value = failure(e)
          settle()
          return false
        }
      },
    })
    stopDetail = () => {
      stop()
      settle()
    }
  })
}
function refresh(id = '') {
  stopList?.()
  const currentGeneration = generation
  stopList = pollTaskRead(listContractDrafts, async ({ items }) => {
    if (route.name !== 'contract-rules') return false
    list.value = items
    if (currentGeneration !== generation) return false
    const current = typeof route.query.id === 'string' ? route.query.id : ''
    const next = id || current || list.value[0]?.id
    if (next && next !== current) {
      await router.replace({ query: { ...route.query, id: next } })
    } else if (next && (id || selected.value !== next || !detail.value)) {
      await select(next)
    }
    return false
  }, offline => { listOffline.value = offline }, e => {
    if (currentGeneration === generation) error.value = failure(e)
  })
}
async function original() {
  const d = detail.value
  if (!d) return
  try {
    const { blob } = await requestBlob({
      method: 'GET',
      url: '/api/contract-rules/' + d.id + '/original',
    })
    triggerBlobDownload(blob, d.contract.name)
  } catch (e) {
    ElMessage.error(failure(e))
  }
}
async function openCreate() {
  if (busy.value) return
  const seq = ++createSeq
  materialId.value = ''
  materials.value = []
  options.value = { project_id: '', model_id: '', version_ids: [] }
  createOpen.value = true
  try {
    const batches = await Promise.all(
      ['contract', 'supplement'].map((purpose) =>
        fetchAllPages<MaterialItem>('/api/materials', { purpose }),
      ),
    )
    if (seq !== createSeq || !createOpen.value) return
    materials.value = batches
      .flat()
      .filter((m) => m.parse_version_id && !['queued', 'parsing'].includes(m.parse_status))
  } catch (e) {
    if (seq === createSeq && createOpen.value) ElMessage.error(failure(e))
  }
}
async function create() {
  if (busy.value || promptOptions.value?.refreshing) return
  if (!materialId.value || !options.value.project_id || !options.value.model_id) {
    ElMessage.warning('请选择合同、正式项目和模型')
    return
  }
  if (!options.value.extraction_prompt?.content.trim()) {
    ElMessage.warning('请填写本次提取提示词')
    return
  }
  busy.value = true
  try {
    const d = await createContractDraft(materialId.value, options.value)
    createOpen.value = false
    refresh(d.id)
  } catch (e) {
    ElMessage.error(failure(e))
  } finally {
    busy.value = false
  }
}
async function confirm() {
  const d = detail.value
  if (!d || busy.value) return
  const version = generation
  busy.value = true
  try {
    const foldedIdSet = new Set(foldedReferenceRows.value.map((r) => r.id))
    const payload = (d.rows ?? []).map((r) => {
      const existing = decisions.value[r.id] ?? {
        action: '',
        standard: r.standard,
        note: '',
        relation: r.relation,
        target_id: r.target_id ?? '',
      }
      if (foldedIdSet.has(r.id)) {
        return { id: r.id, ...existing, action: 'ignore' as const }
      }
      return { id: r.id, ...existing }
    })
    await confirmContractDraft(
      d.id,
      payload,
      warningsReviewed.value,
      manual.value,
    )
    ElMessage.success('项目合同规则已确认')
    d.can_confirm = false
    refresh(version === generation ? d.id : '')
  } catch (e) {
    ElMessage.error(failure(e))
  } finally {
    busy.value = false
  }
}
function acceptFilteredCovered(ids: string[]) {
  const idSet = new Set(ids)
  for (const r of activeRows.value) {
    if (
      idSet.has(r.id) &&
      r.verified &&
      r.relation === 'covered' &&
      decisions.value[r.id] &&
      !decisions.value[r.id].action
    ) {
      decisions.value[r.id].action = 'accept'
    }
  }
}
watch(() => route.query.id, (id) => {
  if (typeof id === 'string') void select(id)
  else void refresh()
})
onMounted(() => refresh())
</script>
<template>
  <main class="page-container contract-page">
    <header class="page-header">
      <div class="page-header-left">
        <el-link @click="$router.push('/rules')">审核规则管理</el-link>
        <h1>合同规则待确认</h1>
      </div>
      <div class="page-header-actions">
        <router-link class="el-button" style="text-decoration: none" to="/rules/contract-templates" target="_blank" rel="opener"
          title="在新标签页管理模板，保留当前的确认进度">合同规则提示词模板</router-link>
        <el-button
          :icon="directoryOpen ? FolderOpened : Folder"
          :aria-expanded="directoryOpen"
          @click="directoryOpen = !directoryOpen"
          >合同目录</el-button
        >
        <el-button type="primary" @click="openCreate">使用已有合同生成</el-button>
      </div>
    </header>
    <el-alert v-if="error" type="error" :title="error" :closable="false" />
    <p v-if="listOffline" role="status">合同目录暂未同步，正在重连</p>
    <p v-if="disconnected && !detail" role="status">进度暂未同步，正在重连</p>
    <div class="workspace" :class="{ 'with-directory': directoryOpen }">
      <aside v-if="directoryOpen" class="surface-card directory">
        <h2>项目合同</h2>
        <nav aria-label="项目合同目录">
          <button
            type="button"
            v-for="d in directoryPage.rows"
            :key="d.id"
            :aria-pressed="selected === d.id"
            @click="selected !== d.id && router.push({ query: { ...route.query, id: d.id } })"
          >
            <strong>{{ d.project_name }}</strong><span>{{ d.name }}</span>
            <small>{{ status[d.stage] || status[d.status] || d.status }} · {{ formatDateTime(d.created_at) }}</small>
          </button>
          <p v-if="!list.length">暂无合同规则草稿</p>
        </nav>
        <ListPagination v-model:page="directoryPage.page" v-model:size="directoryPage.size" :total="directoryPage.total" />
      </aside>
      <section v-if="detail" class="draft">
        <div class="summary-card surface-card">
          <div class="summary-title">
            <h2>{{ detail.contract.name }}</h2>
            <el-tag size="small">{{
              status[detail.stage] || status[detail.status] || detail.status
            }}</el-tag>
            <template v-if="detail.status === 'completed' && detail.stage === 'confirmed' && detail.confirmed_at">
              <ContractRuleTransferDialog v-if="detail.own_workspace" :key="detail.id" :draft="detail" />
              <span v-else class="transfer-scope">请在发起这份合同规则的工作区转入审核规则库。</span>
            </template>
          </div>
          <div class="metadata">
            <span>{{ detail.project_name }}</span><span
              >项目经理 {{ detail.manager_name || '待指派' }}</span
            >
            <span v-if="detail.created_at">发起于 {{ formatDateTime(detail.created_at) }}</span>
            <span>基准 {{ detail.base_points.length }} 项</span
            ><span v-if="detail.contract.pages">合同 {{ detail.contract.pages }} 页</span>
            <el-link type="primary" @click="original">下载本版合同原件</el-link>
          </div>
          <details v-if="detail.extraction_prompt" class="prompt-snapshot" :key="detail.id + '-prompt'">
            <summary>本次提取约束 · {{ detail.extraction_prompt.template_name }}</summary>
            <p v-if="detail.extraction_prompt.legacy">此草稿生成于模板功能上线前，以下为当时程序使用的固定提示词。</p>
            <pre>{{ detail.extraction_prompt.content }}</pre>
            <details v-if="!detail.extraction_prompt.legacy">
              <summary>完整系统提示词（含引文与输出格式要求）</summary>
              <pre>{{ detail.extraction_prompt.system_prompt }}</pre>
            </details>
          </details>
          <details v-if="detail.contract.warnings?.length" class="warnings" :key="detail.id">
            <summary>识读提示 · {{ detail.contract.warnings[0] }}</summary>
            <ul>
              <li v-for="w in detail.contract.warnings" :key="w">{{ w }}</li>
            </ul>
          </details>
        </div>
        <el-alert
          v-if="detail.error_message"
          :title="detail.error_message"
          type="error"
          :closable="false"
        />
        <ContractDiagnostics
          v-if="detail.status !== 'completed' || detail.model_issues?.length || detail.model_retries"
          :key="detail.id"
          :draft="detail"
        />
        <TaskProgress v-if="['running', 'queued'].includes(detail.status)"
          :task="detail" kind="contract_rules" :disconnected="disconnected" />
        <template v-if="detail.status === 'completed'">
          <ContractRuleComparison
            :key="detail.id"
            :draft="detail"
            v-model:decisions="decisions"
            v-model:restored-ids="restoredReferenceIds"
            @accept-filtered-covered="acceptFilteredCovered"
          />
          <section v-if="detail.can_confirm" class="manual">
            <el-button @click="addManual">补录遗漏条款</el-button>
            <el-form v-for="(item, i) in manual" :key="i" label-width="100px">
              <el-form-item label="条款标题"><el-input v-model="item.title" /></el-form-item>
              <el-form-item label="合同原文"
                ><el-input
                  v-model="item.quote"
                  type="textarea"
                  placeholder="粘贴可逐字定位的一段连续原文"
              /></el-form-item>
              <el-form-item label="原文位置"
                ><el-input v-model="item.locator" placeholder="可选，重复引文可填原文位置标签"
              /></el-form-item>
              <el-form-item label="核验标准"
                ><el-input v-model="item.standard" type="textarea"
              /></el-form-item>
              <el-form-item label="关联规则"
                ><el-select v-model="item.target_id" clearable filterable placeholder="留空表示新增"
                  ><el-option
                    v-for="p in detail.base_points"
                    :key="p.id"
                    :value="p.id"
                    :label="p.code + ' · ' + p.title" /></el-select
              ></el-form-item>
              <el-button @click="manual.splice(i, 1)">移除此项补录</el-button>
            </el-form>
          </section>
          <footer v-if="detail.can_confirm">
            <el-checkbox v-if="detail.contract.warnings?.length" v-model="warningsReviewed"
              >我已核对识读提示及对应原页</el-checkbox
            >
            <el-button
              type="primary"
              :loading="busy"
              :disabled="
                activeDecided !== activeRows.length ||
                (!!detail.contract.warnings?.length && !warningsReviewed)
              "
              @click="confirm"
              >{{ confirmButtonLabel }}</el-button
            >
          </footer>
          <p v-if="detail.confirmed_by">
            已由 {{ formatActorLabel(detail.confirmed_by) || '历史记录未署名' }} 确认 ·
            {{ formatDateTime(detail.confirmed_at) }}
          </p>
        </template>
      </section>
      <div v-else-if="!error" class="surface-card draft">
        <el-empty description="请选择一份项目合同" />
      </div>
    </div>
    <el-dialog v-model="createOpen" title="从已有合同生成规则" width="620px" top="6vh" destroy-on-close>
      <el-form label-width="100px"
        ><el-form-item label="合同资料"
          ><el-select v-model="materialId" filterable placeholder="选择已解析的合同或补充协议"
            ><el-option
              v-for="m in materials"
              :key="m.id"
              :value="m.id"
              :label="m.name" /></el-select></el-form-item
        ><ContractRuleOptions
          ref="promptOptions"
          v-model="options"
          :supplement="materials.find((m) => m.id === materialId)?.purpose === 'supplement'"
      /></el-form>
      <template #footer
        ><el-button @click="createOpen = false">取消</el-button
        ><el-button type="primary" :loading="busy" :disabled="promptOptions?.refreshing" @click="create">生成并比对</el-button></template
      >
    </el-dialog>
  </main>
</template>
<style scoped>
.contract-page {
  gap: 12px;
}
.page-header {
  align-items: center;
}
.page-header-left .el-link {
  font-size: 12px;
  margin-bottom: 4px;
}
.workspace {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  align-items: start;
  gap: 12px;
}
.workspace.with-directory {
  grid-template-columns: 205px minmax(0, 1fr);
}
.directory {
  padding: 12px 8px;
}
.directory h2 {
  margin: 0 8px 8px;
  font-weight: 600;
  font-size: 14px;
}
.directory nav {
  display: grid;
  gap: 2px;
  max-height: 65vh;
  overflow: auto;
}
.directory button {
  display: grid;
  gap: 3px;
  width: 100%;
  padding: 10px;
  text-align: left;
  font: inherit;
  font-size: 13px;
  border: 0;
  border-radius: 4px;
  background: none;
  color: var(--text-primary);
  cursor: pointer;
  overflow-wrap: anywhere;
}
.directory button[aria-pressed='true'] {
  background: var(--brand-primary-soft);
  box-shadow: inset 3px 0 var(--brand-primary);
}
.directory small,
.metadata {
  color: var(--text-muted);
}
.draft {
  min-width: 0;
  display: grid;
  gap: 10px;
}
.summary-card {
  padding: 12px 16px;
}
.summary-title,
.metadata,
footer {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 14px;
}
.summary-title h2 {
  margin: 0;
  font-size: 17px;
  line-height: 1.5;
  overflow-wrap: anywhere;
}
.transfer-scope {
  font-size: 13px;
  color: var(--text-muted);
}
.metadata {
  margin-top: 5px;
  font-size: 13px;
}
.metadata .el-link {
  font-size: 13px;
}
.warnings {
  margin-top: 10px;
  padding: 6px 10px;
  border: 1px solid #f0d9ac;
  border-radius: 4px;
  background: #fff8eb;
  font-size: 12px;
  color: #765119;
}
.prompt-snapshot {
  margin-top: 10px;
  font-size: 14px;
}
.prompt-snapshot pre {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  font: inherit;
  padding: 10px 14px;
  background: var(--bg-surface);
}
.prompt-snapshot summary,
.warnings summary {
  cursor: pointer;
}
.warnings ul {
  padding-left: 20px;
  margin: 5px 0;
}
.manual form {
  margin-top: 12px;
  padding: 16px;
  border: 1px solid var(--border-light);
  background: var(--bg-surface);
  border-radius: 6px;
}
footer {
  justify-content: flex-end;
  border-top: 1px solid var(--border-light);
  padding: 10px 0;
}
</style>
