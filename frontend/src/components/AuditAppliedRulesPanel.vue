<script setup lang="ts">
import { computed, ref, watch, type Component } from 'vue'
import {
  ArrowDown,
  ArrowRight,
  CircleCheckFilled,
  CircleCloseFilled,
  Clock,
  Close,
  Loading,
  QuestionFilled,
  RemoveFilled,
  Search,
  WarningFilled,
} from '@element-plus/icons-vue'
import type { AuditDetailResponse, AuditPointRunPhase, AuditPointRunState } from '@/api/types'
import { VERDICT_META, VERSION_STATUS_META } from '@/utils/format'
import {
  buildAppliedRulesSnapshot,
  formatCheckMethodLabel,
  type AppliedRuleGroup,
  type AppliedRuleGroupKind,
  type AppliedRuleItem,
} from '@/utils/auditRules'
import { resolvePointRunStates } from '@/utils/liveAuditStream'
import { DEFAULT_LIST_PAGE_SIZE, useListPage } from '@/utils/listPagination'
import ListPagination from '@/components/ListPagination.vue'

type GroupFilterValue = 'all' | AppliedRuleGroupKind

interface VisibleRuleGroup extends AppliedRuleGroup {
  filteredTotal: number
  visibleItems: AppliedRuleItem[]
}

const DEFAULT_EXPAND_MAX = 20

const props = defineProps<{
  report: AuditDetailResponse
  isLive?: boolean
  pointStates?: AuditPointRunState[] | null
  progressVersion?: number | null
}>()

const emit = defineEmits<{
  (e: 'inspect-result', payload: { pointId: string; code: string; title: string }): void
}>()

const snapshot = computed(() => buildAppliedRulesSnapshot(props.report))
const runStateByPointId = computed(() =>
  resolvePointRunStates(props.pointStates, props.report?.point_states, {
    progressVersion: props.progressVersion,
    detailVersion: props.report?.results_version,
  }),
)

const activeCheckingCount = computed(() =>
  snapshot.value.items.filter((item) => {
    if (item.rerunTag === 'inherited') return false
    if (item.verdict && item.verdict !== 'incomplete' && !item.synthesisIncomplete) return false
    const st = runStateByPointId.value.get(item.pointId)
    return st === 'checking' || st === 'synthesizing'
  }).length,
)

const failedRunCount = computed(() =>
  snapshot.value.items.filter((item) => {
    if (item.rerunTag === 'inherited') return false
    if (item.verdict && item.verdict !== 'incomplete' && !item.synthesisIncomplete) return false
    return runStateByPointId.value.get(item.pointId) === 'failed'
  }).length,
)

const shouldExpandByDefault = (totalPoints: number): boolean =>
  totalPoints > 0 && totalPoints <= DEFAULT_EXPAND_MAX

const expanded = ref(shouldExpandByDefault(snapshot.value.totalPoints))
const userToggled = ref(false)
const groupFilter = ref<GroupFilterValue>('all')
const reviewGroupFilter = ref('')
const searchQuery = ref('')
const expandedStandards = ref<Record<string, boolean>>({})

watch(
  [() => props.report?.id, () => props.report?.combined],
  () => {
    userToggled.value = false
    expanded.value = shouldExpandByDefault(snapshot.value.totalPoints)
    groupFilter.value = 'all'
    reviewGroupFilter.value = ''
    searchQuery.value = ''
    expandedStandards.value = {}
  },
)

watch(
  () => snapshot.value.totalPoints,
  (nextTotal) => {
    if (!userToggled.value) {
      expanded.value = shouldExpandByDefault(nextTotal)
    }
  },
)

watch(
  () => [
    snapshot.value.globalCount,
    snapshot.value.specialtyCount,
    snapshot.value.contractCount,
    snapshot.value.unrecordedCount,
    snapshot.value.reviewGroups,
  ],
  () => {
    if (groupFilter.value === 'global' && snapshot.value.globalCount === 0) {
      groupFilter.value = 'all'
    } else if (groupFilter.value === 'specialty' && snapshot.value.specialtyCount === 0) {
      groupFilter.value = 'all'
    } else if (groupFilter.value === 'contract' && snapshot.value.contractCount === 0) {
      groupFilter.value = 'all'
    } else if (groupFilter.value === 'unrecorded' && snapshot.value.unrecordedCount === 0) {
      groupFilter.value = 'all'
    }
    if (reviewGroupFilter.value && !snapshot.value.reviewGroups.includes(reviewGroupFilter.value)) {
      reviewGroupFilter.value = ''
    }
  },
)

function togglePanel(): void {
  userToggled.value = true
  expanded.value = !expanded.value
}

function isStandardExpanded(uid: string): boolean {
  return Boolean(expandedStandards.value[uid])
}

function toggleStandard(uid: string): void {
  expandedStandards.value[uid] = !expandedStandards.value[uid]
}

function resetFilters(): void {
  groupFilter.value = 'all'
  reviewGroupFilter.value = ''
  searchQuery.value = ''
}

