<template>
  <el-dialog
    :model-value="visible"
    :title="mode === 'move' ? `批量移动（${selectionCount} 项）` : `批量打标签（${selectionCount} 项）`"
    :width="isCompactViewport ? '92vw' : '520px'"
    :close-on-click-modal="!running"
    @update:model-value="emit('update:visible', $event)"
  >
    <el-form label-width="84px" @submit.prevent>
      <el-form-item v-if="mode === 'move'" label="目标目录">
        <el-select
          v-model="form.folder_id"
          filterable
          placeholder="（根目录）"
          clearable
          style="width: 100%"
        >
          <el-option v-for="opt in folderOptions" :key="opt.value" :label="opt.label" :value="opt.value" />
        </el-select>
      </el-form-item>
      <template v-else>
        <el-form-item label="方式">
          <el-radio-group v-model="form.tagMode">
            <el-radio value="append">追加到已有标签</el-radio>
            <el-radio value="replace">覆盖原有标签</el-radio>
          </el-radio-group>
        </el-form-item>
        <el-form-item label="标签">
          <el-select
            v-model="form.tag_ids"
            multiple
            filterable
            placeholder="选择标签"
            style="width: 100%"
          >
            <el-option v-for="t in tags" :key="t.id" :label="t.name" :value="t.id" />
          </el-select>
        </el-form-item>
      </template>
    </el-form>
    <template #footer>
      <el-button :disabled="running" @click="emit('update:visible', false)">取消</el-button>
      <el-button type="primary" :loading="running" @click="onSubmit">执行</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { reactive, watch } from 'vue'
import type { TagItem } from '@/api/types'
import type { SelectOption } from './materialsShared'

export interface BatchSubmitPayload {
  mode: 'move' | 'tag'
  folder_id: string
  tag_ids: string[]
  tagMode: 'append' | 'replace'
}

const props = defineProps<{
  visible: boolean
  mode: 'move' | 'tag'
  selectionCount: number
  defaultFolderId: string
  folderOptions: SelectOption[]
  tags: TagItem[]
  running: boolean
  isCompactViewport: boolean
}>()

const emit = defineEmits<{
  'update:visible': [value: boolean]
  submit: [payload: BatchSubmitPayload]
}>()

const form = reactive({
  folder_id: '',
  tag_ids: [] as string[],
  tagMode: 'append' as 'append' | 'replace',
})

watch(
  () => props.visible,
  (open) => {
    if (!open) return
    form.folder_id = props.defaultFolderId
    form.tag_ids = []
    form.tagMode = 'append'
  },
  { immediate: true },
)

function onSubmit(): void {
  emit('submit', {
    mode: props.mode,
    folder_id: form.folder_id,
    tag_ids: [...form.tag_ids],
    tagMode: form.tagMode,
  })
}
</script>
