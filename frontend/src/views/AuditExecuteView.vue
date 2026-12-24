<script setup lang="ts">
import CheckboxReviewDialog from '@/components/CheckboxReviewDialog.vue'
import CheckboxReviewActions from '@/components/CheckboxReviewActions.vue'
import { useCheckboxReview } from '@/utils/checkboxReview'
import { DEFAULT_LIST_PAGE_SIZE, LIST_PAGE_SIZES } from '@/utils/listPagination'
import PagedRows from '@/components/PagedRows.vue'
import AuditRuleCardsSection from '@/components/audit/AuditRuleCardsSection.vue'
import ContractReadabilityBanner from '@/components/audit/ContractReadabilityBanner.vue'
import {
  isDeterministic4xx,
  isNormalParsed,
  parseSingleQuery,
  parseStatusVisual,
  readApiErrorIdList,
  recordActionVisual,
  simpleTaskStatusVisual as taskStatusVisual,
  useAuditRuleSelection,
} from '@/composables/useAuditRuleSelection'
import {
  type EffectiveContractEntry,
  applyMaterialToContractBriefs,
  buildContractInlineWarning,
  extractBatchProjectHint,
  mergeEffectiveContracts,
  useContractReparse,
} from '@/composables/useContractReparse'
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, type TableInstance } from 'element-plus'
import {
  ArrowDown,
  ArrowRight,
  CircleClose,
  Delete,
  Document,
  DocumentChecked,
  EditPen,
  FolderChecked,
  FolderOpened,
  InfoFilled,
  Loading,
  Lock,
  Plus,
  Refresh,
  Search,
  Switch,
  TopRight,
  Upload,
  UploadFilled,
  WarnTriangleFilled,
  Warning,
} from '@element-plus/icons-vue'
import { createAudit, getAuditDetail } from '@/api/audits'
import { getApprovalDetail, listApprovalProjects } from '@/api/approvals'
import { getMaterial, listFolders, listMaterials, uploadMaterials } from '@/api/materials'
import { listModels } from '@/api/models'
import { ApiError, fetchAllPages, getErrorMessage as errMsg } from '@/api/http'
import type {
  ApprovalDetail,
  ApprovalProjectItem,
  AuditDetailResponse,
  AuditSnapshotFileRef,
  ContractFileBrief,
  CreateAuditPayload,
  FolderItem,
  MaterialItem,
  ModelConfigItem,
  OperationRecordDetail,
} from '@/api/types'
import { pollParse } from '@/utils/parseProgress'
import ParseProgress from '@/components/ParseProgress.vue'
import { createIdempotencyKey } from '@/utils/idempotency'
import { evaluateAuditMaterialSelection } from '@/utils/auditSelection'
import { getReviewStageMeta } from '@/utils/reviewStage'
import {
  canRetryContractReadability,
  hasSelectionReview,
  selectionIssue,
  resolveMaterialReadability,
  summarizeContractReadability,
} from '@/utils/readability'
import { buildDefaultBatchAuditTitle, isSystemSingleFileTitle } from '@/utils/batchTitle'
import {
  formatDecisionActionLabel,
  getApprovalStatusMeta,
  hasSuccessorApproval,
  isSupersedableApproval,
} from '@/utils/approval'
import {
  MATERIAL_PURPOSE_OPTIONS,
  TASK_STATUS_META,
  formatFileSize,
  formatSelectionCounts,
  isArchiveFilename,
  isContractPurpose,
  isTerminalTaskStatus,
  materialPurposeLabel,
} from '@/utils/format'

type Bucket = 'contract' | 'delivery'
type SupersedesChangeKind = 'missing' | 'revised' | 'parse_failed' | 'model_changed' | 'rule_changed'

interface SupersedesChangeNotice {
  key: string
  kind: SupersedesChangeKind
  tagLabel: string
  toneCls: string
  text: string
}

interface SupersedesRectifyEntry {
  key: string
  title: string
  actionLabel: string
  isRectify: boolean
  note: string
}

interface SupersedesBannerNotice {
  kind: 'has_successor' | 'replacement_pending' | 'downgraded'
  tone: 'warning' | 'danger'
  title: string
  desc: string
  nextApprovalId?: string
  originalApprovalId?: string
  showDocCenterLink?: boolean
}

const route = useRoute()
const router = useRouter()

function parseIdList(v: unknown): string[] {
  const raw = Array.isArray(v) ? v.join(',') : typeof v === 'string' ? v : ''
  return Array.from(new Set(raw.split(',').map((s) => s.trim()).filter(Boolean)))
}

function formatApprovalProjectOption(p: ApprovalProjectItem): string {
  return `${p.name} · ${p.manager_name || '待指派'}`
}

const auditMode = computed<'audit' | 'reaudit'>(() =>
  route.query.mode === 'reaudit' ? 'reaudit' : 'audit',
)

// ---------------- Supersedes (Returned / Withdrawn Resubmission) State ----------------
const activeSupersedesApproval = ref<ApprovalDetail | null>(null)
const supersedesSourceAudit = ref<AuditDetailResponse | null>(null)
const supersedesBanner = ref<SupersedesBannerNotice | null>(null)
const supersedesLoading = ref(false)
const supersedesBaseChanges = ref<SupersedesChangeNotice[]>([])
const supersedesRuleChanges = ref<SupersedesChangeNotice[]>([])
const pendingSupersedesRuleRestore = ref<AuditDetailResponse | null>(null)
const ackSupersedesChanges = ref(false)
let supersedesLoadSeq = 0

const supersedesAllChanges = computed<SupersedesChangeNotice[]>(() => [
  ...supersedesBaseChanges.value,
  ...supersedesRuleChanges.value,
])

const supersedesChangesKey = computed(() =>
  supersedesAllChanges.value.map((c) => c.key).join('|'),
)

watch(supersedesChangesKey, () => {
  ackSupersedesChanges.value = false
})

const supersedesRectifyEntries = computed<SupersedesRectifyEntry[]>(() => {
  const app = activeSupersedesApproval.value
  if (!app) return []
  const decisions = app.decisions ?? {}
  const items = app.items ?? []
  const seenKeys = new Set<string>()
  const out: SupersedesRectifyEntry[] = []

  for (const item of items) {
    const dec = decisions[item.key]
    const noteText = (dec?.note ?? '').trim()
    if (dec?.action === 'rectify' || noteText) {
      seenKeys.add(item.key)
      out.push({
        key: item.key,
        title: item.title || item.key,
        actionLabel: dec ? formatDecisionActionLabel(dec.action) : '签批批注',
        isRectify: dec?.action === 'rectify',
        note: noteText || item.suggestion || item.reason || '请按签批要求整改补件后重送',
      })
    }
  }

  for (const [k, dec] of Object.entries(decisions)) {
    if (seenKeys.has(k) || !dec) continue
    const noteText = (dec.note ?? '').trim()
    if (dec.action === 'rectify' || noteText) {
      out.push({
        key: k,
        title: k,
        actionLabel: formatDecisionActionLabel(dec.action),
        isRectify: dec.action === 'rectify',
        note: noteText || '请按签批要求整改补件后重送',
      })
    }
  }

  return out
})

// Materials & contract readability
const contractMaterials = ref<MaterialItem[]>([])
const deliveryMaterials = ref<MaterialItem[]>([])
const recommendedContractFiles = ref<ContractFileBrief[]>([])
const folderIds = ref<string[]>([])
const folders = ref<FolderItem[]>([])
const initLoading = ref(true)
const ackUnreadableContract = ref(false)

const materialSelection = computed(() =>
  evaluateAuditMaterialSelection({
    contractMaterialIds: contractMaterials.value.map((m) => m.id),
    acceptanceMaterialIds: deliveryMaterials.value.map((m) => m.id),
    folderIds: folderIds.value,
  }),
)

const hasDeliverySource = computed(() => materialSelection.value.hasAcceptanceMaterial)

const effectiveContracts = computed<EffectiveContractEntry[]>(() =>
  mergeEffectiveContracts(
    contractMaterials.value,
    recommendedContractFiles.value,
    deliveryMaterials.value.map((d) => d.id),
    hasDeliverySource.value,
  ),
)

const contractSummary = computed(() => summarizeContractReadability(effectiveContracts.value))
const noContract = computed(() => effectiveContracts.value.length === 0)

const unreadableContractKey = computed(() =>
  contractSummary.value.unreadableItems
    .map((c) => c.id || c.name)
    .sort()
    .join(','),
)

watch(unreadableContractKey, () => {
  ackUnreadableContract.value = false
})

function contractRowInlineWarning(entry: EffectiveContractEntry) {
  return buildContractInlineWarning(entry, contractSummary.value, isReparsingContract(entry.id))
}

const { reviewFile, retrying, retryIssues } = useCheckboxReview(onReviewChanged)

function onReviewChanged(updated: MaterialItem) {
  clearContractDiagnosis(updated.id)
  applyRefreshedMaterial(updated)
  idempotencyKey.value = createIdempotencyKey()
}

function applyRefreshedMaterial(updated: MaterialItem): void {
  contractMaterials.value = contractMaterials.value.map((m) => (m.id === updated.id ? updated : m))
  deliveryMaterials.value = deliveryMaterials.value.map((m) => (m.id === updated.id ? updated : m))
  recommendedContractFiles.value = applyMaterialToContractBriefs(recommendedContractFiles.value, updated)
  pickerRows.value = pickerRows.value.map((r) => (r.id === updated.id ? updated : r))
}

const {
  reparsingContractIds,
  contractReparseDiagnoses,
  isReparsingContract,
  clearContractDiagnosis,
  reparseContract,
} = useContractReparse({
  getContract: (id) => effectiveContracts.value.find((c) => c.id === id),
  onMaterialRefreshed: applyRefreshedMaterial,
  onAfterReparse: async () => {
    if (materialSelection.value.hasAcceptanceMaterial) await runRecommend()
  },
})

function folderName(id: string): string {
  return folders.value.find((f) => f.id === id)?.name ?? id
}

function bucketList(bucket: Bucket) {
  return bucket === 'contract' ? contractMaterials : deliveryMaterials
}

// The server treats marked contracts and supplements as basis documents even
// when selected alongside deliveries. Show them in the same place before submit.
function addMaterials(bucket: Bucket, items: MaterialItem[]): number {
  if (bucket === 'contract') return addToBucket('contract', items)
  const contracts = items.filter((m) => isContractPurpose(m.purpose))
  return addToBucket('contract', contracts) +
    addToBucket('delivery', items.filter((m) => !isContractPurpose(m.purpose)))
}

function addToBucket(bucket: Bucket, items: MaterialItem[]): number {
  const target = bucketList(bucket)
  const other = bucketList(bucket === 'contract' ? 'delivery' : 'contract')
  let added = 0
  for (const item of items) {
    other.value = other.value.filter((m) => m.id !== item.id)
    if (!target.value.some((m) => m.id === item.id)) {
      target.value = [...target.value, item]
      added += 1
    }
  }
  return added
}

function removeFromBucket(bucket: Bucket, id: string): void {
  const target = bucketList(bucket)
  target.value = target.value.filter((m) => m.id !== id)
  if (bucket === 'contract') {
    recommendedContractFiles.value = recommendedContractFiles.value.filter((c) => c.id !== id)
    clearContractDiagnosis(id)
  }
}

function moveToOther(bucket: Bucket, item: MaterialItem): void {
  if (bucket === 'contract') {
    recommendedContractFiles.value = recommendedContractFiles.value.filter((c) => c.id !== item.id)
    clearContractDiagnosis(item.id)
  }
  addToBucket(bucket === 'contract' ? 'delivery' : 'contract', [item])
}

async function fetchMaterials(ids: string[]): Promise<MaterialItem[]> {
  const ok: MaterialItem[] = []
  let failed = 0
  // A ZIP-backed report can have hundreds of members. Bound simultaneous requests.
  const batchSize = 8
  for (let start = 0; start < ids.length; start += batchSize) {
    const batch = ids.slice(start, start + batchSize)
    const settled = await Promise.allSettled(batch.map((id) => getMaterial(id)))
    for (const s of settled) {
      if (s.status === 'fulfilled') ok.push(s.value)
      else failed += 1
    }
  }
  if (failed > 0) ElMessage.warning(`${failed} 个材料加载失败，已跳过`)
  return ok
}

