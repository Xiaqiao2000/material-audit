<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Delete, Lock, Refresh, View } from '@element-plus/icons-vue'
import { ApiError } from '@/api/http'
import {
  executeStorageCleanup,
  getStorageStats,
  previewStorageCleanup,
} from '@/api/storage'
import type {
  StorageCategoryStat,
  StorageCleanupExecuteResponse,
  StorageCleanupPreviewItem,
  StorageCleanupPreviewPayload,
  StorageCleanupPreviewResponse,
  StorageStatsResponse,
} from '@/api/types'
import { formatDateTime, formatFileSize } from '@/utils/format'
import { createIdempotencyKey } from '@/utils/idempotency'

interface PreviewScopeSnapshot {
  categories: string[]
  olderThanDays: number | null
  key: string
}

const PREVIEW_FALLBACK_TTL_MS = 15 * 60 * 1000

const CATEGORY_ORDER: Record<string, number> = {
  temp_artifacts: 0,
  trash: 1,
  orphan_blobs: 2,
}

const CATEGORY_FALLBACK_LABELS: Record<string, string> = {
  temp_artifacts: '失败/中断临时审核产物',
  trash: '回收站过期记录',
  orphan_blobs: '孤立原件与解析缓存',
}

function normalizeCategories(categories: readonly string[]): string[] {
  const unique = Array.from(
    new Set(categories.map((item) => item.trim()).filter(Boolean)),
  )
  return unique.sort((a, b) => {
    const rankA = CATEGORY_ORDER[a] ?? 99
    const rankB = CATEGORY_ORDER[b] ?? 99
    if (rankA !== rankB) return rankA - rankB
    return a.localeCompare(b)
  })
}

function normalizeOlderThanDays(value: number | null | undefined): number | null {
  if (typeof value !== 'number' || !Number.isFinite(value)) return null
  const rounded = Math.floor(value)
  return rounded >= 1 ? rounded : null
}

function createScopeSnapshot(
  categories: readonly string[],
  olderThanDaysValue: number | null | undefined,
): PreviewScopeSnapshot {
  const normalizedCategories = normalizeCategories(categories)
  const normalizedDays = normalizeOlderThanDays(olderThanDaysValue)
  return {
    categories: normalizedCategories,
    olderThanDays: normalizedDays,
    key: `${normalizedCategories.join(',')}::${normalizedDays ?? 'default'}`,
  }
}

const props = defineProps<{
  modelValue: boolean
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', value: boolean): void
  (e: 'cleaned', result: StorageCleanupExecuteResponse): void
}>()

const visible = computed({
  get: () => props.modelValue,
  set: (value: boolean) => emit('update:modelValue', value),
})

const loadingStats = ref(false)
const statsError = ref('')
const stats = ref<StorageStatsResponse | null>(null)
let statsSeq = 0
let statsAbort: AbortController | null = null

const selectedCategories = ref<string[]>(['temp_artifacts', 'trash', 'orphan_blobs'])
const olderThanDays = ref<number | null>(null)
const currentScope = computed<PreviewScopeSnapshot>(() =>
  createScopeSnapshot(selectedCategories.value, olderThanDays.value),
)

let previewSeq = 0
let previewAbort: AbortController | null = null

const previewLoading = ref(false)
const previewError = ref('')
const preview = ref<StorageCleanupPreviewResponse | null>(null)
const previewScope = ref<PreviewScopeSnapshot | null>(null)
const previewExpired = ref(false)
const previewReceivedAtMs = ref(0)
const previewValidDurationMs = ref(PREVIEW_FALLBACK_TTL_MS)
const itemFilter = ref<'all' | 'reclaimable' | 'protected'>('all')

const executing = ref(false)
const lastExecuteResult = ref<StorageCleanupExecuteResponse | null>(null)

const formalCategories = computed<StorageCategoryStat[]>(() =>
  (stats.value?.categories ?? []).filter((cat) => cat.kind === 'formal'),
)
const temporaryCategories = computed<StorageCategoryStat[]>(() =>
  (stats.value?.categories ?? []).filter((cat) => cat.kind === 'temporary'),
)

