<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { onBeforeRouteLeave } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { CopyDocument, Delete, Lock, Plus, Refresh, RefreshLeft } from '@element-plus/icons-vue'
import {
  deleteContractPromptTemplate,
  listContractPromptTemplates,
  restoreContractPromptTemplate,
  saveContractPromptTemplate,
  type ContractPromptLibrary,
  type ContractPromptTemplate,
} from '@/api/contractRules'
import { ApiError } from '@/api/http'
import { useAuthStore } from '@/stores/auth'

if (window.opener) window.opener = null
const auth = useAuthStore()
const library = ref<ContractPromptLibrary>()
const shared = computed(() => library.value?.scope === 'shared')
const groups = computed(() => {
  const items = library.value?.items.filter((t) => t.id !== 'custom') ?? []
  return [
    { label: '内置模板', items: items.filter((t) => t.builtin) },
    { label: '自建模板', items: items.filter((t) => !t.builtin) },
  ]
})
const current = ref<ContractPromptTemplate>()
const name = ref('')
const content = ref('')
const tab = ref('edit')
const busy = ref(false)
const loading = ref(false)
const disabled = computed(() => busy.value || loading.value)
const error = ref('')
const dirty = computed(() =>
  name.value !== (current.value?.name ?? '') || content.value !== (current.value?.content ?? ''),
)
const length = computed(() => Array.from(content.value).length)
const validContent = computed(() => !!content.value.trim() && length.value <= 8000)
function validName(value: string) {
  return !!value.trim() && Array.from(value.trim()).length <= 80
}

function select(item?: ContractPromptTemplate) {
  current.value = item
  name.value = item?.name ?? ''
  content.value = item?.content ?? ''
  tab.value = 'edit'
  error.value = ''
}

function setLibrary(data: ContractPromptLibrary, id?: string) {
  library.value = data
  select(data.items.find((t) => t.id === id) ?? data.items.find((t) => t.default) ?? data.items[0])
}

async function canDiscard() {
  if (busy.value) return false
  if (!dirty.value) return true
  try {
    await ElMessageBox.confirm('当前模板有未保存的修改。确定放弃这些修改吗？', '放弃修改', {
      type: 'warning', confirmButtonText: '放弃修改', cancelButtonText: '继续编辑',
    })
    return true
  } catch {
    return false
  }
}

async function switchTemplate(item?: ContractPromptTemplate) {
  if (await canDiscard()) select(item)
}

async function refresh() {
  if (loading.value || !(await canDiscard())) return
  loading.value = true
  error.value = ''
  try {
    setLibrary(await listContractPromptTemplates(), current.value?.id)
  } catch (e) {
    error.value = e instanceof Error ? e.message : '模板加载失败，请刷新重试'
  } finally {
    loading.value = false
  }
}

const actions = { save: '保存模板', copy: '另存为', restore: '恢复默认', delete: '删除模板' }
async function submit(action: keyof typeof actions) {
  if (disabled.value || !library.value) return
  const { scope } = library.value
  const target = current.value
  const label = actions[action]
  let title = name.value.trim()
  busy.value = true
  try {
    if (action === 'copy') {
      const result = await ElMessageBox.prompt(
        shared.value
          ? '将当前正文另存为团队共享模板，所有成员都能查看和使用。原模板保持不变。'
          : '将当前正文另存为个人模板。原模板保持不变。',
        '另存为自建模板', {
          confirmButtonText: '另存为', cancelButtonText: '取消', inputPlaceholder: '新模板名称，最多 80 字',
          inputValidator: (v: string) => validName(v || '') || '请输入 1 至 80 字的模板名称',
        },
      )
      title = result.value.trim()
    } else if (shared.value || action !== 'save') {
      const effect = action === 'delete' ? `删除「${target?.name}」后无法撤销。`
        : action === 'restore' ? `将「${target?.name}」恢复为内置默认正文。` : `保存「${title}」后，团队成员将使用新版本。`
      const scopeText = shared.value && action !== 'save' ? '此操作对团队所有成员生效。' : ''
      const lost = action !== 'save' && dirty.value ? '未保存的修改也会丢失。' : ''
      await ElMessageBox.confirm(
        `${effect}${lost}${scopeText}已入队任务和历史草稿保持不变。`,
        shared.value ? '团队工作区 · ' + label : label,
        { type: 'warning', confirmButtonText: label, cancelButtonText: '取消' },
      )
    }
    if (!auth.isAuthenticated) return
    let data
    if (action === 'delete' || action === 'restore') {
      if (!target) return
      data = action === 'delete'
        ? await deleteContractPromptTemplate(scope, target)
        : await restoreContractPromptTemplate(scope, target)
    } else {
      data = await saveContractPromptTemplate(scope, title, content.value, action === 'copy' ? undefined : target)
    }
    setLibrary(data, data.id)
    ElMessage.success(action === 'delete' ? '模板已删除' : action === 'restore' ? '已恢复内置默认值' : '模板已保存')
  } catch (e) {
    if (e === 'cancel' || e === 'close') return
    error.value = e instanceof Error ? e.message : '未能更新模板，请重试'
    if (target && e instanceof ApiError && [404, 409].includes(e.httpStatus)) {
      error.value += '。当前编辑已保留，可另存为新模板，或刷新列表查看最新版本。'
    }
  } finally {
    busy.value = false
  }
}

