<script setup lang="ts">
import TraceNumber from '@/components/TraceNumber.vue'
import { useListPage } from '@/utils/listPagination'
import ListPagination from '@/components/ListPagination.vue'
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { ElMessage, ElMessageBox, type FormInstance, type FormRules } from 'element-plus'
import {
  ArrowDown,
  CircleCheckFilled,
  CircleCloseFilled,
  Connection,
  Cpu,
  Delete,
  Grid,
  List,
  Loading,
  Plus,
  Refresh,
  RemoveFilled,
  Stamp,
  TurnOff,
  VideoPlay,
  View,
  WarnTriangleFilled,
} from '@element-plus/icons-vue'
import AuditRoleEditor, { type AuditRoleEditorExpose } from '@/components/AuditRoleEditor.vue'
import {
  createModel,
  deleteModel,
  listModels,
  testModelForm,
  testSavedModel,
  updateModel,
  type UpsertModelPayload,
} from '@/api/models'
import { getErrorMessage as errMsg } from '@/api/http'
import type { AuditRole, ModelConfigItem, ModelTestResult, TextProtocol } from '@/api/types'

interface TestState {
  loading: boolean
  result: ModelTestResult | null
  error: string
}

const loading = ref(false)
const rows = ref<ModelConfigItem[]>([])
const modelsPage = useListPage(() => rows.value)
const busyIds = reactive(new Set<string>())
const viewMode = ref<'cards' | 'table'>('cards')
const testStates = reactive<Record<string, TestState>>({})

function displayEndpoint(row: ModelConfigItem): string {
  return row.url?.trim() || row.base_url
}

function displayName(row: ModelConfigItem): string {
  return row.name?.trim() || displayEndpoint(row)
}

function displayRoleName(row: ModelConfigItem): string {
  return row.audit_role?.name?.trim() || ''
}

const modelSummary = computed(() => {
  const total = rows.value.length
  const enabledCount = rows.value.filter((r) => r.enabled).length
  const defaultAudit = rows.value.find((r) => r.is_default_audit) ?? null
  const defaultVision = rows.value.find((r) => r.is_default_vision) ?? null
  return {
    total,
    enabledCount,
    defaultAuditName: defaultAudit ? displayName(defaultAudit) : '未指定',
    defaultVisionName: defaultVision ? displayName(defaultVision) : '未指定',
  }
})

function usesStream(row: Pick<ModelConfigItem, 'capabilities' | 'text_protocol'>): boolean {
  return row.capabilities.supports_text && row.text_protocol === 'stream'
}

function streamTokens(windowSize: number): number {
  return Math.min(16384, Math.floor(windowSize / 2))
}

function capabilitySpecText(row: ModelConfigItem): string {
  const caps: string[] = []
  if (row.capabilities.supports_text) caps.push('文本')
  if (row.capabilities.supports_vision) caps.push('视觉 VLM')
  if (row.capabilities.supports_embedding) caps.push('向量')
  const mode = caps.length ? caps.join(' / ') : '未选择模型能力'
  const responseMode = row.capabilities.supports_text ? (usesStream(row) ? '流式' : '非流式') : ''
  const keyPart = row.has_api_key ? '密钥已配置' : '未配置密钥'
  return [mode, responseMode, keyPart].filter(Boolean).join(' · ')
}

let loadSeq = 0
async function load(): Promise<void> {
  const seq = ++loadSeq
  loading.value = true
  try {
    const next = await listModels()
    if (seq !== loadSeq) return
    for (const id of Object.keys(testStates)) delete testStates[id]
    rows.value = next
  } catch (e) {
    if (seq === loadSeq) ElMessage.error(errMsg(e, '加载模型列表失败'))
  } finally {
    if (seq === loadSeq) loading.value = false
  }
}

function ensureTestState(id: string): TestState {
  if (!testStates[id]) {
    testStates[id] = { loading: false, result: null, error: '' }
  }
  return testStates[id]
}

async function runSavedTest(row: ModelConfigItem): Promise<void> {
  const st = ensureTestState(row.id)
  if (st.loading) return
  const label = displayName(row)
  st.loading = true
  st.result = null
  st.error = ''
  try {
    st.result = await testSavedModel(row.id)
    if (testStates[row.id] !== st) return
    if (st.result.ok) ElMessage.success(`「${label}」连接成功`)
    else ElMessage.warning(`「${label}」连接失败`)
  } catch (e) {
    if (testStates[row.id] !== st) return
    st.error = errMsg(e, '连接失败')
    ElMessage.error(st.error)
  } finally {
    st.loading = false
  }
}

async function patchModel(
  row: ModelConfigItem,
  payload: Partial<UpsertModelPayload>,
  okText: string,
): Promise<void> {
  if (busyIds.has(row.id)) return
  busyIds.add(row.id)
  try {
    await updateModel(row.id, payload)
    ElMessage.success(okText)
    await load()
  } catch (e) {
    ElMessage.error(errMsg(e, '操作失败'))
  } finally {
    busyIds.delete(row.id)
  }
}

function setDefaultAudit(row: ModelConfigItem): void {
  void patchModel(row, { is_default_audit: true }, `已将「${displayName(row)}」设为默认审核模型`)
}

function setDefaultVision(row: ModelConfigItem): void {
  void patchModel(row, { is_default_vision: true }, `已将「${displayName(row)}」设为默认视觉模型`)
}

async function toggleEnabled(row: ModelConfigItem): Promise<void> {
  const next = !row.enabled
  if (!next) {
    try {
      await ElMessageBox.confirm(
        `停用后「${displayName(row)}」将不再参与审核调用，确定停用？`,
        '停用模型',
        { type: 'warning', confirmButtonText: '停用', cancelButtonText: '取消' },
      )
    } catch {
      return
    }
  }
  await patchModel(row, { enabled: next }, next ? '模型已启用' : '模型已停用')
}

async function removeModel(row: ModelConfigItem): Promise<void> {
  try {
    await ElMessageBox.confirm(
      `确定删除模型配置「${displayName(row)}」？此操作不可恢复。`,
      '删除模型',
      { type: 'warning', confirmButtonText: '删除', cancelButtonText: '取消' },
    )
  } catch {
    return
  }
  if (busyIds.has(row.id)) return
  busyIds.add(row.id)
  try {
    await deleteModel(row.id)
    delete testStates[row.id]
    ElMessage.success('模型已删除')
    await load()
  } catch (e) {
    ElMessage.error(errMsg(e, '删除失败'))
  } finally {
    busyIds.delete(row.id)
  }
}

