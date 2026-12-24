<script setup lang="ts">
import { computed, ref } from 'vue'
import { CircleCloseFilled, Document, WarningFilled } from '@element-plus/icons-vue'
import type { CitationItem } from '@/api/types'
import type { ResolvedFindingText } from '@/utils/findingBrief'
import { displayRuleTitle, textSourceTag, visibleRuleCode } from '@/utils/ruleDisplay'
import type { OpenCitationContext } from '@/components/fileReviewTypes'
import CitationExcerptBox from './CitationExcerptBox.vue'

const props = withDefaults(
  defineProps<{
    variant: 'result' | 'special'
    specialKind?: 'cross' | 'noncontract'
    pointId?: string
    verdict?: string
    code?: string
    title?: string
    citationTitle: string
    citationVerdict: string
    resolved: ResolvedFindingText
    contractBasis?: string
    citations: CitationItem[]
    showExtraAction?: boolean
    emptyQuoteFallback?: string
  }>(),
  {
    specialKind: undefined,
    pointId: undefined,
    verdict: undefined,
    code: '',
    title: '',
    contractBasis: '',
    showExtraAction: false,
    emptyQuoteFallback: '',
  },
)

const emit = defineEmits<{
  'open-citation': [citation: CitationItem, context: OpenCitationContext]
}>()

const detailOpen = ref(false)
const evidenceOpen = ref(false)

const hasSupplementalDetail = computed(() =>
  Boolean(props.resolved.reasonDetail || props.resolved.suggestionDetail || props.contractBasis),
)
const hasDetailToggle = computed(() =>
  Boolean(props.resolved.hasTextDisclosure || props.contractBasis),
)
const textSourceLabel = computed(() => textSourceTag(props.resolved.textSource, { includeModel: true }))
const shownCode = computed(() => visibleRuleCode(props.code))
const shownTitle = computed(() => displayRuleTitle(props.title, props.code))

function handleOpenCitation(citation: CitationItem): void {
  emit('open-citation', citation, {
    title: props.citationTitle,
    verdict: props.citationVerdict,
    textSource: props.resolved.textSource,
    reason: props.resolved.reason,
    reasonDetail: props.resolved.reasonDetail,
    reasonNeedsExpand: props.resolved.reasonNeedsExpand,
    suggestion: props.resolved.suggestion,
    suggestionDetail: props.resolved.suggestionDetail,
    suggestionNeedsExpand: props.resolved.suggestionNeedsExpand,
    citations: props.citations,
  })
}
</script>

<template>
  <article
    :class="variant === 'result' ? 'result-point-card' : 'report-basis-card'"
    :data-result-point="variant === 'result' ? '' : undefined"
    :data-point-id="variant === 'result' ? pointId : undefined"
    :data-verdict="variant === 'result' ? verdict : undefined"
    :data-special-finding="variant === 'special' ? specialKind : undefined"
  >
    <div class="point-card-head">
      <slot name="head">
        <span class="pill" :class="specialKind === 'cross' ? 'fail' : 'review'">
          <el-icon class="pill-icon">
            <CircleCloseFilled v-if="specialKind === 'cross'" />
            <WarningFilled v-else />
          </el-icon>
          <span>{{ specialKind === 'cross' ? '矛盾' : '非合同项' }}</span>
        </span>
        <span v-if="shownCode" class="point-code mono-text tabular-nums muted">{{ shownCode }}</span>
        <span class="point-locator-title muted" :title="shownTitle">{{ shownTitle }}</span>
        <span v-if="textSourceLabel" class="point-source-tag" data-text-source>{{ textSourceLabel }}</span>
      </slot>
    </div>

    <div class="point-card-body">
      <slot name="body-prefix" />

      <p
        v-if="resolved.reason"
        class="finding-verbatim-text is-reason"
        :class="{ 'is-clamped': resolved.reasonNeedsExpand && !detailOpen, 'is-expanded': detailOpen }"
        data-finding-reason
      >{{ resolved.reason }}</p>
      <p v-else class="finding-empty-text muted" data-finding-reason>—</p>

      <div v-if="resolved.suggestion" class="finding-suggestion-row">
        <span class="finding-field-label">改法</span>
        <p
          class="finding-verbatim-text is-suggestion"
          :class="{ 'is-clamped': resolved.suggestionNeedsExpand && !detailOpen, 'is-expanded': detailOpen }"
          data-finding-suggestion
        >{{ resolved.suggestion }}</p>
      </div>
    </div>

    <div v-if="hasDetailToggle || citations.length || showExtraAction" class="point-card-actions">
      <button
        v-if="hasDetailToggle"
        type="button"
        class="disclosure-toggle-btn"
        data-toggle-detail
        :aria-expanded="detailOpen"
        @click="detailOpen = !detailOpen"
      >
        {{ detailOpen ? '收起' : '展开详情' }}
      </button>

      <button
        v-if="citations.length"
        type="button"
        class="disclosure-toggle-btn is-evidence"
        data-toggle-evidence
        :aria-expanded="evidenceOpen"
        @click="evidenceOpen = !evidenceOpen"
      >
        <el-icon><Document /></el-icon>
        <span>{{ evidenceOpen ? '收起依据' : `核验依据（${citations.length} 处）` }}</span>
      </button>

      <slot name="actions-extra" />
    </div>

    <div v-if="detailOpen && hasSupplementalDetail" class="finding-detail-body" data-detail-body>
      <div v-if="resolved.reasonDetail" class="detail-field" data-reason-detail>
        <span class="detail-field-label">补充说明</span>
        <p class="detail-field-text">{{ resolved.reasonDetail }}</p>
      </div>
      <div v-if="resolved.suggestionDetail" class="detail-field is-advice" data-suggestion-detail>
        <span class="detail-field-label">补充改法</span>
        <p class="detail-field-text">{{ resolved.suggestionDetail }}</p>
      </div>
      <div v-if="contractBasis" class="detail-field" data-contract-basis>
        <span class="detail-field-label">合同依据</span>
        <p class="detail-field-text">{{ contractBasis }}</p>
      </div>
    </div>

    <CitationExcerptBox
      v-if="evidenceOpen && citations.length"
      :citations="citations"
      :empty-quote-fallback="emptyQuoteFallback"
      @open-citation="handleOpenCitation"
    />

    <slot name="after" />
  </article>
</template>

<style scoped>
.result-point-card {
  padding: 13px 16px;
  border-bottom: 1px solid var(--c-soft, #edf1f4);
  display: flex;
  flex-direction: column;
  gap: 8px;
  min-width: 0;
}
.result-point-card:last-child {
  border-bottom: 0;
}
.result-point-card:hover {
  background: #fafcfe;
}
.point-locator-title {
  font-size: 12.5px;
  font-weight: 520;
  line-height: 1.4;
  min-width: 0;
  overflow-wrap: anywhere;
  word-break: break-word;
}
.point-card-body {
  display: flex;
  flex-direction: column;
  gap: 6px;
  min-width: 0;
}
.point-card-body p {
  margin: 0;
}
</style>
