<script setup lang="ts">
import { computed } from 'vue'
import type { SegmentItem } from '@/api/types'

type Cell = { column: number; start: number; end: number; rowspan?: number; colspan?: number
  percent?: boolean; sum?: number[][]; uncached?: boolean; formula_pending?: boolean }
type Grid = { row: number; cells: Cell[]; issue?: string; origins?: { column: number; row: number; text: string; colspan?: number }[] }
const props = defineProps<{ segment: SegmentItem }>()
const table = computed(() => props.segment.locator_meta?.table as Grid | undefined)
const legacy = computed(() => !table.value && props.segment.locator_meta?.row && ['docx_paragraph', 'xlsx_cell', 'ppt_slide', 'text_line'].includes(props.segment.locator_type))
const cells = computed(() => {
  const t = table.value
  if (!t) return []
  const text = Array.from(props.segment.text)
  return [
    ...t.cells.map(c => {
      const merge = [c.rowspan && '跨' + c.rowspan + '行', c.colspan && '跨' + c.colspan + '列'].filter(Boolean).join('、')
      const status = c.uncached ? '公式缺少缓存' : c.formula_pending ? '公式待核' : c.sum ? '求和引用 ' + c.sum.length + ' 组' : ''
      return { col: c.column, value: text.slice(c.start, c.end).join(''), note: [merge, status, c.percent && '百分比格式 · 以下为原始值'].filter(Boolean).join(' · ') }
    }),
    ...(t.origins ?? []).map(c => ({ col: c.column, value: c.text, note: '合并自第 ' + c.row + ' 行' })),
  ].sort((a, b) => a.col - b.col)
})
</script>

<template>
  <details v-if="table && (cells.length > 1 || table.issue || cells[0]?.note)" class="cells" data-table-cells>
    <summary>第 {{ table.row }} 行 · 查看单元格位置<span v-if="table.issue"> · {{ table.issue }}</span></summary>
    <dl>
      <template v-for="c in cells" :key="c.col">
        <dt>第 {{ c.col }} 列</dt>
        <dd><small v-if="c.note">{{ c.note }}</small>{{ c.value || '空白' }}</dd>
      </template>
    </dl>
  </details>
  <div v-else-if="legacy" class="cells">旧版表格未保留单元格坐标。需要核对计分时，请重新解析后使用新版材料审核。</div>
</template>

<style scoped>
.cells { margin-top: 5px; color: var(--text-secondary); font-size: 12px; }
summary { cursor: pointer; color: var(--brand-primary); }
summary span { color: var(--status-missing); }
dl { margin: 6px 0; display: grid; grid-template-columns: max-content 1fr; gap: 1px; background: var(--border-light); border: 1px solid var(--border-light); }
dt, dd { margin: 0; padding: 4px 8px; background: var(--bg-surface); overflow-wrap: anywhere; white-space: pre-wrap; }
dd { color: var(--text-primary); }
small { color: var(--brand-primary); font-size: 12px; margin-right: 10px; }
</style>
