<script setup lang="ts">
import { computed, ref } from 'vue'
import type { SegmentPointCheck, SegmentReviewPart } from '@/api/types'
import { reviewUnitKind, segmentReviewUnitKind, type ReviewUnitKind } from '@/utils/auditCoverage'
import { formatCheckMethodLabel } from '@/utils/auditRules'
import { isInternalRuleCode } from '@/utils/format'

const props = defineProps<{ parts: SegmentReviewPart[]; screening?: boolean; perPointReview?: boolean }>()
const screeningOnly = computed(() => props.screening || props.parts.some(part => part.point_checks?.some(check => check.screening)))
const expanded = ref(false)
const labels: Record<SegmentPointCheck['status'], string> = {
  support: '支持', conflict: '冲突', uncertain: '待核', unrelated: '无关', local: '本地判定', pending: '待处理',
}

// A single snapshot page may contain thousands of point checks. Render them
// only when the user opens the corresponding segment.
function onToggle(event: Event) {
  expanded.value = (event.currentTarget as HTMLDetailsElement).open
}
const slices = computed(() => [...props.parts].sort((a, b) => a.start - b.start).map(part => {
  const checks = part.point_checks ?? []
  const unitKind = segmentReviewUnitKind([part])
  const hasGroup = checks.some(check => reviewUnitKind(check) === 'group')
  const mixedGroupUnit = unitKind === 'group' && hasGroup && checks.some(isExplicitUnitCheck)
  return {
    ...part,
    localReading: part.reading_method === 'local',
    unitKind,
    mixedGroupUnit,
    visible: checks.filter(check => check.status !== 'unrelated'),
    unrelated: checks.filter(check => check.status === 'unrelated'),
  }
}))
function pointTitle(check: SegmentPointCheck): string {
  return [isInternalRuleCode(check.code) ? '' : check.code, check.title].filter(Boolean).join(' · ') || '未命名审核点'
}
function validGroupNumber(group: unknown): group is number {
  return typeof group === 'number' && Number.isInteger(group) && group > 0
}
function normalizedReviewUnit(unit: unknown): string {
  return typeof unit === 'string' ? unit.trim() : ''
}
function isExplicitUnitCheck(check: SegmentPointCheck): boolean {
  if (reviewUnitKind(check) !== 'unit') return false
  if (check.status === 'local') return false
  if (check.status === 'pending' && !normalizedReviewUnit(check.review_unit) && !check.batch && !check.cited && !check.reason) return false
  return true
}
function partHeading(kind: ReviewUnitKind, mixedGroupUnit: boolean): string {
  if (mixedGroupUnit || kind === 'unknown') return '各审核点与本段核验结果的关系'
  if (kind === 'group') return '各审核点与本段所在证据组的关系'
  return '各审核点与本切片的关系'
}
function partNote(kind: ReviewUnitKind, mixedGroupUnit: boolean): string {
  if (mixedGroupUnit) {
    return props.perPointReview
      ? '下方包含本段所在证据组与单切片的判定与说明，请以每条标注为准，引用标记仍对应本段原文。跨材料综合结论请看逐点核验明细。'
      : '下方包含本段所在证据组与单切片的判定与说明，请以每条标注为准，引用标记仍对应本段原文；本地判定项无需模型比对。整条规则的结论请看逐点核验明细。'
  }
  if (kind === 'group') {
    return props.perPointReview
      ? '下方为本段所在证据组的判定与说明，引用标记仍对应本段原文。跨材料综合结论请看逐点核验明细。'
      : '下方为本段所在证据组的判定与说明，引用标记仍对应本段原文；本地判定项无需模型比对。整条规则的结论请看逐点核验明细。'
  }
  if (kind === 'unknown') {
    return props.perPointReview
      ? '下方为当前核验粒度的判定与说明，引用标记仍对应本段原文。跨材料综合结论请看逐点核验明细。'
      : '下方为当前核验粒度的判定与说明，引用标记仍对应本段原文；本地判定项无需模型比对。整条规则的结论请看逐点核验明细。'
  }
  return props.perPointReview
    ? '下方为逐片判定与所在批次的说明。跨材料综合结论请看逐点核验明细。'
    : '本地判定项无需模型逐片比对。整条规则的结论请看逐点核验明细。'
}
function unrelatedSummary(checks: SegmentPointCheck[]): string {
  const allGroup = checks.length > 0 && checks.every(check => reviewUnitKind(check) === 'group')
  return allGroup ? `无关（${checks.length} 项，所在证据组判定）` : `无关（${checks.length} 项）`
}
function checkMeta(check: SegmentPointCheck, mixedGroupUnit: boolean): string {
  const kind = reviewUnitKind(check)
  if (kind === 'unit') {
    if (mixedGroupUnit && isExplicitUnitCheck(check)) {
      const parts: string[] = ['单切片判定']
      if (check.batch) parts.push(`第 ${check.batch} 批`)
      if (check.cited) parts.push('已引用本段原文')
      return parts.join(' · ')
    }
    if (!check.batch) return ''
    return `第 ${check.batch} 批${check.cited ? ' · 本片为关键证据' : ''}`
  }
  const parts: string[] = [
    kind === 'group'
      ? (validGroupNumber(check.group) ? `所在证据组（第 ${check.group} 组）判定` : '所在证据组判定')
      : '当前核验粒度判定',
  ]
  if (check.batch) parts.push(`第 ${check.batch} 批`)
  if (check.cited) {
    parts.push('已引用本段原文')
    if (kind === 'group' && check.citation_class && labels[check.citation_class]) {
      parts.push('本段证据为' + labels[check.citation_class])
    }
  }
  return parts.join(' · ')
}