const filteredPreviewItems = computed<StorageCleanupPreviewItem[]>(() => {
  const items = preview.value?.items ?? []
  if (itemFilter.value === 'all') return items
  return items.filter((item) => item.status === itemFilter.value)
})

const previewMatchesCurrentScope = computed(() =>
  Boolean(
    preview.value &&
      previewScope.value &&
      previewScope.value.key === currentScope.value.key,
  ),
)

const canExecuteCleanup = computed(() =>
  Boolean(
    props.modelValue &&
      preview.value &&
      previewMatchesCurrentScope.value &&
      typeof preview.value.preview_key === 'string' &&
      preview.value.preview_key.trim().length > 0 &&
      !previewLoading.value &&
      !previewExpired.value &&
      preview.value.total_reclaimable_bytes > 0 &&
      preview.value.candidate_count > 0 &&
      !executing.value,
  ),
)

const PROTECTION_REASON_LABELS: Record<string, string> = {
  in_flight: '在途任务',
  approval_locked: '审批锁定',
  referenced: '仍被引用',
  retention_policy: '保留策略',
}

const ITEM_KIND_LABELS: Record<string, string> = {
  temp_artifacts: '临时审核产物',
  trash: '回收站记录',
  orphan_blob: '孤立原件',
  orphan_parse: '孤立解析缓存',
}

function protectionReasonLabel(reason?: string): string {
  if (!reason) return '受保护'
  return PROTECTION_REASON_LABELS[reason] || reason
}

function itemKindLabel(kind: string): string {
  return ITEM_KIND_LABELS[kind] || kind
}

function categoryLabel(key: string): string {
  const fromStats = stats.value?.categories?.find((cat) => cat.key === key)?.label
  return fromStats || CATEGORY_FALLBACK_LABELS[key] || key
}

function formatCleanupScopeSummary(scope: PreviewScopeSnapshot): string {
  const catText = scope.categories.map((key) => categoryLabel(key)).join('、')
  if (scope.olderThanDays !== null) {
    return `${catText}（筛选：早于 ${scope.olderThanDays} 天，实际遵循服务端保留期下限）`
  }
  return `${catText}（按服务端保留期策略）`
}

function invalidatePreview(options: { clearError?: boolean } = {}) {
  if (previewAbort) {
    previewAbort.abort()
    previewAbort = null
  }
  previewSeq += 1
  previewLoading.value = false
  preview.value = null
  previewScope.value = null
  previewExpired.value = false
  previewReceivedAtMs.value = 0
  previewValidDurationMs.value = PREVIEW_FALLBACK_TTL_MS
  if (options.clearError !== false) {
    previewError.value = ''
  }
}

function abortStatsRequest() {
  if (statsAbort) {
    statsAbort.abort()
    statsAbort = null
  }
  statsSeq += 1
  loadingStats.value = false
}

function isPreviewLocallyExpired(): boolean {
  if (previewExpired.value) return true
  if (!preview.value || previewReceivedAtMs.value <= 0) return false
  return Date.now() - previewReceivedAtMs.value >= previewValidDurationMs.value
}

function validateExecutablePreview(
  expectedSeq?: number,
  expectedPreviewKey?: string,
):
  | { ok: true; current: StorageCleanupPreviewResponse; scope: PreviewScopeSnapshot }
  | { ok: false; reason: 'expired' | 'stale' | 'empty' } {
  if (!props.modelValue || previewLoading.value || executing.value) {
    return { ok: false, reason: 'stale' }
  }
  if (expectedSeq !== undefined && previewSeq !== expectedSeq) {
    return { ok: false, reason: 'stale' }
  }
  const current = preview.value
  const scope = previewScope.value
  if (!current || !scope) {
    return { ok: false, reason: 'stale' }
  }
  if (typeof current.preview_key !== 'string' || !current.preview_key.trim()) {
    return { ok: false, reason: 'stale' }
  }
  if (expectedPreviewKey !== undefined && current.preview_key !== expectedPreviewKey) {
    return { ok: false, reason: 'stale' }
  }
  if (scope.key !== currentScope.value.key) {
    return { ok: false, reason: 'stale' }
  }
  if (isPreviewLocallyExpired()) {
    return { ok: false, reason: 'expired' }
  }
  if (current.total_reclaimable_bytes <= 0 || current.candidate_count <= 0) {
    return { ok: false, reason: 'empty' }
  }
  return { ok: true, current, scope }
}

