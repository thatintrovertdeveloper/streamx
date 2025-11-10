export function formatBytes(bytes: number): string {
  if (bytes === 0) return '0 Bytes'
  const k = 1024
  const sizes = ['Bytes', 'KB', 'MB', 'GB', 'TB']
  const i = Math.floor(Math.log(bytes) / Math.log(k))
  return parseFloat((bytes / Math.pow(k, i)).toFixed(2)) + ' ' + sizes[i]
}

export function extractYearFromTitle(title: string): number | undefined {
  if (!title) return undefined
  const m = title.match(/(?:\(|\b)(19\d{2}|20\d{2})(?:\)|\b)/)
  if (m) return Number(m[1])
  return undefined
}










