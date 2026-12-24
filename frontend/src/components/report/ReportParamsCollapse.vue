<script setup lang="ts">
import { computed } from 'vue'
import { ArrowRight, CollectionTag, Download, Link } from '@element-plus/icons-vue'
import type { AuditDetailResponse, AuditSnapshotFileRef, LineageItem, SourceUploadRef } from '@/api/types'
import { getBatchModeLabel } from '@/utils/batchTitle'
import {
  VERSION_STATUS_META,
  formatActorLabel,
  formatActorTitle,
  formatDateTime,
  isInternalRuleCode,
} from '@/utils/format'
import PagedRows from '@/components/PagedRows.vue'
import {
  CONTRACT_ROOT_KEY,
  DELIVERY_ROOT_KEY,
  canViewContractSnapshot,
  canViewDeliverySnapshot,
  snapshotFileId,
  snapshotName,
  type PackageFileItem,
} from './reportPackageModel'

const props = defineProps<{
  detail: AuditDetailResponse
  auditId: string
  open: boolean
  isSharedWorkspace: boolean
  selectionCountsSummary: string
  sourceArchiveNames: string[]
  lineage: LineageItem[]
  effectiveContractCount: number
  effectiveMaterialCount: number
  contractFiles: PackageFileItem[]
  deliveryFiles: PackageFileItem[]
  rawZipContainers: AuditSnapshotFileRef[]
  downloadingId: string
}>()

const emit = defineEmits<{
  'update:open': [value: boolean]
  'go-audit': [id: string]
  'select-directory': [dirKey: string]
  'open-snapshot': [item: AuditSnapshotFileRef]
  'download-snapshot': [fileId: string, name: string]
  'select-file': [uid: string]
}>()

function displayLinkLabel(rawLabel: string | null | undefined, fallback: string): string {
  const trimmed = (rawLabel ?? '').trim()
  return !trimmed || isInternalRuleCode(trimmed) ? fallback : trimmed
}

const ruleVersionTags = computed(() =>
  (props.detail.rule_versions ?? []).map((rv, idx) => {
    const vs = rv.status ? VERSION_STATUS_META[rv.status] : undefined
    const scope =
      rv.selection_mode === 'explicit'
        ? '按需选取 · ' +
          (props.detail.points ?? []).filter((p) => p.version_id === (rv.version_id || rv.id)).length +
          ' 项'
        : ''
    const joined = [rv.tag_name, rv.name, scope].filter(Boolean).join(' · ')
    return {
      key: rv.version_id || rv.id || String(idx),
      label: joined || displayLinkLabel(rv.version_id || rv.id, '规则版本'),
      statusLabel: vs?.label ?? '',
    }
  }),
)

const ruleMetaSummary = computed(() => {
  if (!ruleVersionTags.value.length) return '全局必审规则'
  if (ruleVersionTags.value.length === 1) return `规则 ${ruleVersionTags.value[0]?.label}`
  return `${ruleVersionTags.value[0]?.label} 等 ${ruleVersionTags.value.length} 组规则`
})

const sourceUploads = computed(() =>
  (props.detail.source_upload_operations ?? []).map((s: string | SourceUploadRef) =>
    typeof s === 'string'
      ? { id: s, label: displayLinkLabel(s, '关联上传批次'), purged: false, deleted: false }
      : {
          id: s.id,
          label: displayLinkLabel(s.title, '关联上传批次'),
          purged: Boolean(s.is_purged),
          deleted: Boolean(s.is_deleted),
        },
  ),
)

const childAudits = computed(() =>
  (props.detail.child_audits ?? []).map((c) =>
    typeof c === 'string'
      ? { id: c, title: displayLinkLabel(c, '衍生子报告'), purged: false }
      : {
          id: c.id,
          title: displayLinkLabel(c.title, '衍生子报告'),
          purged: Boolean(c.is_purged),
        },
  ),
)

const fileGroups = computed(() => [
  {
    key: 'contracts',
    title: '合同依据清单',
    count: props.effectiveContractCount,
    rootKey: CONTRACT_ROOT_KEY,
    files: props.contractFiles,
    emptyText: '本次未提交合同依据文件。',
    isDelivery: false,
  },
  {
    key: 'materials',
    title: '已审验收材料清单',
    count: props.effectiveMaterialCount,
    rootKey: DELIVERY_ROOT_KEY,
    files: props.deliveryFiles,
    emptyText: '暂无验收材料记录。',
    isDelivery: true,
  },
])
</script>

