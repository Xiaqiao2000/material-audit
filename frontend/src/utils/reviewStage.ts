export const REVIEW_STAGE_VALUES = ['standard', 'pre_signature', 'post_signature'] as const

export type ReviewStage = (typeof REVIEW_STAGE_VALUES)[number]

export interface ReviewStageMeta {
  value: ReviewStage
  label: string
  shortLabel: string
  tone: 'neutral' | 'brand' | 'pass'
  chipClass: string
  summary: string
  guidance: string
  nextStepHint: string
}

export const REVIEW_STAGE_OPTIONS: ReviewStageMeta[] = [
  {
    value: 'standard',
    label: '材料审核',
    shortLabel: '材料审核',
    tone: 'neutral',
    chipClass: 'is-neutral',
    summary: '按规则核查材料内容与签章',
    guidance: '按规则核查材料内容、履约凭证与签章。',
    nextStepHint: '核对更新材料请从资料库发起新审核。',
  },
  {
    value: 'pre_signature',
    label: '送签前初审',
    shortLabel: '送签前',
    tone: 'brand',
    chipClass: 'is-brand',
    summary: '最终签章待办；履约凭证仍须核验',
    guidance: '最终签章待验收通过后办理，履约期间的逐次签收、培训签到等凭证仍须按规则核验。',
    nextStepHint: '核对签章版请选资料库新版发起复核',
  },
  {
    value: 'post_signature',
    label: '签章后复核',
    shortLabel: '签章后',
    tone: 'pass',
    chipClass: 'is-pass',
    summary: '核对资料库新上传的签章版',
    guidance: '请选择资料库中新上传的签章版材料，核验签章完整性与终稿一致性。',
    nextStepHint: '若资料库仍为初稿，请先上传签章版。',
  },
]

const REVIEW_STAGE_META_MAP: Record<ReviewStage, ReviewStageMeta> = {
  standard: REVIEW_STAGE_OPTIONS[0]!,
  pre_signature: REVIEW_STAGE_OPTIONS[1]!,
  post_signature: REVIEW_STAGE_OPTIONS[2]!,
}

export function normalizeReviewStage(value?: string | null): ReviewStage {
  const normalized = typeof value === 'string' ? value.trim().toLowerCase() : ''
  if (normalized === 'pre_signature') return 'pre_signature'
  if (normalized === 'post_signature') return 'post_signature'
  return 'standard'
}

export function parseReviewStageQuery(value: unknown): ReviewStage | null {
  const raw = Array.isArray(value) ? value[0] : value
  if (typeof raw !== 'string') return null
  const normalized = raw.trim().toLowerCase()
  if (
    normalized === 'standard' ||
    normalized === 'pre_signature' ||
    normalized === 'post_signature'
  ) {
    return normalized
  }
  return null
}

export function getReviewStageMeta(value?: string | null): ReviewStageMeta {
  return REVIEW_STAGE_META_MAP[normalizeReviewStage(value)]
}
