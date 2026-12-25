<template>
  <el-dialog
    :model-value="visible"
    title="上传资料 / ZIP / 文件夹"
    top="6vh"
    :width="isCompactViewport ? '94vw' : '860px'"
    :close-on-click-modal="false"
    @update:model-value="emit('update:visible', $event)"
    @closed="onUploadClosed"
  >
    <div class="upload-dialog-body">
      <template v-if="!uploadOperationId">
        <el-form label-width="100px" @submit.prevent>
          <el-form-item label="目标目录">
            <el-select
              v-model="form.folder_id"
              filterable
              clearable
              placeholder="（根目录）"
              style="width: 100%"
            >
              <el-option
                v-for="opt in folderOptions"
                :key="opt.value"
                :label="opt.label"
                :value="opt.value"
              />
            </el-select>
          </el-form-item>
          <el-form-item label="资料用途">
            <el-select
              v-model="form.purpose"
              filterable
              allow-create
              clearable
              default-first-option
              placeholder="留空自动识别"
              style="width: 100%"
            >
              <el-option
                v-for="opt in MATERIAL_PURPOSE_OPTIONS"
                :key="opt.value"
                :label="opt.label"
                :value="opt.value"
              />
            </el-select>
          </el-form-item>
          <template v-if="isContractPurpose(form.purpose)">
            <el-form-item label="合同规则">
              <el-checkbox v-model="generateContractRules">解析后生成项目规则草稿</el-checkbox>
            </el-form-item>
            <ContractRuleOptions
              v-if="generateContractRules"
              ref="promptOptions"
              v-model="contractOptions"
              :supplement="form.purpose === 'supplement'"
            />
          </template>
          <el-form-item label="选择资料">
            <div class="upload-area-wrap">
              <el-upload
                ref="uploadRef"
                class="upload-drop"
                drag
                multiple
                :auto-upload="false"
                :show-file-list="false"
                :on-change="onUploadFileChange"
              >
                <el-icon class="el-icon--upload"><UploadFilled /></el-icon>
                <div class="el-upload__text">拖拽文件至此，或 <em>点击选择文件 / ZIP</em></div>
                <template #tip>
                  <div class="el-upload__tip">
                    支持 PDF、Office、图片及 ZIP，也可直传文件夹。扫描页、图文混排页及 Office 引用的内嵌图片可能发送至已配置的视觉模型或 OCR 服务，请先确认使用范围。
                  </div>
                </template>
              </el-upload>

              <div class="upload-folder-bar">
                <el-button :icon="FolderOpened" @click="triggerFolderSelect">
                  选择文件夹
                </el-button>
                <input
                  ref="folderInputRef"
                  type="file"
                  webkitdirectory
                  directory
                  multiple
                  class="hidden-file-input"
                  @change="onFolderFilesSelected"
                />
                <template v-if="uploadQueue.length">
                  <span class="muted mono-text tabular-nums">
                    已加入队列 {{ uploadQueue.length }} 个文件 · {{ formatFileSize(uploadTotalBytes) }}
                    <template v-if="uploadHasRelativePaths"> · 含 {{ uploadSubfolderCount }} 个子目录</template>
                  </span>
                  <el-button
                    link
                    type="danger"
                    size="small"
                    class="ml-auto"
                    :icon="Delete"
                    @click="clearUploadQueue"
                  >
                    清空列表
                  </el-button>
                </template>
              </div>

              <div v-if="uploadQueue.length" class="upload-queue-list">
                <div v-for="item in queuePage.rows" :key="item.uid" class="upload-queue-item">
                  <div class="upload-queue-info">
                    <span class="upload-queue-name" :title="item.name">{{ item.name }}</span>
                    <span v-if="item.relativePath" class="upload-queue-rel mono-text" :title="item.relativePath">
                      <el-icon><Folder /></el-icon>
                      <span>{{ item.relativePath }}</span>
                    </span>
                  </div>
                  <span class="muted mono-text tabular-nums">{{ formatFileSize(item.size) }}</span>
                  <el-button
                    link
                    type="danger"
                    size="small"
                    :icon="Delete"
                    aria-label="移除待传文件"
                    @click="removeQueuedFile(item.uid)"
                  />
                </div>
              </div>
              <ListPagination
                v-if="queuePage.total > DEFAULT_LIST_PAGE_SIZE"
                v-model:page="queuePage.page"
                v-model:size="queuePage.size"
                :total="queuePage.total"
              />
            </div>
          </el-form-item>
        </el-form>
      </template>

      <template v-else>
        <div class="upload-progress-head">
          <span class="swiss-chip" :class="parseChipClass(uploadStatus, !isTerminalTaskStatus(uploadStatus))">
            <el-icon :class="{ 'is-loading': !isTerminalTaskStatus(uploadStatus) }">
              <component :is="parseStatusIcon(uploadStatus, !isTerminalTaskStatus(uploadStatus))" />
            </el-icon>
            <span>{{ TASK_STATUS_META[uploadStatus]?.label ?? uploadStatus }}</span>
          </span>
          <span class="muted mono-text">操作编号：{{ uploadOperationId }}</span>
          <span class="upload-summary">
            <span
              v-for="(cnt, act) in uploadActionCounts"
              :key="act"
              class="swiss-chip"
              :class="actionChipClass(act)"
            >
              <el-icon><component :is="actionIcon(act)" /></el-icon>
              <span>{{ RECORD_ACTION_META[act]?.label ?? act }}</span>
              <strong class="mono-text tabular-nums">{{ cnt }}</strong>
            </span>
          </span>
        </div>

        <ParseProgress
          v-if="!isTerminalTaskStatus(uploadStatus)"
          class="mb-12"
          :record="uploadRecord"
          :disconnected="disconnected.has(uploadOperationId)"
        />
        <el-alert
          v-if="uploadRecord?.error_message"
          type="error"
          :title="uploadRecord.error_message"
          :closable="false"
          show-icon
          class="mb-12"
        />

        <div class="table-shell">
          <el-table :data="uploadFilesPage.rows" size="small" max-height="380" class="upload-result-table">
            <el-table-column label="文件名" prop="name" min-width="180" show-overflow-tooltip />
            <el-table-column label="相对 / ZIP 路径" min-width="180" show-overflow-tooltip>
              <template #default="{ row }">
                <span class="muted mono-text">{{ resolveUploadRowPath(row) }}</span>
              </template>
            </el-table-column>
            <el-table-column label="入库动作" width="124">
              <template #default="{ row }">
                <span v-if="row.action" class="swiss-chip" :class="actionChipClass(row.action)">
                  <el-icon><component :is="actionIcon(row.action)" /></el-icon>
                  <span>{{ RECORD_ACTION_META[row.action]?.label ?? row.action }}</span>
                </span>
                <span v-else class="muted">
                  <el-icon class="is-loading"><Loading /></el-icon>
                  处理中
                </span>
              </template>
            </el-table-column>
            <el-table-column label="状态" width="116">
              <template #default="{ row }">
                <span
                  v-if="row.status === 'parsed' || row.status === 'completed' || row.status === 'success'"
                  class="parse-quiet-ok"
                >
                  <el-icon><CircleCheck /></el-icon>
                  <span>{{ statusLabel(row.status) }}</span>
                </span>
                <span v-else class="swiss-chip" :class="parseChipClass(row.status, row.status === 'parsing')">
                  <el-icon :class="{ 'is-loading': isStatusSpinning(row.status, false) }">
                    <component :is="parseStatusIcon(row.status, false)" />
                  </el-icon>
                  <span>{{ statusLabel(row.status) }}</span>
                </span>
              </template>
            </el-table-column>
            <el-table-column label="说明" prop="message" min-width="160" show-overflow-tooltip />
          </el-table>
          <ListPagination
            v-if="uploadFilesPage.total > DEFAULT_LIST_PAGE_SIZE"
            v-model:page="uploadFilesPage.page"
            v-model:size="uploadFilesPage.size"
            :total="uploadFilesPage.total"
          />
        </div>
      </template>
    </div>

    <template #footer>
      <template v-if="!uploadOperationId">
        <el-button @click="emit('update:visible', false)">取消</el-button>
        <el-button
          type="primary"
          :loading="uploading"
          :disabled="!uploadQueue.length || promptOptions?.refreshing"
          @click="submitUpload"
        >
          开始上传（<span class="mono-text tabular-nums">{{ uploadQueue.length }}</span> 个文件）
        </el-button>
      </template>
      <template v-else>
        <el-button v-if="isTerminalTaskStatus(uploadStatus)" @click="resetUploadForm">继续上传</el-button>
        <el-button type="primary" @click="emit('update:visible', false)">
          {{ isTerminalTaskStatus(uploadStatus) ? '完成' : '后台继续处理并关闭' }}
        </el-button>
      </template>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, onUnmounted, reactive, ref, watch } from 'vue'
