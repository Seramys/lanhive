import { useEffect, useMemo, useRef, useState } from 'react'
import { api } from '../lib/api'
import type { Deployment, DiscoveredAgent, Node, Snapshot } from '../lib/types'
import { displayOS } from '../lib/platform'
import { fmt1 } from '../lib/format'
import { DeviceArt, sceneFor } from '../components/DeviceArt'
import { Icon } from '../components/Icon'
import { Ring } from '../components/Ring'
import { Wave } from '../components/Wave'

interface Props {
  snap: Snapshot | null
  deployments: Deployment[]
  onOpenModels: () => void
  onSelect: (id: string) => void
}

export function Dashboard({ snap, deployments, onOpenModels, onSelect }: Props) {
  const nodes = snap?.nodes ?? []
  const stats = snap?.stats
  const [platform, setPlatform] = useState('all')
  const [selected, setSelected] = useState<string | null>(null)
  const [firing, setFiring] = useState<string | null>(null)
  const [err, setErr] = useState<string | null>(null)

  const visible = nodes.filter((n) => platform === 'all' || displayOS(n.os) === platform)
  const selectedNode = nodes.find((n) => n.id === selected) ?? null

  // Route the "fire" action at the deployment that best matches a node.
  function fire(node: Node) {
    setFiring(node.id)
    setSelected(node.id)
    const dep =
      deployments.find((d) => d.status === 'ready' && d.nodes.includes(node.id)) ??
      deployments.find((d) => d.status === 'ready')
    if (dep) onSelect(dep.id)
    setTimeout(() => setFiring((f) => (f === node.id ? null : f)), 2600)
  }

  const live = deployments.find((d) => d.status === 'ready')
  const liveNode = live ? nodes.find((n) => live.nodes.includes(n.id)) : undefined
  const activeNodeId = firing ?? selected ?? liveNode?.id ?? null

  const capacity = useMemo(() => {
    let total = 0
    for (const n of nodes) {
      if (n.status === 'online') for (const g of n.gpus ?? []) total += g.vramTotalMB - g.vramUsedMB
    }
    return total
  }, [nodes])

  // Machines running Lanhive on this LAN that have not joined yet. A
  // first-time user should see the computers around them instead of an empty
  // stage, and connect one with a click rather than a copied command.
  const [found, setFound] = useState<DiscoveredAgent[]>([])
  const [joining, setJoining] = useState<string | null>(null)

  // `nodes` is a fresh array on every SSE snapshot, so putting it in the
  // effect dependencies restarted the scan every second and the 10s interval
  // never fired. Keep the interval stable and read the latest nodes via a ref.
  const nodesRef = useRef(nodes)
  nodesRef.current = nodes
  useEffect(() => {
    let alive = true
    const load = () =>
      api
        .scan()
        .then((r) => {
          if (!alive) return
          // Only skip hosts that are currently online here. A machine that
          // joined before and went offline must still be offerable, otherwise
          // its own stale entry hides it.
          const liveHosts = new Set(
            nodesRef.current.filter((n) => n.status === 'online').map((n) => n.host),
          )
          setFound((r.agents ?? []).filter((a) => !a.joined && !liveHosts.has(a.host)))
        })
        .catch(() => {})
    load()
    const t = setInterval(load, 10000)
    return () => {
      alive = false
      clearInterval(t)
    }
  }, [])

  function connect(agent: DiscoveredAgent) {
    setJoining(agent.host)
    api
      .connectDevice(agent.host)
      .catch((e) => setErr(String((e as Error).message ?? e)))
      .finally(() => setTimeout(() => setJoining((j) => (j === agent.host ? null : j)), 4000))
  }

  async function toggleSharing(node: Node) {
    try {
      await api.setSharing(node.id, !node.sharing)
      setErr(null)
    } catch (e) {
      setErr(String((e as Error).message ?? e))
    }
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      {/* Greeting + platform filters */}
      <div className="topbar">
        <div>
          <h1 className="h1">Hello, 算力指挥官</h1>
          <p className="sub">点击设备切换共享 / 休眠；下方可发起一次智能分配</p>
        </div>
        <div className="filters">
          {['all', 'macOS', 'Windows', 'Linux'].map((p) => (
            <button
              key={p}
              className={`chip ${platform === p ? 'active' : ''}`}
              onClick={() => setPlatform(p)}
              aria-pressed={platform === p}
            >
              {p === 'all' ? '全部' : p}
            </button>
          ))}
        </div>
      </div>

      {err && (
        <div style={{ padding: 10, borderRadius: 10, background: '#ffdad6', color: '#93000a', fontSize: 12 }}>
          {err}
        </div>
      )}

      {/* Three radial rings */}
      <div className="rings">
        <Ring
          value={stats?.peakTokps ?? 0}
          max={Math.max(60, (stats?.peakTokps ?? 0) * 1.2)}
          color="#0EA5E9"
          track="#EEF2FF"
          label="峰值 tok/s"
          display={fmt1(stats?.peakTokps ?? 0)}
        />
        <Ring
          value={(stats?.kvHitRate ?? 0) * 100}
          max={100}
          color="#2563EB"
          track="#EEF2FF"
          label="会话粘性命中"
          display={`${Math.round((stats?.kvHitRate ?? 0) * 100)}%`}
        />
        <Ring
          value={stats?.nodesOnline ?? 0}
          max={Math.max(1, stats?.nodesTotal ?? 1)}
          color="#712AE2"
          track="#F5F3FF"
          label="共享设备数"
          display={`${stats?.nodesOnline ?? 0}/${stats?.nodesTotal ?? 0}`}
        />
      </div>

      {/* Device stage with beams */}
      <div className="stage">
        <svg className="beams" viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">
          {visible.map((n, i) => {
            // Device centres in the same percentage space as the CSS grid.
            const x = ((i + 0.5) / Math.max(1, visible.length)) * 100
            const on = n.id === activeNodeId
            return (
              <path
                key={n.id}
                d={`M50,100 C${50 + (x - 50) * 0.55},72 ${x},48 ${x},26`}
                fill="none"
                stroke={on ? '#2563EB' : n.status === 'online' ? '#005A82' : '#CBD5E1'}
                strokeWidth={on ? 2.4 : 1.8}
                strokeOpacity={on ? 0.9 : 0.18}
                className={on ? 'beam-active' : undefined}
                strokeDasharray={on ? '1.2 1.2' : undefined}
                vectorEffect="non-scaling-stroke"
              />
            )
          })}
        </svg>

        <div className="device-grid">
          {visible.length === 0 && found.length === 0 && (
            <div className="f12 muted" style={{ gridColumn: '1 / -1', textAlign: 'center', padding: 24 }}>
              正在扫描局域网… 在另一台电脑上运行 Lanhive，它会自动出现在这里。
            </div>
          )}
          {/* Machines found on the LAN that have not joined: shown in the same
              grid, dimmed, each with a connect button. Always listed, even
              when other devices are connected, so a new machine is noticed. */}
          {found.map((a) => (
            <div key={a.host} className="device device-found">
              <div className="device-art">
                <div className="found-glyph">
                  <Icon name="devices" size={34} />
                </div>
              </div>
              <div className="device-chip">
                <span className="dot" style={{ background: 'var(--outline)' }} />
                {a.name || a.host}
              </div>
              <div className="device-stat">
                {a.gpuName
                  ? `${a.gpuName.replace(/NVIDIA |AMD /g, '')} · ${Math.round(a.vramGb)}G`
                  : `${a.cpuCores} 核 · ${Math.round(a.ramTotalMb / 1024)}G`}
              </div>
              <div className="device-stat" style={{ marginTop: 0 }}>
                {displayOS(a.os)} · {a.host}
              </div>
              <button
                className="fire fire-primary"
                style={{ marginTop: 6, padding: '3px 10px', fontSize: 10 }}
                disabled={joining === a.host}
                onClick={() => connect(a)}
              >
                {joining === a.host ? '已发送邀请…' : '连接'}
              </button>
            </div>
          ))}
          {visible.map((n) => {
            const online = n.status === 'online'
            const isActive = n.id === activeNodeId
            const dep = deployments.find((d) => d.status === 'ready' && d.nodes.includes(n.id))
            const vram = n.gpus?.reduce((a, g) => a + g.vramTotalMB, 0) ?? 0
            const usedPct = n.gpus?.length
              ? n.gpus.reduce((a, g) => a + g.vramUsedMB, 0) / Math.max(1, vram)
              : 0
            // The scene is telemetry: it reflects what this node is doing now.
            const scene = sceneFor({
              os: n.os,
              name: n.name,
              status: n.status,
              kind: dep?.kind,
              load: usedPct,
            })
            return (
              <div
                key={n.id}
                className={`device ${isActive ? 'selected' : ''}`}
                role="button"
                tabIndex={0}
                aria-pressed={n.id === selected}
                onClick={() => setSelected(n.id === selected ? null : n.id)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' || e.key === ' ') {
                    e.preventDefault()
                    setSelected(n.id === selected ? null : n.id)
                  }
                }}
              >
                {isActive && <div className="halo" />}
                <div className="device-art">
                  <DeviceArt scene={scene} active={online} accent={isActive ? '#2563EB' : '#005A82'} />
                </div>
                <div className={`device-chip ${isActive ? 'hi' : ''}`}>
                  <span
                    className="dot"
                    style={{
                      background: online ? (isActive ? '#fff' : 'var(--success)') : 'var(--outline-variant)',
                    }}
                  />
                  {shortName(n.name)}
                  {(n.tags ?? []).includes('local') && <span className="local-tag">本机</span>}
                </div>
                <div className="device-stat">
                  {online
                    ? dep
                      ? `${dep.tokps} tok/s · ${vram / 1024}G`
                      : `${Math.round(vram / 1024)}G 空闲`
                    : '点击唤醒共享'}
                </div>
                <button
                  className="fire fire-ghost"
                  style={{ marginTop: 6, padding: '3px 10px', fontSize: 10 }}
                  onClick={(e) => {
                    e.stopPropagation()
                    fire(n)
                  }}
                >
                  {firing === n.id ? '分配中…' : '分配 →'}
                </button>
              </div>
            )
          })}
        </div>
      </div>

      {/* Wave + actions */}
      <div>
        <div className="wave-head">
          <span className="wave-title">实时算力吞吐波形</span>
          <div className="fire-row">
            <button className="fire fire-primary" onClick={onOpenModels}>
              发起智能分配
            </button>
            {selectedNode && (
              <button className="fire fire-ghost" onClick={() => toggleSharing(selectedNode)}>
                {selectedNode.sharing ? `休眠 ${shortName(selectedNode.name)}` : `唤醒 ${shortName(selectedNode.name)}`}
              </button>
            )}
            <button className="fire fire-secondary" onClick={() => onSelect('__jobs')}>
              批处理队列
            </button>
          </div>
        </div>
        <div className="wave-box">
          <Wave data={snap?.wave ?? []} />
        </div>
        <div className="row between f11 muted" style={{ marginTop: 6 }}>
          <span>
            空闲显存 <span className="mono" style={{ color: 'var(--on-surface)' }}>{Math.round(capacity / 1024)} GB</span>
          </span>
          <span>
            总吞吐 <span className="mono" style={{ color: 'var(--on-surface)' }}>{fmt1(stats?.totalTokps ?? 0)}</span> tok/s ·
            队列 <span className="mono" style={{ color: 'var(--on-surface)' }}>{stats?.queueLen ?? 0}</span>
          </span>
        </div>
      </div>

      {/* Selected node detail */}
      {selectedNode && (
        <div
          style={{
            padding: 14,
            borderRadius: 16,
            border: '1px solid rgba(226,232,240,0.8)',
            background: 'var(--surface-container-low)',
            display: 'grid',
            gridTemplateColumns: 'repeat(auto-fit, minmax(120px, 1fr))',
            gap: 12,
          }}
        >
          <Detail k="设备" v={selectedNode.name} />
          <Detail k="CPU" v={selectedNode.cpu || '—'} />
          <Detail k="内存" v={`${Math.round(selectedNode.ramTotalMB / 1024)} GB`} />
          <Detail k="链路" v={`${selectedNode.linkMbps >= 1000 ? selectedNode.linkMbps / 1000 + ' GbE' : selectedNode.linkMbps + ' Mbps'} · ${selectedNode.linkRttMs}ms`} />
          <Detail k="GPU" v={selectedNode.gpus?.map((g) => g.name.replace(/NVIDIA |AMD /g, '')).join(', ') || '无'} />
          <Detail k="引擎" v={selectedNode.engine || '—'} />
        </div>
      )}
    </div>
  )
}

