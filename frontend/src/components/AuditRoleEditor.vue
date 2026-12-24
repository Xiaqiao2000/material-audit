<script lang="ts">
import type { AuditRoleSubmissionResult } from '@/utils/auditRole'

export interface AuditRoleEditorExpose {
  resolveForModelSave: () => AuditRoleSubmissionResult
  clearValidation: () => void
}
</script>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, useId, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { ApiError, getErrorMessage } from '@/api/http'
import { createAuditRole, listAuditRoles } from '@/api/auditRoles'
import type { AuditRole, AuditRoleTemplateItem } from '@/api/types'
import {
  BUILTIN_DELIVERY_ROLE_ID,
  BUILTIN_RECTIFICATION_ROLE_ID,
  DEFAULT_CUSTOM_ROLE_NAME,
  MAX_AUDIT_ROLE_CONTENT_CHARS,
  countUnicodeChars,
  decodeUtf8Markdown,
  normalizeRoleName,
  pickDefaultAuditRoleTemplate,
  suggestSaveAsRoleName,
  validateAuditRoleDraft,
} from '@/utils/auditRole'

const props = defineProps<{
  mode: 'create' | 'edit'
  sessionKey: number
  initialRole?: AuditRole | null
}>()

type ActiveSource =
  | { type: 'unloaded' }
  | { type: 'template'; id: string }
  | { type: 'model-snapshot' }
  | { type: 'draft' }
  | { type: 'imported' }
  | { type: 'blank' }

interface StashedDraft {
  name: string
  rawName: string
  content: string
}

type PendingReplaceTarget =
  | { kind: 'template'; template: AuditRoleTemplateItem }
  | { kind: 'stashed'; draft: StashedDraft }
  | { kind: 'import'; role: AuditRole }
  | { kind: 'blank' }

const uid = useId()
const templateSelectId = `audit-role-select-${uid}`
const nameInputId = `audit-role-name-${uid}`
const contentInputId = `audit-role-content-${uid}`
const saveAsInputId = `audit-role-save-as-${uid}`

const templateSelectRef = ref<HTMLSelectElement | null>(null)
const fileInputRef = ref<HTMLInputElement | null>(null)
const nameInputRef = ref<HTMLInputElement | null>(null)
const contentTextareaRef = ref<HTMLTextAreaElement | null>(null)
const saveAsInputRef = ref<HTMLInputElement | null>(null)

const templates = ref<AuditRoleTemplateItem[]>([])
const loadingTemplates = ref(false)
const loadError = ref('')

const roleName = ref('')
const roleContent = ref('')
const activeSource = ref<ActiveSource>({ type: 'unloaded' })

const hasInitialRole = ref(false)
const userTouched = ref(false)
const isDirty = ref(false)
const defaultApplied = ref(false)

const stashedDraft = ref<StashedDraft | null>(null)
const pendingReplace = ref<PendingReplaceTarget | null>(null)

const savePanelOpen = ref(false)
const saveAsName = ref('')
const saveAsError = ref('')
const savingAsRole = ref(false)

const validationError = ref('')

let reqSeq = 0
let editorSession = 0
let importSeq = 0
let blurValidateTimer: ReturnType<typeof setTimeout> | null = null

const builtinTemplates = computed(() => templates.value.filter((item) => item.builtin))
const customTemplates = computed(() => templates.value.filter((item) => !item.builtin))

const contentCharCount = computed(() => countUnicodeChars(roleContent.value))

const exactMatchingTemplate = computed<AuditRoleTemplateItem | null>(() => {
  if (isDirty.value) return null
  if (activeSource.value.type === 'template') {
    const id = activeSource.value.id
    return templates.value.find((item) => item.id === id) ?? null
  }
  if (activeSource.value.type === 'model-snapshot') {
    return (
      templates.value.find(
        (item) => item.name === roleName.value && item.content === roleContent.value,
      ) ?? null
    )
  }
  return null
})

const showCurrentDraftOption = computed(() => exactMatchingTemplate.value === null)