// ---- material picker (prioritize contract & supplement when picking contract basis) ----
const pickerVisible = ref(false)
const pickerTableRef = ref<TableInstance>()
const pickerTarget = ref<Bucket>('delivery')
const pickerContractOnly = ref(false)
const pickerLoading = ref(false)
const pickerRows = ref<MaterialItem[]>([])
const pickerTotal = ref(0)
const pickerSelection = ref<MaterialItem[]>([])
const pickerQuery = reactive({
  q: '',
  folder_id: '',
  purpose: '',
  page: 1,
  page_size: DEFAULT_LIST_PAGE_SIZE,
})

function prioritizeContractRows(items: MaterialItem[]): MaterialItem[] {
  const rank = (p?: string | null): number => {
    if (p === 'contract') return 0
    if (p === 'supplement') return 1
    return 2
  }
  return [...items].sort((a, b) => rank(a.purpose) - rank(b.purpose))
}

let pickerRequest = 0
async function loadPicker(): Promise<void> {
  const seq = ++pickerRequest
  pickerLoading.value = true
  try {
    if (pickerTarget.value === 'contract' && pickerContractOnly.value && !pickerQuery.purpose) {
      const baseParams: Record<string, string> = {}
      if (pickerQuery.q.trim()) baseParams.q = pickerQuery.q.trim()
      if (pickerQuery.folder_id) baseParams.folder_id = pickerQuery.folder_id

      const [contracts, supplements] = await Promise.all([
        fetchAllPages<MaterialItem>('/api/materials', { ...baseParams, purpose: 'contract' }),
        fetchAllPages<MaterialItem>('/api/materials', { ...baseParams, purpose: 'supplement' }),
      ])
      if (seq !== pickerRequest) return
      const seen = new Set<string>()
      const merged: MaterialItem[] = []
      for (const item of [...contracts, ...supplements]) {
        if (!item?.id || seen.has(item.id)) continue
        seen.add(item.id)
        merged.push(item)
      }
      pickerTotal.value = merged.length
      const maxPage = Math.max(1, Math.ceil(merged.length / pickerQuery.page_size))
      if (pickerQuery.page > maxPage) pickerQuery.page = maxPage
      const start = (pickerQuery.page - 1) * pickerQuery.page_size
      pickerRows.value = merged.slice(start, start + pickerQuery.page_size)
      return
    }

    const data = await listMaterials({
      q: pickerQuery.q.trim() || undefined,
      folder_id: pickerQuery.folder_id || undefined,
      purpose: pickerQuery.purpose || undefined,
      page: pickerQuery.page,
      page_size: pickerQuery.page_size,
    })
    if (seq !== pickerRequest) return
    const items = data.items ?? []
    pickerRows.value =
      pickerTarget.value === 'contract' && !pickerQuery.purpose
        ? prioritizeContractRows(items)
        : items
    pickerTotal.value = data.total ?? 0
  } catch (e) {
    if (seq === pickerRequest) ElMessage.error(errMsg(e, '加载资料库失败'))
  } finally {
    if (seq === pickerRequest) pickerLoading.value = false
  }
}

function openPicker(target: Bucket): void {
  pickerTableRef.value?.clearSelection()
  pickerTarget.value = target
  pickerSelection.value = []
  pickerRows.value = []
  pickerTotal.value = 0
  pickerQuery.q = ''
  pickerQuery.folder_id = ''
  pickerQuery.purpose = ''
  pickerQuery.page = 1
  pickerContractOnly.value = target === 'contract'
  pickerVisible.value = true
  void loadPicker()
}

function setPickerContractOnly(onlyContracts: boolean): void {
  pickerContractOnly.value = onlyContracts
  pickerQuery.purpose = ''
  pickerQuery.page = 1
  void loadPicker()
}

function onPickerPurposeChange(): void {
  pickerContractOnly.value = false
  pickerQuery.page = 1
  void loadPicker()
}

function searchPicker(): void {
  pickerQuery.page = 1
  void loadPicker()
}

function onPickerPage(p: number): void {
  pickerQuery.page = p
  void loadPicker()
}

function onPickerSize(s: number): void {
  pickerQuery.page_size = s
  pickerQuery.page = 1
  void loadPicker()
}

function onPickerSelectionChange(rows: MaterialItem[]): void {
  pickerSelection.value = rows
}

function onPickerRowClick(row: MaterialItem, _column: unknown, event: Event): void {
  if ((event.target as HTMLElement | null)?.closest('.el-checkbox')) return
  pickerTableRef.value?.toggleRowSelection(row)
}

function isInBucket(id: string): Bucket | null {
  if (contractMaterials.value.some((m) => m.id === id)) return 'contract'
  if (deliveryMaterials.value.some((m) => m.id === id)) return 'delivery'
  return null
}

function confirmPicker(): void {
  if (pickerSelection.value.length === 0) {
    ElMessage.warning('请先勾选材料')
    return
  }
  const added = addMaterials(pickerTarget.value, pickerSelection.value)
  ElMessage.success(`已加入 ${added} 份文件`)
  pickerVisible.value = false
}

// ---- direct upload (files / ZIP) ----
const uploadTarget = ref<Bucket>('delivery')
const uploadFolderId = ref('')
const fileInputRef = ref<HTMLInputElement | null>(null)
const uploading = ref(false)
const uploadDisconnected = ref(false)
const uploadOperationId = ref('')
const uploadDetail = ref<OperationRecordDetail | null>(null)
const uploadAcceptedIds = ref<string[]>([])
let stopUploadPoller: (() => void) | null = null

const uploadFileRows = computed(() => uploadDetail.value?.files ?? [])

const draggingFiles = ref(false)
const uploadLogOpen = ref(false)
const showDirectoryPicker = ref(false)

function chooseFiles(target: Bucket): void {
  if (uploading.value || submitting.value) return
  uploadTarget.value = target
  fileInputRef.value?.click()
}

async function onFilesChosen(evt: Event): Promise<void> {
  const input = evt.target as HTMLInputElement
  const files = input.files ? Array.from(input.files) : []
  input.value = ''
  await uploadFiles(files, uploadTarget.value)
}

async function onFilesDropped(evt: DragEvent): Promise<void> {
  draggingFiles.value = false
  const files = Array.from(evt.dataTransfer?.files ?? [])
  if (!files.length) return
  await uploadFiles(files, 'delivery')
}

async function uploadFiles(files: File[], target: Bucket): Promise<void> {
  if (!files.length || uploading.value || submitting.value) return
  uploading.value = true
  uploadLogOpen.value = false
  uploadOperationId.value = ''
  uploadDetail.value = null
  uploadDisconnected.value = false
  try {
    const res = await uploadMaterials({
      files,
      folder_id: uploadFolderId.value || undefined,
      purpose: target === 'contract' ? 'contract' : 'delivery',
    })
    uploadOperationId.value = res.operation_id
    uploadAcceptedIds.value = (res.files ?? []).map((f) => f.material_id).filter(Boolean)
    stopUploadPoller?.()
    stopUploadPoller = pollParse(res.operation_id,
      async (detail) => {
        uploadDetail.value = detail
        if (isTerminalTaskStatus(detail.status)) {
          uploadLogOpen.value = detail.status !== 'completed' ||
            uploadFileRows.value.some((f) => f.action === 'failed' || f.status === 'failed')
          await finalizeUpload(detail, target)
          return false
        }
        return true
      },
      (offline) => { uploadDisconnected.value = offline },
      (e) => {
        uploading.value = false
        ElMessage.error(errMsg(e, '查询上传进度失败'))
      },
    )
  } catch (e) {
    uploading.value = false
    ElMessage.error(errMsg(e, '上传失败'))
  }
}

async function finalizeUpload(detail: OperationRecordDetail, target: Bucket): Promise<void> {
  try {
    let ids = detail.material_ids?.filter(Boolean) ?? []
    if (ids.length === 0 && detail.files?.length) {
      ids = detail.files
        .filter((f) => f.material_id && f.action !== 'failed')
        .map((f) => f.material_id)
    }
    if (ids.length === 0) ids = uploadAcceptedIds.value
    ids = Array.from(new Set(ids))
    if (ids.length === 0) {
      ElMessage.error('上传未产生可用材料')
      return
    }
    const items = await fetchMaterials(ids)
    const added = addMaterials(target, items)
    if (detail.status === 'completed') ElMessage.success(`上传完成，已加入 ${added} 个材料`)
    else {
      ElMessage.warning(
        `上传结束（${TASK_STATUS_META[detail.status]?.label ?? detail.status}），已加入 ${added} 个可用材料`,
      )
    }
  } finally {
    uploading.value = false
  }
}

// Rule matching & coverage (shared composable with parallel component loading)
const {
  recommending,
  hasRecommended,
  recommendError,
  recommendedCounts,
  globalPoints,
  globalOptions,
  ruleChanges,
  rulesOpen,
  showGlobalList,
  tagCards,
  uncoveredTags,
  ackUncoveredTags,
  allTags,
  addingTag,
  conflictVersionIds,
  conflictPointIds,
  conflictMessage,
  addableTags,
  optionalGroups,
  selections,
  totalCustomPoints,
  availableCustomCount,
  totalSelectedPoints,
  hasAuthoritativeCounts,
  resolvedMaterialCount,
  hasRuleConflict,
  isCardConflicted,
  changeOptions,
  runRecommend,
  scheduleAutoRecommend,
  invalidateSelectionState,
  onVersionChange,
  addTagCard,
  removeTagCard,
  applyConflictError,
} = useAuditRuleSelection({
  getMaterialSelection: () => materialSelection.value,
  getPendingRestore: () => pendingSupersedesRuleRestore.value,
  clearPendingRestore: () => {
    pendingSupersedesRuleRestore.value = null
  },
  onSupersedesRuleChanges: (changes) => {
    supersedesRuleChanges.value = changes.map((text, index) => ({
      key: 'rule_changed:' + index,
      kind: 'rule_changed',
      tagLabel: '规则调整',
      toneCls: 'is-missing',
      text,
    }))
  },
  onRecommendedContracts: (files) => {
    recommendedContractFiles.value = files
  },
})

const pendingSelectionBrief = computed(() => {
  const parts: string[] = []
  if (folderIds.value.length > 0) parts.push(`${folderIds.value.length} 个目录`)
  if (deliveryMaterials.value.length > 0) parts.push(`${deliveryMaterials.value.length} 项材料`)
  if (contractMaterials.value.length > 0) parts.push(`合同 ${contractMaterials.value.length} 项`)
  return parts.length > 0 ? `已选 ${parts.join(' + ')} 待展开统计` : '正在展开统计…'
})

// Audit settings & submission
const approvalProjects = ref<ApprovalProjectItem[]>([])
const models = ref<ModelConfigItem[]>([])
const enabledModels = computed(() =>
  models.value.filter((m) => m.enabled && Boolean(m.capabilities?.supports_text)),
)

const form = reactive({
  title: '',
  notes: '',
  model_id: '',
  project_id: '',
  auto_submit: false,
})

const titleEdited = ref(false)
const optionalConfigOpen = ref(false)
watch(() => form.title.trim(), (v) => { if (!v) optionalConfigOpen.value = true })
const submitting = ref(false)
const idempotencyKey = ref(createIdempotencyKey())

const effectiveProjectOptions = computed<ApprovalProjectItem[]>(() => {
  const list = [...approvalProjects.value]
  const sup = activeSupersedesApproval.value
  if (sup?.project_id && !list.some((p) => p.id === sup.project_id)) {
    list.unshift({
      id: sup.project_id,
      name: sup.project_name || sup.project_id,
      manager_name: sup.assignee_name || '原审批指派经理',
      formal: true,
    })
  }
  return list
})

// New runs follow their selected rules. A linked replacement keeps the original scope.
const linkedStage = computed(() => getReviewStageMeta(
  activeSupersedesApproval.value
    ? supersedesSourceAudit.value?.review_stage ?? activeSupersedesApproval.value.scope_stage
    : 'standard',
))
const selectedApprovalProject = computed(
  () => effectiveProjectOptions.value.find((p) => p.id === form.project_id) ?? null,
)

watch(
  () => form.project_id,
  (val, oldVal) => {
    const sup = activeSupersedesApproval.value
    if (sup && val !== sup.project_id) {
      form.project_id = sup.project_id
      return
    }
    const normalized = typeof val === 'string' ? val.trim() : ''
    if (val !== normalized) {
      form.project_id = normalized
      return
    }
    if (sup) return
    if (!normalized) {
      form.auto_submit = false
    } else if (!oldVal) {
      form.auto_submit = true
    }
  },
  { flush: 'sync' },
)