const hasAnyRerunTag = computed(() =>
  snapshot.value.items.some((item) => item.rerunTag === 'rerun' || item.rerunTag === 'inherited'),
)

const groupByKey = computed(() => new Map(snapshot.value.groups.map((g) => [g.key, g])))

const filteredItems = computed<AppliedRuleItem[]>(() => {
  const kind = groupFilter.value
  const rg = reviewGroupFilter.value
  const term = searchQuery.value.trim().toLowerCase()
  return snapshot.value.items.filter((item) => {
    if (kind !== 'all' && item.groupKind !== kind) return false
    if (rg && item.reviewGroup !== rg) return false
    if (term && !item.searchText.includes(term)) return false
    return true
  })
})

const filteredCountByGroup = computed(() => {
  const counts = new Map<string, number>()
  for (const item of filteredItems.value) {
    counts.set(item.groupKey, (counts.get(item.groupKey) ?? 0) + 1)
  }
  return counts
})

const page = useListPage(
  () => filteredItems.value,
  [groupFilter, reviewGroupFilter, searchQuery, () => props.report?.id, () => props.report?.combined],
)

const visibleGroups = computed<VisibleRuleGroup[]>(() => {
  const grouped = new Map<string, AppliedRuleItem[]>()
  const order: string[] = []
  for (const item of page.rows) {
    let list = grouped.get(item.groupKey)
    if (!list) {
      list = []
      grouped.set(item.groupKey, list)
      order.push(item.groupKey)
    }
    list.push(item)
  }
  const result: VisibleRuleGroup[] = []
  for (const key of order) {
    const base = groupByKey.value.get(key)
    const items = grouped.get(key) ?? []
    if (!base || items.length === 0) continue
    result.push({
      ...base,
      filteredTotal: filteredCountByGroup.value.get(key) ?? items.length,
      visibleItems: items,
    })
  }
  return result
})

function groupKindLabel(kind: AppliedRuleGroupKind): string {
  switch (kind) {
    case 'global':
      return '通用'
    case 'contract':
      return '项目合同'
    case 'specialty':
      return '专项'
    case 'unrecorded':
    default:
      return '未记录版本'
  }
}

function versionStatusLabel(status: string): string {
  if (!status) return ''
  return VERSION_STATUS_META[status]?.label ?? ''
}

function itemRunState(item: AppliedRuleItem): AuditPointRunPhase | '' {
  if (item.rerunTag === 'inherited') return ''
  const fromStream = item.pointId ? runStateByPointId.value.get(item.pointId) : undefined
  if (fromStream) return fromStream
  if (item.verdict && item.verdict !== 'incomplete' && !item.synthesisIncomplete) return 'completed'
  return ''
}

function verdictBadgeMeta(
  item: AppliedRuleItem,
  runState?: AuditPointRunPhase | '',
): {
  label: string
  cls: string
  icon: Component
  spin?: boolean
} {
  const verdict = item.verdict
  const unsettledLocalDiag = Boolean(
    item.synthesisIncomplete &&
      (runState === 'queued' || runState === 'checking' || runState === 'synthesizing' || runState === 'failed'),
  )
  if (!verdict || (verdict === 'incomplete' && runState === 'failed') || (props.isLive && unsettledLocalDiag)) {
    if (runState === 'queued') {
      return {
        label: '排队中',
        cls: 'is-neutral',
        icon: Clock,
      }
    }
    if (runState === 'checking') {
      return {
        label: '核验中',
        cls: 'is-brand',
        icon: Loading,
        spin: true,
      }
    }
    if (runState === 'synthesizing') {
      return {
        label: '综合中',
        cls: 'is-brand',
        icon: Loading,
        spin: true,
      }
    }
    if (runState === 'failed') {
      return {
        label: '待续跑',
        cls: 'is-fail',
        icon: WarningFilled,
      }
    }
    return {
      label: '尚未核定',
      cls: 'is-neutral',
      icon: Clock,
    }
  }
  switch (verdict) {
    case 'pass':
      return {
        label: VERDICT_META.pass?.label ?? '通过',
        cls: 'is-pass',
        icon: CircleCheckFilled,
      }
    case 'fail':
      return {
        label: VERDICT_META.fail?.label ?? '不符',
        cls: 'is-fail',
        icon: CircleCloseFilled,
      }
    case 'missing':
      return {
        label: VERDICT_META.missing?.label ?? '缺项',
        cls: 'is-missing',
        icon: WarningFilled,
      }
    case 'doubt':
      return {
        label: VERDICT_META.doubt?.label ?? '待核对',
        cls: 'is-doubt',
        icon: QuestionFilled,
      }
    case 'not_applicable':
      return {
        label: VERDICT_META.not_applicable?.label ?? '不适用',
        cls: 'is-neutral',
        icon: RemoveFilled,
      }
    case 'incomplete':
    default:
      return {
        label: VERDICT_META.incomplete?.label ?? '未完成',
        cls: 'is-incomplete',
        icon: Clock,
      }
  }
}

