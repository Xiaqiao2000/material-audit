<script setup lang="ts">
import CheckboxReviewDialog from '@/components/CheckboxReviewDialog.vue'
import CheckboxReviewActions from '@/components/CheckboxReviewActions.vue'
import { useCheckboxReview } from '@/utils/checkboxReview'
import { DEFAULT_LIST_PAGE_SIZE, LIST_PAGE_SIZES } from '@/utils/listPagination'
import AuditRuleCardsSection from '@/components/audit/AuditRuleCardsSection.vue'
import ContractReadabilityBanner from '@/components/audit/ContractReadabilityBanner.vue'
import {
  type AuditRuleTagCard,
  type BadgeVisual,
  type RuleChoiceInput,
  applyOptionalSelectionChange,
  computeAddableTags,
  isDeterministic4xx,
  isNormalParsed,
  parseSingleQuery,
  parseStatusVisual,
  readApiErrorIdList,
  resolveComponentGroupsParallel,
  switchRuleCardVersion,
} from '@/composables/useAuditRuleSelection'
import {
  applyMaterialToContractBriefs,
  extractBatchProjectHint,
  formatContractInlineNote,
  mergeEffectiveContracts,
  useContractReparse,
} from '@/composables/useContractReparse'
import { loadComponentGroup, loadGlobalOptions, ruleSelections, validCustomIds, type OptionalGroup } from '@/utils/optionalRules'
import PagedRows from '@/components/PagedRows.vue'
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  ArrowRight,
  CircleCheck,
  CircleClose,
  Clock,
  Delete,
  Document,
  DocumentChecked,
  InfoFilled,
  Loading,
  Lock,
  Plus,
  Refresh,
  RefreshRight,
  Remove,
  Search,
  TopRight,
  WarnTriangleFilled,
  Warning,
} from '@element-plus/icons-vue'
import { ApiError, getErrorMessage as errMsg } from '@/api/http'
import { useAuthStore } from '@/stores/auth'
import { listRecords } from '@/api/records'
import {
  createAudit,
  getAuditDetail,
  getAuditLineage,
  reauditFromReport,
  recommendAuditRules,
} from '@/api/audits'
import { getApprovalSource, listApprovalProjects } from '@/api/approvals'
import { listGlobalMandatoryPoints, listTags } from '@/api/rules'
import { listModels } from '@/api/models'
import { listFolders, listMaterials } from '@/api/materials'
import type {
  ApprovalProjectItem,
  ApprovalSourceResponse,
  AuditCoverageState,
  AuditDetailResponse,
  AuditSnapshotFileRef,
  ContractFileBrief,
  FolderItem,
  LineageItem,
  MaterialItem,
  ModelConfigItem,
  OperationRecordItem,
  PointReviewProgress,
  RulePointItem,
  RuleSelectionInput,
  TagItem,
} from '@/api/types'
import { hasPointReview, pointReviewComplete, reviewLabel, reviewModeLabel, reviewUnitKind } from '@/utils/auditCoverage'
import {
  MATERIAL_PURPOSE_OPTIONS,
  RECORD_TYPE_LABEL,
  TASK_STATUS_META,
  formatActorLabel,
  formatActorTitle,
  formatDateTime,
  formatSelectionCounts,
  isTerminalTaskStatus,
  materialPurposeLabel,
} from '@/utils/format'
import { createIdempotencyKey } from '@/utils/idempotency'
import { defaultAuditMaterialRole, evaluateAuditMaterialSelection } from '@/utils/auditSelection'
import {
  canRetryContractReadability,
  hasSelectionReview,
  resolveMaterialReadability,
  summarizeContractReadability,
} from '@/utils/readability'
import { buildDefaultBatchAuditTitle, isSystemSingleFileTitle } from '@/utils/batchTitle'
import {
  getReviewStageMeta,
  parseReviewStageQuery,
} from '@/utils/reviewStage'
import { isApprovalOpen } from '@/utils/approval'

type TabName = 'report' | 'library'

interface ReauditForm {
  title: string
  model_id: string
  cards: AuditRuleTagCard[]
  tags: TagItem[]
  globalPoints: RulePointItem[]
  global: OptionalGroup | null
  ruleNotice: string
}

interface PickedMaterial {
  item: MaterialItem
  role: 'contract' | 'material'
}

const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()

const activeTab = ref<TabName>('report')

function taskStatusVisual(
  status: string | null | undefined,
  coverage?: AuditCoverageState,
  rules?: AuditCoverageState,
  review?: PointReviewProgress & { strict_full_text?: boolean; fast_full_text?: boolean },
): BadgeVisual {
  const s = status || ''
  const label = (s && TASK_STATUS_META[s]?.label) || s || '—'
  const pointIncomplete = Boolean(
    review && !review.fast_full_text && rules !== 'screening'
      && (reviewUnitKind(review) === 'unknown' || ((hasPointReview(review) || reviewUnitKind(review) === 'group') && !pointReviewComplete(review))),
  )
  const effectiveRules: AuditCoverageState | undefined = rules === 'complete' && pointIncomplete ? 'incomplete' : rules
  switch (s) {
    case 'completed':
      if (!coverage) return { label: '任务已结束', cls: 'is-neutral', icon: InfoFilled }
      if (coverage !== 'complete' || effectiveRules !== 'complete') {
        return { label: reviewLabel(coverage, effectiveRules), cls: 'is-incomplete', icon: InfoFilled }
      }
      return { label: 'AI 核验已完成', cls: 'is-neutral', icon: CircleCheck }
    case 'partial_success':
      return { label, cls: 'is-missing', icon: Warning }
    case 'running':
      return { label, cls: 'is-brand', icon: Loading, spin: true }
    case 'queued':
      return { label, cls: 'is-incomplete', icon: Clock }
    case 'failed':
    case 'interrupted':
      return { label, cls: 'is-fail', icon: CircleClose }
    case 'cancelled':
      return { label, cls: 'is-incomplete', icon: Remove }
    default:
      return { label, cls: 'is-neutral', icon: InfoFilled }
  }
}

function modeLabel(mode: string | null | undefined): string {
  if (!mode) return '—'
  return RECORD_TYPE_LABEL[mode] ?? mode
}

// ---------------- base data: tags / global points / models / folders / formal projects ----------------
const baseLoading = ref(false)
const baseError = ref(false)
const models = ref<ModelConfigItem[]>([])
const folders = ref<FolderItem[]>([])
const approvalProjects = ref<ApprovalProjectItem[]>([])
const showGlobal = ref(false)
const showSnapFiles = ref(true)
const showLineage = ref(true)

const enabledModels = computed(() =>
  models.value.filter((m) => m.enabled && Boolean(m.capabilities?.supports_text)),
)

function defaultModelId(): string {
  const list = enabledModels.value
  return (list.find((m) => m.is_default_audit) ?? list[0])?.id ?? ''
}

function tagName(tagId: string | undefined): string {
  return reportForm.tags.find(t => t.id === tagId)?.name ?? '未知标签'
}

function formatApprovalProjectOption(p: ApprovalProjectItem): string {
  return `${p.name}（审批经理：${p.manager_name || '待指派'}）`
}

function queryProjectId(): string {
  return parseSingleQuery(route.query.project_id)
}

async function loadBase(invalid?: ApiError): Promise<void> {
  if (baseLoading.value) return
  baseLoading.value = true
  const reportSeq = parentSeq
  const libSeq = recommendSeq
  try {
    const [tags, mandatory, m, f, ap] = await Promise.all([
      listTags(),
      listGlobalMandatoryPoints(),
      listModels(),
      listFolders().catch(() => [] as FolderItem[]),
      listApprovalProjects().catch(() => [] as ApprovalProjectItem[]),
    ])
    // Refresh published versions without mixing selections between the two tabs.
    const global = await loadGlobalOptions(tags, mandatory)
    const [report, library] = await Promise.all([reportForm, libForm].map(form =>
      resolveRules(tags, mandatory, global, form.global, form.cards, invalid),
    ))
    if (reportSeq === parentSeq) Object.assign(reportForm, report)
    if (libSeq === recommendSeq) Object.assign(libForm, library)
    baseError.value = false
    models.value = m
    folders.value = f
    approvalProjects.value = (ap ?? []).filter((p) => p.formal !== false)
    const qPid = queryProjectId()
    if (!invalid && qPid && approvalProjects.value.some((p) => p.id === qPid) && !libProjectId.value) {
      libProjectId.value = qPid
      libAutoSubmit.value = true
    }
    for (const form of [reportForm, libForm]) {
      if (!form.model_id || !enabledModels.value.some((x) => x.id === form.model_id)) {
        form.model_id = defaultModelId()
      }
    }
  } catch (e) {
    baseError.value = true
    ElMessage.error(errMsg(e, '加载规则或模型失败，请刷新规则与模型'))
  } finally {
    baseLoading.value = false
  }
}

// ---------------- forms & tag cards ----------------
function newForm(): ReauditForm {
  return { title: '', model_id: '', cards: [], tags: [], globalPoints: [], global: null, ruleNotice: '' }
}
const reportForm = reactive(newForm())
const libForm = reactive(newForm())
const reportProjectId = ref('')
const reportAutoSubmit = ref(false)
const parentApprovalSource = ref<ApprovalSourceResponse | null>(null)
const libProjectId = ref(queryProjectId())
const libAutoSubmit = ref(Boolean(libProjectId.value))

watch(reportProjectId, (val) => {
  const normalized = typeof val === 'string' ? val.trim() : ''
  if (val !== normalized) {
    reportProjectId.value = normalized
    return
  }
  reportAutoSubmit.value = Boolean(normalized)
}, { flush: 'sync' })

watch(libProjectId, (val) => {
  const normalized = typeof val === 'string' ? val.trim() : ''
  if (val !== normalized) {
    libProjectId.value = normalized
    return
  }
  libAutoSubmit.value = Boolean(normalized)
})

const activeProjectId = computed<string>({
  get: () => (activeTab.value === 'report' ? reportProjectId.value : libProjectId.value),
  set: (v: string) => {
    const normalized = typeof v === 'string' ? v.trim() : ''
    if (activeTab.value === 'report') reportProjectId.value = normalized
    else libProjectId.value = normalized
  },
})

const activeAutoSubmit = computed<boolean>({
  get: () => (activeTab.value === 'report' ? reportAutoSubmit.value : libAutoSubmit.value),
  set: (v: boolean) => {
    if (activeTab.value === 'report') reportAutoSubmit.value = Boolean(v)
    else libAutoSubmit.value = Boolean(v)
  },
})

const activeApprovalProject = computed(
  () => approvalProjects.value.find((p) => p.id === activeProjectId.value) ?? null,
)

const parentHasOpenOrReturnedApproval = computed(() => {
  const st = parentApprovalSource.value?.approval?.status
  return Boolean(st && (isApprovalOpen(st) || st === 'returned'))
})

const libTitleEdited = ref(false)
const cur = computed<ReauditForm>(() => (activeTab.value === 'report' ? reportForm : libForm))