function handleModelCommand(cmd: string, row: ModelConfigItem): void {
  if (cmd === 'defaultAudit') setDefaultAudit(row)
  else if (cmd === 'defaultVision') setDefaultVision(row)
  else if (cmd === 'toggleEnabled') void toggleEnabled(row)
  else if (cmd === 'delete') void removeModel(row)
}

// ---------- Create / Edit dialog ----------
interface ModelForm {
  endpoint: string
  api_key: string
  name: string
  model_id: string
  capabilities: {
    supports_text: boolean
    supports_vision: boolean
    supports_embedding: boolean
  }
  is_default_audit: boolean
  is_default_vision: boolean
  enabled: boolean
  temperature: number
  max_tokens: number
  context_window: number
  timeout_sec: number
  max_retries: number
  max_concurrency: number
  supports_json_mode: boolean
  text_protocol: TextProtocol
}

function defaultForm(): ModelForm {
  return {
    endpoint: '',
    api_key: '',
    name: '',
    model_id: '',
    capabilities: { supports_text: true, supports_vision: false, supports_embedding: false },
    is_default_audit: false,
    is_default_vision: false,
    enabled: true,
    temperature: 0.0,
    max_tokens: 4096,
    context_window: 32768,
    timeout_sec: 120,
    max_retries: 2,
    max_concurrency: 4,
    supports_json_mode: true,
    text_protocol: 'stream',
  }
}

const dialogVisible = ref(false)
const saving = ref(false)
const editingId = ref<string>('')
const editingAddressField = ref<'url' | 'base_url'>('url')
const originalEndpoint = ref('')
const originalModelId = ref('')
const originalHasKey = ref(false)
const optionalOpen = ref(false)
const dialogSessionSeq = ref(0)
const editingInitialRole = ref<AuditRole | null>(null)
const formRef = ref<FormInstance>()
const roleEditorRef = ref<AuditRoleEditorExpose>()
const form = reactive<ModelForm>(defaultForm())
const formTest = reactive<TestState>({ loading: false, result: null, error: '' })

const isEdit = computed(() => editingId.value !== '')
const isLegacyBaseUrlEdit = computed(
  () => isEdit.value && editingAddressField.value === 'base_url',
)
const endpointChanged = computed(
  () => isEdit.value && form.endpoint.trim() !== originalEndpoint.value.trim(),
)
const needReenterKey = computed(() => endpointChanged.value && !form.api_key.trim())
const hasOptionalValues = computed(() => Boolean(form.name.trim() || form.model_id.trim()))

const formRules: FormRules = {
  endpoint: [
    {
      required: true,
      validator: (_r: unknown, v: string, cb: (err?: Error) => void) => {
        if (!v?.trim()) cb(new Error('请输入网关 URL'))
        else cb()
      },
      trigger: 'blur',
    },
  ],
  api_key: [
    {
      validator: (_r: unknown, v: string, cb: (err?: Error) => void) => {
        if (!isEdit.value && !v?.trim()) {
          cb(new Error('请输入 API Key'))
          return
        }
        if (needReenterKey.value) {
          cb(new Error('网关地址已修改，请重新填写 API Key'))
          return
        }
        cb()
      },
      trigger: 'blur',
    },
  ],
}

function onOptionalToggle(e: Event): void {
  const el = e.currentTarget as HTMLDetailsElement | null
  if (el) optionalOpen.value = el.open
}

function onEndpointInput(): void {
  if (form.endpoint.trim()) {
    formRef.value?.clearValidate('endpoint')
  }
  if (isEdit.value && !needReenterKey.value) {
    formRef.value?.clearValidate('api_key')
  }
}

function onApiKeyInput(): void {
  if (form.api_key.trim()) {
    formRef.value?.clearValidate('api_key')
  }
}

let testSeq = 0
watch(form, resetFormTest, { flush: 'sync' })
watch(dialogVisible, resetFormTest, { flush: 'sync' })
watch(() => [form.enabled, form.capabilities.supports_text, form.capabilities.supports_vision], () => {
  if (!form.enabled || !form.capabilities.supports_text) form.is_default_audit = false
  if (!form.enabled || !form.capabilities.supports_vision) form.is_default_vision = false
})
function resetFormTest(): void {
  testSeq++
  formTest.loading = false
  formTest.result = null
  formTest.error = ''
}

function openCreate(): void {
  Object.assign(form, defaultForm())
  editingId.value = ''
  editingAddressField.value = 'url'
  originalEndpoint.value = ''
  originalModelId.value = ''
  originalHasKey.value = false
  optionalOpen.value = false
  dialogSessionSeq.value += 1
  editingInitialRole.value = null
  resetFormTest()
  dialogVisible.value = true
  formRef.value?.clearValidate()
  roleEditorRef.value?.clearValidation()
}

function openEdit(row: ModelConfigItem): void {
  const hasUrl = Boolean(row.url?.trim())
  const addressField: 'url' | 'base_url' = hasUrl ? 'url' : 'base_url'
  const endpoint = hasUrl ? row.url!.trim() : row.base_url.trim()

  Object.assign(form, {
    endpoint,
    api_key: '',
    name: row.name ?? '',
    model_id: row.model_id ?? '',
    capabilities: { ...row.capabilities },
    is_default_audit: row.is_default_audit,
    is_default_vision: row.is_default_vision,
    enabled: row.enabled,
    temperature: row.temperature,
    max_tokens: row.max_tokens,
    context_window: row.context_window,
    timeout_sec: row.timeout_sec,
    max_retries: row.max_retries,
    max_concurrency: row.max_concurrency,
    supports_json_mode: row.supports_json_mode,
    text_protocol: row.text_protocol ?? 'standard',
  })
  editingId.value = row.id
  editingAddressField.value = addressField
  originalEndpoint.value = endpoint
  originalModelId.value = (row.model_id ?? '').trim()
  originalHasKey.value = row.has_api_key
  optionalOpen.value = false
  dialogSessionSeq.value += 1
  editingInitialRole.value = row.audit_role
    ? { name: row.audit_role.name, content: row.audit_role.content }
    : null
  resetFormTest()
  dialogVisible.value = true
  formRef.value?.clearValidate()
  roleEditorRef.value?.clearValidation()
}

