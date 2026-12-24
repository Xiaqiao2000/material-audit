import type { SharedEvidenceStats } from '@/api/types'

function count(value: unknown): number | null {
  return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value : null
}

// Index hits are relative to this contract inventory. Neither shared locations
// nor the number of planned full readings is a completed-point counter.
export function formatSharedEvidenceSummary(
  raw: unknown,
  options?: { compact?: boolean },
): string {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return ''
  const data = raw as SharedEvidenceStats
  const contract = count(data.contract_units)
  const reused = count(data.reused_contract_units)
  const delivery = count(data.delivery_units)
  const facts = count(data.fact_count)
  const direct = count(data.direct_points)
  const compact = options?.compact
  const parts: string[] = []
  if (contract) {
    if (reused !== null && reused <= contract) {
      parts.push(
        compact
          ? `合同索引复用 ${reused}/${contract} 片`
          : `合同原文 ${contract} 片（复用已有索引 ${reused} 片）`,
      )
    } else {
      parts.push(`合同原文 ${contract} 片`)
    }
  }
  if (delivery) parts.push(`交付原文 ${delivery} 片`)
  if (facts) parts.push(`事实线索 ${facts} 处`)
  if (direct) parts.push(`计划通读全文 ${direct} 项（非完成数）`)
  if (!parts.length) return ''
  parts.push(compact ? '共享证据，逐条判断' : '共享证据不代表审核完成或通过，各规则独立判断')
  return parts.join(' · ')
}