function switchToLibrary(): void {
  if (reportProjectId.value && !libProjectId.value) {
    libProjectId.value = reportProjectId.value
    libAutoSubmit.value = true
  }
  activeTab.value = 'library'
}

function onTitleInput(): void {
  if (activeTab.value === 'library') {
    libTitleEdited.value = true
  }
}

const addTagId = ref('')
watch(activeTab, () => { addTagId.value = '' })
// Discard the auxiliary browse list when the available catalog is reloaded.
const pickerRevision = ref(0)
watch(() => cur.value.tags, () => { pickerRevision.value++ })
const globalPoints = computed(() => cur.value.globalPoints)
const addableTags = computed(() => computeAddableTags(cur.value.tags, cur.value.cards))
const ruleBusy = computed(() => baseLoading.value || baseError.value || submitting.value ||
  cur.value.cards.some(c => c.loading) || (activeTab.value === 'report'
    ? parentDetailLoading.value || !parentDetail.value
    : recommendationStale.value || !librarySelection.value.hasAcceptanceMaterial))
const optionalGroups = computed<OptionalGroup[]>(() =>
  cur.value.global ? [cur.value.global, ...cur.value.cards] : cur.value.cards,
)

async function resolveRules(
  tags: TagItem[], mandatory: RulePointItem[], globalOptions: OptionalGroup | null,
  priorGlobal: Pick<OptionalGroup, 'version_id' | 'selected_custom_ids'> | null,
  choices: RuleChoiceInput[], invalid?: ApiError,
) {
  const badVersions = invalid ? readApiErrorIdList(invalid, 'invalid_version_ids') : []
  const badPoints = invalid ? readApiErrorIdList(invalid, 'invalid_point_ids') : []
  const notices: string[] = []
  const global = globalOptions && {
    ...globalOptions,
    custom_points: globalOptions.custom_points.filter(p => !badPoints.includes(p.id)),
  }
  if (global) {
    if (badVersions.includes(global.version_id)) throw new Error('通用版本已过期，请刷新规则与模型')
    global.selected_custom_ids = priorGlobal?.version_id === global.version_id
      ? validCustomIds(global.custom_points, priorGlobal.selected_custom_ids) : []
  }
  if (priorGlobal && (priorGlobal.version_id !== global?.version_id ||
    priorGlobal.selected_custom_ids.length !== global.selected_custom_ids.length)) {
    notices.push('通用规则已更新，已装载当前必审，请重新核对自选项')
  }
  const resolved = await resolveComponentGroupsParallel(choices, tags, {
    invalidVersions: badVersions,
    invalidPoints: badPoints,
    skipUnavailableUnpinnedMatch: true,
    onDisabled: (c) => `「${c.tag_name}」已停用或没有可用版本，本次未带入`,
    onUnavailable: (c) => `「${c.tag_name}」已停用或没有可用版本，本次未带入`,
    onChanged: (card, choice) => {
      if (choice.version_id && choice.version_id !== card.version_id) {
        return `「${card.tag_name}」原版本失效，已改用「${card.version_name}」，请重新勾选自选项`
      }
      if (choice.selected_custom_ids.length > card.selected_custom_ids.length) {
        return `「${card.tag_name}」已移除失效自选项`
      }
      return null
    },
  })
  notices.push(...resolved.notices)
  return { tags, globalPoints: mandatory, global, cards: resolved.cards, ruleNotice: notices.join('。') }
}

async function changeVersion(card: AuditRuleTagCard, versionId: string): Promise<void> {
  if (ruleBusy.value || !versionId || card.version_id === versionId) return
  const form = cur.value
  await switchRuleCardVersion(card, versionId, {
    isStillValid: () => form.cards.includes(card),
    infoMessage: '已切换版本，请重新勾选该专项的规则',
    errorMessage: `加载「${card.tag_name}」审核点失败，请重新选择版本`,
    clearVersionOnError: true,
  })
}

async function addTag(): Promise<void> {
  const tag = addableTags.value.find(t => t.id === addTagId.value)
  if (!tag || ruleBusy.value) return
  const form = cur.value
  const cards = form.cards
  const card: AuditRuleTagCard = reactive({
    tag_id: tag.id, tag_name: tag.name, version_id: '', version_name: '',
    mandatory_points: [], custom_points: [], selected_custom_ids: [], versions: [],
    manual: true, hint: '手动添加', loading: true,
  })
  cards.push(card)
  addTagId.value = ''
  try {
    const group = await loadComponentGroup({
      tag_id: tag.id, tag_name: tag.name, version_id: '', selected_custom_ids: [],
    })
    if (form.cards !== cards || !cards.includes(card)) return
    if (group) Object.assign(card, { ...group, hint: '手动添加', manual: true, loading: false })
    else ElMessage.warning('该标签暂无可用规则版本')
  } catch (e) {
    ElMessage.error(errMsg(e, `加载「${tag.name}」规则版本失败，请刷新规则与模型`))
  } finally {
    card.loading = false
  }
}

function removeTag(tagId: string): void {
  const form = cur.value
  form.cards = form.cards.filter((c) => c.tag_id !== tagId)
}

function onOptionalChange(group: OptionalGroup, ids: string[]): void {
  if (ruleBusy.value) return
  const form = cur.value
  applyOptionalSelectionChange({
    group,
    ids,
    globalOptions: form.global,
    cards: form.cards,
    allowAddTag: (tagId) => addableTags.value.some((t) => t.id === tagId),
    defaultHint: '手动添加',
    validateIds: true,
  })
}

function toSelections(form: ReauditForm): RuleSelectionInput[] {
  return ruleSelections(form.cards, form.global)
}

const mandatoryCount = computed(() => globalPoints.value.length)
const customCount = computed(() =>
  optionalGroups.value.reduce((sum, g) => sum + g.selected_custom_ids.length, 0),
)
const totalPointCount = computed(() => mandatoryCount.value + customCount.value)

// ---------------- Tab 1: parent report list ----------------
const parentLoading = ref(false)
const parentRows = ref<OperationRecordItem[]>([])
const parentTotal = ref(0)
const parentQuery = reactive({ q: '', page: 1, page_size: DEFAULT_LIST_PAGE_SIZE })

let parentRequest = 0
async function loadParents(): Promise<void> {
  const seq = ++parentRequest
  parentLoading.value = true
  try {
    const data = await listRecords({
      view: 'audit',
      deleted: false,
      q: parentQuery.q.trim() || undefined,
      page: parentQuery.page,
      page_size: parentQuery.page_size,
    })
    if (seq !== parentRequest) return
    parentRows.value = data.items
    parentTotal.value = data.total
  } catch (e) {
    if (seq === parentRequest) ElMessage.error(errMsg(e, '加载审核记录失败'))
  } finally {
    if (seq === parentRequest) parentLoading.value = false
  }
}

function searchParents(): void {
  parentQuery.page = 1
  void loadParents()
}

function onParentSizeChange(size: number): void {
  parentQuery.page_size = size
  searchParents()
}

function onParentPageChange(p: number): void {
  parentQuery.page = p
  void loadParents()
}

function onParentRowClick(row: OperationRecordItem): void {
  if (!row.audit_id) {
    ElMessage.warning('该记录没有关联报告')
    return
  }
  if (!isTerminalTaskStatus(row.status)) {
    ElMessage.warning('该报告尚未结束，必须等待其进入终态后才能发起复审')
  }
  void selectParent(row.audit_id)
}

function parentRowClassName({ row }: { row: OperationRecordItem }): string {
  return row.audit_id && row.audit_id === parentId.value ? 'is-selected-parent-row' : ''
}

// ---------------- Tab 1: selected parent snapshot ----------------
const parentId = ref('')
const parentDetail = ref<AuditDetailResponse | null>(null)
const parentDetailLoading = ref(false)
const lineage = ref<LineageItem[]>([])
const parentStageMeta = computed(() => getReviewStageMeta(parentDetail.value?.review_stage))

const KPI_DEFS: Array<{ key: string; label: string; tone?: string }> = [
  { key: 'total', label: '共' },
  { key: 'pass', label: '通过', tone: 'is-pass' },
  { key: 'fail', label: '不符', tone: 'is-fail' },
  { key: 'missing', label: '缺项', tone: 'is-missing' },
  { key: 'doubt', label: '存疑', tone: 'is-doubt' },
  { key: 'not_applicable', label: '不适用' },
  { key: 'incomplete', label: '未完成' },
]

const summaryMetrics = computed(() => {
  const s = parentDetail.value?.summary ?? {}
  return KPI_DEFS.flatMap(d => {
    const value = s[d.key]
    return typeof value === 'number' && (d.key === 'total' || value > 0) ? [{ ...d, value }] : []
  })
})

const parentRuleMap = computed(() => {
  const map = new Map<string, { versionId: string; versionName: string }>()
  for (const rv of parentDetail.value?.rule_versions ?? []) {
    if (!rv.tag_id || map.has(rv.tag_id)) continue
    const versionId = rv.version_id || rv.id || ''
    const versionName = rv.name || versionId || '原版本'
    map.set(rv.tag_id, { versionId, versionName })
  }
  return map
})

function snapshotName(f: AuditSnapshotFileRef): string {
  return f.display_filename || f.name || f.archive_path || f.snapshot_file_id || f.id || '未命名文件'
}

let parentSeq = 0
async function selectParent(auditId: string): Promise<void> {
  const seq = ++parentSeq
  reportProjectId.value = ''
  reportForm.title = ''
  parentId.value = auditId
  parentDetail.value = null
  parentApprovalSource.value = null
  lineage.value = []
  reportForm.cards = []
  reportForm.ruleNotice = ''
  if (reportForm.global) reportForm.global.selected_custom_ids = []
  parentDetailLoading.value = true
  try {
    const [detail, lin, src, tags, mandatory] = await Promise.all([
      getAuditDetail(auditId, 'combined'),
      getAuditLineage(auditId).catch(() => [] as LineageItem[]),
      getApprovalSource('audit', auditId).catch(() => null),
      listTags(),
      listGlobalMandatoryPoints(),
    ])
    if (seq !== parentSeq) return
    parentDetail.value = detail
    lineage.value = lin
    parentApprovalSource.value = src
    const inheritedPid = (detail.project_id || src?.project_id || '').trim()
    reportProjectId.value = inheritedPid
    reportAutoSubmit.value = Boolean(inheritedPid) && (detail.auto_submit !== false || Boolean(src?.has_approval || src?.approval))
    const rawParentTitle = (detail.title || '').trim()
    reportForm.title =
      rawParentTitle && !isSystemSingleFileTitle(rawParentTitle)
        ? `${rawParentTitle}（复审）`
        : buildDefaultBatchAuditTitle({ mode: 'reaudit' })
    const choices: RuleChoiceInput[] = []
    const frozen = detail.points ?? []
    const globalTag = tags.find(t => t.is_global)
    const globalVersion = globalTag && (parentRuleMap.value.get(globalTag.id)?.versionId || mandatory[0]?.version_id)
    const priorGlobal = globalVersion ? {
      version_id: globalVersion,
      selected_custom_ids: frozen.filter(p => p.version_id === globalVersion && p.rule_type === 'custom').map(p => p.id),
    } : null
    for (const [tagId, version] of parentRuleMap.value) {
      const tag = tags.find(t => t.id === tagId)
      if (tag?.is_global) continue
      choices.push({
        tag_id: tagId, tag_name: tag?.name ?? '原专项', version_id: version.versionId,
        hint: '', manual: false,
        // Older reports froze mandatory component rules automatically. Restore
        // the actual set of points from that version as editable choices.
        selected_custom_ids: frozen.filter(p => p.version_id === version.versionId).map(p => p.id),
      })
    }
    const global = await loadGlobalOptions(tags, mandatory)
    const rules = await resolveRules(tags, mandatory, global, priorGlobal, choices)
    if (seq === parentSeq) Object.assign(reportForm, rules)
  } catch (e) {
    if (seq === parentSeq) {
      parentDetail.value = null
      ElMessage.error(errMsg(e, '加载父报告或规则失败，请重新选择父报告'))
    }
  } finally {
    if (seq === parentSeq) parentDetailLoading.value = false
  }
}

