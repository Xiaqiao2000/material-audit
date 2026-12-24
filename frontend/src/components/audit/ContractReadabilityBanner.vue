<script setup lang="ts" generic="T extends ContractFileBrief">
import { computed } from 'vue'
import { Refresh, Warning } from '@element-plus/icons-vue'
import type { ContractFileBrief } from '@/api/types'
import { type ContractReadabilitySummary, canRetryContractReadability, hasSelectionReview } from '@/utils/readability'

const props = withDefaults(
  defineProps<{
    summary: ContractReadabilitySummary<T>
    effectiveCount: number
    ack: boolean
    isReparsing: (id: string) => boolean
    visible?: boolean
  }>(),
  { visible: undefined },
)

const emit = defineEmits<{ 'update:ack': [value: boolean]; reparse: [materialId: string] }>()

const shouldShow = computed(() =>
  typeof props.visible === 'boolean'
    ? props.visible
    : props.summary.hasUnreadable || props.summary.partialEntries.some((e) => !e.resolved.selectionHint),
)

const reparsableItems = computed(() =>
  [...props.summary.unreadableItems, ...props.summary.partialItems].filter((f) => !hasSelectionReview(f)),
)
</script>

<template>
  <div
    v-if="shouldShow"
    class="pre-submit-contract-callout"
    :class="summary.hasUnreadable ? 'is-unreadable' : 'is-partial'"
    role="region"
    aria-label="合同依据识读状态提示"
  >
    <div class="callout-head">
      <span class="swiss-chip" :class="summary.hasUnreadable ? 'is-fail' : 'is-missing'">
        <el-icon><Warning /></el-icon>
        <span>{{ summary.badgeLabel }}</span>
      </span>
      <strong class="callout-headline">{{ summary.headline }}</strong>
    </div>
    <ul v-if="summary.detailLines.length > 1" class="callout-detail-list">
      <li v-for="(line, idx) in summary.detailLines" :key="idx">{{ line }}</li>
    </ul>
    <div class="callout-actions-row">
      <div class="callout-reparse-btns">
        <slot name="extra-actions" />
        <el-button
          v-for="item in reparsableItems"
          :key="item.id"
          size="small"
          type="primary"
          plain
          :icon="Refresh"
          :loading="isReparsing(item.id)"
          :disabled="isReparsing(item.id) || !canRetryContractReadability(item)"
          @click="emit('reparse', item.id)"
        >
          识读合同{{ effectiveCount > 1 ? `：${item.name}` : '' }}
        </el-button>
      </div>
      <el-checkbox
        v-if="summary.requiresExplicitAck"
        :model-value="ack"
        class="ack-checkbox"
        @update:model-value="emit('update:ack', Boolean($event))"
      >
        {{ summary.ackLabel }}
      </el-checkbox>
    </div>
  </div>
</template>

<style scoped>
.pre-submit-contract-callout { padding: 12px 14px; border-radius: 4px; border: 1px solid var(--border-light); border-left-width: 3px; display: flex; flex-direction: column; gap: 8px; }
.pre-submit-contract-callout.is-unreadable { background: var(--status-fail-bg); border-color: var(--status-fail-bd, #F0C0BD); border-left-color: var(--status-fail); }
.pre-submit-contract-callout.is-partial { background: var(--status-missing-bg); border-color: var(--status-missing-bd, #EBD1A7); border-left-color: var(--status-missing); }
.swiss-chip { display: inline-flex; align-items: center; gap: 4px; padding: 2px 7px; border-radius: 3px; font-size: 12px; line-height: 1.4; font-weight: 500; border: 1px solid var(--border-light); background: var(--bg-subtle); color: var(--text-secondary); white-space: nowrap; flex-shrink: 0; }
.swiss-chip.is-fail { color: var(--status-fail); background: var(--status-fail-bg); border-color: var(--status-fail-bd, #F0C0BD); }
.swiss-chip.is-missing { color: var(--status-missing); background: var(--status-missing-bg); border-color: var(--status-missing-bd, #EBD1A7); }
.callout-head, .callout-reparse-btns { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.callout-headline { font-size: 13px; color: var(--text-primary); line-height: 1.5; }
.callout-detail-list { margin: 0; padding-left: 18px; font-size: 12.5px; color: var(--text-secondary); line-height: 1.5; }
.callout-actions-row { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; padding-top: 4px; }
.ack-checkbox { height: auto; }
.ack-checkbox :deep(.el-checkbox__label) { font-size: 13px; font-weight: 500; color: var(--text-primary); white-space: normal; line-height: 1.45; }
@media (forced-colors: active) { .pre-submit-contract-callout, .swiss-chip { border-color: CanvasText; } }
</style>
