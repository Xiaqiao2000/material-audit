export const REPORT_SENTENCE_LIMIT = 45

const LINE_BREAK_RE = /[\r\n\u2028\u2029]/
const CLOSING_QUOTES_RE = /[”’」』]+$/u
const INTERNAL_SENTENCE_BREAK_RE = /[。！？!?；;]/
const SENTENCE_END_CHARS = new Set(['。', '！', '？', '!', '?', '.'])
const TRAILING_INCOMPLETE_CHARS = new Set(['…', '.', ',', ':', '，', '、', '：'])

/**
 * Mirror of backend-go/report_text.go `reportSentence`.
 * Chinese copy may omit its final stop. Periods inside a file name, date or
 * decimal aren't sentence boundaries.
 */
export function isConciseReportSentence(text: string): boolean {
  if (!text || Array.from(text).length > REPORT_SENTENCE_LIMIT || LINE_BREAK_RE.test(text)) {
    return false
  }
  let body = text.trim().replace(CLOSING_QUOTES_RE, '')
  if (!body) {
    return false
  }
  const chars = Array.from(body)
  const end = chars[chars.length - 1] ?? ''
  if (SENTENCE_END_CHARS.has(end)) {
    chars.pop()
    body = chars.join('')
  }
  if (!body) {
    return false
  }
  const last = chars[chars.length - 1] ?? ''
  return (
    !INTERNAL_SENTENCE_BREAK_RE.test(body) &&
    !body.includes('. ') &&
    !TRAILING_INCOMPLETE_CHARS.has(last)
  )
}

export function isSuggestionSuppressedVerdict(verdict?: string): boolean {
  return verdict === 'pass' || verdict === 'not_applicable'
}

export interface ResolveFindingTextInput {
  verdict?: string
  reason?: string
  suggestion?: string
  reason_detail?: string
  suggestion_detail?: string
  reason_needs_expand?: boolean
  suggestion_needs_expand?: boolean
  text_source?: string
  allowSuggestion?: boolean
}

export interface ResolvedFindingText {
  reason: string
  reasonDetail: string
  reasonNeedsExpand: boolean
  suggestion: string
  suggestionDetail: string
  suggestionNeedsExpand: boolean
  hasTextDisclosure: boolean
  textSource: string
}

/**
 * Resolve verbatim report text fields without slicing, rewriting, prefix-stripping,
 * or substituting local templates.
 */
export function resolveFindingText(input: ResolveFindingTextInput): ResolvedFindingText {
  const rawReason = input.reason ?? ''
  const reason = rawReason.trim() !== '' ? rawReason : ''

  const rawReasonDetail = input.reason_detail ?? ''
  const reasonDetail =
    rawReasonDetail.trim() !== '' && rawReasonDetail !== reason
      ? rawReasonDetail
      : ''

  const reasonNeedsExpand =
    Boolean(input.reason_needs_expand) ||
    (reason.trim() !== '' && !isConciseReportSentence(reason))

  const suppressSuggestion =
    isSuggestionSuppressedVerdict(input.verdict) || input.allowSuggestion === false

  const rawSuggestion = suppressSuggestion ? '' : (input.suggestion ?? '')
  const suggestion = rawSuggestion.trim() !== '' ? rawSuggestion : ''

  const rawSuggestionDetail = suppressSuggestion ? '' : (input.suggestion_detail ?? '')
  const suggestionDetail =
    !suppressSuggestion &&
    rawSuggestionDetail.trim() !== '' &&
    rawSuggestionDetail !== suggestion
      ? rawSuggestionDetail
      : ''

  const suggestionNeedsExpand = suppressSuggestion
    ? false
    : Boolean(input.suggestion_needs_expand) ||
      (suggestion.trim() !== '' && !isConciseReportSentence(suggestion))

  const hasTextDisclosure =
    reasonNeedsExpand ||
    suggestionNeedsExpand ||
    reasonDetail.trim() !== '' ||
    suggestionDetail.trim() !== ''

  return {
    reason,
    reasonDetail,
    reasonNeedsExpand,
    suggestion,
    suggestionDetail,
    suggestionNeedsExpand,
    hasTextDisclosure,
    textSource: (input.text_source ?? '').trim(),
  }
}
