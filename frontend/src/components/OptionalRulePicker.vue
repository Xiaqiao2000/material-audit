<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Search } from '@element-plus/icons-vue'
import PagedRows from '@/components/PagedRows.vue'
import { isInternalRuleCode, SEVERITY_META } from '@/utils/format'
import { browseOtherGroups, type OptionalGroup } from '@/utils/optionalRules'
import type { TagItem } from '@/api/types'

const props = defineProps<{
  groups: OptionalGroup[]
  tags: TagItem[]
  disabled?: boolean
  missingContract?: boolean
  invalidPointIds?: string[]
  invalidVersionIds?: string[]
}>()
const emit = defineEmits<{ change: [group: OptionalGroup, ids: string[]] }>()
const search = ref('')
const groupId = ref('')
const onlySelected = ref(false)
const browsing = ref(false)
const loading = ref(false)
const loadFailed = ref(false)
const otherGroups = ref<OptionalGroup[]>([])
const applied = computed(() => new Set(props.groups.map(g => g.tag_id)))
const available = computed(() => props.tags.filter(t =>
  !t.is_global && t.status === 'active' && !applied.value.has(t.id),
))
async function toggleBrowse() {
  if (browsing.value) {
    browsing.value = false
    return
  }
  loading.value = true
  loadFailed.value = false
  try {
    otherGroups.value = await browseOtherGroups(available.value)
    browsing.value = true
    groupId.value = ''
    onlySelected.value = false
  } catch {
    loadFailed.value = true
  } finally {
    loading.value = false
  }
}

const selectedCount = computed(() => props.groups.reduce((n, g) => n + g.selected_custom_ids.length, 0))
const scope = computed(() => browsing.value
  ? [...props.groups, ...otherGroups.value.filter(g => !applied.value.has(g.tag_id))]
  : props.groups)
const groupsWithOptions = computed(() => scope.value.filter(g => g.custom_points.length))
watch(groupsWithOptions, groups => {
  if (!groups.some(g => g.tag_id === groupId.value)) groupId.value = ''
})
const rows = computed(() => {
  const keyword = search.value.trim().toLowerCase()
  return groupsWithOptions.value.flatMap(group => {
    if (groupId.value && group.tag_id !== groupId.value) return []
    const ids = new Set(group.selected_custom_ids)
    const inactive = !applied.value.has(group.tag_id)
    return group.custom_points.flatMap(point => {
      const selected = ids.has(point.id)
      if (onlySelected.value && !selected) return []
      if (keyword && ![group.tag_name, group.version_name, point.code, point.title, point.category, point.standard]
        .some(s => s?.toLowerCase().includes(keyword))) return []
      const invalid = props.invalidVersionIds?.includes(group.version_id) || props.invalidPointIds?.includes(point.id)
      return [{ group, point, selected, inactive, invalid }]
    })
  })
})

function toggle(group: OptionalGroup, id: string, checked: boolean) {
  if (props.disabled) return
  const ids = new Set(group.selected_custom_ids)
  if (checked) ids.add(id)
  else ids.delete(id)
  emit('change', group, [...ids])
}

function checkResults(checked: boolean) {
  const changes = new Map<OptionalGroup, Set<string>>()
  for (const { group, point, selected, invalid } of rows.value) {
    if (checked === selected || (checked && invalid)) continue
    const ids = changes.get(group) ?? new Set(group.selected_custom_ids)
    if (checked) ids.add(point.id)
    else ids.delete(point.id)
    changes.set(group, ids)
  }
  for (const [group, ids] of changes) emit('change', group, [...ids])
}

function clearAll() {
  for (const group of props.groups) {
    if (group.selected_custom_ids.length) emit('change', group, [])
  }
  onlySelected.value = false
}
</script>

