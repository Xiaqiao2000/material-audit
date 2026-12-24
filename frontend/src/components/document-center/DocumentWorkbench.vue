<script setup lang="ts">
import AuditModelDiagnostics from '@/components/AuditModelDiagnostics.vue'
import TaskProgress from '@/components/TaskProgress.vue'
import TableCells from '@/components/TableCells.vue'
import TableScorePanel from '@/components/TableScorePanel.vue'
import { pollTaskRead, retryableProgressError } from '@/utils/parseProgress'
import { startPoller } from '@/utils/polling'
import ListPagination from '@/components/ListPagination.vue'
import { DEFAULT_LIST_PAGE_SIZE, useListPage } from '@/utils/listPagination'
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import {
  centerGet,
  centerWrite,
  documentConclusionLabel,
  downloadReviewOriginal,
  statuses,
  type CenterDocument,
  type Project,
  type Review,
} from '@/api/documentCenter'
import { getMaterialText, downloadMaterial } from '@/api/materials'
import { getApprovalDetail, listApprovalProjects } from '@/api/approvals'
import { listModels } from '@/api/models'
import { ApiError, showErrorToast } from '@/api/http'
import type {
  ApprovalDetail,
  ApprovalProjectItem,
  ApprovalSourceResponse,
  MaterialTextPage,
  ModelConfigItem,
} from '@/api/types'
import { createIdempotencyKey } from '@/utils/idempotency'
import ApprovalSourceCard from '@/components/approvals/ApprovalSourceCard.vue'
import { formatManualReviewLocations, isWordDocument } from '@/utils/readability'

const props = defineProps<{ id: string; projects: Project[]; reviewId?: string; supersedesId?: string }>()
const configOpen = ref(false)
const original = ref<ApprovalDetail>()
const replacementReview = ref('')
const emit = defineEmits<{ changed: [] }>()
const doc = ref<CenterDocument>(),
  models = ref<ModelConfigItem[]>([]),
  formalProjects = ref<ApprovalProjectItem[]>([])
const mergedProjects = computed(() => {
  const map = new Map<string, { id: string; name: string }>()
  for (const p of props.projects) {
    if (p.id) map.set(p.id, { id: p.id, name: p.name })
  }
  for (const fp of formalProjects.value) {
    if (fp.id && !map.has(fp.id)) {
      map.set(fp.id, { id: fp.id, name: fp.name })
    }
  }
  return Array.from(map.values())
})
const prompt = ref(''),
  project = ref(''),
  model = ref(''),
  selectedReview = ref(''),
  review = ref<Review>()
const loadError = ref('')
const documentOffline = ref(false)
const reviewOffline = ref(false)
const parseOffline = ref(false)
const busy = ref(false),
  text = ref<MaterialTextPage>(),
  textError = ref(''),
  textLoading = ref(false),
  textPage = ref(1),
  textSize = ref(DEFAULT_LIST_PAGE_SIZE),
  tab = ref('审核工作台')
const isParsed = computed(() => ['parsed', 'parsed_with_warning'].includes(doc.value?.parse_status ?? ''))
const isRunning = computed(() => ['queued', 'running'].includes(doc.value?.status ?? ''))
const showReviewDiagnostics = computed(() => {
  const current = review.value
  if (!current?.id) return false
  return (
    ['failed', 'partial_success', 'interrupted'].includes(current.status) ||
    current.report?.table_review?.state === 'pending' ||
    Boolean(current.error_message) ||
    (current.model_issues?.length ?? 0) > 0 ||
    (current.model_retries ?? 0) > 0
  )
})
const reviewDiagnosticsDefaultOpen = computed(() => {
  const current = review.value
  if (!current) return false
  return (
    ['failed', 'partial_success', 'interrupted'].includes(current.status) ||
    current.report?.table_review?.state === 'pending' ||
    Boolean(current.error_message)
  )
})
const findingsPage = useListPage(() => review.value?.report?.findings ?? [], [selectedReview])
const suggestionsPage = useListPage(() => review.value?.report?.suggestions ?? [], [selectedReview])
let textRequest = 0
let stopParsePoller: (() => void) | undefined
let alive = true,
  stopReviewPoller: (() => void) | undefined,
  reviewSeq = 0