function buildBasePayload(): UpsertModelPayload {
  const endpoint = form.endpoint.trim()
  const name = form.name.trim()
  const modelId = form.model_id.trim()
  const key = form.api_key.trim()
  const capabilities = { ...form.capabilities }

  const payload: UpsertModelPayload = {
    api_key: key ? key : isEdit.value ? null : '',
    capabilities,
    is_default_audit: form.enabled && capabilities.supports_text && form.is_default_audit,
    is_default_vision: form.enabled && capabilities.supports_vision ? form.is_default_vision : false,
    enabled: form.enabled,
    temperature: form.temperature,
    max_tokens: form.max_tokens,
    context_window: form.context_window,
    timeout_sec: form.timeout_sec,
    max_retries: form.max_retries,
    max_concurrency: form.max_concurrency,
    supports_json_mode: form.supports_json_mode,
    text_protocol: form.text_protocol,
  }

  if (!isEdit.value || editingAddressField.value === 'url') {
    payload.url = endpoint
  } else {
    payload.base_url = endpoint
  }

  if (name || isEdit.value) {
    payload.name = name
  }

  if (modelId !== '') {
    payload.model_id = modelId
  } else if (isEdit.value && originalModelId.value !== '') {
    payload.model_id = ''
  }

  return payload
}

async function submitForm(): Promise<void> {
  if (!formRef.value || saving.value) return
  const session = dialogSessionSeq.value
  const valid = await formRef.value.validate().catch(() => false)
  if (saving.value || !dialogVisible.value || session !== dialogSessionSeq.value) return
  const roleResult = roleEditorRef.value?.resolveForModelSave()
  if (needReenterKey.value) {
    ElMessage.warning('网关地址已修改，请重新填写 API Key')
    return
  }
  if (roleResult && !roleResult.valid) {
    ElMessage.warning(roleResult.errorMessage || '请检查审核职责配置')
    return
  }
  if (!isEdit.value && !form.api_key.trim()) {
    ElMessage.warning('请输入 API Key')
    return
  }
  if (!valid) return
  saving.value = true
  try {
    const payload = buildBasePayload()
    if (roleResult && !roleResult.omitField && roleResult.role) {
      payload.audit_role = {
        name: roleResult.role.name,
        content: roleResult.role.content,
      }
    }
    if (isEdit.value) {
      await updateModel(editingId.value, payload)
      delete testStates[editingId.value]
      ElMessage.success('模型配置已更新')
    } else {
      await createModel(payload)
      ElMessage.success('模型配置已创建')
    }
    if (session === dialogSessionSeq.value) dialogVisible.value = false
    await load()
  } catch (e) {
    ElMessage.error(errMsg(e, '保存失败'))
  } finally {
    saving.value = false
  }
}

async function runFormTest(): Promise<void> {
  if (!formRef.value || formTest.loading) return
  resetFormTest()
  const seq = testSeq
  const valid = await formRef.value
    .validateField(['endpoint', 'api_key'])
    .then(() => true)
    .catch(() => false)
  if (seq !== testSeq) return
  if (needReenterKey.value) {
    ElMessage.warning('网关地址已修改，请重新填写 API Key')
    return
  }
  if (!isEdit.value && !form.api_key.trim()) {
    ElMessage.warning('请输入 API Key')
    return
  }
  if (!valid) return
  formTest.loading = true
  try {
    const payload: Partial<UpsertModelPayload> & { config_id?: string } = buildBasePayload()
    if (isEdit.value) payload.config_id = editingId.value
    const result = await testModelForm(payload)
    if (seq === testSeq) formTest.result = result
  } catch (e) {
    if (seq === testSeq) formTest.error = errMsg(e, '测试连接失败')
  } finally {
    if (seq === testSeq) formTest.loading = false
  }
}

onBeforeUnmount(() => {
  loadSeq++
  testSeq++
  for (const id of Object.keys(testStates)) delete testStates[id]
})
onMounted(() => {
  void load()
})
</script>

