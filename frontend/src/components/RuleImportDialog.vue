<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { Download, Upload } from '@element-plus/icons-vue'
import type { RuleVersionItem, TagItem } from '@/api/types'
import {
  commitRules, downloadRuleTemplate, previewRules,
  type RuleImportPreview, type RuleImportReceipt, type RuleImportTarget,
} from '@/api/rules'
import { showErrorToast } from '@/api/http'
import { triggerBlobDownload } from '@/utils/download'
import { SEVERITY_META } from '@/utils/format'
import { useListPage } from '@/utils/listPagination'
import ListPagination from './ListPagination.vue'

const props = defineProps<{
  tags: TagItem[]
  versions: Record<string, RuleVersionItem[]>
  initialTag: string
  initialVersion: string
}>()
const emit = defineEmits<{ saved: [receipt: RuleImportReceipt] }>()
const visible = ref(false)
const saving = ref(false)
const reading = ref(false)
const tag = ref('')
const version = ref('')
const name = ref('')
const selectedFile = ref<File>()
const input = ref<HTMLInputElement>()
const preview = ref<RuleImportPreview>()
const error = ref('')
const onlyErrors = ref(false)
const tags = computed(() => props.tags.filter(t => t.status === 'active'))
const drafts = computed(() => (props.versions[tag.value] ?? []).filter(v => v.status === 'draft'))
const target = computed<RuleImportTarget>(() => version.value
  ? { tag_id: tag.value, version_id: version.value }
  : { tag_id: tag.value, version_name: name.value.trim() })
const ready = computed(() => !!(selectedFile.value && tag.value && (version.value || name.value.trim())))
const page = useListPage(() => (preview.value?.rows ?? []).filter(r => !onlyErrors.value || r.error), [onlyErrors, preview])
let generation = 0
let suggestedName = ''