async function loadStats() {
  abortStatsRequest()
  const seq = statsSeq
  const controller = new AbortController()
  statsAbort = controller
  loadingStats.value = true
  statsError.value = ''
  try {
    const data = await getStorageStats({ signal: controller.signal })
    if (seq !== statsSeq || controller.signal.aborted || !props.modelValue) {
      return
    }
    stats.value = data
    const tempKeys = (data.categories ?? [])
      .filter((c) => c.kind === 'temporary')
      .map((c) => c.key)
    if (tempKeys.length > 0 && selectedCategories.value.length === 0) {
      selectedCategories.value = tempKeys
    }
  } catch (err) {
    if (seq !== statsSeq || controller.signal.aborted || !props.modelValue) {
      return
    }
    statsError.value = err instanceof Error && err.message ? err.message : '无法加载存储容量统计'
  } finally {
    if (statsAbort === controller) {
      statsAbort = null
    }
    if (seq === statsSeq) {
      loadingStats.value = false
    }
  }
}

async function handlePreview() {
  if (executing.value) return
  const snapshot = currentScope.value
  if (snapshot.categories.length === 0) {
    ElMessage.warning('请至少勾选一个临时可清理分类')
    return
  }

  invalidatePreview()
  const seq = previewSeq
  const controller = new AbortController()
  previewAbort = controller

  previewLoading.value = true
  previewError.value = ''
  previewExpired.value = false
  lastExecuteResult.value = null

  const payload: StorageCleanupPreviewPayload = {
    categories: [...snapshot.categories],
    include_trash: snapshot.categories.includes('trash'),
  }
  if (snapshot.olderThanDays !== null) {
    payload.older_than_days = snapshot.olderThanDays
  }

  const isStale = () =>
    seq !== previewSeq ||
    controller.signal.aborted ||
    !props.modelValue ||
    currentScope.value.key !== snapshot.key

  try {
    const result = await previewStorageCleanup(payload, { signal: controller.signal })
    if (isStale()) {
      return
    }
    const receivedAt = Date.now()
    const parsedExpires = Date.parse(result.expires_at)
    previewReceivedAtMs.value = receivedAt
    previewValidDurationMs.value =
      Number.isFinite(parsedExpires) && parsedExpires > receivedAt
        ? Math.min(parsedExpires - receivedAt, PREVIEW_FALLBACK_TTL_MS)
        : PREVIEW_FALLBACK_TTL_MS
    preview.value = result
    previewScope.value = snapshot
    previewExpired.value = false
    itemFilter.value = 'all'
  } catch (err) {
    if (isStale()) {
      return
    }
    preview.value = null
    previewScope.value = null
    previewError.value = err instanceof Error && err.message ? err.message : '获取清理预览失败'
  } finally {
    if (previewAbort === controller) {
      previewAbort = null
    }
    if (seq === previewSeq) {
      previewLoading.value = false
    }
  }
}