const currentDraftOptionLabel = computed(() => {
  const displayName = normalizeRoleName(roleName.value)
  if (activeSource.value.type === 'unloaded') {
    return loadingTemplates.value ? '正在载入默认审核职责…' : '默认审核职责（服务端默认）'
  }
  if (activeSource.value.type === 'blank' && !isDirty.value) {
    return `空白草稿：${displayName}`
  }
  if (activeSource.value.type === 'imported') {
    return `导入草稿：${displayName}`
  }
  if (activeSource.value.type === 'model-snapshot' && !isDirty.value) {
    return `当前模型职责：${displayName}`
  }
  return `当前草稿：${displayName}`
})

const selectValue = computed(() => {
  if (exactMatchingTemplate.value) {
    return `tpl:${exactMatchingTemplate.value.id}`
  }
  return '__current_draft__'
})

const sourceBadgeMeta = computed<{ label: string; chipClass: string }>(() => {
  if (activeSource.value.type === 'unloaded' && !userTouched.value) {
    return {
      label: loadingTemplates.value ? '加载中' : '默认职责',
      chipClass: 'is-neutral',
    }
  }
  if (activeSource.value.type === 'blank' && !isDirty.value && !roleContent.value.trim()) {
    return { label: '空白草稿', chipClass: 'is-neutral' }
  }
  if (activeSource.value.type === 'imported') {
    return { label: '本地导入草稿', chipClass: 'is-missing' }
  }
  if (isDirty.value) {
    return { label: '未另存草稿', chipClass: 'is-missing' }
  }
  if (exactMatchingTemplate.value) {
    if (exactMatchingTemplate.value.builtin) {
      return {
        label:
          exactMatchingTemplate.value.id === BUILTIN_DELIVERY_ROLE_ID ? '内置默认' : '内置职责',
        chipClass: 'is-brand',
      }
    }
    return { label: '我的职责文件', chipClass: 'is-pass' }
  }
  if (activeSource.value.type === 'model-snapshot') {
    return { label: '当前模型专属', chipClass: 'is-neutral' }
  }
  return { label: '当前草稿', chipClass: 'is-neutral' }
})

const needsReplaceConfirm = computed(
  () => isDirty.value && roleContent.value.trim().length > 0,
)

const pendingReplaceTargetLabel = computed(() => {
  const target = pendingReplace.value
  if (!target) return ''
  if (target.kind === 'template') return target.template.name
  if (target.kind === 'stashed') return `未保存草稿（${target.draft.name}）`
  if (target.kind === 'import') return target.role.name
  return '空白草稿'
})

function formatBuiltinLabel(item: AuditRoleTemplateItem): string {
  if (item.id === BUILTIN_DELIVERY_ROLE_ID && !item.name.includes('默认')) {
    return `${item.name}（默认）`
  }
  if (item.id === BUILTIN_RECTIFICATION_ROLE_ID && !item.name.includes('整改复核')) {
    return `${item.name}（整改复核）`
  }
  return item.name
}

function clearBlurTimer(): void {
  if (blurValidateTimer !== null) {
    clearTimeout(blurValidateTimer)
    blurValidateTimer = null
  }
}

function clearValidation(): void {
  clearBlurTimer()
  validationError.value = ''
  saveAsError.value = ''
}

function extractErrorMessage(err: unknown, fallback: string): string {
  if (
    err instanceof ApiError &&
    err.httpStatus === 409 &&
    (!err.message || err.message === '请求失败（HTTP 409）')
  ) {
    return '同名职责文件已存在，请更换文件名称后重试'
  }
  return getErrorMessage(err, fallback)
}

async function fetchTemplatesForSession(expectedSeq: number): Promise<void> {
  loadingTemplates.value = true
  loadError.value = ''
  try {
    const items = await listAuditRoles()
    if (expectedSeq !== reqSeq) return
    templates.value = items
    loadError.value = ''

    if (!hasInitialRole.value && !userTouched.value && !defaultApplied.value) {
      const preferred = pickDefaultAuditRoleTemplate(items)
      if (preferred) {
        roleName.value = preferred.name
        roleContent.value = preferred.content
        activeSource.value = { type: 'template', id: preferred.id }
        defaultApplied.value = true
        isDirty.value = false
      }
    }
  } catch (err) {
    if (expectedSeq !== reqSeq) return
    loadError.value = extractErrorMessage(err, '无法获取审核职责模板列表')
  } finally {
    if (expectedSeq === reqSeq) {
      loadingTemplates.value = false
    }
  }
}

