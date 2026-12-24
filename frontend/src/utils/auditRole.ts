import type { AuditRole } from '@/api/types'

export const DEFAULT_CUSTOM_ROLE_NAME = '自定义职责.md'
export const BUILTIN_DELIVERY_ROLE_ID = 'builtin-delivery'
export const BUILTIN_RECTIFICATION_ROLE_ID = 'builtin-rectification'
export const MAX_AUDIT_ROLE_CONTENT_CHARS = 8000
export const MAX_AUDIT_ROLE_NAME_CHARS = 255

export interface AuditRoleSubmissionResult {
  valid: boolean
  omitField: boolean
  role?: AuditRole
  errorMessage?: string
}

export interface AuditRoleDraftValidation {
  valid: boolean
  nameError: string
  contentError: string
  normalizedName: string
}

export function countUnicodeChars(text: string): number {
  return Array.from(text).length
}

export function normalizeRoleName(
  rawName: string,
  fallback = DEFAULT_CUSTOM_ROLE_NAME,
): string {
  return rawName.trim() || fallback
}

function clampRoleFileName(name: string): string {
  const chars = Array.from(name)
  if (chars.length <= MAX_AUDIT_ROLE_NAME_CHARS) {
    return name
  }
  const mdMatch = name.match(/(\.md)$/i)
  if (mdMatch) {
    const ext = mdMatch[1]!
    const extChars = Array.from(ext)
    const keepCount = Math.max(1, MAX_AUDIT_ROLE_NAME_CHARS - extChars.length)
    return chars.slice(0, keepCount).join('') + ext
  }
  return chars.slice(0, MAX_AUDIT_ROLE_NAME_CHARS).join('')
}

export function validateAuditRoleDraft(
  draft: { name: string; content: string },
  options?: { requireExplicitName?: boolean },
): AuditRoleDraftValidation {
  const trimmedName = draft.name.trim()
  const normalizedName = normalizeRoleName(draft.name)

  let nameError = ''
  if (options?.requireExplicitName && !trimmedName) {
    nameError = '请输入职责文件名称'
  } else if (countUnicodeChars(normalizedName) > MAX_AUDIT_ROLE_NAME_CHARS) {
    nameError = '职责名称最多 255 个字符'
  }

  let contentError = ''
  if (draft.content.trim().length === 0) {
    contentError = '审核职责正文不能为空'
  } else if (countUnicodeChars(draft.content) > MAX_AUDIT_ROLE_CONTENT_CHARS) {
    contentError = '审核职责正文最多 8000 个字符'
  }

  return {
    valid: nameError === '' && contentError === '',
    nameError,
    contentError,
    normalizedName,
  }
}

export function decodeUtf8Markdown(
  buffer: ArrayBuffer | ArrayBufferView,
  fileName: string,
): AuditRole {
  const leafName = (fileName.split(/[\\/]/).pop() ?? fileName).trim()
  if (!leafName || !/\.md$/i.test(leafName)) {
    throw new Error('请选择 .md 格式的职责文件')
  }

  let decoded: string
  try {
    const decoder = new TextDecoder('utf-8', { fatal: true })
    decoded = decoder.decode(buffer)
  } catch {
    throw new Error('仅支持 UTF-8 编码的 .md 文件')
  }

  const content = decoded.startsWith('\uFEFF') ? decoded.slice(1) : decoded
  const normalized = normalizeRoleName(leafName)
  const safeName = clampRoleFileName(normalized)

  return {
    name: safeName,
    content,
  }
}

export function pickDefaultAuditRoleTemplate<T extends { id: string }>(items: T[]): T | null {
  if (!Array.isArray(items) || items.length === 0) {
    return null
  }
  return items.find((item) => item.id === BUILTIN_DELIVERY_ROLE_ID) ?? items[0] ?? null
}

export function suggestSaveAsRoleName(currentName: string, existingNames: string[]): string {
  const existingSet = new Set<string>()
  for (const item of existingNames) {
    existingSet.add(item)
    const trimmed = item.trim()
    if (trimmed) {
      existingSet.add(trimmed)
    }
  }

  const base = clampRoleFileName(normalizeRoleName(currentName))
  if (!existingSet.has(base)) {
    return base
  }

  const rawStem = base.replace(/\.md$/i, '').trim() || '自定义职责'
  const stemChars = Array.from(rawStem)

  let index = 1
  while (index < 10000) {
    const suffix = index === 1 ? '-副本.md' : `-副本${index}.md`
    const suffixLen = countUnicodeChars(suffix)
    const maxStemLen = Math.max(1, MAX_AUDIT_ROLE_NAME_CHARS - suffixLen)
    const clampedStem = stemChars.slice(0, maxStemLen).join('')
    const candidate = `${clampedStem}${suffix}`
    if (!existingSet.has(candidate)) {
      return candidate
    }
    index += 1
  }

  return clampRoleFileName(`${rawStem}-${Date.now()}.md`)
}