<template>
  <section class="optional-picker" aria-label="自选规则">
    <header>
      <strong>自选规则</strong>
      <span class="selected-count">已选 {{ selectedCount }} 项</span>
      <span class="spacer">专项只审核勾选项，通用必审始终保留</span>
      <el-button v-if="available.length || browsing" size="small" :loading="loading"
        :disabled="disabled" @click="toggleBrowse">{{ browsing ? '只看已应用组' : '浏览其他专项' }}</el-button>
      <el-button link type="primary" :disabled="disabled || !selectedCount" @click="clearAll">清空自选</el-button>
    </header>
    <div v-if="loadFailed" class="notice" role="alert">其他专项加载失败，请重试。已选规则未变。</div>
    <div v-if="browsing" class="notice">
      可跨专项勾选。未勾选的专项规则不会执行。
    </div>
    <template v-if="groupsWithOptions.length">
      <div class="tools">
        <el-select v-if="groupsWithOptions.length > 1" v-model="groupId" filterable clearable
          aria-label="筛选自选规则组" placeholder="全部规则组" style="width: 138px">
          <el-option v-for="group in groupsWithOptions" :key="group.tag_id"
            :label="group.tag_name" :value="group.tag_id" />
        </el-select>
        <el-input v-model="search" clearable :prefix-icon="Search" class="spacer"
          aria-label="搜索自选规则" placeholder="搜索规则名称、编号、分类或标准" />
        <el-checkbox v-model="onlySelected">只看已选</el-checkbox>
        <span>{{ rows.length }} 项</span>
        <el-button size="small" type="primary" plain
          :disabled="disabled || loading || !rows.some(r => !r.selected && !r.invalid)" @click="checkResults(true)">
          全选当前结果
        </el-button>
        <el-button v-if="groupId || search.trim()" size="small"
          :disabled="disabled || loading || !rows.some(r => r.selected)" @click="checkResults(false)">
          取消当前结果
        </el-button>
      </div>
      <div v-if="!rows.length" class="empty">
        {{ onlySelected && !selectedCount ? '尚未勾选自选规则' : '没有符合筛选条件的自选规则' }}
        <el-button link type="primary" @click="search = ''; groupId = ''; onlySelected = false">重置筛选</el-button>
      </div>
      <div v-else :key="JSON.stringify([search, groupId, onlySelected, browsing])" class="options">
        <PagedRows :items="rows" v-slot="{ rows: pageRows }">
          <div v-for="{ point, group, selected, inactive, invalid } in pageRows" :key="point.id"
            class="optional-row" :class="{ checked: selected }">
            <el-checkbox :model-value="selected" :disabled="disabled || (!!invalid && !selected)"
              @change="toggle(group, point.id, $event === true)">
              <span class="point-title">{{ point.title }}</span>
              <span class="metadata">
                <b>{{ group.tag_name }}</b> · {{ group.version_name }}
                <template v-if="group.versions.some(v => v.id === group.version_id && v.status === 'archived')">（归档）</template>
                <template v-if="!isInternalRuleCode(point.code)"> · {{ point.code }}</template>
                <template v-if="!isInternalRuleCode(point.category)"> · {{ point.category }}</template>
                · {{ SEVERITY_META[point.severity]?.label ?? '一般' }}
                <strong v-if="inactive"> · 其他专项</strong>
                <strong v-if="invalid"> · 已失效</strong>
                <strong v-if="missingContract && point.requires_contract_basis"> · 缺合同依据</strong>
              </span>
            </el-checkbox>
            <details v-if="point.standard">
              <summary>判定标准</summary>
              <div>{{ point.standard }}</div>
            </details>
          </div>
        </PagedRows>
      </div>
    </template>
    <div v-else-if="!loading && !disabled" class="empty">
      <span>当前没有自选规则。</span>{{ !browsing && available.length ? '可浏览其他专项，或在下方添加标签、切换版本。' : '可在下方查看必审或切换专项版本。' }}
    </div>
  </section>
</template>

<style scoped>
.optional-picker {
  border: 1px solid var(--border-light);
  border-radius: 4px;
  margin-bottom: 14px;
  color: var(--text-secondary);
  font-size: 13px;
  background: var(--bg-surface);
}
header, .tools, .optional-row { display: flex; align-items: center; flex-wrap: wrap; gap: 12px; padding: 9px 14px; }
header { background: var(--bg-subtle); font-size: 12px; }
header strong { color: var(--text-primary); font-size: 14px; }
.spacer { flex: 1; min-width: 160px; }
.selected-count, .metadata b { color: var(--brand-primary); font-weight: 600; }
.optional-picker :deep(.el-checkbox) { margin-right: 0; }
.optional-picker :deep(.el-button + .el-button) { margin-left: 0; }
.options { max-height: min(40vh, 420px); overflow: auto; }
.optional-row { border-top: 1px solid var(--border-light); }
.optional-row.checked { background: var(--brand-primary-soft); }
.optional-row:hover { background: var(--bg-subtle); }
.optional-row .el-checkbox { flex: 1; min-width: 0; height: auto; }
.optional-row :deep(.el-checkbox__label) { white-space: normal; overflow-wrap: anywhere; line-height: 1.5; }
.point-title { font-size: 14px; color: var(--text-primary); }
.metadata { display: block; color: var(--text-muted); font-size: 12px; margin-top: 2px; }
details { color: var(--brand-primary); font-size: 12px; }
details[open] { flex-basis: 100%; }
details div { padding: 6px 0; color: var(--text-primary); white-space: pre-wrap; overflow-wrap: anywhere; }
summary { cursor: pointer; }
.empty, .notice { padding: 10px 14px; line-height: 1.6; color: var(--text-muted); }
.notice, .metadata strong { color: var(--status-missing); }
</style>
