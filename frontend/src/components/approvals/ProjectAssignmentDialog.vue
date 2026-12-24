<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { assignApprovalProject, listApprovalManagers } from '@/api/approvals'
import { showErrorToast } from '@/api/http'
import type { ActorRef, ApprovalProjectItem } from '@/api/types'

const props = defineProps<{
  modelValue: boolean
  project: ApprovalProjectItem | null
  legacyManagerHint?: string
}>()

const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  saved: [updated: ApprovalProjectItem]
}>()

const primarySelectId = useId()
const noteTextareaId = useId()

const managers = ref<ActorRef[]>([])
const loadingManagers = ref(false)
const loadError = ref('')
const staleBindingHint = ref('')
const saving = ref(false)

const managerId = ref('')
const note = ref('')
const noteValidationError = ref('')
const noteTextareaRef = ref<HTMLTextAreaElement | null>(null)

let managerFetchSeq = 0

const legacyManagerText = computed(() => {
  const raw = (props.project?.manager || props.legacyManagerHint || '').trim()
  return raw || '未填写'
})

const oldPrimary = computed(() => (props.project?.manager_id ?? '').trim())
const normalizedManagerId = computed(() => (managerId.value ?? '').trim())

const requiresNote = computed(() => oldPrimary.value !== '' && oldPrimary.value !== normalizedManagerId.value)

watch(requiresNote, (needed) => {
  if (!needed) {
    noteValidationError.value = ''
  }
})

function handleNoteInput(): void {
  if (noteValidationError.value && note.value.trim()) {
    noteValidationError.value = ''
  }
}

function formatManagerOption(m: ActorRef): string {
  const display = (m.display_name || '').trim() || m.username
  return `${display} (${m.username})`
}

function handleDialogVisibleChange(next: boolean): void {
  emit('update:modelValue', next)
}

function closeDialog(): void {
  emit('update:modelValue', false)
}

async function loadManagersForProject(targetProject: ApprovalProjectItem): Promise<void> {
  const seq = ++managerFetchSeq
  loadingManagers.value = true
  loadError.value = ''
  staleBindingHint.value = ''
  note.value = ''
  noteValidationError.value = ''

  const initialPrimary = (targetProject.manager_id || '').trim()
  managerId.value = initialPrimary

  try {
    const items = await listApprovalManagers()
    if (seq !== managerFetchSeq) return
    managers.value = items

    const activeIds = new Set(items.map((item) => item.id))
    if (managerId.value && !activeIds.has(managerId.value)) {
      staleBindingHint.value = `原指派的经理（${targetProject.manager_name || managerId.value}）已不在可选列表，请重新指派。`
      managerId.value = ''
    }
  } catch (err) {
    if (seq !== managerFetchSeq) return
    loadError.value = err instanceof Error && err.message ? err.message : '加载项目经理账号列表失败'
  } finally {
    if (seq === managerFetchSeq) {
      loadingManagers.value = false
    }
  }
}

watch(
  () => [props.modelValue, props.project?.id] as const,
  ([visible]) => {
    if (visible && props.project) {
      void loadManagersForProject(props.project)
    }
  },
  { immediate: true },
)