watch(
  () => route.query.project_id,
  (val) => {
    if (activeSupersedesApproval.value) return
    const qPid = parseSingleQuery(val)
    if (qPid && approvalProjects.value.some((p) => p.id === qPid)) {
      form.project_id = qPid
      form.auto_submit = route.query.auto_submit !== 'false'
    }
  },
)

const selectedModelObj = computed(
  () => enabledModels.value.find((m) => m.id === form.model_id) ?? null,
)

const willSubmit = computed(() => !!form.project_id && form.auto_submit)

const batchProjectHint = computed<string>(() =>
  extractBatchProjectHint(
    [...deliveryMaterials.value, ...contractMaterials.value],
    folders.value,
    folderIds.value,
  ),
)

const defaultTitle = computed(() => {
  const supTitle = (supersedesSourceAudit.value?.title ?? '').trim()
  if (activeSupersedesApproval.value && supTitle && !isSystemSingleFileTitle(supTitle)) {
    const base = supTitle.replace(/(?:（补件重审）|（补件）)+$/, '').trim()
    return `${base}（补件重审）`.slice(0, 120)
  }
  return buildDefaultBatchAuditTitle({
    projectHint: batchProjectHint.value || selectedApprovalProject.value?.name || '',
    mode: auditMode.value,
  })
})

watch(
  () => [
    auditMode.value,
    defaultTitle.value,
    folderIds.value.join(','),
    deliveryMaterials.value.map((m) => m.id).join(','),
    contractMaterials.value.map((m) => m.id).join(','),
  ],
  () => {
    if (!titleEdited.value) form.title = defaultTitle.value
  },
  { immediate: true },
)

// Watch `[contractIds, acceptanceIds, folderIds]` with debounce (~220ms) and monotonic `recommendSeq`
// so in-flight responses from outdated selections are discarded and latest selection always re-matches!
const selectionSignature = computed(() =>
  JSON.stringify([
    materialSelection.value.contractIds,
    materialSelection.value.acceptanceIds,
    materialSelection.value.folderIds,
  ]),
)

watch(
  selectionSignature,
  () => {
    invalidateSelectionState()
    recommendedContractFiles.value = []
    ackUnreadableContract.value = false

    if (initLoading.value || supersedesLoading.value) {
      return
    }
    scheduleAutoRecommend(220)
  },
  { flush: 'sync' },
)

const payload = computed<CreateAuditPayload>(() => {
  const sup = activeSupersedesApproval.value
  const effectiveProjectId = sup ? sup.project_id : form.project_id || undefined
  return {
    title: form.title.trim(),
    notes: form.notes.trim() || undefined,
    mode: auditMode.value,
    review_stage: linkedStage.value.value,
    project_id: effectiveProjectId,
    auto_submit: willSubmit.value,
    supersedes_id: sup ? sup.id : undefined,
    contract_material_ids: materialSelection.value.contractIds,
    material_ids: materialSelection.value.acceptanceIds,
    folder_ids: materialSelection.value.folderIds.length
      ? materialSelection.value.folderIds
      : undefined,
    selections: selections.value,
    model_id: form.model_id,
  }
})

const payloadSignature = computed(() => JSON.stringify(payload.value))

watch(payloadSignature, () => {
  idempotencyKey.value = createIdempotencyKey()
})

const submitBlockReason = computed(() => {
  if (initLoading.value || supersedesLoading.value) return '正在加载审核信息…'
  if (supersedesBanner.value?.kind === 'replacement_pending') {
    return '该审批单已有补件新审核正在处理中，禁止重复提交关联'
  }
  if (supersedesBanner.value) return '未能关联原单。请查看原单或明确退出补件后再提交。'
  if (uploading.value) return '材料上传处理中，请稍候'
  if (!materialSelection.value.hasAcceptanceMaterial) {
    return materialSelection.value.hasOnlyContracts ? '还需添加验收材料' : '请先添加验收材料'
  }
  if (retrying.size) return '正在重新识读复选框疑点，请稍候'
  if (reparsingContractIds.value.size > 0 || contractSummary.value.hasProcessing) {
    return '合同依据正在解析识读中，请稍候'
  }
  if (recommending.value || addingTag.value || tagCards.value.some((c) => c.loading)) {
    return '正在匹配规则，请稍候'
  }
  if (recommendError.value) return '规则自动匹配失败，请点击「重试匹配」'
  if (!hasRecommended.value) return '请等待规则自动匹配完成'
  if (resolvedMaterialCount.value !== null && resolvedMaterialCount.value <= 0) {
    return '所选目录或压缩包展开后无可用验收材料，请补充验收材料'
  }
  if (hasRuleConflict.value) return '有规则已失效，请调整规则或重试匹配'
  if (tagCards.value.some((c) => !c.version_id)) {
    return '请选择有效的规则版本或移除该组件'
  }
  if (uncoveredTags.value.length > 0 && !ackUncoveredTags.value) {
    return '请确认未覆盖的专项规则'
  }
  if (contractSummary.value.requiresExplicitAck && !ackUnreadableContract.value) {
    return '请确认合同识读结果'
  }
  if (
    activeSupersedesApproval.value &&
    supersedesAllChanges.value.length > 0 &&
    !ackSupersedesChanges.value
  ) {
    return '请核对补件变更清单'
  }
  if (!form.title.trim()) return '请填写审核标题'
  if (!form.model_id || !selectedModelObj.value) return '请选择已启用的文本审核模型'
  return ''
})

const selectedFileSummary = computed(() => {
  if (!hasDeliverySource.value) return ''
  if (recommendError.value) return '暂时无法统计材料'
  if (!hasRecommended.value || recommending.value) return pendingSelectionBrief.value
  if (hasAuthoritativeCounts.value && recommendedCounts.value) {
    return formatSelectionCounts(recommendedCounts.value)
  }
  return `已选验收材料 ${deliveryMaterials.value.length} 项 · 合同依据 ${effectiveContracts.value.length} 项`
})

const missingBasisCount = computed(() => {
  if (!hasRecommended.value || (!noContract.value && !contractSummary.value.allUnreadable)) return 0
  const points = [...globalPoints.value]
  for (const card of optionalGroups.value) {
    const selected = new Set(card.selected_custom_ids)
    points.push(...card.custom_points.filter((p) => selected.has(p.id)))
  }
  return points.filter((p) => p.requires_contract_basis).length
})

const hasPendingSelections = computed(() =>
  [...deliveryMaterials.value, ...effectiveContracts.value].some(item => selectionIssue(item)),
)

const submitLabel = computed(() => {
  if (hasPendingSelections.value && willSubmit.value) return '审核可读内容'
  if (activeSupersedesApproval.value) return willSubmit.value ? '补件审核并自动送审' : '提交补件自检'
  if (auditMode.value === 'reaudit') return willSubmit.value ? '复审并自动送审' : '提交整批复审'
  return willSubmit.value ? '开始审核并自动送审' : '开始审核'
})

function goSingleDocAudit(): void {
  const pid = (activeSupersedesApproval.value?.project_id || form.project_id || '').trim()
  if (pid) {
    void router.push({ path: '/document-center/documents', query: { project_id: pid } })
  } else {
    void router.push('/document-center/documents')
  }
}

// ---------------- Supersedes Loading & Exit ----------------
async function inspectAndLoadSnapshotGroup(
  group: Map<string, AuditSnapshotFileRef[]>,
  bucketLabel: '合同依据' | '验收材料',
  changesOut: SupersedesChangeNotice[],
): Promise<MaterialItem[]> {
  const entries = Array.from(group.entries())
  const loaded: MaterialItem[] = []
  const batchSize = 8

  for (let start = 0; start < entries.length; start += batchSize) {
    const batch = entries.slice(start, start + batchSize)
    const settled = await Promise.allSettled(batch.map(([mid]) => getMaterial(mid)))

    for (let i = 0; i < batch.length; i++) {
      const pair = batch[i]
      const res = settled[i]
      if (!pair || !res) continue
      const [mid, refs] = pair
      const archiveName = (refs.find((r) => r.archive_name?.trim())?.archive_name ?? '').trim()
      const firstRef = refs[0]
      const snapLabel =
        refs.length > 1 && archiveName
          ? archiveName
          : firstRef?.display_filename || firstRef?.name || archiveName || mid

      if (res.status === 'rejected') {
        changesOut.push({
          key: `missing:${mid}`,
          kind: 'missing',
          tagLabel: '材料缺失',
          toneCls: 'is-fail',
          text: `原${bucketLabel}《${snapLabel}》在资料库中已缺失（已被删除或不可访问），本次未带入`,
        })
        continue
      }

      const mat = res.value
      loaded.push(mat)

      const snapRevs = Array.from(
        new Set(refs.map((r) => (r.revision_id ?? '').trim()).filter(Boolean)),
      )
      const snapShas = Array.from(
        new Set(refs.map((r) => (r.sha256 ?? '').trim()).filter(Boolean)),
      )
      const curRev = (mat.revision_id ?? '').trim()
      const curSha = (mat.sha256 ?? '').trim()

      let isRevised = false
      if (snapRevs.length > 0 && curRev) {
        isRevised = !snapRevs.includes(curRev)
      } else if (
        refs.length === 1 &&
        !isArchiveFilename(mat.name) &&
        !(firstRef?.archive_path && !mat.archive_path) &&
        snapShas.length === 1 &&
        curSha
      ) {
        isRevised = snapShas[0] !== curSha
      } else if (
        snapShas.length > 0 &&
        curSha &&
        Array.isArray(mat.revisions) &&
        mat.revisions.some((rv) => snapShas.includes((rv.sha256 ?? '').trim()))
      ) {
        isRevised = !snapShas.includes(curSha)
      }

      if (isRevised) {
        changesOut.push({
          key: `revised:${mid}:${curRev || curSha}`,
          kind: 'revised',
          tagLabel: '版本修订',
          toneCls: 'is-brand',
          text: `原${bucketLabel}《${mat.name}》在资料库中已发生版本修订更新，本次将按最新修订版本核验`,
        })
      }

      if (mat.parse_status === 'failed') {
        changesOut.push({
          key: `parse_failed:${mid}`,
          kind: 'parse_failed',
          tagLabel: '解析失败',
          toneCls: 'is-fail',
          text: `${bucketLabel}《${mat.name}》当前解析状态为失败，请重新识读或替换文件`,
        })
      }
    }
  }

  return loaded
}

async function applySupersedesAuditReport(
  detail: AuditDetailResponse,
  seq: number,
): Promise<void> {
  const baseChanges: SupersedesChangeNotice[] = []

  const origModelId = (detail.model?.id ?? '').trim()
  const origModelName = (
    detail.model?.name ||
    detail.model?.model_id ||
    origModelId ||
    '原审核模型'
  ).trim()
  if (origModelId) {
    if (enabledModels.value.some((m) => m.id === origModelId)) {
      form.model_id = origModelId
    } else {
      const fallbackModel =
        enabledModels.value.find((m) => m.is_default_audit) ?? enabledModels.value[0] ?? null
      form.model_id = fallbackModel?.id ?? ''
      baseChanges.push({
        key: `model:${origModelId}`,
        kind: 'model_changed',
        tagLabel: '模型调整',
        toneCls: 'is-missing',
        text: fallbackModel
          ? `原报告审核模型「${origModelName}」已停用或不可用，已自动调整为「${fallbackModel.name}」`
          : `原报告审核模型「${origModelName}」已停用或不可用，且当前暂无可用默认模型，请重新选择`,
      })
    }
  }

  // Group by deduplicated `material_id` (keep shared ZIP `material_id` in delivery so backend expands both buckets)
  const deliveryGroup = new Map<string, AuditSnapshotFileRef[]>()
  for (const refItem of detail.materials ?? []) {
    const mid = (refItem.material_id || refItem.id || '').trim()
    if (!mid) continue
    const arr = deliveryGroup.get(mid) ?? []
    arr.push(refItem)
    deliveryGroup.set(mid, arr)
  }

  const contractGroup = new Map<string, AuditSnapshotFileRef[]>()
  for (const refItem of detail.contracts ?? []) {
    const mid = (refItem.material_id || refItem.id || '').trim()
    if (!mid || deliveryGroup.has(mid)) continue
    const arr = contractGroup.get(mid) ?? []
    arr.push(refItem)
    contractGroup.set(mid, arr)
  }

  const [loadedContracts, loadedDeliveries] = await Promise.all([
    inspectAndLoadSnapshotGroup(contractGroup, '合同依据', baseChanges),
    inspectAndLoadSnapshotGroup(deliveryGroup, '验收材料', baseChanges),
  ])
  if (seq !== supersedesLoadSeq) return

  contractMaterials.value = loadedContracts
  deliveryMaterials.value = loadedDeliveries
  supersedesBaseChanges.value = baseChanges
  pendingSupersedesRuleRestore.value = detail
}