async function handleExecute() {
  const preCheck = validateExecutablePreview()
  if (!preCheck.ok) {
    if (preCheck.reason === 'expired') {
      previewExpired.value = true
      previewError.value = '预览凭证已过期，请重新点击「预览可清理项」后再执行。'
      ElMessage.warning(previewError.value)
    } else if (preCheck.reason === 'stale') {
      invalidatePreview({ clearError: false })
      previewError.value = '清理范围或预览结果已变化，请重新点击「预览可清理项」后再执行。'
      ElMessage.warning(previewError.value)
    }
    return
  }

  const targetSeq = previewSeq
  const targetPreview = preCheck.current
  const targetScope = preCheck.scope
  const scopeSummary = formatCleanupScopeSummary(targetScope)
  const confirmMessage = `本次实际清理范围：${scopeSummary}；将清理 ${targetPreview.candidate_count} 项可回收临时数据（预计释放 ${formatFileSize(targetPreview.total_reclaimable_bytes)}），受保护跳过 ${targetPreview.protected_count} 项。正式记录、原件快照、未勾选分类及受保护项不会被删除，确认继续执行？`

  try {
    await ElMessageBox.confirm(confirmMessage, '确认清理临时数据', {
      type: 'warning',
      confirmButtonText: '确认清理',
      cancelButtonText: '取消',
    })
  } catch {
    return
  }

  const postCheck = validateExecutablePreview(targetSeq, targetPreview.preview_key)
  if (!postCheck.ok) {
    if (postCheck.reason === 'expired') {
      previewExpired.value = true
      previewError.value = '确认期间预览凭证已过期，未执行清理，请重新点击「预览可清理项」后再执行。'
      ElMessage.warning(previewError.value)
    } else {
      invalidatePreview({ clearError: false })
      previewError.value = '确认期间清理范围或预览状态已变化，已中止本次执行，请重新点击「预览可清理项」。'
      ElMessage.warning(previewError.value)
    }
    return
  }

  if (previewAbort) {
    previewAbort.abort()
    previewAbort = null
  }
  previewSeq += 1
  executing.value = true
  previewError.value = ''
  try {
    const idempotencyKey = createIdempotencyKey()
    const result = await executeStorageCleanup(
      { preview_key: postCheck.current.preview_key },
      idempotencyKey,
    )
    lastExecuteResult.value = result
    preview.value = null
    previewScope.value = null
    previewExpired.value = false
    previewReceivedAtMs.value = 0
    ElMessage.success(
      `已释放 ${formatFileSize(result.freed_bytes)}（清理 ${result.deleted_count} 项${result.skipped_count > 0 ? `，保护跳过 ${result.skipped_count} 项` : ''}）`,
    )
    emit('cleaned', result)
    if (props.modelValue) {
      await loadStats()
    }
  } catch (err) {
    if (err instanceof ApiError && err.httpStatus === 409) {
      previewExpired.value = true
      previewError.value = '预览凭证已过期或任务/审批状态已变化，请重新点击「预览可清理项」后再执行。'
      ElMessage.warning(previewError.value)
    } else {
      previewError.value = err instanceof Error && err.message ? err.message : '执行清理失败'
      ElMessage.error(previewError.value)
    }
  } finally {
    executing.value = false
  }
}

watch(
  () => props.modelValue,
  (open) => {
    invalidatePreview()
    if (open) {
      lastExecuteResult.value = null
      void loadStats()
    } else {
      abortStatsRequest()
    }
  },
  { flush: 'sync' },
)

watch(
  () => currentScope.value.key,
  () => {
    invalidatePreview()
  },
  { flush: 'sync' },
)

onBeforeUnmount(() => {
  invalidatePreview()
  abortStatsRequest()
})
</script>

