import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { api, openStream } from './lib/api'
import type { Deployment, Snapshot } from './lib/types'
import { Dashboard, TracePanel } from './pages/Dashboard'
import { Models } from './pages/Models'
import { ModelDetail } from './pages/ModelDetail'
import { Planner } from './pages/Planner'
import { Routes } from './pages/Routes'
import { Jobs } from './pages/Jobs'
import { Calibration } from './pages/Calibration'
import { Devices } from './pages/Devices'
import { SettingsPage } from './pages/Settings'
import { Icon } from './components/Icon'
import { fmt } from './lib/format'
import { WindowChrome, useDesktop } from './components/WindowChrome'
import { initialLang, messages, type Lang } from './lib/i18n'
import { I18nContext } from './lib/useT'
import logo from './assets/logo.png'

type Page =
  | 'dashboard'
  | 'planner'
  | 'routes'
  | 'jobs'
  | 'models'
  | 'calibration'
  | 'devices'
  | 'settings'

const NAV: { id: Page; icon: string; label: string }[] = [
  { id: 'dashboard', icon: 'devices', label: '多设备舞台' },
  { id: 'planner', icon: 'layers', label: '五级规划' },
  { id: 'routes', icon: 'route', label: '网关路由' },
  { id: 'jobs', icon: 'bolt', label: '批处理' },
  { id: 'models', icon: 'deployed_code', label: '模型目录' },
  { id: 'calibration', icon: 'tune', label: '实测校准' },
  { id: 'devices', icon: 'add_device', label: '添加设备' },
  { id: 'settings', icon: 'settings', label: '设置' },
]