async function loadSupersedesContext(supersedesId: string): Promise<void> {
  const trimmedId = supersedesId.trim()
  activeSupersedesApproval.value = null
  supersedesSourceAudit.value = null
  supersedesBanner.value = null
  supersedesBaseChanges.value = []
  supersedesRuleChanges.value = []
  pendingSupersedesRuleRestore.value = null
  ackSupersedesChanges.value = false

  if (!trimmedId) return

  const seq = ++supersedesLoadSeq
  supersedesLoading.value = true
  try {
    const approval = await getApprovalDetail(trimmedId)
    if (seq !== supersedesLoadSeq) return

    if (hasSuccessorApproval(approval)) {
      const nextId = (approval.next_id ?? '').trim()
      supersedesBanner.value = {
        kind: 'has_successor',
        tone: 'warning',
        title: '该审批单已存在后续新版审批单',
        desc: `《${approval.title || approval.id}》已关联后续新版审批单，请查看新版。`,
        nextApprovalId: nextId || undefined,
        originalApprovalId: approval.id,
      }
      return
    }

    if (approval.replacement_pending) {
      supersedesBanner.value = {
        kind: 'replacement_pending',
        tone: 'danger',
        title: '该审批单已有补件新审核正在处理中',
        desc: `《${approval.title || approval.id}》已有补件新审核正在处理或等待送审接替，禁止重复提交关联。`,
        originalApprovalId: approval.id,
      }
      return
    }

    if (
      (approval.status !== 'returned' && approval.status !== 'withdrawn') ||
      approval.source_kind !== 'audit' ||
      !approval.can_resubmit || !isSupersedableApproval(approval)
    ) {
      const statusMeta = getApprovalStatusMeta(approval)
      const isDoc = approval.source_kind === 'document'
      supersedesBanner.value = {
        kind: 'downgraded',
        tone: 'warning',
        title: '原审批单不满足批量补件重送条件，未关联原单',
        desc: isDoc
          ? `《${approval.title || approval.id}》来源为单文档审核（${statusMeta.label}），不满足批量材料补件条件，未关联原单。`
          : `《${approval.title || approval.id}》当前状态为「${statusMeta.label}」，仅无后续新版的退回或撤回批量审批单可补件重送，未关联原单。`,
        originalApprovalId: approval.id,
        showDocCenterLink: isDoc,
      }
      return
    }

    activeSupersedesApproval.value = approval
    form.project_id = approval.project_id
    form.auto_submit = route.query.auto_submit === 'false' ? false : true

    if (approval.source_id) {
      try {
        const detail = await getAuditDetail(approval.source_id, 'combined')
        if (seq !== supersedesLoadSeq) return
        supersedesSourceAudit.value = detail
        await applySupersedesAuditReport(detail, seq)
      } catch (err) {
        if (seq !== supersedesLoadSeq) return
        supersedesBaseChanges.value = [
          {
            key: 'source_audit_unavailable',
            kind: 'missing',
            tagLabel: '原报告不可读',
            toneCls: 'is-fail',
            text: `无法读取原审核报告详情（${errMsg(err, '原报告不可访问')}），请手动核对并补充本次补件材料与规则`,
          },
        ]
      }
    }
  } catch (e) {
    if (seq !== supersedesLoadSeq) return
    supersedesBanner.value = {
      kind: 'downgraded',
      tone: 'warning',
      title: '读取原审批单失败，未关联原单',
      desc: errMsg(e, '原审批单不存在或无权查看。'),
    }
  } finally {
    if (seq === supersedesLoadSeq) {
      supersedesLoading.value = false
    }
  }
}

function exitSupersedesMode(): void {
  form.auto_submit = false
  supersedesLoadSeq++
  supersedesLoading.value = false
  activeSupersedesApproval.value = null
  supersedesSourceAudit.value = null
  supersedesBanner.value = null
  supersedesBaseChanges.value = []
  supersedesRuleChanges.value = []
  pendingSupersedesRuleRestore.value = null
  ackSupersedesChanges.value = false

  if (route.query.supersedes_id !== undefined) {
    const nextQuery = { ...route.query }
    delete nextQuery.supersedes_id
    void router.replace({ path: route.path, query: nextQuery })
  }
}

watch(
  () => route.query.supersedes_id,
  async (val, oldVal) => {
    const nextId = parseSingleQuery(val)
    const prevId = parseSingleQuery(oldVal)
    if (nextId === prevId || initLoading.value) return
    if (!nextId) {
      exitSupersedesMode()
      return
    }
    await loadSupersedesContext(nextId)
    scheduleAutoRecommend(0)
  },
)

async function submit(): Promise<void> {
  if (submitting.value) return
  if (!materialSelection.value.hasAcceptanceMaterial) {
    ElMessage.warning(
      materialSelection.value.missingAcceptanceReason || '请至少选择一份验收材料或文件夹',
    )
    return
  }
  if (uncoveredTags.value.length > 0 && !ackUncoveredTags.value) {
    ElMessage.warning('请先确认未覆盖标签处理方式，或前往规则管理配置发布')
    return
  }
  if (contractSummary.value.requiresExplicitAck && !ackUnreadableContract.value) {
    ElMessage.warning(contractSummary.value.headline || '请先确认未识读合同依据限制后再提交')
    return
  }
  if (
    activeSupersedesApproval.value &&
    supersedesAllChanges.value.length > 0 &&
    !ackSupersedesChanges.value
  ) {
    ElMessage.warning('请先勾选确认补件材料、规则或模型变更清单后再提交')
    return
  }
  if (submitBlockReason.value) {
    ElMessage.warning(submitBlockReason.value)
    return
  }
  submitting.value = true
  try {
    const res = await createAudit(payload.value, idempotencyKey.value)
    idempotencyKey.value = createIdempotencyKey()
    if (res.idempotent_replay) ElMessage.info('检测到重复提交，已打开已有审核任务')
    else ElMessage.success(activeSupersedesApproval.value ? '补件审核任务已提交' : '审核任务已提交')
    await router.push(`/audits/${res.audit_id}`)
  } catch (e) {
    if (e instanceof ApiError && e.httpStatus === 409) {
      const vIds = readApiErrorIdList(e, 'invalid_version_ids')
      const pIds = readApiErrorIdList(e, 'invalid_point_ids')
      idempotencyKey.value = createIdempotencyKey()
      if (vIds.length || pIds.length) {
        applyConflictError(vIds, pIds, e.message || '所选规则版本或审核点已失效')
        ElMessage.warning('部分规则已失效，请调整规则或重试匹配')
      } else {
        ElMessage.error(e.message || '提交冲突，请刷新核对原审批单状态后重试')
      }
    } else if (e instanceof ApiError && isDeterministic4xx(e)) {
      idempotencyKey.value = createIdempotencyKey()
      ElMessage.error(errMsg(e, '提交审核失败'))
    } else {
      // Preserve idempotencyKey across transient failures (network / timeout / 408 / 429 / 5xx)
      ElMessage.error(errMsg(e, '提交审核失败'))
    }
  } finally {
    submitting.value = false
  }
}

// ---------------- lifecycle ----------------
async function init(): Promise<void> {
  initLoading.value = true
  try {
    const [fRes, mRes, pRes] = await Promise.allSettled([
      listFolders(),
      listModels(),
      listApprovalProjects().catch(() => [] as ApprovalProjectItem[]),
    ])
    if (fRes.status === 'fulfilled') folders.value = fRes.value
    if (mRes.status === 'fulfilled') {
      models.value = mRes.value
      const def = enabledModels.value.find((m) => m.is_default_audit) ?? enabledModels.value[0]
      if (def) form.model_id = def.id
    } else {
      ElMessage.error(errMsg(mRes.reason, '加载模型列表失败'))
    }
    if (pRes.status === 'fulfilled') {
      approvalProjects.value = (pRes.value ?? []).filter((p) => p.formal !== false)
      const qPid = parseSingleQuery(route.query.project_id)
      if (qPid && approvalProjects.value.some((p) => p.id === qPid)) {
        form.project_id = qPid
        form.auto_submit = route.query.auto_submit !== 'false'
      }
    } else {
      approvalProjects.value = []
    }

    const supersedesId = parseSingleQuery(route.query.supersedes_id)
    if (supersedesId) {
      await loadSupersedesContext(supersedesId)
    }

    const contractIds = supersedesId ? [] : parseIdList(
      route.query.contract_ids ?? window.history.state?.sourceContractIds,
    )
    const contractSet = new Set(contractIds)
    const materialIds = supersedesId ? [] : parseIdList(
      route.query.material_ids ?? window.history.state?.sourceMaterialIds,
    ).filter((id) => !contractSet.has(id))
    if (contractIds.length) addToBucket('contract', await fetchMaterials(contractIds))
    if (materialIds.length) addMaterials('delivery', await fetchMaterials(materialIds))
  } finally {
    initLoading.value = false
  }
  if (hasDeliverySource.value) {
    scheduleAutoRecommend(0)
  }
}

onMounted(() => {
  void init()
})

onBeforeUnmount(() => {
  supersedesLoadSeq++
  stopUploadPoller?.()
  stopUploadPoller = null
})
</script>

