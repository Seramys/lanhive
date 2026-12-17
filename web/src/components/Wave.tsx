import { useId } from 'react'

/** Smooth area chart for the live throughput waveform. */
export function Wave({ data, color = '#2563EB' }: { data: number[]; color?: string }) {
  const gid = useId().replace(/:/g, '')
  const pts = data.length ? data : [10, 12]
  const max = Math.max(...pts, 1)
  const min = Math.min(...pts, 0)
  const span = Math.max(max - min, 1)
  const W = 600
  const H = 100

  // Catmull-Rom → cubic bezier for a natural wave.
  const xs = pts.map((_, i) => (i / Math.max(1, pts.length - 1)) * W)
  const ys = pts.map((v) => H - 8 - ((v - min) / span) * (H - 22))
  let d = `M${xs[0].toFixed(1)},${ys[0].toFixed(1)}`
  for (let i = 0; i < xs.length - 1; i++) {
    const x0 = xs[i === 0 ? 0 : i - 1]
    const y0 = ys[i === 0 ? 0 : i - 1]
    const x1 = xs[i]
    const y1 = ys[i]
    const x2 = xs[i + 1]
    const y2 = ys[i + 1]
    const x3 = xs[i + 2] ?? x2
    const y3 = ys[i + 2] ?? y2
    const c1x = x1 + (x2 - x0) / 6
    const c1y = y1 + (y2 - y0) / 6
    const c2x = x2 - (x3 - x1) / 6
    const c2y = y2 - (y3 - y1) / 6
    d += ` C${c1x.toFixed(1)},${c1y.toFixed(1)} ${c2x.toFixed(1)},${c2y.toFixed(1)} ${x2.toFixed(1)},${y2.toFixed(1)}`
  }
  const area = `${d} L${W},${H} L0,${H} Z`

  return (
    <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none">
      <defs>
        <linearGradient id={`wg-${gid}`} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor={color} stopOpacity="0.4" />
          <stop offset="100%" stopColor={color} stopOpacity="0.02" />
        </linearGradient>
      </defs>
      <path d={area} fill={`url(#wg-${gid})`} />
      <path d={d} fill="none" stroke={color} strokeWidth="2" strokeLinejoin="round" strokeLinecap="round" />
    </svg>
  )
}
