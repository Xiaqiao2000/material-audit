<script setup lang="ts">
import type { OperationRecordDetail } from '@/api/types'
import TaskProgress from './TaskProgress.vue'

defineProps<{
  record?: OperationRecordDetail | null
  materialId?: string
  fileName?: string
  compact?: boolean
  disconnected?: boolean
}>()
</script>

<template>
  <TaskProgress
    data-parse-progress class="parse-progress" kind="upload" :task="record"
    :material-id="materialId" :file-name="fileName" :compact="compact" :disconnected="disconnected"
  />
</template>