// ---------------- Tab 2: material library & contract readability ----------------
const matLoading = ref(false)
const matRows = ref<MaterialItem[]>([])
const matTotal = ref(0)
const matQuery = reactive({ q: '', folder_id: '', purpose: '', page: 1, page_size: DEFAULT_LIST_PAGE_SIZE })
const picked = ref<PickedMaterial[]>([])
const recommendedContractFiles = ref<ContractFileBrief[]>([])
const recommending = ref(false)
let recommendSeq = 0
let recommendTimer: ReturnType<typeof setTimeout> | undefined
const selectionSummary = ref('')
const matchedComponents = ref<{ tag_id: string; tag_name: string }[]>([])
const missingRules = computed(() => matchedComponents.value.filter(t =>
  !libForm.cards.some(c => c.tag_id === t.tag_id && c.version_id),
))
const acceptMissingRules = ref(false)
watch(() => missingRules.value.map(t => t.tag_id).sort().join(','), () => {
  acceptMissingRules.value = false
})
const recommendFailed = ref(false)
const recommendationStale = ref(false)
watch(() => JSON.stringify(picked.value.map(p => [p.item.id, p.role])), () => {
  clearTimeout(recommendTimer)
  recommendSeq++
  recommending.value = false
  selectionSummary.value = ''
  matchedComponents.value = []
  acceptMissingRules.value = false
  recommendFailed.value = false
  recommendedContractFiles.value = []
  if (!librarySelection.value.hasAcceptanceMaterial) {
    libForm.cards = []
    libForm.ruleNotice = ''
    if (libForm.global) libForm.global.selected_custom_ids = []
  }
  ackLibUnreadableContract.value = false
  recommendationStale.value = librarySelection.value.hasAcceptanceMaterial
  if (recommendationStale.value) recommendTimer = setTimeout(runRecommend, 250)
}, { flush: 'sync' })

const ackLibUnreadableContract = ref(false)

let matRequest = 0
async function loadMaterials(): Promise<void> {
  const seq = ++matRequest
  matLoading.value = true
  try {
    const data = await listMaterials({
      q: matQuery.q.trim() || undefined,
      folder_id: matQuery.folder_id || undefined,
      purpose: matQuery.purpose || undefined,
      page: matQuery.page,
      page_size: matQuery.page_size,
    })
    if (seq !== matRequest) return
    matRows.value = data.items
    matTotal.value = data.total
  } catch (e) {
    if (seq === matRequest) ElMessage.error(errMsg(e, '加载资料库失败'))
  } finally {
    if (seq === matRequest) matLoading.value = false
  }
}

function searchMaterials(): void {
  matQuery.page = 1
  void loadMaterials()
}

function onMatSizeChange(size: number): void {
  matQuery.page_size = size
  searchMaterials()
}

function onMatPageChange(p: number): void {
  matQuery.page = p
  void loadMaterials()
}

function isPicked(id: string): boolean {
  return picked.value.some((p) => p.item.id === id)
}

function pickMaterial(item: MaterialItem): void {
  if (isPicked(item.id)) return
  picked.value.push({
    item,
    role: defaultAuditMaterialRole(item.purpose) === 'contract' ? 'contract' : 'material',
  })
}

function unpickMaterial(id: string): void {
  picked.value = picked.value.filter((p) => p.item.id !== id)
  recommendedContractFiles.value = recommendedContractFiles.value.filter((c) => c.id !== id)
  clearContractDiagnosis(id)
}

function onMatRowClick(row: MaterialItem, _column: unknown, event: Event): void {
  if ((event.target as HTMLElement | null)?.closest('button')) return
  if (isPicked(row.id)) unpickMaterial(row.id)
  else pickMaterial(row)
}

function pickedIds(role: 'contract' | 'material'): string[] {
  return picked.value.filter((p) => p.role === role).map((p) => p.item.id)
}

const librarySelection = computed(() =>
  evaluateAuditMaterialSelection({
    contractMaterialIds: pickedIds('contract'),
    acceptanceMaterialIds: pickedIds('material'),
  }),
)

const effectiveLibContracts = computed<ContractFileBrief[]>(() =>
  mergeEffectiveContracts(
    picked.value.filter((p) => p.role === 'contract').map((p) => p.item),
    recommendedContractFiles.value,
    pickedIds('material'),
    true,
  ),
)

const libContractSummary = computed(() => summarizeContractReadability(effectiveLibContracts.value))

const libUnreadableKey = computed(() =>
  libContractSummary.value.unreadableItems
    .map((c) => c.id || c.name)
    .sort()
    .join(','),
)

watch(libUnreadableKey, () => {
  ackLibUnreadableContract.value = false
})

const libBatchProjectHint = computed<string>(() =>
  extractBatchProjectHint(
    picked.value.map((p) => p.item),
    folders.value,
  ),
)

watch(
  () => [picked.value.map((p) => `${p.item.id}:${p.role}`).join(','), libBatchProjectHint.value],
  () => {
    if (!libTitleEdited.value) {
      libForm.title = buildDefaultBatchAuditTitle({
        projectHint: libBatchProjectHint.value,
        mode: 'reaudit',
      })
    }
  },
  { immediate: true },
)

function libContractInlineNote(item: MaterialItem): string {
  return formatContractInlineNote(item, libContractSummary.value, isReparsingContract(item.id))
}

const { reviewFile, retrying, retryIssues } = useCheckboxReview(onReviewChanged)

function onReviewChanged(updated: MaterialItem) {
  clearContractDiagnosis(updated.id)
  applyRefreshedLibMaterial(updated)
  idemKeys.library = createIdempotencyKey()
}

function applyRefreshedLibMaterial(updated: MaterialItem): void {
  matRows.value = matRows.value.map((r) => (r.id === updated.id ? updated : r))
  picked.value = picked.value.map((p) =>
    p.item.id === updated.id ? { ...p, item: updated } : p,
  )
  recommendedContractFiles.value = applyMaterialToContractBriefs(
    recommendedContractFiles.value,
    updated,
  )
}

const {
  reparsingContractIds,
  contractReparseDiagnoses,
  isReparsingContract,
  clearContractDiagnosis,
  reparseContract,
} = useContractReparse({
  getContract: (id) => effectiveLibContracts.value.find((c) => c.id === id),
  onMaterialRefreshed: applyRefreshedLibMaterial,
  onAfterReparse: async () => {
    if (librarySelection.value.hasAcceptanceMaterial) await runRecommend()
  },
})

async function runRecommend(): Promise<void> {
  clearTimeout(recommendTimer)
  if (!librarySelection.value.hasAcceptanceMaterial) {
    ElMessage.warning(librarySelection.value.missingAcceptanceReason || '请至少选择一份验收材料')
    return
  }
  const seq = ++recommendSeq
  recommendFailed.value = false
  recommendationStale.value = true
  acceptMissingRules.value = false
  recommending.value = true
  try {
    const [res, tags] = await Promise.all([
      recommendAuditRules({
        contract_material_ids: librarySelection.value.contractIds,
        material_ids: librarySelection.value.acceptanceIds,
      }),
      listTags(),
    ])
    if (seq !== recommendSeq) return
    const choices: RuleChoiceInput[] = []
    const matched: typeof matchedComponents.value = []
    const previous = new Map(libForm.cards.map(c => [c.tag_id, c]))
    for (const m of res.matched_tags ?? []) {
      if (tags.some(t => t.id === m.tag_id && t.is_global)) continue
      const prior = previous.get(m.tag_id)
      previous.delete(m.tag_id)
      matched.push({ tag_id: m.tag_id, tag_name: m.tag_name })
      const pinned = prior && (prior.manual || prior.selected_custom_ids.length)
      const pct = Math.round((m.confidence ?? 0) * ((m.confidence ?? 0) <= 1 ? 100 : 1))
      choices.push({
        tag_id: m.tag_id, tag_name: m.tag_name, match: m,
        version_id: pinned ? prior.version_id : '', selected_custom_ids: prior?.selected_custom_ids ?? [],
        manual: prior?.manual ?? false,
        hint: `匹配度 ${pct}%${m.match_reasons?.length ? ' · ' + m.match_reasons.join('；') : ''}`,
      })
    }
    for (const card of previous.values()) {
      if (card.manual || card.selected_custom_ids.length) {
        choices.push({ ...card, manual: true, hint: '保留上次选择' })
      }
    }
    const mandatory = res.global_mandatory_points ?? []
    const global = await loadGlobalOptions(tags, mandatory)
    const rules = await resolveRules(tags, mandatory, global, libForm.global, choices)
    if (seq !== recommendSeq) return
    recommendedContractFiles.value = res.contract_files ?? []
    Object.assign(libForm, rules)
    selectionSummary.value = formatSelectionCounts(res)
    matchedComponents.value = matched
    recommendationStale.value = false
    if (!libTitleEdited.value) {
      libForm.title = buildDefaultBatchAuditTitle({
        projectHint: libBatchProjectHint.value,
        mode: 'reaudit',
      })
    }
  } catch (e) {
    if (seq === recommendSeq) {
      recommendFailed.value = true
      ElMessage.error(errMsg(e, '匹配规则失败'))
    }
  } finally {
    if (seq === recommendSeq) recommending.value = false
  }
}

// ---------------- submit ----------------
const submitting = ref(false)
const idemKeys: Record<TabName, string> = { report: createIdempotencyKey(), library: createIdempotencyKey() }

const reportPayloadSig = computed(() =>
  JSON.stringify([
    parentId.value,
    reportForm.title,
    reportForm.model_id,
    reportProjectId.value,
    reportAutoSubmit.value,
    toSelections(reportForm),
  ]),
)
const libPayloadContractIds = computed(() =>
  Array.from(new Set(effectiveLibContracts.value.map((c) => c.id).filter(Boolean))),
)
const libPayloadSig = computed(() =>
  JSON.stringify([
    libForm.title,
    libForm.model_id,
    libProjectId.value,
    libAutoSubmit.value,
    libPayloadContractIds.value,
    librarySelection.value.acceptanceIds,
    toSelections(libForm),
  ]),
)
watch(reportPayloadSig, () => {
  idemKeys.report = createIdempotencyKey()
})
watch(libPayloadSig, () => {
  idemKeys.library = createIdempotencyKey()
})

