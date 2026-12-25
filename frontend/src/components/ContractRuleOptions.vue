<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { listApprovalProjects } from '@/api/approvals'
import { listModels } from '@/api/models'
import { listRuleVersions, listTags } from '@/api/rules'
import { listContractDrafts, listContractPromptTemplates, type DraftSummary, type ContractOptions, type ContractPromptTemplate } from '@/api/contractRules'
import type { ApprovalProjectItem, ModelConfigItem } from '@/api/types'
const props = defineProps<{ supplement?: boolean }>()
const drafts = ref<DraftSummary[]>([])
const options = defineModel<ContractOptions>({ required: true })
const projects = ref<ApprovalProjectItem[]>([])
const models = ref<ModelConfigItem[]>([])
const versions = ref<{ id: string; label: string }[]>([])
const failure = ref('')
const templates = ref<ContractPromptTemplate[]>([])
const refreshing = ref(false)
defineExpose({ refreshing })
const selected = computed(() => templates.value.find((t) => t.id === options.value.extraction_prompt?.template_id))
const stale = computed(() => templates.value.length && options.value.extraction_prompt &&
  (!selected.value || selected.value.revision !== options.value.extraction_prompt.revision))

function defaultTemplate(available: ContractPromptTemplate[]) {
  return available.find((t) => t.default) ?? available[0]
}

function chooseTemplate(id: string) {
  const template = templates.value.find((item) => item.id === id)
  if (template) options.value.extraction_prompt = {
    template_id: template.id, content: template.content, revision: template.revision,
  }
}

async function canReplace(action: '刷新' | '切换') {
  const choice = options.value.extraction_prompt
  if (!choice || choice.content === selected.value?.content) return true
  try {
    await ElMessageBox.confirm(`${action}模板会替换本次临时填写的提示词。`, action + '模板', {
      confirmButtonText: action + '并替换', cancelButtonText: '保留当前内容',
    })
    return !disposed
  } catch {
    return false
  }
}

async function switchTemplate(id: string) {
  if (await canReplace('切换')) chooseTemplate(id)
}

