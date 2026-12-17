import { useEffect, useRef, useState } from 'react'
import { api } from '../lib/api'
import type { CatalogModel, Plan } from '../lib/types'
import { Icon } from '../components/Icon'
import { Select } from '../components/Select'

const TIER_META: Record<string, { icon: string; color: string; short: string }> = {
  quant: { icon: 'compress', color: 'var(--success)', short: '第 1 级' },
  single: { icon: 'memory', color: 'var(--primary)', short: '第 2 级' },
  offload: { icon: 'swap_vert', color: 'var(--tertiary)', short: '第 3 级' },
  ssd: { icon: 'hard_drive', color: 'var(--secondary)', short: '第 4 级' },
  split: { icon: 'account_tree', color: 'var(--warning)', short: '第 5 级' },
}

const TIER_INTRO = [
  { tier: 1, kind: 'quant', title: '降量化', desc: '换更小的量化让模型塞进单机。几乎总是先试这一步。' },
  { tier: 2, kind: 'single', title: '单机全量', desc: '一整份模型驻留一张卡或一台机器，零跨机通信。' },
  { tier: 3, kind: 'offload', title: 'GPU+CPU 卸载', desc: '部分层上卡，其余走内存。千兆网络下常胜过跨机切分。' },
  { tier: 4, kind: 'ssd', title: 'SSD 流式', desc: 'MoE 按需读取激活专家，让超大模型单机也能跑，速度慢。' },
  { tier: 5, kind: 'split', title: '跨机切分', desc: '多台机器各扛一段层。只有万兆以上链路才值得。' },
]