<template>
  <div v-loading="initLoading || supersedesLoading" class="page-container audit-execute">
    <CheckboxReviewDialog v-if="reviewFile" :key="reviewFile.id" :material="reviewFile"
      @close="reviewFile = null" @changed="onReviewChanged" @retry="retryIssues" />

    <div class="page-header execute-page-header">
      <div class="page-header-left execute-title-wrap">
        <h1>{{ activeSupersedesApproval ? '补件重审' : auditMode === 'reaudit' ? '新版材料复核' : '发起材料审核' }}</h1>
        <span v-if="linkedStage.value !== 'standard'" class="swiss-chip is-neutral" :title="linkedStage.guidance">
          <el-icon><Lock /></el-icon>沿用原单 · {{ linkedStage.label }}
        </span>
      </div>
      <el-button link type="primary" data-mode-switch @click="goSingleDocAudit">
        单文档审核 <el-icon><TopRight /></el-icon>
      </el-button>
    </div>

    <!-- Supersedes Validation / Rejection / Downgrade Notice Banner -->
    <div
      v-if="supersedesBanner"
      class="swiss-banner block-gap"
      :class="`is-${supersedesBanner.tone}`"
      role="alert"
    >
      <el-icon class="banner-icon">
        <CircleClose v-if="supersedesBanner.tone === 'danger'" />
        <Warning v-else />
      </el-icon>
      <div class="banner-body">
        <div class="banner-title">{{ supersedesBanner.title }}</div>
        <div class="banner-desc">{{ supersedesBanner.desc }}</div>
      </div>
      <div class="banner-actions">
        <el-button
          v-if="supersedesBanner.nextApprovalId"
          size="small"
          type="primary"
          :icon="TopRight"
          @click="router.push(`/approvals/${encodeURIComponent(supersedesBanner.nextApprovalId)}`)"
        >
          查看后续新版审批单
        </el-button>
        <el-button
          v-if="supersedesBanner.originalApprovalId"
          size="small"
          plain
          :icon="TopRight"
          @click="router.push(`/approvals/${encodeURIComponent(supersedesBanner.originalApprovalId)}`)"
        >
          查看原审批单
        </el-button>
        <el-button
          v-if="supersedesBanner.showDocCenterLink"
          size="small"
          type="primary"
          plain
          :icon="TopRight"
          @click="goSingleDocAudit"
        >
          前往单文档审核
        </el-button>
        <el-button size="small" @click="exitSupersedesMode">
          退出补件，改为独立审核
        </el-button>
      </div>
    </div>

    <!-- Pinned Supersedes Return & Rectification Requirements Card -->
    <section
      v-if="activeSupersedesApproval"
      class="surface-card supersedes-rectify-card"
      data-supersedes-rectify-card
      aria-label="退回整改要求与补件说明"
    >
      <div class="supersedes-card-head">
        <div class="supersedes-head-left">
          <span
            class="swiss-chip"
            :class="activeSupersedesApproval.status === 'returned' ? 'is-fail' : 'is-incomplete'"
          >
            <el-icon><Warning /></el-icon>
            <span>
              {{ activeSupersedesApproval.status === 'returned' ? '已退回整改' : '已撤回重送' }}
            </span>
          </span>
          <strong class="supersedes-card-title">退回整改要求与补件说明</strong>
          <span class="supersedes-meta-text">
            原审批单：《{{ activeSupersedesApproval.title || activeSupersedesApproval.id }}》 · 归属项目：{{
              activeSupersedesApproval.project_name ||
              selectedApprovalProject?.name ||
              activeSupersedesApproval.project_id
            }}
          </span>
        </div>
        <div class="supersedes-head-actions">
          <el-button
            size="small"
            plain
            :icon="TopRight"
            @click="router.push(`/approvals/${encodeURIComponent(activeSupersedesApproval.id)}`)"
          >
            查看原审批单
          </el-button>
          <el-button size="small" @click="exitSupersedesMode">
            退出补件关联（改为独立新审核）
          </el-button>
        </div>
      </div>

      <div class="supersedes-overall-note">
        <span class="supersedes-note-label">
          {{ activeSupersedesApproval.status === 'returned' ? '经理总体退回意见：' : '原单备注说明：' }}
        </span>
        <span class="supersedes-note-body">
          {{ activeSupersedesApproval.note?.trim() || '未填写总体退回意见，请核对下方逐项整改批注。' }}
        </span>
      </div>

      <div v-if="supersedesRectifyEntries.length > 0" class="supersedes-items-box">
        <div class="supersedes-items-title">
          逐项整改与签批批注清单（<b class="mono-text tabular-nums">{{ supersedesRectifyEntries.length }}</b> 项）
        </div>
        <PagedRows :items="supersedesRectifyEntries" v-slot="{ rows: pageRows }">
          <div v-for="entry in pageRows" :key="entry.key" class="supersedes-item-row">
            <span class="swiss-chip" :class="entry.isRectify ? 'is-fail' : 'is-missing'">
              <span>{{ entry.actionLabel }}</span>
            </span>
            <strong class="supersedes-item-name">{{ entry.title }}</strong>
            <span class="supersedes-item-opinion">经理意见：{{ entry.note }}</span>
          </div>
        </PagedRows>
      </div>
    </section>

    <div class="execute-grid">
      <div class="execute-content">
        <section class="surface-card material-card" aria-label="选择材料">
          <div class="material-head">
            <h2 class="surface-card-title">验收材料</h2>
            <div class="material-tools">
              <el-button
                v-if="hasDeliverySource" :icon="Upload" :disabled="uploading"
                @click="chooseFiles('delivery')"
              >上传文件</el-button>
              <el-button :icon="FolderOpened" @click="openPicker('delivery')">从资料库选择</el-button>
              <div v-if="folders.length" class="folder-box">
                <el-select
                  v-model="folderIds" multiple clearable filterable collapse-tags collapse-tags-tooltip
                  aria-label="按目录选择验收材料" placeholder="按目录选择"
                >
                  <el-option v-for="f in folders" :key="f.id" :label="f.name" :value="f.id" />
                </el-select>
              </div>
            </div>
          </div>

          <input ref="fileInputRef" type="file" multiple hidden @change="onFilesChosen" />
          <button
            v-if="!hasDeliverySource && !uploading"
            type="button" class="upload-drop" :class="{ 'is-dragging': draggingFiles }"
            aria-label="上传验收材料"
            @click="chooseFiles('delivery')"
            @dragover.prevent="draggingFiles = true"
            @dragleave="draggingFiles = false"
            @drop.prevent="onFilesDropped"
          >
            <el-icon class="drop-icon"><UploadFilled /></el-icon>
            <span><strong>点击上传</strong> 或拖入验收材料</span>
            <span class="muted-note">支持多份文件和 ZIP 压缩包</span>
          </button>
          <div v-if="folderIds.length" class="folder-summary">
            <el-icon><FolderChecked /></el-icon>
            <span>{{ folderIds.map(folderName).join('、') }}（含子目录）</span>
          </div>
          <div v-if="deliveryMaterials.length" class="material-list" aria-label="已选验收材料">
            <PagedRows :items="deliveryMaterials" v-slot="{ rows: pageRows }">
              <div v-for="m in pageRows" :key="m.id" class="material-row">
                <div class="material-row-top">
                  <div class="material-main">
                    <div class="material-name-row">
                      <el-icon class="file-icon"><Document /></el-icon>
                      <span class="material-name" :title="m.name">{{ m.name }}</span>
                      <span v-if="isArchiveFilename(m.name)" class="swiss-chip is-neutral">
                        <span>压缩包原件</span>
                      </span>
                      <span
                        v-else-if="!isNormalParsed(m.parse_status)"
                        class="swiss-chip"
                        :class="parseStatusVisual(m.parse_status).cls"
                      >
                        <el-icon :class="{ 'is-spinning': parseStatusVisual(m.parse_status).spin }">
                          <component :is="parseStatusVisual(m.parse_status).icon" />
                        </el-icon>
                        <span>{{ parseStatusVisual(m.parse_status).label }}</span>
                      </span>
                    </div>
                    <div class="material-meta">
                      <span>{{ m.purpose && !isContractPurpose(m.purpose) ? materialPurposeLabel(m.purpose) : '验收材料' }}</span>
                      <span class="meta-sep">·</span>
                      <span class="mono-text tabular-nums">{{ formatFileSize(m.size) }}</span>
                      <span class="meta-sep">·</span>
                      <span class="mono-text tabular-nums">
                        {{ resolveMaterialReadability(m).summaryText }}
                      </span>
                      <template v-if="m.archive_path">
                        <span class="meta-sep">·</span>
                        <span class="mono-text meta-path" :title="m.archive_path">
                          {{ m.archive_path }}
                        </span>
                      </template>
                    </div>
                    <CheckboxReviewActions v-if="!isReparsingContract(m.id)" :file="m"
                      :busy="retrying.has(m.id)" :offline="retrying.get(m.id)?.offline"
                      @open="reviewFile = $event" @retry="retryIssues" />
                  </div>
                  <div class="material-actions">
                    <el-button
                      link
                      type="primary"
                      :icon="Switch"
                      @click="moveToOther('delivery', m)"
                    >
                      移至合同
                    </el-button>
                    <el-button
                      link
                      type="danger"
                      :icon="Delete"
                      aria-label="移除该验收材料"
                      @click="removeFromBucket('delivery', m.id)"
                    />
                  </div>
                </div>
              </div>
            </PagedRows>
          </div>
          <div class="upload-note">
            <span>扫描页和图片可能发送至已配置的识读服务。</span>
            <el-popover v-if="folders.length" v-model:visible="showDirectoryPicker" trigger="click" :width="260">
              <template #reference>
                <button type="button" class="directory-link" :disabled="uploading">
                  <span>上传至 {{ uploadFolderId ? folderName(uploadFolderId) : '默认目录' }}</span>
                  <el-icon><ArrowDown /></el-icon>
                </button>
              </template>
              <el-select
                v-model="uploadFolderId" clearable filterable placeholder="默认目录" aria-label="上传存入目录"
                :teleported="false" @change="showDirectoryPicker = false"
              >
                <el-option v-for="f in folders" :key="f.id" :label="f.name" :value="f.id" />
              </el-select>
            </el-popover>
          </div>

          <div v-if="uploading || uploadOperationId" class="upload-telemetry" aria-live="polite">
            <div class="upload-status-bar">
              <span v-if="uploadDetail" class="swiss-chip" :class="taskStatusVisual(uploadDetail.status).cls">
                <el-icon :class="{ 'is-spinning': taskStatusVisual(uploadDetail.status).spin }">
                  <component :is="taskStatusVisual(uploadDetail.status).icon" />
                </el-icon>
                上传{{ taskStatusVisual(uploadDetail.status).label }}
              </span>
              <span v-else><el-icon class="is-spinning"><Loading /></el-icon> 正在上传并解析…</span>
              <el-button v-if="uploadOperationId" link type="primary" :aria-expanded="uploadLogOpen"
                @click="uploadLogOpen = !uploadLogOpen">
                {{ uploadLogOpen ? '收起上传明细' : '查看上传明细' }}
              </el-button>
            </div>
            <ParseProgress
              v-if="uploading && !isTerminalTaskStatus(uploadDetail?.status ?? 'queued')"
              :record="uploadDetail"
              :disconnected="uploadDisconnected"
            />
            <div v-if="uploadDetail?.error_message" class="swiss-banner is-danger compact-banner">
              <el-icon class="banner-icon"><CircleClose /></el-icon>
              <div class="banner-body">
                <div class="banner-title">{{ uploadDetail.error_message }}</div>
              </div>
            </div>
            <div v-if="uploadLogOpen">
              <span class="muted-note">上传流水 {{ uploadOperationId }}</span>
              <PagedRows v-if="uploadFileRows.length" :items="uploadFileRows" v-slot="{ rows: pageRows }">
                <el-table :data="pageRows" size="small" max-height="200">
                  <el-table-column label="文件路径 / 名称" min-width="220">
                    <template #default="{ row }">
                      <span
                        :class="{ 'mono-text': Boolean(row.archive_path) }"
                        :title="row.archive_path || row.name"
                      >
                        {{ row.archive_path || row.name }}
                      </span>
                    </template>
                  </el-table-column>
                  <el-table-column label="入库动作" width="124">
                    <template #default="{ row }">
                      <span class="swiss-chip" :class="recordActionVisual(row.action).cls">
                        <el-icon><component :is="recordActionVisual(row.action).icon" /></el-icon>
                        <span>{{ recordActionVisual(row.action).label }}</span>
                      </span>
                    </template>
                  </el-table-column>
                  <el-table-column label="解析状态" width="124">
                    <template #default="{ row }">
                      <span v-if="isNormalParsed(row.status)" class="muted-status-text">已解析</span>
                      <span v-else class="swiss-chip" :class="parseStatusVisual(row.status).cls">
                        <el-icon :class="{ 'is-spinning': parseStatusVisual(row.status).spin }">
                          <component :is="parseStatusVisual(row.status).icon" />
                        </el-icon>
                        <span>{{ parseStatusVisual(row.status).label }}</span>
                      </span>
                    </template>
                  </el-table-column>
                  <el-table-column prop="message" label="说明" min-width="160" show-overflow-tooltip />
                </el-table>
              </PagedRows>
            </div>
          </div>

          <div class="material-head contract-head">
            <h2 class="surface-card-title">合同依据 <span class="muted-note">选填</span></h2>
            <div class="material-tools">
              <el-button link type="primary" :icon="Upload" :disabled="uploading"
                @click="chooseFiles('contract')">上传合同</el-button>
              <el-button link type="primary" :icon="FolderOpened"
                @click="openPicker('contract')">从资料库选合同</el-button>
            </div>
          </div>
          <div v-if="effectiveContracts.length" class="material-list contracts-list" aria-label="已选合同依据">
            <PagedRows :items="effectiveContracts" v-slot="{ rows: pageRows }">
              <div v-for="c in pageRows" :key="c.id" class="material-row is-contract-item">
                <div class="material-row-top">
                  <div class="material-main">
                    <div class="material-name-row">
                      <el-icon class="file-icon"><Document /></el-icon>
                      <span class="material-name" :title="c.name">{{ c.name }}</span>
                      <span
                        v-if="
                          isReparsingContract(c.id) ||
                          resolveMaterialReadability(c).state === 'processing'
                        "
                        class="swiss-chip is-brand"
                      >
                        <el-icon class="is-spinning"><Loading /></el-icon>
                        <span>解析识读中</span>
                      </span>
                      <span
                        v-else-if="resolveMaterialReadability(c).state === 'unreadable'"
                        class="swiss-chip is-fail"
                      >
                        <el-icon><Warning /></el-icon>
                        <span>
                          未取得可读正文{{
                            resolveMaterialReadability(c).showZeroChars ? ' · 0 字' : ''
                          }}
                        </span>
                      </span>
                      <span
                        v-else-if="resolveMaterialReadability(c).state === 'partial'"
                        class="swiss-chip is-missing"
                      >
                        <el-icon><Warning /></el-icon>
                        <span>{{ resolveMaterialReadability(c).statusLabel }}</span>
                      </span>
                      <span v-else-if="!c.manual" class="swiss-chip is-neutral">
                        <el-icon><FolderOpened /></el-icon>
                        <span>目录/压缩包自动归入</span>
                      </span>
                    </div>

                    <div class="material-meta">
                      <span>{{ isContractPurpose(c.purpose) ? materialPurposeLabel(c.purpose) : '合同依据' }}</span>
                      <template v-if="typeof c.size === 'number'">
                        <span class="meta-sep">·</span>
                        <span class="mono-text tabular-nums">{{ formatFileSize(c.size) }}</span>
                      </template>
                      <span class="meta-sep">·</span>
                      <span class="mono-text tabular-nums">
                        {{ resolveMaterialReadability(c).summaryText }}
                      </span>
                      <template v-if="c.archive_path">
                        <span class="meta-sep">·</span>
                        <span class="mono-text meta-path" :title="c.archive_path">
                          {{ c.archive_path }}
                        </span>
                      </template>
                    </div>
                    <CheckboxReviewActions v-if="!isReparsingContract(c.id)" :file="c"
                      :busy="retrying.has(c.id)" :offline="retrying.get(c.id)?.offline"
                      @open="reviewFile = $event" @retry="retryIssues" />
                  </div>

                  <div class="material-actions">
                    <el-button
                      v-if="!hasSelectionReview(c) && (canRetryContractReadability(c) || isReparsingContract(c.id))"
                      size="small"
                      type="primary"
                      :plain="!isNormalParsed(c.parse_status)"
                      :link="isNormalParsed(c.parse_status)"
                      :icon="Refresh"
                      :loading="isReparsingContract(c.id)"
                      :disabled="isReparsingContract(c.id)"
                      @click="reparseContract(c.id)"
                    >
                      {{ isNormalParsed(c.parse_status) ? '重新识读' : '识读合同' }}
                    </el-button>
                    <template v-if="c.manual && c.rawMaterial">
                      <el-button
                        v-if="!isContractPurpose(c.rawMaterial.purpose)"
                        link
                        type="primary"
                        :icon="Switch"
                        @click="moveToOther('contract', c.rawMaterial)"
                      >
                        移至验收
                      </el-button>
                      <el-button
                        link
                        type="danger"
                        :icon="Delete"
                        aria-label="移除该合同依据"
                        @click="removeFromBucket('contract', c.id)"
                      />
                    </template>
                  </div>
                </div>

                <!-- Inline Readability Warning for Unreadable / Partial / Processing Contract -->
                <div
                  v-if="contractRowInlineWarning(c).tone !== 'none'"
                  class="contract-inline-alert"
                  :class="`is-${contractRowInlineWarning(c).tone}`"
                >
                  <div>{{ contractRowInlineWarning(c).text }}</div>
                  <div v-if="contractRowInlineWarning(c).reasonText" class="contract-reason-sub">
                    {{ contractRowInlineWarning(c).reasonText }}
                  </div>
                </div>

                <!-- Honest Reparse Still-Zero Diagnosis -->
                <div v-if="contractReparseDiagnoses[c.id]" class="reparse-diag-box" role="alert">
                  <div class="diag-title">{{ contractReparseDiagnoses[c.id]?.title }}</div>
                  <div class="diag-line">
                    <strong>原因：</strong>{{ contractReparseDiagnoses[c.id]?.reason }}
                  </div>
                  <div class="diag-line">
                    <strong>下一步：</strong>{{ contractReparseDiagnoses[c.id]?.nextStep }}
                  </div>
                </div>
              </div>
            </PagedRows>
          </div>
          <ContractReadabilityBanner
            v-model:ack="ackUnreadableContract"
            :summary="contractSummary"
            :effective-count="effectiveContracts.length"
            :is-reparsing="isReparsingContract"
            class="contract-banner-gap"
            @reparse="reparseContract"
          />
        </section>

        <section class="surface-card rules-summary" aria-label="审核规则">
          <div class="material-head">
            <h2 class="surface-card-title">
              审核规则
              <span v-if="hasRecommended && !recommending" class="muted-note tabular-nums">
                已选 {{ totalSelectedPoints }} 项
              </span>
            </h2>
            <el-button v-if="hasRecommended && !recommending" link type="primary" data-edit-rules
              @click="rulesOpen = true">查看与调整 <el-icon><ArrowRight /></el-icon></el-button>
          </div>
          <div v-if="!hasDeliverySource" class="rule-status">添加验收材料后自动匹配</div>
          <div v-else-if="recommending" class="rule-status" role="status">
            <el-icon class="is-spinning"><Loading /></el-icon> 正在匹配规则…
          </div>
          <div
            v-if="recommendError"
            class="swiss-banner is-danger compact-banner block-gap"
            role="alert"
          >
            <el-icon class="banner-icon"><CircleClose /></el-icon>
            <div class="banner-body">
              <div class="banner-title">规则自动匹配失败：{{ recommendError }}</div>
            </div>
            <el-button
              size="small"
              type="danger"
              plain
              :icon="Refresh"
              :loading="recommending"
              @click="runRecommend"
            >
              重试匹配
            </el-button>
          </div>

          <!-- 409 Rule Version / Point Conflict Alert -->
          <div v-if="hasRuleConflict && !recommendError" class="swiss-banner is-danger block-gap" role="alert">
            <el-icon class="banner-icon"><CircleClose /></el-icon>
            <div class="banner-body">
              <div class="banner-title">规则冲突：{{ conflictMessage }}</div>
              <div class="banner-desc">
                材料已保留。请重试匹配，或打开「查看与调整」更换失效的规则。
              </div>
            </div>
            <el-button
              size="small"
              type="danger"
              plain
              :icon="Refresh"
              :loading="recommending"
              @click="runRecommend"
            >
              重试匹配
            </el-button>
          </div>

          <template v-if="hasRecommended && !recommending">
            <div class="selection-breakdown">
              专项按勾选执行 ·
              <span v-if="availableCustomCount">自选 {{ totalCustomPoints }} / {{ availableCustomCount }} 项</span>
              <span v-else>当前组没有自选规则{{ addableTags.length ? '，可在「查看与调整」中浏览其他专项' : '' }}</span>
            </div>
            <div v-for="change in ruleChanges" :key="change" class="basis-note" role="status">{{ change }}</div>
            <div class="matched-groups">
              <span class="matched-rule"><el-icon><Lock /></el-icon>通用必审 {{ globalPoints.length }} 项</span>
              <span v-if="globalOptions?.custom_points.length" class="matched-rule">
                通用自选 {{ globalOptions.selected_custom_ids.length }} / {{ globalOptions.custom_points.length }} 项
              </span>
              <span v-for="card in tagCards" :key="card.tag_id" class="matched-rule"
                :class="{ 'is-invalid': !card.version_id || isCardConflicted(card) }"
                :title="card.versions.find((v) => v.id === card.version_id)?.name">
                <span>{{ card.tag_name }}</span>
                <span v-if="card.version_id">可选 {{ card.custom_points.length }} 项 · 已选 {{ card.selected_custom_ids.length }} 项</span>
                <span v-else>待选版本</span>
              </span>
              <span v-if="!tagCards.length && !uncoveredTags.length" class="muted-note">未匹配到专项规则</span>
            </div>
            <div v-if="missingBasisCount" class="basis-note">
              <el-icon><Warning /></el-icon>{{ missingBasisCount }} 项缺少可读的合同依据
            </div>
            <div v-if="form.project_id && !noContract" class="muted-note">
              以上为基础规则。提交时另合并该项目与本次合同版本匹配的已确认规则。
            </div>
            <!-- Prominent Amber Confirmation Card for Uncovered Tags (Two-Choice Mandatory Gate) -->
            <div
              v-if="uncoveredTags.length > 0"
              class="uncovered-confirm-card block-gap"
              data-uncovered-tags-card
              role="region"
              aria-label="未覆盖标签确认"
            >
              <div class="uncovered-card-head">
                <el-icon class="uncovered-head-icon"><WarnTriangleFilled /></el-icon>
                <div class="uncovered-head-text">
                  <strong>
                    {{ uncoveredTags.length }} 个标签未覆盖
                  </strong>
                  <span>
                    可在「查看与调整」中添加已有版本、前往规则管理发布新版本，或确认按现有规则继续。
                  </span>
                </div>
              </div>

              <div class="uncovered-tag-list">
                <div v-for="ut in uncoveredTags" :key="ut.tag_id" class="uncovered-tag-item">
                  <div class="uncovered-tag-main">
                    <span class="swiss-chip is-missing">
                      <el-icon><Warning /></el-icon>
                      <span>未覆盖</span>
                    </span>
                    <strong class="uncovered-tag-name">{{ ut.tag_name }}</strong>
                    <span class="muted-note">未选用有效版本</span>
                  </div>
                  <div v-if="ut.match_reasons.length" class="uncovered-tag-reason">
                    识别线索：{{ ut.match_reasons.join('；') }}
                  </div>
                </div>
              </div>

              <div class="uncovered-choice-bar">
                <el-checkbox v-model="ackUncoveredTags" class="ack-checkbox">
                  确认继续，仅使用通用必审和本次勾选的规则
                </el-checkbox>
                <el-button
                  size="small"
                  type="warning"
                  plain
                  :icon="TopRight"
                  @click="router.push('/rules')"
                >
                  前往规则管理配置并发布
                </el-button>
              </div>
            </div>
          </template>
        </section>

        <!-- Supersedes Material / Rule / Model Diff Checklist & Mandatory Confirmation -->
        <div
          v-if="activeSupersedesApproval && supersedesAllChanges.length > 0"
          class="supersedes-changes-callout"
          data-supersedes-changes-card
          role="region"
          aria-label="补件变更核对清单"
        >
          <div class="callout-head">
            <span class="swiss-chip is-missing">
              <el-icon><Warning /></el-icon>
              <span>补件配置变更核对（{{ supersedesAllChanges.length }} 项）</span>
            </span>
            <strong class="callout-headline">
              检测到原报告材料、规则或模型发生以下缺失、版本修订或自动调整，请核对确认后再提交：
            </strong>
          </div>

          <ul class="supersedes-change-list">
            <li v-for="chg in supersedesAllChanges" :key="chg.key" class="supersedes-change-row">
              <span class="swiss-chip" :class="chg.toneCls">
                <span>{{ chg.tagLabel }}</span>
              </span>
              <span>{{ chg.text }}</span>
            </li>
          </ul>

          <div class="callout-actions-row">
            <el-checkbox v-model="ackSupersedesChanges" class="ack-checkbox">
              我已核对上述材料/规则/模型变更，确认按当前配置发起补件审核
            </el-checkbox>
          </div>
        </div>
      </div>

      <aside class="surface-card audit-settings" aria-label="审核设置">
        <div class="material-head">
          <h2 class="surface-card-title">本次审核</h2>
          <el-button link type="primary" :icon="EditPen" :aria-expanded="optionalConfigOpen" :disabled="!form.title.trim()"
            @click="optionalConfigOpen = !optionalConfigOpen">
            {{ optionalConfigOpen ? '收起' : '标题与备注' }}
          </el-button>
        </div>
        <div v-if="!optionalConfigOpen" class="title-preview" :title="form.title">
          {{ form.title }}<span v-if="form.notes.trim()"> · 已附备注</span>
        </div>
        <div v-else class="optional-config-body">
          <el-input v-model="form.title" maxlength="120" show-word-limit placeholder="填写审核标题"
            aria-label="批次审核标题" @input="titleEdited = true" />
          <el-input v-model="form.notes" type="textarea" :rows="2" maxlength="500" show-word-limit
            aria-label="任务备注" placeholder="任务备注（选填）" />
        </div>

        <div class="setting-item" data-execute-approval-panel>
          <label for="execute-project">所属项目 <span v-if="!activeSupersedesApproval" class="muted-note">选填</span></label>
          <el-select
            id="execute-project" v-model="form.project_id" data-execute-project-select
            :clearable="!activeSupersedesApproval" filterable
            :disabled="Boolean(activeSupersedesApproval)" placeholder="不选项目，仅自检"
          >
            <el-option v-if="!activeSupersedesApproval" label="不选项目，仅自检" value="" />
            <el-option v-for="p in effectiveProjectOptions" :key="p.id"
              :label="formatApprovalProjectOption(p)" :value="p.id" />
          </el-select>
          <el-checkbox v-if="form.project_id" v-model="form.auto_submit" data-execute-auto-submit>
            审核完成后自动送审
          </el-checkbox>
          <span v-if="activeSupersedesApproval" class="muted-note">
            {{ willSubmit ? '送审成功后接替原单，未送审则保留原单。' : '保留原单，可在报告中手动送审。' }}
          </span>
        </div>

        <div class="setting-item">
          <label for="execute-model">审核模型</label>
          <el-select id="execute-model" v-model="form.model_id" placeholder="选择文本审核模型">
            <el-option v-for="m in enabledModels" :key="m.id" :label="m.name" :value="m.id">
              <div class="model-opt-row">
                <span class="model-opt-name">{{ m.name }}{{ m.is_default_audit ? '（默认）' : '' }}</span>
                <span v-if="m.model_id" class="mono-text model-opt-id">{{ m.model_id }}</span>
              </div>
            </el-option>
          </el-select>
          <div v-if="!initLoading && !enabledModels.length" class="form-warn-note">
            <el-icon><WarnTriangleFilled /></el-icon>
            请在模型管理中启用文本模型
          </div>
        </div>

        <div class="submit-area">
          <div v-if="selectedFileSummary" class="selection-summary tabular-nums" role="status">{{ selectedFileSummary }}</div>
          <div v-if="selectedModelObj" class="model-notice">所选模型会分批接收材料和合同的全部可读原文，逐条核验并比对各份材料，可能产生多次调用费用。</div>
          <div v-if="hasPendingSelections" class="submit-hint needs-attention" role="status">
            <el-icon><InfoFilled /></el-icon>有复选框待核。仍可审核可读正文，本次不会自动送审。核实后请用新版材料重新审核。
          </div>
          <div v-if="submitBlockReason" class="submit-hint" role="status"
            :class="{ 'needs-attention': hasDeliverySource && !recommending && !uploading }">
            <el-icon><InfoFilled /></el-icon>{{ submitBlockReason }}
          </div>
          <el-button type="primary" size="large" :icon="DocumentChecked" data-execute-submit
            :loading="submitting" :disabled="Boolean(submitBlockReason)" @click="submit">
            {{ submitLabel }}
          </el-button>
        </div>
      </aside>
    </div>

    <el-drawer v-model="rulesOpen" title="审核规则" size="min(85%, 850px)" destroy-on-close>
      <div class="rule-details">
        <AuditRuleCardsSection
          v-model:show-global-list="showGlobalList"
          variant="execute"
          :optional-groups="optionalGroups"
          :tags="allTags"
          :global-points="globalPoints"
          :cards="tagCards"
          :addable-tags="addableTags"
          :disabled="recommending || addingTag || tagCards.some((c) => c.loading)"
          :adding-tag="addingTag"
          :missing-contract="noContract || contractSummary.allUnreadable"
          :conflict-point-ids="conflictPointIds"
          :conflict-version-ids="conflictVersionIds"
          :uncovered-count="uncoveredTags.length"
          @change-options="changeOptions"
          @version-change="onVersionChange"
          @add-tag="addTagCard"
          @remove-tag="removeTagCard"
        >
          <template #before-picker>
            <div class="muted-note rule-drawer-note">专项规则仅执行本次勾选的项目，切换版本后请重新勾选该组。</div>
            <div v-if="form.project_id && !noContract" class="muted-note rule-drawer-note">
              已确认的适用合同条款会另行合并，取消自选不会取消合同要求。
            </div>
          </template>
        </AuditRuleCardsSection>
      </div>
      <template #footer>
        <div class="rule-footer">
          <span>已选 {{ totalSelectedPoints }} 项 · 通用必审 {{ globalPoints.length }} 项 · 自选 {{ totalCustomPoints }} 项</span>
          <el-button type="primary" @click="rulesOpen = false">完成</el-button>
        </div>
      </template>
    </el-drawer>

    <!-- Material Library Picker Dialog -->
    <el-dialog
      v-model="pickerVisible"
      :title="`从资料库选择${pickerTarget === 'contract' ? '合同依据' : '验收材料'}`"
      width="940px"
      destroy-on-close
    >
      <!-- Contract Basis Quick Filter Switch (Default ON: Contract & Supplement prioritized) -->
      <div v-if="pickerTarget === 'contract'" class="contract-picker-quick-bar">
        <div class="quick-switch-group" role="group" aria-label="合同依据用途快捷筛选">
          <button
            type="button"
            class="quick-switch-btn"
            :class="{ 'is-active': pickerContractOnly && !pickerQuery.purpose }"
            @click="setPickerContractOnly(true)"
          >
            仅看合同与补充协议
          </button>
          <button
            type="button"
            class="quick-switch-btn"
            :class="{ 'is-active': !pickerContractOnly && !pickerQuery.purpose }"
            @click="setPickerContractOnly(false)"
          >
            全部用途
          </button>
        </div>
        <span class="muted-note">
          默认优先展示合同主文与补充协议；切至「全部用途」或按用途筛选可自由选择任意材料作为合同依据
        </span>
      </div>

      <div class="filter-bar">
        <el-input
          v-model="pickerQuery.q"
          placeholder="搜索文件名"
          clearable
          style="width: 220px"
          :prefix-icon="Search"
          @keyup.enter="searchPicker"
          @clear="searchPicker"
        />
        <el-select
          v-model="pickerQuery.folder_id"
          clearable
          placeholder="全部文件夹"
          style="width: 170px"
          @change="searchPicker"
        >
          <el-option v-for="f in folders" :key="f.id" :label="f.name" :value="f.id" />
        </el-select>
        <el-select
          v-model="pickerQuery.purpose"
          clearable
          placeholder="按细分用途筛选"
          style="width: 190px"
          @change="onPickerPurposeChange"
        >
          <el-option
            v-for="o in MATERIAL_PURPOSE_OPTIONS"
            :key="o.value"
            :label="o.label"
            :value="o.value"
          />
        </el-select>
        <el-button type="primary" :icon="Search" @click="searchPicker">查询</el-button>
        <el-button :icon="Refresh" :loading="pickerLoading" @click="loadPicker">刷新</el-button>
      </div>

      <el-table
        ref="pickerTableRef"
        v-loading="pickerLoading"
        :data="pickerRows"
        row-key="id"
        max-height="420"
        class="picker-table"
        style="width: 100%"
        @selection-change="onPickerSelectionChange"
        @row-click="onPickerRowClick"
      >
        <el-table-column type="selection" reserve-selection width="44" />
        <el-table-column label="文件名" min-width="220" show-overflow-tooltip>
          <template #default="{ row }">
            <span class="picker-filename">{{ row.name }}</span>
          </template>
        </el-table-column>
        <el-table-column label="用途分类" width="168">
          <template #default="{ row }">
            <span
              v-if="isContractPurpose(row.purpose)"
              class="swiss-chip is-brand"
            >
              <span>{{ materialPurposeLabel(row.purpose) }}</span>
            </span>
            <span v-else class="muted-status-text">{{ materialPurposeLabel(row.purpose) }}</span>
          </template>
        </el-table-column>
        <el-table-column label="可读性 / 解析" min-width="160">
          <template #default="{ row }">
            <span
              v-if="resolveMaterialReadability(row).state === 'unreadable'"
              class="swiss-chip is-fail"
            >
              <el-icon><Warning /></el-icon>
              <span>{{ resolveMaterialReadability(row).summaryText }}</span>
            </span>
            <span
              v-else-if="resolveMaterialReadability(row).state === 'partial'"
              class="swiss-chip is-missing"
            >
              <el-icon><Warning /></el-icon>
              <span>{{ resolveMaterialReadability(row).statusLabel }}</span>
            </span>
            <span
              v-else-if="isNormalParsed(row.parse_status)"
              class="muted-status-text mono-text tabular-nums"
            >
              {{ resolveMaterialReadability(row).summaryText }}
            </span>
            <span v-else class="swiss-chip" :class="parseStatusVisual(row.parse_status).cls">
              <el-icon :class="{ 'is-spinning': parseStatusVisual(row.parse_status).spin }">
                <component :is="parseStatusVisual(row.parse_status).icon" />
              </el-icon>
              <span>{{ parseStatusVisual(row.parse_status).label }}</span>
            </span>
          </template>
        </el-table-column>
        <el-table-column label="文件大小" width="100">
          <template #default="{ row }">
            <span class="mono-text tabular-nums">{{ formatFileSize(row.size) }}</span>
          </template>
        </el-table-column>
        <el-table-column label="已归属" width="96">
          <template #default="{ row }">
            <span v-if="isInBucket(row.id) === 'contract'" class="muted-status-text">合同依据</span>
            <span v-else-if="isInBucket(row.id) === 'delivery'" class="muted-status-text">
              验收材料
            </span>
            <span v-else class="muted-dash">—</span>
          </template>
        </el-table-column>
      </el-table>

      <div class="pagination-bar tabular-nums">
        <el-pagination
          :current-page="pickerQuery.page"
          :page-size="pickerQuery.page_size"
          :total="pickerTotal"
          :page-sizes="LIST_PAGE_SIZES"
          layout="total, sizes, prev, pager, next"
          @current-change="onPickerPage"
          @size-change="onPickerSize"
        />
      </div>

      <template #footer>
        <el-button @click="pickerVisible = false">取消</el-button>
        <el-button type="primary" :icon="Plus" @click="confirmPicker">
          加入所选（<span class="mono-text tabular-nums">{{ pickerSelection.length }}</span>）
        </el-button>
      </template>
    </el-dialog>
  </div>
