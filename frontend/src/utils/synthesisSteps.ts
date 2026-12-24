import type { AuditDetailResponse, PointReviewProgress } from '@/api/types'

export interface SynthesisStepFields {
  synthesis_steps_done?: number | null
  synthesis_steps_total?: number | null
  synthesis_planned_points?: number | null
}

export interface NormalizedSynthesisSteps {
  done: number | null
  total: number | null
  plannedPoints: number | null
  hasSteps: boolean
  hasAny: boolean
}

function nonNegInt(value: unknown): number | null {
  if (typeof value !== 'number' || !Number.isInteger(value) || value < 0) return null
  return value
}

/**
 * Normalize optional layered synthesis step counters from progress, detail top-level,
 * or `coverage.rule_review`. Returns `hasAny: false` for legacy payloads without new fields.
 */
export function resolveSynthesisSteps(
  primary?: SynthesisStepFields | PointReviewProgress | null,
  fallback?: SynthesisStepFields | PointReviewProgress | null,
): NormalizedSynthesisSteps {
  const done = nonNegInt(primary?.synthesis_steps_done) ?? nonNegInt(fallback?.synthesis_steps_done)
  const total = nonNegInt(primary?.synthesis_steps_total) ?? nonNegInt(fallback?.synthesis_steps_total)
  const plannedPoints =
    nonNegInt(primary?.synthesis_planned_points) ?? nonNegInt(fallback?.synthesis_planned_points)
  const hasSteps = done !== null || total !== null
  return {
    done,
    total,
    plannedPoints,
    hasSteps,
    hasAny: hasSteps || plannedPoints !== null,
  }
}

export function resolveReportSynthesisSteps(
  detail?: Pick<AuditDetailResponse, 'synthesis_steps_done' | 'synthesis_steps_total' | 'synthesis_planned_points' | 'coverage'> | null,
  progress?: SynthesisStepFields | null,
): NormalizedSynthesisSteps {
  const fromProgress = resolveSynthesisSteps(progress)
  if (fromProgress.hasAny) return fromProgress
  return resolveSynthesisSteps(detail, detail?.coverage?.rule_review)
}

export interface FormatSynthesisStepsOptions {
  totalPoints?: number | null
  isRunning?: boolean
  compact?: boolean
}

export function hasPositiveSynthesisSteps(steps?: NormalizedSynthesisSteps | null): boolean {
  if (!steps?.hasAny) return false
  return (steps.done ?? 0) > 0 || (steps.total ?? 0) > 0 || (steps.plannedPoints ?? 0) > 0
}

/**
 * Format layered synthesis step progress cleanly without implying step completion
 * equals final rule conclusion, and noting dynamic growth while rules enter synthesis.
 * All-zero counters (e.g. during reading/verifying before synthesis begins) return ''.
 */
export function formatSynthesisStepSummary(
  steps: NormalizedSynthesisSteps,
  options?: FormatSynthesisStepsOptions,
): string {
  if (!hasPositiveSynthesisSteps(steps)) return ''
  const parts: string[] = []
  if (steps.hasSteps) {
    const doneText = steps.done !== null ? String(steps.done) : '0'
    const totalText = steps.total !== null ? String(steps.total) : '待规划'
    parts.push(`已核实综合步骤 ${doneText} / 当前已规划 ${totalText} 步`)
  }
  const totalPoints = nonNegInt(options?.totalPoints)
  if (steps.plannedPoints !== null) {
    const scope =
      totalPoints !== null && totalPoints > 0
        ? `已纳入规划 ${steps.plannedPoints} / ${totalPoints} 条规则`
        : `已纳入规划 ${steps.plannedPoints} 条规则`
    parts.push(scope)
  }
  if (!options?.compact) {
    const allPlanned =
      steps.plannedPoints !== null && totalPoints !== null && totalPoints > 0 && steps.plannedPoints >= totalPoints
    if (options?.isRunning || !allPlanned) {
      parts.push('步骤数随规则进入综合可能继续增长，步骤完成不等同规则最终结论')
    } else {
      parts.push('步骤完成不等同规则最终结论')
    }
  }
  return parts.join(' · ')
}
