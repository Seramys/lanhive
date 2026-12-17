import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { api, streamChat } from '../lib/api'
import type {
  CatalogModel,
  Deployment,
  HFRepo,
  ModelFile,
  Plan,
} from '../lib/types'
import { Icon } from '../components/Icon'
import { Modal } from '../components/Modal'
import { fmt, kindLabel } from '../lib/format'
import { messages } from '../lib/i18n'

type Scope = 'auto' | 'single' | 'split'

const STATUS_LABEL: Record<string, string> = {
  ready: '就绪',
  loading: '装载中',
  planning: '规划中',
  degraded: '降级',
  failed: '失败',
}

function statusColor(s: string) {
  if (s === 'ready') return 'var(--success)'
  if (s === 'loading' || s === 'degraded' || s === 'planning') return 'var(--warning)'
  return 'var(--error)'
}

export function Models({
  deployments,
  mode,
  onDeployed,
  onOpenDetail,
}: {
  deployments: Deployment[]
  mode: 'efficiency' | 'local'
  onDeployed: () => void
  onOpenDetail: (repo: string) => void
}) {
  // Fixed to Chinese here; the repository detail view carries the switch, since
  // that is where English model cards meet a Chinese UI.
  const t = useMemo(() => messages('zh'), [])
  const [catalog, setCatalog] = useState<CatalogModel[]>([])
  const [err, setErr] = useState<string | null>(null)
  const [busy, setBusy] = useState<string | null>(null)
  const [planFor, setPlanFor] = useState<CatalogModel | null>(null)
  // Trending models come from the Hub, so the directory shows what is popular
  // now rather than a list that was hard-coded when the app shipped.
  const [trending, setTrending] = useState<HFRepo[]>([])
  const [trendingOffline, setTrendingOffline] = useState(false)
  const [trendingLoading, setTrendingLoading] = useState(true)
  // Local weights are the other search source: the same box finds both, and a
  // local file opens the same kind of detail view as a Hub repository.
  const [localFiles, setLocalFiles] = useState<ModelFile[]>([])
  const [localDetail, setLocalDetail] = useState<ModelFile | null>(null)
  // Live Hub search. Results are cards shown in place of the browse lists, so
  // typing is the primary way to find a model and the result is what you see.
  const [search, setSearch] = useState('')
  const [results, setResults] = useState<HFRepo[]>([])
  const [searching, setSearching] = useState(false)
  const [searchErr, setSearchErr] = useState<string | null>(null)
  const seq = useRef(0)

  const refreshLocal = useCallback(() => {
    api
      .modelFiles()
      .then((r) => setLocalFiles(r.files ?? []))
      .catch(() => {
        /* a server without model management simply has none */
      })
  }, [])

  useEffect(() => {
    refreshLocal()
  }, [refreshLocal])

  useEffect(() => {
    api.catalog().then(setCatalog).catch((e) => setErr(String(e.message ?? e)))
  }, [])

  useEffect(() => {
    let alive = true
    api
      .trendingModels(24)
      .then((r) => {
        if (!alive) return
        setTrending(r.repos ?? [])
        setTrendingOffline(!!r.offline)
      })
      .catch(() => alive && setTrendingOffline(true))
      .finally(() => alive && setTrendingLoading(false))
    return () => {
      alive = false
    }
  }, [])

  // Debounced Hub search: the query drives what the page shows, the way a
  // search page works, instead of a button that reveals a list underneath.
  useEffect(() => {
    const q = search.trim()
    if (q.length < 2) {
      setResults([])
      setSearchErr(null)
      setSearching(false)
      return
    }
    const id = ++seq.current
    setSearching(true)
    setSearchErr(null)
    const t = window.setTimeout(() => {
      api
        .searchRepos(q, 24)
        .then((r) => {
          if (id === seq.current) setResults(r.repos ?? [])
        })
        .catch((e) => {
          if (id === seq.current) setSearchErr(String((e as Error).message ?? e))
        })
        .finally(() => {
          if (id === seq.current) setSearching(false)
        })
    }, 320)
    return () => window.clearTimeout(t)
  }, [search])

  const deployedByModel = useMemo(() => {    const m = new Map<string, Deployment[]>()
    for (const d of deployments) {
      const list = m.get(d.modelId) ?? []
      list.push(d)
      m.set(d.modelId, list)
    }
    return m
  }, [deployments])

  // In browse mode both lists are shown unfiltered; typing switches to search
  // mode, where the Hub results and the local files replace them.
  const filtered = catalog
  const filteredTrending = trending
  // Local files match on file name, model id and quantisation, so "deepseek"
  // or "q4" both find what is on disk.
  const localMatches = useMemo(() => {
    const q = search.trim().toLowerCase()
    if (q.length < 2) return []
    return localFiles.filter((f) => {
      const hay = `${f.name} ${f.modelId ?? ''} ${f.quant ?? ''}`.toLowerCase()
      return hay.includes(q)
    })
  }, [localFiles, search])

  async function deploy(m: CatalogModel) {
    setBusy(m.id)
    setErr(null)
    try {
      await api.deploy(m.id, undefined, mode)
      onDeployed()
    } catch (e) {
      setErr(String((e as Error).message ?? e))
    } finally {
      setBusy(null)
    }
  }

  const searchingMode = search.trim().length >= 2

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 18 }}>
      <div>
        <h1 className="h1">{t.modelsTitle}</h1>
        <p className="sub">{t.modelsSubtitle}</p>
      </div>

      {/* Search is the primary control, so it sits at the top and spans the
          page. Its results replace the browse lists below instead of appearing
          somewhere under them. */}
      <div className={`model-search ${searching ? 'is-busy' : ''}`}>
        <Icon name="search" size={17} className="muted" />
        <input
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          placeholder={t.modelsSearchPlaceholder}
          aria-label={t.modelsSearchPlaceholder}
        />
        {searching && <span className="model-search-spinner" aria-hidden />}
        {search && !searching && (
          <button className="model-search-clear" onClick={() => setSearch('')} aria-label="清空搜索">
            <Icon name="close" size={14} />
          </button>
        )}
      </div>

      {err && (
        <div style={{ padding: '10px 14px', borderRadius: 12, background: '#ffdad6', color: '#93000a', fontSize: 12 }}>
          {err}
        </div>
      )}

      {searchingMode ? (
        <>
          {/* Two sources, one interaction: a result is a card whether it comes
              from the Hub or from this machine, and opening either shows the
              same detail view. A group with no matches is not drawn at all. */}
          {results.length > 0 && (
            <section className="model-results">
              <div className="row between" style={{ marginBottom: 10 }}>
                <div>
                  <div className="f13 w600">{t.modelsFromHub}</div>
                  <div className="f11 muted">{results.length} {t.modelsRepoCount}</div>
                </div>
              </div>
              <div className="model-grid">
                {results.map((r, i) => (
                  <button
                    key={r.id}
                    className="model-card model-card-hf model-card-enter"
                    style={{ animationDelay: `${Math.min(i, 12) * 22}ms` }}
                    onClick={() => onOpenDetail(r.id)}
                  >
                    <div className="row between" style={{ alignItems: 'flex-start', gap: 8 }}>
                      <span className="model-card-name">{r.name}</span>
                      <span className="pill" style={{ fontSize: 10 }}>
                        GGUF
                      </span>
                    </div>
                    <div className="f11 muted model-card-author">{r.id}</div>
                    <div className="model-card-foot">
                      <span className="mono">{fmt(r.downloads)} 下载</span>
                      <span>{r.likes} 赞</span>
                      {r.updated && <span>{r.updated.slice(0, 10)}</span>}
                    </div>
                  </button>
                ))}
              </div>
            </section>
          )}

          {localMatches.length > 0 && (
            <section className="model-results">
              <div className="row between" style={{ marginBottom: 10 }}>
                <div>
                  <div className="f13 w600">{t.modelsLocal}</div>
                  <div className="f11 muted">{localMatches.length} {t.modelsLocalSub}</div>
                </div>
              </div>
              <div className="model-grid">
                {localMatches.map((f, i) => (
                  <button
                    key={f.name}
                    className="model-card model-card-hf model-card-enter"
                    style={{ animationDelay: `${Math.min(i, 12) * 22}ms` }}
                    onClick={() => setLocalDetail(f)}
                  >
                    <div className="row between" style={{ alignItems: 'flex-start', gap: 8 }}>
                      <span className="model-card-name">{f.name.replace(/\.gguf$/i, '')}</span>
                      {f.quant && (
                        <span className="pill pill-primary" style={{ fontSize: 10 }}>
                          {f.quant}
                        </span>
                      )}
                    </div>
                    <div className="f11 muted model-card-author">{f.path}</div>
                    <div className="model-card-foot">
                      <span className="mono">{f.sizeGb.toFixed(2)} GB</span>
                      <span>已下载</span>
                      {f.lastUsed && <span>{f.lastUsed.slice(0, 10)}</span>}
                    </div>
                  </button>
                ))}
              </div>
            </section>
          )}

          {!searching && !searchErr && results.length === 0 && localMatches.length === 0 && (
            <div className="f11 muted" style={{ padding: '24px 0' }}>
              {t.modelsNoMatch}
            </div>
          )}
          {searchErr && <div className="f11" style={{ color: 'var(--error)' }}>{searchErr}</div>}
        </>
      ) : (
        <>
          {/* Popular on the Hub, refreshed from the API on every load. */}
          <section>
            <div className="row between" style={{ marginBottom: 10 }}>
              <div>
                <div className="f13 w600">{t.modelsTrending}</div>
                <div className="f11 muted">
                  {t.modelsTrendingSub} · {trendingLoading ? t.commonLoading : trendingOffline ? 'offline' : `${trending.length} ${t.modelsRepoCount}`}
                </div>
              </div>
            </div>
            {filteredTrending.length > 0 && (
              <div className="model-grid">
                {filteredTrending.map((r) => (
                  <button key={r.id} className="model-card model-card-hf" onClick={() => onOpenDetail(r.id)}>
                    <div className="row between" style={{ alignItems: 'flex-start', gap: 8 }}>
                      <span className="model-card-name">{r.name}</span>
                      <span className="pill" style={{ fontSize: 10 }}>
                        GGUF
                      </span>
                    </div>
                    <div className="f11 muted model-card-author">{r.id}</div>
                    <div className="model-card-foot">
                      <span className="mono">{fmt(r.downloads)} 下载</span>
                      <span>{r.likes} 赞</span>
                      {r.updated && <span>{r.updated.slice(0, 10)}</span>}
                    </div>
                  </button>
                ))}
              </div>
            )}
          </section>

          {/* The curated catalog: has architecture detail, so the planner can
              reason about it. Kept below the live list. */}
          <section>
        <div className="row between" style={{ marginBottom: 10 }}>
          <div>
            <div className="f13 w600">{t.modelsBuiltin}</div>
            <div className="f11 muted">{t.modelsBuiltinSub}</div>
          </div>
        </div>
        <div className="model-grid">
          {filtered.map((m) => {
            const live = deployedByModel.get(m.id) ?? []
            const ready = live.filter((d) => d.status === 'ready')
            return (
              <div key={m.id} className="model-card">
                <div className="row between" style={{ alignItems: 'flex-start', gap: 8 }}>
                  <div className="row gap6" style={{ alignItems: 'center' }}>
                    <span className="model-card-name">{m.name}</span>
                    {m.arch === 'moe' && (
                      <span className="pill pill-warning" style={{ fontSize: 10 }}>
                        MoE
                      </span>
                    )}
                  </div>
                  <span className="mono f11 muted">{m.license}</span>
                </div>
                <div className="f11 muted">
                  {m.family} · {m.paramsB}B · {m.layers} 层 · {Math.round(m.contextLen / 1024)}K 上下文
                </div>
                <p className="f11 muted model-card-desc">{m.description}</p>
                <div className="model-card-foot">
                  <span>
                    <span className="mono" style={{ color: 'var(--on-surface)' }}>{m.fileGB}</span> GB
                  </span>
                  <span title="按模型最大上下文计算的理论值；实际部署按设置里的上下文分配">
                    KV 上限 <span className="mono">{m.kvCacheGB}</span> GB
                  </span>
                  <span className="mono">{(m.downloads / 1e6).toFixed(1)}M 下载</span>
                </div>
                <div className="row gap8" style={{ marginTop: 2 }}>
                  <button className="fire fire-ghost" style={{ flex: 1, padding: '8px 12px' }} onClick={() => setPlanFor(m)}>
                    查看规划
                  </button>
                  <button
                    className="fire fire-primary"
                    style={{ flex: 1, padding: '8px 12px' }}
                    disabled={busy === m.id}
                    onClick={() => deploy(m)}
                  >
                    {busy === m.id ? '部署中…' : ready.length ? '再部署' : '部署'}
                  </button>
                </div>
                {live.length > 0 && (
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 4, marginTop: 2 }}>
                    {live.map((d) => (
                      <div key={d.id} className="row between f11" style={{ color: 'var(--on-surface-variant)' }}>
                        <span className="row gap6">
                          <span
                            style={{
                              width: 6,
                              height: 6,
                              borderRadius: 999,
                              background: statusColor(d.status),
                            }}
                          />
                          {kindLabel(d.kind)}
                        </span>
                        <span className="mono">
                          {d.status === 'ready' ? `${d.tokps} t/s` : STATUS_LABEL[d.status] ?? d.status}
                        </span>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            )
          })}
        </div>
          </section>
        </>
      )}

      {planFor && <PlanModal model={planFor} mode={mode} onClose={() => setPlanFor(null)} onDeployed={onDeployed} />}
            {localDetail && <LocalModelModal file={localDetail} onClose={() => setLocalDetail(null)} />}
    </div>
  )
}


function PlanModal({
  model,
  mode,
  onClose,
  onDeployed,
}: {
  model: CatalogModel
  mode: 'efficiency' | 'local'
  onClose: () => void
  onDeployed: () => void
}) {
  const [quant, setQuant] = useState(model.defaultQuant)
  // auto   -> planner picks, and every machine that fits gets a copy
  // single -> exactly one copy (tier 2, replicas capped at 1)
  // split  -> one model sliced across machines (tier 5)
  const [scope, setScope] = useState<Scope>('auto')
  const tier = scope === 'split' ? 5 : scope === 'single' ? 2 : 0
  const singleReplica = scope === 'single' 
  const [plan, setPlan] = useState<Plan | null>(null)
  const [err, setErr] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  // Switching quant fast can resolve plans out of order; only the latest
  // request may update what the modal shows.
  const reqId = useRef(0)

  useEffect(() => {
    const id = ++reqId.current
    setPlan(null)
    setErr(null)
    api
      .plan(model.id, quant, mode, tier, singleReplica)
      .then((p) => {
        if (id === reqId.current) setPlan(p)
      })
      .catch((e) => {
        if (id === reqId.current) setErr(String((e as Error).message ?? e))
      })
  }, [model.id, quant, mode, tier, singleReplica])

  async function deploy() {
    setBusy(true)
    try {
      await api.deploy(model.id, quant, mode, tier, singleReplica)
      onDeployed()
      onClose()
    } catch (e) {
      setErr(String((e as Error).message ?? e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal title={`${model.name} · 五级规划`} subtitle="部署前先看清每一条路径的预计速度与代价" onClose={onClose}>
      <div className="row gap8" style={{ flexWrap: 'wrap', marginBottom: 16 }}>
        <span className="section-label">量化</span>
        {model.quants.map((q) => (
          <button
            key={q.name}
            className={`chip ${quant === q.name ? 'active' : ''}`}
            onClick={() => setQuant(q.name)}
          >
            {q.name}
          </button>
        ))}
      </div>

      <div className="row gap8" style={{ flexWrap: 'wrap', marginBottom: 16 }}>
        <span className="section-label">部署范围</span>
        {[
          { v: 'auto', label: '自动（最快）', hint: '规划器按预计速度选，能装下的机器都放一份' },
          { v: 'single', label: '单副本', hint: '只在一台机器上放一份，其余机器闲置' },
          { v: 'split', label: '多机切分', hint: '一个模型切开、多台接力，需万兆' },
        ].map((o) => (
          <button
            key={o.v}
            className={`chip ${scope === o.v ? 'active' : ''}`}
            onClick={() => setScope(o.v as Scope)}
            title={o.hint}
            aria-pressed={scope === o.v}
          >
            {o.label}
          </button>
        ))}
      </div>

      {err && <div style={{ padding: 10, borderRadius: 10, background: '#ffdad6', color: '#93000a', fontSize: 12 }}>{err}</div>}

      {!plan && !err && <div className="f12 muted">计算中…</div>}

      {plan && (
        <>
          <div className="row gap12 f11 muted" style={{ marginBottom: 14 }}>
            <span>
              权重 <span className="mono" style={{ color: 'var(--on-surface)' }}>{plan.fileGB}</span> GB
            </span>
            <span>
              KV <span className="mono" style={{ color: 'var(--on-surface)' }}>{plan.kvCacheGB}</span> GB
            </span>
            <span>模式 {plan.mode === 'local' ? '本地隐私' : '效率协同'}</span>
          </div>

          <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
            {plan.options.map((o) => {
              const chosen = o.viable && o.tier === plan.chosen.tier
              return (
                <div
                  key={o.tier}
                  style={{
                    display: 'flex',
                    alignItems: 'center',
                    gap: 12,
                    padding: '11px 14px',
                    borderRadius: 12,
                    border: `1px solid ${chosen ? 'rgba(0,74,198,0.45)' : 'rgba(226,232,240,0.8)'}`,
                    background: chosen ? 'rgba(0,74,198,0.04)' : o.viable ? '#fff' : 'rgba(248,250,252,0.6)',
                  }}
                >
                  <span
                    className="mono f11"
                    style={{
                      width: 22,
                      height: 22,
                      borderRadius: 6,
                      display: 'grid',
                      placeItems: 'center',
                      background: chosen ? 'var(--primary)' : 'var(--surface-container)',
                      color: chosen ? '#fff' : 'var(--on-surface-variant)',
                      flexShrink: 0,
                    }}
                  >
                    L{o.tier}
                  </span>
                  <div style={{ flex: 1, minWidth: 0 }}>
                    <div className="row gap6">
                      <span className="f13 w600" style={{ opacity: o.viable ? 1 : 0.55 }}>
                        {kindLabel(o.kind)}
                      </span>
                      {chosen && <span className="pill pill-primary" style={{ fontSize: 10 }}>最优</span>}
                    </div>
                    <div className="f11 muted" style={{ marginTop: 1 }}>
                      {o.viable ? o.note || o.reason : o.reason}
                    </div>
                  </div>
                  <div style={{ textAlign: 'right', flexShrink: 0 }}>
                    <div className="mono f13" style={{ color: o.viable ? 'var(--primary)' : 'var(--outline)' }}>
                      {o.viable ? `${o.tokps} t/s` : '—'}
                    </div>
                    {o.viable && o.replicas > 1 && <div className="f11 muted">{o.replicas} 副本</div>}
                  </div>
                </div>
              )
            })}
          </div>

          <div className="row gap8" style={{ marginTop: 18, justifyContent: 'flex-end' }}>
            <button className="fire fire-ghost" onClick={onClose} style={{ padding: '9px 16px' }}>
              取消
            </button>
            <button
              className="fire fire-primary"
              disabled={!plan.chosen.viable || busy}
              onClick={deploy}
              style={{ padding: '9px 18px', opacity: plan.chosen.viable ? 1 : 0.5 }}
            >
              {busy ? '部署中…' : plan.chosen.viable ? `部署 · ${kindLabel(plan.chosen.kind)}` : '无法部署'}
            </button>
          </div>
        </>
      )}
    </Modal>
  )
}

/** Tiny inline playground used by the chat pane; exported for reuse. */
export function ChatProbe({ model }: { model: string }) {
  const [text, setText] = useState('')
  const [out, setOut] = useState('')
  const [route, setRoute] = useState<{ node: string; reason: string } | null>(null)
  const [running, setRunning] = useState(false)
  const abortRef = useRef<AbortController | null>(null)

  // Abort an in-flight stream when the pane unmounts (page switch, route
  // change) so the reader cannot keep writing into a dead component.
  useEffect(() => () => abortRef.current?.abort(), [])

  async function send() {
    if (!text.trim() || running) return
    abortRef.current?.abort()
    const ctl = new AbortController()
    abortRef.current = ctl
    setRunning(true)
    setOut('')
    setRoute(null)
    try {
      await streamChat(
        model,
        [{ role: 'user', content: text }],
        160,
        {
          onRoute: (n, reason) => setRoute({ node: n, reason }),
          onDelta: (d) => setOut((p) => p + d),
          onError: (e) => setOut((p) => p + `\n[错误] ${e}`),
        },
        ctl.signal,
      )
    } catch (e) {
      if (!ctl.signal.aborted) {
        setOut((p) => p + `\n[错误] ${String((e as Error).message ?? e)}`)
      }
    } finally {
      if (abortRef.current === ctl) {
        abortRef.current = null
        setRunning(false)
      }
    }
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
      <div className="row gap8">
        <input
          value={text}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => e.key === 'Enter' && send()}
          placeholder={`向 ${model} 提问…`}
          aria-label={`向 ${model} 提问`}
          style={{ flex: 1, padding: '8px 12px', borderRadius: 10, border: '1px solid var(--outline-variant)', fontSize: 12 }}
        />
        <button className="fire fire-primary" onClick={send} disabled={running}>
          {running ? '生成中' : '发送'}
        </button>
      </div>
      {route && (
        <div className="f11 muted">
          路由 → <span className="mono">{route.node || '—'}</span> · {route.reason}
        </div>
      )}
      {out && (
        <div
          style={{
            padding: 12,
            borderRadius: 12,
            background: 'var(--surface-container-low)',
            fontSize: 12,
            lineHeight: '19px',
            whiteSpace: 'pre-wrap',
            maxHeight: 220,
            overflowY: 'auto',
          }}
        >
          {out}
        </div>
      )}
    </div>
  )
}

/** LocalModelModal is the detail view for a file already on this machine. It
 *  mirrors ModelDetail so a local model and a Hub repository feel like the
 *  same kind of thing: both are a model you can look at and act on. */
function LocalModelModal({ file, onClose }: { file: ModelFile; onClose: () => void }) {
  const [deleting, setDeleting] = useState(false)
  const [err, setErr] = useState<string | null>(null)

  async function remove() {
    if (!window.confirm(`删除 ${file.name}？文件会从磁盘移除。`)) return
    setDeleting(true)
    setErr(null)
    try {
      await api.deleteModel(file.name)
      onClose()
    } catch (e) {
      setErr(String((e as Error).message ?? e))
    } finally {
      setDeleting(false)
    }
  }

  return (
    <Modal title={file.name} subtitle="本机模型文件" onClose={onClose} width={720}>
      {err && <div style={{ padding: 10, borderRadius: 10, background: '#ffdad6', color: '#93000a', fontSize: 12 }}>{err}</div>}
      <div className="repo-detail">
        <div className="hf-meta">
          {file.quant && <span className="pill pill-primary">{file.quant}</span>}
          <span className="pill">GGUF</span>
          <span className="f11 muted">{file.sizeGb.toFixed(2)} GB</span>
          {file.lastUsed && <span className="f11 muted">最近使用 {file.lastUsed.slice(0, 10)}</span>}
        </div>
        {file.modelId && (
          <div className="f11 muted">
            模型标识 <span className="mono">{file.modelId}</span>
          </div>
        )}
        <div className="f11 muted">
          路径 <span className="mono" style={{ wordBreak: 'break-all' }}>{file.path}</span>
        </div>
        <div className="row gap8" style={{ marginTop: 4 }}>
          <button className="fire fire-ghost" onClick={remove} disabled={deleting}>
            {deleting ? '删除中…' : '删除文件'}
          </button>
        </div>
      </div>
    </Modal>
  )
}