const canSubmit = computed(() => {
  if (baseLoading.value || baseError.value || !globalPoints.value.length) return false
  const form = cur.value
  if (!form.title.trim() || !form.model_id) return false
  if (form.cards.some((c) => c.loading || !c.version_id)) return false
  if (activeTab.value === 'report') {
    return (
      !!parentDetail.value &&
      !parentDetailLoading.value &&
      isTerminalTaskStatus(parentDetail.value.status)
    )
  }
  if (recommending.value || recommendationStale.value || !librarySelection.value.hasAcceptanceMaterial) return false
  if (missingRules.value.length && !acceptMissingRules.value) return false
  if (retrying.size || reparsingContractIds.value.size > 0 || libContractSummary.value.hasProcessing) return false
  if (libContractSummary.value.requiresExplicitAck && !ackLibUnreadableContract.value) return false
  return true
})

const submitBlockHint = computed(() => {
  if (baseLoading.value) return '正在加载规则与模型'
  if (baseError.value || !globalPoints.value.length) return '规则或模型未就绪，请刷新规则与模型'
  if (activeTab.value === 'library' && retrying.size) return '正在重新识读复选框疑点，请稍候'
  if (activeTab.value === 'library' && recommending.value) return '正在推荐规则'
  if (activeTab.value === 'library' && recommendationStale.value) return recommendFailed.value ? '匹配失败，请重试' : '正在匹配规则'
  if (activeTab.value === 'library' && missingRules.value.length && !acceptMissingRules.value) return '请确认未覆盖的专项规则'
  if (cur.value.cards.some(c => !c.loading && !c.version_id)) return '请选择有效的规则版本或移除该组件'
  if (activeTab.value === 'report' && !parentDetail.value) return '请先在上方选择一份父报告'
  if (activeTab.value === 'report' && parentDetailLoading.value) return '正在加载父报告快照'
  if (activeTab.value === 'report' && parentDetail.value && !isTerminalTaskStatus(parentDetail.value.status)) {
    return '该父报告尚未结束，请等待其完成后再发起复审'
  }
  if (activeTab.value === 'library' && !librarySelection.value.hasAcceptanceMaterial) {
    return picked.value.length === 0
      ? '请先从资料库选择待复审的验收材料'
      : librarySelection.value.missingAcceptanceReason
  }
  if (
    activeTab.value === 'library' &&
    (reparsingContractIds.value.size > 0 || libContractSummary.value.hasProcessing)
  ) {
    return '合同依据正在解析识读中，请稍候'
  }
  if (
    activeTab.value === 'library' &&
    libContractSummary.value.requiresExplicitAck &&
    !ackLibUnreadableContract.value
  ) {
    return '存在未取得可读正文的合同依据，请点击「识读合同」或勾选确认继续'
  }
  if (cur.value.cards.some((c) => c.loading)) return '规则版本审核点加载中'
  if (!cur.value.title.trim()) return '请填写复审标题'
  if (!cur.value.model_id) return '请选择已启用的文本审核模型'
  return ''
})

async function handleInvalidRules(e: ApiError, form: ReauditForm): Promise<void> {
  const badVersions = readApiErrorIdList(e, 'invalid_version_ids')
  const badPoints = readApiErrorIdList(e, 'invalid_point_ids')
  const names = (form.global ? [...form.cards, form.global] : form.cards)
    .filter(c => c.selected_custom_ids.length &&
      (badVersions.includes(c.version_id) || c.selected_custom_ids.some(id => badPoints.includes(id))))
    .map((c) => c.tag_name)
  if (form.globalPoints.some(p => badVersions.includes(p.version_id) || badPoints.includes(p.id))) {
    const name = form.global?.tag_name ?? '通用必审'
    if (!names.includes(name)) names.push(name)
  }
  await ElMessageBox.alert(
    `所选规则已失效（可能已被停用或删除）${names.length ? '：' + names.join('、') : ''}。关闭提示后将重新加载规则版本与审核点，请核对后重新提交。`,
    '规则已变更',
    { type: 'warning', confirmButtonText: '知道了' },
  ).catch(() => undefined)
  await loadBase(e)
}

async function submit(): Promise<void> {
  if (submitting.value) return
  const tab = activeTab.value
  if (tab === 'library' && !librarySelection.value.hasAcceptanceMaterial) {
    ElMessage.warning(librarySelection.value.missingAcceptanceReason || '请至少选择一份验收材料')
    return
  }
  if (tab === 'library' && libContractSummary.value.requiresExplicitAck && !ackLibUnreadableContract.value) {
    ElMessage.warning(libContractSummary.value.headline || '请先确认未识读合同依据限制后再提交')
    return
  }
  if (!canSubmit.value) {
    if (submitBlockHint.value) ElMessage.warning(submitBlockHint.value)
    return
  }
  const form = cur.value
  const intent = idemKeys[tab]
  const selections = toSelections(form)
  if (tab === 'library' && effectiveLibContracts.value.length === 0) {
    const ok = await ElMessageBox.confirm(
      '当前未指定合同依据文件，合同依据类审核点可能无法核验。是否继续提交？',
      '未选择合同依据',
      { type: 'warning', confirmButtonText: '继续提交', cancelButtonText: '返回修改' },
    )
      .then(() => true)
      .catch(() => false)
    if (!ok || submitting.value || activeTab.value !== tab || intent !== idemKeys[tab] || !canSubmit.value) return
  }
  submitting.value = true
  try {
    const projectPayload = {
      project_id: activeProjectId.value || undefined,
      auto_submit: activeProjectId.value ? activeAutoSubmit.value : false,
    }
    const res =
      tab === 'report' && parentDetail.value
        ? await reauditFromReport(
            parentDetail.value.id,
            {
              title: form.title.trim(),
              selections,
              model_id: form.model_id,
              ...projectPayload,
            },
            idemKeys.report,
          )
        : await createAudit(
            {
              title: form.title.trim(),
              mode: 'reaudit',
              review_stage: 'standard',
              ...projectPayload,
              contract_material_ids: libPayloadContractIds.value,
              material_ids: librarySelection.value.acceptanceIds,
              selections,
              model_id: form.model_id,
            },
            idemKeys.library,
          )
    ElMessage.success(res.idempotent_replay ? '该复审已提交过，正在打开已有任务' : '复审任务已提交')
    idemKeys[tab] = createIdempotencyKey()
    await router.push(`/audits/${res.audit_id}`)
  } catch (e) {
    if (
      e instanceof ApiError &&
      (readApiErrorIdList(e, 'invalid_version_ids').length || readApiErrorIdList(e, 'invalid_point_ids').length)
    ) {
      idemKeys[tab] = createIdempotencyKey()
      await handleInvalidRules(e, form)
    } else if (e instanceof ApiError && isDeterministic4xx(e)) {
      idemKeys[tab] = createIdempotencyKey()
      ElMessage.error(e.message || '提交冲突，请稍后重试')
    } else {
      // Preserve idemKeys[tab] across transient failures (network / timeout / 408 / 429 / 5xx)
      ElMessage.error(errMsg(e, '提交复审失败'))
    }
  } finally {
    submitting.value = false
  }
}

// ---------------- lifecycle ----------------
function queryParentId(): string {
  return parseSingleQuery(route.query.parent_audit_id)
}

watch(
  () => route.query.parent_audit_id,
  () => {
    const id = queryParentId()
    if (id && id !== parentId.value) {
      activeTab.value = 'report'
      void selectParent(id)
    }
  },
)

watch(
  () => route.query.review_stage,
  (val) => {
    const parsed = parseReviewStageQuery(val)
    if (parsed && !queryParentId()) activeTab.value = 'library'
  },
)

watch(
  () => route.query.project_id,
  () => {
    const pid = queryProjectId()
    if (pid) {
      libProjectId.value = pid
      libAutoSubmit.value = true
      if (!queryParentId()) activeTab.value = 'library'
    }
  },
)

onMounted(async () => {
  const stageQuery = parseReviewStageQuery(route.query.review_stage)
  const qPid = queryProjectId()
  if (qPid) {
    libProjectId.value = qPid
    libAutoSubmit.value = true
  }
  if (route.query.tab === 'library' || ((stageQuery || qPid) && !queryParentId())) {
    activeTab.value = 'library'
  }
  void loadParents()
  void loadMaterials()
  await loadBase()
  const id = queryParentId()
  if (id) {
    activeTab.value = 'report'
    await selectParent(id)
  }
})

onBeforeUnmount(() => {
  clearTimeout(recommendTimer)
  parentSeq++
  recommendSeq++
})
</script>

