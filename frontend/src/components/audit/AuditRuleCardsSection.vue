<script setup lang="ts">
import { ref } from 'vue'
import {
  Aim, ArrowRight, CircleCheck, CircleClose, CollectionTag,
  Delete, Lock, Plus, RefreshRight, Warning,
} from '@element-plus/icons-vue'
import OptionalRulePicker from '@/components/OptionalRulePicker.vue'
import PagedRows from '@/components/PagedRows.vue'
import type { RulePointItem, RuleVersionItem, TagItem } from '@/api/types'
import { isInternalRuleCode } from '@/utils/format'
import type { OptionalGroup } from '@/utils/optionalRules'
import {
  type AuditRuleTagCard,
  currentCardVersionName,
  formatConfidencePct,
  formatVersionOptionLabel,
  isHighSeverity,
  selectableCardVersions,
  severityLabel,
  versionStatusVisual,
} from '@/composables/useAuditRuleSelection'

const props = withDefaults(
  defineProps<{
    variant: 'execute' | 'reaudit'
    optionalGroups: OptionalGroup[]
    tags: TagItem[]
    globalPoints: RulePointItem[]
    cards: AuditRuleTagCard[]
    addableTags?: TagItem[]
    pickerKey?: string | number
    disabled?: boolean
    addingTag?: boolean
    missingContract?: boolean
    conflictPointIds?: string[]
    conflictVersionIds?: string[]
    uncoveredCount?: number
    showGlobalList: boolean
    parentVersionMap?: Map<string, { versionId: string; versionName: string }>
    showParentComparison?: boolean
  }>(),
  {
    addableTags: () => [],
    pickerKey: 'picker',
    disabled: false,
    addingTag: false,
    missingContract: false,
    conflictPointIds: () => [],
    conflictVersionIds: () => [],
    uncoveredCount: 0,
    parentVersionMap: undefined,
    showParentComparison: false,
  },
)

const emit = defineEmits<{
  'update:showGlobalList': [value: boolean]
  changeOptions: [group: OptionalGroup, ids: string[]]
  versionChange: [card: AuditRuleTagCard, versionId: string]
  addTag: [tagId: string]
  removeTag: [tagId: string]
}>()

const inlineAddTagValue = ref('')
const toggleGlobal = () => { if (props.globalPoints.length > 0) emit('update:showGlobalList', !props.showGlobalList) }
const isPointConflicted = (p: RulePointItem) => props.conflictPointIds.includes(p.id)
const isCardConflicted = (card: AuditRuleTagCard) =>
  props.conflictVersionIds.includes(card.version_id) ||
  card.selected_custom_ids.some((id) => props.conflictPointIds.includes(id))
const cardVersions = (card: AuditRuleTagCard): RuleVersionItem[] =>
  props.variant === 'reaudit' ? selectableCardVersions(card) : card.versions
const cardParentVersion = (tagId: string) => props.parentVersionMap?.get(tagId)
const onInlineAddTag = (tagId: string) => { if (!tagId) return; emit('addTag', tagId); inlineAddTagValue.value = '' }
</script>

