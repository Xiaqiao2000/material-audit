import { onBeforeUnmount, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { getErrorMessage } from '@/api/http'
import { getMaterial, reparseMaterial } from '@/api/materials'
import { getRecordDetail } from '@/api/records'
import type { ContractFileBrief, FolderItem, MaterialItem } from '@/api/types'
import { isArchiveFilename, isTerminalTaskStatus } from '@/utils/format'
import { retryableProgressError } from '@/utils/parseProgress'
import { startPoller } from '@/utils/polling'
import {
  type ContractReadabilitySummary,
  type ReadabilityLikeItem,
  type ReparseZeroDiagnosis,
  formatContractPartialWarning,
  formatContractUnreadableWarning,
  formatReparseStillZeroDiagnosis,
  resolveMaterialReadability,
} from '@/utils/readability'

export interface UseContractReparseOptions {
  getContract: (materialId: string) => ContractFileBrief | undefined
  onMaterialRefreshed: (updated: MaterialItem) => void
  onAfterReparse?: () => Promise<void> | void
}

export interface EffectiveContractEntry extends ContractFileBrief {
  size?: number
  manual: boolean
  rawMaterial?: MaterialItem
}

export interface ContractInlineWarning {
  tone: 'danger' | 'warning' | 'processing' | 'none'
  text: string
  reasonText: string
}

export function mergeEffectiveContracts(
  manualContracts: MaterialItem[],
  recommendedContracts: ContractFileBrief[],
  deliveryIds: Iterable<string>,
  includeRecommended = true,
): EffectiveContractEntry[] {
  const recMap = new Map(recommendedContracts.filter((rc) => rc.id).map((rc) => [rc.id, rc]))
  const deliverySet = new Set(deliveryIds)
  const seen = new Set<string>()
  const out: EffectiveContractEntry[] = []

  for (const m of manualContracts) {
    seen.add(m.id)
    const rc = recMap.get(m.id)
    out.push({
      id: m.id,
      name: m.name,
      purpose: m.purpose,
      folder_id: m.folder_id,
      archive_name: m.archive_name,
      archive_path: m.archive_path,
      parse_status: m.parse_status,
      parse_version_id: m.parse_version_id,
      pages: m.pages ?? rc?.pages ?? null,
      char_count: m.char_count ?? rc?.char_count ?? null,
      warnings: m.warnings ?? rc?.warnings,
      checkbox_state: m.checkbox_state ?? rc?.checkbox_state,
      checkbox_review: m.checkbox_review ?? rc?.checkbox_review,
      readability: m.readability ?? rc?.readability ?? null,
      size: m.size,
      manual: true,
      rawMaterial: m,
    })
  }
  if (includeRecommended) {
    for (const rc of recommendedContracts) {
      if (!rc.id || seen.has(rc.id) || deliverySet.has(rc.id)) continue
      seen.add(rc.id)
      out.push({ ...rc, manual: false })
    }
  }
  return out
}

export function applyMaterialToContractBriefs(
  list: ContractFileBrief[],
  updated: MaterialItem,
): ContractFileBrief[] {
  return list.map((c) =>
    c.id !== updated.id
      ? c
      : {
          ...c,
          name: updated.name,
          purpose: updated.purpose,
          folder_id: updated.folder_id,
          archive_name: updated.archive_name,
          archive_path: updated.archive_path,
          parse_status: updated.parse_status,
          parse_version_id: updated.parse_version_id,
          pages: updated.pages,
          char_count: updated.char_count,
          warnings: updated.warnings,
          readability: updated.readability,
          checkbox_state: updated.checkbox_state,
          checkbox_review: updated.checkbox_review,
        },
  )
}

export function buildContractInlineWarning<T extends ReadabilityLikeItem>(
  entry: ReadabilityLikeItem,
  summary: ContractReadabilitySummary<T>,
  reparsing: boolean,
): ContractInlineWarning {
  const resolved = resolveMaterialReadability(entry)
  if (resolved.state === 'processing' || reparsing) {
    return { tone: 'processing', text: resolved.summaryText, reasonText: '' }
  }
  if (resolved.state === 'unreadable') {
    const text = summary.someUnreadableSomeReadable
      ? `该份合同${resolved.pages ? `（${resolved.pages} 页）` : ''}未取得可读正文，该份合同依据受限`
      : formatContractUnreadableWarning(resolved)
    return {
      tone: 'danger',
      text,
      reasonText: resolved.explicitReason ? `识读失败原因：${resolved.explicitReason}` : '',
    }
  }
  if (resolved.state === 'partial') {
    if (resolved.selectionHint) {
      return { tone: resolved.explicitReason ? 'warning' : 'none', text: resolved.explicitReason, reasonText: '' }
    }
    return {
      tone: 'warning',
      text: formatContractPartialWarning(resolved),
      reasonText: resolved.explicitReason ? `识读提示：${resolved.explicitReason}` : '',
    }
  }
  return { tone: 'none', text: '', reasonText: '' }
}

export function formatContractInlineNote<T extends ReadabilityLikeItem>(
  entry: ReadabilityLikeItem,
  summary: ContractReadabilitySummary<T>,
  reparsing: boolean,
): string {
  const w = buildContractInlineWarning(entry, summary, reparsing)
  if (w.tone === 'none' || !w.text) return ''
  const rawReason = resolveMaterialReadability(entry).explicitReason
  return w.reasonText && rawReason ? `${w.text}（${rawReason}）` : w.text
}

export function extractBatchProjectHint(
  items: Array<{ archive_name?: string | null; name: string; archive_path?: string | null; folder_id?: string | null }>,
  folders: FolderItem[],
  folderIds: string[] = [],
): string {
  const folderNameById = (id?: string | null) =>
    id ? folders.find((x) => x.id === id)?.name?.trim() || '' : ''
  for (const fid of folderIds) {
    const name = folderNameById(fid)
    if (name) return name
  }
  for (const m of items) {
    if (m.archive_name?.trim()) return m.archive_name.trim()
    if (isArchiveFilename(m.name)) return m.name.trim()
  }
  for (const m of items) {
    const ap = (m.archive_path ?? '').trim().replace(/^\/+/, '')
    if (ap.includes('/')) {
      const topDir = ap.split('/')[0]?.trim()
      if (topDir) return topDir
    }
  }
  for (const m of items) {
    const name = folderNameById(m.folder_id)
    if (name) return name
  }
  return ''
}

export function useContractReparse(options: UseContractReparseOptions) {
  const reparsingContractIds = ref<Set<string>>(new Set())
  const contractReparseDiagnoses = reactive<Record<string, ReparseZeroDiagnosis>>({})
  const pollerStops = new Map<string, () => void>()
  const materialEpochs = new Map<string, number>()
  let alive = true
  let epochSeq = 0

  const isReparsingContract = (id: string) => reparsingContractIds.value.has(id)
  const clearContractDiagnosis = (id: string) => { delete contractReparseDiagnoses[id] }
  const isCurrent = (id: string, epoch: number) => alive && materialEpochs.get(id) === epoch
  const setReparsing = (id: string, active: boolean) => {
    const next = new Set(reparsingContractIds.value)
    if (active) next.add(id)
    else next.delete(id)
    reparsingContractIds.value = next
  }

  function recordFailure(id: string, target: ReadabilityLikeItem | undefined, err: unknown, fallback: string) {
    const msg = getErrorMessage(err, fallback)
    contractReparseDiagnoses[id] = formatReparseStillZeroDiagnosis(target, msg)
    ElMessage.error(msg)
  }

  async function reparseContract(materialId: string): Promise<void> {
    if (!alive || !materialId || isReparsingContract(materialId)) return
    const existing = options.getContract(materialId)
    const epoch = ++epochSeq
    materialEpochs.set(materialId, epoch)
    setReparsing(materialId, true)
    delete contractReparseDiagnoses[materialId]

    try {
      const { operation_id } = await reparseMaterial(materialId)
      if (!isCurrent(materialId, epoch)) return
      pollerStops.get(materialId)?.()

      const stop = startPoller({
        intervalMs: 1200,
        onTick: async () => {
          let op
          try {
            op = await getRecordDetail(operation_id)
          } catch (err) {
            if (!isCurrent(materialId, epoch)) return false
            if (retryableProgressError(err)) return 4000
            throw err
          }
          if (!isCurrent(materialId, epoch)) return false
          if (!isTerminalTaskStatus(op.status)) return 1200

          let updated: MaterialItem
          try {
            updated = await getMaterial(materialId)
          } catch (err) {
            if (!isCurrent(materialId, epoch)) return false
            if (retryableProgressError(err)) return 4000
            pollerStops.delete(materialId)
            recordFailure(materialId, existing, err, '刷新合同识读结果失败')
            setReparsing(materialId, false)
            return false
          }

          pollerStops.delete(materialId)
          if (!isCurrent(materialId, epoch)) return false
          try {
            options.onMaterialRefreshed(updated)
            const resolved = resolveMaterialReadability(updated)
            const opFailed = ['failed', 'cancelled', 'interrupted'].includes(op.status)
            if (opFailed || resolved.state === 'unreadable' || updated.parse_status === 'failed') {
              const diag = formatReparseStillZeroDiagnosis(updated, op.error_message)
              contractReparseDiagnoses[materialId] = diag
              ElMessage.warning(`${diag.title}：${diag.reason}`)
            } else if (resolved.state === 'partial') {
              delete contractReparseDiagnoses[materialId]
              ElMessage.warning(formatContractPartialWarning(resolved))
            } else {
              delete contractReparseDiagnoses[materialId]
              ElMessage.success(`《${updated.name}》识读完成（${resolved.summaryText}）`)
            }
            if (isCurrent(materialId, epoch)) await options.onAfterReparse?.()
          } finally {
            if (isCurrent(materialId, epoch)) setReparsing(materialId, false)
          }
          return false
        },
        onError: (err) => {
          pollerStops.delete(materialId)
          if (!isCurrent(materialId, epoch)) return
          setReparsing(materialId, false)
          recordFailure(materialId, existing, err, '查询合同识读进度失败')
        },
      })
      pollerStops.set(materialId, stop)
    } catch (e) {
      if (!isCurrent(materialId, epoch)) return
      setReparsing(materialId, false)
      recordFailure(materialId, existing, e, '发起合同识读失败')
    }
  }

  onBeforeUnmount(() => {
    alive = false
    for (const stop of pollerStops.values()) stop()
    pollerStops.clear()
  })

  return {
    reparsingContractIds,
    contractReparseDiagnoses,
    isReparsingContract,
    clearContractDiagnosis,
    reparseContract,
  }
}