import { ElMessage, type UploadFile, type UploadInstance } from 'element-plus'
import { CircleCheck, Delete, Folder, FolderOpened, Loading, UploadFilled } from '@element-plus/icons-vue'
import ContractRuleOptions from '@/components/ContractRuleOptions.vue'
import ListPagination from '@/components/ListPagination.vue'
import ParseProgress from '@/components/ParseProgress.vue'
import type { ContractOptions } from '@/api/contractRules'
import { getErrorMessage as errMsg } from '@/api/http'
import { uploadMaterials } from '@/api/materials'
import type { OperationFileResult, OperationRecordDetail } from '@/api/types'
import {
  MATERIAL_PURPOSE_OPTIONS,
  RECORD_ACTION_META,
  TASK_STATUS_META,
  formatFileSize,
  isContractPurpose,
  isTerminalTaskStatus,
} from '@/utils/format'
import { DEFAULT_LIST_PAGE_SIZE, useListPage } from '@/utils/listPagination'
import { pollParse } from '@/utils/parseProgress'
import {
  actionChipClass,
  actionIcon,
  isStatusSpinning,
  parseChipClass,
  parseStatusIcon,
  statusLabel,
  type SelectOption,
} from './materialsShared'

interface QueuedUploadItem {
  uid: string
  dedupeKey: string
  file: File
  name: string
  size: number
  relativePath: string
}

