import { useEffect, useState } from 'react'
import { useUpdate, type UpdateState } from '../lib/useUpdate'

/**
 * Native window buttons for the borderless desktop shell. In a browser these
 * do nothing (there is no host window); in the app they call the Go bridge
 * exposed by the desktop shell.
 */

interface HostBridge {
  windowMinimize: () => void
  windowToggleMaximize: () => void
  windowClose: () => void
  startDrag: () => void
}

declare global {
  interface Window {
    lanhive?: HostBridge
    chrome?: { webview?: { postMessage: (msg: string) => void } }
  }
}

function call(name: keyof HostBridge) {
  // The desktop shell binds a global object; fall back to nothing in a browser.
  const b = window.lanhive
  if (b && typeof b[name] === 'function') {
    b[name]()
  }
}

/** True once the desktop shell has injected its bridge (never in a browser). */
export function useDesktop(): boolean {
  const [isDesktop, setIsDesktop] = useState(false)

  useEffect(() => {
    // The bridge is injected before the page finishes loading, so a short
    // poll is more reliable than checking once on mount.
    const check = () => {
      if (window.lanhive) {
        setIsDesktop(true)
        return true
      }
      return false
    }
    if (check()) return
    const t = setInterval(() => {
      if (check()) clearInterval(t)
    }, 300)
    return () => clearInterval(t)
  }, [])

  return isDesktop
}

export function WindowChrome() {
  const isDesktop = useDesktop()
  const update = useUpdate(isDesktop)

  if (!isDesktop) return null

  // The whole top strip of the app is the drag handle: a borderless window has
  // no caption, and WebView2 covers the parent so WM_NCHITTEST never fires.
  return (
    <>
      <UpdateBadge update={update} />
      <div
      className="window-chrome"
      role="group"
      aria-label="窗口控制"
      onPointerDown={(e) => {
        if (e.button !== 0) return
        if ((e.target as HTMLElement).closest('button')) return
        call('startDrag')
      }}
    >
      <button className="wc-btn" onClick={() => call('windowMinimize')} aria-label="最小化" title="最小化">
        <svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true">
          <path d="M2 5h6" stroke="currentColor" strokeWidth="1.2" strokeLinecap="round" />
        </svg>
      </button>
      <button className="wc-btn" onClick={() => call('windowToggleMaximize')} aria-label="最大化" title="最大化">
        <svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true">
          <rect x="2.4" y="2.4" width="5.2" height="5.2" rx="1" stroke="currentColor" strokeWidth="1.2" fill="none" />
        </svg>
      </button>
      <button className="wc-btn wc-close" onClick={() => call('windowClose')} aria-label="关闭" title="关闭">
        <svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true">
          <path d="m2.6 2.6 4.8 4.8M7.4 2.6 2.6 7.4" stroke="currentColor" strokeWidth="1.2" strokeLinecap="round" />
        </svg>
      </button>
      </div>
    </>
  )
}

/**
 * The "update available" pill in the title bar.
 *
 * It only appears when the release feed reports a newer version, so the bar
 * stays quiet in the normal case. Clicking it downloads the installer in the
 * background and then runs it; the app restarts into the new version with all
 * its state intact, which is the whole point of updating in place instead of
 * asking the user to reinstall.
 */
function UpdateBadge({ update }: { update: UpdateState }) {
  const { phase, info, progress, download, apply } = update
  if (phase === 'idle' || phase === 'checking' || phase === 'error') return null
  if (phase === 'available' && !info) return null

  const onClick = () => {
    if (phase === 'available') download()
    else if (phase === 'ready') apply()
  }

  const pct = Math.round(progress?.percent ?? 0)
  let label = '更新'
  if (phase === 'downloading') label = `正在下载… ${pct}%`
  else if (phase === 'ready') label = '重启并安装'
  else if (phase === 'applying') label = '正在安装…'

  return (
    <button
      className={`update-badge ${phase}`}
      onClick={onClick}
      disabled={phase === 'applying'}
      title={info ? `${info.current} → ${info.latest}` : '更新'}
    >
      <svg width="11" height="11" viewBox="0 0 12 12" fill="none" aria-hidden="true">
        <path d="M6 9.5V2.5M6 2.5 3 5.5M6 2.5l3 3" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round" />
      </svg>
      <span>{label}</span>
    </button>
  )
}