function onInspectResult(item: AppliedRuleItem): void {
  emit('inspect-result', {
    pointId: item.pointId,
    code: item.code || item.rawCode,
    title: item.title,
  })
}
</script>

<template>
  <section
    class="applied-rules-panel"
    data-applied-rules-panel
    :data-source-mode="snapshot.sourceMode"
    aria-label="本次审核规则"
  >
    <!-- Header -->
    <header class="panel-header" data-applied-rules-header>
      <div class="header-main">
        <div class="title-line">
          <h3 class="panel-title">本次审核规则</h3>
          <div class="summary-stats tabular-nums" data-applied-rules-summary>
            <span class="summary-total">共 {{ snapshot.totalPoints }} 条</span>
            <span v-if="snapshot.globalCount > 0" class="summary-metric is-global">
              通用 {{ snapshot.globalCount }} 条
            </span>
            <span v-if="snapshot.specialtyGroupCount > 0" class="summary-metric is-specialty">
              专项 {{ snapshot.specialtyGroupCount }} 组 · {{ snapshot.specialtyCount }} 条
            </span>
            <span v-if="snapshot.contractCount" class="summary-metric is-contract">
              项目合同 {{ snapshot.contractCount }} 条
            </span>
            <span v-if="snapshot.unrecordedCount > 0" class="summary-metric is-unrecorded">
              未记录版本 {{ snapshot.unrecordedCount }} 条
            </span>
            <span v-if="snapshot.pendingVerdictCount > 0" class="summary-metric is-pending">
              尚未核定 {{ snapshot.pendingVerdictCount }} 条
            </span>
            <span
              v-if="isLive && activeCheckingCount > 0"
              class="summary-metric is-live-active"
              data-applied-rules-live-active
            >
              核验中 {{ activeCheckingCount }} 条
            </span>
            <span
              v-if="failedRunCount > 0"
              class="summary-metric is-live-failed"
              data-applied-rules-live-failed
            >
              待续跑 {{ failedRunCount }} 条
            </span>
            <span v-if="snapshot.isPartialRerun" class="summary-flag is-rerun">
              局部重跑
            </span>
            <span v-else-if="snapshot.isCombined && hasAnyRerunTag" class="summary-flag is-combined">
              完整合并视图
            </span>
            <span v-if="snapshot.isResultsFallback" class="summary-flag is-fallback">
              仅存审核结果
            </span>
          </div>
        </div>

        <!-- Compact Group Overview Chips (Always Visible, Especially Helpful When Collapsed) -->
        <div v-if="snapshot.groups.length > 0" class="header-group-chips">
          <span
            v-for="grp in snapshot.groups"
            :key="grp.key"
            class="header-group-chip"
            :class="`is-${grp.kind}`"
          >
            <span class="chip-kind">{{ groupKindLabel(grp.kind) }}</span>
            <span class="chip-label">{{ grp.label }}</span>
            <span class="chip-count tabular-nums">{{ grp.count }} 条</span>
          </span>
        </div>
      </div>

      <div class="header-actions">
        <el-button
          v-if="snapshot.totalPoints > 0"
          size="small"
          text
          type="primary"
          data-applied-rules-toggle
          :aria-expanded="expanded"
          :icon="expanded ? ArrowDown : ArrowRight"
          @click="togglePanel"
        >
          {{ expanded ? '收起规则明细' : '展开规则明细' }}
        </el-button>
      </div>
    </header>

    <!-- Context / Fallback Notices -->
    <div
      v-if="
        snapshot.isPartialRerun ||
        (snapshot.isCombined && hasAnyRerunTag) ||
        snapshot.isResultsFallback ||
        snapshot.hasUnrecordedVersions ||
        (isLive && snapshot.pendingVerdictCount > 0)
      "
      class="panel-notices"
    >
      <p v-if="snapshot.isPartialRerun" class="notice-line is-info">
        本次重跑了 {{ snapshot.totalPoints }} 条规则。切换到完整视图可查看沿用的规则。
      </p>
      <p v-else-if="snapshot.isCombined && hasAnyRerunTag" class="notice-line is-info">
        当前为完整合并视图，已逐条标注「本次重跑」与「沿用快照」来源。
      </p>
      <p v-if="snapshot.isResultsFallback" class="notice-line is-warning">
        旧记录仅保留审核结果。以下列出可确认的规则，版本和标准可能不完整。
      </p>
      <p v-else-if="snapshot.hasUnrecordedVersions" class="notice-line is-warning">
        有 {{ snapshot.unrecordedCount }} 条规则缺少版本信息，已归入「未记录规则版本」。
      </p>
      <p v-if="isLive && snapshot.pendingVerdictCount > 0" class="notice-line is-info">
        审核进行中，尚未出结论的规则显示为「尚未核定」。
      </p>
    </div>

    <!-- Empty Snapshot State -->
    <div v-if="snapshot.sourceMode === 'empty'" class="empty-snapshot">
      <p class="empty-snapshot-text">本次报告未记录审核规则明细。</p>
      <div v-if="snapshot.versionSummaries.length > 0" class="empty-version-list">
        <span class="empty-version-label">已记录规则版本摘要：</span>
        <span
          v-for="(vs, idx) in snapshot.versionSummaries"
          :key="vs.versionId || idx"
          class="header-group-chip"
          :class="`is-${vs.kind}`"
        >
          <span class="chip-kind">{{ groupKindLabel(vs.kind) }}</span>
          <span class="chip-label">{{ vs.label }}</span>
          <span class="chip-count tabular-nums">0 条</span>
        </span>
      </div>
    </div>

    <!-- Expanded Body -->
    <div v-if="expanded && snapshot.totalPoints > 0" class="panel-body">
      <!-- Filter & Search Toolbar -->
      <div class="rules-toolbar" data-applied-rules-toolbar>
        <div class="group-filters" role="group" aria-label="按规则分组筛选">
          <button
            type="button"
            class="filter-tab"
            :class="{ 'is-active': groupFilter === 'all' }"
            data-rules-group-filter="all"
            :aria-pressed="groupFilter === 'all'"
            @click="groupFilter = 'all'"
          >
            <span>全部</span>
            <span class="tab-count tabular-nums">{{ snapshot.totalPoints }}</span>
          </button>
          <button
            v-if="snapshot.globalCount > 0"
            type="button"
            class="filter-tab"
            :class="{ 'is-active': groupFilter === 'global' }"
            data-rules-group-filter="global"
            :aria-pressed="groupFilter === 'global'"
            @click="groupFilter = 'global'"
          >
            <span>通用</span>
            <span class="tab-count tabular-nums">{{ snapshot.globalCount }}</span>
          </button>
          <button
            v-if="snapshot.specialtyCount > 0"
            type="button"
            class="filter-tab"
            :class="{ 'is-active': groupFilter === 'specialty' }"
            data-rules-group-filter="specialty"
            :aria-pressed="groupFilter === 'specialty'"
            @click="groupFilter = 'specialty'"
          >
            <span>专项</span>
            <span class="tab-count tabular-nums">{{ snapshot.specialtyCount }}</span>
          </button>
          <button
            v-if="snapshot.contractCount"
            type="button"
            class="filter-tab"
            :class="{ 'is-active': groupFilter === 'contract' }"
            data-rules-group-filter="contract"
            :aria-pressed="groupFilter === 'contract'"
            @click="groupFilter = 'contract'"
          >
            <span>项目合同</span>
            <span class="tab-count tabular-nums">{{ snapshot.contractCount }}</span>
          </button>
          <button
            v-if="snapshot.unrecordedCount > 0"
            type="button"
            class="filter-tab"
            :class="{ 'is-active': groupFilter === 'unrecorded' }"
            data-rules-group-filter="unrecorded"
            :aria-pressed="groupFilter === 'unrecorded'"
            @click="groupFilter = 'unrecorded'"
          >
            <span>未记录版本</span>
            <span class="tab-count tabular-nums">{{ snapshot.unrecordedCount }}</span>
          </button>
        </div>

        <div class="toolbar-controls">
          <select
            v-if="snapshot.reviewGroups.length > 0"
            v-model="reviewGroupFilter"
            class="review-group-select"
            data-rules-review-group-filter
            aria-label="按审核分组筛选"
          >
            <option value="">全部分组</option>
            <option v-for="rg in snapshot.reviewGroups" :key="rg" :value="rg">
              {{ rg }}
            </option>
          </select>

          <div class="search-box">
            <el-icon class="search-icon" aria-hidden="true"><Search /></el-icon>
            <input
              v-model="searchQuery"
              type="search"
              class="search-input"
              data-rules-search
              placeholder="搜索编号、名称或判定标准"
              aria-label="搜索本次审核规则"
            />
            <button
              v-if="searchQuery"
              type="button"
              class="search-clear"
              aria-label="清空搜索"
              @click="searchQuery = ''"
            >
              <el-icon aria-hidden="true"><Close /></el-icon>
            </button>
          </div>
        </div>
      </div>

      <!-- Filtered Groups -->
      <div v-if="visibleGroups.length > 0" class="groups-stack">
        <section
          v-for="group in visibleGroups"
          :key="group.key"
          class="rule-group-block"
          :class="`is-kind-${group.kind}`"
          data-applied-rule-group
          :data-group-kind="group.kind"
        >
          <div class="group-head">
            <div class="group-head-left">
              <span class="group-kind-badge" :class="`is-${group.kind}`">
                {{ groupKindLabel(group.kind) }}
              </span>
              <strong class="group-title">{{ group.label }}</strong>
              <span
                v-if="versionStatusLabel(group.status)"
                class="group-meta-pill"
              >
                {{ versionStatusLabel(group.status) }}
              </span>
              <span
                v-if="group.kind === 'specialty' && group.selectionMode === 'explicit'"
                class="group-meta-pill is-explicit"
              >
                按需选取
              </span>
            </div>
            <span class="group-count tabular-nums">
              <template v-if="group.visibleItems.length < group.filteredTotal">
                本页 {{ group.visibleItems.length }} / {{ group.filteredTotal }} 条
              </template>
              <template v-else>
                {{ group.filteredTotal }} 条
              </template>
            </span>
          </div>

          <p v-if="group.note" class="group-note">{{ group.note }}</p>

          <ul class="rule-list">
            <li
              v-for="item in group.visibleItems"
              :key="item.uid"
              class="rule-row"
              data-applied-rule-row
              :data-point-id="item.pointId"
              :data-rule-verdict="item.verdict || 'pending'"
              :data-rule-run-state="itemRunState(item) || undefined"
            >
              <div class="rule-row-main">
                <div class="rule-identity">
                  <span class="rule-code mono-text" data-rule-code>
                    {{ item.code || '—' }}
                  </span>
                  <span class="rule-title" data-rule-title>
                    {{ item.title }}
                  </span>
                  <span
                    v-if="item.category && item.category !== item.title && item.category !== group.label"
                    class="rule-category"
                  >
                    {{ item.category }}
                  </span>
                  <span
                    v-if="item.reviewGroup"
                    class="rule-category is-review-group"
                    data-rule-review-group
                  >
                    {{ item.reviewGroup }}
                  </span>
                  <span
                    v-if="item.checkMethod"
                    class="rule-category is-check-method"
                    data-rule-check-method
                    :data-check-method="item.checkMethod"
                  >
                    {{ formatCheckMethodLabel(item.checkMethod) }}
                  </span>
                  <span v-if="item.needsContract && report.contracts?.length === 0" class="rule-category needs-contract" data-rule-needs-contract>
                    缺合同依据
                  </span>
                  <span
                    v-if="item.rerunTag === 'rerun'"
                    class="rerun-tag is-rerun"
                    data-rule-rerun-tag="rerun"
                  >
                    本次重跑
                  </span>
                  <span
                    v-else-if="item.rerunTag === 'inherited'"
                    class="rerun-tag is-inherited"
                    data-rule-rerun-tag="inherited"
                  >
                    沿用快照
                  </span>
                </div>

                <div class="rule-right">
                  <span
                    class="swiss-chip verdict-badge"
                    :class="verdictBadgeMeta(item, itemRunState(item)).cls"
                    data-rule-verdict-badge
                  >
                    <el-icon aria-hidden="true" :class="{ 'is-spin': verdictBadgeMeta(item, itemRunState(item)).spin }">
                      <component :is="verdictBadgeMeta(item, itemRunState(item)).icon" />
                    </el-icon>
                    <span>{{ verdictBadgeMeta(item, itemRunState(item)).label }}</span>
                  </span>

                  <div class="rule-actions">
                    <button
                      type="button"
                      class="rule-action-btn"
                      data-toggle-standard
                      :aria-expanded="isStandardExpanded(item.uid)"
                      @click="toggleStandard(item.uid)"
                    >
                      {{ isStandardExpanded(item.uid) ? '收起标准' : '查看标准' }}
                    </button>
                    <button
                      v-if="item.hasResult"
                      type="button"
                      class="rule-action-btn is-link"
                      data-jump-rule-result
                      @click="onInspectResult(item)"
                    >
                      定位明细 ›
                    </button>
                  </div>
                </div>
              </div>

              <!-- Expandable Frozen Standard Detail -->
              <div
                v-if="isStandardExpanded(item.uid)"
                class="standard-detail"
                data-rule-standard-detail
              >
                <div class="std-field">
                  <span class="std-label">判定标准</span>
                  <p class="std-text" :class="{ 'is-empty': !item.standard }">
                    {{ item.standard || '快照未记录判定标准' }}
                  </p>
                </div>
                <div v-if="item.evidenceGuidance" class="std-field">
                  <span class="std-label">核查要点</span>
                  <p class="std-text">{{ item.evidenceGuidance }}</p>
                </div>
                <div v-if="item.contractBasis" class="std-field">
                  <span class="std-label">合同依据</span>
                  <p class="std-text">{{ item.contractBasis }}</p>
                </div>
              </div>
            </li>
          </ul>
        </section>
      </div>

      <!-- Empty Filter State -->
      <div v-else class="empty-filter">
        <span>没有符合筛选条件的规则</span>
        <button type="button" class="rule-action-btn is-link" @click="resetFilters">
          重置筛选
        </button>
      </div>

      <!-- Pagination for Long Lists -->
      <ListPagination
        v-if="filteredItems.length > DEFAULT_LIST_PAGE_SIZE"
        v-model:page="page.page"
        v-model:size="page.size"
        :total="page.total"
      />
    </div>
  </section>