<template>
  <div class="page-container reaudit-page">
    <CheckboxReviewDialog v-if="reviewFile" :key="reviewFile.id" :material="reviewFile"
      @close="reviewFile = null" @changed="onReviewChanged" @retry="retryIssues" />
    <!-- Calm Workbench Header -->
    <div class="page-header">
      <div class="page-header-left">
        <h1>资料复审</h1>
      </div>
      <div class="page-header-actions">
        <el-button :icon="Refresh" :loading="baseLoading" :disabled="parentDetailLoading || recommending || submitting ||
          reportForm.cards.some(c => c.loading) || libForm.cards.some(c => c.loading)" @click="loadBase()">刷新规则与模型</el-button>
        <el-button :icon="Document" @click="router.push('/records')">审核记录</el-button>
      </div>
    </div>

    <el-tabs v-loading="baseLoading" v-model="activeTab" class="reaudit-tabs">
      <!-- ================= Tab 1: Based on Historical Report Snapshot ================= -->
      <el-tab-pane label="按历史快照复审" name="report">
        <div class="inline-lock-notice stage-inherit-banner mb-12" role="status">
          <el-icon class="lock-notice-icon"><Lock /></el-icon>
          <div class="stage-inherit-content">
            <span>历史快照沿用原材料与审核阶段。文件有更新时，请用资料库新版复审。</span>
            <el-button size="small" type="primary" plain @click="switchToLibrary">使用新版材料</el-button>
          </div>
        </div>

        <div class="two-col">
          <!-- Source Audit Selector -->
          <div class="surface-card swiss-panel parent-list-card">
            <div class="surface-card-header panel-header">
              <div class="surface-card-title">
                <span class="section-num mono-text tabular-nums">01</span>
                <span>选择源审核报告</span>
              </div>
              <span class="mono-text tabular-nums muted-small">共 {{ parentTotal }} 条</span>
            </div>

            <div class="filter-bar">
              <el-input
                v-model="parentQuery.q"
                placeholder="搜索报告标题或短编号"
                clearable
                :prefix-icon="Search"
                style="flex: 1"
                @keyup.enter="searchParents"
                @clear="searchParents"
              />
              <el-button type="primary" :icon="Search" @click="searchParents">查询</el-button>
            </div>

            <el-table
              v-loading="parentLoading"
              :data="parentRows"
              size="small"
              row-key="id"
              empty-text="暂无可用审核记录"
              class="parent-table"
              :row-class-name="parentRowClassName"
              @row-click="onParentRowClick"
            >
              <el-table-column label="审核报告" min-width="200">
                <template #default="{ row }">
                  <div class="parent-row-main">
                    <div
                      class="parent-title"
                      :class="{ 'is-selected': row.audit_id && row.audit_id === parentId }"
                    >
                      {{ row.title || row.audit_id || row.id }}
                    </div>
                    <div class="parent-meta">
                      <span>{{ reviewModeLabel(row, modeLabel(row.type)) }}</span>
                      <span class="meta-sep">·</span>
                      <span class="mono-text tabular-nums">{{ formatDateTime(row.created_at) }}</span>
                      <template v-if="authStore.isSharedWorkspace">
                        <span class="meta-sep">·</span>
                        <span
                          data-reaudit-parent-actor
                          :title="formatActorTitle(row.actor) || undefined"
                        >
                          {{ formatActorLabel(row.actor) || '—' }}
                        </span>
                      </template>
                    </div>
                  </div>
                </template>
              </el-table-column>
              <el-table-column label="任务状态" width="140">
                <template #default="{ row }">
                  <span class="swiss-chip" :class="taskStatusVisual(row.status, row.coverage_state, row.rule_review_state, row).cls">
                    <el-icon :class="{ 'is-spinning': taskStatusVisual(row.status, row.coverage_state, row.rule_review_state, row).spin }">
                      <component :is="taskStatusVisual(row.status, row.coverage_state, row.rule_review_state, row).icon" />
                    </el-icon>
                    <span>{{ taskStatusVisual(row.status, row.coverage_state, row.rule_review_state, row).label }}</span>
                  </span>
                </template>
              </el-table-column>
            </el-table>

            <div class="pagination-bar tabular-nums">
              <el-pagination
                small
                background
                layout="total, sizes, prev, pager, next"
                :total="parentTotal"
                :current-page="parentQuery.page"
                :page-size="parentQuery.page_size"
                @current-change="onParentPageChange"
                :page-sizes="LIST_PAGE_SIZES"
                @size-change="onParentSizeChange"
              />
            </div>
          </div>

          <!-- Immutable Snapshot Lock & Lineage Preview -->
          <div class="surface-card swiss-panel snapshot-card">
            <div class="surface-card-header panel-header">
              <div class="surface-card-title">
                <el-icon class="panel-lead-icon"><Lock /></el-icon>
                <span>父报告固化快照</span>
              </div>
              <el-button
                v-if="parentDetail"
                size="small"
                :icon="TopRight"
                @click="router.push(`/audits/${parentDetail.id}`)"
              >
                查看原报告
              </el-button>
            </div>

            <div v-if="!parentId" class="snapshot-empty">
              <div class="empty-title">在左侧选择一份已结束的审核报告</div>
            </div>

            <div v-else v-loading="parentDetailLoading" class="snapshot-body">
              <template v-if="parentDetail">
                <!-- Non-terminal Blocking Warning -->
                <div v-if="!isTerminalTaskStatus(parentDetail.status)" class="swiss-banner is-warning" role="alert">
                  <el-icon class="banner-icon"><Warning /></el-icon>
                  <div class="banner-body">
                    <div class="banner-title">该父报告尚未结束，需等待完成后再发起复审</div>
                  </div>
                </div>

                <!-- Crisp Keyline Metadata Grid -->
                <dl class="meta-grid">
                  <div class="meta-cell is-span-2">
                    <dt>原报告标题</dt>
                    <dd class="meta-strong" :title="parentDetail.id">{{ parentDetail.title || '—' }}</dd>
                  </div>
                  <div class="meta-cell">
                    <dt>任务运行状态</dt>
                    <dd>
                      <span class="swiss-chip" :class="taskStatusVisual(parentDetail.status, parentDetail.coverage?.state, parentDetail.coverage?.rule_review?.state, { ...parentDetail.coverage?.rule_review, strict_full_text: parentDetail.strict_full_text, fast_full_text: parentDetail.fast_full_text }).cls">
                        <el-icon :class="{ 'is-spinning': taskStatusVisual(parentDetail.status, parentDetail.coverage?.state, parentDetail.coverage?.rule_review?.state, { ...parentDetail.coverage?.rule_review, strict_full_text: parentDetail.strict_full_text, fast_full_text: parentDetail.fast_full_text }).spin }">
                          <component :is="taskStatusVisual(parentDetail.status, parentDetail.coverage?.state, parentDetail.coverage?.rule_review?.state, { ...parentDetail.coverage?.rule_review, strict_full_text: parentDetail.strict_full_text, fast_full_text: parentDetail.fast_full_text }).icon" />
                        </el-icon>
                        <span>{{ taskStatusVisual(parentDetail.status, parentDetail.coverage?.state, parentDetail.coverage?.rule_review?.state, { ...parentDetail.coverage?.rule_review, strict_full_text: parentDetail.strict_full_text, fast_full_text: parentDetail.fast_full_text }).label }}</span>
                      </span>
                    </dd>
                  </div>
                  <div class="meta-cell">
                    <dt>原核验模式</dt>
                    <dd>{{ reviewModeLabel(parentDetail, modeLabel(parentDetail.mode)) }}</dd>
                  </div>
                  <div class="meta-cell is-span-2">
                    <dt>审核阶段</dt>
                    <dd>
                      <span
                        class="swiss-chip"
                        :class="parentStageMeta.chipClass"
                        :title="parentStageMeta.guidance"
                      >
                        <el-icon><DocumentChecked /></el-icon>
                        <span>沿用原阶段：{{ parentStageMeta.label }}</span>
                      </span>
                    </dd>
                  </div>
                  <div class="meta-cell">
                    <dt>创建时间</dt>
                    <dd class="mono-text tabular-nums">{{ formatDateTime(parentDetail.created_at) }}</dd>
                  </div>
                  <div class="meta-cell">
                    <dt>完成时间</dt>
                    <dd class="mono-text tabular-nums">{{ formatDateTime(parentDetail.finished_at) }}</dd>
                  </div>
                  <div class="meta-cell is-span-2">
                    <dt>原审核模型</dt>
                    <dd>
                      <span>{{ parentDetail.model?.name || '—' }}</span>
                      <span v-if="parentDetail.model?.model_id" class="mono-text muted-inline">
                        {{ parentDetail.model?.provider ? `${parentDetail.model.provider} / ` : '' }}{{ parentDetail.model.model_id }}
                      </span>
                    </dd>
                  </div>
                  <div
                    v-if="authStore.isSharedWorkspace"
                    class="meta-cell is-span-2"
                    data-reaudit-detail-actor
                  >
                    <dt>操作人</dt>
                    <dd :title="formatActorTitle(parentDetail.actor) || undefined">
                      {{ formatActorTitle(parentDetail.actor) || '—' }}
                    </dd>
                  </div>
                </dl>

                <!-- Calm 1-Line Summary Metrics -->
                <div v-if="summaryMetrics.length" class="summary-line">
                  <span class="summary-line-label">原结论统计：</span>
                  <template v-for="(m, idx) in summaryMetrics" :key="m.key">
                    <span v-if="idx > 0" class="meta-sep">·</span>
                    <span class="summary-metric" :class="m.tone">
                      {{ m.label }}
                      <b class="mono-text tabular-nums">{{ m.value }}</b>
                      <template v-if="m.key === 'total'"> 项</template>
                    </span>
                  </template>
                </div>

                <!-- Locked Files & Baseline Rules (Whole-Row Clickable Header) -->
                <div class="snap-collapse-box">
                  <div
                    class="snap-collapse-head"
                    role="button"
                    tabindex="0"
                    :aria-expanded="showSnapFiles"
                    @click="showSnapFiles = !showSnapFiles"
                    @keydown.enter.prevent="showSnapFiles = !showSnapFiles"
                    @keydown.space.prevent="showSnapFiles = !showSnapFiles"
                  >
                    <span class="snap-collapse-title">
                      <el-icon class="row-chevron" :class="{ 'is-open': showSnapFiles }"><ArrowRight /></el-icon>
                      <span>
                        固化文件与原规则版本（合同依据
                        <b class="mono-text tabular-nums">{{ parentDetail.contracts.length }}</b> · 验收材料
                        <b class="mono-text tabular-nums">{{ parentDetail.materials.length }}</b> · 规则
                        <b class="mono-text tabular-nums">{{ parentDetail.rule_versions.length }}</b>）
                      </span>
                    </span>
                    <span class="row-toggle-hint">{{ showSnapFiles ? '收起' : '展开' }}</span>
                  </div>

                  <div v-show="showSnapFiles" class="snap-collapse-body">
                    <div class="snap-row">
                      <span class="snap-key">
                        合同依据（<span class="mono-text tabular-nums">{{ parentDetail.contracts.length }}</span>）
                      </span>
                      <div class="snap-val">
                        <template v-if="parentDetail.contracts.length">
                          <PagedRows :key="parentDetail.id" :items="parentDetail.contracts" v-slot="{ rows: pageRows }">
                            <span v-for="(f, i) in pageRows" :key="`c-${i}`" class="snap-token">
                              {{ snapshotName(f) }}
                            </span>
                          </PagedRows>
                        </template>
                        <span v-else class="muted-small">无（无合同模式）</span>
                      </div>
                    </div>

                    <div class="snap-row">
                      <span class="snap-key">
                        验收材料（<span class="mono-text tabular-nums">{{ parentDetail.materials.length }}</span>）
                      </span>
                      <div class="snap-val">
                        <template v-if="parentDetail.materials.length">
                          <PagedRows :key="parentDetail.id" :items="parentDetail.materials" v-slot="{ rows: pageRows }">
                            <span v-for="(f, i) in pageRows" :key="`m-${i}`" class="snap-token">
                              {{ snapshotName(f) }}
                            </span>
                          </PagedRows>
                        </template>
                        <span v-else class="muted-small">无</span>
                      </div>
                    </div>

                    <div class="snap-row">
                      <span class="snap-key">
                        原规则版本（<span class="mono-text tabular-nums">{{ parentDetail.rule_versions.length }}</span>）
                      </span>
                      <div class="snap-val">
                        <template v-if="parentDetail.rule_versions.length">
                          <PagedRows :key="parentDetail.id" :items="parentDetail.rule_versions" v-slot="{ rows: pageRows }">
                            <span v-for="(rv, i) in pageRows" :key="`rv-${i}`" class="snap-token">
                              {{ rv.tag_name || tagName(rv.tag_id) }} · {{ rv.name || rv.version_id || rv.id }}
                            </span>
                          </PagedRows>
                        </template>
                        <span v-else class="muted-small">仅通用必审规则</span>
                      </div>
                    </div>
                  </div>
                </div>

                <!-- Calm Lineage Preview (Whole-Row Clickable Header) -->
                <div class="snap-collapse-box">
                  <div
                    class="snap-collapse-head"
                    role="button"
                    tabindex="0"
                    :aria-expanded="showLineage"
                    @click="showLineage = !showLineage"
                    @keydown.enter.prevent="showLineage = !showLineage"
                    @keydown.space.prevent="showLineage = !showLineage"
                  >
                    <span class="snap-collapse-title">
                      <el-icon class="row-chevron" :class="{ 'is-open': showLineage }"><ArrowRight /></el-icon>
                      <span>复审记录（<b class="mono-text tabular-nums">{{ lineage.length }}</b>）</span>
                    </span>
                    <span class="row-toggle-hint">{{ showLineage ? '收起' : '展开' }}</span>
                  </div>

                  <div v-show="showLineage" class="snap-collapse-body">
                    <div v-if="lineage.length" class="lineage-rail">
                      <PagedRows :key="parentDetail.id" :items="lineage" v-slot="{ rows: pageRows }">
                        <div
                          v-for="item in pageRows"
                          :key="item.id"
                          class="lineage-node"
                          :class="{ 'is-current-parent': item.id === parentDetail.id }"
                        >
                          <span class="lineage-dot" aria-hidden="true" />
                          <div class="lineage-line">
                            <span v-if="item.is_purged" class="muted-small">
                              已彻底清理记录（<span class="mono-text">{{ item.id }}</span>）
                            </span>
                            <template v-else>
                              <el-link type="primary" :underline="false" @click="router.push(`/audits/${item.id}`)">
                                {{ item.title || item.id }}
                              </el-link>
                              <span class="lineage-meta">
                                {{ modeLabel(item.mode) }} · {{ taskStatusVisual(item.status).label }}
                                <span
                                  v-if="authStore.isSharedWorkspace"
                                  data-lineage-actor
                                  :title="formatActorTitle(item.actor) || undefined"
                                > · {{ formatActorLabel(item.actor) || '—' }}</span>
                                <template v-if="item.id === parentDetail.id"> · 当前选定</template>
                                <template v-if="item.is_deleted"> · 回收站</template>
                              </span>
                            </template>
                            <span class="mono-text tabular-nums lineage-time">{{ formatDateTime(item.created_at) }}</span>
                          </div>
                        </div>
                      </PagedRows>
                    </div>
                    <div v-else class="muted-small">暂无复审记录</div>
                  </div>
                </div>
              </template>
            </div>
          </div>
        </div>
      </el-tab-pane>

      <!-- ================= Tab 2: Full Reaudit from Material Library ================= -->
      <el-tab-pane label="从资料库新版复审" name="library">
        <div class="inline-lock-notice mb-12" role="status">
          <el-icon class="lock-notice-icon"><InfoFilled /></el-icon>
          <span>
            按资料库最新解析和所选规则复审。需按目录选取或临时上传可前往
            <el-link type="primary" :underline="false" @click="router.push('/audits/new?mode=reaudit')">
              执行审核（复审模式）
            </el-link>
            。
          </span>
        </div>

        <div class="two-col">
          <!-- Library Selector -->
          <div class="surface-card swiss-panel">
            <div class="surface-card-header panel-header">
              <div class="surface-card-title">
                <span class="section-num mono-text tabular-nums">01</span>
                <span>资料库文件检索</span>
              </div>
              <span class="mono-text tabular-nums muted-small">共 {{ matTotal }} 份</span>
            </div>

            <div class="filter-bar">
              <el-input
                v-model="matQuery.q"
                placeholder="搜索文件名"
                clearable
                :prefix-icon="Search"
                style="flex: 1; min-width: 150px"
                @keyup.enter="searchMaterials"
                @clear="searchMaterials"
              />
              <el-select
                v-model="matQuery.folder_id"
                placeholder="全部目录"
                clearable
                filterable
                style="width: 145px"
                @change="searchMaterials"
              >
                <el-option v-for="f in folders" :key="f.id" :label="f.name" :value="f.id" />
              </el-select>
              <el-select
                v-model="matQuery.purpose"
                placeholder="全部用途"
                clearable
                style="width: 155px"
                @change="searchMaterials"
              >
                <el-option v-for="o in MATERIAL_PURPOSE_OPTIONS" :key="o.value" :label="o.label" :value="o.value" />
              </el-select>
            </div>

            <el-table
              v-loading="matLoading"
              :data="matRows"
              size="small"
              row-key="id"
              empty-text="暂无资料"
              class="mat-table"
              @row-click="onMatRowClick"
            >
              <el-table-column label="文件名称与用途" min-width="200">
                <template #default="{ row }">
                  <div class="parent-title">{{ row.name }}</div>
                  <div class="parent-meta">
                    <span>{{ materialPurposeLabel(row.purpose) }}</span>
                    <span class="meta-sep">·</span>
                    <span class="mono-text tabular-nums">{{ resolveMaterialReadability(row).summaryText }}</span>
                  </div>
                </template>
              </el-table-column>
              <el-table-column label="可读性 / 解析" width="136">
                <template #default="{ row }">
                  <span
                    v-if="resolveMaterialReadability(row).state === 'unreadable'"
                    class="swiss-chip is-fail"
                  >
                    <el-icon><Warning /></el-icon>
                    <span>
                      未取得正文{{ resolveMaterialReadability(row).showZeroChars ? ' · 0 字' : '' }}
                    </span>
                  </span>
                  <span
                    v-else-if="resolveMaterialReadability(row).state === 'partial'"
                    class="swiss-chip is-missing"
                  >
                    <el-icon><Warning /></el-icon>
                    <span>{{ resolveMaterialReadability(row).statusLabel }}</span>
                  </span>
                  <span v-else-if="isNormalParsed(row.parse_status)" class="muted-small">已解析</span>
                  <span v-else class="swiss-chip" :class="parseStatusVisual(row.parse_status).cls">
                    <el-icon :class="{ 'is-spinning': parseStatusVisual(row.parse_status).spin }">
                      <component :is="parseStatusVisual(row.parse_status).icon" />
                    </el-icon>
                    <span>{{ parseStatusVisual(row.parse_status).label }}</span>
                  </span>
                </template>
              </el-table-column>
              <el-table-column label="操作" width="76" align="center">
                <template #default="{ row }">
                  <el-button v-if="!isPicked(row.id)" link type="primary" @click.stop="pickMaterial(row)">
                    加入
                  </el-button>
                  <el-button v-else link type="danger" @click.stop="unpickMaterial(row.id)">移除</el-button>
                </template>
              </el-table-column>
            </el-table>

            <div class="pagination-bar tabular-nums">
              <el-pagination
                small
                background
                layout="total, sizes, prev, pager, next"
                :total="matTotal"
                :current-page="matQuery.page"
                :page-size="matQuery.page_size"
                @current-change="onMatPageChange"
                :page-sizes="LIST_PAGE_SIZES"
                @size-change="onMatSizeChange"
              />
            </div>
          </div>

          <!-- Picked Materials (Explicitly framing 合同依据 as 审核依据) -->
          <div class="surface-card swiss-panel">
            <div class="surface-card-header panel-header">
              <div class="picked-head-stack">
                <div class="surface-card-title">
                  <span>{{ selectionSummary || (recommendationStale && !recommendFailed ? '已选文件 · 正在匹配' : '已选文件') }}</span>
                </div>
              </div>
              <el-button v-if="recommendFailed" size="small" @click="runRecommend">重试匹配</el-button>
            </div>
            <div v-if="missingRules.length" class="swiss-banner is-warning mb-10" role="alert">
              <span>未覆盖专项规则 · {{ missingRules.map(t => t.tag_name).join('、') }}</span>
              <router-link to="/rules">配置规则</router-link>
              <el-checkbox v-model="acceptMissingRules">确认按通用必审和已勾选的规则复审</el-checkbox>
            </div>

            <div
              v-if="librarySelection.hasOnlyContracts"
              class="swiss-banner is-warning mb-10"
              role="alert"
            >
              <el-icon class="banner-icon"><Warning /></el-icon>
              <div class="banner-body">
                <div class="banner-title">{{ librarySelection.missingAcceptanceReason }}</div>
              </div>
            </div>

            <div
              v-else-if="picked.length > 0 && effectiveLibContracts.length === 0"
              class="inline-lock-notice mb-10"
            >
              <el-icon class="lock-notice-icon"><InfoFilled /></el-icon>
              <span>未选合同依据（无合同模式），提交时将确认。</span>
            </div>

            <div v-if="!picked.length" class="snapshot-empty">
              <div class="empty-title">从左侧加入验收材料与合同依据</div>
              <div class="empty-sub">合同仅作依据，至少需 1 份验收材料</div>
            </div>

            <PagedRows v-else :items="picked" v-slot="{ rows: pageRows }">
              <el-table :data="pageRows" size="small" row-key="item.id">
                <el-table-column label="文件与识读状态" min-width="200">
                  <template #default="{ row }">
                    <div class="picked-file-cell">
                      <div class="picked-name-line">
                        <span class="parent-title">{{ row.item.name }}</span>
                        <span class="mono-text tabular-nums muted-small">
                          {{ resolveMaterialReadability(row.item).summaryText }}
                        </span>
                      </div>
                      <CheckboxReviewActions v-if="!isReparsingContract(row.item.id)" :file="row.item"
                        :busy="retrying.has(row.item.id)" :offline="retrying.get(row.item.id)?.offline"
                        @open="reviewFile = $event" @retry="retryIssues" />
                      <div
                        v-if="row.role === 'contract' && libContractInlineNote(row.item)"
                        class="picked-contract-warn"
                        :class="{
                          'is-danger': resolveMaterialReadability(row.item).state === 'unreadable',
                          'is-warning': resolveMaterialReadability(row.item).state === 'partial',
                        }"
                      >
                        {{ libContractInlineNote(row.item) }}
                      </div>
                      <div
                        v-if="row.role === 'contract' && contractReparseDiagnoses[row.item.id]"
                        class="reparse-diag-box"
                        role="alert"
                      >
                        <div class="diag-title">{{ contractReparseDiagnoses[row.item.id]?.title }}</div>
                        <div class="diag-line">
                          <strong>原因：</strong>{{ contractReparseDiagnoses[row.item.id]?.reason }}
                        </div>
                        <div class="diag-line">
                          <strong>下一步：</strong>{{ contractReparseDiagnoses[row.item.id]?.nextStep }}
                        </div>
                      </div>
                    </div>
                  </template>
                </el-table-column>
                <el-table-column label="核验角色" width="166">
                  <template #default="{ row }">
                    <el-radio-group v-model="row.role" size="small">
                      <el-radio-button value="contract">合同依据</el-radio-button>
                      <el-radio-button value="material">验收材料</el-radio-button>
                    </el-radio-group>
                  </template>
                </el-table-column>
                <el-table-column label="操作" width="118" align="right">
                  <template #default="{ row }">
                    <el-button
                      v-if="
                        row.role === 'contract' && !hasSelectionReview(row.item) &&
                        (canRetryContractReadability(row.item) || isReparsingContract(row.item.id))
                      "
                      size="small"
                      type="primary"
                      plain
                      :icon="Refresh"
                      :loading="isReparsingContract(row.item.id)"
                      :disabled="isReparsingContract(row.item.id)"
                      @click="reparseContract(row.item.id)"
                    >
                      识读合同
                    </el-button>
                    <el-button
                      link
                      type="danger"
                      :icon="Delete"
                      aria-label="移除所选文件"
                      @click="unpickMaterial(row.item.id)"
                    />
                  </template>
                </el-table-column>
              </el-table>
            </PagedRows>
          </div>
        </div>
      </el-tab-pane>
    </el-tabs>

    <!-- ================= Shared Step 02: New Rule Version Comparison/Selection & Model ================= -->
    <section class="surface-card swiss-panel mt-16">
      <div class="surface-card-header panel-header">
        <div class="surface-card-title">
          <span class="section-num mono-text tabular-nums">02</span>
          <span>新规则版本对比与模型配置</span>
          <span class="muted-small">
            （{{ activeTab === 'report' ? '基于历史报告固化快照' : '资料库最新解析全量复审' }}）
          </span>
        </div>
        <div class="header-actions">
          <el-select
            v-model="addTagId"
            placeholder="选择组件标签规则"
            filterable
            clearable
            size="small"
            style="width: 210px"
            :disabled="ruleBusy || !addableTags.length"
          >
            <el-option v-for="t in addableTags" :key="t.id" :label="t.name" :value="t.id" />
          </el-select>
          <el-button size="small" :icon="Plus" :disabled="ruleBusy || !addTagId" @click="addTag">添加标签</el-button>
        </div>
      </div>

      <AuditRuleCardsSection
        v-model:show-global-list="showGlobal"
        variant="reaudit"
        :picker-key="activeTab + pickerRevision"
        :optional-groups="optionalGroups"
        :tags="cur.tags"
        :global-points="globalPoints"
        :cards="cur.cards"
        :disabled="ruleBusy"
        :parent-version-map="parentRuleMap"
        :show-parent-comparison="activeTab === 'report' && Boolean(parentDetail)"
        @change-options="onOptionalChange"
        @version-change="changeVersion"
        @remove-tag="removeTag"
      >
        <template #before-picker>
          <p v-if="activeTab === 'report' && parentDetail?.mode === 'retry'" class="muted-small">
            {{ parentDetail.combined ? '按合并后的完整报告带入规则，可重新勾选。' : '仅带入这份重跑报告中可见的规则，请核对其他需要的规则。' }}
          </p>
          <div v-if="cur.ruleNotice" class="swiss-banner is-warning mb-10" role="alert">{{ cur.ruleNotice }}</div>
        </template>
        <template #after-picker>
          <p v-if="activeProjectId" class="muted-small">项目已确认的适用合同规则在提交时合并，另行计入。</p>
        </template>
      </AuditRuleCardsSection>

      <!-- Formal Project & Auto-Submit Routing + Model & Title Form -->
      <div class="submit-config-grid">
        <div class="reaudit-approval-panel" data-reaudit-approval-panel>
          <div class="stage-panel-head">
            <span class="stage-panel-label">正式项目与自动送审</span>
            <span
              v-if="activeProjectId"
              class="swiss-chip"
              :class="activeAutoSubmit ? 'is-brand' : 'is-neutral'"
            >
              <span>
                {{
                  activeApprovalProject?.name ? `${activeApprovalProject.name} · ` : ''
                }}{{ activeAutoSubmit ? '完成后自动送经理签批' : '已绑定项目 · 仅自检试跑' }}
              </span>
            </span>
            <span v-else class="swiss-chip is-neutral">
              <span>自检草稿模式（不自动送审）</span>
            </span>
          </div>

          <div class="reaudit-approval-grid">
            <div class="reaudit-approval-field">
              <span class="field-label">归属正式项目</span>
              <el-select
                v-model="activeProjectId"
                data-reaudit-project-select
                clearable
                filterable
                placeholder="不绑定正式项目（仅自检试跑 · 向后兼容）"
                style="width: 100%"
              >
                <el-option
                  label="不绑定正式项目（仅自检试跑 · 向后兼容）"
                  value=""
                />
                <el-option
                  v-for="p in approvalProjects"
                  :key="p.id"
                  :label="formatApprovalProjectOption(p)"
                  :value="p.id"
                />
              </el-select>
            </div>

            <div class="reaudit-approval-field">
              <span class="field-label">送审流转方式</span>
              <el-radio-group
                v-model="activeAutoSubmit"
                data-reaudit-auto-submit
                class="reaudit-delivery-radios"
                :disabled="!activeProjectId"
              >
                <el-radio :value="true">
                  自动送交项目经理审批（勾选状态未核实、失败、取消或中断时不自动送审）
                </el-radio>
                <el-radio :value="false">
                  仅自检试跑（不自动打扰经理，核验满意后可在报告页手动正式送审）
                </el-radio>
              </el-radio-group>
            </div>
          </div>

          <div
            v-if="activeTab === 'report' && parentHasOpenOrReturnedApproval"
            class="reaudit-approval-note"
            data-reaudit-supersede-note
            role="status"
          >
            <el-icon class="note-icon"><InfoFilled /></el-icon>
            <span>同项目重提并开启自动送审时，完成后将自动替代旧的未批版本（或衔接前次退回记录）。</span>
          </div>
        </div>

        <el-form label-position="top" class="reaudit-form">
          <div class="form-two-col">
            <el-form-item label="批次复审标题" required>
              <el-input
                v-model="cur.title"
                maxlength="120"
                show-word-limit
                placeholder="输入复审标题"
                @input="onTitleInput"
              />
            </el-form-item>

            <el-form-item label="文本审核模型" required>
              <el-select v-model="cur.model_id" placeholder="选择文本审核模型" style="width: 100%">
                <el-option v-for="m in enabledModels" :key="m.id" :label="m.name" :value="m.id">
                  <div class="model-opt-row">
                    <span class="model-opt-name">{{ m.name }}{{ m.is_default_audit ? '（默认）' : '' }}</span>
                    <span v-if="m.model_id" class="mono-text model-opt-id">{{ m.model_id }}</span>
                  </div>
                </el-option>
              </el-select>
              <div v-if="enabledModels.length === 0" class="form-warn-note">
                <el-icon><WarnTriangleFilled /></el-icon>
                <span>暂无可用文本审核模型，请前往「模型管理」启用</span>
              </div>
            </el-form-item>
          </div>
        </el-form>
      </div>

      <ContractReadabilityBanner
        v-model:ack="ackLibUnreadableContract"
        :summary="libContractSummary"
        :effective-count="effectiveLibContracts.length"
        :is-reparsing="isReparsingContract"
        :visible="
          activeTab === 'library' &&
          (libContractSummary.hasUnreadable ||
            libContractSummary.partialEntries.some((e) => !isPicked(e.item.id) || !e.resolved.selectionHint))
        "
        class="mb-10"
        @reparse="reparseContract"
      >
        <template #extra-actions>
          <div
            v-for="item in effectiveLibContracts.filter((f) => !isPicked(f.id) && hasSelectionReview(f))"
            :key="item.id"
          >
            {{ item.name }}
            <CheckboxReviewActions
              :file="item"
              :busy="retrying.has(item.id)"
              :offline="retrying.get(item.id)?.offline"
              @open="reviewFile = $event"
              @retry="retryIssues"
            />
          </div>
        </template>
      </ContractReadabilityBanner>

      <p class="muted-small">复审会分批向所选模型发送材料和合同的全部可读原文。每个模型审核点都会核对全部可读原文，原文或审核点越多，耗时和模型用量越大。</p>

      <!-- Submit Footer Bar -->
      <div class="submit-footer-bar">
        <div class="submit-telemetry">
          <span
            v-if="activeTab === 'report'"
            class="swiss-chip"
            :class="parentDetail ? parentStageMeta.chipClass : 'is-neutral'"
          >
            <el-icon><Lock /></el-icon>
            <span>沿用原阶段：{{ parentDetail ? parentStageMeta.label : '待选择父报告' }}</span>
          </span>
          <span>
            已选 <b class="mono-text tabular-nums">{{ totalPointCount }}</b> 项 · 必审
            <b class="mono-text tabular-nums">{{ mandatoryCount }}</b> 项 · 自选
            <b class="mono-text tabular-nums">{{ customCount }}</b> 项
          </span>
          <span v-if="submitBlockHint" class="block-hint">
            <el-icon><Warning /></el-icon>
            <span>{{ submitBlockHint }}</span>
          </span>
        </div>

        <el-button type="primary" size="large" :icon="RefreshRight" :loading="submitting" :disabled="!canSubmit" @click="submit">
          {{ activeTab === 'report' ? '基于父报告发起复审' : '按最新解析发起全量复审' }}
        </el-button>
      </div>
    </section>
  </div>
