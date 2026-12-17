interface Props {
  value: number
  max: number
  color: string
  track: string
  label: string
  display: string
}

const R = 34
const C = 2 * Math.PI * R

/** Circular gauge matching the reference design's radial rings. */
export function Ring({ value, max, color, track, label, display }: Props) {
  const pct = max <= 0 ? 0 : Math.min(1, Math.max(0, value / max))
  const offset = C * (1 - pct)
  return (
    <div className="ring-wrap">
      <div className="ring">
        <svg width="80" height="80" viewBox="0 0 80 80">
          <circle cx="40" cy="40" r={R} fill="none" stroke={track} strokeWidth="5" />
          <circle
            cx="40"
            cy="40"
            r={R}
            fill="none"
            stroke={color}
            strokeWidth="5"
            strokeLinecap="round"
            strokeDasharray={C}
            strokeDashoffset={offset}
            style={{ transition: 'stroke-dashoffset 600ms cubic-bezier(0.2,0,0,1)' }}
          />
        </svg>
        <span className="ring-value">{display}</span>
      </div>
      <span className="ring-label">{label}</span>
    </div>
  )
}