<template>
  <div class="audit-rule-cards-section" :class="`is-${variant}`">
    <slot name="before-picker" />

    <OptionalRulePicker
      :key="pickerKey"
      :groups="optionalGroups"
      :tags="tags"
      :disabled="disabled"
      :missing-contract="missingContract"
      :invalid-point-ids="conflictPointIds"
      :invalid-version-ids="conflictVersionIds"
      @change="(group, ids) => emit('changeOptions', group, ids)"
    />

    <slot name="after-picker" />

    <!-- Global Mandatory Baseline -->
    <div class="rule-panel" :class="{ 'mt-12': variant === 'reaudit' }">
      <div
        class="rule-panel-head"
        :class="{ 'is-collapsible': globalPoints.length > 0 }"
        :role="globalPoints.length > 0 ? 'button' : undefined"
        :tabindex="globalPoints.length > 0 ? 0 : undefined"
        :aria-expanded="globalPoints.length > 0 ? showGlobalList : undefined"
        @click="toggleGlobal"
        @keydown.enter.prevent="toggleGlobal"
        @keydown.space.prevent="toggleGlobal"
      >
        <div class="rule-panel-title">
          <el-icon v-if="globalPoints.length > 0" class="row-chevron" :class="{ 'is-open': showGlobalList }">
            <ArrowRight />
          </el-icon>
          <el-icon class="panel-lead-icon"><Lock /></el-icon>
          <span>通用必审规则</span>
          <span class="mono-text tabular-nums count-pill">{{ globalPoints.length }} 项</span>
          <span v-if="variant === 'reaudit'" class="muted-note">始终执行</span>
        </div>
        <span v-if="globalPoints.length > 0" class="row-toggle-hint">
          {{ showGlobalList ? '收起明细' : '展开明细' }}
        </span>
      </div>

      <div v-if="variant === 'execute' && globalPoints.length === 0" class="panel-empty-inline">
        暂无全局强制审核点
      </div>
      <div v-else-if="showGlobalList" class="point-table">
        <PagedRows :items="globalPoints" v-slot="{ rows: pageRows }">
          <div
            v-for="p in pageRows"
            :key="p.id"
            class="point-row"
            :class="{
              'is-needs-contract': variant === 'execute' && missingContract && p.requires_contract_basis,
              'is-conflicted': variant === 'execute' && isPointConflicted(p),
            }"
          >
            <span v-if="variant === 'reaudit' || !isInternalRuleCode(p.code)" class="mono-text tabular-nums point-code">
              {{ p.code }}
            </span>
            <span class="point-title">{{ p.title }}</span>
            <span class="point-meta-text" :class="{ 'is-high-sev': isHighSeverity(p.severity) }">
              必审 · {{ severityLabel(p.severity)
              }}{{ variant === 'execute' && !isInternalRuleCode(p.category) ? ` · ${p.category}` : '' }}
            </span>
            <span v-if="variant === 'execute' && missingContract && p.requires_contract_basis" class="swiss-chip is-missing">
              <el-icon><Warning /></el-icon><span>缺合同依据</span>
            </span>
            <span v-if="variant === 'execute' && isPointConflicted(p)" class="swiss-chip is-fail">
              <el-icon><CircleClose /></el-icon><span>已失效</span>
            </span>
          </div>
        </PagedRows>
        <div v-if="variant === 'reaudit' && !globalPoints.length" class="panel-empty-inline">暂无通用必审规则</div>
      </div>
    </div>

    <!-- Component Tag Cards (Unified Card Renderer) -->
    <div :class="variant === 'execute' ? 'rule-panel mt-14' : 'mt-12'">
      <div v-if="variant === 'execute'" class="rule-panel-head">
        <div class="rule-panel-title">
          <el-icon class="panel-lead-icon"><CollectionTag /></el-icon>
          <span>可选专项与版本</span>
          <span class="mono-text tabular-nums count-pill">{{ cards.length }} 组</span>
        </div>
        <el-select
          v-model="inlineAddTagValue"
          filterable
          placeholder="手动添加专项标签"
          size="small"
          style="width: 230px"
          :loading="addingTag"
          :disabled="addingTag || addableTags.length === 0"
          @change="onInlineAddTag"
        >
          <el-option v-for="t in addableTags" :key="t.id" :label="t.name" :value="t.id" />
        </el-select>
      </div>

      <div v-if="cards.length === 0" :class="variant === 'execute' ? 'panel-empty-inline' : 'empty-tags-note'">
        <el-icon v-if="variant === 'reaudit'"><CollectionTag /></el-icon>
        <span>
          {{
            variant === 'reaudit'
              ? '未选专项，当前仅应用通用规则。可在右上角添加专项，也可在上方浏览其他专项并勾选规则。'
              : uncoveredCount > 0
                ? '没有匹配到已发布的专项规则，可手动补充。'
                : '未匹配到专项组件标签，本次将按通用规则审核，也可在右上角手动添加组件标签。'
          }}
        </span>
      </div>

      <div v-else :class="variant === 'execute' ? 'tag-card-grid' : 'tag-cards'">
        <PagedRows :items="cards" v-slot="{ rows: pageRows }">
          <div
            v-for="card in pageRows"
            :key="card.tag_id"
            v-loading="card.loading"
            class="tag-card"
            :class="{ 'is-conflicted': variant === 'execute' && isCardConflicted(card) }"
          >
            <div class="tag-card-head">
              <div class="tag-card-title-wrap">
                <span class="tag-card-name">{{ card.tag_name }}</span>
                <template v-if="variant === 'execute'">
                  <span class="swiss-chip is-pass">
                    <el-icon><Aim v-if="card.confidence != null" /><CircleCheck v-else /></el-icon>
                    <span v-if="card.confidence != null">
                      匹配度 <b class="mono-text tabular-nums">{{ formatConfidencePct(card.confidence) }}</b>
                    </span>
                    <span v-else>{{ card.manual ? '手动或补件带入' : '已匹配' }}</span>
                  </span>
                  <span v-if="conflictVersionIds.includes(card.version_id)" class="swiss-chip is-fail">
                    <el-icon><CircleClose /></el-icon><span>版本已失效</span>
                  </span>
                </template>
                <template v-else-if="showParentComparison">
                  <span
                    v-if="cardParentVersion(card.tag_id) && card.version_id && cardParentVersion(card.tag_id)?.versionId !== card.version_id"
                    class="swiss-chip is-brand"
                  >
                    <el-icon><RefreshRight /></el-icon><span>版本已切换</span>
                  </span>
                  <span v-else-if="cardParentVersion(card.tag_id)" class="muted-note">沿用原版本</span>
                  <span v-else class="swiss-chip is-pass"><el-icon><Plus /></el-icon><span>新增标签</span></span>
                </template>
                <span v-else-if="card.hint" class="muted-note tabular-nums">{{ card.hint }}</span>
              </div>
              <el-button
                link
                type="danger"
                :icon="Delete"
                :disabled="variant === 'reaudit' && disabled"
                @click="emit('removeTag', card.tag_id)"
              >
                移除
              </el-button>
            </div>

            <div v-if="variant === 'execute' && card.match_reasons?.length" class="reason-line">
              命中依据：{{ card.match_reasons.join('；') }}
            </div>

            <div v-if="variant === 'reaudit' && showParentComparison" class="version-compare-strip">
              <span class="compare-item">
                原版本：<b class="mono-text">{{ cardParentVersion(card.tag_id)?.versionName ?? '未启用' }}</b>
              </span>
              <span class="compare-sep mono-text" aria-hidden="true">-&gt;</span>
              <span class="compare-item is-target">
                本次版本：<b class="mono-text">{{ currentCardVersionName(card) }}</b>
              </span>
            </div>

            <div class="version-bar">
              <span class="field-label">规则版本</span>
              <span v-if="variant === 'execute'" class="muted-note">
                已选 {{ card.selected_custom_ids.length }} / {{ card.custom_points.length }} 项
              </span>
              <el-select
                :model-value="card.version_id"
                :placeholder="variant === 'reaudit' ? '请选择规则版本' : undefined"
                size="small"
                style="flex: 1"
                :disabled="variant === 'reaudit' ? disabled : card.loading"
                @change="(v: string) => emit('versionChange', card, v)"
              >
                <el-option
                  v-for="v in cardVersions(card)"
                  :key="v.id"
                  :label="variant === 'reaudit' ? formatVersionOptionLabel(v) : v.name"
                  :value="v.id"
                >
                  <div class="version-opt-row">
                    <span>{{ v.name }}{{ v.is_latest ? '（最新）' : '' }}</span>
                    <span class="swiss-chip" :class="versionStatusVisual(v.status).cls">
                      <el-icon><component :is="versionStatusVisual(v.status).icon" /></el-icon>
                      <span>{{ versionStatusVisual(v.status).label }}</span>
                    </span>
                  </div>
                </el-option>
              </el-select>
              <span v-if="variant === 'reaudit' && !cardVersions(card).length" class="swiss-chip is-missing">
                <el-icon><Warning /></el-icon><span>无可用版本</span>
              </span>
            </div>

            <div v-if="variant === 'reaudit' && card.version_id && !card.loading" class="muted-note">
              该专项已勾选 <b class="mono-text tabular-nums">{{ card.selected_custom_ids.length }}</b> /
              <b class="mono-text tabular-nums">{{ card.custom_points.length }}</b> 项
              <span v-if="!card.selected_custom_ids.length"> · 本次不执行该专项</span>
            </div>
          </div>
        </PagedRows>
      </div>
    </div>
  </div>
