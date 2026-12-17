import { useEffect, useMemo, useRef, useState } from 'react'
import { api } from '../lib/api'
import type { HFCandidate, HFDetail, ModelProgress } from '../lib/types'
import { renderMarkdown } from '../lib/md'

interface Props {
  repo: string
  onClose: () => void
}

export function ModelDetail({ repo, onClose }: Props) {
  const [detail, setDetail] = useState<HFDetail | null>(null)
  const [err, setErr] = useState<string | null>(null)
  const [tab, setTab] = useState<'card' | 'files'>('card')
  const [saveDir, setSaveDir] = useState('')
  const [progress, setProgress] = useState<Record<string, ModelProgress>>({})
  const [fullReadme, setFullReadme] = useState<string | null>(null)
  const [loadingReadme, setLoadingReadme] = useState(false)

  // Translation state: SSE stream of paragraph chunks from the cluster model.
  const [translated, setTranslated] = useState<string | null>(null)
  const [translating, setTranslating] = useState(false)
  const [translateErr, setTranslateErr] = useState<string | null>(null)
  const [showOriginal, setShowOriginal] = useState(false)
  const transAbort = useRef<AbortController | null>(null)

  useEffect(() => {
    let alive = true
    setDetail(null)
    setErr(null)
    setTranslated(null)
    setFullReadme(null)
    api
      .repoDetail(repo)
      .then((d) => alive && setDetail(d))
      .catch((e) => alive && setErr(String((e as Error).message ?? e)))
    return () => {
      alive = false
    }
  }, [repo])

  useEffect(() => {
    const running = Object.keys(progress).filter((k) => progress[k]?.running)
    if (running.length === 0) return
    const t = window.setInterval(async () => {
      const next: Record<string, ModelProgress> = {}
      for (const name of running) {
        try {
          next[name] = await api.modelProgress(name)
        } catch {
          /* keep previous */
        }
      }
      setProgress((p) => ({ ...p, ...next }))
    }, 1000)
    return () => window.clearInterval(t)
  }, [progress])

  // Stop the translate stream when the page closes.
  useEffect(() => () => transAbort.current?.abort(), [])

  // This page replaces the model directory in the same scrolling <main>, so
  // reset that container's scroll: opening a detail must start at the top, not
  // wherever the grid happened to be when the card was clicked.
  useEffect(() => {
    document.querySelector('main.main')?.scrollTo({ top: 0 })
  }, [repo])

  async function loadFullReadme() {
    setLoadingReadme(true)
    try {
      const r = await api.repoReadme(repo)
      setFullReadme(r.readme)
    } catch (e) {
      setErr(String((e as Error).message ?? e))
    } finally {
      setLoadingReadme(false)
    }
  }

  async function translate() {
    if (translating) return
    setTranslating(true)
    setTranslateErr(null)
    setTranslated('')
    setShowOriginal(false)
    const ac = new AbortController()
    transAbort.current = ac
    try {
      const res = await fetch('/api/translate', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ repo }),
        signal: ac.signal,
      })
      if (!res.ok || !res.body) {
        const txt = await res.text().catch(() => '')
        let msg = txt
        try {
          msg = JSON.parse(txt).error ?? txt
        } catch {
          /* raw */
        }
        throw new Error(msg || `HTTP ${res.status}`)
      }
      const reader = res.body.getReader()
      const dec = new TextDecoder()
      let buf = ''
      for (;;) {
        const { value, done } = await reader.read()
        if (done) break
        buf += dec.decode(value, { stream: true })
        const frames = buf.split('\n\n')
        buf = frames.pop() ?? ''
        for (const frame of frames) {
          const lines = frame.split('\n')
          const ev = lines.find((l) => l.startsWith('event:'))?.slice(6).trim()
          const data = lines.find((l) => l.startsWith('data:'))?.slice(5).trim()
          if (!ev || !data) continue
          if (ev === 'delta') {
            const j = JSON.parse(data) as { text: string }
            setTranslated((t) => (t ?? '') + j.text + '\n\n')
          } else if (ev === 'error') {
            const j = JSON.parse(data) as { error: string }
            throw new Error(j.error)
          } else if (ev === 'done') {
            setTranslating(false)
            return
          }
        }
      }
    } catch (e) {
      if ((e as Error).name !== 'AbortError') {
        setTranslateErr(String((e as Error).message ?? e))
      }
    } finally {
      setTranslating(false)
      transAbort.current = null
    }
  }

  async function download(c: HFCandidate) {
    setErr(null)
    try {
      await api.downloadModel(c.url, c.file, saveDir.trim() || undefined)
      setProgress((p) => ({ ...p, [c.file]: { running: true, done: false, received: 0, total: c.size, percent: 0 } }))
    } catch (e) {
      setErr(String((e as Error).message ?? e))
    }
  }

  const readmeText = fullReadme ?? detail?.readme ?? ''
  const rendered = useMemo(() => {
    if (translated && !showOriginal) return renderMarkdown(translated)
    if (readmeText) return renderMarkdown(readmeText)
    return ''
  }, [translated, showOriginal, readmeText])

  const parts = (detail?.id ?? repo).split('/')
  const name = parts.pop() ?? repo
  // HF sometimes omits the author field on the API response; the id always
  // carries it, and using it directly once showed "unsloth/unsloth/…".
  const author = parts.length ? parts.join('/') : repo.split('/')[0]
  const initials = name.slice(0, 2).toUpperCase()

  return (
    <div className="mdetail">
      {/* Identity header — the Hub's title row, in this app's tokens */}
      <header className="mdetail-head">
        <button className="fire fire-ghost mdetail-back" onClick={onClose} aria-label="返回模型目录">
<svg width="14" height="14" viewBox="0 0 24 24" fill="none" aria-hidden><path d="M19 12H5m0 0 6-6m-6 6 6 6" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round"/></svg>
          返回
        </button>
        <div className="mdetail-avatar" aria-hidden>
          {initials}
        </div>
        <div className="mdetail-titlebox">
          <h1 className="mdetail-title">
            <span className="mdetail-author">{author}</span>
            <span className="mdetail-slash">/</span>
            <span className="mdetail-name">{name}</span>
          </h1>
          <div className="mdetail-meta">
            {detail?.pipelineTag && <span className="pill pill-primary">{detail.pipelineTag}</span>}
            {detail?.license && (
              <span className="pill">{detail.license}</span>
            )}
            {detail?.gated && <span className="pill pill-warning">需要授权</span>}
            {detail?.languages?.map((l) => (
              <span key={l} className="pill">
                {l}
              </span>
            ))}
          </div>
        </div>
        <div className="mdetail-stats">
          <div className="mdetail-stat">
            <span>{fmt(detail?.downloads ?? 0)} 下载/月</span>
          </div>
          <div className="mdetail-stat">
            <span>{fmt(detail?.likes ?? 0)} 赞</span>
          </div>
          {detail?.updated && <span className="f11 muted">更新 {detail.updated.slice(0, 10)}</span>}
        </div>
      </header>

      {/* Tab row */}
      <nav className="mdetail-tabs" role="tablist">
        <button
          className={`mdetail-tab ${tab === 'card' ? 'is-active' : ''}`}
          onClick={() => setTab('card')}
          role="tab"
          aria-selected={tab === 'card'}
        >
          模型卡
        </button>
        <button
          className={`mdetail-tab ${tab === 'files' ? 'is-active' : ''}`}
          onClick={() => setTab('files')}
          role="tab"
          aria-selected={tab === 'files'}
        >
          文件与版本 {detail ? `(${detail.files.length})` : ''}
        </button>
      </nav>

      {err && (
        <div className="mdetail-error">{err}</div>
      )}

      {!detail && !err && (
        <div className="mdetail-loading">
          <span className="model-spin" aria-hidden /> 正在加载模型信息…
        </div>
      )}

      {detail && (
        <div className="mdetail-body">
          <main className="mdetail-main">
            {tab === 'card' && (
              <>
                <div className="mdetail-cardbar">
                  <div className="mdetail-params">
                    {(detail.ggufTotalGB ?? 0) > 0 && (
                      <span className="mdetail-param">
                        <span className="mdetail-param-k">权重体积</span>
                        <span className="mdetail-param-v">{(detail.ggufTotalGB ?? 0).toFixed(1)} GB</span>
                      </span>
                    )}
                    {(detail.ggufContext ?? 0) > 0 && (
                      <span className="mdetail-param">
                        <span className="mdetail-param-k">训练上下文</span>
                        <span className="mdetail-param-v">{((detail.ggufContext ?? 0) / 1024).toFixed(0)}K tokens</span>
                      </span>
                    )}
                    {detail.baseModel && (
                      <span className="mdetail-param">
                        <span className="mdetail-param-k">基座</span>
                        <span className="mdetail-param-v mono">{detail.baseModel}</span>
                      </span>
                    )}
                    {detail.created && (
                      <span className="mdetail-param">
                        <span className="mdetail-param-k">创建</span>
                        <span className="mdetail-param-v">{detail.created.slice(0, 10)}</span>
                      </span>
                    )}
                  </div>
                  <div className="row gap8" style={{ flexWrap: 'wrap' }}>
                    {translated && (
                      <button className="fire fire-ghost" onClick={() => setShowOriginal((v) => !v)}>
                        {showOriginal ? '看译文' : '看原文'}
                      </button>
                    )}
                    <button className="fire fire-primary" onClick={translate} disabled={translating}>
                      {translating ? '翻译中…' : translated ? '重新翻译' : '翻译成中文'}
                    </button>
                  </div>
                </div>

                {translateErr && <div className="mdetail-error">{translateErr}</div>}
                {translating && (
                  <div className="mdetail-translating">
                    <span className="model-spin" aria-hidden /> 正在用集群模型翻译，按段落流式返回…
                  </div>
                )}

                <article className="md-body" dangerouslySetInnerHTML={{ __html: rendered }} />

                {detail.readmeTruncated && !fullReadme && (
                  <button className="fire fire-ghost mdetail-more" onClick={loadFullReadme} disabled={loadingReadme}>
                    {loadingReadme ? '加载中…' : '展开完整模型卡'}
                  </button>
                )}
              </>
            )}

            {tab === 'files' && (
              <div className="mdetail-files">
                <div className="mdetail-dlrow">
                  <span className="f11 muted">保存到</span>
                  <input
                    value={saveDir}
                    onChange={(e) => setSaveDir(e.target.value)}
                    placeholder="默认目录"
                    aria-label="下载保存目录"
                    className="repo-dir-input"
                  />
                </div>
                {detail.files.length === 0 && <div className="f12 muted">这个仓库没有可直接下载的 GGUF 权重。</div>}
                {detail.files.map((c) => {
                  const p = progress[c.file]
                  return (
                    <div key={c.url} className="repo-file">
                      <span className="mono repo-file-name">{c.file}</span>
                      <span className="mono muted">{(c.size / 1e9).toFixed(2)} GB</span>
                      {p?.running ? (
                        <span className="mono mdetail-pct">{p.percent.toFixed(0)}%</span>
                      ) : p?.done ? (
                        <span className="mono mdetail-done">已下载</span>
                      ) : (
                        <button className="fire fire-primary" onClick={() => download(c)}>
                          下载
                        </button>
                      )}
                    </div>
                  )
                })}
              </div>
            )}
          </main>

          <aside className="mdetail-side">
            <section className="mdetail-box">
              <h3>下载统计</h3>
              <div className="mdetail-bigstat">
                <span className="mdetail-bigstat-num">{fmt(detail.downloads)}</span>
                <span className="mdetail-bigstat-k">近 30 天</span>
              </div>
              {(detail.downloadsAllTime ?? 0) > 0 && (
                <div className="mdetail-bigstat">
                  <span className="mdetail-bigstat-num">{fmt(detail.downloadsAllTime ?? 0)}</span>
                  <span className="mdetail-bigstat-k">累计</span>
                </div>
              )}
              <div className="mdetail-bigstat">
                <span className="mdetail-bigstat-num">{fmt(detail.likes)}</span>
                <span className="mdetail-bigstat-k">收藏</span>
              </div>
            </section>

            {detail.files.length > 0 && (
              <section className="mdetail-box">
                <h3>量化版本</h3>
                <div className="mdetail-quants">
                  {topQuants(detail.files).map((q) => (
                    <div key={q.file} className="mdetail-quant">
                      <span className="mono mdetail-quant-name">{q.label}</span>
                      <span className="mono muted">{(q.size / 1e9).toFixed(1)} GB</span>
                      <button className="fire fire-ghost" onClick={() => download(q)}>
                        下载
                      </button>
                    </div>
                  ))}
                </div>
                <button className="fire fire-ghost mdetail-allfiles" onClick={() => setTab('files')}>
                  查看全部 {detail.files.length} 个文件
                </button>
              </section>
            )}
          </aside>
        </div>
      )}
    </div>
  )
}