<template>
  <div class="page-container models-page" data-models-page>
    <header class="page-header models-header">
      <div class="page-header-left">
        <h1>模型配置</h1>
        <p v-if="rows.length > 0" class="header-meta tabular-nums">
          <span>共 {{ modelSummary.total }} 个模型，已启用 {{ modelSummary.enabledCount }} 个</span>
          <span class="meta-dot">·</span>
          <span>默认审核：{{ modelSummary.defaultAuditName }}</span>
          <span class="meta-dot">·</span>
          <span>默认视觉：{{ modelSummary.defaultVisionName }}</span>
          <span class="meta-dot">·</span>
          <span>API Key 在服务器加密保存</span>
        </p>
        <p v-else>添加审核或视觉模型。API Key 在服务器加密保存，页面不显示原值。</p>
      </div>
      <div class="page-header-actions">
        <el-radio-group
          v-if="rows.length > 0"
          v-model="viewMode"
          size="default"
          aria-label="视图切换"
          data-view-mode
        >
          <el-radio-button value="cards">
            <span class="view-switch-label">
              <el-icon><Grid /></el-icon>
              <span>卡片</span>
            </span>
          </el-radio-button>
          <el-radio-button value="table">
            <span class="view-switch-label">
              <el-icon><List /></el-icon>
              <span>清单</span>
            </span>
          </el-radio-button>
        </el-radio-group>
        <el-button :icon="Refresh" :loading="loading" @click="load">刷新</el-button>
        <el-button type="primary" :icon="Plus" data-open-create @click="openCreate">
          新增模型
        </el-button>
      </div>
    </header>

    <div v-loading="loading" class="model-content-wrap">
      <!-- Composed Empty State -->
      <div
        v-if="!loading && rows.length === 0"
        class="surface-card empty-state-card"
        data-models-empty
      >
        <el-icon class="empty-state-icon"><Cpu /></el-icon>
        <div class="empty-state-title">还没有添加模型</div>
        <div class="empty-state-desc">点击「新增模型」，填写接口地址和 API Key。</div>
        <el-button type="primary" :icon="Plus" @click="openCreate">新增首个模型配置</el-button>
      </div>

      <!-- Cards View (Calm 2-column Swiss Specification Grid) -->
      <div v-else-if="viewMode === 'cards'" class="model-grid">
        <article
          v-for="row in modelsPage.rows"
          :key="row.id"
          data-model-card
          :data-model-row-id="row.id"
          class="surface-card model-card"
          :class="{
            'is-disabled': !row.enabled,
            'is-audit-primary': row.is_default_audit,
          }"
        >
          <div class="model-card-head">
            <div class="model-title-row">
              <span class="model-name" data-model-name>{{ displayName(row) }}</span>
              <span v-if="row.is_default_audit" class="swiss-chip is-brand is-compact">
                <el-icon><Stamp /></el-icon>
                <span>默认审核</span>
              </span>
              <span v-if="row.is_default_vision" class="swiss-chip is-pass is-compact">
                <el-icon><View /></el-icon>
                <span>默认视觉</span>
              </span>
              <span v-if="!row.enabled" class="swiss-chip is-incomplete is-compact">
                <el-icon><RemoveFilled /></el-icon>
                <span>已停用</span>
              </span>
            </div>

            <div class="model-actions">
              <el-button
                size="small"
                :icon="Connection"
                :loading="testStates[row.id]?.loading"
                data-test-saved
                @click="runSavedTest(row)"
              >
                测试连接
              </el-button>
              <el-button size="small" data-edit-model @click="openEdit(row)">编辑</el-button>
              <el-dropdown trigger="click" @command="(cmd: string) => handleModelCommand(cmd, row)">
                <el-button size="small" :loading="busyIds.has(row.id)">
                  更多
                  <el-icon class="el-icon--right"><ArrowDown /></el-icon>
                </el-button>
                <template #dropdown>
                  <el-dropdown-menu>
                    <el-dropdown-item
                      command="defaultAudit"
                      :icon="Stamp"
                      :disabled="row.is_default_audit || !row.capabilities.supports_text || !row.enabled || busyIds.has(row.id)"
                    >
                      设为默认审核
                    </el-dropdown-item>
                    <el-dropdown-item
                      v-if="row.capabilities.supports_vision"
                      command="defaultVision"
                      :icon="View"
                      :disabled="row.is_default_vision || !row.capabilities.supports_vision || !row.enabled || busyIds.has(row.id)"
                    >
                      设为默认视觉
                    </el-dropdown-item>
                    <el-dropdown-item
                      command="toggleEnabled"
                      :icon="row.enabled ? TurnOff : VideoPlay"
                      :disabled="busyIds.has(row.id)"
                      divided
                    >
                      {{ row.enabled ? '停用模型' : '启用模型' }}
                    </el-dropdown-item>
                    <el-dropdown-item
                      command="delete"
                      :icon="Delete"
                      :disabled="busyIds.has(row.id)"
                    >
                      删除配置
                    </el-dropdown-item>
                  </el-dropdown-menu>
                </template>
              </el-dropdown>
            </div>
          </div>

          <!-- Calm Monochrome Specification Lines -->
          <div class="spec-stack">
            <div
              v-if="displayRoleName(row)"
              class="spec-role ellipsis"
              :title="displayRoleName(row)"
              data-model-role-name
            >
              审核职责：{{ displayRoleName(row) }}
            </div>
            <div class="spec-text" :class="{ 'is-missing-key': !row.has_api_key }">
              {{ capabilitySpecText(row) }}
            </div>
            <details class="model-parameters">
              <summary>接口与调用参数</summary>
              <div v-if="row.model_id?.trim()" class="spec-endpoint">
                <span class="mono-text code-text" data-model-id>{{ row.model_id }}</span>
              </div>
              <div
                class="mono-text endpoint-url ellipsis"
                :title="displayEndpoint(row)"
                data-model-endpoint
              >
                {{ displayEndpoint(row) }}
              </div>
              <div class="spec-params mono-text tabular-nums">
                <template v-if="usesStream(row)">
                  上下文 {{ row.context_window }} · 输出 {{ streamTokens(row.context_window) }} · 并发 1 · 超时 600s · 重试 {{ row.max_retries }}
                </template>
                <template v-else>
                  T={{ row.temperature }} · 上下文 {{ row.context_window }} · 输出 {{ row.max_tokens }} · 并发
                  {{ row.max_concurrency }} · 超时 {{ row.timeout_sec }}s · 重试 {{ row.max_retries }}
                </template>
              </div>
            </details>
          </div>

          <!-- Connectivity Diagnostic Feedback -->
          <template v-if="testStates[row.id]">
            <div v-if="testStates[row.id].loading" class="test-box is-pending">
              <el-icon class="spin-icon"><Loading /></el-icon>
              <span>正在测试连接…</span>
            </div>

            <div v-else-if="testStates[row.id].error" class="test-box is-fail">
              <div class="test-head">
                <span class="swiss-chip is-fail is-compact">
                  <el-icon><CircleCloseFilled /></el-icon>
                  <span>连接失败</span>
                </span>
                <span class="test-inline-msg">{{ testStates[row.id].error }}</span>
              </div>
            </div>

            <div
              v-else-if="testStates[row.id].result"
              class="test-box"
              :class="testStates[row.id].result?.ok ? 'is-ok' : 'is-fail'"
            >
              <div class="test-head">
                <span
                  class="swiss-chip is-compact"
                  :class="testStates[row.id].result?.ok ? 'is-pass' : 'is-fail'"
                >
                  <el-icon>
                    <CircleCheckFilled v-if="testStates[row.id].result?.ok" />
                    <CircleCloseFilled v-else />
                  </el-icon>
                  <span>{{ testStates[row.id].result?.ok ? '已连接' : '连接失败' }}</span>
                </span>
                <span class="test-metrics mono-text tabular-nums">
                  延迟 {{ testStates[row.id].result?.latency_ms }} ms · JSON
                  {{ testStates[row.id].result?.json_ok ? '正常' : '异常' }}
                </span>
              </div>
              <div v-if="testStates[row.id].result?.message" class="test-msg">
                {{ testStates[row.id].result?.message }}
              </div>
              <TraceNumber
                v-if="!testStates[row.id].result?.json_ok && testStates[row.id].result?.request_id"
                :value="testStates[row.id].result?.request_id || ''"
              />
            </div>
          </template>
        </article>
      </div>

      <!-- Borderless Calm Swiss Table View -->
      <div v-else class="surface-card table-panel">
        <div
          class="table-scroll-wrap"
          tabindex="0"
          role="region"
          aria-label="模型配置规格清单"
        >
          <el-table :data="modelsPage.rows" size="small" row-key="id">
            <el-table-column label="配置名称" min-width="175">
              <template #default="{ row }">
                <div class="table-name-line">
                  <span class="model-name" data-model-name>{{ displayName(row) }}</span>
                  <span v-if="row.is_default_audit" class="swiss-chip is-brand is-compact">
                    <el-icon><Stamp /></el-icon>
                    <span>默认审核</span>
                  </span>
                  <span v-if="row.is_default_vision" class="swiss-chip is-pass is-compact">
                    <el-icon><View /></el-icon>
                    <span>默认视觉</span>
                  </span>
                  <span v-if="!row.enabled" class="swiss-chip is-incomplete is-compact">
                    <el-icon><RemoveFilled /></el-icon>
                    <span>已停用</span>
                  </span>
                </div>
              </template>
            </el-table-column>

            <el-table-column label="网关地址 / 模型 ID" min-width="230">
              <template #default="{ row }">
                <div class="endpoint-cell mono-text">
                  <span
                    class="endpoint-url ellipsis"
                    :title="displayEndpoint(row)"
                    data-model-endpoint
                  >
                    {{ displayEndpoint(row) }}
                  </span>
                  <span v-if="row.model_id?.trim()" class="code-text" data-model-id>
                    {{ row.model_id }}
                  </span>
                </div>
              </template>
            </el-table-column>

            <el-table-column label="能力与凭据" min-width="195">
              <template #default="{ row }">
                <div class="spec-cell">
                  <span class="spec-text" :class="{ 'is-missing-key': !row.has_api_key }">
                    {{ capabilitySpecText(row) }}
                  </span>
                  <span
                    v-if="displayRoleName(row)"
                    class="spec-role ellipsis"
                    :title="displayRoleName(row)"
                    data-model-role-name
                  >
                    审核职责：{{ displayRoleName(row) }}
                  </span>
                </div>
              </template>
            </el-table-column>

            <el-table-column label="推理与并发规格" min-width="190">
              <template #default="{ row }">
                <div class="table-params mono-text tabular-nums">
                  <span v-if="usesStream(row)">流式 · 并发 1 · 超时 600s</span>
                  <span v-else>T={{ row.temperature }} · 并发 {{ row.max_concurrency }} · 超时 {{ row.timeout_sec }}s</span>
                  <span>窗口 {{ row.context_window }} · 输出 {{ usesStream(row) ? streamTokens(row.context_window) : row.max_tokens }} · 重试 {{ row.max_retries }}</span>
                </div>
              </template>
            </el-table-column>

            <el-table-column label="最近测试" min-width="136">
              <template #default="{ row }">
                <template v-if="testStates[row.id]">
                  <span v-if="testStates[row.id].loading" class="muted">
                    <el-icon class="spin-icon"><Loading /></el-icon>
                    探测中…
                  </span>
                  <span
                    v-else-if="testStates[row.id].error"
                    class="swiss-chip is-fail is-compact"
                    :title="testStates[row.id].error"
                  >
                    <el-icon><CircleCloseFilled /></el-icon>
                    <span>连接失败</span>
                  </span>
                  <div v-else-if="testStates[row.id].result" class="table-test-cell">
                    <span
                      class="swiss-chip is-compact"
                      :class="testStates[row.id].result?.ok ? 'is-pass' : 'is-fail'"
                    >
                      <el-icon>
                        <CircleCheckFilled v-if="testStates[row.id].result?.ok" />
                        <CircleCloseFilled v-else />
                      </el-icon>
                      <span>{{ testStates[row.id].result?.ok ? '正常' : '失败' }}</span>
                    </span>
                    <span class="mono-text tabular-nums muted">
                      {{ testStates[row.id].result?.latency_ms }} ms · JSON
                      {{ testStates[row.id].result?.json_ok ? '正常' : '异常' }}
                    </span>
                    <template v-if="!testStates[row.id].result?.json_ok">
                      <span class="test-msg">{{ testStates[row.id].result?.message }}</span>
                      <TraceNumber
                        v-if="testStates[row.id].result?.request_id"
                        :value="testStates[row.id].result?.request_id || ''"
                      />
                    </template>
                  </div>
                </template>
                <span v-else class="muted">—</span>
              </template>
            </el-table-column>

            <el-table-column label="操作" width="148" fixed="right">
              <template #default="{ row }">
                <div class="table-actions">
                  <el-button
                    size="small"
                    link
                    type="primary"
                    :loading="testStates[row.id]?.loading"
                    data-test-saved
                    @click="runSavedTest(row)"
                  >
                    测试
                  </el-button>
                  <el-button
                    size="small"
                    link
                    type="primary"
                    data-edit-model
                    @click="openEdit(row)"
                  >
                    编辑
                  </el-button>
                  <el-dropdown
                    trigger="click"
                    @command="(cmd: string) => handleModelCommand(cmd, row)"
                  >
                    <el-button size="small" link type="primary">
                      更多
                      <el-icon class="el-icon--right"><ArrowDown /></el-icon>
                    </el-button>
                    <template #dropdown>
                      <el-dropdown-menu>
                        <el-dropdown-item
                          command="defaultAudit"
                          :icon="Stamp"
                          :disabled="row.is_default_audit || !row.capabilities.supports_text || !row.enabled || busyIds.has(row.id)"
                        >
                          设为默认审核
                        </el-dropdown-item>
                        <el-dropdown-item
                          v-if="row.capabilities.supports_vision"
                          command="defaultVision"
                          :icon="View"
                          :disabled="row.is_default_vision || !row.capabilities.supports_vision || !row.enabled || busyIds.has(row.id)"
                        >
                          设为默认视觉
                        </el-dropdown-item>
                        <el-dropdown-item
                          command="toggleEnabled"
                          :icon="row.enabled ? TurnOff : VideoPlay"
                          :disabled="busyIds.has(row.id)"
                          divided
                        >
                          {{ row.enabled ? '停用模型' : '启用模型' }}
                        </el-dropdown-item>
                        <el-dropdown-item
                          command="delete"
                          :icon="Delete"
                          :disabled="busyIds.has(row.id)"
                        >
                          删除配置
                        </el-dropdown-item>
                      </el-dropdown-menu>
                    </template>
                  </el-dropdown>
                </div>
              </template>
            </el-table-column>
          </el-table>
        </div>
      </div>
      <ListPagination v-model:page="modelsPage.page" v-model:size="modelsPage.size" :total="modelsPage.total" />
    </div>

    <!-- Create / Edit Model Config Dialog -->
    <el-dialog
      v-model="dialogVisible"
      :title="isEdit ? '编辑模型配置' : '新增模型配置'"
      width="760px"
      align-center
      :close-on-click-modal="false"
      destroy-on-close
      :close-on-press-escape="!saving"
      :show-close="!saving"
      data-model-dialog
    >
      <div class="dialog-scroll-body">
      <el-form
        ref="formRef"
        :disabled="saving"
        :model="form"
        :rules="formRules"
        label-position="top"
        class="swiss-form"
      >
        <div class="form-section">
          <div class="form-section-title">连接设置</div>

          <el-form-item label="网关 URL" prop="endpoint">
            <el-input
              v-model="form.endpoint"
              class="mono-input"
              autocorrect="off"
              autocapitalize="none"
              spellcheck="false"
              :placeholder="
                isLegacyBaseUrlEdit
                  ? 'https://gateway.example/v1'
                  : 'https://gateway.example/v1/chat/completions'
              "
              data-endpoint-input
              @input="onEndpointInput"
            />
            <div v-if="isLegacyBaseUrlEdit" class="field-hint-text">
              历史配置按 Base URL 前缀调用
            </div>
            <div v-else class="field-hint-text">填写完整推理地址，通常以 /chat/completions 结尾</div>
          </el-form-item>

          <el-form-item
            label="API Key"
            prop="api_key"
            :required="!isEdit || endpointChanged"
            class="mb-0"
          >
            <el-input
              v-model="form.api_key"
              type="password"
              show-password
              autocomplete="new-password"
              :placeholder="isEdit ? '留空沿用原密钥；修改地址须重填' : '请输入 API Key'"
              data-apikey-input
              @input="onApiKeyInput"
            />
            <div v-if="isEdit && !needReenterKey" class="key-hint-text">
              {{ originalHasKey ? '已保存密钥（不回显），未改地址可留空' : '未保存密钥' }}
            </div>
          </el-form-item>

          <div v-if="needReenterKey" class="reenter-key-banner" data-reenter-key-banner>
            <el-icon class="reenter-icon"><WarnTriangleFilled /></el-icon>
            <span>网关地址已修改，请重新填写 API Key。</span>
          </div>

          <details
            class="optional-fields"
            data-optional-fields
            :open="optionalOpen"
            @toggle="onOptionalToggle"
          >
            <summary class="optional-summary" data-optional-summary>
              <span class="optional-caret" aria-hidden="true" />
              <span class="optional-summary-label">选填项（名称、模型 ID）</span>
              <span v-if="hasOptionalValues" class="optional-set-badge">已设置</span>
            </summary>
            <div class="optional-body form-grid-2">
              <el-form-item label="配置名称" class="mb-0">
                <el-input
                  v-model="form.name"
                  clearable
                  maxlength="64"
                  placeholder="选填，留空默认取网关主机名"
                  data-name-input
                />
              </el-form-item>
              <el-form-item label="模型 ID" class="mb-0">
                <el-input
                  v-model="form.model_id"
                  clearable
                  class="mono-input"
                  autocorrect="off"
                  autocapitalize="none"
                  spellcheck="false"
                  placeholder="选填，如 deepseek-chat；清空则不传 model"
                  data-model-id-input
                />
              </el-form-item>
            </div>
          </details>
        </div>

        <AuditRoleEditor
          ref="roleEditorRef"
          :mode="isEdit ? 'edit' : 'create'"
          :session-key="dialogSessionSeq"
          :initial-role="editingInitialRole"
        />

        <div class="form-section">
          <div class="form-section-title">模态能力与默认路由</div>
          <div class="check-group-grid">
            <div class="check-group-box">
              <span class="check-group-label">支持模态能力</span>
              <div class="check-items">
                <el-checkbox v-model="form.capabilities.supports_text">文本推理</el-checkbox>
                <el-checkbox v-model="form.capabilities.supports_vision">
                  视觉 VLM
                </el-checkbox>
                <el-checkbox v-model="form.capabilities.supports_embedding">
                  向量 Embedding
                </el-checkbox>
              </div>
            </div>

            <div class="check-group-box">
              <span class="check-group-label">默认模型与输出格式</span>
              <div class="check-items">
                <el-checkbox v-model="form.is_default_audit" :disabled="!form.enabled || !form.capabilities.supports_text">默认审核模型</el-checkbox>
                <el-checkbox
                  v-model="form.is_default_vision"
                  :disabled="!form.enabled || !form.capabilities.supports_vision"
                >
                  默认视觉模型
                </el-checkbox>
                <el-checkbox v-model="form.enabled">启用模型</el-checkbox>
                <el-checkbox v-if="!usesStream(form)" v-model="form.supports_json_mode">支持 JSON 模式</el-checkbox>
              </div>
            </div>
          </div>
        </div>

        <div class="form-section mb-0">
          <div class="form-section-title">调用参数</div>
          <el-form-item v-if="form.capabilities.supports_text" label="文本响应方式">
            <el-radio-group v-model="form.text_protocol" data-text-protocol>
              <el-radio-button value="stream">流式</el-radio-button>
              <el-radio-button value="standard">非流式</el-radio-button>
            </el-radio-group>
            <div v-if="usesStream(form)" class="field-hint-text protocol-note">
              已开启思考，每次处理 1 个请求，超时 600 秒。输出最多 16384 个 token，且不超过上下文窗口的一半。
            </div>
          </el-form-item>
          <div class="form-grid-3 tabular-nums">
            <el-form-item v-if="!usesStream(form)" label="采样温度 (temperature)">
              <el-input-number
                v-model="form.temperature"
                :min="0"
                :max="2"
                :step="0.1"
                :precision="2"
                class="full-number"
              />
            </el-form-item>
            <el-form-item v-if="usesStream(form)" label="最大输出 (tokens)">
              <el-input :model-value="String(streamTokens(form.context_window))" readonly />
            </el-form-item>
            <el-form-item v-else label="最大输出 (max_tokens)">
              <el-input-number
                v-model="form.max_tokens"
                :min="1"
                :max="131072"
                :precision="0"
                :step="256"
                class="full-number"
              />
            </el-form-item>
            <el-form-item label="上下文窗口 (tokens)">
              <el-input-number
                v-model="form.context_window"
                :min="256"
                :max="2000000"
                :precision="0"
                :step="1024"
                class="full-number"
              />
            </el-form-item>
            <el-form-item v-if="!usesStream(form)" label="请求超时 (秒)" class="mb-0">
              <el-input-number
                v-model="form.timeout_sec"
                :min="1"
                :max="600"
                :precision="0"
                class="full-number"
              />
            </el-form-item>
            <el-form-item label="失败重试次数" class="mb-0">
              <el-input-number
                v-model="form.max_retries"
                :min="0"
                :max="5"
                :precision="0"
                class="full-number"
              />
            </el-form-item>
            <el-form-item v-if="!usesStream(form)" label="最大并发数" class="mb-0">
              <el-input-number
                v-model="form.max_concurrency"
                :min="1"
                :max="32"
                :precision="0"
                class="full-number"
              />
            </el-form-item>
          </div>
        </div>
      </el-form>

      <!-- Dialog Connectivity Test Result -->
      <div v-if="formTest.loading" class="test-box is-pending dialog-test-box">
        <el-icon class="spin-icon"><Loading /></el-icon>
        <span>正在测试连接…</span>
      </div>
      <div
        v-else-if="formTest.error"
        class="test-box is-fail dialog-test-box"
        data-dialog-test-result
      >
        <div class="test-head">
          <span class="swiss-chip is-fail is-compact">
            <el-icon><CircleCloseFilled /></el-icon>
            <span>测试连接失败</span>
          </span>
          <span class="test-inline-msg">{{ formTest.error }}</span>
        </div>
      </div>
      <div
        v-else-if="formTest.result"
        class="test-box dialog-test-box"
        :class="formTest.result.ok ? 'is-ok' : 'is-fail'"
        data-dialog-test-result
      >
        <div class="test-head">
          <span class="swiss-chip is-compact" :class="formTest.result.ok ? 'is-pass' : 'is-fail'">
            <el-icon>
              <CircleCheckFilled v-if="formTest.result.ok" />
              <CircleCloseFilled v-else />
            </el-icon>
            <span>{{ formTest.result.ok ? '已连接' : '连接失败' }}</span>
          </span>
          <span class="test-metrics mono-text tabular-nums">
            延迟 {{ formTest.result.latency_ms }} ms · JSON
            {{ formTest.result.json_ok ? '正常' : '异常' }}
          </span>
        </div>
        <div v-if="formTest.result.message" class="test-msg">{{ formTest.result.message }}</div>
        <TraceNumber v-if="!formTest.result.json_ok && formTest.result.request_id" :value="formTest.result.request_id" />
      </div>
      </div>

      <template #footer>
        <div class="dialog-footer">
          <el-button
            :icon="Connection"
            :loading="formTest.loading"
            data-test-form
            @click="runFormTest"
          >
            测试连接
          </el-button>
          <span class="footer-spacer" />
          <el-button :disabled="saving" @click="dialogVisible = false">取消</el-button>
          <el-button type="primary" :loading="saving" data-save-model @click="submitForm">
            保存配置
          </el-button>
        </div>
      </template>
    </el-dialog>
  </div>