const props = defineProps<{
  visible: boolean
  defaultFolderId: string
  folderOptions: SelectOption[]
  isCompactViewport: boolean
  disconnected: Set<string>
  accountEpoch: number
}>()

const emit = defineEmits<{
  'update:visible': [value: boolean]
  'connection-change': [operationId: string, offline: boolean]
  'operation-change': [operationId: string, record: OperationRecordDetail | null]
  'batch-progress': [detail: OperationRecordDetail]
  'upload-finished': [detail: OperationRecordDetail]
  'closed-while-running': []
}>()

function createEmptyContractOptions(): ContractOptions {
  return { project_id: '', model_id: '', version_ids: [] }
}

const promptOptions = ref<InstanceType<typeof ContractRuleOptions>>()
const contractOptions = ref<ContractOptions>(createEmptyContractOptions())
const generateContractRules = ref(true)

function resetContractRuleState(): void {
  contractOptions.value = createEmptyContractOptions()
  generateContractRules.value = true
}
const form = reactive({ folder_id: '', purpose: '' })
const uploadRef = ref<UploadInstance>()
const folderInputRef = ref<HTMLInputElement | null>(null)
const uploadQueue = ref<QueuedUploadItem[]>([])
let uploadUidSeq = 0
const uploading = ref(false)
const uploadOperationId = ref('')
const uploadAccepted = ref<OperationFileResult[]>([])
const uploadRecord = ref<OperationRecordDetail | null>(null)
const uploadRelPathByMaterialId = reactive(new Map<string, string>())
let stopUploadPoller: (() => void) | null = null

const uploadHasRelativePaths = computed(() =>
  uploadQueue.value.some((item) => Boolean(item.relativePath)),
)
const uploadTotalBytes = computed(() =>
  uploadQueue.value.reduce((sum, item) => sum + (item.size || 0), 0),
)
const uploadSubfolderCount = computed(() => {
  const dirs = new Set<string>()
  for (const item of uploadQueue.value) {
    if (!item.relativePath) continue
    const slashIdx = item.relativePath.lastIndexOf('/')
    if (slashIdx > 0) dirs.add(item.relativePath.slice(0, slashIdx))
  }
  return dirs.size || (uploadHasRelativePaths.value ? 1 : 0)
})

const uploadStatus = computed<string>(() => uploadRecord.value?.status ?? 'queued')
const uploadRows = computed<OperationFileResult[]>(() =>
  uploadRecord.value?.files?.length ? uploadRecord.value.files : uploadAccepted.value,
)
const queuePage = useListPage(() => uploadQueue.value)
const uploadFilesPage = useListPage(() => uploadRows.value, [uploadOperationId])

