<script setup lang="ts">
import { useRoute, useRouter } from 'vue-router'
import { useListPage } from '@/utils/listPagination'
import {
  buildRuleVersionDeleteSpec,
  getDeletableRuleVersionKind,
  pickRecommendedRuleVersion,
  resolveAfterRuleVersionDelete,
} from '@/utils/ruleVersionDelete'
import ListPagination from '@/components/ListPagination.vue'
import RuleImportDialog from '@/components/RuleImportDialog.vue'
import { computed, onMounted, reactive, ref, watch, type Component } from 'vue'
import {
  ElMessage,
  ElMessageBox,
  type FormInstance,
  type FormRules,
  type TableInstance,
} from 'element-plus'
import {
  ArrowDown,
  ArrowRight,
  ChatDotSquare,
  CircleCheckFilled,
  CircleClose,
  CircleCloseFilled,
  CopyDocument,
  Delete,
  Document,
  Edit,
  EditPen,
  Folder,
  FolderChecked,
  FolderOpened,
  InfoFilled,
  Lock,
  Plus,
  Refresh,
  RefreshLeft,
  Remove,
  Search,
  TurnOff,
  Upload,
  WarningFilled,
} from '@element-plus/icons-vue'
import {
  createRuleVersion,
  createTag,
  createVersionPoint,
  deletePoint,
  deleteRuleVersion,
  deleteTag,
  disableRuleVersion,
  listGlobalMandatoryPoints,
  listRuleVersions,
  listTags,
  listVersionPoints,
  publishRuleVersion,
  updatePoint,
  updateRuleVersion,
  updateTag,
  type UpsertPointPayload,
  type RuleImportReceipt,
} from '@/api/rules'
import { ApiError, getErrorMessage as errMsg } from '@/api/http'
import type { RulePointItem, RuleType, RuleVersionItem, SeverityLevel, TagItem } from '@/api/types'
import { SEVERITY_META, SEVERITY_OPTIONS, VERSION_STATUS_META, formatDateTime } from '@/utils/format'

interface BadgeVisual {
  label: string
  cls: string
  icon: Component
}

function severityBadge(s: string): BadgeVisual {
  const label = SEVERITY_META[s]?.label ?? s
  if (s === 'critical' || s === '致命') {
    return { label, cls: 'is-fail', icon: CircleCloseFilled }
  }
  if (s === 'major' || s === '重大') {
    return { label, cls: 'is-missing', icon: WarningFilled }
  }
  if (s === 'normal' || s === '一般') {
    return { label, cls: 'is-incomplete', icon: InfoFilled }
  }
  if (s === 'info' || s === '提示') {
    return { label, cls: 'is-doubt', icon: ChatDotSquare }
  }
  return { label, cls: 'is-neutral', icon: InfoFilled }
}

function versionBadge(v: Pick<RuleVersionItem, 'status' | 'is_latest'>): BadgeVisual {
  const baseLabel = VERSION_STATUS_META[v.status]?.label ?? v.status
  const label = v.is_latest && v.status === 'published' ? `${baseLabel} · 当前最新` : baseLabel
  if (v.status === 'draft') {
    return { label, cls: 'is-missing', icon: EditPen }
  }
  if (v.status === 'published') {
    return { label, cls: 'is-pass', icon: CircleCheckFilled }
  }
  if (v.status === 'archived') {
    return { label, cls: 'is-incomplete', icon: FolderChecked }
  }
  if (v.status === 'disabled') {
    return { label, cls: 'is-fail', icon: CircleClose }
  }
  return { label, cls: 'is-neutral', icon: InfoFilled }
}

function childVersionStatusText(v: RuleVersionItem): string {
  if (v.status === 'published' && v.is_latest) return '已发布 · 最新'
  return VERSION_STATUS_META[v.status]?.label ?? v.status
}

function pickRecommendedVersion(list: RuleVersionItem[]): RuleVersionItem | undefined {
  return pickRecommendedRuleVersion(list)
}

// ---- global mandatory baseline count ----
const mandatoryLoading = ref(false)
const mandatoryPoints = ref<RulePointItem[]>([])

let mandatorySeq = 0
async function loadMandatory(): Promise<void> {
  const seq = ++mandatorySeq
  mandatoryLoading.value = true
  try {
    const next = await listGlobalMandatoryPoints()
    if (seq === mandatorySeq) mandatoryPoints.value = next
  } catch (e) {
    if (seq === mandatorySeq) ElMessage.error(errMsg(e, '加载通用强制规则失败'))
  } finally {
    if (seq === mandatorySeq) mandatoryLoading.value = false
  }
}

// ---- two-level tag -> version folder tree ----
const tagsLoading = ref(false)
const initialLoadDone = ref(false)
const tags = ref<TagItem[]>([])
const tagKeyword = ref('')
const route = useRoute()
const router = useRouter()
const selectedTagId = ref('')
const selectedVersionId = ref('')
const expandedTagIds = ref<Set<string>>(new Set())
const versionsByTagId = ref<Record<string, RuleVersionItem[]>>({})
const pointsByVersionId = ref<Record<string, RulePointItem[]>>({})
const treeInitialized = ref(false)

const globalTag = computed<TagItem | null>(() => tags.value.find((t) => t.is_global) ?? null)
const normalizedTagKw = computed(() => tagKeyword.value.trim().toLowerCase())

function tagMatchesSelf(t: TagItem, kw: string): boolean {
  return (
    t.name.toLowerCase().includes(kw) ||
    t.keywords.some((k) => k.toLowerCase().includes(kw)) ||
    (t.description ?? '').toLowerCase().includes(kw)
  )
}

function tagMatchesVersion(t: TagItem, kw: string): boolean {
  const list = versionsByTagId.value[t.id] ?? []
  return list.some((v) => v.name.toLowerCase().includes(kw))
}

const sortedTags = computed<TagItem[]>(() => {
  const kw = normalizedTagKw.value
  const list = kw
    ? tags.value.filter((t) => tagMatchesSelf(t, kw) || tagMatchesVersion(t, kw))
    : tags.value.slice()
  return list.sort((a, b) => Number(b.is_global) - Number(a.is_global))
})

function visibleVersionsForTag(tag: TagItem): RuleVersionItem[] {
  const all = versionsByTagId.value[tag.id] ?? []
  const kw = normalizedTagKw.value
  if (!kw || tagMatchesSelf(tag, kw)) return all
  return all.filter((v) => v.name.toLowerCase().includes(kw))
}

function tagTooltip(tag: TagItem): string {
  const parts = [tag.name]
  if (tag.description) parts.push(tag.description)
  if (tag.keywords.length) parts.push(`关键词：${tag.keywords.join(' / ')}`)
  return parts.join('\n')
}

watch(normalizedTagKw, (kw) => {
  if (!kw) return
  const next = new Set(expandedTagIds.value)
  let changed = false
  for (const t of tags.value) {
    if (tagMatchesVersion(t, kw) && !next.has(t.id)) {
      next.add(t.id)
      changed = true
    }
  }
  if (changed) expandedTagIds.value = next
})

function isTagExpanded(tagId: string): boolean {
  return expandedTagIds.value.has(tagId)
}

function ensureTagExpanded(tagId: string): void {
  if (!tagId || expandedTagIds.value.has(tagId)) return
  const next = new Set(expandedTagIds.value)
  next.add(tagId)
  expandedTagIds.value = next
}

const allVisibleExpanded = computed(
  () => sortedTags.value.length > 0 && sortedTags.value.every((t) => expandedTagIds.value.has(t.id)),
)

function toggleExpandAllTags(): void {
  if (allVisibleExpanded.value) {
    expandedTagIds.value = new Set()
  } else {
    const next = new Set(expandedTagIds.value)
    for (const t of sortedTags.value) next.add(t.id)
    expandedTagIds.value = next
  }
}

const selectedTag = computed<TagItem | null>(
  () => tags.value.find((t) => t.id === selectedTagId.value) ?? null,
)

const versions = computed<RuleVersionItem[]>(() =>
  selectedTagId.value ? (versionsByTagId.value[selectedTagId.value] ?? []) : [],
)

const selectedVersion = computed<RuleVersionItem | null>(
  () => versions.value.find((v) => v.id === selectedVersionId.value) ?? null,
)
const isDraft = computed(() => selectedVersion.value?.status === 'draft')
const selectedVersionDeleteKind = computed(() => getDeletableRuleVersionKind(selectedVersion.value))
const versionDeleteConfirming = ref(false)
const versionDeleting = ref(false)
const versionDeleteBusy = computed(() => versionDeleteConfirming.value || versionDeleting.value)
const ruleImportResetKey = ref(0)

