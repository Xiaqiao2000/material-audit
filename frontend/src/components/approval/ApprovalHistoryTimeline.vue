<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { ArrowRight, Clock, Download, Reading, View, WarningFilled } from '@element-plus/icons-vue'
import ListPagination from '@/components/ListPagination.vue'
import { useListPage } from '@/utils/listPagination'
import { formatManualReviewLocations } from '@/utils/readability'
import { downloadApprovalFile, getApprovalDetail } from '@/api/approvals'
import { getErrorMessage as errMsg } from '@/api/http'
import type { ApprovalDetail, ApprovalExceptionItem, ApprovalFileItem } from '@/api/types'
import { formatActorLabel, formatDateTime, isInternalRuleCode } from '@/utils/format'
import {
  formatApprovalHistoryAction,
  formatApprovalStageLabel,
  formatDecisionActionLabel,
  getApprovalStatusMeta,
  isApprovalOpen,
  isExceptionOverdue,
  type ClassifiedApprovalFiles,
} from '@/utils/approval'

const props = withDefaults(
  defineProps<{
    section: 'snapshot-meta' | 'history'
    detail: ApprovalDetail
    approvalId: string
    classifiedFiles?: ClassifiedApprovalFiles
    sealedExceptions?: ApprovalExceptionItem[]
    prevDrawerOpen?: boolean
  }>(),
  { sealedExceptions: () => [], prevDrawerOpen: false },
)

const emit = defineEmits<{
  'open-snapshot': [fileId?: string]
  'update:prevDrawerOpen': [visible: boolean]
}>()

const downloadingFileId = ref('')
const prevLoading = ref(false)
const prevError = ref('')
const prevDetail = ref<ApprovalDetail | null>(null)
let prevReqSeq = 0

const snapshotFiles = computed<ApprovalFileItem[]>(() => props.detail.files ?? [])

const sealedPage = useListPage(() => props.sealedExceptions, [() => props.approvalId])
const actualFilesPage = useListPage(() => props.classifiedFiles?.actualFiles ?? [], [() => props.approvalId])
const historyPage = useListPage(() => props.detail.history ?? [], [() => props.approvalId])
const priorDecisionsPage = useListPage(() => Object.entries(prevDetail.value?.decisions ?? {}), [() => prevDetail.value?.id])
const priorLedgerPage = useListPage(() => prevDetail.value?.exceptions ?? [], [() => prevDetail.value?.id])
const priorHistoryPage = useListPage(() => prevDetail.value?.history ?? [], [() => prevDetail.value?.id])

function priorDisplayTitle(ex: ApprovalExceptionItem): string {
  if (ex.title?.trim()) return ex.title.trim()
  return ex.item_key && !isInternalRuleCode(ex.item_key) ? ex.item_key : '历史未结例外承诺'
}

function prevItemTitle(key: string): string {
  const found = prevDetail.value?.items?.find((it) => it.key === key)
  return found?.title || (isInternalRuleCode(key) ? '历史审核项' : key)
}

async function handleDirectFileDownload(file: ApprovalFileItem): Promise<void> {
  if (!props.detail.id || !file.id) return
  downloadingFileId.value = file.id
  try {
    await downloadApprovalFile(props.detail.id, file.id, file.name)
  } catch (e) {
    ElMessage.error(errMsg(e, '下载快照文件失败'))
  } finally {
    downloadingFileId.value = ''
  }
}

async function loadPreviousDetail(): Promise<void> {
  const prevId = props.detail.previous_id
  if (!prevId || prevDetail.value?.id === prevId) return
  const seq = ++prevReqSeq
  prevLoading.value = true
  prevError.value = ''
  prevDetail.value = null
  try {
    const res = await getApprovalDetail(prevId)
    if (seq === prevReqSeq) prevDetail.value = res
  } catch (e) {
    if (seq === prevReqSeq) prevError.value = errMsg(e, '读取上一版审批详情失败')
  } finally {
    if (seq === prevReqSeq) prevLoading.value = false
  }
}

watch(() => props.approvalId, () => {
  prevReqSeq++
  prevDetail.value = null
  prevLoading.value = false
  prevError.value = ''
  downloadingFileId.value = ''
})

watch(() => props.prevDrawerOpen, (open) => {
  if (props.section === 'history' && open) void loadPreviousDetail()
})

onBeforeUnmount(() => {
  prevReqSeq++
})
</script>