function initSession(): void {
  editorSession += 1
  reqSeq += 1
  const currentSeq = reqSeq

  clearValidation()
  userTouched.value = false
  isDirty.value = false
  defaultApplied.value = false
  stashedDraft.value = null
  pendingReplace.value = null
  savePanelOpen.value = false
  saveAsName.value = ''
  saveAsError.value = ''
  savingAsRole.value = false
  loadError.value = ''

  if (props.mode === 'edit' && props.initialRole) {
    hasInitialRole.value = true
    roleName.value = props.initialRole.name || DEFAULT_CUSTOM_ROLE_NAME
    roleContent.value = props.initialRole.content ?? ''
    activeSource.value = { type: 'model-snapshot' }
  } else {
    hasInitialRole.value = false
    roleName.value = ''
    roleContent.value = ''
    activeSource.value = { type: 'unloaded' }
  }

  void fetchTemplatesForSession(currentSeq)
}

watch(
  () => props.sessionKey,
  () => {
    initSession()
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  editorSession += 1
  reqSeq += 1
  clearBlurTimer()
})

function retryLoadRoles(): void {
  reqSeq += 1
  const currentSeq = reqSeq
  void fetchTemplatesForSession(currentSeq)
}

function applyReplaceTargetNow(target: PendingReplaceTarget, stashCurrent: boolean): void {
  const prevSnapshot: StashedDraft | null =
    stashCurrent && roleContent.value.trim().length > 0
      ? {
          name: normalizeRoleName(roleName.value),
          rawName: roleName.value,
          content: roleContent.value,
        }
      : null

  clearValidation()
  pendingReplace.value = null
  savePanelOpen.value = false
  saveAsError.value = ''
  userTouched.value = true

  if (target.kind === 'template') {
    if (prevSnapshot) stashedDraft.value = prevSnapshot
    roleName.value = target.template.name
    roleContent.value = target.template.content
    activeSource.value = { type: 'template', id: target.template.id }
    isDirty.value = false
    return
  }

  if (target.kind === 'stashed') {
    const restoring = target.draft
    stashedDraft.value = prevSnapshot
    roleName.value = restoring.rawName
    roleContent.value = restoring.content
    activeSource.value = { type: 'draft' }
    isDirty.value = restoring.content.trim().length > 0
    return
  }

  if (target.kind === 'import') {
    if (prevSnapshot) stashedDraft.value = prevSnapshot
    roleName.value = target.role.name
    roleContent.value = target.role.content
    activeSource.value = { type: 'imported' }
    isDirty.value = target.role.content.trim().length > 0
    return
  }

  if (prevSnapshot) stashedDraft.value = prevSnapshot
  roleName.value = DEFAULT_CUSTOM_ROLE_NAME
  roleContent.value = ''
  activeSource.value = { type: 'blank' }
  isDirty.value = false
  void nextTick(() => {
    contentTextareaRef.value?.focus()
  })
}

function requestApplyTarget(target: PendingReplaceTarget): void {
  if (needsReplaceConfirm.value) {
    pendingReplace.value = target
    return
  }
  applyReplaceTargetNow(target, false)
}

function confirmPendingReplace(): void {
  const target = pendingReplace.value
  if (!target) return
  applyReplaceTargetNow(target, true)
}

function cancelPendingReplace(): void {
  pendingReplace.value = null
  if (templateSelectRef.value) {
    templateSelectRef.value.value = selectValue.value
  }
}