<template>
  <details
    class="report-params-collapse"
    data-report-params-collapse
    @toggle="emit('update:open', ($event.target as HTMLDetailsElement).open)"
  >
    <summary class="report-params-summary" data-report-params-summary>
      <span class="params-summary-left">
        <el-icon class="disclosure-chevron"><ArrowRight /></el-icon>
        <strong>审核参数、材料清单与版本谱系（点击展开）</strong>
      </span>
      <span class="params-summary-counts tabular-nums muted">
        {{ selectionCountsSummary }} · {{ ruleMetaSummary }}
      </span>
    </summary>

    <div v-if="open" class="report-params-body">
      <div class="params-meta-grid">
        <div class="meta-line">
          <span class="meta-k">执行时间：</span>
          <span class="tabular-nums">{{ formatDateTime(detail.finished_at || detail.created_at) }}</span>
          <span
            v-if="detail.finished_at && detail.created_at && detail.finished_at !== detail.created_at"
            class="muted tabular-nums"
          >
            （发起于 {{ formatDateTime(detail.created_at) }}）
          </span>
        </div>

        <div
          v-if="isSharedWorkspace"
          class="meta-line"
          data-report-detail-actor
          data-report-meta-actor
        >
          <span class="meta-k">操作人：</span>
          <span :title="formatActorTitle(detail.actor) || undefined">
            {{ formatActorTitle(detail.actor) || formatActorLabel(detail.actor) || '—' }}
          </span>
        </div>

        <div class="meta-line">
          <span class="meta-k">审核模型：</span>
          <template v-if="detail.model">
            <span>{{ detail.model.name || detail.model.model_id || '已配置模型' }}</span>
            <span v-if="detail.model.provider" class="muted">（{{ detail.model.provider }}）</span>
            <span v-if="detail.model.temperature != null" class="mono-text tabular-nums muted">
              T={{ detail.model.temperature }}
            </span>
            <span v-if="detail.model.max_tokens != null" class="mono-text tabular-nums muted">
              MaxTokens={{ detail.model.max_tokens }}
            </span>
          </template>
          <span v-else class="muted">—</span>
        </div>

        <div class="meta-line">
          <span class="meta-k">规则版本：</span>
          <template v-if="ruleVersionTags.length">
            <span v-for="rv in ruleVersionTags" :key="rv.key" class="meta-chip">
              <el-icon><CollectionTag /></el-icon>
              <span>{{ rv.label }}</span>
              <small v-if="rv.statusLabel" class="muted">({{ rv.statusLabel }})</small>
            </span>
          </template>
          <span v-else class="muted">全局必审规则</span>
        </div>

        <div v-if="detail.model?.audit_role" class="meta-line is-full-span">
          <span class="meta-k">冻结审核职责：</span>
          <details class="report-role-snapshot">
            <summary>{{ detail.model.audit_role.name || '查看冻结职责正文' }}</summary>
            <p>{{ detail.model.audit_role.content }}</p>
          </details>
        </div>

        <div v-if="sourceArchiveNames.length" class="meta-line">
          <span class="meta-k">来源业务包：</span>
          <span class="meta-source-archives">{{ sourceArchiveNames.join('、') }}</span>
        </div>

        <div v-if="sourceUploads.length" class="meta-line">
          <span class="meta-k">上传来源批次：</span>
          <template v-for="s in sourceUploads" :key="s.id">
            <span v-if="s.purged" class="muted">已彻底删除</span>
            <router-link
              v-else
              :to="{ path: '/records', query: { record_id: s.id } }"
              class="report-link"
            >
              <el-icon><Link /></el-icon>
              <span>{{ s.label }}</span>
            </router-link>
          </template>
        </div>

        <div class="meta-line">
          <span class="meta-k">父报告：</span>
          <template v-if="detail.parent_audit">
            <span v-if="detail.parent_audit.is_purged" class="muted">父记录已彻底删除</span>
            <span v-else-if="detail.parent_audit.is_deleted" class="muted">
              {{ displayLinkLabel(detail.parent_audit.title, '父审核报告') }}（回收站）
            </span>
            <router-link v-else :to="`/audits/${detail.parent_audit.id}`" class="report-link">
              <el-icon><Link /></el-icon>
              <span>{{ displayLinkLabel(detail.parent_audit.title, '查看父审核报告') }}</span>
            </router-link>
          </template>
          <span v-else class="muted">无（首次审核）</span>
        </div>

        <div v-if="childAudits.length" class="meta-line">
          <span class="meta-k">衍生子报告：</span>
          <template v-for="c in childAudits" :key="c.id">
            <span v-if="c.purged" class="muted">已彻底删除</span>
            <router-link v-else :to="`/audits/${c.id}`" class="report-link">
              <el-icon><Link /></el-icon>
              <span>{{ c.title }}</span>
            </router-link>
          </template>
        </div>

        <div v-if="lineage.length" class="meta-line is-full-span">
          <span class="meta-k">版本谱系链：</span>
          <div class="lineage-inline">
            <button
              v-for="item in lineage"
              :key="item.id"
              type="button"
              class="lineage-node"
              :class="{ 'is-current': item.id === auditId }"
              :disabled="item.is_purged || item.id === auditId"
              @click="!item.is_purged && emit('go-audit', item.id)"
            >
              <span>
                {{ getBatchModeLabel(item.mode) }}：{{
                  item.is_purged ? '已彻底删除' : displayLinkLabel(item.title, '关联报告')
                }}
              </span>
            </button>
          </div>
        </div>

        <div v-if="detail.notes" class="meta-line is-full-span">
          <span class="meta-k">任务备注：</span>
          <span>{{ detail.notes }}</span>
        </div>
      </div>

      <div class="params-files-section">
        <div v-for="grp in fileGroups" :key="grp.key" class="params-files-group">
          <div class="params-files-head">
            <strong>{{ grp.title }}（<span class="tabular-nums">{{ grp.count }}</span> 份）</strong>
            <div class="params-files-head-links">
              <template v-if="grp.isDelivery && rawZipContainers.length">
                <button
                  v-for="zc in rawZipContainers"
                  :key="snapshotFileId(zc) || snapshotName(zc)"
                  type="button"
                  class="report-link-btn"
                  :disabled="!snapshotFileId(zc) || downloadingId === snapshotFileId(zc)"
                  @click="emit('download-snapshot', snapshotFileId(zc), snapshotName(zc))"
                >
                  <el-icon><Download /></el-icon>
                  <span>下载来源包（{{ snapshotName(zc) }}）</span>
                </button>
              </template>
              <button
                v-if="grp.files.length"
                type="button"
                class="report-link-btn"
                @click="emit('select-directory', grp.rootKey)"
              >
                在目录核查中查看 ›
              </button>
            </div>
          </div>

          <PagedRows
            v-if="grp.files.length"
            :key="`${detail.id}:params-${grp.key}`"
            :items="grp.files"
            v-slot="{ rows }"
          >
            <ul class="params-file-list">
              <li v-for="f in rows" :key="f.uid" class="params-file-row">
                <div class="params-file-main">
                  <span class="file-icon" :class="`ext-${f.extKey}`" aria-hidden="true">{{ f.extLabel }}</span>
                  <span class="params-file-name" :title="f.canonicalFullPath">{{ f.name }}</span>
                  <span
                    v-if="grp.isDelivery && f.dispositionBadge"
                    class="disp-badge"
                    :class="f.dispositionBadge.cls"
                  >
                    <span>{{ f.dispositionBadge.label }}</span>
                  </span>
                  <span class="muted tabular-nums">{{
                    grp.isDelivery ? f.shortVolumeText : f.resolvedReadability.summaryText
                  }}</span>
                </div>
                <div class="params-file-actions">
                  <button
                    v-if="grp.isDelivery ? canViewDeliverySnapshot(f) : canViewContractSnapshot(f)"
                    type="button"
                    class="report-link-btn"
                    @click="emit('open-snapshot', f.raw)"
                  >
                    查看快照
                  </button>
                  <button
                    type="button"
                    class="report-link-btn"
                    :disabled="!f.fileId || downloadingId === f.fileId"
                    @click="emit('download-snapshot', f.fileId, f.name)"
                  >
                    下载原件
                  </button>
                  <button
                    type="button"
                    class="report-link-btn"
                    @click="emit('select-file', f.uid)"
                  >
                    定位详情 ›
                  </button>
                </div>
              </li>
            </ul>
          </PagedRows>
          <p v-else class="muted params-empty-note">{{ grp.emptyText }}</p>
        </div>
      </div>
    </div>
  </details>