<template>
  <!-- 1. Snapshot Metadata: Sealed Exceptions Ledger & Snapshot Files Strip -->
  <template v-if="section === 'snapshot-meta'">
    <section
      v-if="!isApprovalOpen(detail.status) && sealedExceptions.length > 0"
      class="surface-card"
      data-sealed-exceptions-panel
    >
      <div class="surface-card-header">
        <h2 class="surface-card-title">
          <el-icon><WarningFilled /></el-icon>
          <span>本次签批关联项目例外台账结果（{{ sealedExceptions.length }} 项）</span>
        </h2>
      </div>
      <div class="sealed-exceptions-grid">
        <div v-for="ex in sealedPage.rows" :key="ex.id" class="sealed-ex-row">
          <div class="sealed-ex-head">
            <span class="swiss-chip" :class="ex.status === 'closed' ? 'is-pass' : 'is-missing'">
              {{ ex.status === 'closed' ? '已核销关闭' : '未结开放（Open）' }}
            </span>
            <span v-if="isExceptionOverdue(ex)" class="swiss-chip is-fail">已超期</span>
            <strong>{{ priorDisplayTitle(ex) }}</strong>
            <span class="swiss-chip is-neutral">{{ formatApprovalStageLabel(ex.stage) }}</span>
            <span v-if="ex.owner || ex.due" class="mono-text sealed-owner-due">
              责任人：{{ ex.owner || '—' }} · 期限：{{ ex.due || '—' }}
            </span>
          </div>
          <p v-if="ex.note" class="sealed-ex-note">{{ ex.note }}</p>
        </div>
      </div>
      <ListPagination v-model:page="sealedPage.page" v-model:size="sealedPage.size" :total="sealedPage.total" />
    </section>

    <details v-if="classifiedFiles" class="surface-card files-strip-panel" data-approval-files-panel>
      <summary class="files-strip-header">
        <el-icon><Reading /></el-icon> 送审快照
        <span>验收材料 {{ classifiedFiles.materialFiles.length }} 份</span>
        <span>合同依据 {{ classifiedFiles.contractFiles.length }} 份</span>
        <span v-if="classifiedFiles.archiveFiles.length">来源压缩包 {{ classifiedFiles.archiveFiles.length }} 个</span>
      </summary>
      <div v-if="snapshotFiles.length === 0" class="empty-placeholder">当前审批单未包含快照文件记录</div>

      <template v-else>
        <div v-if="classifiedFiles.actualFiles.length > 0" class="files-group-block" data-snapshot-actual-files-group>
          <div class="files-group-heading">
            实际审阅文件（验收材料 {{ classifiedFiles.materialFiles.length }} 份 / 合同依据
            {{ classifiedFiles.contractFiles.length }} 份）
          </div>
          <div class="snapshot-files-grid">
            <div
              v-for="file in actualFilesPage.rows"
              :key="file.id"
              class="snapshot-file-chip-card"
              :data-snapshot-file-item="file.id"
            >
              <div class="sf-main" @click="emit('open-snapshot', file.id)">
                <span class="swiss-chip" :class="file.type === 'contracts' ? 'is-brand' : 'is-neutral'">
                  {{ file.type === 'contracts' ? '合同依据' : '验收材料' }}
                </span>
                <div class="sf-name-stack">
                  <span class="sf-name" :title="file.archive_path || file.name">{{ file.name }}</span>
                  <span v-if="file.archive_name" class="sf-source-pkg" :title="file.archive_name">
                    来源包：{{ file.archive_name }}
                  </span>
                </div>
                <span v-if="formatManualReviewLocations(file)" class="swiss-chip is-doubt">
                  {{ formatManualReviewLocations(file) }}待人工复核
                </span>
              </div>
              <div class="sf-actions">
                <el-button size="small" link type="primary" :icon="View" @click="emit('open-snapshot', file.id)">
                  审阅
                </el-button>
                <el-button
                  size="small"
                  link
                  :icon="Download"
                  :loading="downloadingFileId === file.id"
                  @click="handleDirectFileDownload(file)"
                >
                  下载
                </el-button>
              </div>
            </div>
          </div>
          <ListPagination
            v-model:page="actualFilesPage.page"
            v-model:size="actualFilesPage.size"
            :total="actualFilesPage.total"
          />
        </div>

        <div
          v-if="classifiedFiles.archiveFiles.length > 0"
          class="files-group-block is-archive-retention-block"
          data-snapshot-archive-files-group
        >
          <div class="files-group-heading is-muted">
            来源压缩包（原包留档 {{ classifiedFiles.archiveFiles.length }} 个 · 原包留档 · 仅供下载核查）
          </div>
          <div class="snapshot-files-grid">
            <div
              v-for="arch in classifiedFiles.archiveFiles"
              :key="arch.id"
              class="snapshot-file-chip-card is-archive-card"
              :data-snapshot-file-item="arch.id"
            >
              <div class="sf-main" @click="emit('open-snapshot', arch.id)">
                <span class="swiss-chip is-incomplete">原包留档 · 仅供下载核查</span>
                <span class="sf-name" :title="arch.name">{{ arch.name }}</span>
                <span
                  v-if="typeof arch.snapshot_member_count === 'number' && arch.snapshot_member_count > 0"
                  class="sf-member-count tabular-nums"
                >
                  含 {{ arch.snapshot_member_count }} 份成员
                </span>
              </div>
              <div class="sf-actions">
                <el-button
                  size="small"
                  link
                  :icon="Download"
                  :loading="downloadingFileId === arch.id"
                  @click="handleDirectFileDownload(arch)"
                >
                  下载原包
                </el-button>
              </div>
            </div>
          </div>
        </div>
      </template>
    </details>
  </template>

  <!-- 2. Approval History Timeline & Previous Version Compare Drawer -->
  <template v-else-if="section === 'history'">
    <section class="surface-card history-panel" data-approval-history>
      <div class="surface-card-header">
        <h2 class="surface-card-title">
          <el-icon><Clock /></el-icon>
          <span>签批与流转留痕（{{ detail.history?.length ?? 0 }} 条）</span>
        </h2>
      </div>

      <div v-if="!detail.history?.length" class="empty-placeholder">暂无流转历史记录</div>

      <ol v-else class="history-timeline">
        <li v-for="(h, hIdx) in historyPage.rows" :key="`${h.at}:${h.action}:${hIdx}`" class="history-item">
          <div class="history-dot" />
          <div class="history-card">
            <div class="history-head">
              <strong class="history-action">{{ formatApprovalHistoryAction(h.action) }}</strong>
              <span class="history-actor">操作人：{{ formatActorLabel(h.actor) || '系统' }}</span>
              <span v-if="h.assignee_name" class="swiss-chip is-brand">当前指派：{{ h.assignee_name }}</span>
              <span class="mono-text tabular-nums history-time">{{ formatDateTime(h.at) }}</span>
            </div>
            <p v-if="h.note" class="history-note">{{ h.note }}</p>
          </div>
        </li>
      </ol>
      <ListPagination v-model:page="historyPage.page" v-model:size="historyPage.size" :total="historyPage.total" />
    </section>

    <el-drawer
      :model-value="prevDrawerOpen"
      title="对照上一版审批记录"
      size="660px"
      append-to-body
      data-previous-approval-drawer
      @update:model-value="(v: boolean) => emit('update:prevDrawerOpen', v)"
    >
      <div v-loading="prevLoading" class="prev-drawer-body">
        <div v-if="prevError" class="swiss-callout is-danger" role="alert"><span>{{ prevError }}</span></div>

        <template v-else-if="prevDetail">
          <div class="prev-summary-card">
            <div class="prev-summary-head">
              <span class="detail-status-seal is-compact" :class="getApprovalStatusMeta(prevDetail).sealClass">
                {{ getApprovalStatusMeta(prevDetail).label }}
              </span>
              <span class="swiss-chip is-neutral">{{ formatApprovalStageLabel(prevDetail.scope_stage) }}</span>
              <router-link
                :to="`/approvals/${encodeURIComponent(prevDetail.id)}`"
                class="open-prev-link"
                @click="emit('update:prevDrawerOpen', false)"
              >
                打开完整审批单 <el-icon><ArrowRight /></el-icon>
              </router-link>
            </div>
            <h3 class="prev-title">{{ prevDetail.title }}</h3>
            <div class="prev-meta-line">
              <span>提交人：{{ formatActorLabel(prevDetail.submitter) || '—' }}</span>
              <span>·</span>
              <span>审批责任：{{ getApprovalStatusMeta(prevDetail).assigneeText }}</span>
              <span>·</span>
              <span class="mono-text">{{ formatDateTime(prevDetail.updated_at || prevDetail.created_at) }}</span>
            </div>
            <div v-if="prevDetail.note" class="quote-box">
              <strong>上一版总体签批意见：</strong>{{ prevDetail.note }}
            </div>
          </div>

          <div class="prev-section">
            <h4 class="prev-sec-title">上一版逐项复核处置记录</h4>
            <div v-if="!prevDetail.decisions || Object.keys(prevDetail.decisions).length === 0" class="prev-empty-note">
              上一版无显式登记的逐项改判/整改处置记录
            </div>
            <div v-else class="prev-decisions-list">
              <div v-for="[pKey, pDec] in priorDecisionsPage.rows" :key="pKey" class="prev-dec-card">
                <div class="prev-dec-head">
                  <span
                    class="swiss-chip"
                    :class="pDec.action === 'verified' ? 'is-pass' : pDec.action === 'rectify' ? 'is-fail' : 'is-missing'"
                  >
                    {{ formatDecisionActionLabel(pDec.action) }}
                  </span>
                  <strong>{{ prevItemTitle(String(pKey)) }}</strong>
                  <span v-if="!isInternalRuleCode(String(pKey))" class="mono-text muted-key">{{ pKey }}</span>
                </div>
                <p v-if="pDec.note" class="prev-dec-note">{{ pDec.note }}</p>
              </div>
            </div>
            <ListPagination
              v-model:page="priorDecisionsPage.page"
              v-model:size="priorDecisionsPage.size"
              :total="priorDecisionsPage.total"
            />
          </div>

          <div v-if="prevDetail.exceptions?.length" class="prev-section">
            <h4 class="prev-sec-title">上一版关联项目例外记录</h4>
            <div class="prev-decisions-list">
              <div v-for="ex in priorLedgerPage.rows" :key="ex.id" class="prev-dec-card">
                <div class="prev-dec-head">
                  <span class="swiss-chip" :class="ex.status === 'closed' ? 'is-pass' : 'is-missing'">
                    {{ ex.status === 'closed' ? '已关闭' : '开放例外' }}
                  </span>
                  <strong>{{ priorDisplayTitle(ex) }}</strong>
                  <span class="swiss-chip is-neutral">{{ formatApprovalStageLabel(ex.stage) }}</span>
                </div>
                <p v-if="ex.note" class="prev-dec-note">{{ ex.note }}</p>
              </div>
            </div>
            <ListPagination
              v-model:page="priorLedgerPage.page"
              v-model:size="priorLedgerPage.size"
              :total="priorLedgerPage.total"
            />
          </div>

          <div v-if="prevDetail.history?.length" class="prev-section">
            <h4 class="prev-sec-title">上一版流转历史</h4>
            <div class="prev-decisions-list">
              <div v-for="(ph, idx) in priorHistoryPage.rows" :key="idx" class="prev-dec-card">
                <div class="prev-dec-head">
                  <strong>{{ formatApprovalHistoryAction(ph.action) }}</strong>
                  <span>{{ formatActorLabel(ph.actor) || '系统' }}</span>
                  <span class="mono-text muted-key">{{ formatDateTime(ph.at) }}</span>
                </div>
                <p v-if="ph.note" class="prev-dec-note">{{ ph.note }}</p>
              </div>
            </div>
            <ListPagination
              v-model:page="priorHistoryPage.page"
              v-model:size="priorHistoryPage.size"
              :total="priorHistoryPage.total"
            />
          </div>
        </template>
      </div>
    </el-drawer>
  </template>