function onTemplateSelectChange(event: Event): void {
  const selectEl = event.target as HTMLSelectElement | null
  const chosen = selectEl?.value ?? ''

  if (!chosen || chosen === '__current_draft__') {
    return
  }

  if (chosen === '__stashed_draft__') {
    if (!stashedDraft.value) return
    const target: PendingReplaceTarget = { kind: 'stashed', draft: stashedDraft.value }
    if (needsReplaceConfirm.value) {
      if (selectEl) selectEl.value = selectValue.value
      pendingReplace.value = target
      return
    }
    applyReplaceTargetNow(target, false)
    return
  }

  if (chosen.startsWith('tpl:')) {
    const id = chosen.slice(4)
    const found = templates.value.find((item) => item.id === id)
    if (!found) return
    if (
      !isDirty.value &&
      exactMatchingTemplate.value &&
      exactMatchingTemplate.value.id === found.id
    ) {
      return
    }
    const target: PendingReplaceTarget = { kind: 'template', template: found }
    if (needsReplaceConfirm.value) {
      if (selectEl) selectEl.value = selectValue.value
      pendingReplace.value = target
      return
    }
    applyReplaceTargetNow(target, false)
  }
}

function triggerImportMd(): void {
  fileInputRef.value?.click()
}

async function onImportFileChange(event: Event): Promise<void> {
  const input = event.target as HTMLInputElement | null
  const file = input?.files?.[0]
  if (!file) return
  const session = editorSession
  const request = ++importSeq
  try {
    const buffer = await file.arrayBuffer()
    if (session !== editorSession || request !== importSeq) return
    const decoded = decodeUtf8Markdown(buffer, file.name)
    clearValidation()
    requestApplyTarget({ kind: 'import', role: decoded })
  } catch (err) {
    if (session !== editorSession || request !== importSeq) return
    const msg = extractErrorMessage(err, '读取职责文件失败')
    validationError.value = msg
    ElMessage.warning(msg)
  } finally {
    if (input && session === editorSession && request === importSeq) {
      input.value = ''
    }
  }
}

function onStartBlankClick(): void {
  requestApplyTarget({ kind: 'blank' })
}

function onRoleNameInput(): void {
  userTouched.value = true
  isDirty.value = true
  if (
    activeSource.value.type === 'template' ||
    activeSource.value.type === 'unloaded' ||
    activeSource.value.type === 'model-snapshot'
  ) {
    activeSource.value = { type: 'draft' }
  }
  if (validationError.value) {
    validationError.value = ''
  }
}

function onRoleContentInput(): void {
  userTouched.value = true
  isDirty.value = true
  if (
    activeSource.value.type === 'template' ||
    activeSource.value.type === 'unloaded' ||
    activeSource.value.type === 'model-snapshot' ||
    activeSource.value.type === 'blank'
  ) {
    activeSource.value = { type: 'draft' }
  }
  if (validationError.value) {
    validationError.value = ''
  }
}

function onRoleFieldBlur(): void {
  clearBlurTimer()
  if (!isDirty.value) return
  blurValidateTimer = setTimeout(() => {
    blurValidateTimer = null
    if (!isDirty.value) return
    const check = validateAuditRoleDraft({
      name: roleName.value,
      content: roleContent.value,
    })
    if (!check.valid) {
      validationError.value = check.nameError || check.contentError
    }
  }, 140)
}

function onOpenSaveAsClick(): void {
  clearBlurTimer()
  const contentCheck = validateAuditRoleDraft({
    name: roleName.value,
    content: roleContent.value,
  })
  if (contentCheck.contentError) {
    validationError.value = contentCheck.contentError
    contentTextareaRef.value?.focus()
    return
  }

  validationError.value = ''
  const existingNames = templates.value.map((item) => item.name)
  saveAsName.value = suggestSaveAsRoleName(roleName.value, existingNames)
  saveAsError.value = ''
  savePanelOpen.value = true
  void nextTick(() => {
    saveAsInputRef.value?.focus()
    saveAsInputRef.value?.select()
  })
}

function onSaveAsNameInput(): void {
  if (saveAsError.value) {
    saveAsError.value = ''
  }
}

function onSaveAsEnter(event: KeyboardEvent): void {
  if (event.isComposing || event.keyCode === 229) return
  event.preventDefault()
  void confirmSaveAsRole()
}

function cancelSaveAsRole(): void {
  if (savingAsRole.value) return
  savePanelOpen.value = false
  saveAsError.value = ''
}