<template>
  <el-drawer
    v-model="visible"
    title="存储空间与临时数据清理"
    size="620px"
    append-to-body
    destroy-on-close
  >
    <div class="storage-drawer" data-storage-cleanup-drawer>
      <div class="drawer-toolbar">
        <span class="toolbar-hint">仅允许预览并清理临时审核产物、过期回收站及孤立缓存，正式记录与原件全程受保护。</span>
        <el-button size="small" :icon="Refresh" :loading="loadingStats" @click="loadStats">刷新统计</el-button>
      </div>

      <el-alert v-if="statsError" type="error" :closable="false" :title="statsError" show-icon />

      <section v-if="stats" class="stats-section" data-storage-stats>
        <div class="summary-grid tabular-nums">
          <div class="summary-card">
            <span class="summary-label">总存储占用</span>
            <strong class="summary-value">{{ formatFileSize(stats.total_bytes) }}</strong>
          </div>
          <div class="summary-card formal">
            <span class="summary-label">
              <el-icon><Lock /></el-icon> 正式记录与原件
            </span>
            <strong class="summary-value">{{ formatFileSize(stats.formal_bytes) }}</strong>
            <span class="summary-sub">永久受保护，不可勾选清理</span>
          </div>
          <div class="summary-card temp">
            <span class="summary-label">临时审核产物与缓存</span>
            <strong class="summary-value">{{ formatFileSize(stats.temp_bytes) }}</strong>
            <span class="summary-sub">当前可回收 {{ formatFileSize(stats.reclaimable_bytes) }}</span>
          </div>
        </div>

        <div class="policy-bar" data-storage-retention-policy>
          <el-tag
            size="small"
            :type="stats.retention_policy.auto_cleanup_enabled ? 'warning' : 'info'"
          >
            {{ stats.retention_policy.auto_cleanup_enabled ? '自动清理：已开启' : '自动清理：已关闭（默认手动预览确认）' }}
          </el-tag>
          <span>失败/中断临时产物保留 {{ stats.retention_policy.failed_temp_days }} 天</span>
          <span>回收站保留 {{ stats.retention_policy.trash_days }} 天</span>
        </div>

        <div class="category-group" data-storage-formal-group>
          <div class="group-title">
            <el-icon><Lock /></el-icon>
            <span>正式记录与原件（受保护，不可在此清理）</span>
          </div>
          <div class="category-list">
            <div v-for="cat in formalCategories" :key="cat.key" class="category-row formal-row">
              <div class="cat-main">
                <strong>{{ cat.label }}</strong>
                <span class="cat-meta tabular-nums">{{ cat.item_count }} 项</span>
              </div>
              <div class="cat-size tabular-nums">
                <strong>{{ formatFileSize(cat.bytes) }}</strong>
                <span class="locked-pill"><el-icon><Lock /></el-icon> 受保护</span>
              </div>
            </div>
          </div>
        </div>

        <div class="category-group" data-storage-temp-group>
          <div class="group-title">
            <span>临时审核产物与可清理分类（勾选后先预览）</span>
          </div>
          <el-checkbox-group v-model="selectedCategories" :disabled="executing" class="category-list">
            <div v-for="cat in temporaryCategories" :key="cat.key" class="category-row temp-row">
              <el-checkbox :value="cat.key">
                <span class="cat-check-label">{{ cat.label }}</span>
              </el-checkbox>
              <div class="cat-meta tabular-nums">
                <span>共 {{ cat.item_count }} 项</span>
                <span v-if="cat.protected_count > 0"> · 受保护 {{ cat.protected_count }} 项</span>
              </div>
              <div class="cat-size tabular-nums">
                <strong>{{ formatFileSize(cat.bytes) }}</strong>
                <span class="reclaim-text">可回收 {{ formatFileSize(cat.reclaimable_bytes) }}</span>
              </div>
            </div>
          </el-checkbox-group>
        </div>

        <div class="older-days-row" data-storage-older-days-row>
          <label class="older-days-label" for="storage-older-than-days">更早天数筛选（可选）</label>
          <el-input-number
            id="storage-older-than-days"
            v-model="olderThanDays"
            :min="1"
            :max="3650"
            :step="1"
            :precision="0"
            :disabled="executing"
            size="small"
            controls-position="right"
            placeholder="默认按服务端保留期"
            data-storage-older-than-days
          />
          <span class="older-days-hint">留空按服务端策略，填写仅可收紧，不缩短服务端保留期下限</span>
        </div>
      </section>

      <div v-else-if="loadingStats" class="loading-box" role="status">正在统计存储占用…</div>

      <section class="action-section">
        <div class="action-bar">
          <el-button
            type="primary"
            :icon="View"
            :loading="previewLoading"
            :disabled="selectedCategories.length === 0 || executing"
            data-storage-preview-btn
            @click="handlePreview"
          >
            预览可清理项
          </el-button>
          <el-button
            type="danger"
            :icon="Delete"
            :loading="executing"
            :disabled="!canExecuteCleanup"
            data-storage-execute-btn
            @click="handleExecute"
          >
            确认清理临时数据
          </el-button>
        </div>

        <el-alert
          v-if="lastExecuteResult"
          type="success"
          :closable="false"
          show-icon
          data-storage-execute-result
          :title="`清理完成：释放 ${formatFileSize(lastExecuteResult.freed_bytes)}，删除 ${lastExecuteResult.deleted_count} 项${lastExecuteResult.skipped_count > 0 ? `，二次校验保护跳过 ${lastExecuteResult.skipped_count} 项` : ''}`"
        />

        <el-alert
          v-if="previewError"
          :type="previewExpired ? 'warning' : 'error'"
          :closable="false"
          show-icon
          :title="previewError"
          data-storage-preview-error
        />
      </section>

      <section
        v-if="preview && previewScope && previewMatchesCurrentScope"
        class="preview-section"
        data-storage-preview-result
      >
        <div class="preview-scope" data-storage-preview-scope>
          <span class="scope-label">本次实际清理范围：</span>
          <div class="scope-tags">
            <el-tag
              v-for="catKey in previewScope.categories"
              :key="catKey"
              size="small"
              effect="plain"
              :data-preview-scope-category="catKey"
            >
              {{ categoryLabel(catKey) }}
            </el-tag>
            <el-tag
              v-if="previewScope.olderThanDays !== null"
              size="small"
              type="info"
              effect="plain"
              data-preview-scope-days
            >
              早于 {{ previewScope.olderThanDays }} 天（遵循服务端下限）
            </el-tag>
          </div>
        </div>

        <div class="preview-summary tabular-nums">
          <div>
            <strong>预计释放 {{ formatFileSize(preview.total_reclaimable_bytes) }}</strong>
            <span> · 可清理 {{ preview.candidate_count }} 项</span>
            <span> · 受保护跳过 {{ preview.protected_count }} 项</span>
          </div>
          <span class="preview-expire">预览有效期至 {{ formatDateTime(preview.expires_at) }}</span>
        </div>

        <div class="preview-filter">
          <el-radio-group v-model="itemFilter" size="small">
            <el-radio-button value="all">全部（{{ preview.items.length }}）</el-radio-button>
            <el-radio-button value="reclaimable">可清理（{{ preview.candidate_count }}）</el-radio-button>
            <el-radio-button value="protected">受保护（{{ preview.protected_count }}）</el-radio-button>
          </el-radio-group>
        </div>

        <el-empty
          v-if="filteredPreviewItems.length === 0"
          :description="preview.total_reclaimable_bytes === 0 ? '当前暂无可清理的临时数据' : '该筛选条件下无记录'"
          :image-size="60"
        />

        <div v-else class="preview-list">
          <article
            v-for="item in filteredPreviewItems"
            :key="item.kind + ':' + item.id"
            class="preview-item"
            :class="item.status"
            :data-cleanup-item-status="item.status"
          >
            <div class="item-head">
              <strong class="item-title">{{ item.title }}</strong>
              <span class="item-size tabular-nums">{{ formatFileSize(item.bytes) }}</span>
            </div>
            <div class="item-meta">
              <span>{{ itemKindLabel(item.kind) }}</span>
              <span v-if="item.created_at"> · {{ formatDateTime(item.created_at) }}</span>
              <span v-if="item.status === 'reclaimable'" class="status-tag reclaimable">可清理</span>
              <span v-else class="status-tag protected" data-protected-badge>
                <el-icon><Lock /></el-icon>
                受保护 · {{ protectionReasonLabel(item.protection_reason) }}
              </span>
            </div>
            <div v-if="item.status === 'protected' && item.protection_detail" class="item-protection-detail">
              {{ item.protection_detail }}
            </div>
          </article>
        </div>
      </section>
    </div>
  </el-drawer>
