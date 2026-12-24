<template>
  <el-dialog
    :model-value="visible"
    title="编辑资料元信息"
    :width="isCompactViewport ? '92vw' : '560px'"
    destroy-on-close
    @update:model-value="emit('update:visible', $event)"
  >
    <div
      v-if="material && hasSuggestion"
      class="edit-suggest-banner mb-12"
      data-dialog-suggestion
    >
      <div class="edit-suggest-head">
        <span class="edit-suggest-title">
          <el-icon><MagicStick /></el-icon>
          <span>系统建议</span>
        </span>
        <el-button
          size="small"
          class="adopt-dialog-btn"
          data-dialog-adopt-btn
          :icon="Check"
          :loading="adopting"
          :disabled="adopting || batchAdopting"
          @click="emit('adopt', material)"
        >
          采纳
        </el-button>
      </div>
      <div class="edit-suggest-body">
        <div v-if="hasPurposeSuggestion(material)" class="edit-suggest-line">
          <span class="muted">建议用途：</span>
          <strong>{{ concisePurposeLabel(material.suggested_purpose) }}</strong>
        </div>
        <div v-if="dialogMissingTagIds.length" class="edit-suggest-line">
          <span class="muted">建议标签：</span>
          <span v-for="tid in dialogMissingTagIds" :key="tid" class="tag-pill mr-4">
            {{ tagName(tid) }}
          </span>
        </div>
      </div>
    </div>

    <el-form label-width="84px" @submit.prevent>
      <el-form-item label="名称" required>
        <el-input v-model="form.name" maxlength="255" />
      </el-form-item>
      <el-form-item label="所在目录">
        <el-select
          v-model="form.folder_id"
          filterable
          clearable
          placeholder="（根目录）"
          style="width: 100%"
        >
          <el-option v-for="opt in folderOptions" :key="opt.value" :label="opt.label" :value="opt.value" />
        </el-select>
      </el-form-item>
      <el-form-item label="用途">
        <el-select
          v-model="form.purpose"
          filterable
          allow-create
          clearable
          default-first-option
          placeholder="选择或输入用途"
          style="width: 100%"
        >
          <el-option
            v-for="opt in MATERIAL_PURPOSE_OPTIONS"
            :key="opt.value"
            :label="opt.label"
            :value="opt.value"
          />
        </el-select>
      </el-form-item>
      <el-form-item label="标签">
        <el-select v-model="form.tag_ids" multiple filterable placeholder="选择标签" style="width: 100%">
          <el-option v-for="t in tags" :key="t.id" :label="t.name" :value="t.id" />
        </el-select>
      </el-form-item>
      <el-form-item label="备注">
        <el-input v-model="form.notes" type="textarea" :rows="3" maxlength="1000" show-word-limit />
      </el-form-item>
    </el-form>
    <template #footer>
      <el-button @click="emit('update:visible', false)">取消</el-button>
      <el-button type="primary" :loading="saving" @click="submitEdit">保存</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { Check, MagicStick } from '@element-plus/icons-vue'
import { updateMaterial } from '@/api/materials'
import type { MaterialItem, TagItem } from '@/api/types'
import { MATERIAL_PURPOSE_OPTIONS, isContractPurpose } from '@/utils/format'
import {
  concisePurposeLabel,
  dedupeMaterialIds,
  hasPurposeSuggestion,
  missingSuggestedTagIds,
} from '@/utils/materialSuggestions'
import { getErrorMessage as errMsg } from '@/api/http'
import { type SelectOption } from './materialsShared'

const props = defineProps<{
  visible: boolean
  material: MaterialItem | null
  folderOptions: SelectOption[]
  tags: TagItem[]
  tagsLoaded: boolean
  suggestedTagIds: ReadonlySet<string>
  hasSuggestion: boolean
  adopting: boolean
  batchAdopting: boolean
  isCompactViewport: boolean
  validTagIds: (ids: string[] | undefined | null) => string[]
  tagName: (id: string) => string
  ensureTagsLoaded: () => Promise<void>
}>()

const emit = defineEmits<{
  'update:visible': [value: boolean]
  saved: [updated: MaterialItem]
  adopt: [material: MaterialItem]
}>()

const form = reactive({
  id: '',
  name: '',
  folder_id: '',
  purpose: '',
  tag_ids: [] as string[],
  notes: '',
})
const saving = ref(false)

const dialogMissingTagIds = computed<string[]>(() => {
  if (!props.material) return []
  return missingSuggestedTagIds(props.material, props.suggestedTagIds, props.tagsLoaded)
})

function initForm(m: MaterialItem): void {
  form.id = m.id
  form.name = m.name
  form.folder_id = m.folder_id || ''
  form.purpose = m.purpose || ''
  form.tag_ids = props.validTagIds(m.tag_ids)
  form.notes = m.notes || ''
}

watch(
  () => props.visible,
  (open) => {
    if (open && props.material) initForm(props.material)
  },
  { immediate: true },
)

watch(
  () => props.material,
  (fresh, prev) => {
    if (!props.visible || !fresh) return
    if (!prev || fresh.id !== form.id) {
      initForm(fresh)
      return
    }
    if (fresh !== prev) {
      if (!isContractPurpose(form.purpose)) {
        form.purpose = isContractPurpose(fresh.purpose)
          ? fresh.purpose
          : (fresh.purpose || form.purpose || '')
      }
      form.tag_ids = dedupeMaterialIds([
        ...props.validTagIds(form.tag_ids),
        ...props.validTagIds(fresh.tag_ids),
      ])
    }
  },
)

async function submitEdit(): Promise<void> {
  const name = form.name.trim()
  if (!name) {
    ElMessage.warning('名称不能为空')
    return
  }
  saving.value = true
  try {
    if (!props.tagsLoaded) await props.ensureTagsLoaded()
    const updated = await updateMaterial(form.id, {
      name,
      folder_id: form.folder_id || '',
      purpose: form.purpose || '',
      tag_ids: props.validTagIds(form.tag_ids),
      notes: form.notes,
    })
    ElMessage.success('已保存')
    emit('update:visible', false)
    emit('saved', updated)
  } catch (e) {
    ElMessage.error(errMsg(e, '保存失败'))
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.edit-suggest-banner {
  padding: 10px 12px;
  border-radius: var(--radius-sm, 4px);
  background: var(--status-missing-bg, #fdf4e6);
  border: 1px solid var(--status-missing-bd, #ebd1a7);
}
.edit-suggest-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
}
.edit-suggest-title {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
  font-weight: 600;
  color: var(--status-missing, #925210);
}
.adopt-dialog-btn {
  height: 26px;
  padding: 0 9px;
  font-size: 12px;
  font-weight: 600;
  color: var(--status-missing, #925210);
  background: var(--bg-surface, #ffffff);
  border-color: var(--status-missing-bd, #ebd1a7);
}
.edit-suggest-body {
  margin-top: 8px;
  font-size: 12px;
  display: flex;
  flex-direction: column;
  gap: 6px;
  color: var(--text-secondary, #3f3f46);
}
.edit-suggest-line { display: flex; align-items: center; flex-wrap: wrap; gap: 4px; }

@media (forced-colors: active) {
  .edit-suggest-banner { border: 1px solid CanvasText; }
}
</style>