async function confirmSaveAsRole(): Promise<void> {
  if (savingAsRole.value) return

  const check = validateAuditRoleDraft(
    { name: saveAsName.value, content: roleContent.value },
    { requireExplicitName: true },
  )
  if (!check.valid) {
    saveAsError.value = check.nameError || check.contentError
    if (check.nameError) {
      saveAsInputRef.value?.focus()
    } else {
      contentTextareaRef.value?.focus()
    }
    return
  }

  savingAsRole.value = true
  saveAsError.value = ''
  const session = editorSession
  const draftName = roleName.value
  const draftContent = roleContent.value
  try {
    const created = await createAuditRole({
      name: check.normalizedName,
      content: draftContent,
    })
    if (session !== editorSession) return
    templates.value = [...templates.value.filter((item) => item.id !== created.id), created]
    if (roleName.value === draftName && roleContent.value === draftContent) {
      roleName.value = created.name
      activeSource.value = { type: 'template', id: created.id }
      userTouched.value = true
      isDirty.value = false
    }
    savePanelOpen.value = false
    saveAsError.value = ''
    validationError.value = ''
    ElMessage.success('已另存到我的职责文件')
  } catch (err) {
    if (session !== editorSession) return
    saveAsError.value = extractErrorMessage(err, '另存职责文件失败，请稍后重试')
  } finally {
    if (session === editorSession) savingAsRole.value = false
  }
}

function resolveForModelSave(): AuditRoleSubmissionResult {
  clearBlurTimer()

  if (
    !userTouched.value &&
    !hasInitialRole.value &&
    !defaultApplied.value &&
    roleContent.value === ''
  ) {
    validationError.value = ''
    return {
      valid: true,
      omitField: true,
    }
  }

  const check = validateAuditRoleDraft({
    name: roleName.value,
    content: roleContent.value,
  })
  if (!check.valid) {
    const errorMessage = check.nameError || check.contentError
    validationError.value = errorMessage
    if (check.nameError) {
      nameInputRef.value?.focus()
    } else {
      contentTextareaRef.value?.focus()
    }
    return {
      valid: false,
      omitField: false,
      errorMessage,
    }
  }

  validationError.value = ''
  roleName.value = check.normalizedName
  return {
    valid: true,
    omitField: false,
    role: {
      name: check.normalizedName,
      content: roleContent.value,
    },
  }
}

defineExpose<AuditRoleEditorExpose>({
  resolveForModelSave,
  clearValidation,
})
</script>

