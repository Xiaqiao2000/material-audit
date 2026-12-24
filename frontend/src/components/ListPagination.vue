<script setup lang="ts">
import { LIST_PAGE_SIZES } from '@/utils/listPagination'

defineProps<{ total: number }>()
const page = defineModel<number>('page', { required: true })
const size = defineModel<number>('size', { required: true })
</script>

<template>
  <div v-if="total > 0" class="list-pagination">
    <el-pagination
      v-model:current-page="page"
      v-model:page-size="size"
      :page-sizes="LIST_PAGE_SIZES"
      :total="total"
      :pager-count="5"
      size="small"
      layout="total, sizes, prev, pager, next"
    />
  </div>
</template>

<style scoped>
.list-pagination {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  padding-block: 8px;
}
.list-pagination :deep(.el-pagination) {
  flex-wrap: wrap;
  row-gap: 4px;
}
</style>
