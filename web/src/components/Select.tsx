import { useEffect, useRef, useState } from 'react'

export interface SelectOption {
  value: string
  label: string
}

interface Props {
  value: string
  onChange: (value: string) => void
  options: SelectOption[]
  placeholder?: string
  ariaLabel?: string
  disabled?: boolean
  width?: number
}

/**
 * A custom dropdown rendered with DOM, not a native <select>.
 *
 * The native control cannot be styled to match the app: its options list is
 * drawn by the operating system, and on Windows it renders as a plain grey
 * box with no radius, no border treatment and no app font — it looked
 * unfinished next to everything else. This renders its own menu so the whole
 * thing — trigger, hover, open state and options — uses the same tokens.
 */
export function Select({ value, onChange, options, placeholder, ariaLabel, disabled, width = 200 }: Props) {
  const [open, setOpen] = useState(false)
  const wrapRef = useRef<HTMLDivElement>(null)

  // Close on outside click without waiting for the next render.
  useEffect(() => {
    if (!open) return
    const onDown = (e: MouseEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(e.target as Node)) {
        setOpen(false)
      }
    }
    document.addEventListener('mousedown', onDown)
    return () => document.removeEventListener('mousedown', onDown)
  }, [open])

  const current = options.find((o) => o.value === value)

  return (
    <div ref={wrapRef} className={`select ${open ? 'is-open' : ''} ${disabled ? 'is-disabled' : ''}`} style={{ width }}>
      <button
        type="button"
        className={`select-trigger ${current ? '' : 'is-placeholder'}`}
        onClick={() => !disabled && setOpen((v) => !v)}
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-label={ariaLabel}
        disabled={disabled}
      >
        <span className={`select-label ${current ? '' : 'is-placeholder'}`}>
          {current?.label ?? placeholder}
        </span>
        <span className="select-chevron" aria-hidden>
          <svg width="12" height="8" viewBox="0 0 12 8" fill="none">
            <path d="M1 1.5 6 6.5 11 1.5" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" />
          </svg>
        </span>
      </button>

      {open && (
        <ul className="select-menu" role="listbox">
          {options.map((o) => (
            <li key={o.value}>
              <button
                type="button"
                role="option"
                aria-selected={o.value === value}
                className={`select-option ${o.value === value ? 'is-selected' : ''}`}
                onClick={() => {
                  onChange(o.value)
                  setOpen(false)
                }}
              >
                <span className="select-option-label">{o.label}</span>
                {o.value === value && <span className="select-option-check" aria-hidden>
                  <svg width="14" height="14" viewBox="0 0 24 24" fill="none">
                    <path d="m5 12.5 5 5L20 7" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" />
                  </svg>
                </span>}
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
