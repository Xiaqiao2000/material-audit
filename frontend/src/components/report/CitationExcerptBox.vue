<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { InfoFilled } from '@element-plus/icons-vue'
import type { CitationItem } from '@/api/types'
import { isTableHeaderOnlyCitation } from '@/utils/format'

const props = withDefaults(
  defineProps<{
    citations: CitationItem[]
    emptyQuoteFallback?: string
  }>(),
  { emptyQuoteFallback: '' },
)

const emit = defineEmits<{ 'open-citation': [citation: CitationItem] }>()

const activeIdx = ref(0)
watch(() => props.citations, () => { activeIdx.value = 0 })

const activeCitation = computed<CitationItem | null>(() =>
  props.citations.length ? (props.citations[activeIdx.value] ?? props.citations[0] ?? null) : null,
)
</script>

<template>
  <div v-if="citations.length" class="finding-evidence-body" data-evidence-body>
    <div v-if="citations.length > 1" class="sources" role="group" aria-label="切换证据来源">
      <button
        v-for="(c, ci) in citations"
        :key="ci"
        type="button"
        :aria-pressed="activeIdx === ci"
        @click="activeIdx = ci"
      >
        {{ c.display_filename }} · {{ c.locator_label }}
      </button>
    </div>

    <div v-if="activeCitation" class="excerpt">
      <div class="excerpt-head">
        <p class="source-path">{{ activeCitation.archive_path || activeCitation.display_filename }}</p>
        <button type="button" class="report-link-btn" @click="emit('open-citation', activeCitation)">
          定位快照片段上下文 ›
        </button>
      </div>
      <p class="locator">{{ activeCitation.locator_label }}</p>
      <p v-if="isTableHeaderOnlyCitation(activeCitation)" class="header-only-note">
        <el-icon><InfoFilled /></el-icon>
        <span>
          该引文仅定位到表格表头。请查阅完整快照或下载原件核对具体数据行，仅凭表头无法判断供应商是否缺少数据行。
        </span>
      </p>
      <blockquote class="quote segment-text">
        <mark class="quote-highlight">{{ activeCitation.quote || emptyQuoteFallback }}</mark>
      </blockquote>
    </div>
  </div>
</template>

<style scoped>
.finding-evidence-body {
  padding-top: 2px;
  min-width: 0;
}
</style>