export default function App() {
  // The language picker lives in Settings and reloads the page when it changes,
  // so this component only reads the stored choice.
  const [lang] = useState<Lang>(initialLang)
  const t = useMemo(() => messages(lang), [lang])
  const [page, setPage] = useState<Page>('dashboard')
  // The model detail is its own page: setDetailRepo('owner/name') navigates
  // there, clearing it returns to wherever the user came from.
  const [detailRepo, setDetailRepo] = useState<string | null>(null)
  const [snap, setSnap] = useState<Snapshot | null>(null)
  const [deployments, setDeployments] = useState<Deployment[]>([])
  const [connected, setConnected] = useState(false)
  const [mode, setMode] = useState<'efficiency' | 'local'>('efficiency')
  const modeRef = useRef<'efficiency' | 'local'>('efficiency')
  // Once the user has flipped the switch, a slow GET /api/settings must not
  // overwrite the choice they just made.
  const modeTouched = useRef(false)
  // Latest snapshot timestamp applied, so an older initial /api/state response
  // cannot overwrite a newer SSE frame.
  const lastSnapTs = useRef(0)

  // Both side columns are drawers: the stage is full-bleed by default and the
  // panel slides over it, so every page keeps the whole window width.
  const [leftOpen, setLeftOpen] = useState(false)
  const [rightOpen, setRightOpen] = useState(false)
  const isDesktop = useDesktop()

  const applyMode = useCallback((m: 'efficiency' | 'local') => {
    modeRef.current = m
    setMode(m)
  }, [])

  // The mode is server state, not a local toggle: it has to reach the planner
  // and the deploy call, otherwise the privacy switch is decorative.
  const changeMode = useCallback(
    (m: 'efficiency' | 'local') => {
      const prev = modeRef.current
      modeTouched.current = true
      applyMode(m)
      api.setMode(m).catch(() => {
        // Roll back to the mode the server still has.
        applyMode(prev)
      })
    },
    [applyMode],
  )

  useEffect(() => {
    api
      .getSettings()
      .then((s) => {
        if (modeTouched.current) return
        if (s.mode === 'local' || s.mode === 'efficiency') applyMode(s.mode)
      })
      .catch(() => {})
  }, [applyMode])
  const [toast, setToast] = useState<string | null>(null)
  const toastTimer = useRef<number | null>(null)

  const refreshDeployments = useCallback(() => {
    api.deployments().then(setDeployments).catch(() => {})
  }, [])

  useEffect(() => {
    const applySnapshot = (s: Snapshot) => {
      if (typeof s.ts === 'number' && s.ts < lastSnapTs.current) return
      lastSnapTs.current = Math.max(lastSnapTs.current, s.ts ?? 0)
      setSnap(s)
      // The stream carries the authoritative deployment list. The old
      // length guard kept a removed deployment visible forever.
      if (s.deployments) setDeployments(s.deployments)
    }
    api
      .state()
      .then((s) => {
        // The SSE stream may already have delivered a newer snapshot while
        // this request was in flight.
        if (typeof s.ts === 'number' && s.ts < lastSnapTs.current) return
        applySnapshot(s)
      })
      .catch(() => {})
    refreshDeployments()
    const close = openStream(
      (s) => {
        applySnapshot(s)
        setConnected(true)
      },
      () => setConnected(false),
    )
    // SSE is the primary path; this is only a slow fallback if the stream dies.
    const poll = setInterval(refreshDeployments, 30000)
    return () => {
      close()
      clearInterval(poll)
    }
  }, [refreshDeployments])

  const flash = useCallback((msg: string) => {
    setToast(msg)
    if (toastTimer.current) window.clearTimeout(toastTimer.current)
    toastTimer.current = window.setTimeout(() => setToast(null), 3200)
  }, [])

  const stats = snap?.stats
  const queueLen = stats?.queueLen ?? 0

  const content = useMemo(() => {
    // Model detail is a page of its own: it replaces the whole content area,
    // so it reads as navigation, not an overlay.
    if (detailRepo) {
      return <ModelDetail repo={detailRepo} onClose={() => setDetailRepo(null)} />
    }
    switch (page) {
      case 'planner':
        return <Planner mode={mode} />
      case 'routes':
        return <Routes snap={snap} deployments={deployments} />
      case 'jobs':
        return <Jobs deployments={deployments} />
      case 'devices':
        return <Devices nodes={snap?.nodes ?? []} onClose={() => setPage('dashboard')} />
      case 'calibration':
        return <Calibration />
      case 'settings':
        return <SettingsPage />
      case 'models':
        return (
          <Models
            deployments={deployments}
            mode={mode}
            onDeployed={() => {
              refreshDeployments()
              flash('已提交部署，正在后台加载')
            }}
            onOpenDetail={(repo) => setDetailRepo(repo)}
          />
        )
      default:
        return (
          <Dashboard
            snap={snap}
            deployments={deployments}
            onOpenModels={() => setPage('models')}
            onSelect={(id) => {
              if (id === '__jobs') setPage('jobs')
              else if (id) setPage('routes')
            }}
          />
        )
    }
  }, [page, detailRepo, snap, deployments, mode, refreshDeployments, flash])

  return (
    <I18nContext.Provider value={t}>
    <div className={`outer ${isDesktop ? 'has-chrome' : ''}`}>
      <WindowChrome />
      {/* The right drawer's handle sits left of the window buttons, which only
          exist in the desktop shell; in a browser it floats at the top right. */}
      <button
        className={`panel-toggle ${isDesktop ? '' : 'no-chrome'} ${rightOpen ? 'open' : ''}`}
        onClick={() => setRightOpen((v) => !v)}
        aria-label={rightOpen ? '收起执行链路' : '展开执行链路'}
        aria-expanded={rightOpen}
        title="执行链路"
      >
        <Icon name="view_sidebar" size={16} />
      </button>

      <div className="shell">
        {/* Column 1: icon rail */}
        <aside className="rail">
          <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'center' }}>
            <button
              className={`rail-logo ${leftOpen ? 'active' : ''}`}
              onClick={() => setLeftOpen((v) => !v)}
              aria-label={leftOpen ? '收起集群面板' : '展开集群面板'}
              aria-expanded={leftOpen}
              title="集群面板"
            >
              <img src={logo} alt="Lanhive" width={30} height={30} />
            </button>
            <nav className="rail-nav" aria-label="主导航">
              {NAV.map((n) => (
                <button
                  key={n.id}
                  className={`rail-btn ${page === n.id ? 'active' : ''}`}
                  onClick={() => setPage(n.id)}
                  aria-label={n.label}
                  aria-current={page === n.id ? 'page' : undefined}
                  title={n.label}
                  style={{ position: 'relative' }}
                >
                  <Icon name={n.icon} size={18} />
                  {n.id === 'jobs' && queueLen > 0 && (
                    <span
                      className="mono"
                      style={{
                        position: 'absolute',
                        top: 1,
                        right: 1,
                        minWidth: 14,
                        height: 14,
                        padding: '0 3px',
                        borderRadius: 999,
                        background: 'var(--secondary)',
                        color: '#fff',
                        fontSize: 9,
                        display: 'grid',
                        placeItems: 'center',
                      }}
                    >
                      {queueLen}
                    </span>
                  )}
                </button>
              ))}
            </nav>
          </div>
          <div className="avatar" title="Lanhive">
            <img src={logo} alt="Lanhive" width={22} height={22} />
          </div>
        </aside>

        {/* Column 2: cluster profile (collapsed by default) */}
        <ClusterPanel
          snap={snap}
          mode={mode}
          onMode={changeMode}
          connected={connected}
          open={leftOpen}
        />

        {/* Column 3: main stage */}
        <main className="main scroll-thin">{content}</main>

        {/* Column 4: trace (collapsible column, not an overlay) */}
        <TracePanel snap={snap} deployments={deployments} open={rightOpen} />
      </div>

      {toast && (
        <div
          style={{
            position: 'fixed',
            bottom: 26,
            left: '50%',
            transform: 'translateX(-50%)',
            padding: '10px 18px',
            borderRadius: 999,
            background: 'var(--inverse-surface)',
            color: 'var(--inverse-on-surface)',
            fontSize: 12,
            boxShadow: '0 8px 30px rgba(15,23,42,0.25)',
            animation: 'pop 200ms cubic-bezier(0.2,0,0,1)',
            zIndex: 60,
          }}
        >
          {toast}
        </div>
      )}
    </div>
    </I18nContext.Provider>
  )
}