async function handleSave(): Promise<void> {
  if (!props.project || saving.value) return

  const nextPrimary = normalizedManagerId.value
  const trimmedNote = note.value.trim()

  if (requiresNote.value && !trimmedNote) {
    const msg = '更换或清空已绑定的审批经理时，请填写改派原因'
    noteValidationError.value = msg
    ElMessage.warning(msg)
    noteTextareaRef.value?.focus()
    return
  }

  noteValidationError.value = ''
  saving.value = true
  try {
    const updated = await assignApprovalProject(props.project.id, {
      manager_id: nextPrimary,
      note: trimmedNote || undefined,
    })
    ElMessage.success('正式项目与审批经理指派已保存')
    emit('saved', updated)
    emit('update:modelValue', false)
  } catch (err) {
    showErrorToast(err, '保存正式项目与审批经理指派失败')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <el-dialog
    :model-value="modelValue"
    :title="project?.formal ? '调整正式项目审批经理指派' : '登记正式审批项目并指派经理'"
    width="520px"
    :close-on-click-modal="false"
    data-project-assignment-dialog
    @update:model-value="handleDialogVisibleChange"
  >
    <div v-if="project" v-loading="loadingManagers" class="assign-dialog-body">
      <div class="assign-project-summary">
        <div class="assign-project-header">
          <strong class="assign-project-name">{{ project.name }}</strong>
          <span
            v-if="project.formal"
            class="swiss-chip is-pass"
            data-project-registration-badge="formal"
          >
            已登记正式审批项目
          </span>
          <span
            v-else
            class="swiss-chip is-brand"
            data-project-registration-badge="pending"
          >
            待登记为正式审批项目 — 保存后即对提审成员可见
          </span>
        </div>
        <div class="assign-legacy-ref">
          历史文本负责人（仅供参考）：<span class="assign-legacy-name">{{ legacyManagerText }}</span>
        </div>
      </div>

      <div
        v-if="loadError"
        class="swiss-callout is-danger"
        role="alert"
      >
        <div class="assign-callout-content">
          <span>{{ loadError }}</span>
          <el-button
            link
            type="primary"
            @click="project && loadManagersForProject(project)"
          >
            重新加载
          </el-button>
        </div>
      </div>

      <div
        v-else-if="!loadingManagers && managers.length === 0"
        class="swiss-callout is-warning"
        role="status"
        data-no-active-managers-banner
      >
        <div class="assign-callout-stack">
          <span>
            当前暂无在用的「项目经理」角色账号。请先在用户/成员管理中将相关账号授权为「项目经理」，或先登记为正式项目（待后续指派经理）。
          </span>
          <router-link
            to="/admin/users"
            class="assign-users-link"
            @click="closeDialog"
          >
            前往用户/成员管理授权 →
          </router-link>
        </div>
      </div>

      <div
        v-if="staleBindingHint"
        class="swiss-callout is-warning"
        role="status"
      >
        <span>{{ staleBindingHint }}</span>
      </div>

      <form class="assign-form" @submit.prevent="handleSave">
        <div class="assign-field">
          <label class="assign-label" :for="primarySelectId">审批项目经理</label>
          <el-select
            :id="primarySelectId"
            v-model="managerId"
            clearable
            filterable
            :empty-values="[null, undefined]"
            :value-on-clear="''"
            placeholder="暂不指派（送审后进入待指派队列）"
            data-assign-primary-manager
            class="assign-select"
          >
            <el-option label="暂不指派（送审后进入待指派队列）" value="" />
            <el-option
              v-for="m in managers"
              :key="m.id"
              :label="formatManagerOption(m)"
              :value="m.id"
            />
          </el-select>
        </div>

        <div class="assign-field">
          <label class="assign-label" :for="noteTextareaId">
            改派原因 / 指派备注<span
              v-if="requiresNote"
              class="assign-required-mark"
              aria-hidden="true"
            >
              *
            </span>
          </label>
          <p
            v-if="requiresNote"
            class="assign-reassign-reminder"
            data-assign-note-reminder
          >
            检测到变更或清空已指派经理：请填写改派原因（留痕归档，已签批历史报告保留原签批人）
          </p>
          <textarea
            :id="noteTextareaId"
            ref="noteTextareaRef"
            v-model="note"
            name="note"
            rows="3"
            maxlength="4000"
            data-assign-note
            class="assign-textarea"
            :aria-required="requiresNote ? 'true' : undefined"
            :aria-invalid="noteValidationError ? 'true' : undefined"
            :placeholder="
              requiresNote
                ? '请说明更换或清空已绑定审批经理的原因（必填）'
                : '可选填写指派说明或备注'
            "
            @input="handleNoteInput"
          />
          <p
            v-if="noteValidationError"
            class="assign-validation-error"
            role="alert"
            data-assign-note-error
          >
            {{ noteValidationError }}
          </p>
        </div>

        <div class="swiss-callout assign-policy-note">
          该经理负责本项目的报告签批，包括例外放行和续批。
        </div>

        <div class="assign-footer">
          <el-button native-type="button" @click="closeDialog">取消</el-button>
          <el-button
            type="primary"
            native-type="submit"
            :loading="saving"
            data-assign-save-btn
          >
            {{ project.formal ? '保存指派' : '登记为正式项目并保存' }}
          </el-button>
        </div>
      </form>
    </div>
  </el-dialog>
</template>

<style scoped>
.assign-dialog-body {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.assign-project-summary {
  padding: 12px 14px;
  border-radius: var(--radius-sm, 4px);
  border: 1px solid var(--border-light, #d8dce3);
  background: var(--bg-subtle, #f0f2f5);
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.assign-project-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 10px;
  flex-wrap: wrap;
}

.assign-project-name {
  font-size: 15px;
  font-weight: 600;
  color: var(--text-primary, #18181b);
  line-height: 1.4;
  word-break: break-word;
}

.assign-legacy-ref {
  font-size: 12.5px;
  color: var(--text-muted, #646973);
}

.assign-legacy-name {
  color: var(--text-secondary, #3f3f46);
  font-weight: 500;
}

.assign-callout-content {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  width: 100%;
  flex-wrap: wrap;
}

.assign-callout-stack {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.assign-users-link {
  color: var(--brand-primary, #284b9a);
  font-weight: 600;
  text-decoration: none;
  align-self: flex-start;
}

.assign-users-link:hover {
  text-decoration: underline;
}

.assign-form {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.assign-field {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.assign-label {
  font-size: 13.5px;
  font-weight: 600;
  color: var(--text-primary, #18181b);
}

.assign-required-mark {
  color: var(--status-fail, #b42b25);
  font-weight: 700;
}

.assign-reassign-reminder {
  margin: 0;
  padding: 6px 10px;
  border-radius: var(--radius-sm, 4px);
  background: var(--status-missing-bg, #fdf4e6);
  border: 1px solid var(--status-missing-bd, #ebd1a7);
  color: var(--status-missing, #925210);
  font-size: 12.5px;
  line-height: 1.5;
}

.assign-select {
  width: 100%;
}

.assign-textarea {
  width: 100%;
  min-width: 0;
  box-sizing: border-box;
  border: 1px solid var(--border-strong, #b8bfc9);
  border-radius: var(--radius-sm, 4px);
  padding: 8px 10px;
  font: inherit;
  font-size: 13.5px;
  line-height: 1.5;
  color: var(--text-primary, #18181b);
  background: var(--bg-surface, #ffffff);
  resize: vertical;
}

.assign-textarea:focus-visible {
  outline: 2px solid var(--brand-primary, #284b9a);
  outline-offset: 1px;
  border-color: var(--brand-primary, #284b9a);
}

.assign-textarea[aria-invalid='true'] {
  border-color: var(--status-fail, #b42b25);
}

.assign-validation-error {
  margin: 2px 0 0;
  font-size: 12.5px;
  font-weight: 500;
  color: var(--status-fail, #b42b25);
}

.assign-policy-note {
  font-size: 12.5px;
  line-height: 1.55;
  color: var(--text-secondary, #3f3f46);
}

.assign-footer {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 10px;
  padding-top: 4px;
}
</style>