</template>

<style scoped>
.applied-rules-panel {
  border: 1px solid var(--border-light);
  border-left: 3px solid var(--brand-primary);
  border-radius: var(--radius-md);
  background: var(--bg-surface);
  box-shadow: var(--shadow-sm);
  padding: 12px 16px;
  color: var(--text-primary);
  font-size: 13px;
  min-width: 0;
}

.panel-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 10px 14px;
  flex-wrap: wrap;
}

.header-main {
  display: flex;
  flex-direction: column;
  gap: 8px;
  min-width: 0;
  flex: 1 1 560px;
}

.title-line {
  display: flex;
  align-items: center;
  gap: 8px 12px;
  flex-wrap: wrap;
  min-width: 0;
}

.panel-title {
  margin: 0;
  font-size: 14px;
  font-weight: 600;
  color: var(--text-primary);
  line-height: 1.4;
  white-space: nowrap;
}

.summary-stats {
  display: flex;
  align-items: center;
  gap: 6px 10px;
  flex-wrap: wrap;
  font-size: 12.5px;
  color: var(--text-secondary);
}

.summary-total {
  font-weight: 600;
  color: var(--text-primary);
}

.summary-metric {
  display: inline-flex;
  align-items: center;
  padding: 1px 7px;
  border-radius: var(--radius-sm);
  border: 1px solid var(--border-light);
  background: var(--bg-subtle);
  font-size: 12px;
  font-weight: 500;
}

