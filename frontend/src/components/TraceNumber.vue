<script setup lang="ts">
import { ref } from 'vue'
import { ElMessage } from 'element-plus'

const props = defineProps<{ value: string }>()
const number = ref<HTMLElement>()
async function copyNumber() {
  const id = props.value
  try {
    await navigator.clipboard.writeText(id)
  } catch {
    // Plain HTTP may lack Clipboard API access. Select just the ID so
    // copying by keyboard still works if the browser blocks the fallback.
    if (!number.value || props.value !== id) return
    const selection = window.getSelection()
    selection?.selectAllChildren(number.value)
    let copied = false
    try {
      copied = selection?.toString() === id && document.execCommand('copy')
    } catch { /* Keep the selection for keyboard copying. */ }
    if (!copied) {
      ElMessage.info('请选中排查编号后按 Ctrl+C 或 ⌘C 复制')
      return
    }
  }
  ElMessage.success('排查编号已复制')
}
</script>

<template>
  <span class="trace-number">
    排查编号 <code ref="number">{{ value }}</code>
    <button type="button" aria-label="复制排查编号" @click="copyNumber">复制</button>
  </span>
</template>

<style scoped>
.trace-number {
  display: inline-flex;
  min-width: 0;
  max-width: 100%;
  align-items: center;
  flex-wrap: wrap;
  gap: 3px 8px;
  color: var(--text-muted);
  font-size: 13px;
  font-weight: 400;
  line-height: 1.6;
  white-space: normal;
}
.trace-number code {
  font-size: 12px;
  color: var(--text-primary);
  overflow-wrap: anywhere;
  user-select: all;
}
.trace-number button {
  padding: 0 2px;
  font: inherit;
  color: var(--brand-primary);
  background: none;
  border: 0;
  cursor: pointer;
}
.trace-number button:hover { text-decoration: underline; }
</style>
