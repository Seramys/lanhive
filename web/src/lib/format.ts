/** Shared presentation helpers: deployment-kind labels and number
 *  formatting. These used to be copy-pasted into three pages, which is how
 *  they drifted apart. */

export const KIND_LABEL: Record<string, string> = {
  quant: '降量化',
  single: '单机全量',
  offload: 'GPU+CPU 卸载',
  ssd: 'SSD 流式',
  split: '跨机切分',
  none: '无法部署',
}

export function kindLabel(kind: string | undefined | null): string {
  if (!kind) return '—'
  return KIND_LABEL[kind] ?? kind
}

/** Compact token counts: 1234 -> 1.2k, 1200000 -> 1.2M. */
export function fmt(n: number): string {
  if (!Number.isFinite(n)) return '0'
  if (n >= 1e6) return (n / 1e6).toFixed(1) + 'M'
  if (n >= 1e3) return (n / 1e3).toFixed(1) + 'k'
  return String(n)
}

/** One decimal place, without a trailing ".0". */
export function fmt1(n: number): string {
  if (!Number.isFinite(n)) return '0'
  return Number.isInteger(n) ? String(n) : n.toFixed(1)
}