.summary-metric.is-contract,
.summary-metric.is-global {
  color: var(--brand-primary);
  background: var(--brand-primary-soft);
  border-color: var(--brand-primary-border);
}

.summary-metric.is-specialty {
  color: var(--status-doubt);
  background: var(--status-doubt-bg);
  border-color: var(--status-doubt-bd);
}

.summary-metric.is-unrecorded {
  color: var(--status-missing);
  background: var(--status-missing-bg);
  border-color: var(--status-missing-bd);
}

.summary-metric.is-pending {
  color: var(--status-incomplete);
  background: var(--status-incomplete-bg);
  border-color: var(--status-incomplete-bd);
}

.summary-flag {
  display: inline-flex;
  align-items: center;
  padding: 1px 7px;
  border-radius: var(--radius-sm);
  font-size: 11.5px;
  font-weight: 600;
  border: 1px solid var(--border-light);
  background: var(--bg-subtle);
  color: var(--text-secondary);
}

.summary-flag.is-rerun,
.summary-flag.is-combined {
  color: var(--brand-primary);
  background: var(--brand-primary-soft);
  border-color: var(--brand-primary-border);
}

.summary-flag.is-fallback {
  color: var(--status-missing);
  background: var(--status-missing-bg);
  border-color: var(--status-missing-bd);
}

