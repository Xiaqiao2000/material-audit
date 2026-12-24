<template>
  <el-dialog :model-value="true" title="复核扫描页" width="580px" append-to-body @close="emit('close')">
    <div class="file-heading">
      <strong>{{ current?.name ?? material.name }}</strong>
      <el-button link type="primary" :disabled="!current || loading || busy" @click="current && emit('download', current)">下载原件</el-button>
    </div>
    <p v-if="isPDF && pending.length">重试只将选中页的图像发给默认视觉模型。成功后更新该页的识读文字，保留其他页和已有报告。</p>
    <p v-if="current?.blank_page_candidates?.length">请先核对原件。仅在页面确实没有正文时确认空白。</p>
    <el-alert v-if="error" type="error" :closable="false" :title="error" />
    <ul v-loading="loading" class="page-list">
      <li v-for="page in pending" :key="page">
        <span>第 {{ page }} 页 · 待复核</span>
        <div>
          <el-button v-if="isPDF" size="small" type="primary" :disabled="busy || loading" @click="retry(page)">重试本页</el-button>
          <el-button v-if="current?.blank_page_candidates?.includes(page)" size="small" :disabled="busy || loading" @click="save(page, true)">确认为空白页</el-button>
        </div>
      </li>
      <li v-for="review in current?.blank_page_reviews" :key="review.page">
        <span>第 {{ review.page }} 页 · 已确认为空白
          <small>{{ review.actor?.display_name || review.actor?.username || '历史记录未署名' }} · {{ formatDateTime(review.confirmed_at) }}</small>
        </span>
        <el-button size="small" :disabled="busy" @click="save(review.page, false)">撤销确认</el-button>
      </li>
    </ul>
    <p v-if="current && !pending.length && !current.blank_page_reviews?.length">
      当前版本没有可处理的扫描页。
    </p>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import type { MaterialItem } from '@/api/types'
import { getMaterial, reviewBlankPage } from '@/api/materials'
import { formatDateTime } from '@/utils/format'

const props = defineProps<{ material: MaterialItem }>()
const emit = defineEmits<{ close: []; changed: [MaterialItem]; download: [MaterialItem]; retry: [MaterialItem, number] }>()
const current = ref<MaterialItem | null>(null)
const isPDF = computed(() => current.value?.name.toLowerCase().endsWith('.pdf'))
const pending = computed(() => {
  const file = current.value
  if (!file || file.parse_operation_id) return []
  return (isPDF.value ? file.readability?.manual_review_pages : null) ?? file.blank_page_candidates ?? []
})

function retry(page: number) {
  if (busy.value || !current.value) return
  busy.value = true
  emit('retry', current.value, page)
  emit('close')
}
const loading = ref(false)
const busy = ref(false)
const error = ref('')

async function refresh() {
  loading.value = true
  try {
    const previous = current.value ?? props.material
    const latest = await getMaterial(props.material.id)
    current.value = latest
    if (latest.parse_version_id !== previous.parse_version_id || latest.name !== previous.name) {
      emit('changed', latest)
    }
  } catch (e) {
    current.value = null
    error.value = e instanceof Error ? e.message : '读取复核页失败'
  } finally {
    loading.value = false
  }
}
onMounted(refresh)

async function save(page: number, confirmed: boolean) {
  const version = current.value?.parse_version_id
  if (!version || busy.value) return
  busy.value = true
  error.value = ''
  try {
    const updated = await reviewBlankPage(props.material.id, page, version, confirmed)
    current.value = updated
    emit('changed', updated)
    ElMessage.success(confirmed ? `第 ${page} 页已人工确认为空白` : `第 ${page} 页已恢复为待复核`)
  } catch (e) {
    error.value = e instanceof Error ? e.message : '保存复核结论失败'
    await refresh()
  } finally {
    busy.value = false
  }
}
</script>

<style scoped>
.file-heading, .page-list li { display: flex; align-items: center; justify-content: space-between; gap: 16px; }
.file-heading strong { overflow-wrap: anywhere; }
.file-heading .el-button { flex-shrink: 0; }
.page-list { margin: 12px 0 0; padding: 0; max-height: 45vh; overflow-y: auto; list-style: none; }
.page-list li { padding: 10px 0; border-top: 1px solid var(--el-border-color-lighter); }
.page-list small { display: block; color: var(--el-text-color-secondary); margin-top: 4px; }
</style>