</template>

<style scoped>
.header-meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  margin: 4px 0 0;
  font-size: 13px;
  color: var(--text-muted);
}

.meta-dot {
  color: var(--border-strong);
}

.view-switch-label {
  display: inline-flex;
  align-items: center;
  gap: 5px;
}

.swiss-chip.is-compact {
  padding: 1px 6px;
  font-size: 11.5px;
  line-height: 16px;
}

/* Content Area */
.model-content-wrap {
  min-height: 200px;
}

.empty-state-card {
  padding: 48px 24px;
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  gap: 10px;
}

.empty-state-icon {
  font-size: 30px;
  color: var(--brand-primary);
}

.empty-state-title {
  font-size: 16px;
  font-weight: 600;
  color: var(--text-primary);
}

.empty-state-desc {
  max-width: 480px;
  font-size: 13px;
  color: var(--text-muted);
  line-height: 1.6;
  margin-bottom: 6px;
}

/* Calm 2-Column Swiss Specification Grid */
.model-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 16px;
}

.model-card {
  display: flex;
  flex-direction: column;
  gap: 12px;
  min-width: 0;
  padding: 16px 18px;
  border: 1px solid var(--border-light);
  border-radius: 4px;
  transition: border-color 0.15s ease;
}

.model-card:hover {
  border-color: var(--border-strong);
}