.header-group-chips {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
  min-width: 0;
}

.header-group-chip {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 8px;
  border-radius: var(--radius-sm);
  border: 1px solid var(--border-light);
  background: var(--bg-subtle);
  font-size: 12px;
  color: var(--text-secondary);
  max-width: 100%;
  min-width: 0;
}

.header-group-chip.is-contract,
.header-group-chip.is-global {
  background: var(--brand-primary-soft);
  border-color: var(--brand-primary-border);
}

.header-group-chip.is-specialty {
  background: var(--status-doubt-bg);
  border-color: var(--status-doubt-bd);
}

.header-group-chip.is-unrecorded {
  background: var(--status-missing-bg);
  border-color: var(--status-missing-bd);
}

.chip-kind {
  font-weight: 600;
  white-space: nowrap;
}

.header-group-chip.is-global .chip-kind {
  color: var(--brand-primary);
}

.header-group-chip.is-specialty .chip-kind {
  color: var(--status-doubt);
}

.header-group-chip.is-unrecorded .chip-kind {
  color: var(--status-missing);
}

.chip-label {
  color: var(--text-primary);
  overflow-wrap: anywhere;
}

.chip-count {
  color: var(--text-muted);
  white-space: nowrap;
}

.header-actions {
  display: flex;
  align-items: center;
  flex-shrink: 0;
}