export function Planner({ mode }: { mode: 'efficiency' | 'local' }) {
  const [catalog, setCatalog] = useState<CatalogModel[]>([])
  const [modelId, setModelId] = useState('')
  const [quant, setQuant] = useState('')
  const [plan, setPlan] = useState<Plan | null>(null)
  const [err, setErr] = useState<string | null>(null)
  const [loading, setLoading] = useState(false)
  // Responses can arrive out of order when the user switches model/quant fast;
  // only the request started last is allowed to touch state.
  const reqId = useRef(0)

  useEffect(() => {
    api.catalog().then((c) => {
      setCatalog(c)
      if (c.length) {
        setModelId(c[0].id)
        setQuant(c[0].defaultQuant)
      }
    })
  }, [])

  useEffect(() => {
    if (!modelId) return
    const id = ++reqId.current
    setLoading(true)
    setErr(null)
    api
      .plan(modelId, quant || undefined, mode)
      .then((p) => {
        if (id === reqId.current) setPlan(p)
      })
      .catch((e) => {
        if (id === reqId.current) setErr(String((e as Error).message ?? e))
      })
      .finally(() => {
        if (id === reqId.current) setLoading(false)
      })
  }, [modelId, quant, mode])

  const model = catalog.find((m) => m.id === modelId)

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <div>
        <h1 className="h1">五级规划器</h1>
        <p className="sub">
          同一个模型，五条部署路径。Lanhive 逐级比较预计速度，选出最优的那一条
          {mode === 'local' ? '（当前为本地隐私模式：跨机切分已禁用）' : ''}
        </p>
      </div>

      <div className="row gap8" style={{ flexWrap: 'wrap' }}>
        <Select
          value={modelId}
          onChange={(v) => {
            setModelId(v)
            const m = catalog.find((c) => c.id === v)
            if (m) setQuant(m.defaultQuant)
          }}
          options={catalog.map((m) => ({ value: m.id, label: m.name }))}
          ariaLabel="选择模型"
          width={220}
        />
        {model?.quants.map((q) => (
          <button key={q.name} className={`chip ${quant === q.name ? 'active' : ''}`} onClick={() => setQuant(q.name)}>
            {q.name}
          </button>
        ))}
      </div>

      {err && <div style={{ padding: 10, borderRadius: 10, background: '#ffdad6', color: '#93000a', fontSize: 12 }}>{err}</div>}

      <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(320px, 1fr))', gap: 14 }}>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
          {TIER_INTRO.map((t) => {
            const opt = plan?.options.find((o) => o.tier === t.tier)
            const meta = TIER_META[t.kind]
            const chosen = !!opt && opt.viable && plan?.chosen.tier === opt.tier
            return (
              <div
                key={t.tier}
                style={{
                  padding: 14,
                  borderRadius: 14,
                  border: `1px solid ${chosen ? 'rgba(0,74,198,0.5)' : 'rgba(226,232,240,0.8)'}`,
                  background: chosen ? 'rgba(0,74,198,0.04)' : '#fff',
                  display: 'flex',
                  gap: 12,
                  opacity: loading ? 0.6 : 1,
                  transition: 'all 200ms ease-out',
                }}
              >
                <div
                  style={{
                    width: 34,
                    height: 34,
                    borderRadius: 10,
                    display: 'grid',
                    placeItems: 'center',
                    background: chosen ? 'var(--primary)' : 'var(--surface-container)',
                    color: chosen ? '#fff' : meta.color,
                    flexShrink: 0,
                  }}
                >
                  <Icon name={meta.icon} size={18} />
                </div>
                <div style={{ flex: 1, minWidth: 0 }}>
                  <div className="row between">
                    <span className="f13 w600">
                      {meta.short} · {t.title}
                      {chosen && (
                        <span className="pill pill-primary" style={{ fontSize: 10, marginLeft: 6 }}>
                          最优
                        </span>
                      )}
                    </span>
                    <span
                      className="mono f13"
                      style={{ color: opt?.viable ? 'var(--primary)' : 'var(--outline)', flexShrink: 0 }}
                    >
                      {opt?.viable ? `${opt.tokps} t/s` : '—'}
                    </span>
                  </div>
                  <div className="f11 muted" style={{ marginTop: 2, lineHeight: '16px' }}>
                    {opt?.viable ? opt.note || t.desc : opt?.reason || t.desc}
                  </div>
                  {opt?.viable && (opt.ttftMs ?? 0) > 0 && (
                    <div className="f11 mono muted" style={{ marginTop: 3 }}>
                      首 token {Math.round(opt.ttftMs ?? 0)} ms · 满载 {opt.batchTokps ?? opt.tokps} t/s
                    </div>
                  )}
                </div>
              </div>
            )
          })}
        </div>

        <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
          <div style={{ padding: 16, borderRadius: 16, border: '1px solid rgba(226,232,240,0.8)', background: '#fff' }}>
            <div className="section-label" style={{ marginBottom: 8 }}>
              静态体检
            </div>
            {model ? (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                <Row k="参数量" v={`${model.paramsB}B${model.arch === 'moe' ? ` (MoE · ${model.activeExperts}/${model.experts} 激活)` : ''}`} />
                <Row k="层数" v={String(model.layers)} />
                <Row k="上下文" v={`${Math.round(model.contextLen / 1024)}K`} />
                <Row k="权重体积" v={`${plan?.fileGB ?? model.fileGB} GB (${quant})`} />
                <Row k="KV 缓存" v={`${plan?.kvCacheGB ?? model.kvCacheGB} GB @ 满上下文`} />
              </div>
            ) : (
              <div className="f12 muted">加载中…</div>
            )}
          </div>

          <div style={{ padding: 16, borderRadius: 16, border: '1px solid rgba(226,232,240,0.8)', background: '#fff' }}>
            <div className="section-label" style={{ marginBottom: 8 }}>
              规划结论
            </div>
            {loading ? (
              <div className="f12 muted">计算中…</div>
            ) : plan?.chosen.viable ? (
              <div>
                <div className="f13 w600" style={{ color: 'var(--primary)' }}>
                  第 {plan.chosen.tier} 级 · {plan.chosen.label}
                </div>
                <div className="f11 muted" style={{ marginTop: 3, lineHeight: '17px' }}>
                  {plan.chosen.reason}
                </div>
                <div className="row gap12 f11 muted" style={{ marginTop: 10 }}>
                  <span>
                    预计 <span className="mono" style={{ color: 'var(--on-surface)' }}>{plan.chosen.tokps}</span> tok/s
                  </span>
                  <span>
                    副本 <span className="mono" style={{ color: 'var(--on-surface)' }}>{plan.chosen.replicas}</span>
                  </span>
                  <span>
                    节点 <span className="mono" style={{ color: 'var(--on-surface)' }}>{plan.chosen.nodes?.length ?? 0}</span>
                  </span>
                </div>
              </div>
            ) : (
              <div className="f12" style={{ color: 'var(--error)' }}>
                {err ?? plan?.chosen.reason ?? '暂无规划结果'}
              </div>
            )}
          </div>

          <div style={{ padding: 16, borderRadius: 16, border: '1px solid rgba(226,232,240,0.8)', background: 'var(--surface-container-low)' }}>
            <div className="section-label" style={{ marginBottom: 6 }}>
              为什么不是「一装不下就切分」
            </div>
            <p className="f11 muted" style={{ margin: 0, lineHeight: '17px' }}>
              跨机切分每个 token 都要在节点间传激活值，千兆链路的往返延迟会直接吃掉收益；而 CPU 卸载、降量化、SSD 流式往往更简单也更快。规划器把五条路径都算一遍，只推最优的那条。
            </p>
          </div>
        </div>
      </div>
    </div>
  )
}

function Row({ k, v }: { k: string; v: string }) {
  return (
    <div className="row between f12">
      <span className="muted">{k}</span>
      <span className="mono" style={{ color: 'var(--on-surface)' }}>
        {v}
      </span>
    </div>
  )
}
