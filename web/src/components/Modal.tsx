import { useEffect, useId, useRef, type ReactNode } from 'react'
import { Icon } from './Icon'

interface Props {
  title: string
  subtitle?: string
  onClose: () => void
  children: ReactNode
  width?: number
}

const FOCUSABLE =
  'a[href], button:not([disabled]), textarea:not([disabled]), input:not([disabled]), select:not([disabled]), [tabindex]:not([tabindex="-1"])'

export function Modal({ title, subtitle, onClose, children, width = 760 }: Props) {
  const panelRef = useRef<HTMLDivElement>(null)
  const titleId = useId()
  // Keep the latest close callback without re-running the focus effect (which
  // would steal focus back on every parent render).
  const onCloseRef = useRef(onClose)
  onCloseRef.current = onClose

  useEffect(() => {
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null
    const panel = panelRef.current
    panel?.focus()

    const focusables = () =>
      Array.from(panel?.querySelectorAll<HTMLElement>(FOCUSABLE) ?? [])

    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault()
        onCloseRef.current()
        return
      }
      if (e.key !== 'Tab' || !panel) return
      const list = focusables()
      if (list.length === 0) {
        e.preventDefault()
        panel.focus()
        return
      }
      const first = list[0]
      const last = list[list.length - 1]
      const active = document.activeElement
      if (e.shiftKey) {
        if (active === first || active === panel) {
          e.preventDefault()
          last.focus()
        }
      } else if (active === last) {
        e.preventDefault()
        first.focus()
      }
    }

    window.addEventListener('keydown', onKey)
    return () => {
      window.removeEventListener('keydown', onKey)
      // Return focus to the control that opened the dialog.
      previous?.focus?.()
    }
  }, [])

  return (
    <div
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose()
      }}
      style={{
        position: 'fixed',
        inset: 0,
        background: 'rgba(15,23,42,0.22)',
        display: 'grid',
        placeItems: 'center',
        zIndex: 50,
        padding: 20,
      }}
    >
      <div
        ref={panelRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        tabIndex={-1}
        style={{
          width,
          maxWidth: '100%',
          maxHeight: '88vh',
          display: 'flex',
          flexDirection: 'column',
          background: '#fff',
          borderRadius: 20,
          border: '1px solid rgba(226,232,240,0.8)',
          boxShadow: '0 32px 80px rgba(15,23,42,0.18)',
          animation: 'pop 200ms cubic-bezier(0.2,0,0,1)',
        }}
      >
        <header
          style={{
            padding: '18px 22px',
            borderBottom: '1px solid rgba(226,232,240,0.7)',
            display: 'flex',
            alignItems: 'flex-start',
            justifyContent: 'space-between',
            gap: 12,
          }}
        >
          <div>
            <h2 id={titleId} style={{ margin: 0, fontSize: 18, fontWeight: 600, letterSpacing: '-0.2px' }}>
              {title}
            </h2>
            {subtitle && <p style={{ margin: '3px 0 0', fontSize: 12, color: 'var(--on-surface-variant)' }}>{subtitle}</p>}
          </div>
          <button className="rail-btn" onClick={onClose} aria-label="关闭">
            <Icon name="close" size={18} />
          </button>
        </header>
        <div className="scroll-thin" style={{ padding: 22, overflowY: 'auto' }}>
          {children}
        </div>
      </div>
      <style>{`@keyframes pop { from { transform: translateY(8px) scale(0.985); opacity: 0 } to { transform: none; opacity: 1 } }`}</style>
    </div>
  )
}