.panel-notices {
  margin-top: 8px;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.notice-line {
  margin: 0;
  padding: 6px 10px;
  border-radius: var(--radius-sm);
  font-size: 12px;
  line-height: 1.5;
  overflow-wrap: anywhere;
}

.notice-line.is-info {
  background: var(--bg-subtle);
  border: 1px solid var(--border-light);
  color: var(--text-secondary);
}

.notice-line.is-warning {
  background: var(--status-missing-bg);
  border: 1px solid var(--status-missing-bd);
  color: var(--status-missing);
}

.empty-snapshot {
  margin-top: 10px;
  padding: 10px 12px;
  border-radius: var(--radius-sm);
  border: 1px dashed var(--border-strong);
  background: var(--bg-subtle);
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.empty-snapshot-text {
  margin: 0;
  font-size: 12.5px;
  color: var(--text-muted);
}

.empty-version-list {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

.empty-version-label {
  font-size: 12px;
  color: var(--text-secondary);
}

.panel-body {
  margin-top: 12px;
  padding-top: 10px;
  border-top: 1px solid var(--border-light);
  display: flex;
  flex-direction: column;
  gap: 10px;
  min-width: 0;
}

.rules-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px 12px;
  flex-wrap: wrap;
}

.group-filters {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

.filter-tab {
  appearance: none;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 4px 10px;
  border-radius: var(--radius-sm);
  border: 1px solid var(--border-light);
  background: var(--bg-surface);
  color: var(--text-secondary);
  font: inherit;
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  line-height: 1.4;
  white-space: nowrap;
  transition: background-color 0.14s ease, border-color 0.14s ease, color 0.14s ease;
}

.filter-tab:hover {
  background: var(--bg-subtle);
  border-color: var(--border-strong);
  color: var(--text-primary);
}

.filter-tab.is-active {
  background: var(--brand-primary-soft);
  border-color: var(--brand-primary);
  color: var(--brand-primary);
  font-weight: 600;
}

.tab-count {
  font-size: 11.5px;
  opacity: 0.85;
}

.toolbar-controls {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  max-width: 100%;
  min-width: 0;
}

.review-group-select {
  height: 28px;
  min-width: 112px;
  max-width: 180px;
  padding: 0 8px;
  border: 1px solid var(--border-light);
  border-radius: var(--radius-sm);
  background: var(--bg-surface);
  color: var(--text-primary);
  font: inherit;
  font-size: 12.5px;
  line-height: 26px;
  outline: none;
  cursor: pointer;
  transition: border-color 0.14s ease;
}

.review-group-select:hover {
  border-color: var(--border-strong);
}

.review-group-select:focus {
  border-color: var(--brand-primary);
}

.search-box {
  position: relative;
  display: inline-flex;
  align-items: center;
  width: 240px;
  max-width: 100%;
}

.search-icon {
  position: absolute;
  left: 9px;
  font-size: 13px;
  color: var(--text-muted);
  pointer-events: none;
}

.search-input {
  width: 100%;
  height: 28px;
  padding: 0 26px 0 28px;
  border: 1px solid var(--border-light);
  border-radius: var(--radius-sm);
  background: var(--bg-surface);
  color: var(--text-primary);
  font: inherit;
  font-size: 12.5px;
  line-height: 26px;
  outline: none;
  transition: border-color 0.14s ease;
}

.search-input:hover {
  border-color: var(--border-strong);
}

.search-input:focus {
  border-color: var(--brand-primary);
}

.search-input::placeholder {
  color: var(--el-text-color-placeholder);
}

.search-clear {
  position: absolute;
  right: 6px;
  appearance: none;
  border: none;
  background: transparent;
  color: var(--text-muted);
  cursor: pointer;
  padding: 2px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: 12px;
}

.search-clear:hover {
  color: var(--text-primary);
}

.groups-stack {
  display: flex;
  flex-direction: column;
  gap: 10px;
  min-width: 0;
}

.rule-group-block {
  border: 1px solid var(--border-light);
  border-radius: var(--radius-sm);
  background: var(--bg-surface);
  overflow: hidden;
  min-width: 0;
}

.group-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px 12px;
  flex-wrap: wrap;
  padding: 7px 12px;
  background: var(--table-head-bg);
  border-bottom: 1px solid var(--border-light);
}

.group-head-left {
  display: flex;
  align-items: center;
  gap: 7px;
  flex-wrap: wrap;
  min-width: 0;
}

.group-kind-badge {
  display: inline-flex;
  align-items: center;
  padding: 1px 7px;
  border-radius: var(--radius-sm);
  font-size: 11.5px;
  font-weight: 600;
  white-space: nowrap;
  border: 1px solid var(--border-light);
}

.group-kind-badge.is-contract,
.group-kind-badge.is-global {
  color: var(--brand-primary);
  background: var(--brand-primary-soft);
  border-color: var(--brand-primary-border);
}

.group-kind-badge.is-specialty {
  color: var(--status-doubt);
  background: var(--status-doubt-bg);
  border-color: var(--status-doubt-bd);
}

.group-kind-badge.is-unrecorded {
  color: var(--status-missing);
  background: var(--status-missing-bg);
  border-color: var(--status-missing-bd);
}

.group-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--text-primary);
  overflow-wrap: anywhere;
}

.group-meta-pill {
  display: inline-flex;
  align-items: center;
  padding: 1px 6px;
  border-radius: var(--radius-sm);
  border: 1px solid var(--border-light);
  background: var(--bg-surface);
  color: var(--text-muted);
  font-size: 11px;
  font-weight: 500;
  white-space: nowrap;
}

.group-meta-pill.is-explicit {
  color: var(--text-secondary);
}

.group-count {
  font-size: 12px;
  color: var(--text-muted);
  white-space: nowrap;
}

.group-note {
  margin: 0;
  padding: 6px 12px;
  font-size: 12px;
  color: var(--status-missing);
  background: var(--status-missing-bg);
  border-bottom: 1px solid var(--status-missing-bd);
  line-height: 1.5;
}

.rule-list {
  margin: 0;
  padding: 0;
  list-style: none;
}

