<script setup lang="ts" generic="T">
import ListPagination from '@/components/ListPagination.vue'
import { DEFAULT_LIST_PAGE_SIZE, useListPage } from '@/utils/listPagination'

const props = defineProps<{ items: readonly T[]; alwaysShow?: boolean }>()
const pager = useListPage(() => props.items)
</script>

<template>
  <slot :rows="pager.rows" />
  <ListPagination v-if="alwaysShow || pager.total > DEFAULT_LIST_PAGE_SIZE" v-model:page="pager.page" v-model:size="pager.size" :total="pager.total" />
</template>