function Detail({ k, v }: { k: string; v: string }) {
  return (
    <div>
      <div className="f11 muted">{k}</div>
      <div className="f12 w600" style={{ marginTop: 1, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
        {v}
      </div>
    </div>
  )
}

function shortName(name: string) {
  const cut = name.indexOf(' · ')
  return cut > 0 ? name.slice(0, cut) : name
}


export function TracePanel({
  snap,
  deployments,
  open,
}: {
  snap: Snapshot | null
  deployments: Deployment[]
  open: boolean
}) {
  const nodes = snap?.nodes ?? []
  const live = deployments.find((d) => d.status === 'ready')
  const loading = deployments.find((d) => d.status === 'loading')
  const current = live ?? loading

  const steps = current?.steps?.length
    ? current.steps
    : [
        { title: '1. 静态模型体检', detail: '等待选择模型', status: 'pending' as const },
        { title: '2. 五级成本模型排序', detail: '规划器将逐级比较', status: 'pending' as const },
        { title: '3. 部署形态确认', detail: '—', status: 'pending' as const },
        { title: '4. 网关就绪 · 可接受请求', detail: '—', status: 'pending' as const },
      ]

  // This card plots the throughput wave, so it says tok/s — not "路由延迟",
  // which comes from stats.routeLatencyMs and is shown on the Routes page.
  const waveTail = (snap?.wave ?? []).slice(-6).map((v, i) => ({ v, i }))
  const maxL = Math.max(...waveTail.map((x) => x.v), 1)
  const lastWave = waveTail.length ? waveTail[waveTail.length - 1].v : 0

  return (
    <aside className={`trace scroll-thin ${open ? 'open' : ''}`} aria-hidden={!open} inert={!open}>
      <div style={{ display: 'flex', flexDirection: 'column', gap: 18 }}>
        <div>
          <span className="section-label">实时透明调度</span>
          <h2 style={{ margin: '2px 0 0', fontSize: 18, fontWeight: 600, letterSpacing: '-0.2px' }}>
            当前执行链路
          </h2>
        </div>

        <div className="trace-steps">
          {steps.map((s, i) => (
            <div key={i} className={`step ${s.status === 'active' ? 'active' : ''}`}>
              <Icon
                name={s.status === 'done' ? 'check_circle' : s.status === 'active' ? 'bolt' : s.status === 'warn' ? 'warning' : 'radio_button_unchecked'}
                size={18}
                style={{
                  marginTop: 1,
                  color:
                    s.status === 'done'
                      ? 'var(--success)'
                      : s.status === 'active'
                        ? 'var(--primary)'
                        : s.status === 'warn'
                          ? 'var(--warning)'
                          : 'var(--outline)',
                }}
              />
              <div style={{ minWidth: 0 }}>
                <div
                  className="step-title"
                  style={{ color: s.status === 'active' ? 'var(--primary)' : undefined }}
                >
                  {s.title}
                </div>
                <div className="step-sub">{s.detail}</div>
              </div>
            </div>
          ))}
        </div>

        <div className="latency-card">
          <div className="row between">
            <span className="f11 muted">实时吞吐波形</span>
            <span className="mono f11" style={{ color: 'var(--primary)' }}>
              {fmt1(lastWave)} tok/s
            </span>
          </div>
          <div className="latency-bars">
            {waveTail.map((x) => (
              <div
                key={x.i}
                className="latency-bar"
                style={{
                  height: `${Math.max(8, (x.v / maxL) * 100)}%`,
                  background: x.i === waveTail.length - 1 ? 'var(--primary)' : 'rgba(0,74,198,0.25)',
                }}
              />
            ))}
          </div>
        </div>

        <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
          <span className="section-label" style={{ marginBottom: 4 }}>
            事件流
          </span>
          {(snap?.traces ?? []).slice(0, 5).map((t) => (
            <div key={t.id} className="row gap6 f11" style={{ padding: '5px 0', borderBottom: '1px solid rgba(226,232,240,0.5)' }}>
              <span
                style={{
                  width: 5,
                  height: 5,
                  borderRadius: 999,
                  background:
                    t.status === 'done' ? 'var(--success)' : t.status === 'error' ? 'var(--error)' : 'var(--primary)',
                  flexShrink: 0,
                }}
              />
              <span
                style={{ flex: 1, minWidth: 0, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}
                title={t.detail}
              >
                {t.title}
              </span>
              {t.durationMs > 0 && <span className="mono muted">{t.durationMs}ms</span>}
              <span className="mono muted">{new Date(t.at).toLocaleTimeString('zh-CN', { hour12: false }).slice(0, 5)}</span>
            </div>
          ))}
          {(snap?.traces ?? []).length === 0 && <span className="f11 muted">暂无事件</span>}
        </div>
      </div>

      <div className="side-footer" style={{ marginTop: 12 }}>
        {nodes.length} 台设备 · LANHIVE v1.0
      </div>
    </aside>
  )
}