.rule-row {
  padding: 8px 12px;
  border-bottom: 1px solid var(--el-border-color-lighter);
  display: flex;
  flex-direction: column;
  gap: 8px;
  min-width: 0;
}

.rule-row:last-child {
  border-bottom: none;
}

.rule-row:hover {
  background: var(--table-row-hover);
}

.rule-row-main {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px 14px;
  flex-wrap: wrap;
  min-width: 0;
}

.rule-identity {
  display: flex;
  align-items: baseline;
  gap: 8px;
  flex-wrap: wrap;
  min-width: 0;
  flex: 1 1 420px;
}

.rule-code {
  font-size: 12px;
  font-weight: 600;
  color: var(--text-muted);
  white-space: nowrap;
  min-width: 48px;
}

.rule-title {
  font-size: 13px;
  font-weight: 500;
  color: var(--text-primary);
  line-height: 1.45;
  overflow-wrap: anywhere;
}

.rule-category {
  display: inline-flex;
  align-items: center;
  padding: 0 6px;
  border-radius: 3px;
  background: var(--bg-subtle);
  color: var(--text-muted);
  font-size: 11px;
  line-height: 1.6;
  white-space: nowrap;
}

.rerun-tag {
  display: inline-flex;
  align-items: center;
  padding: 0 6px;
  border-radius: 3px;
  font-size: 11px;
  font-weight: 600;
  line-height: 1.6;
  white-space: nowrap;
  border: 1px solid var(--border-light);
}

.rerun-tag.is-rerun {
  color: var(--brand-primary);
  background: var(--brand-primary-soft);
  border-color: var(--brand-primary-border);
}

.rerun-tag.is-inherited {
  color: var(--text-muted);
  background: var(--bg-subtle);
  border-color: var(--border-light);
}

.rule-right {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  flex-shrink: 0;
}

.verdict-badge {
  font-size: 11.5px;
  padding: 1px 7px;
}

.rule-actions {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}

.rule-action-btn {
  appearance: none;
  border: 1px solid var(--border-light);
  background: var(--bg-surface);
  color: var(--text-secondary);
  border-radius: var(--radius-sm);
  padding: 2px 8px;
  font: inherit;
  font-size: 12px;
  font-weight: 500;
  line-height: 1.45;
  cursor: pointer;
  white-space: nowrap;
  transition: border-color 0.14s ease, color 0.14s ease, background-color 0.14s ease;
}

.rule-action-btn:hover {
  border-color: var(--brand-primary);
  color: var(--brand-primary);
  background: var(--brand-primary-soft);
}

.rule-action-btn.is-link {
  border-color: transparent;
  background: transparent;
  color: var(--brand-primary);
  padding-inline: 4px;
}

.rule-action-btn.is-link:hover {
  background: var(--brand-primary-soft);
}

.standard-detail {
  padding: 9px 12px;
  border-radius: var(--radius-sm);
  border: 1px solid var(--border-light);
  background: var(--bg-subtle);
  display: flex;
  flex-direction: column;
  gap: 7px;
  min-width: 0;
}

.std-field {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.std-label {
  font-size: 11.5px;
  font-weight: 600;
  color: var(--text-muted);
}

.std-text {
  margin: 0;
  font-size: 12.5px;
  line-height: 1.6;
  color: var(--text-primary);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  word-break: break-word;
}

.std-text.is-empty {
  color: var(--text-muted);
  font-style: italic;
}

.empty-filter {
  padding: 16px 12px;
  border: 1px dashed var(--border-light);
  border-radius: var(--radius-sm);
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 10px;
  color: var(--text-muted);
  font-size: 12.5px;
}
.rule-category.needs-contract {
  color: var(--status-missing);
  background: var(--el-color-warning-light-9);
}

.rule-category.is-review-group {
  color: var(--brand-primary);
  background: var(--brand-primary-soft);
  border: 1px solid var(--brand-primary-border);
}

.rule-category.is-check-method {
  border: 1px solid var(--border-light);
  color: var(--text-secondary);
  background: var(--bg-subtle);
}

.rule-category.is-check-method[data-check-method='local'] {
  color: #2f5b49;
  background: #eaf2ed;
  border-color: #c8dfd1;
}

.rule-category.is-check-method[data-check-method='hybrid'] {
  color: var(--brand-primary);
  background: var(--brand-primary-soft);
  border-color: var(--brand-primary-border);
}

.rule-category.is-check-method[data-check-method='ai'] {
  color: var(--status-doubt);
  background: var(--status-doubt-bg);
  border-color: var(--status-doubt-bd);
}

.summary-metric.is-live-active {
  color: var(--brand-primary);
  background: var(--brand-primary-soft);
  border-color: var(--brand-primary-border);
}

.summary-metric.is-live-failed {
  color: var(--status-fail);
  background: var(--status-fail-bg);
  border-color: var(--status-fail-bd);
}

.verdict-badge .is-spin {
  animation: rule-badge-spin 1.1s linear infinite;
}

@keyframes rule-badge-spin {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}
</style>
