import { useMemo, useState } from 'react'
import { api } from '../lib/api'
import type { Deployment, Snapshot, Trace } from '../lib/types'
import { ChatProbe } from './Models'
import { Icon } from '../components/Icon'
import { fmt, kindLabel } from '../lib/format'

export function Routes({ snap, deployments }: { snap: Snapshot | null; deployments: Deployment[] }) {
  const [err, setErr] = useState<string | null>(null)
  const ready = deployments.filter((d) => d.status === 'ready')

  const routes = useMemo(() => (snap?.traces ?? []).filter((t) => t.kind === 'route').slice(0, 24), [snap])
  const active = ready[0]?.modelId ?? ''

  async function undeploy(id: string) {
    setErr(null)
    try {
      await api.undeploy(id)
    } catch (e) {
      setErr(String((e as Error).message ?? e))
    }
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <div>
        <h1 className="h1">网关路由</h1>
        <p className="sub">所有请求都从这里进入，按在飞 token 负载、会话粘性（KV 前缀复用）与实测吞吐选择副本</p>
      </div>

      {err && (
        <div style={{ padding: 10, borderRadius: 10, background: '#ffdad6', color: '#93000a', fontSize: 12 }}>
          {err}
        </div>
      )}

      <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(160px, 1fr))', gap: 10 }}>
        <Stat label="路由延迟" value={`${snap?.stats.routeLatencyMs ?? 0} ms`} accent="var(--primary)" />
        <Stat label="会话粘性命中" value={`${Math.round((snap?.stats.kvHitRate ?? 0) * 100)}%`} accent="var(--tertiary)" />
        <Stat label="今日请求" value={String(snap?.stats.requestsToday ?? 0)} accent="var(--secondary)" />
        <Stat label="今日 tokens" value={fmt(snap?.stats.tokensToday ?? 0)} accent="var(--success)" />
      </div>

      <div style={{ padding: 16, borderRadius: 16, border: '1px solid rgba(226,232,240,0.8)', background: '#fff' }}>
        <div className="row between" style={{ marginBottom: 10 }}>
          <div className="f13 w600">实时探测</div>
          <span className="f11 muted">直接走 OpenAI 兼容网关</span>
        </div>
        {ready.length === 0 ? (
          <div className="f12 muted">没有就绪的副本。先在「模型目录」部署。</div>
        ) : (
          <ChatProbe model={active || ready[0].modelId} />
        )}
      </div>

      <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
        <div className="section-label">副本池</div>
        {ready.length === 0 && <div className="f12 muted">暂无就绪副本。</div>}
        {ready.map((d) => (
          <div
            key={d.id}
            style={{
              padding: '12px 14px',
              borderRadius: 12,
              border: '1px solid rgba(226,232,240,0.8)',
              background: '#fff',
              display: 'flex',
              alignItems: 'center',
              gap: 12,
            }}
          >
            <span style={{ width: 8, height: 8, borderRadius: 999, background: 'var(--success)' }} />
            <div style={{ flex: 1, minWidth: 0 }}>
              <div className="f13 w600">{d.modelName}</div>
              <div className="f11 muted">
                {kindLabel(d.kind)} · {d.quant} ·{' '}
                {d.kind === 'split'
                  ? d.nodes.join(' + ')
                  : d.replicaNodes && d.replicaNodes.length > 1
                    ? `${d.replicaNodes.length} 个副本 (${d.replicaNodes.join(', ')})`
                    : d.nodes[0]}
              </div>
            </div>
            <div style={{ textAlign: 'right' }}>
              <div className="mono f13" style={{ color: 'var(--primary)' }}>
                {d.tokps} t/s
              </div>
              <div className="f11 muted">
                {d.requests} 请求 · {fmt(d.tokens)} tok
              </div>
            </div>
            <button
              className="rail-btn"
              title="下线"
              aria-label={`下线 ${d.modelName}`}
              onClick={() => undeploy(d.id)}
              style={{ color: 'var(--outline)' }}
            >
              <Icon name="power_settings_new" size={16} />
            </button>
          </div>
        ))}
      </div>

      <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
        <div className="section-label">路由日志</div>
        {routes.length === 0 && <div className="f12 muted">还没有请求经过网关。</div>}
        {routes.map((t) => <TraceRow key={t.id} t={t} />)}
      </div>
    </div>
  )
}

function Stat({ label, value, accent }: { label: string; value: string; accent: string }) {
  return (
    <div style={{ padding: 14, borderRadius: 14, background: '#fff', border: '1px solid rgba(226,232,240,0.8)' }}>
      <div className="mono" style={{ fontSize: 20, fontWeight: 600, color: accent, letterSpacing: '-0.4px' }}>
        {value}
      </div>
      <div className="f11 muted" style={{ marginTop: 2 }}>
        {label}
      </div>
    </div>
  )
}

function TraceRow({ t }: { t: Trace }) {
  const color =
    t.status === 'done' ? 'var(--success)' : t.status === 'active' ? 'var(--primary)' : t.status === 'error' ? 'var(--error)' : 'var(--outline)'
  return (
    <div className="row gap8" style={{ padding: '9px 12px', borderRadius: 10, background: 'var(--surface-container-low)' }}>
      <span style={{ width: 6, height: 6, borderRadius: 999, background: color, flexShrink: 0 }} />
      <div style={{ flex: 1, minWidth: 0 }}>
        <div className="f12 w600">{t.title}</div>
        <div className="f11 muted">{t.detail}</div>
      </div>
      <span className="mono f11 muted">{new Date(t.at).toLocaleTimeString('zh-CN', { hour12: false })}</span>
    </div>
  )
}