let documentSeq = 0
const promptInput = ref<HTMLTextAreaElement>()
let submitKey = '',
  submitSignature = ''
function clearTimer() {
  stopReviewPoller?.()
  stopReviewPoller = undefined
}
function clearParsePoller() {
  stopParsePoller?.()
  stopParsePoller = undefined
}
async function refreshDocument() {
  const seq = ++documentSeq
  const data = await centerGet<CenterDocument>('/documents/' + props.id)
  if (!alive || seq !== documentSeq) return
  doc.value = data
}
async function selectReview(id: string) {
  clearTimer()
  configOpen.value = !id
  const seq = ++reviewSeq
  selectedReview.value = id
  reviewOffline.value = false
  review.value = undefined
  ++textRequest
  text.value = undefined
  textError.value = ''
  textLoading.value = false
  textPage.value = 1
  if (tab.value === '提取文本') void loadText(1)
  if (!id) return
  await pollReview(id, seq)
}
function pollReview(id: string, seq: number): Promise<void> {
  clearTimer()
  return new Promise((resolve) => {
    let settled = false
    const settle = () => {
      if (!settled) {
        settled = true
        resolve()
      }
    }
    const stop = startPoller({
      intervalMs: 1100,
      onTick: async () => {
        try {
          const data = await centerGet<Review>('/reviews/' + id)
          if (!alive || seq !== reviewSeq) {
            settle()
            return false
          }
          reviewOffline.value = false
          review.value = data
          if (['queued', 'running'].includes(data.status)) {
            settle()
            return 1100
          }
          await refreshDocument()
          if (alive && seq === reviewSeq) emit('changed')
          settle()
          return false
        } catch (e) {
          if (!alive || seq !== reviewSeq) {
            settle()
            return false
          }
          if (retryableProgressError(e)) {
            reviewOffline.value = true
            settle()
            return 4000
          }
          reviewOffline.value = false
          showErrorToast(e)
          settle()
          return false
        }
      },
    })
    stopReviewPoller = () => {
      stop()
      settle()
    }
  })
}
function waitForParse(): Promise<void> {
  clearParsePoller()
  if (!alive) return Promise.resolve()
  return new Promise((resolve) => {
    let settled = false
    const settle = () => {
      if (!settled) {
        settled = true
        resolve()
      }
    }
    const stop = startPoller({
      intervalMs: 1100,
      onTick: async () => {
        if (!alive) {
          settle()
          return false
        }
        try {
          await refreshDocument()
          if (!alive) {
            settle()
            return false
          }
          parseOffline.value = false
          if (['queued', 'parsing'].includes(doc.value?.parse_status ?? '')) {
            settle()
            return 1100
          }
          if (tab.value === '提取文本') await loadText(1)
          if (alive) emit('changed')
          settle()
          return false
        } catch (e) {
          if (!alive) {
            settle()
            return false
          }
          if (retryableProgressError(e)) {
            parseOffline.value = true
            settle()
            return 4000
          }
          parseOffline.value = false
          showErrorToast(e)
          settle()
          return false
        }
      },
    })
    stopParsePoller = () => {
      stop()
      settle()
    }
  })
}
async function saveConfig() {
  await centerWrite('/documents/' + props.id, 'PUT', { prompt: prompt.value, project_id: project.value })
  await refreshDocument()
  emit('changed')
}
async function prepareNewReview(_projectId: string, approvalId?: string) {
  if (busy.value || !approvalId) return
  busy.value = true
  try {
    const prior = await getApprovalDetail(approvalId)
    if (!alive) return
    if (prior.source_kind !== 'document' || prior.document_id !== props.id || !prior.can_resubmit) {
      ElMessage.warning('原审批单不匹配或已重送，请查看当前文档的审核记录。')
      return
    }
    original.value = prior
    replacementReview.value = ''
    project.value = prior.project_id
  } catch (e) {
    if (alive) showErrorToast(e)
    return
  } finally {
    busy.value = false
  }
  tab.value = '审核工作台'
  await selectReview('')
  await nextTick()
  promptInput.value?.focus()
}
async function submit(run: boolean) {
  if (busy.value) return
  busy.value = true
  let resumeReview = ''
  if (run) {
    resumeReview = selectedReview.value
    clearTimer()
    reviewSeq++
  }
  try {
    await saveConfig()
    if (!alive) return
    if (!run) {
      ElMessage.success('文档设置已保存')
      return
    }
    const sig = JSON.stringify([model.value, prompt.value, project.value])
    if (!submitKey || sig !== submitSignature) {
      submitKey = createIdempotencyKey()
      submitSignature = sig
    }
    const data = await centerWrite<{ id: string }>(
      '/documents/' + props.id + '/reviews',
      'POST',
      { model_id: model.value },
      submitKey,
    )
    submitKey = ''
    resumeReview = ''
    if (alive) {
      if (original.value) replacementReview.value = data.id
      await selectReview(data.id)
      if (alive && selectedReview.value === data.id && (!review.value || ['queued', 'running'].includes(review.value.status)))
        await refreshDocument().catch(showErrorToast)
      if (alive) emit('changed')
    }
  } catch (e) {
    if (e instanceof ApiError && e.httpStatus >= 400 && e.httpStatus < 500 && ![408, 429].includes(e.httpStatus))
      submitKey = ''
    if (alive && resumeReview && selectedReview.value === resumeReview) void pollReview(resumeReview, ++reviewSeq)
    if (alive) showErrorToast(e)
  } finally {
    busy.value = false
  }
}
function changeTab(name: string | number) {
  if (name === '提取文本') void loadText(1)
}
function downloadOriginal() {
  if (!doc.value) return
  const request = selectedReview.value
    ? downloadReviewOriginal(selectedReview.value, doc.value.name)
    : downloadMaterial(doc.value.material_id, doc.value.name)
  void request.catch(showErrorToast)
}
async function loadText(p: number, size = textSize.value) {
  if (!doc.value) return
  const seq = ++textRequest
  textLoading.value = true
  textError.value = ''
  try {
    const params = { page: p, page_size: size }
    const data = selectedReview.value
      ? await centerGet<MaterialTextPage>('/reviews/' + encodeURIComponent(selectedReview.value) + '/text', params)
      : await getMaterialText(doc.value.material_id, params)
    if (!alive || seq !== textRequest) return
    text.value = data
    textSize.value = size
    textPage.value = p
  } catch (e) {
    if (alive && seq === textRequest) {
      text.value = undefined
      textError.value = e instanceof Error ? e.message : '加载提取文本失败，可下载原件核查。'
    }
  } finally {
    if (alive && seq === textRequest) textLoading.value = false
  }
}
async function onApprovalUpdated(res: ApprovalSourceResponse) {
  if (res.approval?.previous_id && res.approval.previous_id === original.value?.id) original.value = undefined
  if (!original.value && !busy.value && res.project_id && project.value === doc.value?.project_id && res.project_id !== project.value) {
    project.value = res.project_id
  }
  await refreshDocument().catch(() => undefined)
  emit('changed')
}
let stopInitialRead: (() => void) | undefined
onMounted(() => {
  stopInitialRead = pollTaskRead(() => Promise.all([
    centerGet<CenterDocument>('/documents/' + props.id),
    listModels(),
    listApprovalProjects().catch(() => [] as ApprovalProjectItem[]),
  ]), async ([data, configs, apList]) => {
    doc.value = data
    selectedReview.value = data.reviews?.some((r) => r.id === props.reviewId)
      ? props.reviewId!
      : data.latest_review_id || ''
    prompt.value = data.prompt
    project.value = data.project_id
    formalProjects.value = apList
    models.value = configs.filter((c) => c.enabled && c.capabilities.supports_text)
    model.value = models.value.find((c) => c.is_default_audit)?.id ?? models.value[0]?.id ?? ''
    if (props.supersedesId) await prepareNewReview('', props.supersedesId)
    if (!alive) return false
    if (selectedReview.value) await selectReview(selectedReview.value)
    else configOpen.value = true
    if (['queued', 'parsing'].includes(doc.value.parse_status)) await waitForParse()
    return false
  }, offline => { documentOffline.value = offline }, e => {
    loadError.value = e instanceof Error ? e.message : '无法读取该文档'
    showErrorToast(e)
  })
})
onBeforeUnmount(() => {
  alive = false
  stopInitialRead?.()
  clearTimer()
  clearParsePoller()
})
</script>
<template>
  <p v-if="documentOffline" role="status">文档暂未同步，正在重连</p>
  <el-alert v-if="loadError" type="error" :title="loadError" :closable="false" />
  <div v-if="doc" class="dc-stack">
    <div class="dc-heading">
      <h2>{{ doc.name }}</h2>
      <div class="dc-actions">
        <span>{{ selectedReview ? '所选审核留存版本' : '资料库当前版本' }}</span>
        <el-button @click="downloadOriginal">下载原件</el-button>
      </div>
    </div>
    <el-tabs v-model="tab" @tab-change="changeTab">
      <el-tab-pane label="审核工作台" name="审核工作台"
        ><div class="dc-stack">
          <el-alert v-if="original" type="warning" :closable="false" title="补件重送">
            <p>{{ original.note || '请核对原审批单及当前文档。' }}</p>
            <p>{{ original.project_name }} · 重新审核当前版本后，请在新结果中核对原单并手动送审。</p>
            <router-link :to="'/approvals/' + original.id">查看原审批</router-link>
          </el-alert>
          <details
            :open="configOpen"
            class="dc-box doc-review-settings"
            @toggle="configOpen = ($event.target as HTMLDetailsElement).open"
          >
            <summary>{{ selectedReview ? '审核设置与重新审核' : '审核设置' }}</summary>
          <div class="dc-form">
            <label class="dc-field"
              >所属项目<select v-model="project" :disabled="busy || !!original">
                <option value="">未归属项目</option>
                <option v-for="p in mergedProjects" :key="p.id" :value="p.id">{{ p.name }}</option>
              </select></label
            >
            <label class="dc-field"
              >文本模型<select v-model="model" :disabled="busy">
                <option v-if="!models.length" value="">暂无可用模型</option>
                <option v-for="m in models" :key="m.id" :value="m.id">{{ m.name }}</option>
              </select></label
            >
            <label class="dc-field dc-full"
              >本文档审核提示词<textarea ref="promptInput" v-model="prompt" :disabled="busy" rows="5" maxlength="40000" />
            </label>
            <div class="dc-actions dc-full">
              <router-link v-if="!models.length" to="/models">配置文本模型</router-link>
              <el-button :loading="busy" @click="submit(false)">保存设置</el-button
              ><el-button
                type="primary"
                :disabled="!isParsed || isRunning || !model || !prompt.trim()"
                :loading="busy"
                @click="submit(true)"
                >开始审核</el-button
              >
            </div>
            <TaskProgress v-if="['queued', 'parsing'].includes(doc.parse_status)"
              class="dc-full" :task="doc.parse_task" kind="upload" :material-id="doc.material_id" :disconnected="parseOffline" />
            <div v-else-if="!isParsed" class="dc-full" role="status">
              未取得可用解析结果，请在资料管理中检查原件和解析状态。
            </div>
          </div>
          </details>
          <div class="dc-heading">
            <h3>审核记录</h3>
            <div v-if="doc.reviews.length" class="dc-actions">
              <select
                v-model="selectedReview"
                :disabled="busy"
                aria-label="查看历史审核"
                @change="selectReview(selectedReview)"
              >
                <option value="">资料库当前版本</option>
                <option v-for="r in doc.reviews" :key="r.id" :value="r.id">
                  {{ new Date(r.created_at).toLocaleString() }} · {{ statuses[review?.id === r.id ? review.status : r.status] }}
                </option>
              </select>
              <el-button v-if="selectedReview" link :disabled="busy" @click="selectReview(selectedReview)">刷新结果</el-button>
            </div>
          </div>
          <p v-if="reviewOffline && !review" role="status">进度暂未同步，正在重连</p>
          <div v-if="review" class="dc-box dc-stack">
            <ApprovalSourceCard
              :key="review.id"
              kind="document"
              :source-id="review.id"
              :task-status="review.status"
              :ai-summary-label="
                review.report
                  ? documentConclusionLabel(review.report)
                  : statuses[review.status] || review.status
              "
              :ai-detail-text="review.model_name"
              :initial-project-id="project || doc.project_id"
              :preferred-supersedes-id="review.id === replacementReview ? original?.id : undefined"
              :compact="true"
              @updated="onApprovalUpdated"
              @request-new-version="prepareNewReview"
            />
            <TaskProgress v-if="['queued', 'running'].includes(review.status)"
              :task="review" kind="doc_review" :disconnected="reviewOffline" />
            <el-alert
              v-if="review.error_message"
              type="error"
              :closable="false"
              :title="review.error_message"
            />
            <AuditModelDiagnostics
              v-if="showReviewDiagnostics"
              :key="'diag-' + review.id"
              :trace-id="review.id"
              :issues="review.model_issues"
              :omitted="review.model_issues_omitted"
              :retries="review.model_retries"
              :default-open="reviewDiagnosticsDefaultOpen"
              aria-label="单文档审核排查信息"
            />
            <template v-if="review.report"
              ><p class="dc-lines">{{ review.report.summary }}</p>
              <TableScorePanel v-if="review.report.table_review" :key="review.id" :review="review.report.table_review" />
              <p
                v-if="
                  formatManualReviewLocations({
                    name: doc?.name,
                    manual_review_pages: review.report.manual_review_pages,
                    warnings: review.report.warnings,
                  })
                "
                class="dc-lines"
              >
                {{
                  formatManualReviewLocations({
                    name: doc?.name,
                    manual_review_pages: review.report.manual_review_pages,
                    warnings: review.report.warnings,
                  })
                }}待人工复核，请下载原件核对。
              </p>
              <el-alert
                v-for="w in review.report.warnings"
                :key="w"
                type="warning"
                :title="w"
                :closable="false"
              />
              <div v-for="(f, i) in findingsPage.rows" :key="(findingsPage.page - 1) * findingsPage.size + i" class="dc-box dc-stack">
                <strong class="dc-lines">{{ f.issue }}</strong
                ><span v-if="f.suggestion" class="dc-lines">{{ f.suggestion }}</span>
                <details>
                  <summary>依据与原文</summary>
                  <p class="dc-lines">{{ f.basis }}</p>
                  <p v-if="f.quote" class="dc-lines">{{ f.locator_label || (f.locator_meta?.page ? (isWordDocument(doc) ? `嵌入图片 ${f.locator_meta.page}` : `第 ${f.locator_meta.page} 页`) : '本次审核未记录该引文的位置') }}</p>
                  <blockquote class="dc-lines dc-quote">{{ f.quote || '无可定位的引文' }}</blockquote>
                </details>
              </div>
              <ListPagination v-model:page="findingsPage.page" v-model:size="findingsPage.size" :total="findingsPage.total" />
              <ul v-if="review.report.suggestions.length">
                <li v-for="s in suggestionsPage.rows" :key="s">{{ s }}</li>
              </ul>
              <ListPagination v-model:page="suggestionsPage.page" v-model:size="suggestionsPage.size" :total="suggestionsPage.total" />
            </template>
            <details>
              <summary>查看本次送审提示词</summary>
              <p class="dc-lines">{{ review.prompt }}</p>
            </details>
          </div>
          <div v-else-if="!doc.reviews.length" class="dc-empty">尚无审核记录</div>
        </div></el-tab-pane
      >
      <el-tab-pane label="提取文本" name="提取文本" lazy
        ><div v-loading="textLoading" class="dc-stack">
          <el-alert v-if="textError" type="error" :title="textError" :closable="false" />
          <div v-for="s in text?.items" :key="s.id" class="dc-box">
            <small>{{ s.locator_label }}</small>
            <p class="dc-lines">{{ s.text }}</p>
            <TableCells :segment="s" />
          </div>
          <p v-if="text && !text.total" class="dc-empty">暂无可读取的正文</p>
          <ListPagination v-if="text" :page="textPage" :size="textSize" :total="text.total"
            @update:page="loadText($event)" @update:size="loadText(1, $event)" /></div
      ></el-tab-pane>
    </el-tabs>
  </div>
</template>
<style scoped>
.doc-review-settings summary {
  cursor: pointer;
  color: var(--brand-primary);
  font-weight: 600;
}
.doc-review-settings[open] summary { margin-bottom: 12px; }
</style>