function resetPreview() {
  generation++
  reading.value = false
  preview.value = undefined
  onlyErrors.value = false
  error.value = ''
}
watch([tag, version, name], resetPreview, { flush: 'sync' })
onBeforeUnmount(resetPreview)
function open() {
  resetPreview()
  selectedFile.value = undefined
  name.value = ''
  suggestedName = ''
  tag.value = tags.value.some(t => t.id === props.initialTag) ? props.initialTag : ''
  version.value = drafts.value.some(v => v.id === props.initialVersion) ? props.initialVersion : ''
  visible.value = true
}
async function download() {
  try {
    triggerBlobDownload((await downloadRuleTemplate()).blob, '审核规则导入模板.xlsx')
  } catch (e) {
    showErrorToast(e)
  }
}
function choose(event: Event) {
  const el = event.target as HTMLInputElement
  const file = el.files?.[0]
  el.value = ''
  if (!file) return
  resetPreview()
  selectedFile.value = undefined
  if (!file.name.toLowerCase().endsWith('.xlsx') || file.size > 2 * 1024 * 1024) {
    error.value = '请选择不超过 2 MiB 的 .xlsx 文件'
    return
  }
  selectedFile.value = file
  const nextName = file.name.slice(0, -5).slice(0, 64)
  if (!name.value.trim() || name.value === suggestedName) name.value = nextName
  suggestedName = nextName
  if (ready.value) void inspect()
}
async function inspect() {
  if (!selectedFile.value || !ready.value || saving.value || reading.value) return
  resetPreview()
  const current = generation
  reading.value = true
  try {
    const plan = await previewRules(selectedFile.value, target.value)
    if (generation === current) preview.value = plan
  } catch (e) {
    if (generation === current) error.value = e instanceof Error ? e.message : '预览失败，请检查文件和目标版本'
  } finally {
    if (generation === current) reading.value = false
  }
}
async function commit() {
  const key = preview.value?.preview_key
  if (!key || !selectedFile.value || saving.value || reading.value) return
  saving.value = true
  try {
    const receipt = await commitRules(selectedFile.value, target.value, key)
    visible.value = false
    emit('saved', receipt)
  } catch (e) {
    resetPreview()
    error.value = e instanceof Error ? e.message : '请核对目标草稿后重新预览'
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <el-button :icon="Upload" @click="open">导入审核规则</el-button>
  <el-dialog v-model="visible" title="导入审核规则" top="5vh" width="min(1080px, 94vw)" append-to-body
    :show-close="!saving" :close-on-click-modal="false" :close-on-press-escape="!saving"
    destroy-on-close @close="resetPreview">
    <div class="import-body">
      <div class="guide">
        <div>
          <strong>Excel 首行须有要点编号、要点标题、判定标准</strong>
          <p>支持单表或「审核规则」工作表，最多 1000 条、2 MiB。编号不能重复，示例页不导入。</p>
        </div>
        <el-button :icon="Download" @click="download">下载模板和示例</el-button>
      </div>
      <el-form label-position="top" class="targets" :disabled="saving">
        <el-form-item label="组件标签">
          <el-select v-model="tag" filterable placeholder="选择启用中的标签" @change="version = ''">
            <el-option v-for="t in tags" :key="t.id" :value="t.id" :label="t.name" />
          </el-select>
        </el-form-item>
        <el-form-item label="导入到">
          <el-select v-model="version" :empty-values="[undefined, null]" placeholder="新建草稿">
            <el-option value="" label="新建草稿" />
            <el-option v-for="d in drafts" :key="d.id" :value="d.id" :label="'追加到 · ' + d.name" />
          </el-select>
        </el-form-item>
        <el-form-item v-if="!version" label="新版本名称">
          <el-input v-model="name" maxlength="64" placeholder="默认使用文件名，可修改" />
        </el-form-item>
        <p v-else class="hint">只追加新编号，不覆盖原有审核点。</p>
      </el-form>
      <p v-if="tags.some(t => t.id === tag && t.is_global)" class="hint">
        通用版本发布时至少要有一条强制规则。项目专用规则建议导入对应的组件标签。
      </p>
      <div class="file-row">
        <input ref="input" type="file" hidden accept=".xlsx" aria-label="选择规则导入文件" @change="choose" />
        <el-button :disabled="saving" :icon="Upload" @click="input?.click()">{{ selectedFile ? '更换文件' : '选择 Excel 文件' }}</el-button>
        <span class="filename">{{ selectedFile?.name || '选择后自动预览，确认前不会写入规则库' }}</span>
        <el-button v-if="selectedFile" :disabled="!ready || saving" :loading="reading" @click="inspect">
          {{ preview ? '重新预览' : '预览规则' }}
        </el-button>
      </div>
      <el-alert v-if="error" :title="error" type="error" :closable="false" />
      <template v-if="preview">
        <div class="status">
          <strong>{{ preview.tag_name }} / {{ preview.version_name }}</strong>
          <span>原有 {{ preview.existing }} 条 · 可导入 {{ preview.created }} 条</span>
          <span v-if="preview.errors" class="problem">有 {{ preview.errors }} 行错误，请修正后重新上传</span>
          <el-checkbox v-if="preview.errors" v-model="onlyErrors">只看错误</el-checkbox>
        </div>
        <div :key="[page.page, page.size, onlyErrors].join('-')" class="table-wrap">
          <table aria-label="审核规则导入预览">
            <thead><tr><th>行号</th><th>编号及标题</th><th>判定标准</th><th>类型及程度</th><th>检查结果</th></tr></thead>
            <tbody>
              <tr v-for="r in page.rows" :key="r.row" :class="{ invalid: r.error }">
                <td>{{ r.row }}</td>
                <td><span class="code">{{ r.code || '—' }}</span><strong>{{ r.title || '—' }}</strong><small>{{ r.category }}</small></td>
                <td>{{ r.standard || '—' }}
                  <details>
                    <summary>依据、取证及整改</summary>
                    <p>关联合同 {{ r.requires_contract_basis === true ? '是' : r.requires_contract_basis === false ? '否' : '待修正' }}</p>
                    <p>合同依据　{{ r.contract_basis || '—' }}</p>
                    <p>取证说明　{{ r.evidence_guidance || '—' }}</p>
                    <p>整改建议　{{ r.suggestion || '—' }}</p>
                  </details>
                </td>
                <td>{{ r.rule_type === 'mandatory' ? '强制' : r.rule_type === 'custom' ? '自定义' : '待修正' }}
                  <small>{{ r.severity && SEVERITY_META[r.severity]?.label || '待修正' }}</small>
                </td>
                <td :class="{ problem: r.error }">{{ r.error || '新增' }}</td>
              </tr>
            </tbody>
          </table>
        </div>
        <ListPagination v-model:page="page.page" v-model:size="page.size" :total="page.total" />
      </template>
    </div>
    <template #footer>
      <div class="actions">
        <span>导入仅写入草稿，发布后生效。</span>
        <el-button :disabled="saving" @click="visible = false">取消</el-button>
        <el-button type="primary" :loading="saving" :disabled="!preview?.preview_key || reading" @click="commit">
          {{ preview?.preview_key ? '确认导入 ' + preview.created + ' 条' : '确认导入' }}
        </el-button>
      </div>
    </template>
  </el-dialog>
</template>

<style scoped>
.import-body { display: grid; gap: 14px; max-height: 70vh; overflow: auto; font-size: 13px; }
.guide, .file-row, .status, .actions { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; }
.guide { padding: 13px 16px; background: #f4f7fc; border: 1px solid #dce5f1; border-radius: 6px; justify-content: space-between; }
p { margin: 4px 0 0; line-height: 1.55; }
.targets { display: grid; grid-template-columns: 1fr 1fr 1.2fr; align-items: end; gap: 14px; }
.targets :deep(.el-form-item) { margin: 0; min-width: 0; }
.hint { padding-bottom: 5px; }
.filename, .actions span, .hint, small, .code { color: var(--text-muted); }
.filename { flex: 1; min-width: 120px; overflow-wrap: anywhere; }
.problem { color: #b42b25; }
.status strong { overflow-wrap: anywhere; }
.status :deep(.el-checkbox) { margin-left: auto; }
.table-wrap { max-height: 35vh; overflow: auto; border: 1px solid var(--border-light); border-radius: 5px; }
table { width: 100%; min-width: 720px; table-layout: fixed; border-collapse: collapse; line-height: 1.5; }
th, td { padding: 8px 11px; text-align: left; vertical-align: top; overflow-wrap: anywhere; white-space: pre-wrap; border-bottom: 1px solid var(--border-light); }
th { position: sticky; top: 0; background: #f4f7fa; }
th:first-child { width: 58px; }
th:nth-child(2) { width: 21%; }
th:nth-child(4) { width: 108px; }
th:last-child { width: 19%; }
.invalid { background: #fff6f4; }
small, .code { display: block; font-size: 12px; }
summary { margin-top: 4px; cursor: pointer; color: var(--brand-primary); font-size: 12px; }
.actions span { margin-right: auto; font-size: 13px; }
.actions .el-button { margin-left: 0; }
@media (max-width: 720px) { .targets { grid-template-columns: 1fr; } }
</style>