</template>

<style scoped>
.mt-12 { margin-top: 12px; }
.mt-14 { margin-top: 14px; }
.swiss-chip { display: inline-flex; align-items: center; gap: 4px; padding: 2px 7px; border-radius: 3px; font-size: 12px; line-height: 1.4; font-weight: 500; border: 1px solid var(--border-light); background: var(--bg-subtle); color: var(--text-secondary); white-space: nowrap; flex-shrink: 0; }
.swiss-chip.is-pass { color: var(--status-pass); background: var(--status-pass-bg); border-color: var(--status-pass-bd, #B6DFC7); }
.swiss-chip.is-fail { color: var(--status-fail); background: var(--status-fail-bg); border-color: var(--status-fail-bd, #F0C0BD); }
.swiss-chip.is-missing { color: var(--status-missing); background: var(--status-missing-bg); border-color: var(--status-missing-bd, #EBD1A7); }
.swiss-chip.is-incomplete { color: var(--status-incomplete); background: var(--status-incomplete-bg); border-color: var(--status-incomplete-bd, #CBD2DC); }
.swiss-chip.is-brand { color: var(--brand-primary); background: var(--brand-primary-soft, #EBF0FA); border-color: var(--brand-primary-border, #BAC8E8); }
.rule-panel { border: 1px solid var(--border-light); border-radius: 4px; background: var(--bg-surface); overflow: hidden; }
.rule-panel-head { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 9px 14px; background: var(--bg-subtle); flex-wrap: wrap; }
.rule-panel-head.is-collapsible { cursor: pointer; user-select: none; -webkit-tap-highlight-color: transparent; transition: background-color 0.14s ease; }
.rule-panel-head.is-collapsible:focus:not(:focus-visible) { outline: none; }
.rule-panel-head.is-collapsible:focus-visible { outline: 2px solid var(--brand-primary); outline-offset: -2px; }
.rule-panel-head.is-collapsible:hover { background: var(--brand-primary-soft, #EBF0FA); }
.rule-panel-head.is-collapsible:hover .row-chevron { color: var(--brand-primary); }
.row-chevron { font-size: 13px; color: var(--text-muted); transition: transform 0.16s cubic-bezier(0.22, 1, 0.36, 1); flex-shrink: 0; }
.row-chevron.is-open { transform: rotate(90deg); color: var(--text-primary); }
.row-toggle-hint { font-size: 12px; color: var(--brand-primary); font-weight: 500; }
.rule-panel-title { display: flex; align-items: center; gap: 8px; font-size: 13.5px; font-weight: 600; color: var(--text-primary); }
.panel-lead-icon { color: var(--text-secondary); }
.count-pill { padding: 0 6px; border-radius: 3px; background: var(--bg-surface); border: 1px solid var(--border-light); font-size: 12px; font-weight: 500; color: var(--text-secondary); }
.muted-note { font-size: 12px; font-weight: 400; color: var(--text-muted); }
.panel-empty-inline { padding: 14px; font-size: 13px; color: var(--text-muted); border-top: 1px solid var(--border-light); }
.point-table { border-top: 1px solid var(--border-light); display: flex; flex-direction: column; }
.point-row { display: flex; align-items: center; gap: 8px; padding: 7px 14px; font-size: 13px; color: var(--text-primary); background: var(--bg-surface); flex-wrap: wrap; }
.point-row + .point-row { border-top: 1px solid var(--border-light); }
.point-row.is-needs-contract { background: var(--status-missing-bg); }
.point-row.is-conflicted { background: var(--status-fail-bg); border-left: 3px solid var(--status-fail); }
.point-code { color: var(--text-secondary); font-weight: 500; }
.point-title { flex: 1; min-width: 140px; color: var(--text-primary); }
.point-meta-text { font-size: 12px; color: var(--text-muted); white-space: nowrap; }
.point-meta-text.is-high-sev { color: var(--status-mandatory); font-weight: 500; }
.empty-tags-note { display: flex; align-items: center; gap: 8px; padding: 10px 14px; font-size: 12.5px; color: var(--text-muted); background: var(--bg-subtle); border: 1px solid var(--border-light); border-radius: 4px; }
.tag-card-grid { border-top: 1px solid var(--border-light); display: grid; grid-template-columns: minmax(0, 1fr); gap: 14px; padding: 14px; }
.tag-cards { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 14px; }
.tag-card { border: 1px solid var(--border-light); border-radius: 4px; background: var(--bg-surface); padding: 14px; display: flex; flex-direction: column; gap: 9px; }
.tag-card.is-conflicted { border-color: var(--status-fail); border-left-width: 3px; }
.tag-card-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.tag-card-title-wrap { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.tag-card-name { font-size: 14px; font-weight: 600; color: var(--text-primary); }
.reason-line { font-size: 12px; color: var(--text-muted); line-height: 1.45; }
.version-compare-strip { display: flex; align-items: center; gap: 8px; padding: 6px 10px; font-size: 12px; color: var(--text-muted); background: var(--bg-subtle); border: 1px solid var(--border-light); border-radius: 4px; flex-wrap: wrap; }
.compare-item b { font-weight: 500; color: var(--text-secondary); }
.compare-item.is-target b { color: var(--brand-primary); font-weight: 600; }
.compare-sep { color: var(--text-muted); }
.version-bar { display: flex; align-items: center; gap: 8px; }
.field-label { font-size: 12.5px; color: var(--text-secondary); white-space: nowrap; }
.version-opt-row { display: flex; align-items: center; justify-content: space-between; gap: 10px; width: 100%; }
@media (prefers-reduced-motion: reduce) { .row-chevron, .rule-panel-head.is-collapsible { transition: none; } }
@media (forced-colors: active) { .swiss-chip { border-color: CanvasText; } }
@media (max-width: 1024px) { .tag-cards { grid-template-columns: 1fr; } }
</style>