function beforeUnload(event: BeforeUnloadEvent) {
  if (dirty.value) {
    event.preventDefault()
    event.returnValue = true
  }
}
onBeforeRouteLeave(() => !auth.isAuthenticated || canDiscard())
onMounted(() => {
  window.addEventListener('beforeunload', beforeUnload)
  void refresh()
})
onBeforeUnmount(() => window.removeEventListener('beforeunload', beforeUnload))
</script>

<template>
  <section class="page-container templates">
    <header class="page-header">
      <div class="page-header-left">
        <el-link @click="$router.push('/rules')">审核规则管理</el-link>
        <h1>合同规则提示词模板</h1>
      </div>
      <div class="page-header-actions">
        <el-button @click="$router.push('/rules/contracts')">合同规则待确认</el-button>
        <el-button :icon="Refresh" :loading="loading" :disabled="busy" @click="refresh">刷新列表</el-button>
        <el-button type="primary" :icon="Plus" :disabled="disabled || !current" @click="switchTemplate()">
          新建模板
        </el-button>
      </div>
    </header>
    <el-alert v-if="error" :title="error" type="error" show-icon :closable="false" />
    <div v-if="library" class="workspace">
      <nav aria-label="模板列表" class="surface-card directory">
        <div v-for="group in groups" :key="group.label">
          <h2>{{ group.label }} <span class="tabular-nums">{{ group.items.length }}</span></h2>
          <button v-for="item in group.items" :key="item.id" type="button" :disabled="disabled"
            :aria-pressed="current?.id === item.id" @click="current?.id !== item.id && switchTemplate(item)">
            <span class="item-name">{{ item.name }}</span>
            <span v-if="item.builtin && (item.default || item.modified)" class="item-badges">
              <span v-if="item.default" class="default-tag">默认</span>
              <small v-if="item.modified">已修改</small>
            </span>
          </button>
          <p v-if="!group.items.length">可新建模板，或将已有模板另存为自建模板。</p>
        </div>
      </nav>
      <article class="surface-card editor">
        <header class="editor-header">
          <h2 class="surface-card-title">{{ current?.builtin ? current.name : current ? '编辑自建模板' : '新建模板' }}</h2>
          <span v-if="current?.builtin && current.default" class="default-tag">默认模板</span>
          <span v-if="dirty" role="status" class="unsaved">未保存</span>
        </header>
        <p class="scope">
          <strong>{{ shared ? '团队工作区 · 所有成员共享' : '个人工作区 · 仅自己可用' }}</strong>
          保存后用于新任务，已入队任务和历史草稿保留原提示词。
        </p>
        <p v-if="current?.builtin && current.default" class="default-note">
          新建合同规则任务默认选用此模板（精简履约验收，保留人数/岗位/每班人数配置及适用条件，通用保密/管理/付款等参考条款默认折叠免逐条）；可按需微调并随时恢复默认，或另存为自建模板。
        </p>
        <div v-if="!current?.builtin" class="name">
          <label for="template-name">模板名称</label>
          <el-input id="template-name" v-model="name" :disabled="disabled" placeholder="输入 1 至 80 字的模板名称" />
          <span v-if="name && !validName(name)" class="invalid">请输入 1 至 80 字</span>
        </div>
        <el-tabs v-model="tab">
          <el-tab-pane label="模板正文" name="edit">
            <textarea :key="current?.id" v-model="content" class="prompt" aria-label="模板正文"
              :disabled="disabled" placeholder="描述提取哪些合同义务、适用条件和排除范围" />
          </el-tab-pane>
          <el-tab-pane label="完整系统提示词" name="preview">
            <pre :key="current?.id" class="prompt preview" tabindex="0">{{ content + '\n\n' + library.protocol }}</pre>
          </el-tab-pane>
        </el-tabs>
        <div class="hint">
          <el-icon><Lock /></el-icon>
          证据、逐字引文和输出协议由系统自动追加，只读。
          <span class="tabular-nums" :class="{ invalid: dirty && !validContent }">正文 {{ length }} / 8000</span>
        </div>
        <footer>
          <el-button v-if="current?.builtin" :icon="RefreshLeft"
            :disabled="disabled || !current.modified" @click="submit('restore')">恢复默认</el-button>
          <el-button v-else-if="current" type="danger" plain :icon="Delete"
            :disabled="disabled" @click="submit('delete')">删除模板</el-button>
          <div class="actions">
            <el-button v-if="dirty" :disabled="disabled" @click="switchTemplate(current)">放弃修改</el-button>
            <el-button v-if="current" :icon="CopyDocument" :disabled="disabled || !validContent"
              @click="submit('copy')">另存为</el-button>
            <el-button type="primary" :disabled="disabled || !dirty || !validName(name) || !validContent"
              @click="submit('save')">保存模板</el-button>
          </div>
        </footer>
      </article>
    </div>
    <p v-else-if="loading" role="status">正在加载模板…</p>
  </section>
