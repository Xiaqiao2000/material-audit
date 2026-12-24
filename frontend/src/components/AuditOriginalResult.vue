<script setup lang="ts">
import { computed } from 'vue'
import type { AuditOriginalResult, CitationItem } from '@/api/types'
import { VERDICT_META } from '@/utils/format'

const props = defineProps<{ original: AuditOriginalResult; diagnostic: string }>()
const emit = defineEmits<{ (e: 'open', citation: CitationItem): void }>()
const citations = computed(() => props.original.citations ?? [])

function locate(index: number) {
  const citation = citations.value[index - 1]
  if (citation) emit('open', citation)
}
</script>

<template>
  <details class="original" data-original-result>
    <summary>
      原判断 · {{ VERDICT_META[original.verdict]?.label || original.verdict }}
      <span v-if="diagnostic"> · {{ diagnostic }}</span>
      <span> · 查看原意见和证据（{{ citations.length }} 处）</span>
    </summary>
    <div class="opinion">
      <p v-if="original.reason">{{ original.reason }}</p>
      <p v-if="original.reason_detail && original.reason_detail !== original.reason">{{ original.reason_detail }}</p>
      <p v-if="original.suggestion"><b>原建议</b> {{ original.suggestion }}</p>
      <p v-if="original.suggestion_detail && original.suggestion_detail !== original.suggestion">{{ original.suggestion_detail }}</p>
    </div>
    <div v-for="batch in original.batch_findings" :key="batch.batch" class="opinion" data-original-batch>
      <b>第 {{ batch.batch }} 批 · {{ VERDICT_META[batch.verdict]?.label || batch.verdict }}</b>
      <button v-for="index in batch.citation_indices" :key="index" type="button"
        :disabled="!citations[index - 1]" @click="locate(index)">引文 {{ index }}</button>
      <p v-if="batch.reason">{{ batch.reason }}</p>
      <p v-if="batch.reason_detail && batch.reason_detail !== batch.reason">{{ batch.reason_detail }}</p>
      <p v-if="batch.suggestion"><b>建议</b> {{ batch.suggestion }}</p>
      <p v-if="batch.suggestion_detail && batch.suggestion_detail !== batch.suggestion">{{ batch.suggestion_detail }}</p>
    </div>
    <div v-for="(citation, index) in citations" :key="index" class="opinion" data-original-citation>
      <b>引文 {{ index + 1 }}</b>
      {{ citation.archive_path || citation.display_filename }} · {{ citation.locator_label }}
      <button type="button" @click="locate(index + 1)">定位原文</button>
      <blockquote v-if="citation.quote">{{ citation.quote }}</blockquote>
    </div>
  </details>
</template>

<style scoped>
.original {
  border: 1px solid var(--c-line);
  border-radius: 4px;
  background: #f7f9fc;
  padding: 7px 12px;
  font-size: 13px;
  line-height: 1.6;
  overflow-wrap: anywhere;
}
summary, button { color: var(--c-blue); cursor: pointer; }
summary { font-weight: 600; }
button { border: 0; background: none; font-size: inherit; }
button:hover { text-decoration: underline; }
button:disabled { color: var(--c-muted); cursor: default; }
.opinion { padding: 6px 0; border-top: 1px solid var(--c-line); margin-top: 6px; }
p, blockquote { margin: 3px 0 0; white-space: pre-wrap; }
blockquote { border-left: 2px solid #aabfd0; background: white; padding: 6px 10px; }
</style>