</template>

<style scoped>
.execute-page-header, .supersedes-card-head { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; }
.execute-title-wrap { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
.supersedes-rectify-card { margin-bottom: 12px; padding: 12px 16px; border-radius: 4px; box-shadow: none; border: 1px solid var(--status-fail-bd, #F0C0BD); border-left: 3px solid var(--status-fail); background: var(--bg-surface); display: flex; flex-direction: column; gap: 10px; }
.supersedes-head-left, .supersedes-head-actions, .banner-actions, .callout-head { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.supersedes-card-title { font-size: 14px; color: var(--text-primary); }
.supersedes-meta-text { font-size: 12.5px; color: var(--text-secondary); }
.supersedes-overall-note { padding: 8px 12px; background: var(--status-fail-bg); border: 1px solid var(--status-fail-bd, #F0C0BD); border-radius: 4px; font-size: 13px; line-height: 1.5; color: var(--text-primary); }
.supersedes-note-label { font-weight: 600; color: var(--status-fail); }
.supersedes-items-box { border: 1px solid var(--border-light); border-radius: 4px; overflow: hidden; background: var(--bg-surface); }
.supersedes-items-title { padding: 6px 12px; font-size: 12px; font-weight: 600; color: var(--text-secondary); background: var(--bg-subtle); border-bottom: 1px solid var(--border-light); }
.supersedes-item-row { display: flex; align-items: baseline; gap: 8px; padding: 7px 12px; font-size: 12.5px; line-height: 1.5; flex-wrap: wrap; }
.supersedes-item-row + .supersedes-item-row { border-top: 1px solid var(--border-light); }
.supersedes-item-name { color: var(--text-primary); }
.supersedes-item-opinion { color: var(--text-secondary); flex: 1; min-width: 180px; }

.execute-grid { display: grid; grid-template-columns: minmax(0, 1fr) clamp(330px, 30%, 380px); align-items: start; gap: 16px; }
.execute-content { display: grid; min-width: 0; gap: 16px; grid-template-columns: minmax(0, 1fr); }
.audit-execute .surface-card { box-shadow: none; }
.material-head, .upload-note, .rule-footer { display: flex; align-items: center; justify-content: space-between; gap: 10px; flex-wrap: wrap; }
.material-head h2 { margin: 0; }
.material-tools, .folder-summary, .matched-groups, .matched-rule, .directory-link, .submit-hint, .basis-note, .rule-status { display: flex; align-items: center; gap: 8px; }
.material-tools :deep(.el-button + .el-button) { margin-left: 0; }
.folder-box { width: 145px; }
.upload-drop { margin-top: 16px; width: 100%; min-height: clamp(150px, 23vh, 220px); border: 1px dashed var(--brand-primary-border); border-radius: var(--radius-md); background: #f8faff; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 6px; font: inherit; font-size: 14px; color: var(--text-secondary); cursor: pointer; }
.upload-drop > * { pointer-events: none; }
.upload-drop:hover, .upload-drop.is-dragging { background: var(--brand-primary-soft); border-color: var(--brand-primary); }
.drop-icon { color: var(--brand-primary); font-size: 40px; margin-bottom: 2px; }
.upload-drop strong, .directory-link:hover, .rule-status .el-icon { color: var(--brand-primary); }
.folder-summary { margin-top: 12px; font-size: 13px; color: var(--text-secondary); overflow-wrap: anywhere; }
.file-icon { color: var(--text-muted); flex-shrink: 0; }
.upload-note { margin-top: 10px; font-size: 12px; color: var(--text-muted); }
.directory-link { padding: 0; border: none; background: none; cursor: pointer; max-width: 50%; font: inherit; color: var(--text-secondary); gap: 4px; }
.directory-link span, .title-preview { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.contract-head { margin-top: 17px; padding-top: 16px; border-top: 1px solid var(--border-light); }
.contract-head .material-tools { gap: 18px; }
.rule-status, .matched-groups, .basis-note, .rules-summary > .muted-note, .rules-summary > .swiss-banner, .rules-summary > .uncovered-confirm-card { margin-top: 12px; font-size: 13px; }
.rule-status { color: var(--text-muted); }
.matched-groups { flex-wrap: wrap; }
.matched-rule { font-size: 13px; color: var(--brand-primary); background: var(--brand-primary-soft); padding: 4px 9px; border-radius: var(--radius-sm); overflow-wrap: anywhere; gap: 5px; }
.matched-rule:first-child { color: var(--text-secondary); background: var(--bg-subtle); }
.matched-rule.is-invalid { color: var(--status-fail); background: var(--status-fail-bg); }
.matched-rule span:last-child { white-space: nowrap; }
.basis-note, .submit-hint.needs-attention { color: var(--status-missing); }
.selection-breakdown { display: flex; align-items: center; flex-wrap: wrap; gap: 6px; color: var(--text-secondary); font-size: 13px; margin-bottom: 8px; }
.rule-drawer-note { margin-bottom: 14px; }
.contract-banner-gap { margin-top: 12px; }
.rule-footer { font-size: 13px; color: var(--text-secondary); }
.audit-settings { position: sticky; top: 68px; min-width: 0; }
.title-preview { color: var(--text-muted); font-size: 13px; margin-top: 6px; }
.setting-item, .optional-config-body, .submit-area { display: flex; flex-direction: column; gap: 7px; margin-top: 16px; font-size: 13px; font-weight: 500; color: var(--text-secondary); }
.setting-item .muted-note { margin-left: 4px; }
.setting-item [data-execute-auto-submit] { height: 24px; align-self: flex-start; }
.setting-item :deep(.el-checkbox__label) { font-size: 13px; }
.directory-link:focus-visible, .upload-drop:focus-visible { outline: 2px solid var(--brand-primary); outline-offset: 2px; }
.submit-area { font-weight: 400; padding-top: 16px; border-top: 1px solid var(--border-light); gap: 10px; }
.model-notice, .submit-hint { color: var(--text-muted); font-size: 12.5px; line-height: 1.55; }
.selection-summary { color: var(--text-primary); font-size: 13px; font-weight: 500; }
.submit-area .el-button { width: 100%; margin-top: 2px; }
.submit-hint { gap: 5px; }
.submit-hint .el-icon { flex-shrink: 0; }

.swiss-chip { display: inline-flex; align-items: center; gap: 4px; padding: 2px 7px; border-radius: 3px; font-size: 12px; line-height: 1.4; font-weight: 500; border: 1px solid var(--border-light); background: var(--bg-subtle); color: var(--text-secondary); white-space: nowrap; flex-shrink: 0; }
.swiss-chip.is-pass { color: var(--status-pass); background: var(--status-pass-bg); border-color: var(--status-pass-bd, #B6DFC7); }
.swiss-chip.is-fail { color: var(--status-fail); background: var(--status-fail-bg); border-color: var(--status-fail-bd, #F0C0BD); }
.swiss-chip.is-missing { color: var(--status-missing); background: var(--status-missing-bg); border-color: var(--status-missing-bd, #EBD1A7); }
.swiss-chip.is-incomplete { color: var(--status-incomplete); background: var(--status-incomplete-bg); border-color: var(--status-incomplete-bd, #CBD2DC); }
.swiss-chip.is-brand { color: var(--brand-primary); background: var(--brand-primary-soft, #EBF0FA); border-color: var(--brand-primary-border, #BAC8E8); }
.swiss-chip.is-neutral { color: var(--text-secondary); background: var(--bg-subtle); border-color: var(--border-light); }

.swiss-banner { display: flex; align-items: flex-start; gap: 10px; padding: 10px 14px; border: 1px solid var(--border-light); border-left-width: 3px; border-radius: 4px; background: var(--bg-subtle); flex-wrap: wrap; }
.swiss-banner.compact-banner { padding: 8px 12px; align-items: center; }
.swiss-banner.is-warning { background: var(--status-missing-bg); border-color: var(--status-missing-bd, #EBD1A7); border-left-color: var(--status-missing); }
.swiss-banner.is-warning .banner-icon, .swiss-banner.is-warning .banner-title { color: var(--status-missing); }
.swiss-banner.is-danger { background: var(--status-fail-bg); border-color: var(--status-fail-bd, #F0C0BD); border-left-color: var(--status-fail); }
.swiss-banner.is-danger .banner-icon, .swiss-banner.is-danger .banner-title { color: var(--status-fail); }
.banner-icon { font-size: 16px; margin-top: 2px; flex-shrink: 0; }
.compact-banner .banner-icon { margin-top: 0; }
.banner-body { flex: 1; min-width: 220px; }
.banner-title { font-size: 13px; font-weight: 600; line-height: 1.45; }
.banner-desc { margin-top: 3px; font-size: 12.5px; line-height: 1.5; color: var(--text-secondary); }

.upload-telemetry { margin-top: 10px; padding-top: 10px; border-top: 1px solid var(--brand-primary-border, #BAC8E8); display: flex; flex-direction: column; gap: 8px; }
.upload-status-bar { display: flex; align-items: center; gap: 8px; font-size: 12.5px; flex-wrap: wrap; }
.muted-status-text { color: var(--text-muted); font-size: 12.5px; }
.material-list { border: 1px solid var(--border-light); border-radius: 4px; max-height: clamp(176px, calc(100vh - 542px), 330px); overflow: auto; margin-top: 14px; }
.contracts-list { max-height: 170px; }
.material-row { display: flex; flex-direction: column; gap: 8px; padding: 8px 12px; background: var(--bg-surface); }
.material-row + .material-row { border-top: 1px solid var(--border-light); }
.material-row:hover { background: var(--bg-subtle); }
.material-row-top { display: flex; align-items: center; justify-content: space-between; gap: 10px; }
.material-main { flex: 1; min-width: 0; }
.material-name-row { display: flex; align-items: center; gap: 8px; min-width: 0; flex-wrap: wrap; }
.material-name { font-weight: 500; color: var(--text-primary); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.material-meta { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; font-size: 12px; color: var(--text-muted); margin-top: 2px; }
.meta-sep { color: var(--border-strong); }
.meta-path { max-width: 220px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.material-actions { display: flex; align-items: center; gap: 6px; flex-shrink: 0; }

.contract-inline-alert { padding: 6px 10px; border-radius: 3px; font-size: 12px; line-height: 1.5; border-left: 2px solid var(--border-strong); }
.contract-inline-alert.is-danger { background: var(--status-fail-bg); border-left-color: var(--status-fail); color: var(--status-fail); font-weight: 500; }
.contract-inline-alert.is-warning { background: var(--status-missing-bg); border-left-color: var(--status-missing); color: var(--status-missing); }
.contract-inline-alert.is-processing { background: var(--brand-primary-soft, #EBF0FA); border-left-color: var(--brand-primary); color: var(--brand-primary); }
.contract-reason-sub { margin-top: 2px; font-weight: 400; color: var(--text-secondary); }
.reparse-diag-box { padding: 8px 10px; border-radius: 3px; background: var(--bg-subtle); border: 1px solid var(--status-fail-bd, #F0C0BD); border-left: 3px solid var(--status-fail); font-size: 12px; line-height: 1.5; color: var(--text-secondary); display: flex; flex-direction: column; gap: 3px; }
.diag-title { font-weight: 600; color: var(--status-fail); }
.diag-line strong { color: var(--text-primary); }
.block-gap { margin-bottom: 10px; }

.uncovered-confirm-card { padding: 12px 14px; background: var(--status-missing-bg); border: 1px solid var(--status-missing-bd, #EBD1A7); border-left: 3px solid var(--status-missing); border-radius: 4px; display: flex; flex-direction: column; gap: 10px; }
.uncovered-card-head { display: flex; align-items: flex-start; gap: 9px; }
.uncovered-head-icon { color: var(--status-missing); font-size: 17px; margin-top: 2px; flex-shrink: 0; }
.uncovered-head-text { display: flex; flex-direction: column; gap: 3px; font-size: 12.5px; line-height: 1.5; color: var(--text-secondary); }
.uncovered-head-text strong { font-size: 13.5px; color: var(--status-missing); }
.uncovered-tag-list { display: flex; flex-direction: column; gap: 6px; padding: 8px 10px; background: var(--bg-surface); border: 1px solid var(--status-missing-bd, #EBD1A7); border-radius: 4px; }
.uncovered-tag-item { display: flex; flex-direction: column; gap: 2px; }
.uncovered-tag-item + .uncovered-tag-item { padding-top: 6px; border-top: 1px solid var(--border-light); }
.uncovered-tag-main { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.uncovered-tag-name { font-size: 13px; color: var(--text-primary); }
.uncovered-tag-reason { font-size: 12px; color: var(--text-muted); padding-left: 2px; }
.uncovered-choice-bar { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; }

.muted-note { font-size: 12px; font-weight: 400; color: var(--text-muted); }
.picker-table :deep(.el-table__row) { cursor: pointer; }
.model-opt-row { display: flex; align-items: center; justify-content: space-between; gap: 10px; width: 100%; }
.model-opt-name, .picker-filename { font-weight: 500; color: var(--text-primary); }
.model-opt-id { font-size: 12px; color: var(--text-muted); }
.form-warn-note { display: flex; align-items: center; gap: 6px; margin-top: 6px; font-size: 12px; color: var(--status-missing); }

.supersedes-changes-callout { margin-top: 12px; padding: 12px 14px; border-radius: 4px; background: var(--status-missing-bg); border: 1px solid var(--status-missing-bd, #EBD1A7); border-left: 3px solid var(--status-missing); display: flex; flex-direction: column; gap: 8px; }
.supersedes-change-list { margin: 0; padding: 8px 10px; list-style: none; background: var(--bg-surface); border: 1px solid var(--status-missing-bd, #EBD1A7); border-radius: 4px; display: flex; flex-direction: column; gap: 6px; }
.supersedes-change-row { display: flex; align-items: center; gap: 8px; font-size: 12.5px; color: var(--text-primary); flex-wrap: wrap; }
.callout-headline { font-size: 13px; color: var(--text-primary); line-height: 1.5; }
.callout-actions-row { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; padding-top: 4px; }
.ack-checkbox { height: auto; }
.ack-checkbox :deep(.el-checkbox__label) { font-size: 13px; font-weight: 500; color: var(--text-primary); white-space: normal; line-height: 1.45; }

.contract-picker-quick-bar { display: flex; align-items: center; justify-content: space-between; gap: 10px; flex-wrap: wrap; margin-bottom: 10px; padding: 8px 10px; background: var(--bg-subtle); border: 1px solid var(--border-light); border-radius: 4px; }
.quick-switch-group { display: inline-flex; align-items: center; padding: 2px; background: var(--bg-surface); border: 1px solid var(--border-light); border-radius: 4px; }
.quick-switch-btn { appearance: none; border: 0; background: transparent; font-family: inherit; font-size: 12.5px; padding: 4px 10px; border-radius: 3px; color: var(--text-secondary); cursor: pointer; transition: background-color 0.14s ease, color 0.14s ease; }
.quick-switch-btn.is-active { background: var(--brand-primary); color: var(--bg-surface); font-weight: 600; }
.muted-dash { color: var(--text-muted); }

@keyframes swiss-spin { to { transform: rotate(360deg); } }
.is-spinning { animation: swiss-spin 1.1s linear infinite; }
@media (prefers-reduced-motion: reduce) { .is-spinning { animation: none; transition: none; } }
@media (forced-colors: active) {
  .swiss-chip, .swiss-banner, .supersedes-rectify-card, .supersedes-changes-callout, .uncovered-confirm-card, .reparse-diag-box { border-color: CanvasText; }
}
@media (max-width: 1050px) {
  .execute-grid { grid-template-columns: minmax(0, 1fr); }
  .audit-settings { position: static; }
}
</style>
