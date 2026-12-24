import { type Component, computed, onBeforeUnmount, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import {
  CircleCheck,
  CircleClose,
  CirclePlus,
  Clock,
  CopyDocument,
  Document,
  EditPen,
  FolderChecked,
  InfoFilled,
  Loading,
  Refresh,
  Remove,
  Warning,
} from '@element-plus/icons-vue'
import { recommendAuditRules } from '@/api/audits'
import { ApiError, getErrorMessage as errMsg } from '@/api/http'
import { listTags, listVersionPoints } from '@/api/rules'
import type {
  AuditDetailResponse,
  ContractFileBrief,
  MatchedTagRecommendation,
  RulePointItem,
  RuleVersionItem,
  TagItem,
} from '@/api/types'
import {
  PARSE_STATUS_META,
  RECORD_ACTION_META,
  SEVERITY_META,
  TASK_STATUS_META,
  VERSION_STATUS_META,
} from '@/utils/format'
import {
  type OptionalGroup,
  loadComponentGroup,
  loadGlobalOptions,
  ruleSelections,
  usableVersions,
  validCustomIds,
} from '@/utils/optionalRules'

export interface BadgeVisual {
  label: string
  cls: string
  icon: Component
  spin?: boolean
}

export interface AuditRuleTagCard extends OptionalGroup {
  loading: boolean
  manual: boolean
  confidence?: number | null
  match_reasons?: string[]
  hint?: string
  pointSeq?: number
}

export interface UncoveredTagItem {
  tag_id: string
  tag_name: string
  confidence: number | null
  match_reasons: string[]
}

export interface RecommendedCountStats {
  material_count?: number
  contract_count?: number
  archive_count?: number
}

export interface RuleChoiceInput {
  tag_id: string
  tag_name: string
  version_id: string
  selected_custom_ids: string[]
  manual: boolean
  hint?: string
  confidence?: number | null
  match_reasons?: string[]
  match?: MatchedTagRecommendation
}

type VisualStyle = Omit<BadgeVisual, 'label'>
const NEUTRAL_STYLE: VisualStyle = { cls: 'is-neutral', icon: InfoFilled }

const PARSE_STYLES: Record<string, VisualStyle> = {
  parsed: { cls: 'is-pass', icon: CircleCheck },
  parsed_with_warning: { cls: 'is-missing', icon: Warning },
  parsing: { cls: 'is-brand', icon: Loading, spin: true },
  queued: { cls: 'is-incomplete', icon: Clock },
  raw_only: { cls: 'is-incomplete', icon: Document },
  failed: { cls: 'is-fail', icon: CircleClose },
}

const VERSION_STYLES: Record<string, VisualStyle> = {
  published: { cls: 'is-pass', icon: CircleCheck },
  archived: { cls: 'is-incomplete', icon: FolderChecked },
  draft: { cls: 'is-missing', icon: EditPen },
  disabled: { cls: 'is-fail', icon: CircleClose },
}

const TASK_STYLES: Record<string, VisualStyle> = {
  completed: { cls: 'is-pass', icon: CircleCheck },
  partial_success: { cls: 'is-missing', icon: Warning },
  running: { cls: 'is-brand', icon: Loading, spin: true },
  queued: { cls: 'is-incomplete', icon: Clock },
  failed: { cls: 'is-fail', icon: CircleClose },
  interrupted: { cls: 'is-fail', icon: CircleClose },
  cancelled: { cls: 'is-incomplete', icon: Remove },
}

const RECORD_ACTION_STYLES: Record<string, VisualStyle> = {
  created: { cls: 'is-pass', icon: CirclePlus },
  reused: { cls: 'is-incomplete', icon: CopyDocument },
  revised: { cls: 'is-brand', icon: Refresh },
  failed: { cls: 'is-fail', icon: CircleClose },
}

export const parseSingleQuery = (v: unknown) => {
  const raw = Array.isArray(v) ? v[0] : v
  return typeof raw === 'string' ? raw.trim() : ''
}

export const readApiErrorIdList = (e: ApiError, key: string) =>
  Array.isArray(e.details?.[key]) ? e.details[key].map(String).filter(Boolean) : []

export const isDeterministic4xx = (e: ApiError) =>
  e.httpStatus >= 400 && e.httpStatus < 500 && e.httpStatus !== 408 && e.httpStatus !== 429

export const isNormalParsed = (status: string | null | undefined) => status === 'parsed'
export const severityLabel = (s: string | null | undefined) => SEVERITY_META[s || '']?.label ?? (s || '一般')
export const isHighSeverity = (s: string | null | undefined) =>
  s === 'critical' || s === '致命' || s === 'major' || s === '重大'

export const formatConfidencePct = (val: number | null | undefined) =>
  val === null || val === undefined ? '—' : `${Math.round(val * (val <= 1 ? 100 : 1))}%`

export const parseStatusVisual = (s: string | null | undefined): BadgeVisual => ({
  label: PARSE_STATUS_META[s || '']?.label ?? (s || '未知'),
  ...(PARSE_STYLES[s || ''] ?? NEUTRAL_STYLE),
})

export const versionStatusVisual = (s: string | null | undefined): BadgeVisual => ({
  label: VERSION_STATUS_META[s || '']?.label ?? (s || '未知'),
  ...(VERSION_STYLES[s || ''] ?? NEUTRAL_STYLE),
})

export const simpleTaskStatusVisual = (s: string | null | undefined): BadgeVisual => ({
  label: TASK_STATUS_META[s || '']?.label ?? (s || '处理中'),
  ...(TASK_STYLES[s || ''] ?? NEUTRAL_STYLE),
})

export const recordActionVisual = (a: string | null | undefined): BadgeVisual => ({
  label: RECORD_ACTION_META[a || '']?.label ?? (a || '—'),
  ...(RECORD_ACTION_STYLES[a || ''] ?? NEUTRAL_STYLE),
})

export const selectableCardVersions = (card: OptionalGroup) => usableVersions(card.versions)
export const formatVersionOptionLabel = (v: RuleVersionItem) =>
  `${v.name} · ${VERSION_STATUS_META[v.status]?.label ?? v.status}${v.is_latest ? ' · 最新' : ''}`
export const currentCardVersionName = (card: OptionalGroup) => {
  const found = card.versions.find((v) => v.id === card.version_id)
  return found ? `${found.name}${found.is_latest ? '（最新）' : ''}` : card.version_id || '未选择'
}
export const computeAddableTags = (allTags: TagItem[], cards: ReadonlyArray<Pick<OptionalGroup, 'tag_id'>>) =>
  allTags.filter((t) => t.status === 'active' && !t.is_global && !cards.some((c) => c.tag_id === t.id))

export interface ResolveComponentGroupsOptions {
  invalidVersions?: string[]
  invalidPoints?: string[]
  skipUnavailableUnpinnedMatch?: boolean
  onDisabled?: (choice: RuleChoiceInput) => string | null
  onUnavailable?: (choice: RuleChoiceInput) => string | null
  onChanged?: (card: AuditRuleTagCard, choice: RuleChoiceInput) => string | null
}

// Parallelizes `loadComponentGroup` calls via Promise.all while preserving deterministic order.
export async function resolveComponentGroupsParallel(
  choices: RuleChoiceInput[],
  tags: TagItem[],
  options: ResolveComponentGroupsOptions = {},
): Promise<{ cards: AuditRuleTagCard[]; notices: string[] }> {
  const { invalidVersions = [], invalidPoints = [] } = options
  const settled = await Promise.all(
    choices.map(async (choice) => {
      const tag = tags.find((t) => t.id === choice.tag_id)
      if (tag?.status === 'disabled' || tag?.is_global || (!tag && !choice.match)) {
        return { kind: 'disabled' as const, choice }
      }
      const group = await loadComponentGroup(choice, invalidVersions, invalidPoints)
      if (!group) return { kind: 'unavailable' as const, choice }
      const card: AuditRuleTagCard = {
        ...group,
        loading: false,
        manual: choice.manual,
        confidence: choice.confidence ?? choice.match?.confidence ?? null,
        match_reasons: choice.match_reasons ?? choice.match?.match_reasons ?? [],
        hint: choice.hint ?? '',
      }
      return { kind: 'ok' as const, choice, card }
    }),
  )

  const cards: AuditRuleTagCard[] = []
  const notices: string[] = []
  for (const item of settled) {
    if (item.kind === 'disabled') {
      const msg = options.onDisabled?.(item.choice)
      if (msg) notices.push(msg)
    } else if (item.kind === 'unavailable') {
      if (options.skipUnavailableUnpinnedMatch && item.choice.match && !item.choice.version_id) continue
      const msg = options.onUnavailable?.(item.choice)
      if (msg) notices.push(msg)
    } else {
      const msg = options.onChanged?.(item.card, item.choice)
      if (msg) notices.push(msg)
      cards.push(item.card)
    }
  }
  return { cards, notices }
}

export async function switchRuleCardVersion(
  card: AuditRuleTagCard,
  versionId: string,
  options: {
    isStillValid: () => boolean
    infoMessage: string
    errorMessage: string
    clearVersionOnError?: boolean
    onSuccess?: (prevVersionId: string) => void
  },
): Promise<void> {
  const prev = card.version_id
  const prevName = card.version_name
  const version = card.versions.find((v) => v.id === versionId)
  if (!version || !versionId || versionId === prev) return

  const seq = (card.pointSeq ?? 0) + 1
  card.pointSeq = seq
  const hadSelection = card.selected_custom_ids.length > 0
  card.loading = true
  if (options.clearVersionOnError) {
    Object.assign(card, {
      manual: true, version_id: versionId, version_name: version.name,
      mandatory_points: [], custom_points: [], selected_custom_ids: [],
    })
  }
  try {
    const pts = await listVersionPoints(versionId)
    if (seq !== card.pointSeq || !options.isStillValid()) return
    Object.assign(card, {
      version_id: versionId,
      version_name: version.name,
      mandatory_points: [],
      custom_points: pts.filter((p) => p.rule_type === 'mandatory' || p.rule_type === 'custom'),
      selected_custom_ids: [],
      manual: true,
    })
    if (prev && prev !== versionId && hadSelection) ElMessage.info(options.infoMessage)
    options.onSuccess?.(prev)
  } catch (e) {
    if (seq !== card.pointSeq || !options.isStillValid()) return
    card.version_id = options.clearVersionOnError ? '' : prev
    card.version_name = options.clearVersionOnError ? '' : prevName
    ElMessage.error(errMsg(e, options.errorMessage))
  } finally {
    if (seq === card.pointSeq) card.loading = false
  }
}

export function applyOptionalSelectionChange(params: {
  group: OptionalGroup
  ids: string[]
  globalOptions: OptionalGroup | null
  cards: AuditRuleTagCard[]
  allowAddTag?: (tagId: string) => boolean
  defaultHint?: string
  validateIds?: boolean
}): void {
  const { group, ids, globalOptions, cards, allowAddTag, defaultHint = '', validateIds = false } = params
  const existing = globalOptions?.tag_id === group.tag_id
    ? globalOptions
    : cards.find((c) => c.tag_id === group.tag_id)
  if (existing) {
    if (!validateIds || existing.version_id === group.version_id) {
      existing.selected_custom_ids = validateIds ? validCustomIds(existing.custom_points, ids) : ids
    }
    return
  }
  if (ids.length && (!allowAddTag || allowAddTag(group.tag_id))) {
    cards.push({
      ...group, selected_custom_ids: ids, manual: true, loading: false,
      confidence: null, match_reasons: [], hint: defaultHint,
    })
  }
}

export interface UseAuditRuleSelectionOptions {
  getMaterialSelection: () => {
    hasAcceptanceMaterial: boolean
    contractIds: string[]
    acceptanceIds: string[]
    folderIds: string[]
  }
  getPendingRestore: () => AuditDetailResponse | null
  clearPendingRestore: () => void
  onSupersedesRuleChanges: (changes: string[]) => void
  onRecommendedContracts: (files: ContractFileBrief[]) => void
}

export function useAuditRuleSelection(options: UseAuditRuleSelectionOptions) {
  let recommendSeq = 0
  let recommendDebounceTimer: ReturnType<typeof setTimeout> | null = null

  const recommending = ref(false)
  const hasRecommended = ref(false)
  const recommendError = ref('')
  const recommendedCounts = ref<RecommendedCountStats | null>(null)
  const globalPoints = ref<RulePointItem[]>([])
  const globalOptions = ref<OptionalGroup | null>(null)
  const ruleChanges = ref<string[]>([])
  const rulesOpen = ref(false)
  const showGlobalList = ref(false)
  const tagCards = ref<AuditRuleTagCard[]>([])
  const matchedComponents = ref<UncoveredTagItem[]>([])
  const allTags = ref<TagItem[]>([])
  const addingTag = ref(false)
  const conflictVersionIds = ref<string[]>([])
  const conflictPointIds = ref<string[]>([])
  const conflictMessage = ref('')
  const ackUncoveredTags = ref(false)

  const uncoveredTags = computed(() =>
    matchedComponents.value.filter((t) => !tagCards.value.some((c) => c.tag_id === t.tag_id && c.version_id)),
  )
  watch(() => uncoveredTags.value.map((t) => t.tag_id).sort().join(','), () => { ackUncoveredTags.value = false })

  const addableTags = computed(() => computeAddableTags(allTags.value, tagCards.value))
  const optionalGroups = computed<OptionalGroup[]>(() =>
    globalOptions.value ? [globalOptions.value, ...tagCards.value] : tagCards.value,
  )
  const selections = computed(() => ruleSelections(tagCards.value, globalOptions.value))
  const totalCustomPoints = computed(() => optionalGroups.value.reduce((n, c) => n + c.selected_custom_ids.length, 0))
  const availableCustomCount = computed(() => optionalGroups.value.reduce((n, c) => n + c.custom_points.length, 0))
  const totalSelectedPoints = computed(() => globalPoints.value.length + totalCustomPoints.value)
  const hasAuthoritativeCounts = computed(
    () =>
      hasRecommended.value && !recommending.value && recommendedCounts.value !== null &&
      (typeof recommendedCounts.value.material_count === 'number' ||
        typeof recommendedCounts.value.contract_count === 'number'),
  )
  const resolvedMaterialCount = computed<number | null>(() =>
    hasAuthoritativeCounts.value && typeof recommendedCounts.value?.material_count === 'number'
      ? recommendedCounts.value.material_count : null,
  )

  const clearConflicts = () => {
    conflictVersionIds.value = []
    conflictPointIds.value = []
    conflictMessage.value = ''
  }
  const isCardConflicted = (card: AuditRuleTagCard) =>
    conflictVersionIds.value.includes(card.version_id) ||
    card.selected_custom_ids.some((id) => conflictPointIds.value.includes(id))
  const isPointConflicted = (p: RulePointItem) => conflictPointIds.value.includes(p.id)
  const hasRuleConflict = computed(() =>
    Boolean(conflictMessage.value) &&
    (globalPoints.value.some(isPointConflicted) ||
      optionalGroups.value.some(
        (c) => conflictVersionIds.value.includes(c.version_id) ||
          c.selected_custom_ids.some((id) => conflictPointIds.value.includes(id)),
      )),
  )

  const changeOptions = (group: OptionalGroup, ids: string[]) =>
    applyOptionalSelectionChange({ group, ids, globalOptions: globalOptions.value, cards: tagCards.value })

  function previousChoices(detail: AuditDetailResponse | null) {
    if (!detail) {
      return [...(globalOptions.value ? [{ ...globalOptions.value, manual: true }] : []), ...tagCards.value]
    }
    const out: Array<{ tag_id: string; tag_name: string; version_id: string; selected_custom_ids: string[]; manual: boolean }> = []
    for (const v of detail.rule_versions ?? []) {
      const tagId = v.tag_id
      if (!tagId || out.some((c) => c.tag_id === tagId)) continue
      const versionId = v.version_id || v.id || ''
      const tag = allTags.value.find((t) => t.id === tagId)
      out.push({
        tag_id: tagId,
        tag_name: v.tag_name || tag?.name || '原报告专项',
        version_id: versionId,
        selected_custom_ids: (detail.points ?? [])
          .filter((p) => p.version_id === versionId && (!tag?.is_global || p.rule_type === 'custom'))
          .map((p) => p.id),
        manual: true,
      })
    }
    return out
  }

  async function runRecommend(): Promise<void> {
    if (recommendDebounceTimer !== null) {
      clearTimeout(recommendDebounceTimer)
      recommendDebounceTimer = null
    }
    const sel = options.getMaterialSelection()
    if (!sel.hasAcceptanceMaterial) {
      recommending.value = false
      hasRecommended.value = false
      recommendError.value = ''
      recommendedCounts.value = null
      return
    }
    const seq = ++recommendSeq
    recommending.value = true
    recommendError.value = ''
    try {
      const [res, tags] = await Promise.all([
        recommendAuditRules({
          contract_material_ids: sel.contractIds,
          material_ids: sel.acceptanceIds,
          folder_ids: sel.folderIds.length ? sel.folderIds : undefined,
        }),
        listTags(),
      ])
      if (seq !== recommendSeq) return
      allTags.value = tags
      const original = options.getPendingRestore()
      const previous = previousChoices(original)
      const globalId = tags.find((t) => t.is_global)?.id
      const oldGlobal = previous.find((c) => c.tag_id === globalId)
      const baseline = res.global_mandatory_points ?? []
      const changes: string[] = original?.mode === 'retry' && !original.combined
        ? ['仅带入这份重跑报告中可见的自选项，请核对其他需要的规则。'] : []
      const keepGlobal = oldGlobal?.version_id === baseline[0]?.version_id ? oldGlobal?.selected_custom_ids : []

      const matched = new Map((res.matched_tags ?? []).map((t) => [t.tag_id, t]))
      const retained = previous.filter((c) => c.tag_id !== globalId && (c.manual || c.selected_custom_ids.length))
      const matchedList: UncoveredTagItem[] = []
      const choices: RuleChoiceInput[] = Array.from(new Set([...matched.keys(), ...retained.map((c) => c.tag_id)])).map((tagId) => {
        const match = matched.get(tagId)
        const prev = previous.find((c) => c.tag_id === tagId)
        const name = match?.tag_name || tags.find((t) => t.id === tagId)?.name || prev?.tag_name || '原专项'
        if (match) matchedList.push({ tag_id: tagId, tag_name: name, confidence: match.confidence ?? null, match_reasons: match.match_reasons ?? [] })
        const pinned = prev && (prev.manual || prev.selected_custom_ids.length)
        return {
          tag_id: tagId, tag_name: name, match,
          version_id: pinned ? prev.version_id : '',
          selected_custom_ids: prev?.selected_custom_ids ?? [],
          manual: !match || Boolean(prev?.manual),
          confidence: match?.confidence ?? null,
          match_reasons: match?.match_reasons ?? [],
        }
      })

      const [globalOpt, resolvedComponents] = await Promise.all([
        loadGlobalOptions(tags, baseline, keepGlobal),
        resolveComponentGroupsParallel(choices, tags, {
          onDisabled: (c) => `「${c.tag_name}」已停用或不可用，本次未带入。`,
          onUnavailable: (c) => (previous.some((p) => p.tag_id === c.tag_id) ? `「${c.tag_name}」原版本已不可用，本次未带入。` : null),
          onChanged: (card, c) => {
            const prev = previous.find((p) => p.tag_id === c.tag_id)
            return prev && (prev.version_id !== card.version_id || card.selected_custom_ids.length !== prev.selected_custom_ids.length)
              ? `「${c.tag_name}」版本或自选项已变更，未带入失效项，请核对「${card.version_name}」。` : null
          },
        }),
      ])
      if (seq !== recommendSeq) return
      if (oldGlobal && (oldGlobal.version_id !== globalOpt?.version_id || oldGlobal.selected_custom_ids.length !== globalOpt?.selected_custom_ids.length)) {
        changes.push('通用规则已更新，已装载当前必审，请重新核对自选项。')
      }
      changes.push(...resolvedComponents.notices)

      options.onRecommendedContracts(res.contract_files ?? [])
      globalPoints.value = baseline
      globalOptions.value = globalOpt
      recommendedCounts.value = { material_count: res.material_count, contract_count: res.contract_count, archive_count: res.archive_count }
      tagCards.value = resolvedComponents.cards
      matchedComponents.value = matchedList
      if (original) {
        options.onSupersedesRuleChanges(changes)
        options.clearPendingRestore()
        ruleChanges.value = []
      } else {
        ruleChanges.value = changes
      }
      showGlobalList.value = false
      clearConflicts()
      hasRecommended.value = true
      recommendError.value = ''
    } catch (e) {
      if (seq !== recommendSeq) return
      hasRecommended.value = false
      recommendError.value = errMsg(e, '规则自动匹配失败')
      ElMessage.error(recommendError.value)
    } finally {
      if (seq === recommendSeq) recommending.value = false
    }
  }

  function scheduleAutoRecommend(delayMs = 220): void {
    if (recommendDebounceTimer !== null) { clearTimeout(recommendDebounceTimer); recommendDebounceTimer = null }
    if (!options.getMaterialSelection().hasAcceptanceMaterial) {
      recommending.value = false; hasRecommended.value = false; recommendError.value = ''
      recommendedCounts.value = null; tagCards.value = []; globalPoints.value = []
      globalOptions.value = null; ruleChanges.value = []; matchedComponents.value = []; ackUncoveredTags.value = false
      return
    }
    recommending.value = true
    recommendError.value = ''
    if (delayMs <= 0) { void runRecommend(); return }
    recommendDebounceTimer = setTimeout(() => { recommendDebounceTimer = null; void runRecommend() }, delayMs)
  }

  function invalidateSelectionState(): void {
    recommendSeq++
    rulesOpen.value = false; ackUncoveredTags.value = false; hasRecommended.value = false
    recommendError.value = ''; recommendedCounts.value = null
    clearConflicts()
  }

  function onVersionChange(card: AuditRuleTagCard, versionId: string): void {
    const batch = recommendSeq
    void switchRuleCardVersion(card, versionId, {
      isStillValid: () => batch === recommendSeq,
      infoMessage: '已切换版本，请重新勾选该组自选规则。其他组选择已保留。',
      errorMessage: '加载规则版本审核点失败',
      onSuccess: (prev) => { conflictVersionIds.value = conflictVersionIds.value.filter((id) => id !== prev) },
    })
  }

  async function addTagCard(tagId: string): Promise<void> {
    if (!tagId || addingTag.value || recommending.value) return
    const seq = recommendSeq
    const tag = addableTags.value.find((t) => t.id === tagId)
    if (!tag) return
    addingTag.value = true
    try {
      const group = await loadComponentGroup({ tag_id: tagId, tag_name: tag.name, version_id: '', selected_custom_ids: [] })
      if (seq !== recommendSeq || tagCards.value.some((c) => c.tag_id === tagId)) return
      if (!group) { ElMessage.warning('该标签暂无可用的规则版本'); return }
      tagCards.value.push({ ...group, confidence: null, match_reasons: [], loading: false, manual: true })
    } catch (e) {
      ElMessage.error(errMsg(e, '添加组件标签规则失败'))
    } finally {
      addingTag.value = false
    }
  }

  const removeTagCard = (tagId: string) => { tagCards.value = tagCards.value.filter((c) => c.tag_id !== tagId) }

  function applyConflictError(vIds: string[], pIds: string[], message: string): void {
    conflictVersionIds.value = vIds
    conflictPointIds.value = pIds
    conflictMessage.value = message || '所选规则版本或审核点已失效'
    if (globalPoints.value.some((p) => pIds.includes(p.id))) showGlobalList.value = true
  }

  onBeforeUnmount(() => {
    recommendSeq++
    if (recommendDebounceTimer !== null) { clearTimeout(recommendDebounceTimer); recommendDebounceTimer = null }
  })

  return {
    recommending, hasRecommended, recommendError, recommendedCounts, globalPoints, globalOptions,
    ruleChanges, rulesOpen, showGlobalList, tagCards, uncoveredTags, ackUncoveredTags, allTags,
    addingTag, conflictVersionIds, conflictPointIds, conflictMessage, addableTags, optionalGroups,
    selections, totalCustomPoints, availableCustomCount, totalSelectedPoints, hasAuthoritativeCounts,
    resolvedMaterialCount, hasRuleConflict, isCardConflicted, changeOptions, runRecommend,
    scheduleAutoRecommend, invalidateSelectionState, onVersionChange, addTagCard, removeTagCard,
    applyConflictError,
  }
}
