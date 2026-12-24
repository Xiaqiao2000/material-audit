import type {
  AuditDetailResponse,
  AuditPointRunPhase,
  AuditPointRunState,
  AuditProgressResponse,
  AuditResultItem,
} from '@/api/types'
import {
  resolveReportSynthesisSteps,
  type NormalizedSynthesisSteps,
  type SynthesisStepFields,
} from '@/utils/synthesisSteps'

const VALID_POINT_RUN_PHASES = new Set<AuditPointRunPhase>([
  'queued',
  'checking',
  'synthesizing',
  'completed',
  'failed',
])

export function isAuditPointRunPhase(value: unknown): value is AuditPointRunPhase {
  return typeof value === 'string' && VALID_POINT_RUN_PHASES.has(value as AuditPointRunPhase)
}

export function normalizeResultsVersion(value: unknown): number | null {
  if (typeof value !== 'number' || !Number.isInteger(value) || value < 0) return null
  return value
}

export function normalizeNonNegativeInt(value: unknown): number | null {
  if (typeof value !== 'number' || !Number.isInteger(value) || value < 0) return null
  return value
}

/**
 * Decide whether a live `/progress` payload signals newer persisted results
 * than what the report view has currently rendered.
 *
 * - Legacy responses without `results_version` return `false` (no extra fetches).
 * - If the initial detail had no `results_version`, any positive version triggers a sync.
 * - If a previous silent refresh failed, the caller must NOT advance `displayedVersion`,
 *   so the next poll still satisfies `incomingVersion > displayedVersion` and retries.
 */
export function shouldRefreshLiveDetail(
  displayedVersion: number | null,
  incomingVersion: number | null,
): boolean {
  if (incomingVersion === null) return false
  if (displayedVersion === null) return incomingVersion > 0
  return incomingVersion > displayedVersion
}

export interface LiveDetailApplyCheck {
  expectedAuditId: string
  expectedView: string
  expectedEpoch: number
  currentAuditId: string
  currentView: string
  currentEpoch: number
  displayedVersion: number | null
  responseAuditId?: string
  responseVersion: number | null
  forceTerminal?: boolean
}

/**
 * Guard against stale, out-of-order, or cross-route detail responses during live
 * incremental refreshes.
 */
export function shouldApplyLiveDetailResponse(ctx: LiveDetailApplyCheck): boolean {
  if (
    ctx.expectedEpoch !== ctx.currentEpoch ||
    ctx.expectedAuditId !== ctx.currentAuditId ||
    ctx.expectedView !== ctx.currentView
  ) {
    return false
  }
  if (ctx.responseAuditId && ctx.responseAuditId !== ctx.currentAuditId) {
    return false
  }
  if (ctx.forceTerminal) {
    return true
  }
  if (ctx.displayedVersion !== null) {
    if (ctx.responseVersion === null) return false
    if (ctx.responseVersion <= ctx.displayedVersion) return false
  }
  return true
}

export interface ResolvePointRunStatesOptions {
  progressVersion?: number | null
  detailVersion?: number | null
}

/**
 * Merge frozen-order `point_states` arrays from live `/progress` and `/audits/{id}` detail.
 *
 * When `/progress` carries a newer `results_version` than the currently displayed `detail`
 * (e.g. a silent detail refresh is still in-flight or failed), we do NOT prematurely mark
 * a point as `'completed'` from `/progress` alone so old detail results are never mistaken
 * for newly settled results. Active phases (`checking` / `synthesizing` / `queued` / `failed`)
 * still update smoothly when detail has not settled that point.
 */
export function resolvePointRunStates(
  progressStates?: ReadonlyArray<AuditPointRunState> | null,
  detailStates?: ReadonlyArray<AuditPointRunState> | null,
  options?: ResolvePointRunStatesOptions,
): Map<string, AuditPointRunPhase> {
  const map = new Map<string, AuditPointRunPhase>()
  for (const item of detailStates ?? []) {
    if (!item || typeof item !== 'object') continue
    const pid = typeof item.point_id === 'string' ? item.point_id.trim() : ''
    if (pid && isAuditPointRunPhase(item.state)) {
      map.set(pid, item.state)
    }
  }

  const pVer = normalizeResultsVersion(options?.progressVersion)
  const dVer = normalizeResultsVersion(options?.detailVersion)
  const progressAhead = pVer !== null && dVer !== null && pVer > dVer
  const progressBehind = pVer !== null && dVer !== null && pVer < dVer
  if (progressBehind) return map

  for (const item of progressStates ?? []) {
    if (!item || typeof item !== 'object') continue
    const pid = typeof item.point_id === 'string' ? item.point_id.trim() : ''
    if (!pid || !isAuditPointRunPhase(item.state)) continue
    if (progressAhead && item.state === 'completed' && map.get(pid) !== 'completed') {
      continue
    }
    map.set(pid, item.state)
  }
  return map
}

