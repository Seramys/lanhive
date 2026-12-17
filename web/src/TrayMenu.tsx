/**
 * The tray context menu.
 *
 * A native tray menu is drawn by the shell and cannot be styled. The desktop
 * shell opens a borderless window that renders this component in HTML with the
 * app's own tokens; DWM rounds its corners. It closes itself when the user
 * picks something or clicks away.
 *
 * This file is ported from the Chronos project's TrayMenu.vue, with the
 * content changed to Lanhive's.
 */
import { useEffect, useState } from 'react'
import logo from './assets/logo.png'

interface TrayBridge {
  trayOpenApp?: () => void
  trayQuit?: () => void
  trayClose?: () => void
  trayResize?: (h: number) => void
}

function bridge(): TrayBridge | undefined {
  return (window as unknown as { lanhive?: TrayBridge }).lanhive
}

export default function TrayMenu() {
  const [busy, setBusy] = useState('')

  // Click anywhere outside the card closes the menu; Esc does too.
  useEffect(() => {
    const onDocPointer = (e: MouseEvent) => {
      if (!(e.target as HTMLElement)?.closest('[data-menu]')) bridge()?.trayClose?.()
    }
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') bridge()?.trayClose?.()
    }
    document.addEventListener('mousedown', onDocPointer)
    window.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('mousedown', onDocPointer)
      window.removeEventListener('keydown', onKey)
    }
  }, [])

  // Report the card's natural height so the shell can size the window to fit.
  // Without this the window was a fixed size and a wrapped subtitle pushed the
  // last button out of view.
  useEffect(() => {
    const report = () => {
      const el = document.querySelector('[data-menu]') as HTMLElement | null
      if (el) bridge()?.trayResize?.(Math.ceil(el.getBoundingClientRect().height))
    }
    report()
    const ro = new ResizeObserver(report)
    const el = document.querySelector('[data-menu]')
    if (el) ro.observe(el)
    return () => ro.disconnect()
  }, [])

  function openMain() {
    bridge()?.trayOpenApp?.()
    bridge()?.trayClose?.()
  }

  function quitApp() {
    setBusy('quit')
    bridge()?.trayQuit?.()
  }

  return (
    <div className="tray-root">
      <div data-menu className="tray-menu">
        <div className="tray-head">
          <img src={logo} alt="" className="tray-logo" />
          <div style={{ minWidth: 0 }}>
            <div className="tray-name">Lanhive</div>
            <div className="tray-sub">算力网关运行中</div>
          </div>
        </div>

        <button type="button" className="tray-item" onClick={openMain}>
          <span className="tray-glyph" aria-hidden="true">
            <svg width="16" height="16" viewBox="0 0 16 16" fill="none">
              <path d="M6.5 3H3.5A1.5 1.5 0 0 0 2 4.5v8A1.5 1.5 0 0 0 3.5 14h8a1.5 1.5 0 0 0 1.5-1.5v-3" stroke="currentColor" strokeWidth="1.3" strokeLinecap="round" />
              <path d="M9 2h5v5M14 2 7.5 8.5" stroke="currentColor" strokeWidth="1.3" strokeLinecap="round" strokeLinejoin="round" />
            </svg>
          </span>
          <span>打开主窗口</span>
        </button>

        <div className="tray-sep" />

        <button type="button" className="tray-item tray-danger" disabled={!!busy} onClick={quitApp}>
          <span className="tray-glyph" aria-hidden="true">
            <svg width="16" height="16" viewBox="0 0 16 16" fill="none">
              <path d="M8 2v5" stroke="currentColor" strokeWidth="1.3" strokeLinecap="round" />
              <path d="M11.5 4.2a5.2 5.2 0 1 1-7 0" stroke="currentColor" strokeWidth="1.3" strokeLinecap="round" />
            </svg>
          </span>
          <span>{busy === 'quit' ? '正在退出…' : '退出应用'}</span>
        </button>
      </div>
    </div>
  )
}
