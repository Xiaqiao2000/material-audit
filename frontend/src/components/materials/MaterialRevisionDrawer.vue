<template>
  <el-drawer
    :model-value="visible"
    :size="isCompactViewport ? '94%' : '700px'"
    :title="`修订历史：${material?.name ?? ''}`"
    destroy-on-close
    @update:model-value="emit('update:visible', $event)"
  >
    <div v-if="material" class="revision-wrap">
      <p class="revision-summary">
        共 <strong class="mono-text tabular-nums">{{ revisionRows.length }}</strong> 个修订（按时间倒序，历史快照绑定当时修订）。
      </p>

      <div class="table-shell">
        <el-table :data="revisionPage.rows" size="small" class="revisions-table">
          <el-table-column label="版本" width="142">
            <template #default="{ row }">
              <span v-if="row.isCurrent" class="swiss-chip is-pass">
                <el-icon><CircleCheck /></el-icon>
                <span>当前生效</span>
                <span class="mono-text tabular-nums">{{ row.versionCode }}</span>
              </span>
              <span v-else class="revision-ver-text mono-text tabular-nums">
                <el-icon><Clock /></el-icon>
                <span>{{ row.label }}</span>
              </span>
            </template>
          </el-table-column>

          <el-table-column label="修订 ID" min-width="145" show-overflow-tooltip>
            <template #default="{ row }">
              <span class="mono-text">{{ row.revision_id || '—' }}</span>
            </template>
          </el-table-column>

          <el-table-column label="SHA-256" width="172">
            <template #default="{ row }">
              <div v-if="row.sha256" class="sha-cell">
                <el-tooltip :content="row.sha256" placement="top">
                  <span class="mono-text tabular-nums">{{ row.sha256.slice(0, 12) }}…</span>
                </el-tooltip>
                <el-button link type="primary" size="small" :icon="CopyDocument" @click="copySha(row.sha256)">
                  复制
                </el-button>
              </div>
              <span v-else class="muted">—</span>
            </template>
          </el-table-column>

          <el-table-column label="大小" width="96">
            <template #default="{ row }">
              <span class="mono-text tabular-nums">
                {{ row.size !== undefined ? formatFileSize(row.size) : '—' }}
              </span>
            </template>
          </el-table-column>

          <el-table-column label="解析状态" width="116">
            <template #default="{ row }">
              <span
                v-if="row.isCurrent && currentReadability.state === 'unreadable'"
                class="swiss-chip is-fail"
              >
                <el-icon><Warning /></el-icon>
                <span>未取得正文</span>
                <span v-if="currentReadability.showZeroChars" class="mono-text tabular-nums">· 0 字</span>
              </span>
              <span v-else-if="row.parse_status === 'parsed'" class="parse-quiet-ok">
                <el-icon><CircleCheck /></el-icon>
                <span>{{ PARSE_STATUS_META.parsed?.label ?? '已解析' }}</span>
              </span>
              <span
                v-else-if="row.parse_status"
                class="swiss-chip"
                :class="parseChipClass(row.parse_status, false)"
              >
                <el-icon :class="{ 'is-loading': isStatusSpinning(row.parse_status, false) }">
                  <component :is="parseStatusIcon(row.parse_status, false)" />
                </el-icon>
                <span>{{ PARSE_STATUS_META[row.parse_status]?.label ?? row.parse_status }}</span>
              </span>
              <span v-else class="muted">—</span>
            </template>
          </el-table-column>

          <el-table-column label="解析版本" min-width="136" show-overflow-tooltip>
            <template #default="{ row }">
              <span class="mono-text">{{ row.parse_version_id || '—' }}</span>
            </template>
          </el-table-column>
        </el-table>
        <ListPagination
          v-if="revisionPage.total > DEFAULT_LIST_PAGE_SIZE"
          v-model:page="revisionPage.page"
          v-model:size="revisionPage.size"
          :total="revisionPage.total"
        />
      </div>
    </div>
  </el-drawer>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { ElMessage } from 'element-plus'
import { CircleCheck, Clock, CopyDocument, Warning } from '@element-plus/icons-vue'
import ListPagination from '@/components/ListPagination.vue'
import type { MaterialItem } from '@/api/types'
import { PARSE_STATUS_META, formatFileSize } from '@/utils/format'
import { DEFAULT_LIST_PAGE_SIZE, useListPage } from '@/utils/listPagination'
import { resolveMaterialReadability } from '@/utils/readability'
import {
  isStatusSpinning,
  parseChipClass,
  parseStatusIcon,
  priorRevisionsNewestFirst,
  type RevisionDisplayRow,
} from './materialsShared'

const props = defineProps<{
  visible: boolean
  material: MaterialItem | null
  isCompactViewport: boolean
}>()

const emit = defineEmits<{
  'update:visible': [value: boolean]
}>()

const currentReadability = computed(() =>
  props.material ? resolveMaterialReadability(props.material) : resolveMaterialReadability({} as MaterialItem),
)

const revisionRows = computed<RevisionDisplayRow[]>(() => {
  const m = props.material
  if (!m) return []
  const priorNewest = priorRevisionsNewestFirst(m)
  const currentVersion = priorNewest.length + 1
  const out: RevisionDisplayRow[] = [
    {
      isCurrent: true,
      versionNumber: currentVersion,
      versionCode: `v${currentVersion}`,
      label: '当前生效',
      revision_id: m.revision_id || '',
      sha256: m.sha256 || '',
      size: m.size,
      parse_status: m.parse_status,
      parse_version_id: m.parse_version_id || '',
    },
  ]
  priorNewest.forEach((rev, idx) => {
    const ver = priorNewest.length - idx
    out.push({
      isCurrent: false,
      versionNumber: ver,
      versionCode: `v${ver}`,
      label: `v${ver}`,
      revision_id: rev.revision_id,
      sha256: rev.sha256,
      size: rev.size,
      parse_status: rev.parse_status,
      parse_version_id: rev.parse_version_id,
    })
  })
  return out
})

const revisionPage = useListPage(() => revisionRows.value, [() => props.material?.id])

async function copySha(sha: string): Promise<void> {
  try {
    await navigator.clipboard.writeText(sha)
    ElMessage.success('已复制 SHA-256')
  } catch {
    ElMessage.warning('复制失败，请手动选中复制')
  }
}
</script>

<style scoped>
.revision-wrap { display: flex; flex-direction: column; gap: 12px; }
.revision-summary { margin: 0; font-size: 12.5px; line-height: 1.6; color: var(--text-secondary, #3f3f46); }
.revision-ver-text {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 12.5px;
  color: var(--text-secondary, #3f3f46);
}
.sha-cell { display: inline-flex; align-items: center; gap: 6px; }
</style>