<template>
  <div class="form-section audit-role-section" data-audit-role-section>
    <div class="role-section-head">
      <div class="form-section-title">审核职责</div>
      <span class="role-section-hint">保存配置只更新当前模型</span>
    </div>

    <div class="role-toolbar">
      <div class="role-select-wrap">
        <label :for="templateSelectId" class="role-inline-label">职责来源</label>
        <select
          :id="templateSelectId"
          ref="templateSelectRef"
          class="role-native-select"
          :value="selectValue"
          data-role-template-select
          @change="onTemplateSelectChange"
        >
          <optgroup v-if="showCurrentDraftOption" label="当前使用">
            <option value="__current_draft__">{{ currentDraftOptionLabel }}</option>
          </optgroup>
          <optgroup v-if="stashedDraft" label="未保存草稿">
            <option value="__stashed_draft__">未保存草稿：{{ stashedDraft.name }}</option>
          </optgroup>
          <optgroup v-if="builtinTemplates.length" label="内置职责">
            <option v-for="item in builtinTemplates" :key="item.id" :value="`tpl:${item.id}`">
              {{ formatBuiltinLabel(item) }}
            </option>
          </optgroup>
          <optgroup v-if="customTemplates.length" label="我的职责文件">
            <option v-for="item in customTemplates" :key="item.id" :value="`tpl:${item.id}`">
              {{ item.name }}
            </option>
          </optgroup>
        </select>
      </div>

      <div class="role-toolbar-actions">
        <input
          ref="fileInputRef"
          type="file"
          accept=".md,text/markdown"
          class="visually-hidden"
          tabindex="-1"
          aria-label="导入 Markdown 职责文件"
          data-import-role-input
          @change="onImportFileChange"
        />
        <button type="button" class="swiss-action-btn" data-import-role-md @click="triggerImportMd">
          导入 .md
        </button>
        <button
          type="button"
          class="swiss-action-btn"
          data-start-blank-role
          @click="onStartBlankClick"
        >
          从空白开始
        </button>
        <button
          type="button"
          class="swiss-action-btn"
          data-save-as-role
          @click="onOpenSaveAsClick"
        >
          另存为职责文件
        </button>
      </div>
    </div>

    <div v-if="loadError" class="role-banner is-warning" data-role-load-error>
      <span class="role-banner-text">{{ loadError }}</span>
      <button
        type="button"
        class="swiss-action-btn is-compact"
        :disabled="loadingTemplates"
        data-retry-load-roles
        @click="retryLoadRoles"
      >
        {{ loadingTemplates ? '加载中…' : '重试' }}
      </button>
    </div>

    <div
      v-if="pendingReplace"
      class="role-banner is-confirm"
      role="region"
      aria-label="未保存职责草稿替换确认"
      data-role-replace-confirm
    >
      <span class="role-banner-text">
        当前职责草稿尚未另存，切换至「{{ pendingReplaceTargetLabel }}」后原草稿将暂存至下拉「未保存草稿」组，是否继续替换？
      </span>
      <div class="role-banner-actions">
        <button
          type="button"
          class="swiss-action-btn is-primary is-compact"
          data-confirm-replace-role
          @click="confirmPendingReplace"
        >
          确认替换
        </button>
        <button
          type="button"
          class="swiss-action-btn is-compact"
          data-cancel-replace-role
          @click="cancelPendingReplace"
        >
          保留当前草稿
        </button>
      </div>
    </div>

    <div v-if="savePanelOpen" class="role-save-panel" data-save-role-panel>
      <div class="role-save-row">
        <label :for="saveAsInputId" class="role-inline-label">另存名称</label>
        <input
          :id="saveAsInputId"
          ref="saveAsInputRef"
          v-model="saveAsName"
          type="text"
          class="role-text-input role-save-name-input"
          placeholder="例如：专项交付审核职责.md"
          spellcheck="false"
          data-save-role-name-input
          @input="onSaveAsNameInput"
          @keydown.enter="onSaveAsEnter"
        />
        <div class="role-save-actions">
          <button
            type="button"
            class="swiss-action-btn is-primary is-compact"
            :disabled="savingAsRole"
            data-confirm-save-role
            @click="confirmSaveAsRole"
          >
            {{ savingAsRole ? '保存中…' : '确认另存' }}
          </button>
          <button
            type="button"
            class="swiss-action-btn is-compact"
            :disabled="savingAsRole"
            data-cancel-save-role
            @click="cancelSaveAsRole"
          >
            取消
          </button>
        </div>
      </div>
      <div v-if="saveAsError" class="role-error-msg" role="alert" data-save-role-error>
        {{ saveAsError }}
      </div>
    </div>

    <div class="role-editor-surface" :class="{ 'is-invalid': Boolean(validationError) }">
      <div class="role-name-row">
        <label :for="nameInputId" class="role-inline-label">职责名称</label>
        <input
          :id="nameInputId"
          ref="nameInputRef"
          v-model="roleName"
          type="text"
          class="role-text-input role-name-input"
          placeholder="自定义职责.md"
          spellcheck="false"
          data-role-name-input
          @input="onRoleNameInput"
          @blur="onRoleFieldBlur"
        />
        <span
          class="swiss-chip is-compact role-source-chip"
          :class="sourceBadgeMeta.chipClass"
          data-role-source-badge
        >
          {{ sourceBadgeMeta.label }}
        </span>
        <span
          class="role-char-count mono-text tabular-nums"
          :class="{ 'is-over': contentCharCount > MAX_AUDIT_ROLE_CONTENT_CHARS }"
          data-role-char-count
        >
          {{ contentCharCount }} / {{ MAX_AUDIT_ROLE_CONTENT_CHARS }}
        </span>
      </div>

      <label :for="contentInputId" class="visually-hidden">审核职责正文</label>
      <textarea
        :id="contentInputId"
        ref="contentTextareaRef"
        v-model="roleContent"
        rows="6"
        class="role-content-textarea"
        placeholder="输入审核职责"
        data-role-content-input
        @input="onRoleContentInput"
        @blur="onRoleFieldBlur"
      />
    </div>

    <div v-if="validationError" class="role-error-msg" role="alert" data-role-validation-error>
      {{ validationError }}
    </div>
  </div>