let tagSeq = 0
let versionsSeq = 0
const tagVersionSeq = new Map<string, number>()
async function loadTags(): Promise<void> {
  const seq = ++tagSeq
  const versionSnapshot = new Map(tagVersionSeq)
  tagsLoading.value = true
  try {
    const tagList = await listTags()
    if (seq !== tagSeq) return
    tags.value = tagList

    const versionEntries = await Promise.all(
      tagList.map(async (t) => {
        try {
          const vList = await listRuleVersions(t.id)
          return [t.id, vList] as const
        } catch {
          return [t.id, versionsByTagId.value[t.id] ?? []] as const
        }
      }),
    )
    if (seq !== tagSeq) return
    const fresh = Object.fromEntries(versionEntries)
    for (const tag of tagList) {
      if (versionSnapshot.get(tag.id) !== tagVersionSeq.get(tag.id))
        fresh[tag.id] = versionsByTagId.value[tag.id] ?? fresh[tag.id]
    }
    versionsByTagId.value = fresh

    if (!treeInitialized.value) {
      const { tag_id, version_id } = route.query
      if (typeof tag_id === 'string' && typeof version_id === 'string') {
        if (tagList.some(t => t.id === tag_id) && fresh[tag_id]?.some(v => v.id === version_id)) {
          selectedTagId.value = tag_id
          selectedVersionId.value = version_id
        } else {
          ElMessage.warning('未找到指定的组件版本，请刷新或检查当前工作区')
        }
      }
    }

    if (!tagList.some((t) => t.id === selectedTagId.value)) {
      const first = tagList.find((t) => t.is_global) ?? tagList[0]
      selectedTagId.value = first?.id ?? ''
      selectedVersionId.value = ''
    }

    const validIds = new Set(tagList.map((t) => t.id))
    const nextExpanded = new Set(
      Array.from(expandedTagIds.value).filter((id) => validIds.has(id)),
    )
    if (!treeInitialized.value) {
      if (selectedTagId.value) nextExpanded.add(selectedTagId.value)
      treeInitialized.value = true
    } else if (selectedTagId.value && !expandedTagIds.value.size) {
      nextExpanded.add(selectedTagId.value)
    }
    expandedTagIds.value = nextExpanded

    const activeVers = selectedTagId.value ? (versionsByTagId.value[selectedTagId.value] ?? []) : []
    if (!activeVers.some((v) => v.id === selectedVersionId.value)) {
      selectedVersionId.value = pickRecommendedVersion(activeVers)?.id ?? ''
    }
    await loadPoints({ force: true })
  } catch (e) {
    if (seq === tagSeq) ElMessage.error(errMsg(e, '加载组件标签失败'))
  } finally {
    if (seq === tagSeq) {
      tagsLoading.value = false
      initialLoadDone.value = true
    }
  }
}

function onTagRowClick(tag: TagItem): void {
  const next = new Set(expandedTagIds.value)
  if (next.has(tag.id)) {
    next.delete(tag.id)
    expandedTagIds.value = next
    return
  }

  next.add(tag.id)
  expandedTagIds.value = next

  const tagVers = versionsByTagId.value[tag.id] ?? []
  const currentBelongsToTag =
    selectedTagId.value === tag.id && tagVers.some((v) => v.id === selectedVersionId.value)
  if (!currentBelongsToTag) {
    selectedTagId.value = tag.id
    selectedVersionId.value = pickRecommendedVersion(tagVers)?.id ?? ''
    void loadPoints()
  }
}

function onVersionChildClick(tag: TagItem, v: RuleVersionItem): void {
  ensureTagExpanded(tag.id)
  if (selectedTagId.value === tag.id && selectedVersionId.value === v.id) return
  selectedTagId.value = tag.id
  selectedVersionId.value = v.id
  void loadPoints()
}

function focusGlobalTag(): void {
  const g = globalTag.value
  if (!g) return
  tagKeyword.value = ''
  ensureTagExpanded(g.id)
  const gVers = versionsByTagId.value[g.id] ?? []
  const pickId = pickRecommendedVersion(gVers)?.id ?? ''
  if (selectedTagId.value === g.id && selectedVersionId.value === pickId) return
  selectedTagId.value = g.id
  selectedVersionId.value = pickId
  void loadPoints()
}

// ---- tag CRUD ----
const tagDialogVisible = ref(false)
const tagSaving = ref(false)
const tagFormRef = ref<FormInstance>()
const editingTag = ref<TagItem | null>(null)
const tagForm = reactive({
  name: '',
  keywords: [] as string[],
  description: '',
  status: 'active' as 'active' | 'disabled',
})
const tagRules: FormRules = {
  name: [{ required: true, message: '请输入标签名称', trigger: 'blur' }],
}

function openCreateTag(): void {
  editingTag.value = null
  tagForm.name = ''
  tagForm.keywords = []
  tagForm.description = ''
  tagForm.status = 'active'
  tagDialogVisible.value = true
}

function openEditTag(tag: TagItem): void {
  editingTag.value = tag
  tagForm.name = tag.name
  tagForm.keywords = [...tag.keywords]
  tagForm.description = tag.description ?? ''
  tagForm.status = tag.status
  tagDialogVisible.value = true
}

async function submitTag(): Promise<void> {
  const form = tagFormRef.value
  if (!form) return
  if (!(await form.validate().catch(() => false))) return
  const keywords = tagForm.keywords.map((k) => k.trim()).filter((k) => k.length > 0)
  tagSaving.value = true
  try {
    if (editingTag.value) {
      await updateTag(editingTag.value.id, {
        name: tagForm.name.trim(),
        keywords,
        description: tagForm.description.trim(),
        ...(editingTag.value.is_global ? {} : { status: tagForm.status }),
      })
      ElMessage.success('标签已更新')
    } else {
      const created = await createTag({
        name: tagForm.name.trim(),
        keywords,
        description: tagForm.description.trim() || undefined,
      })
      selectedTagId.value = created.id
      selectedVersionId.value = ''
      ensureTagExpanded(created.id)
      ElMessage.success('标签已创建')
    }
    tagDialogVisible.value = false
    await loadTags()
  } catch (e) {
    ElMessage.error(errMsg(e, '保存标签失败'))
  } finally {
    tagSaving.value = false
  }
}

async function removeOrDisableTag(tag: TagItem): Promise<void> {
  if (tag.is_global || (!tag.can_delete && tag.status === 'disabled')) return
  const deleting = tag.can_delete
  const action = deleting ? '删除' : '停用'
  const message = deleting
    ? `确定删除未使用的自建标签「${tag.name}」吗？`
    : `停用「${tag.name}」后，新审核将跳过这个标签。已有材料关联和规则版本会保留。`
  if (!(await confirmAction(message, action + '组件标签', action))) return
  try {
    if (deleting) {
      await deleteTag(tag.id)
      if (selectedTagId.value === tag.id) {
        selectedTagId.value = ''
        selectedVersionId.value = ''
      }
    } else {
      await updateTag(tag.id, { status: 'disabled' })
    }
    ElMessage.success(`标签已${action}`)
  } catch (e) {
    ElMessage.error(errMsg(e, action + '标签失败'))
    if (!(e instanceof ApiError && [404, 409].includes(e.httpStatus))) return
  }
  await loadTags()
}

// ---- version CRUD & lifecycle ----
const versionsLoading = ref(false)

async function loadVersions(targetTagId: string = selectedTagId.value): Promise<void> {
  if (!targetTagId) {
    selectedVersionId.value = ''
    points.value = []
    return
  }
  const seq = ++versionsSeq
  tagVersionSeq.set(targetTagId, seq)
  versionsLoading.value = true
  try {
    const list = await listRuleVersions(targetTagId)
    if (seq !== tagVersionSeq.get(targetTagId) || !tags.value.some(t => t.id === targetTagId)) return
    versionsByTagId.value = {
      ...versionsByTagId.value,
      [targetTagId]: list,
    }
    if (targetTagId !== selectedTagId.value) return
    if (!list.some((v) => v.id === selectedVersionId.value)) {
      selectedVersionId.value = pickRecommendedVersion(list)?.id ?? ''
    }
    await loadPoints({ force: true })
  } catch (e) {
    if (seq === tagVersionSeq.get(targetTagId)) ElMessage.error(errMsg(e, '加载规则版本失败'))
  } finally {
    if (seq === versionsSeq) versionsLoading.value = false
  }
}

const versionDialogVisible = ref(false)
const versionSaving = ref(false)
const versionFormRef = ref<FormInstance>()
const versionDialogMode = ref<'create' | 'clone' | 'rename'>('create')
const versionForm = reactive({ name: '', source_id: '', target_tag_id: '' })
const versionRules: FormRules = {
  name: [{ required: true, message: '请输入版本名称', trigger: 'blur' }],
}
const versionDialogTitle = computed(() => {
  if (versionDialogMode.value === 'clone') return '克隆为新草稿'
  if (versionDialogMode.value === 'rename') return '草稿改名'
  return '新建空白草稿'
})