async function refreshTemplates() {
  if (refreshing.value || !(await canReplace('刷新'))) return
  const choice = options.value.extraction_prompt
  refreshing.value = true
  try {
    const { items } = await listContractPromptTemplates()
    if (disposed) return
    templates.value = items
    if (choice && !selected.value) {
      chooseTemplate('custom')
      ElMessage.warning('原模板已删除，请重新选择模板或填写本次提示词')
    } else {
      const targetId = selected.value?.id ?? defaultTemplate(items)?.id
      if (targetId) chooseTemplate(targetId)
      ElMessage.success('已载入最新模板')
    }
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '模板刷新失败')
  } finally {
    refreshing.value = false
  }
}
watch(
  [templates, () => options.value.extraction_prompt],
  ([available, choice]) => {
    const fallback = defaultTemplate(available)
    if (!choice && fallback) chooseTemplate(fallback.id)
  },
)
const parents = computed(() =>
  Array.from(
    new Map(
      drafts.value
        .filter(
          (d) =>
            d.own_workspace &&
            d.project_id === options.value.project_id &&
            d.stage === 'confirmed' &&
            d.purpose === 'contract',
        )
        .map((d) => [d.contract_id, d]),
    ).values(),
  ),
)
watch(
  () => options.value.project_id,
  () => {
    options.value.source_contract_id = undefined
  },
)
watch(() => props.supplement, (supplement) => {
  if (!supplement) options.value.source_contract_id = undefined
}, { immediate: true })
let disposed = false
onBeforeUnmount(() => { disposed = true })
onMounted(async () => {
  try {
    const [ps, ms, vs, ts, ds, prompts] = await Promise.all([
      listApprovalProjects(),
      listModels(),
      listRuleVersions(),
      listTags(),
      listContractDrafts(),
      listContractPromptTemplates(),
    ])
    if (disposed) return
    templates.value = prompts.items
    drafts.value = ds.items
    projects.value = ps
    models.value = ms.filter((m) => m.enabled && m.capabilities.supports_text)
    versions.value = vs.flatMap((v) => {
      const tag = ts.find((t) => t.id === v.tag_id && !t.is_global && t.status === 'active')
      return tag && ['published', 'archived'].includes(v.status)
        ? [{ id: v.id, label: tag.name + ' · ' + v.name }]
        : []
    })
    if (!ps.some((p) => p.id === options.value.project_id)) options.value.project_id = ''
    if (!parents.value.some((p) => p.contract_id === options.value.source_contract_id))
      options.value.source_contract_id = undefined
    options.value.version_ids = (options.value.version_ids ?? []).filter((id) => versions.value.some((v) => v.id === id))
    if (options.value.model_id && !models.value.some((m) => m.id === options.value.model_id)) {
      options.value.model_id = ''
      ElMessage.warning('原模型已不可用，请重新选择文本模型')
    } else if (!options.value.model_id)
      options.value.model_id =
        (models.value.find((m) => m.is_default_audit) ?? models.value[0])?.id ?? ''
  } catch (e) {
    failure.value = e instanceof Error ? e.message : '选项加载失败'
  }
})
</script>
<template>
  <el-alert v-if="failure" type="error" :title="failure" />
  <el-form-item label="正式项目"
    ><el-select v-model="options.project_id" filterable placeholder="选择所属项目"
      ><el-option v-for="p in projects" :key="p.id" :value="p.id" :label="p.name" /></el-select
  ></el-form-item>
  <el-form-item v-if="supplement && parents.length > 1" label="关联主合同"
    ><el-select v-model="options.source_contract_id" placeholder="选择本补充协议的主合同"
      ><el-option
        v-for="d in parents"
        :key="d.contract_id"
        :value="d.contract_id"
        :label="d.name" /></el-select
  ></el-form-item>
  <el-form-item label="已有规则"
    ><el-select
      v-model="options.version_ids"
      filterable
      multiple
      placeholder="仅比对通用强制规则，可添加组件版本"
      ><el-option v-for="v in versions" :key="v.id" :value="v.id" :label="v.label" /></el-select
  ></el-form-item>
  <el-form-item label="文本模型"
    ><el-select v-model="options.model_id" filterable placeholder="选择文本模型"
      ><el-option v-for="m in models" :key="m.id" :value="m.id" :label="m.name" /></el-select
  ></el-form-item>
  <el-form-item label="提取模板">
    <div class="template-row">
      <el-select :model-value="selected?.id" filterable :disabled="refreshing"
        placeholder="选择提取模板" @change="switchTemplate">
        <el-option v-for="t in templates" :key="t.id" :value="t.id" :label="t.name">
          <div class="template-option">
            <span class="template-option-name">{{ t.name }}</span>
            <span v-if="t.default" class="template-badge">默认</span>
          </div>
        </el-option>
      </el-select>
      <el-button :loading="refreshing" :disabled="!templates.length" @click="refreshTemplates">刷新模板</el-button>
    </div>
    <span class="prompt-hint">默认采用精简履约验收（保留人数/岗位/每班人数配置及适用条件，通用保密/管理/付款等参考条款将默认折叠免逐条）。</span>
    <span v-if="stale" class="stale">原模板已变更，请刷新模板或重新选择。</span>
  </el-form-item>
  <el-form-item v-if="options.extraction_prompt" label="本次提示词" required>
    <el-input v-model="options.extraction_prompt.content" type="textarea" :rows="5" :disabled="refreshing"
      maxlength="8000" show-word-limit placeholder="填写本次要提取的义务、验收阶段和排除范围" />
    <span class="prompt-hint">修改仅用于本次生成。系统会自动追加证据、逐字引文和输出要求。</span>
  </el-form-item>
</template>

<style scoped>
.template-row { width: 100%; display: flex; align-items: center; gap: 8px; }
.template-row .el-select { flex: 1; min-width: 0; }
.template-option { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.template-option-name { overflow: hidden; text-overflow: ellipsis; }
.template-badge {
  flex: none;
  padding: 0 6px;
  border-radius: var(--radius-sm);
  border: 1px solid var(--brand-primary-border);
  background: var(--brand-primary-soft);
  color: var(--brand-primary);
  font-size: 11px;
  font-weight: 600;
  line-height: 18px;
}
.prompt-hint, .stale { display: block; width: 100%; margin-top: 5px; font-size: 12px; line-height: 1.5; color: var(--text-muted); }
.stale { color: var(--status-missing); }
</style>