const uploadActionCounts = computed<Record<string, number>>(() => {
  const counts: Record<string, number> = {}
  for (const f of uploadRows.value) {
    if (!f.action) continue
    counts[f.action] = (counts[f.action] ?? 0) + 1
  }
  return counts
})

function resolveUploadRowPath(row: OperationFileResult): string {
  if (row.archive_path) return row.archive_path
  if (row.material_id && uploadRelPathByMaterialId.has(row.material_id)) {
    return uploadRelPathByMaterialId.get(row.material_id) || '—'
  }
  return '—'
}

function normalizeRelativePath(raw: string): string {
  return raw
    .replace(/\\/g, '/')
    .split('/')
    .filter((seg) => Boolean(seg) && seg !== '.' && seg !== '..')
    .join('/')
}

function appendFilesToQueue(files: File[]): void {
  const existingKeys = new Set(uploadQueue.value.map((i) => i.dedupeKey))
  for (const file of files) {
    const rawRel = (file as File & { webkitRelativePath?: string }).webkitRelativePath || ''
    const relativePath = normalizeRelativePath(rawRel)
    const dedupeKey = `${relativePath || file.name}::${file.size}::${file.lastModified}`
    if (existingKeys.has(dedupeKey)) continue
    existingKeys.add(dedupeKey)
    uploadUidSeq += 1
    uploadQueue.value.push({
      uid: `up-${uploadUidSeq}`,
      dedupeKey,
      file,
      name: file.name,
      size: file.size,
      relativePath,
    })
  }
}

function onUploadFileChange(file: UploadFile): void {
  if (file.raw) appendFilesToQueue([file.raw as File])
  uploadRef.value?.clearFiles()
}

function triggerFolderSelect(): void {
  folderInputRef.value?.click()
}

function onFolderFilesSelected(ev: Event): void {
  const input = ev.target as HTMLInputElement
  const list = input.files ? Array.from(input.files) : []
  if (list.length) appendFilesToQueue(list)
  input.value = ''
}

function removeQueuedFile(uid: string): void {
  uploadQueue.value = uploadQueue.value.filter((item) => item.uid !== uid)
}

function clearUploadQueue(): void {
  uploadQueue.value = []
  uploadRef.value?.clearFiles()
}

function stopUploadPolling(): void {
  if (stopUploadPoller) {
    stopUploadPoller()
    stopUploadPoller = null
  }
}

function resetUploadForm(): void {
  resetContractRuleState()
  form.purpose = ''
  stopUploadPolling()
  clearUploadQueue()
  uploadOperationId.value = ''
  uploadAccepted.value = []
  uploadRecord.value = null
  uploadRelPathByMaterialId.clear()
  emit('operation-change', '', null)
}

function onUploadClosed(): void {
  if (!uploadOperationId.value || isTerminalTaskStatus(uploadStatus.value)) resetUploadForm()
  else emit('closed-while-running')
}

function startUploadPolling(operationId: string): void {
  stopUploadPolling()
  const epoch = props.accountEpoch
  stopUploadPoller = pollParse(
    operationId,
    async (detail) => {
      if (epoch !== props.accountEpoch || operationId !== uploadOperationId.value) return false
      uploadRecord.value = detail
      emit('operation-change', operationId, detail)
      if (!isTerminalTaskStatus(detail.status)) {
        if (!props.visible) emit('batch-progress', detail)
        return
      }
      stopUploadPoller = null
      if (detail.status === 'completed') {
        ElMessage.success('资料上传处理完成')
      } else {
        ElMessage.warning(
          `上传处理${TASK_STATUS_META[detail.status]?.label ?? detail.status}，请查看明细`,
        )
      }
      if (!props.visible) resetUploadForm()
      emit('upload-finished', detail)
      return false
    },
    (offline) => emit('connection-change', operationId, offline),
    (e) => {
      stopUploadPoller = null
      ElMessage.error(errMsg(e, '查询上传进度失败'))
    },
  )
}