function ClusterPanel({
  snap,
  mode,
  onMode,
  connected,
  open,
}: {
  snap: Snapshot | null
  mode: 'efficiency' | 'local'
  onMode: (m: 'efficiency' | 'local') => void
  connected: boolean
  open: boolean
}) {
  const s = snap?.stats
  const pct = (v?: number) => `${Math.max(0, Math.min(100, v ?? 0))}%`
  return (
    <aside className={`side scroll-thin ${open ? 'open' : ''}`} aria-hidden={!open} inert={!open}>
      <div className="side-top">
        <div className="cluster-head">
          <div className="cluster-avatar">
            <img src={logo} alt="Lanhive" width={36} height={36} />
          </div>
          <h2 style={{ margin: 0, fontFamily: 'var(--font-display)', fontSize: 18, fontWeight: 600, letterSpacing: '-0.2px' }}>
            Lanhive Mesh
          </h2>
          <span className={`pill ${connected ? 'pill-primary' : 'pill-warning'}`}>
            {connected ? '总指挥已就绪' : '正在重连…'}
          </span>

          <div className="metric-row">
            <div>
              <div className="metric-value">{Math.round(s?.sharedVramGB ?? 0)} GB</div>
              <div className="metric-label">共享显存</div>
            </div>
            <div>
              <div className="metric-value">
                {s?.nodesOnline ?? 0} / {s?.nodesTotal ?? 0}
              </div>
              <div className="metric-label">联通设备</div>
            </div>
          </div>
        </div>

        <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
          <span className="section-label">调度模式</span>
          <button className={`mode-btn ${mode === 'efficiency' ? 'active' : ''}`} onClick={() => onMode('efficiency')}>
            <div>
              <div className="mode-title">效率协同</div>
              <div className="mode-sub">允许跨机万兆切分</div>
            </div>
            <span className="mode-dot" />
          </button>
          <button className={`mode-btn ${mode === 'local' ? 'active' : ''}`} onClick={() => onMode('local')}>
            <div>
              <div className="mode-title">本地隐私</div>
              <div className="mode-sub">数据 0 跨机 · 单机卸载</div>
            </div>
            <span className="mode-dot" />
          </button>
        </div>

        <div style={{ display: 'flex', flexDirection: 'column', gap: 12, paddingTop: 10, borderTop: '1px solid rgba(226,232,240,0.6)' }}>
          <span className="section-label">算力分配占比</span>
          <Bar label="全量副本" value={s?.fullReplicaPct ?? 0} color="var(--primary)" display={pct(s?.fullReplicaPct)} />
          <Bar label="跨机切分" value={s?.splitPct ?? 0} color="var(--tertiary)" display={pct(s?.splitPct)} />
          <Bar label="SSD 卸载" value={s?.ssdPct ?? 0} color="var(--secondary)" display={pct(s?.ssdPct)} />
        </div>

        <div style={{ display: 'flex', flexDirection: 'column', gap: 6, paddingTop: 10, borderTop: '1px solid rgba(226,232,240,0.6)' }}>
          <span className="section-label">今日</span>
          <div className="row between f12">
            <span className="muted">请求</span>
            <span className="mono">{s?.requestsToday ?? 0}</span>
          </div>
          <div className="row between f12">
            <span className="muted">tokens</span>
            <span className="mono">{fmt(s?.tokensToday ?? 0)}</span>
          </div>
          <div className="row between f12">
            <span className="muted">队列</span>
            <span className="mono">{s?.queueLen ?? 0}</span>
          </div>
        </div>
      </div>

      <div className="side-footer">LANHIVE MESH v1.0</div>
    </aside>
  )
}

function Bar({ label, value, color, display }: { label: string; value: number; color: string; display: string }) {
  return (
    <div>
      <div className="row between f12" style={{ marginBottom: 4 }}>
        <span>{label}</span>
        <span className="mono f11" style={{ color }}>
          {display}
        </span>
      </div>
      <div className="bar-track">
        <div className="bar-fill" style={{ width: `${Math.max(0, Math.min(100, value))}%`, background: color }} />
      </div>
    </div>
  )
}