function fmt(n: number): string {
  if (n >= 1e6) return `${(n / 1e6).toFixed(1)}M`
  if (n >= 1e3) return `${(n / 1e3).toFixed(1)}K`
  return String(n)
}

/** Picks the most useful quantisations for the sidebar: prefer the standard
 *  names users look for, keep the list short. */
function topQuants(files: HFCandidate[]): (HFCandidate & { label: string })[] {
  // The backend already groups by the quant subdirectory, skips attachments
  // and stamps each file with its quant. Prefer the tags users look for, but
  // match exactly on the quant field: a fuzzy includes() turned UD-Q4_K_M
  // into "Q4_K_M" and mislabelled the download.
  const preferred = ['Q4_K_M', 'Q4_K_XL', 'Q5_K_M', 'Q6_K', 'Q8_0', 'Q3_K_M', 'Q2_K']
  const out: (HFCandidate & { label: string })[] = []
  const seen = new Set<string>()
  for (const p of preferred) {
    const f = files.find((c) => (c.quant ?? '').toUpperCase() === p)
    if (f && !seen.has(f.quant!)) {
      seen.add(f.quant!)
      out.push({ ...f, label: f.quant! })
    }
    if (out.length >= 6) break
  }
  // Fill remaining slots with whatever other quants the repo ships (UD-…, IQ…).
  for (const c of files) {
    if (out.length >= 6) break
    if (!c.quant || seen.has(c.quant)) continue
    seen.add(c.quant)
    out.push({ ...c, label: c.quant })
  }
  if (out.length === 0) {
    return files.slice(0, 5).map((f) => ({ ...f, label: f.file.replace(/\.gguf$/i, '') }))
  }
  return out
}