async function submitUpload(): Promise<void> {
  if (uploading.value || promptOptions.value?.refreshing) return
  const items = uploadQueue.value
  if (!items.length) {
    ElMessage.warning('请选择要上传的文件')
    return
  }
  const options =
    isContractPurpose(form.purpose) && generateContractRules.value ? contractOptions.value : undefined
  if (options && (!options.project_id || !options.model_id)) {
    ElMessage.warning('请选择项目和文本模型')
    return
  }
  if (options && !options.extraction_prompt?.content.trim()) {
    ElMessage.warning('请填写本次提取提示词')
    return
  }
  const hasRel = items.some((item) => Boolean(item.relativePath))
  uploading.value = true
  try {
    const res = await uploadMaterials({
      files: items.map((item) => item.file),
      folder_id: form.folder_id || undefined,
      purpose: form.purpose || undefined,
      contract_rule_options: options,
      relative_paths: hasRel ? items.map((item) => item.relativePath) : undefined,
    })
    uploadRelPathByMaterialId.clear()
    uploadOperationId.value = res.operation_id
    uploadAccepted.value = (res.files ?? []).map((f, idx) => {
      const rel = items[idx]?.relativePath ?? ''
      if (f.material_id && rel) uploadRelPathByMaterialId.set(f.material_id, rel)
      return {
        material_id: f.material_id,
        name: f.name,
        archive_path: rel,
        status: f.status,
        action: '',
        message: '',
      }
    })
    uploadRecord.value = null
    emit('operation-change', res.operation_id, null)
    startUploadPolling(res.operation_id)
  } catch (e) {
    ElMessage.error(errMsg(e, '上传失败'))
  } finally {
    uploading.value = false
  }
}

watch(
  () => form.purpose,
  (purpose, prev) => {
    const nextIsContract = isContractPurpose(purpose)
    const prevIsContract = isContractPurpose(prev)
    if (!nextIsContract || !prevIsContract) resetContractRuleState()
  },
)

watch(generateContractRules, (enabled) => {
  if (!enabled) contractOptions.value = createEmptyContractOptions()
})

watch(
  () => props.visible,
  (open) => {
    if (!open) return
    if (!uploadOperationId.value || isTerminalTaskStatus(uploadStatus.value)) resetUploadForm()
    if (!uploadOperationId.value) form.folder_id = props.defaultFolderId
  },
  { immediate: true },
)

watch(
  () => props.accountEpoch,
  () => {
    resetUploadForm()
    emit('update:visible', false)
  },
)

onUnmounted(() => {
  stopUploadPolling()
  uploadRelPathByMaterialId.clear()
})
</script>

<style scoped>
.upload-area-wrap { width: 100%; display: flex; flex-direction: column; gap: 10px; }
.upload-drop { width: 100%; }
.upload-drop :deep(.el-upload-dragger) {
  border-color: var(--border-strong, #b8bfc9);
  background: var(--bg-subtle, #f0f2f5);
  border-radius: var(--radius-sm, 4px);
}
.upload-drop :deep(.el-upload-dragger:hover) { border-color: var(--brand-primary, #284b9a); }
.upload-folder-bar { display: flex; align-items: center; flex-wrap: wrap; gap: 10px; }
.hidden-file-input { display: none; }
.upload-queue-list {
  max-height: 220px;
  overflow: auto;
  border: 1px solid var(--border-light, #d8dce3);
  border-radius: var(--radius-sm, 4px);
  background: var(--bg-surface, #ffffff);
}
.upload-queue-item {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 7px 10px;
  border-bottom: 1px solid var(--border-light, #d8dce3);
}
.upload-queue-item:last-child { border-bottom: none; }
.upload-queue-info { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 2px; }
.upload-queue-name {
  font-size: 13px;
  font-weight: 500;
  color: var(--text-primary, #18181b);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.upload-queue-rel {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 11.5px;
  color: var(--brand-primary, #284b9a);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.upload-progress-head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  margin-bottom: 12px;
  padding: 8px 12px;
  background: var(--bg-subtle, #f0f2f5);
  border: 1px solid var(--border-light, #d8dce3);
  border-radius: var(--radius-sm, 4px);
}
.upload-summary { display: inline-flex; flex-wrap: wrap; gap: 6px; margin-left: auto; }

@media (max-width: 960px) {
  .upload-summary { margin-left: 0; width: 100%; }
}
</style>