</template>

<style scoped>
.report-params-collapse {
  margin-top: 4px;
  border: 1px solid var(--c-line, #dce2e7);
  border-radius: 5px;
  background: #ffffff;
  overflow: hidden;
}
.report-params-summary {
  list-style: none;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  padding: 10px 14px;
  background: #fafbfc;
  font-size: 12.5px;
  color: var(--c-ink, #233245);
  cursor: pointer;
  user-select: none;
}
.report-params-summary::-webkit-details-marker {
  display: none;
}
.report-params-summary:hover {
  background: #f2f6fa;
}
.params-summary-left {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: var(--c-blue, var(--brand-primary, #284b9a));
}
.params-summary-counts {
  font-size: 12px;
}
.report-params-collapse[open] > .report-params-summary {
  border-bottom: 1px solid var(--c-line, #dce2e7);
}
.report-params-collapse[open] > .report-params-summary .disclosure-chevron {
  transform: rotate(90deg);
}
.report-params-body {
  padding: 14px 16px;
  display: flex;
  flex-direction: column;
  gap: 16px;
  font-size: 12.5px;
}
.params-meta-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px 18px;
}
.params-meta-grid .meta-line.is-full-span {
  grid-column: 1 / -1;
}
.params-files-section {
  border-top: 1px solid var(--c-soft, #edf1f4);
  padding-top: 14px;
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.params-files-group {
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.params-files-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  flex-wrap: wrap;
}
.params-files-head-links {
  display: inline-flex;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
}
.params-file-list {
  margin: 0;
  padding: 0;
  list-style: none;
  border: 1px solid var(--c-line, #dce2e7);
  border-radius: 4px;
  overflow: hidden;
}
.params-file-row {
  padding: 7px 12px;
  border-bottom: 1px solid var(--c-soft, #edf1f4);
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  flex-wrap: wrap;
}
.params-file-row:last-child {
  border-bottom: 0;
}
.params-file-main {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  flex: 1 1 260px;
}
.params-file-name {
  font-weight: 550;
  color: var(--c-ink, #233245);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.params-file-actions {
  display: inline-flex;
  align-items: center;
  gap: 12px;
  flex: none;
}
.params-empty-note {
  margin: 0;
  font-size: 12px;
}
.meta-line {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}
.meta-k {
  color: var(--c-muted, #586878);
}
.meta-source-archives {
  color: var(--c-ink, #233245);
  overflow-wrap: anywhere;
  word-break: break-word;
}
.meta-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 1px 6px;
  border-radius: 3px;
  background: var(--c-soft, #edf1f4);
  color: var(--c-ink, #233245);
}
.report-link {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  color: var(--c-blue, var(--brand-primary, #284b9a));
  text-decoration: none;
}
.report-link:hover {
  text-decoration: underline;
}
.report-role-snapshot {
  min-width: 0;
}
.report-role-snapshot summary {
  cursor: pointer;
  overflow-wrap: anywhere;
}
.report-role-snapshot p {
  margin: 6px 0;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.lineage-inline {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 2px;
}
.lineage-node {
  appearance: none;
  border: 1px solid var(--c-line, #dce2e7);
  background: #f6f8fa;
  border-radius: 4px;
  padding: 3px 8px;
  font: inherit;
  font-size: 11.5px;
  color: var(--c-ink, #233245);
  cursor: pointer;
}
.lineage-node.is-current {
  border-color: #a6c5de;
  background: #edf5fb;
  color: var(--c-blue, var(--brand-primary, #284b9a));
  font-weight: 600;
}
@media (max-width: 800px) {
  .params-meta-grid {
    grid-template-columns: 1fr;
  }
}
</style>