</template>

<style scoped>
.visually-hidden {
  clip-path: inset(50%);
  width: 1px;
  height: 1px;
  overflow: hidden;
  position: absolute;
  white-space: nowrap;
}

.audit-role-section {
  padding-bottom: 12px;
  margin-bottom: 12px;
  border-bottom: 1px solid var(--border-light);
  min-inline-size: 0;
}

.role-section-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 6px 12px;
  margin-bottom: 8px;
}

.form-section-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--text-primary);
  line-height: 1.35;
}

.role-section-hint {
  font-size: 12px;
  color: var(--text-muted);
  line-height: 1.4;
}

.role-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 8px;
  min-inline-size: 0;
}

.role-select-wrap {
  display: flex;
  align-items: center;
  gap: 8px;
  flex: 1 1 240px;
  min-inline-size: 0;
}

.role-inline-label {
  font-size: 12px;
  font-weight: 600;
  color: var(--text-secondary);
  white-space: nowrap;
  flex-shrink: 0;
}

.role-native-select {
  flex: 1 1 auto;
  min-inline-size: 0;
  width: 100%;
  max-width: 100%;
  height: 32px;
  padding: 0 10px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-sm);
  background-color: var(--bg-surface);
  color: var(--text-primary);
  font-family: var(--font-sans);
  font-size: 13px;
  line-height: 30px;
  text-overflow: ellipsis;
  transition: border-color 0.14s ease;
}

.role-native-select:hover {
  border-color: var(--text-muted);
}

.role-native-select:focus-visible {
  outline: 2px solid var(--brand-primary);
  outline-offset: 1px;
  border-color: var(--brand-primary);
}

.role-toolbar-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.swiss-action-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  height: 32px;
  padding: 0 11px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-sm);
  background-color: var(--bg-surface);
  color: var(--text-primary);
  font-family: var(--font-sans);
  font-size: 12.5px;
  font-weight: 500;
  line-height: 1;
  white-space: nowrap;
  cursor: pointer;
  user-select: none;
  transition:
    transform 0.12s cubic-bezier(0.22, 1, 0.36, 1),
    background-color 0.14s ease,
    border-color 0.14s ease,
    color 0.14s ease;
}

.swiss-action-btn:hover:not(:disabled) {
  background-color: var(--bg-subtle);
  border-color: var(--text-muted);
  color: var(--text-primary);
}

.swiss-action-btn:active:not(:disabled) {
  transform: translateY(1px);
}

.swiss-action-btn:focus-visible {
  outline: 2px solid var(--brand-primary);
  outline-offset: 2px;
}

.swiss-action-btn:disabled {
  color: var(--el-text-color-disabled);
  background-color: var(--bg-subtle);
  border-color: var(--border-light);
  cursor: not-allowed;
}

.swiss-action-btn.is-compact {
  height: 26px;
  padding: 0 9px;
  font-size: 12px;
}

.swiss-action-btn.is-primary {
  background-color: var(--brand-primary);
  border-color: var(--brand-primary);
  color: var(--bg-surface);
}

.swiss-action-btn.is-primary:hover:not(:disabled) {
  background-color: var(--brand-primary-hover);
  border-color: var(--brand-primary-hover);
  color: var(--bg-surface);
}

.role-banner {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 12px;
  margin-bottom: 8px;
  padding: 8px 10px;
  border-radius: var(--radius-sm);
  border: 1px solid var(--border-light);
  border-left: 3px solid var(--brand-primary);
  background-color: var(--bg-subtle);
  font-size: 12.5px;
  line-height: 1.5;
  color: var(--text-primary);
}