</template>

<style scoped>
.sealed-exceptions-grid, .prev-section, .prev-decisions-list { display: flex; flex-direction: column; gap: 8px; }
.sealed-ex-row { padding: 10px 12px; border: 1px solid var(--border-light); border-radius: var(--radius-sm); background: var(--bg-subtle); }
.sealed-ex-head, .prev-summary-head, .prev-meta-line, .prev-dec-head { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.sealed-owner-due, .history-time, .muted-key { margin-left: auto; font-size: 12px; color: var(--text-muted); }
.sealed-owner-due { color: var(--text-secondary); }
.sealed-ex-note { margin: 6px 0 0; font-size: 12.5px; color: var(--text-secondary); }

.files-strip-panel { padding: 10px 16px; }
.files-strip-header { cursor: pointer; font-weight: 600; color: var(--brand-primary); }
.files-strip-header span { margin-left: 12px; color: var(--text-secondary); font-weight: 400; }
.files-strip-panel[open] .files-strip-header { margin-bottom: 12px; }
.files-group-block + .files-group-block { margin-top: 12px; padding-top: 12px; border-top: 1px dashed var(--border-light); }
.files-group-heading { font-size: 12px; font-weight: 700; color: var(--text-secondary); margin-bottom: 8px; }
.files-group-heading.is-muted { color: var(--text-muted); }
.snapshot-files-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(290px, 1fr)); gap: 8px; }
.snapshot-file-chip-card { display: flex; align-items: center; justify-content: space-between; gap: 8px; padding: 7px 10px; background: var(--bg-subtle); border: 1px solid var(--border-light); border-radius: var(--radius-sm); }
.snapshot-file-chip-card.is-archive-card { background: #F7F8FA; border-style: dashed; }
.sf-main { display: flex; align-items: center; gap: 7px; min-width: 0; cursor: pointer; }
.sf-name-stack { display: flex; flex-direction: column; min-width: 0; }
.sf-name { font-size: 12.5px; font-weight: 600; color: var(--text-primary); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.sf-source-pkg, .sf-member-count { font-size: 11px; color: var(--text-muted); white-space: nowrap; }
.sf-source-pkg { overflow: hidden; text-overflow: ellipsis; }
.sf-main:hover .sf-name { color: var(--brand-primary); text-decoration: underline; }
.sf-actions { display: inline-flex; align-items: center; gap: 4px; flex-shrink: 0; }

.history-timeline { list-style: none; margin: 0; padding: 0 0 0 12px; border-left: 2px solid var(--border-light); display: flex; flex-direction: column; gap: 10px; }
.history-item { position: relative; padding-left: 14px; }
.history-dot { position: absolute; left: -18px; top: 13px; width: 10px; height: 10px; border-radius: 50%; background: var(--brand-primary); border: 2px solid var(--bg-surface); }
.history-card { padding: 9px 12px; background: var(--bg-subtle); border: 1px solid var(--border-light); border-radius: var(--radius-sm); }
.history-head { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; font-size: 13px; }
.history-action { color: var(--text-primary); }
.history-actor { color: var(--text-secondary); font-size: 12.5px; }
.history-note { margin: 6px 0 0; font-size: 12.5px; color: var(--text-primary); line-height: 1.55; white-space: pre-wrap; word-break: break-word; }

.prev-drawer-body { display: flex; flex-direction: column; gap: 16px; }
.prev-summary-card { padding: 12px 14px; background: var(--bg-subtle); border: 1px solid var(--border-light); border-radius: var(--radius-sm); display: flex; flex-direction: column; gap: 8px; }
.detail-status-seal { display: inline-flex; align-items: center; gap: 8px; align-self: flex-start; padding: 4px 10px; border-radius: var(--radius-sm); font-size: 12.5px; font-weight: 700; line-height: 1.35; border: 1.5px solid var(--border-light); }
.detail-status-seal.is-seal-approved { background: #16653E; color: #FFFFFF; border-color: #114F31; }
.detail-status-seal.is-seal-exception { background: #FEF3C7; color: #92400E; border-color: #D97706; }
.detail-status-seal.is-seal-assign { background: var(--status-missing-bg); color: var(--status-missing); border-color: var(--status-missing-bd); }
.detail-status-seal.is-seal-pending { background: var(--brand-primary-soft); color: var(--brand-primary); border-color: var(--brand-primary-border); }
.detail-status-seal.is-seal-returned { background: var(--status-fail-bg); color: var(--status-fail); border-color: var(--status-fail-bd); }
.detail-status-seal.is-seal-muted { background: var(--bg-subtle); color: var(--text-muted); border-color: var(--border-light); }
.open-prev-link { margin-left: auto; display: inline-flex; align-items: center; gap: 3px; font-size: 12.5px; font-weight: 600; color: var(--brand-primary); text-decoration: none; }
.open-prev-link:hover { text-decoration: underline; }
.prev-title { margin: 0; font-size: 15px; color: var(--text-primary); }
.prev-meta-line { font-size: 12px; color: var(--text-secondary); }
.prev-sec-title { margin: 0; font-size: 13.5px; font-weight: 700; color: var(--text-primary); }
.prev-empty-note { font-size: 12.5px; color: var(--text-muted); }
.prev-dec-card { padding: 9px 12px; border: 1px solid var(--border-light); border-radius: var(--radius-sm); background: var(--bg-surface); }
.prev-dec-head { font-size: 12.5px; }
.prev-dec-note { margin: 5px 0 0; font-size: 12.5px; color: var(--text-secondary); white-space: pre-wrap; word-break: break-word; }
</style>
