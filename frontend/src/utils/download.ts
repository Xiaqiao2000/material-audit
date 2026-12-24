export function parseFilenameFromDisposition(
  headerValue: string | undefined | null,
  fallback = 'download',
): string {
  if (!headerValue) return fallback
  const utf8Match = headerValue.match(/filename\*\s*=\s*UTF-8''([^;\n]+)/i)
  if (utf8Match?.[1]) {
    try {
      return decodeURIComponent(utf8Match[1].trim().replace(/^["']|["']$/g, ''))
    } catch {
      return utf8Match[1].trim()
    }
  }
  const plainMatch = headerValue.match(/filename\s*=\s*("?)([^";\n]+)\1/i)
  if (plainMatch?.[2]) {
    return plainMatch[2].trim()
  }
  return fallback
}

export function triggerBlobDownload(blob: Blob, filename: string): void {
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = filename || 'download'
  link.style.display = 'none'
  document.body.appendChild(link)
  link.click()
  window.setTimeout(() => {
    document.body.removeChild(link)
    URL.revokeObjectURL(url)
  }, 1000)
}