</template>

<style scoped>
.swiss-panel { border-radius: 4px; box-shadow: none; }
.panel-header { padding-bottom: 12px; border-bottom: 1px solid var(--border-light); }
.picked-head-stack { display: flex; flex-direction: column; gap: 2px; }
.section-num { display: inline-flex; align-items: center; justify-content: center; padding: 2px 7px; font-size: 12px; font-weight: 700; color: var(--brand-primary); background: var(--brand-primary-soft, #EBF0FA); border: 1px solid var(--brand-primary-border, #BAC8E8); border-radius: 3px; }
.panel-lead-icon { color: var(--text-secondary); }
.two-col { display: grid; grid-template-columns: minmax(340px, 5fr) minmax(440px, 7fr); gap: 16px; align-items: start; }

.swiss-chip { display: inline-flex; align-items: center; gap: 4px; padding: 2px 7px; border-radius: 3px; font-size: 12px; line-height: 1.4; font-weight: 500; border: 1px solid var(--border-light); background: var(--bg-subtle); color: var(--text-secondary); white-space: nowrap; flex-shrink: 0; }
.swiss-chip.is-pass { color: var(--status-pass); background: var(--status-pass-bg); border-color: var(--status-pass-bd, #B6DFC7); }
.swiss-chip.is-fail { color: var(--status-fail); background: var(--status-fail-bg); border-color: var(--status-fail-bd, #F0C0BD); }
.swiss-chip.is-missing { color: var(--status-missing); background: var(--status-missing-bg); border-color: var(--status-missing-bd, #EBD1A7); }
.swiss-chip.is-incomplete { color: var(--status-incomplete); background: var(--status-incomplete-bg); border-color: var(--status-incomplete-bd, #CBD2DC); }
.swiss-chip.is-brand { color: var(--brand-primary); background: var(--brand-primary-soft, #EBF0FA); border-color: var(--brand-primary-border, #BAC8E8); }
.swiss-chip.is-neutral { color: var(--text-secondary); background: var(--bg-subtle); border-color: var(--border-light); }

.stage-inherit-banner { align-items: center; }
.stage-inherit-content { flex: 1; display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; }
.inline-lock-notice { display: flex; align-items: flex-start; gap: 8px; padding: 8px 12px; margin-bottom: 12px; font-size: 12.5px; line-height: 1.5; color: var(--text-secondary); background: var(--bg-subtle); border: 1px solid var(--border-light); border-left: 2px solid var(--brand-primary); border-radius: 4px; }
.lock-notice-icon { color: var(--brand-primary); font-size: 14px; margin-top: 2px; flex-shrink: 0; }

.swiss-banner { display: flex; align-items: center; gap: 10px; padding: 9px 12px; border: 1px solid var(--border-light); border-left-width: 3px; border-radius: 4px; margin-bottom: 12px; }
.swiss-banner.is-warning { background: var(--status-missing-bg); border-color: var(--status-missing-bd, #EBD1A7); border-left-color: var(--status-missing); }
.swiss-banner.is-warning .banner-icon, .swiss-banner.is-warning .banner-title { color: var(--status-missing); }
.banner-icon { font-size: 15px; flex-shrink: 0; }
.banner-title { font-size: 13px; font-weight: 600; }

.parent-table :deep(.el-table__row), .mat-table :deep(.el-table__row) { cursor: pointer; }
.row-chevron { font-size: 13px; color: var(--text-muted); transition: transform 0.16s cubic-bezier(0.22, 1, 0.36, 1); flex-shrink: 0; }
.row-chevron.is-open { transform: rotate(90deg); color: var(--text-primary); }
.row-toggle-hint { font-size: 12px; color: var(--brand-primary); font-weight: 500; }
.parent-table :deep(.is-selected-parent-row > td.el-table__cell) { background-color: var(--brand-primary-soft, #EBF0FA); }
.parent-row-main { display: flex; flex-direction: column; gap: 2px; }
.parent-title { font-weight: 500; color: var(--text-primary); word-break: break-all; }
.parent-title.is-selected { color: var(--brand-primary); font-weight: 600; }
.parent-meta { display: flex; align-items: center; flex-wrap: wrap; gap: 6px; font-size: 12px; color: var(--text-muted); }
.meta-sep { color: var(--border-strong); }

.picked-file-cell { display: flex; flex-direction: column; gap: 4px; }
.picked-name-line { display: flex; align-items: baseline; gap: 8px; flex-wrap: wrap; }
.picked-contract-warn { font-size: 12px; line-height: 1.45; padding: 4px 8px; border-radius: 3px; border-left: 2px solid var(--border-strong); background: var(--bg-subtle); color: var(--text-secondary); }
.picked-contract-warn.is-danger { background: var(--status-fail-bg); border-left-color: var(--status-fail); color: var(--status-fail); font-weight: 500; }
.picked-contract-warn.is-warning { background: var(--status-missing-bg); border-left-color: var(--status-missing); color: var(--status-missing); }
.reparse-diag-box { padding: 6px 8px; border-radius: 3px; background: var(--bg-subtle); border: 1px solid var(--status-fail-bd, #F0C0BD); border-left: 3px solid var(--status-fail); font-size: 12px; line-height: 1.45; color: var(--text-secondary); display: flex; flex-direction: column; gap: 2px; }
.diag-title { font-weight: 600; color: var(--status-fail); }
.diag-line strong { color: var(--text-primary); }

.snapshot-empty { display: flex; flex-direction: column; align-items: center; justify-content: center; padding: 32px 16px; text-align: center; background: var(--bg-subtle); border: 1px dashed var(--border-light); border-radius: 4px; }
.empty-title { font-size: 13px; font-weight: 500; color: var(--text-secondary); }
.empty-sub { margin-top: 3px; font-size: 12px; color: var(--text-muted); max-width: 46ch; }
.snapshot-body { min-height: 150px; }

.meta-grid { margin: 0; display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); border: 1px solid var(--border-light); border-radius: 4px; background: var(--bg-surface); overflow: hidden; }
.meta-cell { padding: 8px 12px; display: flex; flex-direction: column; gap: 2px; border-bottom: 1px solid var(--border-light); }
.meta-cell:nth-child(odd):not(.is-span-2) { border-right: 1px solid var(--border-light); }
.meta-cell.is-span-2 { grid-column: span 2; }
.meta-cell:last-child { border-bottom: 0; }
.meta-cell dt { font-size: 11.5px; color: var(--text-muted); }
.meta-cell dd { margin: 0; font-size: 13px; color: var(--text-primary); display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.meta-strong { font-weight: 600; }
.muted-inline { font-size: 12px; color: var(--text-muted); }

.summary-line { margin-top: 10px; padding: 7px 12px; background: var(--bg-subtle); border: 1px solid var(--border-light); border-radius: 4px; display: flex; align-items: center; gap: 8px; font-size: 12.5px; color: var(--text-secondary); flex-wrap: wrap; }
.summary-line-label { color: var(--text-muted); }
.summary-metric b { font-weight: 600; color: var(--text-primary); }
.summary-metric.is-pass b { color: var(--status-pass); }
.summary-metric.is-fail b { color: var(--status-fail); }
.summary-metric.is-missing b { color: var(--status-missing); }
.summary-metric.is-doubt b { color: var(--status-doubt); }

.snap-collapse-box { margin-top: 10px; border: 1px solid var(--border-light); border-radius: 4px; background: var(--bg-surface); overflow: hidden; }
.snap-collapse-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; padding: 8px 12px; background: var(--bg-subtle); cursor: pointer; user-select: none; -webkit-tap-highlight-color: transparent; font-size: 12.5px; font-weight: 600; color: var(--text-secondary); transition: background-color 0.14s ease; }
.snap-collapse-head:focus:not(:focus-visible) { outline: none; }
.snap-collapse-head:focus-visible { outline: 2px solid var(--brand-primary); outline-offset: -2px; }
.snap-collapse-head:hover { background: var(--brand-primary-soft, #EBF0FA); }
.snap-collapse-head:hover .row-chevron { color: var(--brand-primary); }
.snap-collapse-title { display: inline-flex; align-items: center; gap: 6px; }
.snap-collapse-body { padding: 10px 12px; border-top: 1px solid var(--border-light); display: flex; flex-direction: column; gap: 8px; }
.snap-row { display: flex; align-items: baseline; gap: 10px; font-size: 12.5px; }
.snap-key { color: var(--text-muted); white-space: nowrap; min-width: 96px; }
.snap-val { display: flex; flex-wrap: wrap; gap: 6px; flex: 1; }
.snap-token { padding: 1px 7px; font-size: 12px; border-radius: 3px; background: var(--bg-subtle); border: 1px solid var(--border-light); color: var(--text-primary); }

.lineage-rail { display: flex; flex-direction: column; border-left: 1px solid var(--border-strong); margin-left: 5px; padding-left: 12px; gap: 6px; }
.lineage-node { position: relative; padding: 4px 0; }
.lineage-dot { position: absolute; left: -16px; top: 9px; width: 7px; height: 7px; border-radius: 50%; background: var(--bg-surface); border: 1.5px solid var(--border-strong); }
.lineage-node.is-current-parent .lineage-dot { background: var(--brand-primary); border-color: var(--brand-primary); }
.lineage-line { display: flex; align-items: baseline; gap: 8px; flex-wrap: wrap; font-size: 12.5px; }
.lineage-meta { font-size: 12px; color: var(--text-secondary); }
.lineage-time { font-size: 11.5px; color: var(--text-muted); margin-left: auto; }

.mt-16 { margin-top: 16px; }
.mb-10 { margin-bottom: 10px; }
.mb-12 { margin-bottom: 12px; }
.muted-small { font-size: 12px; color: var(--text-muted); font-weight: 400; }
.header-actions { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.field-label { font-size: 12.5px; color: var(--text-secondary); white-space: nowrap; }

.submit-config-grid { margin-top: 16px; padding-top: 14px; border-top: 1px solid var(--border-light); }
.reaudit-approval-panel { margin-bottom: 14px; padding: 12px 14px; background: var(--bg-subtle); border: 1px solid var(--border-light); border-radius: 4px; display: flex; flex-direction: column; gap: 10px; }
.reaudit-approval-grid { display: grid; grid-template-columns: minmax(260px, 5fr) minmax(300px, 7fr); gap: 14px; align-items: start; }
.reaudit-approval-field { display: flex; flex-direction: column; gap: 6px; min-width: 0; }
.reaudit-delivery-radios { display: flex; flex-direction: column; align-items: flex-start; gap: 6px; padding: 6px 10px; background: var(--bg-surface); border: 1px solid var(--border-light); border-radius: 4px; }
.reaudit-delivery-radios :deep(.el-radio) { margin-right: 0; height: auto; white-space: normal; line-height: 1.45; align-items: flex-start; }
.reaudit-delivery-radios :deep(.el-radio__input) { margin-top: 3px; }
.reaudit-approval-note { display: flex; align-items: flex-start; gap: 8px; padding: 8px 11px; background: var(--bg-surface); border: 1px solid var(--brand-primary-border, #BAC8E8); border-left: 3px solid var(--brand-primary); border-radius: 3px; font-size: 12.5px; line-height: 1.5; color: var(--text-secondary); }
.reaudit-approval-note .note-icon { color: var(--brand-primary); margin-top: 2px; flex-shrink: 0; }
.form-two-col { display: grid; grid-template-columns: minmax(280px, 6fr) minmax(280px, 5fr); gap: 16px; }
.reaudit-form :deep(.el-form-item) { margin-bottom: 12px; }
.reaudit-form :deep(.el-form-item__label) { font-weight: 600; color: var(--text-secondary); padding-bottom: 4px; }
.model-opt-row { display: flex; align-items: center; justify-content: space-between; gap: 10px; width: 100%; }
.model-opt-name { font-weight: 500; color: var(--text-primary); }
.model-opt-id { font-size: 12px; color: var(--text-muted); }
.form-warn-note { display: flex; align-items: center; gap: 6px; margin-top: 6px; font-size: 12px; color: var(--status-missing); }

.submit-footer-bar { margin-top: 4px; padding: 11px 16px; background: var(--bg-subtle); border: 1px solid var(--border-strong); border-left: 3px solid var(--brand-primary); border-radius: 4px; display: flex; align-items: center; justify-content: space-between; gap: 14px; flex-wrap: wrap; }
.submit-telemetry { display: flex; align-items: center; gap: 10px; font-size: 13px; color: var(--text-secondary); flex-wrap: wrap; }
.submit-telemetry b { color: var(--text-primary); }
.block-hint { display: inline-flex; align-items: center; gap: 4px; font-size: 12.5px; color: var(--status-missing); }

@keyframes swiss-spin { to { transform: rotate(360deg); } }
.is-spinning { animation: swiss-spin 1.1s linear infinite; }
@media (prefers-reduced-motion: reduce) { .is-spinning, .row-chevron, .snap-collapse-head { animation: none; transition: none; } }
@media (forced-colors: active) { .swiss-chip, .swiss-banner, .inline-lock-notice, .reparse-diag-box { border-color: CanvasText; } }
@media (max-width: 1024px) { .two-col, .form-two-col, .reaudit-approval-grid { grid-template-columns: 1fr; } }
</style>