</template>

<style scoped>
.templates { gap: 12px; }
.page-header { align-items: center; }
.page-header-left .el-link { font-size: 12px; margin-bottom: 4px; }
.workspace {
  display: grid;
  grid-template-columns: clamp(225px, 21vw, 300px) minmax(0, 1fr);
  align-items: start;
  gap: 12px;
}
.directory {
  max-height: calc(100dvh - 160px);
  overflow: auto;
  padding: 12px 8px;
}
.directory div + div {
  margin-top: 14px;
  padding-top: 10px;
  border-top: 1px solid var(--border-light);
}
.directory h2, .directory p {
  margin: 6px 10px;
  font-size: 13px;
  color: var(--text-muted);
}
.directory h2 { display: flex; justify-content: space-between; font-weight: 600; }
.directory button {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  width: 100%;
  text-align: left;
  font: inherit;
  border: 0;
  border-radius: var(--radius-sm);
  padding: 11px 10px;
  background: none;
  color: var(--text-primary);
  cursor: pointer;
  overflow-wrap: anywhere;
}
.item-name { min-width: 0; }
.item-badges { flex: none; display: inline-flex; align-items: center; gap: 6px; }
.default-tag {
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
.directory small { flex: none; color: var(--brand-primary); }
.directory button:hover { background: var(--table-row-hover); }
.directory button[aria-pressed='true'] {
  background: var(--brand-primary-soft);
  box-shadow: inset 3px 0 var(--brand-primary);
  color: var(--brand-primary);
  font-weight: 600;
}
.editor { min-width: 0; }
.editor-header, .name, .hint, footer { display: flex; align-items: center; gap: 10px; }
.editor-header { min-height: 24px; }
.unsaved { color: var(--status-missing); font-size: 13px; }
.scope { margin: 5px 0 12px; font-size: 13px; color: var(--text-muted); }
.scope strong { color: var(--brand-primary); font-weight: 500; margin-right: 8px; }
.default-note {
  margin: 0 0 12px;
  padding: 8px 10px;
  border: 1px solid var(--brand-primary-border);
  border-radius: var(--radius-sm);
  background: var(--brand-primary-soft);
  font-size: 12.5px;
  line-height: 1.6;
  color: var(--text-secondary);
}
.name { margin-bottom: 8px; white-space: nowrap; }
.name .el-input { flex: 1; }
.invalid { color: var(--status-fail); }
.prompt {
  display: block;
  margin: 0;
  width: 100%;
  height: clamp(230px, calc(100dvh - 485px), 660px);
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-sm);
  padding: 14px 16px;
  background: var(--bg-surface);
  font: inherit;
  line-height: 1.85;
  color: var(--text-primary);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  overflow: auto;
  resize: vertical;
}
.prompt:focus { outline-offset: -2px; }
.preview { background: var(--bg-canvas); border-color: var(--border-light); }
.hint { margin-top: 10px; gap: 5px; font-size: 13px; color: var(--text-muted); }
.hint span, .actions { margin-left: auto; }
footer { margin-top: 16px; border-top: 1px solid var(--border-light); padding-top: 14px; }
</style>