.model-card.is-audit-primary {
  border-left: 3px solid var(--brand-primary);
}

.model-card.is-disabled {
  background: var(--bg-subtle);
}

.model-card-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  padding-bottom: 10px;
  border-bottom: 1px solid var(--border-light);
}

.model-title-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  min-width: 0;
}

.model-name {
  font-size: 15px;
  font-weight: 600;
  color: var(--text-primary);
  word-break: break-word;
}

.model-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.model-actions .el-button + .el-button {
  margin-left: 0;
}

/* Monochrome Specification Lines */
.model-parameters summary { cursor: pointer; color: var(--brand-primary); font-size: 12px; }
.model-parameters[open] summary { margin-bottom: 6px; }

.spec-stack {
  display: flex;
  flex-direction: column;
  gap: 5px;
  min-width: 0;
}

.spec-endpoint {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.code-text {
  color: var(--text-primary);
  font-weight: 600;
}

.endpoint-url {
  font-size: 12.5px;
  color: var(--text-secondary);
}

.ellipsis {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.spec-text {
  font-size: 12.5px;
  color: var(--text-secondary);
  line-height: 1.5;
}

.spec-text.is-missing-key {
  color: var(--status-fail);
}

.spec-role {
  max-width: 100%;
  font-size: 12.5px;
  color: var(--text-secondary);
  line-height: 1.5;
}

.spec-cell {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.spec-cell .spec-role {
  max-width: 240px;
}

.spec-params {
  font-size: 12px;
  color: var(--text-muted);
  line-height: 1.5;
}

/* Connectivity Test Feedback */
.test-box {
  padding: 8px 12px;
  border-radius: 4px;
  font-size: 12.5px;
  border: 1px solid var(--border-light);
  line-height: 1.5;
}

.test-box.is-pending {
  display: flex;
  align-items: center;
  gap: 8px;
  background: var(--status-incomplete-bg);
  border-color: var(--status-incomplete-bd, #cbd2dc);
  color: var(--status-incomplete);
}

.test-box.is-ok {
  background: var(--status-pass-bg);
  border-color: var(--status-pass-bd, #b6dfc7);
}

.test-box.is-fail {
  background: var(--status-fail-bg);
  border-color: var(--status-fail-bd, #f0c0bd);
}

.test-head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.test-metrics {
  font-size: 12px;
  color: var(--text-primary);
}

.test-inline-msg {
  color: var(--text-primary);
  word-break: break-word;
}

.test-msg {
  margin-top: 4px;
  color: var(--text-secondary);
  word-break: break-word;
}

.spin-icon {
  animation: swiss-spin 1.1s linear infinite;
}

@keyframes swiss-spin {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}

/* Table View */
.table-panel {
  padding: 12px 14px;
}

.table-scroll-wrap {
  width: 100%;
  overflow-x: auto;
  border: 1px solid var(--border-light);
  border-radius: 4px;
}

.table-scroll-wrap:focus-visible {
  outline: 2px solid var(--brand-primary);
  outline-offset: 2px;
}

.table-name-line {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.endpoint-cell {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.endpoint-cell .endpoint-url {
  max-width: 240px;
}

.table-params {
  display: flex;
  flex-direction: column;
  gap: 2px;
  font-size: 12px;
  color: var(--text-secondary);
}

.table-test-cell {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.table-actions {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  white-space: nowrap;
}

.table-actions .el-button + .el-button {
  margin-left: 0;
}

.muted {
  color: var(--text-muted);
  font-size: 12px;
}

/* Dialog Styling */
.dialog-scroll-body {
  max-height: calc(100vh - 190px);
  overflow-y: auto;
  overflow-x: hidden;
  padding-right: 4px;
}

.swiss-form :deep(.el-form-item) {
  margin-bottom: 12px;
}

.swiss-form :deep(.el-form-item.mb-0) {
  margin-bottom: 0;
}

.swiss-form :deep(.el-form-item__label) {
  font-weight: 600;
  color: var(--text-primary);
  padding-bottom: 2px;
  line-height: 1.35;
}

.form-section {
  padding-bottom: 10px;
  margin-bottom: 10px;
  border-bottom: 1px solid var(--border-light);
}

.form-section.mb-0 {
  padding-bottom: 0;
  margin-bottom: 0;
  border-bottom: none;
}

.form-section-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--text-primary);
  margin-bottom: 8px;
}

.form-grid-2 {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}

.form-grid-3 {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  column-gap: 12px;
}

.mono-input :deep(.el-input__inner) {
  font-family: var(--font-mono, ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace);
}

.protocol-note {
  flex-basis: 100%;
}
.field-hint-text,
.key-hint-text {
  margin-top: 3px;
  font-size: 12px;
  color: var(--text-muted);
  line-height: 1.4;
}

.reenter-key-banner {
  margin-top: 8px;
  padding: 7px 10px;
  border-radius: 4px;
  display: flex;
  align-items: center;
  gap: 8px;
  background: var(--status-missing-bg);
  border: 1px solid var(--status-missing-bd, #ebd1a7);
  color: var(--status-missing);
  font-size: 12.5px;
  font-weight: 500;
}

.reenter-icon {
  font-size: 15px;
  flex-shrink: 0;
}

/* Collapsible Optional Fields */
.optional-fields {
  margin-top: 10px;
  border: 1px solid var(--border-light);
  border-radius: 4px;
  background: var(--bg-subtle);
}

.optional-summary {
  list-style: none;
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 6px 10px;
  font-size: 12.5px;
  font-weight: 600;
  color: var(--text-secondary);
  cursor: pointer;
  user-select: none;
}

.optional-summary::-webkit-details-marker {
  display: none;
}

.optional-summary:hover {
  color: var(--text-primary);
}

.optional-summary:focus-visible {
  outline: 2px solid var(--brand-primary);
  outline-offset: -2px;
  border-radius: 4px;
}

.optional-caret {
  display: inline-block;
  width: 0;
  height: 0;
  border-top: 4px solid transparent;
  border-bottom: 4px solid transparent;
  border-left: 5px solid currentColor;
  transition: transform 0.15s ease;
  flex-shrink: 0;
}

.optional-fields[open] > .optional-summary .optional-caret {
  transform: rotate(90deg);
}

.optional-set-badge {
  padding: 0 6px;
  font-size: 11px;
  font-weight: 500;
  line-height: 18px;
  color: var(--brand-primary);
  background: var(--bg-surface, #ffffff);
  border: 1px solid var(--border-light);
  border-radius: 3px;
}

.optional-body {
  padding: 10px 12px;
  border-top: 1px solid var(--border-light);
  background: var(--bg-surface, #ffffff);
  border-radius: 0 0 4px 4px;
}

.check-group-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
}

.check-group-box {
  padding: 8px 10px;
  background: var(--bg-subtle);
  border: 1px solid var(--border-light);
  border-radius: 4px;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.check-group-label {
  font-size: 12px;
  font-weight: 600;
  color: var(--text-muted);
}

.check-items {
  display: flex;
  flex-wrap: wrap;
  column-gap: 14px;
  row-gap: 2px;
}

.full-number {
  width: 100%;
}

.mb-0 {
  margin-bottom: 0;
}

.dialog-test-box {
  margin-top: 10px;
}

.dialog-footer {
  display: flex;
  align-items: center;
  gap: 8px;
}

.footer-spacer {
  flex: 1;
}

.dialog-footer .el-button + .el-button {
  margin-left: 0;
}

@media (max-width: 1040px) {
  .model-grid {
    grid-template-columns: 1fr;
  }
}

@media (max-width: 768px) {
  .form-grid-2,
  .form-grid-3,
  .check-group-grid {
    grid-template-columns: 1fr;
  }
}

@media (forced-colors: active) {
  .model-card,
  .test-box,
  .reenter-key-banner,
  .optional-fields {
    border: 1px solid ButtonText;
  }
}

@media (prefers-reduced-motion: reduce) {
  .model-card,
  .optional-caret {
    transition: none;
  }

  .spin-icon {
    animation: none;
  }
}
</style>
