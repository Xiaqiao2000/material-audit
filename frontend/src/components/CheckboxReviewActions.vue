<script setup lang="ts">
import type { ContractFileBrief } from '@/api/types'
import { canRetrySelections, hasSelectionReview, isWordDocument, selectionIssue } from '@/utils/readability'

defineProps<{ file: ContractFileBrief; busy?: boolean; offline?: boolean }>()
defineEmits<{ open: [ContractFileBrief]; retry: [ContractFileBrief] }>()
</script>

<template>
  <div v-if="busy" class="checkbox-actions" role="status">
    {{ offline ? '正在重新连接识读任务…' : '正在重新识读疑点…' }}
  </div>
  <div v-else-if="hasSelectionReview(file) && file.parse_status !== 'queued' && file.parse_status !== 'parsing'"
    class="checkbox-actions" data-checkbox-actions>
    <el-button type="primary" link size="small" data-view-selections @click.stop="$emit('open', file)">
      {{ selectionIssue(file) ? '查看并确认' : '查看人工确认' }}
    </el-button>
    <el-button v-if="!isWordDocument(file) && canRetrySelections(file) && file.parse_version_id" type="primary" link size="small"
      data-retry-selections title="仅处理待核扫描页，必要时调用默认视觉模型。保留已人工确认的页面。"
      @click.stop="$emit('retry', file)">重新识读疑点</el-button>
  </div>
</template>

<style scoped>
.checkbox-actions { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 14px; margin: 4px 0; color: var(--el-text-color-secondary); font-size: 12px; }
.checkbox-actions .el-button { margin: 0; }
</style>