</template>

<style scoped>
.storage-drawer {
  display: grid;
  gap: 14px;
  font-size: 13px;
  color: var(--text-secondary);
}
.drawer-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}
.toolbar-hint {
  font-size: 12px;
  color: var(--text-muted);
}
.stats-section {
  display: grid;
  gap: 12px;
}
.summary-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 8px;
}
.summary-card {
  padding: 10px 12px;
  border-radius: var(--radius-md, 6px);
  border: 1px solid var(--border-light);
  background: var(--bg-subtle, #fafbfc);
  display: grid;
  gap: 4px;
}
.summary-card.formal {
  border-left: 3px solid var(--brand-primary, #284b9a);
}
.summary-card.temp {
  border-left: 3px solid var(--status-missing, #925210);
}
.summary-label {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 12px;
  color: var(--text-muted);
}
.summary-value {
  font-size: 16px;
  color: var(--text-primary);
}
.summary-sub {
  font-size: 11px;
  color: var(--text-muted);
}
.policy-bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 12px;
  padding: 8px 10px;
  border-radius: var(--radius-sm, 4px);
  background: var(--bg-subtle, #fafbfc);
  border: 1px solid var(--border-light);
  font-size: 12px;
  color: var(--text-muted);
}
.category-group {
  display: grid;
  gap: 6px;
}
.group-title {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  font-weight: 600;
  color: var(--text-primary);
}
.category-list {
  display: grid;
  gap: 6px;
  width: 100%;
}
.category-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 8px 10px;
  border: 1px solid var(--border-light);
  border-radius: var(--radius-sm, 4px);
  background: var(--bg-surface);
}
.formal-row {
  background: var(--bg-subtle, #fafbfc);
}
.cat-main,
.cat-meta {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--text-muted);
}
.cat-main strong,
.cat-check-label {
  color: var(--text-primary);
  font-weight: 600;
}
.cat-size {
  margin-left: auto;
  text-align: right;
  display: grid;
  gap: 2px;
  font-size: 12px;
}
.cat-size strong {
  color: var(--text-primary);
}
.locked-pill {
  display: inline-flex;
  align-items: center;
  justify-content: flex-end;
  gap: 3px;
  font-size: 11px;
  color: var(--brand-primary, #284b9a);
}
.reclaim-text {
  font-size: 11px;
  color: var(--status-missing, #925210);
}
.older-days-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 10px;
  padding: 8px 10px;
  border-radius: var(--radius-sm, 4px);
  border: 1px solid var(--border-light);
  background: var(--bg-subtle, #fafbfc);
  font-size: 12px;
}
.older-days-label {
  font-weight: 600;
  color: var(--text-primary);
}
.older-days-hint {
  font-size: 11px;
  color: var(--text-muted);
}
.loading-box {
  padding: 20px;
  text-align: center;
  color: var(--text-muted);
}
.action-section {
  display: grid;
  gap: 8px;
}
.action-bar {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}
.preview-section {
  display: grid;
  gap: 10px;
  padding-top: 8px;
  border-top: 1px solid var(--border-light);
}
.preview-scope {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 8px;
  padding: 8px 10px;
  border-radius: var(--radius-sm, 4px);
  border: 1px solid var(--border-light);
  background: var(--bg-subtle, #fafbfc);
  font-size: 12px;
}
.scope-label {
  font-weight: 600;
  color: var(--text-primary);
}
.scope-tags {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}
.preview-summary {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  flex-wrap: wrap;
  font-size: 12px;
}
.preview-summary strong {
  color: var(--text-primary);
  font-size: 13px;
}
.preview-expire {
  color: var(--text-muted);
}
.preview-list {
  display: grid;
  gap: 6px;
  max-height: 360px;
  overflow: auto;
}
.preview-item {
  padding: 8px 10px;
  border: 1px solid var(--border-light);
  border-radius: var(--radius-sm, 4px);
  display: grid;
  gap: 4px;
}
.preview-item.protected {
  background: var(--bg-subtle, #fafbfc);
}
.item-head,
.item-meta {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}
.item-title {
  color: var(--text-primary);
  font-size: 13px;
  overflow-wrap: anywhere;
}
.item-size {
  margin-left: auto;
  font-weight: 600;
  color: var(--text-primary);
}
.item-meta {
  font-size: 12px;
  color: var(--text-muted);
}
.status-tag {
  margin-left: auto;
  display: inline-flex;
  align-items: center;
  gap: 3px;
  padding: 1px 7px;
  border-radius: 10px;
  font-size: 11px;
  font-weight: 500;
}
.status-tag.reclaimable {
  color: var(--status-missing, #925210);
  background: rgba(146, 82, 16, 0.12);
}
.status-tag.protected {
  color: var(--brand-primary, #284b9a);
  background: var(--brand-primary-soft, #ebf0fa);
}
.item-protection-detail {
  font-size: 11px;
  color: var(--text-muted);
  overflow-wrap: anywhere;
}
</style>