function receiptDescription(check: SegmentPointCheck, mixedGroupUnit: boolean): string {
  return [
    check.status === 'local' ? '' : formatCheckMethodLabel(check.check_method),
    checkMeta(check, mixedGroupUnit),
    check.reason,
  ].filter(Boolean).join(' · ')
}
</script>

<template>
  <details class="segment-review" data-segment-review @toggle="onToggle">
    <summary>{{ screeningOnly ? '查看本段初筛分类' : '查看本段核验记录' }}</summary>
    <template v-if="expanded">
      <div v-for="part in slices" :key="part.start" class="review-part" :data-review-unit-kind="part.unitKind"
        :data-mixed-review-unit="part.mixedGroupUnit ? 'true' : undefined"
        :data-reading-method="part.reading_method || undefined">
        <div class="part-meta">
          <span class="muted tabular-nums">本段第 {{ part.start + 1 }} 至 {{ part.end }} 个字符</span>
          <span v-if="part.localReading" class="local-reading-badge" data-local-reading-badge>本地结构化取证（非模型审核）</span>
        </div>
        <div v-if="part.selections" data-checkbox-receipt>
          复选框回执（原文顺序）{{ [...part.selections].map(c => c === '1' ? '☑ 已勾选' : c === '0' ? '☐ 未勾选' : '待核').join('、') }}
        </div>
        <template v-if="part.summary?.trim()">
          <b>{{ part.localReading ? '本地结构化摘录' : '模型核验摘要' }}</b>
          <p class="segment-text">{{ part.summary }}</p>
        </template>
        <template v-if="part.quote?.trim()">
          <b>逐字摘引</b>
          <blockquote class="segment-text">{{ part.quote }}</blockquote>
        </template>
        <template v-if="part.point_checks?.length">
          <b v-if="screeningOnly">初筛分类含区间展开结果，不能计为独立逐片回执。</b>
          <template v-else>
            <b>{{ partHeading(part.unitKind, part.mixedGroupUnit) }}</b>
            <p class="muted">{{ partNote(part.unitKind, part.mixedGroupUnit) }}</p>
          </template>
          <component v-for="(checks, i) in [part.visible, part.unrelated]" :key="i" :is="i ? 'details' : 'div'"
            v-show="checks.length" :class="{ unrelated: i }">
            <summary v-if="i">{{ unrelatedSummary(checks) }}</summary>
            <div v-for="check in checks" :key="check.point_id" class="check" :data-point-check="check.status">
              <b>{{ check.status === 'local' && check.check_method === 'local' ? '本地核对' : labels[check.status] }}</b>
              <div>
                {{ pointTitle(check) }}
                <p v-if="receiptDescription(check, part.mixedGroupUnit)" class="muted" :title="check.batch_id || undefined"
                  :data-point-check-method="check.check_method"
                  :data-check-batch="check.batch ? '' : undefined"
                  :data-check-group="reviewUnitKind(check) === 'group' ? (validGroupNumber(check.group) ? String(check.group) : '') : undefined"
                  :data-check-review-unit="normalizedReviewUnit(check.review_unit) || undefined"
                  :data-check-cited="check.cited ? 'true' : undefined">
                  {{ receiptDescription(check, part.mixedGroupUnit) }}
                </p>
              </div>
            </div>
          </component>
        </template>
        <p v-else class="muted">此切片未记录逐条原文比对结果。</p>
      </div>
    </template>
  </details>
</template>

<style scoped>
.segment-review { margin-top: 8px; font-size: 13px; line-height: 1.6; overflow-wrap: anywhere; }
summary { cursor: pointer; color: var(--brand-primary); font-weight: 600; }
.review-part {
  display: grid;
  gap: 4px;
  margin-top: 8px;
  padding: 10px 12px;
  border: 1px solid var(--border-light);
  border-radius: 4px;
}
.part-meta { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 10px; }
.local-reading-badge {
  display: inline-block;
  padding: 1px 6px;
  border-radius: 3px;
  font-size: 12px;
  color: var(--text-secondary);
  background: var(--el-fill-color-light);
  border: 1px solid var(--border-light);
}
.muted { color: var(--text-muted); }
.segment-text { white-space: pre-wrap; }
p, blockquote { margin: 0; }
blockquote { border-left: 2px solid #aabfd0; padding: 6px 10px; background: #f4f7fa; }
.check { display: grid; grid-template-columns: 64px 1fr; border-top: 1px solid var(--border-light); padding: 4px 0; }
.check b { color: var(--text-secondary); }
[data-point-check="conflict"] b { color: var(--status-fail); }
[data-point-check="support"] b { color: var(--status-pass); }
[data-point-check="uncertain"] b, [data-point-check="pending"] b { color: var(--status-missing); }
</style>