function defaultVersionName(): string {
  const d = new Date()
  const pad = (n: number): string => String(n).padStart(2, '0')
  return `草稿 ${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function openCreateVersion(): void {
  if (!selectedTagId.value) return
  versionDialogMode.value = 'create'
  versionForm.name = defaultVersionName()
  versionForm.source_id = ''
  versionForm.target_tag_id = selectedTagId.value
  versionDialogVisible.value = true
}

function openCreateVersionForTag(tag: TagItem): void {
  ensureTagExpanded(tag.id)
  if (selectedTagId.value !== tag.id) {
    selectedTagId.value = tag.id
    selectedVersionId.value = ''
    points.value = []
  }
  versionDialogMode.value = 'create'
  versionForm.name = defaultVersionName()
  versionForm.source_id = ''
  versionForm.target_tag_id = tag.id
  versionDialogVisible.value = true
}

function openCloneVersion(v: RuleVersionItem | null = selectedVersion.value): void {
  if (!v) return
  versionDialogMode.value = 'clone'
  versionForm.name = `${v.name}（副本）`
  versionForm.source_id = v.id
  versionForm.target_tag_id = v.tag_id || selectedTagId.value
  versionDialogVisible.value = true
}

function openRenameVersion(): void {
  const v = selectedVersion.value
  if (!v || v.status !== 'draft') return
  versionDialogMode.value = 'rename'
  versionForm.name = v.name
  versionForm.source_id = v.id
  versionForm.target_tag_id = v.tag_id || selectedTagId.value
  versionDialogVisible.value = true
}

async function submitVersion(): Promise<void> {
  const form = versionFormRef.value
  if (!form) return
  if (!(await form.validate().catch(() => false))) return
  const name = versionForm.name.trim()
  const tagId = versionForm.target_tag_id || selectedTagId.value
  if (!tagId) return
  versionSaving.value = true
  try {
    if (versionDialogMode.value === 'rename') {
      await updateRuleVersion(versionForm.source_id, { name })
      ElMessage.success('草稿已改名')
    } else {
      const created = await createRuleVersion({
        tag_id: tagId,
        name,
        ...(versionDialogMode.value === 'clone' ? { clone_from_id: versionForm.source_id } : {}),
      })
      const tag = tags.value.find((item) => item.id === tagId)
      if (tag) tag.can_delete = false
      selectedTagId.value = tagId
      selectedVersionId.value = created.id
      ensureTagExpanded(tagId)
      ElMessage.success(versionDialogMode.value === 'clone' ? '已克隆为新草稿' : '草稿已创建')
    }
    versionDialogVisible.value = false
    await loadVersions(tagId)
  } catch (e) {
    ElMessage.error(errMsg(e, '保存版本失败'))
  } finally {
    versionSaving.value = false
  }
}

async function confirmAction(message: string, title: string, confirmText: string): Promise<boolean> {
  try {
    await ElMessageBox.confirm(message, title, {
      type: 'warning',
      confirmButtonText: confirmText,
      cancelButtonText: '取消',
    })
    return true
  } catch {
    return false
  }
}

async function publishVersion(): Promise<void> {
  const v = selectedVersion.value
  if (!v || v.status !== 'draft') return
  const ok = await confirmAction(
    `发布「${v.name}」后它将成为该标签的最新生效版本，原最新版本自动归档；发布后不可再编辑。`,
    '发布此版本',
    '确认发布',
  )
  if (!ok) return
  try {
    await publishRuleVersion(v.id)
    ElMessage.success('版本已发布为最新版')
    await Promise.all([loadVersions(selectedTagId.value), loadMandatory()])
  } catch (e) {
    ElMessage.error(errMsg(e, '发布版本失败'))
  }
}

async function disableVersion(): Promise<void> {
  const v = selectedVersion.value
  if (!v || (v.status !== 'published' && v.status !== 'archived')) return
  const ok = await confirmAction(
    `停用「${v.name}」后新发起的审核将不再使用该版本，历史审核快照不受影响。`,
    '停用版本',
    '确认停用',
  )
  if (!ok) return
  try {
    await disableRuleVersion(v.id)
    ElMessage.success('版本已停用')
    await Promise.all([loadVersions(selectedTagId.value), loadMandatory()])
  } catch (e) {
    ElMessage.error(errMsg(e, '停用版本失败'))
  }
}

function cleanupDeletedVersionState(deletedVersionId: string, wasSelected: boolean): void {
  if (deletedVersionId in pointsByVersionId.value) {
    const nextCache = { ...pointsByVersionId.value }
    delete nextCache[deletedVersionId]
    pointsByVersionId.value = nextCache
  }
  if (editingPoint.value?.version_id === deletedVersionId || (wasSelected && pointDialogVisible.value)) {
    editingPoint.value = null
    pointDialogVisible.value = false
  }
  if (versionForm.source_id === deletedVersionId) {
    versionDialogVisible.value = false
    versionForm.source_id = ''
    versionForm.name = ''
  }
  if (wasSelected) {
    resetPointFilter()
    pointPage.page = 1
  }
  ruleImportResetKey.value += 1
  if (route.query.version_id === deletedVersionId) {
    const nextQuery = { ...route.query }
    delete nextQuery.version_id
    void router.replace({ query: nextQuery })
  }
}

async function removeVersion(): Promise<void> {
  const v = selectedVersion.value
  if (!v || versionDeleteBusy.value) return
  const spec = buildRuleVersionDeleteSpec(v)
  if (!spec) return

  const targetTagId = v.tag_id || selectedTagId.value
  const targetTag = tags.value.find((t) => t.id === targetTagId) ?? selectedTag.value

  versionDeleteConfirming.value = true
  let ok = false
  try {
    ok = await confirmAction(spec.message, spec.title, spec.confirmButtonText)
  } finally {
    versionDeleteConfirming.value = false
  }
  if (!ok || versionDeleting.value) return

  versionDeleting.value = true
  try {
    await deleteRuleVersion(v.id)
    ElMessage.success(spec.successMessage)

    const wasSelected = selectedVersionId.value === v.id
    const currentList = versionsByTagId.value[targetTagId] ?? []
    const { remaining, nextSelectedVersionId } = resolveAfterRuleVersionDelete(
      currentList,
      v.id,
      selectedVersionId.value,
    )
    cleanupDeletedVersionState(v.id, wasSelected)
    versionsByTagId.value = {
      ...versionsByTagId.value,
      [targetTagId]: remaining,
    }
    if (selectedTagId.value === targetTagId) {
      selectedVersionId.value = nextSelectedVersionId
      if (wasSelected) {
        points.value = []
      }
    }
    await Promise.all([
      loadVersions(targetTagId),
      targetTag?.is_global ? loadMandatory() : Promise.resolve(),
    ])
  } catch (e) {
    ElMessage.error(errMsg(e, spec.errorFallback))
    const wasSelected = selectedVersionId.value === v.id
    await Promise.all([
      loadVersions(targetTagId),
      targetTag?.is_global ? loadMandatory() : Promise.resolve(),
    ])
    const refreshedList = versionsByTagId.value[targetTagId] ?? []
    if (!refreshedList.some((item) => item.id === v.id)) {
      cleanupDeletedVersionState(v.id, wasSelected)
    }
  } finally {
    versionDeleting.value = false
  }
}

function handleVersionCommand(cmd: string): void {
  if (cmd === 'create') openCreateVersion()
  else if (cmd === 'clone') openCloneVersion()
  else if (cmd === 'rename') openRenameVersion()
  else if (cmd === 'disable') void disableVersion()
  else if (cmd === 'delete') void removeVersion()
  else if (cmd === 'editTag' && selectedTag.value) openEditTag(selectedTag.value)
}

// ---- points & whole-row expansion ----
const pointsTableRef = ref<TableInstance>()
const pointsLoading = ref(false)
const points = ref<RulePointItem[]>([])
let pointsReqSeq = 0
const pointFilter = reactive({
  rule_type: '' as RuleType | '',
  severity: '' as SeverityLevel | '',
  q: '',
})

const hasPointFilter = computed(
  () => Boolean(pointFilter.rule_type || pointFilter.severity || pointFilter.q.trim()),
)

const filteredPoints = computed<RulePointItem[]>(() => {
  const kw = pointFilter.q.trim().toLowerCase()
  return points.value.filter((p) => {
    if (pointFilter.rule_type && p.rule_type !== pointFilter.rule_type) return false
    if (pointFilter.severity && p.severity !== pointFilter.severity) return false
    if (!kw) return true
    return [
      p.code,
      p.title,
      p.category,
      p.standard,
      p.evidence_guidance,
      p.contract_basis,
      p.suggestion,
    ].some((f) => (f ?? '').toLowerCase().includes(kw))
  })
})

const pointPage = useListPage(() => filteredPoints.value, [
  selectedVersionId,
  () => pointFilter.rule_type,
  () => pointFilter.severity,
  () => pointFilter.q,
])

const pointStats = computed(() => ({
  total: points.value.length,
  mandatory: points.value.filter((p) => p.rule_type === 'mandatory').length,
  custom: points.value.filter((p) => p.rule_type === 'custom').length,
  withGuidance: points.value.filter((p) => Boolean(p.evidence_guidance?.trim())).length,
}))

function hasEvidenceGuidance(p: RulePointItem): boolean {
  return Boolean(p.evidence_guidance && p.evidence_guidance.trim().length > 0)
}

function onPointRowClick(row: RulePointItem, _column: unknown, event: Event): void {
  const target = event?.target as HTMLElement | null
  if (target?.closest('.el-table__expand-icon, button, a')) return
  pointsTableRef.value?.toggleRowExpansion(row)
}

async function loadPoints(options?: { force?: boolean }): Promise<void> {
  const versionId = selectedVersionId.value
  if (!versionId) {
    pointsReqSeq += 1
    pointsLoading.value = false
    points.value = []
    return
  }
  const cached = !options?.force ? pointsByVersionId.value[versionId] : undefined
  if (cached) {
    pointsReqSeq += 1
    pointsLoading.value = false
    points.value = cached
    return
  }
  const seq = ++pointsReqSeq
  points.value = pointsByVersionId.value[versionId] ?? []
  pointsLoading.value = true
  try {
    const list = await listVersionPoints(versionId)
    if (seq === pointsReqSeq && versionId === selectedVersionId.value) {
      pointsByVersionId.value = { ...pointsByVersionId.value, [versionId]: list }
      points.value = list
    }
  } catch (e) {
    if (seq === pointsReqSeq) {
      ElMessage.error(errMsg(e, '加载规则要点失败'))
    }
  } finally {
    if (seq === pointsReqSeq) {
      pointsLoading.value = false
    }
  }
}

function resetPointFilter(): void {
  pointFilter.rule_type = ''
  pointFilter.severity = ''
  pointFilter.q = ''
}

const pointDialogVisible = ref(false)
const pointSaving = ref(false)
const pointFormRef = ref<FormInstance>()
const editingPoint = ref<RulePointItem | null>(null)
const pointForm = reactive({
  code: '',
  title: '',
  rule_type: 'custom' as RuleType,
  category: '',
  severity: 'normal' as SeverityLevel,
  requires_contract_basis: false,
  contract_basis: '',
  standard: '',
  evidence_guidance: '',
  suggestion: '',
})
const pointRules: FormRules = {
  code: [{ required: true, message: '请输入要点编号', trigger: 'blur' }],
  title: [{ required: true, message: '请输入要点标题', trigger: 'blur' }],
  rule_type: [{ required: true, message: '请选择规则类型', trigger: 'change' }],
  severity: [{ required: true, message: '请选择严重程度', trigger: 'change' }],
  standard: [{ required: true, message: '请输入判定标准', trigger: 'blur' }],
  evidence_guidance: [
    {
      validator: (_r: unknown, v: string, cb: (err?: Error) => void) => {
        const text = v ?? ''
        if (Array.from(text).length > 2000 || text.length > 2000) {
          cb(new Error('取证说明最多 2000 字'))
        } else {
          cb()
        }
      },
      trigger: ['blur', 'change'],
    },
  ],
}

function openCreatePoint(): void {
  if (!isDraft.value) return
  editingPoint.value = null
  pointForm.code = ''
  pointForm.title = ''
  pointForm.rule_type = 'custom'
  pointForm.category = ''
  pointForm.severity = 'normal'
  pointForm.requires_contract_basis = false
  pointForm.contract_basis = ''
  pointForm.standard = ''
  pointForm.evidence_guidance = ''
  pointForm.suggestion = ''
  pointDialogVisible.value = true
}

function openEditPoint(p: RulePointItem): void {
  if (!isDraft.value) return
  editingPoint.value = p
  pointForm.code = p.code
  pointForm.title = p.title
  pointForm.rule_type = p.rule_type
  pointForm.category = p.category ?? ''
  pointForm.severity = p.severity
  pointForm.requires_contract_basis = p.requires_contract_basis
  pointForm.contract_basis = p.contract_basis ?? ''
  pointForm.standard = p.standard ?? ''
  pointForm.evidence_guidance = p.evidence_guidance ?? ''
  pointForm.suggestion = p.suggestion ?? ''
  pointDialogVisible.value = true
}

async function submitPoint(): Promise<void> {
  const form = pointFormRef.value
  const versionId = selectedVersionId.value
  if (!form || !versionId || !isDraft.value) return
  if (!(await form.validate().catch(() => false))) return
  const payload: UpsertPointPayload = {
    code: pointForm.code.trim(),
    title: pointForm.title.trim(),
    rule_type: pointForm.rule_type,
    category: pointForm.category.trim(),
    severity: pointForm.severity,
    requires_contract_basis: pointForm.requires_contract_basis,
    contract_basis: pointForm.contract_basis.trim(),
    standard: pointForm.standard.trim(),
    evidence_guidance: pointForm.evidence_guidance.trim(),
    suggestion: pointForm.suggestion.trim(),
  }
  pointSaving.value = true
  try {
    if (editingPoint.value) {
      await updatePoint(editingPoint.value.id, {
        ...payload,
        expected_updated_at: editingPoint.value.updated_at,
      })
      ElMessage.success('要点已更新')
    } else {
      await createVersionPoint(versionId, payload)
      ElMessage.success('要点已新增')
    }
    pointDialogVisible.value = false
    await loadPoints({ force: true })
  } catch (e) {
    ElMessage.error(errMsg(e, '保存要点失败'))
  } finally {
    pointSaving.value = false
  }
}

async function removePoint(p: RulePointItem): Promise<void> {
  if (!isDraft.value) return
  const ok = await confirmAction(`确定删除要点「${p.code} ${p.title}」吗？`, '删除要点', '删除')
  if (!ok) return
  try {
    await deletePoint(p.id)
    ElMessage.success('要点已删除')
    await loadPoints({ force: true })
  } catch (e) {
    ElMessage.error(errMsg(e, '删除要点失败'))
  }
}

async function onRulesImported(receipt: RuleImportReceipt) {
  const tag = tags.value.find((item) => item.id === receipt.tag_id)
  if (tag) tag.can_delete = false
  selectedTagId.value = receipt.tag_id
  selectedVersionId.value = receipt.version_id
  ensureTagExpanded(receipt.tag_id)
  tagKeyword.value = ''
  resetPointFilter()
  pointPage.page = 1
  ElMessage.success(`已导入 ${receipt.created} 条审核点，草稿尚未发布`)
  await loadVersions(receipt.tag_id)
}

function refreshAll(): void {
  pointsByVersionId.value = {}
  void loadMandatory()
  void loadTags()
}

onMounted(() => {
  refreshAll()
})
</script>

<template>
  <div class="page-container rules-page">
    <header class="page-header rules-header">
      <div class="page-header-left">
        <h1>规则管理</h1>
        <p class="header-meta tabular-nums">
          <span>{{ tags.length }} 个标签</span>
          <span class="meta-dot">·</span>
          <span>全局底线 {{ mandatoryPoints.length }} 条</span>
          <template v-if="globalTag && selectedTagId !== globalTag.id">
            <span class="meta-dot">·</span>
            <button type="button" class="inline-jump-btn" @click="focusGlobalTag">
              全局强制规则
            </button>
          </template>
        </p>
      </div>
      <div class="page-header-actions">
        <el-button @click="$router.push('/rules/contract-templates')">合同规则提示词模板</el-button>
        <el-button @click="$router.push('/rules/contracts')">合同规则待确认</el-button>
        <RuleImportDialog :key="ruleImportResetKey" :tags="tags" :versions="versionsByTagId" :initial-tag="selectedTagId"
          :initial-version="selectedVersionId" @saved="onRulesImported" />
        <el-button :icon="Refresh" :loading="tagsLoading || mandatoryLoading" @click="refreshAll">
          刷新
        </el-button>
        <el-button type="primary" :icon="Plus" @click="openCreateTag">新建组件标签</el-button>
      </div>
    </header>

    <!-- Master-Detail Workbench -->
    <div class="workbench">
      <!-- Left: Two-Level Folder-Style Tree (组件标签 -> 规则版本) -->
      <aside v-loading="tagsLoading && !initialLoadDone" class="surface-card tag-panel" aria-label="组件标签与规则版本目录">
        <div class="rail-header">
          <span class="rail-title">
            组件标签
            <span class="rail-count tabular-nums">{{ sortedTags.length }}</span>
          </span>
          <div class="rail-header-actions">
            <button
              type="button"
              class="tree-expand-toggle"
              :disabled="sortedTags.length === 0"
              @click="toggleExpandAllTags"
            >
              {{ allVisibleExpanded ? '全部收起' : '全部展开' }}
            </button>
            <el-button size="small" type="primary" link :icon="Plus" @click="openCreateTag">
              新建
            </el-button>
          </div>
        </div>

        <el-input
          v-model="tagKeyword"
          class="tag-search"
          size="small"
          clearable
          :prefix-icon="Search"
          placeholder="搜索标签或关键词"
        />

        <div class="tag-tree" role="tree" aria-label="组件标签与版本树">
          <div
            v-for="tag in sortedTags"
            :key="tag.id"
            role="treeitem"
            :aria-expanded="isTagExpanded(tag.id)"
            class="tag-tree-group"
          >
            <!-- Parent Folder Row: Whole-row click toggles expand/collapse -->
            <div
              role="button"
              tabindex="0"
              :aria-expanded="isTagExpanded(tag.id)"
              :title="tagTooltip(tag)"
              class="tag-tree-row"
              :class="{
                'is-selected-tag': tag.id === selectedTagId,
                'is-selected-collapsed':
                  tag.id === selectedTagId && (!isTagExpanded(tag.id) || !selectedVersionId),
                'is-open': isTagExpanded(tag.id),
                'is-disabled-tag': !tag.is_global && tag.status === 'disabled',
              }"
              @click="onTagRowClick(tag)"
              @keydown.enter.prevent="onTagRowClick(tag)"
              @keydown.space.prevent="onTagRowClick(tag)"
            >
              <el-icon class="tree-chevron" :class="{ 'is-open': isTagExpanded(tag.id) }">
                <ArrowRight />
              </el-icon>
              <el-icon
                class="tree-folder-icon"
                :class="{ 'is-open': isTagExpanded(tag.id), 'is-global': tag.is_global }"
              >
                <FolderOpened v-if="isTagExpanded(tag.id)" />
                <Folder v-else />
              </el-icon>

              <span class="tag-tree-name">{{ tag.name }}</span>

              <span v-if="tag.is_global" class="swiss-chip is-mandatory is-compact">
                <el-icon><Lock /></el-icon>
                <span>全局底线</span>
              </span>
              <span
                v-else-if="tag.status === 'disabled'"
                class="swiss-chip is-incomplete is-compact"
              >
                <el-icon><Remove /></el-icon>
                <span>已停用</span>
              </span>

              <span v-else-if="versionsByTagId[tag.id] && !versionsByTagId[tag.id]?.some(v => v.status === 'published' || v.status === 'archived')" class="swiss-chip is-missing is-compact">
                未覆盖
              </span>
              <span class="tag-ver-count mono-text tabular-nums">
                {{ (versionsByTagId[tag.id] ?? []).length }}
              </span>

              <div class="tag-row-actions" @click.stop @keydown.stop>
                <button type="button" class="quiet-action" @click.stop="openEditTag(tag)">
                  编辑
                </button>
                <button
                  v-if="!tag.is_global && (tag.can_delete || tag.status !== 'disabled')"
                  type="button"
                  class="quiet-action is-danger"
                  @click.stop="removeOrDisableTag(tag)"
                >
                  {{ tag.can_delete ? '删除' : '停用' }}
                </button>
              </div>
            </div>

            <!-- Nested Version Child List -->
            <div
              v-if="isTagExpanded(tag.id)"
              class="version-tree-children"
              role="group"
              :aria-label="`${tag.name} 规则版本列表`"
            >
              <template v-if="visibleVersionsForTag(tag).length > 0">
                <button
                  v-for="v in visibleVersionsForTag(tag)"
                  :key="v.id"
                  type="button"
                  class="version-child-row"
                  :class="{ 'is-active': selectedTagId === tag.id && selectedVersionId === v.id }"
                  :aria-current="
                    selectedTagId === tag.id && selectedVersionId === v.id ? 'true' : undefined
                  "
                  @click="onVersionChildClick(tag, v)"
                >
                  <el-icon class="ver-child-icon">
                    <EditPen v-if="v.status === 'draft'" />
                    <Document v-else />
                  </el-icon>
                  <span class="ver-child-name" :title="v.name">{{ v.name }}</span>
                  <span
                    class="ver-child-status"
                    :class="[`is-${v.status}`, { 'is-latest': v.is_latest }]"
                  >
                    {{ childVersionStatusText(v) }}
                  </span>
                </button>
              </template>
              <button
                v-else
                type="button"
                class="version-empty-action"
                @click="openCreateVersionForTag(tag)"
              >
                <el-icon><Plus /></el-icon>
                <span>新建空白草稿</span>
              </button>
            </div>
          </div>

          <div v-if="!sortedTags.length && !tagsLoading" class="empty-placeholder compact-empty">
            {{ tagKeyword ? '无匹配标签或版本' : '暂无组件标签' }}
          </div>
        </div>
      </aside>

      <!-- Right: Decluttered Breadcrumb Version Header + Rule Points Table -->
      <section
        v-loading="(tagsLoading && !initialLoadDone) || versionsLoading"
        class="surface-card workspace-panel"
      >
        <div v-if="tagsLoading && !initialLoadDone && !selectedTag" class="workspace-init-spacer" />
        <div v-else-if="!selectedTag" class="empty-placeholder">
          请选择左侧标签与版本
        </div>

        <template v-else>
          <div class="workspace-head">
            <template v-if="selectedVersion">
              <div class="workspace-top-row">
                <div class="workspace-crumb-wrap">
                  <div class="workspace-crumb">
                    <span class="crumb-tag">{{ selectedTag.name }}</span>
                    <span class="crumb-sep">/</span>
                    <h2 class="crumb-version">{{ selectedVersion.name }}</h2>
                  </div>
                  <span class="swiss-chip" :class="versionBadge(selectedVersion).cls">
                    <el-icon><component :is="versionBadge(selectedVersion).icon" /></el-icon>
                    <span>{{ versionBadge(selectedVersion).label }}</span>
                  </span>
                </div>

                <div class="workspace-actions">
                  <template v-if="selectedVersion.status === 'draft'">
                    <el-button
                      size="small"
                      type="primary"
                      :icon="Upload"
                      :disabled="versionDeleteBusy"
                      @click="publishVersion"
                    >
                      发布此版本
                    </el-button>
                    <el-button size="small" :icon="Plus" :disabled="versionDeleteBusy" @click="openCreatePoint">
                      新增要点
                    </el-button>
                    <el-button size="small" :icon="CopyDocument" :disabled="versionDeleteBusy" @click="openCloneVersion()">
                      克隆为草稿
                    </el-button>
                    <el-dropdown trigger="click" :disabled="versionDeleteBusy" @command="handleVersionCommand">
                      <el-button
                        size="small"
                        data-version-more-btn
                        :loading="versionDeleting"
                        :disabled="versionDeleteBusy"
                      >
                        更多
                        <el-icon class="el-icon--right"><ArrowDown /></el-icon>
                      </el-button>
                      <template #dropdown>
                        <el-dropdown-menu>
                          <el-dropdown-item command="rename" :icon="Edit" :disabled="versionDeleteBusy">草稿改名</el-dropdown-item>
                          <el-dropdown-item command="create" :icon="Plus" :disabled="versionDeleteBusy">
                            新建空白草稿
                          </el-dropdown-item>
                          <el-dropdown-item command="editTag" :icon="Edit" divided :disabled="versionDeleteBusy">
                            编辑当前标签
                          </el-dropdown-item>
                          <el-dropdown-item
                            v-if="selectedVersionDeleteKind === 'draft'"
                            command="delete"
                            :icon="Delete"
                            :disabled="versionDeleteBusy"
                            data-delete-rule-version="draft"
                            divided
                          >
                            删除草稿
                          </el-dropdown-item>
                        </el-dropdown-menu>
                      </template>
                    </el-dropdown>
                  </template>

                  <template v-else>
                    <el-button
                      size="small"
                      type="primary"
                      plain
                      :icon="CopyDocument"
                      :disabled="versionDeleteBusy"
                      @click="openCloneVersion()"
                    >
                      克隆为草稿
                    </el-button>
                    <el-button size="small" :icon="Plus" :disabled="versionDeleteBusy" @click="openCreateVersion">
                      新建空白草稿
                    </el-button>
                    <el-button
                      v-if="selectedVersionDeleteKind === 'disabled'"
                      size="small"
                      type="danger"
                      plain
                      :icon="Delete"
                      :loading="versionDeleting"
                      :disabled="versionDeleteBusy"
                      data-delete-rule-version="disabled"
                      @click="removeVersion"
                    >
                      删除停用版本
                    </el-button>
                    <el-dropdown trigger="click" :disabled="versionDeleteBusy" @command="handleVersionCommand">
                      <el-button size="small" data-version-more-btn :disabled="versionDeleteBusy">
                        更多
                        <el-icon class="el-icon--right"><ArrowDown /></el-icon>
                      </el-button>
                      <template #dropdown>
                        <el-dropdown-menu>
                          <el-dropdown-item
                            v-if="
                              selectedVersion.status === 'published' ||
                              selectedVersion.status === 'archived'
                            "
                            command="disable"
                            :icon="TurnOff"
                          >
                            停用此版本
                          </el-dropdown-item>
                          <el-dropdown-item command="editTag" :icon="Edit">
                            编辑当前标签
                          </el-dropdown-item>
                        </el-dropdown-menu>
                      </template>
                    </el-dropdown>
                  </template>
                </div>
              </div>

              <div class="workspace-submeta">
                <span class="mono-text tabular-nums">
                  更新于 {{ formatDateTime(selectedVersion.updated_at ?? selectedVersion.created_at) }}
                </span>
                <template v-if="selectedTag.is_global">
                  <span class="meta-dot">·</span>
                  <span>当前发布版的强制项自动生效，自定义可选项由经办人按批次勾选</span>
                </template>
                <template v-else>
                  <span class="meta-dot">·</span>
                  <span>专项按本次勾选执行，标为强制的专项也可不选</span>
                  <span v-if="selectedTag.description" class="meta-dot">·</span>
                  <span v-if="selectedTag.description">{{ selectedTag.description }}</span>
                </template>
                <template v-if="selectedTag.keywords.length">
                  <span class="meta-dot">·</span>
                  <span>关键词：{{ selectedTag.keywords.join(' / ') }}</span>
                </template>
              </div>
            </template>

            <template v-else>
              <div class="workspace-top-row">
                <div class="workspace-crumb">
                  <h2 class="crumb-version">{{ selectedTag.name }}</h2>
                </div>
                <div class="workspace-actions">
                  <el-button
                    size="small"
                    type="primary"
                    :icon="Plus"
                    @click="openCreateVersion"
                  >
                    新建空白草稿
                  </el-button>
                </div>
              </div>
              <div class="empty-placeholder compact-empty">
                暂无规则版本，发布后才会用于审核
              </div>
            </template>
          </div>

          <!-- Points Filter + Whole-Row Expandable Table -->
          <template v-if="selectedVersion">
            <div class="points-toolbar">
              <div class="points-filters">
                <el-radio-group v-model="pointFilter.rule_type" size="small">
                  <el-radio-button value="">全部</el-radio-button>
                  <el-radio-button value="mandatory">强制</el-radio-button>
                  <el-radio-button value="custom">自定义</el-radio-button>
                </el-radio-group>

                <el-select
                  v-model="pointFilter.severity"
                  size="small"
                  clearable
                  placeholder="严重程度"
                  class="severity-filter"
                >
                  <el-option
                    v-for="o in SEVERITY_OPTIONS"
                    :key="o.value"
                    :label="o.label"
                    :value="o.value"
                  />
                </el-select>

                <el-input
                  v-model="pointFilter.q"
                  size="small"
                  clearable
                  :prefix-icon="Search"
                  placeholder="搜索编号 / 标题 / 标准 / 取证说明"
                  class="keyword-filter"
                />

                <el-button
                  v-if="hasPointFilter"
                  size="small"
                  :icon="RefreshLeft"
                  @click="resetPointFilter"
                >
                  重置
                </el-button>
              </div>

              <div class="points-summary tabular-nums">
                <span>
                  共 {{ pointStats.total }} 条（强制 {{ pointStats.mandatory }} / 自定义
                  {{ pointStats.custom }}）
                </span>
                <template v-if="pointStats.withGuidance > 0">
                  <span class="meta-dot">·</span>
                  <span>含取证说明 {{ pointStats.withGuidance }} 条</span>
                </template>
                <template v-if="hasPointFilter">
                  <span class="meta-dot">·</span>
                  <span>筛选 {{ filteredPoints.length }} 条</span>
                </template>
                <template v-if="!isDraft">
                  <span class="meta-dot">·</span>
                  <span>只读快照</span>
                </template>
              </div>
            </div>

            <div
              v-loading="pointsLoading && initialLoadDone"
              class="table-scroll-wrap"
              tabindex="0"
              role="region"
              aria-label="规则要点明细列表"
            >
              <el-table
                ref="pointsTableRef"
                :data="pointPage.rows"
                size="small"
                row-key="id"
                class="points-table"
                @row-click="onPointRowClick"
              >
                <el-table-column type="expand" width="36">
                  <template #default="{ row }">
                    <div class="point-detail">
                      <div class="detail-spec-grid">
                        <div class="detail-spec-card">
                          <div class="detail-spec-head">
                            <span class="detail-spec-title">判定标准</span>
                          </div>
                          <div class="detail-content">{{ row.standard || '—' }}</div>
                        </div>

                        <div
                          class="detail-spec-card"
                          :class="{ 'has-guidance': hasEvidenceGuidance(row) }"
                        >
                          <div class="detail-spec-head">
                            <span class="detail-spec-title">取证说明</span>
                          </div>
                          <div v-if="hasEvidenceGuidance(row)" class="detail-content">
                            {{ row.evidence_guidance?.trim() }}
                          </div>
                          <div v-else class="detail-empty muted">未填写</div>
                        </div>
                      </div>

                      <div
                        v-if="row.requires_contract_basis || row.contract_basis"
                        class="point-detail-block"
                      >
                        <span class="detail-label">合同依据</span>
                        <div class="detail-content">
                          {{ row.contract_basis || '须关联合同条款' }}
                        </div>
                      </div>
                      <div v-for="source in row.contract_sources" :key="source.draft_id + source.row_id"
                        class="point-detail-block">
                        <span class="detail-label">合同来源</span>
                        <div>
                          <router-link class="source-link" :to="{ name: 'contract-rules', query: { id: source.draft_id } }">
                            {{ source.contract_name }} · 条款 #{{ source.row }}
                          </router-link>
                          <span v-if="source.locator_label"> · {{ source.locator_label }}</span>
                          <div class="detail-content">原文　{{ source.quote }}</div>
                          <div v-if="source.standard !== row.standard" class="detail-content">采纳标准　{{ source.standard }}</div>
                        </div>
                      </div>
                      <div v-if="row.suggestion" class="point-detail-block">
                        <span class="detail-label">整改建议</span>
                        <div class="detail-content">{{ row.suggestion }}</div>
                      </div>
                    </div>
                  </template>
                </el-table-column>

                <el-table-column v-if="!selectedTag?.is_global" prop="code" label="编号" width="102" show-overflow-tooltip>
                  <template #default="{ row }">
                    <span class="code-text mono-text tabular-nums">{{ row.code }}</span>
                  </template>
                </el-table-column>

                <el-table-column prop="title" label="标题" min-width="150" show-overflow-tooltip>
                  <template #default="{ row }">
                    <span class="point-title-cell">
                      <span class="point-title-text">{{ row.title }}</span>
                      <span v-if="row.contract_sources?.length" class="guidance-cue">合同转入</span>
                      <span v-else-if="hasEvidenceGuidance(row)" class="guidance-cue">含取证说明</span>
                    </span>
                  </template>
                </el-table-column>

                <el-table-column label="类型" width="64">
                  <template #default="{ row }">
                    <span :class="row.rule_type === 'mandatory' ? 'type-mandatory' : 'type-custom'">
                      {{ row.rule_type === 'mandatory' ? '强制' : '自定义' }}
                    </span>
                  </template>
                </el-table-column>

                <el-table-column v-if="!selectedTag?.is_global" label="分类" width="80" show-overflow-tooltip>
                  <template #default="{ row }">
                    <span v-if="row.category">{{ row.category }}</span>
                    <span v-else class="muted">—</span>
                  </template>
                </el-table-column>

                <el-table-column label="严重程度" width="86">
                  <template #default="{ row }">
                    <span class="swiss-chip is-compact" :class="severityBadge(row.severity).cls">
                      <el-icon><component :is="severityBadge(row.severity).icon" /></el-icon>
                      <span>{{ severityBadge(row.severity).label }}</span>
                    </span>
                  </template>
                </el-table-column>

                <el-table-column label="合同依据" width="80">
                  <template #default="{ row }">
                    <span v-if="row.requires_contract_basis" class="basis-text">需核合同</span>
                    <span v-else class="muted">—</span>
                  </template>
                </el-table-column>

                <el-table-column v-if="!isDraft && selectedTag?.is_global" prop="standard" label="判定标准" min-width="158" show-overflow-tooltip />

                <el-table-column v-if="isDraft" label="操作" width="94">
                  <template #default="{ row }">
                    <div class="row-actions" @click.stop>
                      <el-button
                        size="small"
                        link
                        type="primary"
                        @click.stop="openEditPoint(row)"
                      >
                        编辑
                      </el-button>
                      <el-button
                        size="small"
                        link
                        type="danger"
                        @click.stop="removePoint(row)"
                      >
                        删除
                      </el-button>
                    </div>
                  </template>
                </el-table-column>

                <template #empty>
                  <div class="empty-placeholder">
                    {{ points.length ? '无匹配要点' : '暂无规则要点' }}
                  </div>
                </template>
              </el-table>
            </div>
            <ListPagination v-model:page="pointPage.page" v-model:size="pointPage.size" :total="pointPage.total" />
          </template>
        </template>
      </section>
    </div>

    <!-- Create / Edit Tag Dialog -->
    <el-dialog
      v-model="tagDialogVisible"
      :title="editingTag ? '编辑组件标签' : '新建组件标签'"
      width="540px"
      destroy-on-close
    >
      <el-form
        ref="tagFormRef"
        :model="tagForm"
        :rules="tagRules"
        label-position="top"
        class="swiss-form"
      >
        <el-form-item label="组件标签名称" prop="name">
          <el-input
            v-model="tagForm.name"
            maxlength="64"
            placeholder="如：数据库运维"
          />
        </el-form-item>

        <el-form-item label="自动匹配关键词">
          <el-select
            v-model="tagForm.keywords"
            multiple
            filterable
            allow-create
            default-first-option
            :reserve-keyword="false"
            placeholder="输入关键词按回车添加"
            style="width: 100%"
          />
        </el-form-item>

        <el-form-item label="标签说明">
          <el-input
            v-model="tagForm.description"
            type="textarea"
            :rows="3"
            maxlength="500"
            show-word-limit
            placeholder="适用范围（可选）"
          />
        </el-form-item>

        <el-form-item v-if="editingTag && !editingTag.is_global" label="启用状态">
          <el-radio-group v-model="tagForm.status">
            <el-radio value="active">已启用</el-radio>
            <el-radio value="disabled">已停用</el-radio>
          </el-radio-group>
        </el-form-item>

        <div v-if="editingTag?.is_global" class="dialog-notice">
          <el-icon><Lock /></el-icon>
          <span>系统内置全局底线，不可停用或删除。</span>
        </div>
      </el-form>
      <template #footer>
        <div class="dialog-footer">
          <el-button @click="tagDialogVisible = false">取消</el-button>
          <el-button type="primary" :loading="tagSaving" @click="submitTag">保存标签</el-button>
        </div>
      </template>
    </el-dialog>

    <!-- Create / Clone / Rename Version Dialog -->
    <el-dialog
      v-model="versionDialogVisible"
      :title="versionDialogTitle"
      width="480px"
      destroy-on-close
    >
      <el-form
        ref="versionFormRef"
        :model="versionForm"
        :rules="versionRules"
        label-position="top"
        class="swiss-form"
      >
        <el-form-item label="版本名称" prop="name">
          <el-input v-model="versionForm.name" maxlength="64" placeholder="输入版本名称" />
        </el-form-item>
        <div v-if="versionDialogMode === 'clone'" class="dialog-notice">
          <el-icon><CopyDocument /></el-icon>
          <span>复制源版本要点至新草稿，不影响原版本与历史报告。</span>
        </div>
      </el-form>
      <template #footer>
        <div class="dialog-footer">
          <el-button @click="versionDialogVisible = false">取消</el-button>
          <el-button type="primary" :loading="versionSaving" @click="submitVersion">确定</el-button>
        </div>
      </template>
    </el-dialog>

    <!-- Create / Edit Rule Point Dialog -->
    <el-dialog
      v-model="pointDialogVisible"
      :title="editingPoint ? '编辑规则要点' : '新增规则要点'"
      width="680px"
      destroy-on-close
    >
      <el-form
        ref="pointFormRef"
        :model="pointForm"
        :rules="pointRules"
        label-position="top"
        class="swiss-form"
      >
        <div class="form-grid-2">
          <el-form-item label="要点编号" prop="code">
            <el-input
              v-model="pointForm.code"
              class="mono-input"
              maxlength="32"
              placeholder="如 DB-001"
            />
          </el-form-item>
          <el-form-item label="业务分类">
            <el-input
              v-model="pointForm.category"
              maxlength="64"
              placeholder="如：交付物完整性"
            />
          </el-form-item>
        </div>

        <el-form-item label="要点标题" prop="title">
          <el-input v-model="pointForm.title" :maxlength="editingPoint?.contract_sources?.length ? 255 : 128" placeholder="输入要点标题" />
        </el-form-item>

        <div class="form-grid-2">
          <el-form-item label="规则类型" prop="rule_type">
            <el-radio-group v-model="pointForm.rule_type">
              <el-radio-button value="mandatory">{{ selectedTag?.is_global ? '强制必审' : '强制标记' }}</el-radio-button>
              <el-radio-button value="custom">自定义可选</el-radio-button>
            </el-radio-group>
            <span v-if="!selectedTag?.is_global" class="muted">专项均需勾选后才执行</span>
          </el-form-item>
          <el-form-item label="严重程度" prop="severity">
            <el-select v-model="pointForm.severity" style="width: 100%">
              <el-option
                v-for="o in SEVERITY_OPTIONS"
                :key="o.value"
                :label="o.label"
                :value="o.value"
              />
            </el-select>
          </el-form-item>
        </div>

        <div class="contract-basis-box">
          <div class="contract-switch-row">
            <el-switch v-model="pointForm.requires_contract_basis" />
            <span class="contract-switch-title">要求关联合同依据</span>
          </div>
          <el-form-item label="合同依据说明（可选）" class="mb-0">
            <el-input
              v-model="pointForm.contract_basis"
              type="textarea"
              :rows="2"
              placeholder="填写合同依据提示（可选）"
            />
          </el-form-item>
        </div>

        <el-form-item label="判定标准" prop="standard">
          <el-input
            v-model="pointForm.standard"
            type="textarea"
            :rows="4"
            placeholder="填写判定标准"
          />
        </el-form-item>

        <el-form-item label="取证说明（可选）" prop="evidence_guidance">
          <el-input
            v-model="pointForm.evidence_guidance"
            type="textarea"
            :rows="4"
            maxlength="2000"
            show-word-limit
            placeholder="填写取证来源和核对方法"
          />
        </el-form-item>

        <el-form-item label="不符时整改建议（可选）" class="mb-0">
          <el-input
            v-model="pointForm.suggestion"
            type="textarea"
            :rows="2"
            placeholder="填写整改建议（可选）"
          />
        </el-form-item>
      </el-form>
      <template #footer>
        <div class="dialog-footer">
          <el-button @click="pointDialogVisible = false">取消</el-button>
          <el-button type="primary" :loading="pointSaving" @click="submitPoint">保存要点</el-button>
        </div>
      </template>
    </el-dialog>
  </div>
</template>

<style scoped>
.header-meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  margin: 4px 0 0;
  font-size: 13px;
  color: var(--text-muted);
}

.meta-dot {
  color: var(--border-strong);
}

.inline-jump-btn {
  padding: 0;
  border: none;
  background: none;
  font: inherit;
  color: var(--brand-primary);
  cursor: pointer;
}

.inline-jump-btn:hover {
  text-decoration: underline;
}

.swiss-chip.is-compact {
  padding: 1px 6px;
  font-size: 11.5px;
  line-height: 16px;
}

/* Master-Detail Workbench */
.workbench {
  display: grid;
  grid-template-columns: 300px minmax(0, 1fr);
  gap: 16px;
  align-items: start;
}

/* Left Rail: Two-Level Tag -> Version Folder Tree */
.tag-panel {
  position: sticky;
  top: 16px;
  display: flex;
  flex-direction: column;
  max-height: calc(100dvh - 120px);
  padding: 14px 14px;
}

.rail-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 10px;
}

.rail-title {
  font-size: 14px;
  font-weight: 600;
  color: var(--text-primary);
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.rail-count {
  font-size: 12px;
  font-weight: 500;
  color: var(--text-muted);
}

.rail-header-actions {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.tree-expand-toggle {
  padding: 2px 6px;
  border: 1px solid transparent;
  border-radius: 3px;
  background: transparent;
  color: var(--text-muted);
  font-size: 12px;
  line-height: 18px;
  cursor: pointer;
  -webkit-tap-highlight-color: transparent;
  transition: border-color 0.14s ease, color 0.14s ease, background-color 0.14s ease;
}

.tree-expand-toggle:focus:not(:focus-visible) {
  outline: none;
}

.tree-expand-toggle:hover:not(:disabled) {
  border-color: var(--brand-primary-border, #BAC8E8);
  color: var(--brand-primary);
  background: var(--brand-primary-soft, #EBF0FA);
}

.tree-expand-toggle:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.tag-search {
  margin-bottom: 10px;
}

.tag-tree {
  flex: 1;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.tag-tree-group {
  display: flex;
  flex-direction: column;
}

.tag-tree-row {
  display: flex;
  align-items: center;
  gap: 6px;
  min-height: 36px;
  padding: 6px 8px;
  border: 1px solid transparent;
  border-radius: 4px;
  background: transparent;
  cursor: pointer;
  user-select: none;
  -webkit-tap-highlight-color: transparent;
  transition: background-color 0.14s ease, border-color 0.14s ease;
}

.tag-tree-row:focus:not(:focus-visible) {
  outline: none;
}

.tag-tree-row:hover:not(.is-selected-collapsed) {
  background: var(--bg-subtle);
}

.tag-tree-row:focus-visible {
  outline: 2px solid var(--brand-primary);
  outline-offset: 1px;
}

.tag-tree-row.is-selected-tag .tag-tree-name {
  color: var(--brand-primary);
}

.tag-tree-row.is-selected-tag .tree-folder-icon:not(.is-global) {
  color: var(--brand-primary);
}

.tag-tree-row.is-selected-collapsed {
  background: var(--brand-primary-soft, #EBF0FA);
  border-color: var(--brand-primary-border, #BAC8E8);
}

.tag-tree-row.is-disabled-tag {
  opacity: 0.78;
}

.tree-chevron {
  flex-shrink: 0;
  font-size: 12px;
  color: var(--text-muted);
  transition: transform 0.16s cubic-bezier(0.22, 1, 0.36, 1), color 0.14s ease;
}

.tree-chevron.is-open {
  transform: rotate(90deg);
  color: var(--text-primary);
}

.tree-folder-icon {
  flex-shrink: 0;
  font-size: 15px;
  color: var(--text-secondary);
  transition: color 0.14s ease;
}

.tree-folder-icon.is-open {
  color: var(--brand-primary);
}

.tree-folder-icon.is-global {
  color: var(--status-mandatory);
}

.tag-tree-name {
  flex: 1;
  min-width: 0;
  font-size: 13.5px;
  font-weight: 600;
  color: var(--text-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.tag-ver-count {
  flex-shrink: 0;
  font-size: 11.5px;
  color: var(--text-muted);
  padding: 0 5px;
  border-radius: 3px;
  background: var(--bg-subtle);
  border: 1px solid var(--border-light);
}

.tag-tree-row.is-selected-collapsed .tag-ver-count {
  background: var(--bg-surface);
  border-color: var(--brand-primary-border, #BAC8E8);
  color: var(--brand-primary);
}

.tag-row-actions {
  display: none;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
  margin-left: 2px;
}

.tag-tree-row:hover .tag-row-actions,
.tag-tree-row:focus-within .tag-row-actions,
.tag-tree-row.is-selected-tag .tag-row-actions {
  display: inline-flex;
}

.quiet-action {
  padding: 0;
  border: none;
  background: none;
  font-size: 12px;
  color: var(--brand-primary);
  cursor: pointer;
}

.quiet-action:hover {
  text-decoration: underline;
}

.quiet-action.is-danger {
  color: var(--status-fail);
}

/* Nested Version Children with 1px Vertical Guide Line */
.version-tree-children {
  margin: 2px 0 6px 15px;
  padding-left: 10px;
  border-left: 1px solid var(--border-light);
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.version-child-row {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 6px;
  min-height: 32px;
  padding: 5px 8px;
  border: 1px solid transparent;
  border-left: 3px solid transparent;
  border-radius: 0 4px 4px 0;
  background: transparent;
  font: inherit;
  text-align: left;
  cursor: pointer;
  user-select: none;
  -webkit-tap-highlight-color: transparent;
  transition: background-color 0.14s ease, border-color 0.14s ease;
}

.version-child-row:focus:not(:focus-visible) {
  outline: none;
}

.version-child-row:not(.is-active):hover {
  background: var(--bg-subtle);
}

.version-child-row:focus-visible {
  outline: 2px solid var(--brand-primary);
  outline-offset: 1px;
}

.version-child-row.is-active {
  background: var(--brand-primary-soft, #EBF0FA);
  border-color: var(--brand-primary-border, #BAC8E8);
  border-left: 3px solid var(--brand-primary);
}

.ver-child-icon {
  flex-shrink: 0;
  font-size: 13px;
  color: var(--text-muted);
}

.version-child-row.is-active .ver-child-icon {
  color: var(--brand-primary);
}

.ver-child-name {
  flex: 1;
  min-width: 0;
  font-size: 12.5px;
  font-weight: 500;
  color: var(--text-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.version-child-row.is-active .ver-child-name {
  color: var(--text-primary);
  font-weight: 600;
}

.ver-child-status {
  flex-shrink: 0;
  font-size: 11.5px;
  color: var(--text-muted);
}

.ver-child-status.is-latest {
  color: var(--status-pass);
  font-weight: 600;
}

.ver-child-status.is-draft {
  color: var(--status-missing);
  font-weight: 600;
}

.ver-child-status.is-disabled {
  color: var(--status-fail);
}

.version-empty-action {
  width: 100%;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  min-height: 30px;
  padding: 4px 8px;
  border: 1px dashed var(--border-light);
  border-radius: 4px;
  background: transparent;
  color: var(--brand-primary);
  font-size: 12px;
  cursor: pointer;
}

.version-empty-action:hover {
  background: var(--bg-subtle);
  border-color: var(--brand-primary-border, #BAC8E8);
}

/* Right Workspace Panel */
.workspace-panel {
  padding: 16px 20px;
  min-width: 0;
}

.workspace-init-spacer {
  min-height: 260px;
}

.workspace-head {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding-bottom: 14px;
  margin-bottom: 14px;
  border-bottom: 1px solid var(--border-light);
}

.workspace-top-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px;
}

.workspace-crumb-wrap {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  min-width: 0;
}

.workspace-crumb {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 8px;
  min-width: 0;
}

.crumb-tag {
  font-size: 15px;
  font-weight: 500;
  color: var(--text-secondary);
}

.crumb-sep {
  color: var(--border-strong);
  font-size: 15px;
}

.crumb-version {
  margin: 0;
  font-size: 16px;
  font-weight: 600;
  color: var(--text-primary);
}

.workspace-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.workspace-actions .el-button + .el-button {
  margin-left: 0;
}

.workspace-submeta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  font-size: 12.5px;
  color: var(--text-muted);
}

/* Points Toolbar & Whole-Row Clickable Table */
.points-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  margin-bottom: 12px;
}

.points-filters {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.severity-filter {
  width: 140px;
}

.keyword-filter {
  width: 230px;
  max-width: 100%;
}

.points-summary {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  font-size: 12.5px;
  color: var(--text-muted);
}

.table-scroll-wrap {
  width: 100%;
  overflow-x: auto;
  border: 1px solid var(--border-light);
  border-radius: 4px;
}

.table-scroll-wrap:focus-visible {
  outline: 2px solid var(--brand-primary);
  outline-offset: 2px;
}

.points-table :deep(.el-table__body tr.el-table__row) {
  cursor: pointer;
}

.code-text {
  color: var(--text-primary);
  font-weight: 600;
}

.point-title-cell {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  max-width: 100%;
}

.point-title-text {
  color: var(--text-primary);
  font-weight: 500;
  overflow: hidden;
  text-overflow: ellipsis;
}

.guidance-cue {
  flex-shrink: 0;
  padding: 0 5px;
  font-size: 11px;
  line-height: 17px;
  color: var(--brand-primary);
  background: var(--brand-primary-soft, #EBF0FA);
  border: 1px solid var(--brand-primary-border, #BAC8E8);
  border-radius: 3px;
}

.type-mandatory {
  color: var(--text-primary);
  font-weight: 600;
  font-size: 12.5px;
}

.type-custom {
  color: var(--text-secondary);
  font-size: 12.5px;
}

.basis-text {
  color: var(--text-secondary);
  font-size: 12.5px;
}

.point-detail {
  padding: 12px 18px;
  background: var(--bg-subtle);
  border-top: 1px solid var(--border-light);
  display: flex;
  flex-direction: column;
  gap: 10px;
  cursor: default;
}

.detail-spec-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}

.detail-spec-card {
  padding: 10px 12px;
  background: var(--bg-surface);
  border: 1px solid var(--border-light);
  border-radius: 4px;
  display: flex;
  flex-direction: column;
  gap: 6px;
  min-width: 0;
}

.detail-spec-card.has-guidance {
  border-left: 3px solid var(--brand-primary);
}

.detail-spec-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.detail-spec-title {
  font-size: 12px;
  font-weight: 600;
  color: var(--text-secondary);
}

.detail-empty {
  font-size: 12.5px;
  line-height: 1.6;
}

.point-detail-block {
  display: grid;
  grid-template-columns: 80px minmax(0, 1fr);
  gap: 10px;
  font-size: 13px;
  line-height: 1.6;
}

.source-link {
  color: var(--brand-primary);
  overflow-wrap: anywhere;
}

.detail-label {
  font-size: 12px;
  font-weight: 600;
  color: var(--text-muted);
}

.detail-content {
  color: var(--text-primary);
  white-space: pre-wrap;
  word-break: break-word;
}

.row-actions .el-button + .el-button {
  margin-left: 0;
}

.row-actions {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.muted {
  color: var(--text-muted);
}

.compact-empty {
  padding: 22px 12px;
}

/* Dialog Forms */
.swiss-form :deep(.el-form-item__label) {
  font-weight: 600;
  color: var(--text-primary);
  padding-bottom: 4px;
}

.form-grid-2 {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 14px;
}

.mono-input :deep(.el-input__inner) {
  font-family: var(--font-mono, ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace);
}

.contract-basis-box {
  padding: 12px 14px;
  margin-bottom: 18px;
  background: var(--bg-subtle);
  border: 1px solid var(--border-light);
  border-radius: 4px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.contract-switch-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
}

.contract-switch-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--text-primary);
}

.contract-switch-hint {
  font-size: 12px;
  color: var(--text-muted);
}

.field-hint {
  margin-top: 4px;
  font-size: 12px;
  line-height: 1.5;
  color: var(--text-muted);
}

.mb-0 {
  margin-bottom: 0;
}

.dialog-notice {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 10px 12px;
  border-radius: 4px;
  background: var(--brand-primary-soft, #EBF0FA);
  border: 1px solid var(--brand-primary-border, #BAC8E8);
  color: var(--text-secondary);
  font-size: 12.5px;
  line-height: 1.55;
}

.dialog-notice .el-icon {
  color: var(--brand-primary);
  margin-top: 2px;
  flex-shrink: 0;
}

.dialog-footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}

@media (min-width: 1041px) and (max-width: 1350px) {
  .workbench {
    grid-template-columns: 256px minmax(0, 1fr);
  }
}

@media (max-width: 1040px) {
  .workbench {
    grid-template-columns: 1fr;
  }

  .tag-panel {
    position: static;
    max-height: 380px;
  }

  .tag-row-actions {
    display: inline-flex;
  }
}

@media (max-width: 768px) {
  .severity-filter,
  .keyword-filter {
    width: 100%;
  }

  .form-grid-2 {
    grid-template-columns: 1fr;
    gap: 0;
  }

  .detail-spec-grid {
    grid-template-columns: 1fr;
  }

  .point-detail-block {
    grid-template-columns: 1fr;
    gap: 2px;
  }
}

@media (forced-colors: active) {
  .tag-tree-row.is-selected-tag {
    outline: 1px solid ButtonText;
  }

  .version-child-row.is-active {
    outline: 2px solid Highlight;
  }

  .version-tree-children {
    border-left-color: ButtonText;
  }

  .dialog-notice,
  .detail-spec-card,
  .guidance-cue {
    border: 1px solid ButtonText;
  }
}

@media (prefers-reduced-motion: reduce) {
  .tag-tree-row,
  .tree-chevron,
  .tree-folder-icon,
  .version-child-row,
  .tree-expand-toggle {
    transition: none;
  }
}
</style>