.role-banner.is-warning,
.role-banner.is-confirm {
  background-color: var(--status-missing-bg);
  border-color: var(--status-missing-bd);
  border-left-color: var(--status-missing);
}

.role-banner-text {
  flex: 1 1 260px;
  min-inline-size: 0;
  word-break: break-word;
}

.role-banner-actions {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.role-save-panel {
  margin-bottom: 8px;
  padding: 8px 10px;
  border: 1px solid var(--brand-primary-border);
  border-radius: var(--radius-sm);
  background-color: var(--brand-primary-soft);
  min-inline-size: 0;
}

.role-save-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  min-inline-size: 0;
}

.role-save-name-input {
  flex: 1 1 200px;
  min-inline-size: 0;
}

.role-save-actions {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.role-editor-surface {
  border: 1px solid var(--border-light);
  border-radius: var(--radius-sm);
  background-color: var(--bg-surface);
  overflow: hidden;
  min-inline-size: 0;
  transition: border-color 0.14s ease;
}

.role-editor-surface:focus-within {
  border-color: var(--brand-primary);
}

.role-editor-surface.is-invalid {
  border-color: var(--status-fail);
}

.role-name-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  padding: 6px 10px;
  background-color: var(--bg-subtle);
  border-bottom: 1px solid var(--border-light);
  min-inline-size: 0;
}

.role-text-input {
  height: 28px;
  padding: 0 8px;
  border: 1px solid var(--border-light);
  border-radius: var(--radius-sm);
  background-color: var(--bg-surface);
  color: var(--text-primary);
  font-family: var(--font-sans);
  font-size: 12.5px;
  line-height: 26px;
  transition: border-color 0.14s ease;
}

.role-text-input::placeholder {
  color: var(--el-text-color-placeholder);
}

.role-text-input:hover {
  border-color: var(--border-strong);
}

.role-text-input:focus-visible {
  outline: 2px solid var(--brand-primary);
  outline-offset: 0;
  border-color: var(--brand-primary);
}

.role-name-input {
  flex: 1 1 180px;
  min-inline-size: 0;
}

.swiss-chip.is-compact.role-source-chip {
  padding: 1px 6px;
  font-size: 11.5px;
  line-height: 16px;
  flex-shrink: 0;
}

.role-char-count {
  font-size: 12px;
  color: var(--text-muted);
  white-space: nowrap;
  flex-shrink: 0;
}

.role-char-count.is-over {
  color: var(--status-fail);
  font-weight: 600;
}

.role-content-textarea {
  display: block;
  width: 100%;
  max-width: 100%;
  min-height: 132px;
  max-height: 320px;
  padding: 9px 10px;
  border: none;
  background-color: var(--bg-surface);
  color: var(--text-primary);
  font-family: var(--font-sans);
  font-size: 13px;
  line-height: 1.6;
  resize: vertical;
}

.role-content-textarea::placeholder {
  color: var(--el-text-color-placeholder);
}

.role-content-textarea:focus-visible {
  outline: 2px solid var(--brand-primary);
  outline-offset: -2px;
}

.role-error-msg {
  margin-top: 6px;
  font-size: 12px;
  line-height: 1.45;
  color: var(--status-fail);
  font-weight: 500;
}

@media (forced-colors: active) {
  .role-native-select,
  .swiss-action-btn,
  .role-banner,
  .role-save-panel,
  .role-editor-surface,
  .role-text-input,
  .role-source-chip {
    border: 1px solid CanvasText;
  }

  .swiss-action-btn.is-primary {
    background-color: Highlight;
    color: HighlightText;
    border-color: Highlight;
  }

  .role-native-select:focus-visible,
  .swiss-action-btn:focus-visible,
  .role-text-input:focus-visible,
  .role-content-textarea:focus-visible {
    outline: 2px solid Highlight;
  }
}

@media (prefers-reduced-motion: reduce) {
  .role-native-select,
  .swiss-action-btn,
  .role-editor-surface,
  .role-text-input {
    transition: none;
  }
}
</style>