export interface LiveStageSummary {
  doneCount: number
  totalCount: number
  remainingPoints: number
  pendingTables: number
  hasStageResults: boolean
  isCombinedRerunScope: boolean
  synthesisSteps?: NormalizedSynthesisSteps
}

function validPointStates(
  list?: ReadonlyArray<AuditPointRunState> | null,
): AuditPointRunState[] {
  const out: AuditPointRunState[] = []
  for (const item of list ?? []) {
    if (!item || typeof item !== 'object') continue
    const pid = typeof item.point_id === 'string' ? item.point_id.trim() : ''
    if (pid && isAuditPointRunPhase(item.state)) {
      out.push({ point_id: pid, state: item.state })
    }
  }
  return out
}

/**
 * Compute conservative live progress counts strictly consistent with the currently
 * displayed `detail` version:
 *
 * - When the current `detail` provides `point_states`, `doneCount` is strictly the
 *   number of entries with `state === 'completed'` (avoiding over-counting rows that
 *   have `verdict: 'doubt'` together with `synthesis_incomplete: true`).
 * - When `detail.point_states` is absent (older payloads), fallback excludes both
 *   `verdict === 'incomplete'` and `synthesis_incomplete === true`.
 * - When `/progress` is on a different `results_version` than `detail` (e.g. detail
 *   refresh failed), `remaining_points` and `pending_tables` stay pinned to `detail`
 *   so old results are never mixed with newer progress counters.
 * - In `combined` view, `detail.point_states` covers only the current rerun points
 *   (inherited snapshot rules are excluded from the active run count).
 */
export function summarizeLiveProgress(params: {
  totalPoints: number
  results?: ReadonlyArray<Pick<AuditResultItem, 'point_id' | 'verdict' | 'synthesis_incomplete'>> | null
  progress?: (Pick<AuditProgressResponse, 'results_version' | 'remaining_points' | 'pending_tables'> & SynthesisStepFields) | null
  detail?: (Pick<AuditDetailResponse, 'results_version' | 'point_states' | 'remaining_points' | 'pending_tables' | 'combined'> &
    Pick<AuditDetailResponse, 'synthesis_steps_done' | 'synthesis_steps_total' | 'synthesis_planned_points' | 'coverage'>) | null
}): LiveStageSummary {
  const pVer = normalizeResultsVersion(params.progress?.results_version)
  const dVer = normalizeResultsVersion(params.detail?.results_version)
  const versionsAligned = pVer === null || dVer === null || pVer === dVer

  const detailStates = validPointStates(params.detail?.point_states)
  const isCombinedRerunScope = Boolean(params.detail?.combined && detailStates.length > 0)

  let doneCount: number
  let totalCount: number
  if (detailStates.length > 0) {
    doneCount = detailStates.filter((s) => s.state === 'completed').length
    totalCount = isCombinedRerunScope
      ? detailStates.length
      : Math.max(normalizeNonNegativeInt(params.totalPoints) ?? 0, detailStates.length)
  } else {
    doneCount = (params.results ?? []).filter(
      (r) => Boolean(r?.verdict) && r.verdict !== 'incomplete' && r.synthesis_incomplete !== true,
    ).length
    totalCount = Math.max(normalizeNonNegativeInt(params.totalPoints) ?? 0, doneCount)
  }

  const explicitRemaining = versionsAligned
    ? (normalizeNonNegativeInt(params.progress?.remaining_points) ??
        normalizeNonNegativeInt(params.detail?.remaining_points))
    : normalizeNonNegativeInt(params.detail?.remaining_points)
  const remainingPoints =
    explicitRemaining !== null ? explicitRemaining : Math.max(0, totalCount - doneCount)

  const pendingTables =
    (versionsAligned
      ? (normalizeNonNegativeInt(params.progress?.pending_tables) ??
          normalizeNonNegativeInt(params.detail?.pending_tables))
      : normalizeNonNegativeInt(params.detail?.pending_tables)) ?? 0

  const synthesisSteps = resolveReportSynthesisSteps(params.detail, params.progress)

  return {
    doneCount,
    totalCount,
    remainingPoints,
    pendingTables,
    hasStageResults: doneCount > 0,
    isCombinedRerunScope,
    ...(synthesisSteps.hasAny ? { synthesisSteps } : {}),
  }
}
