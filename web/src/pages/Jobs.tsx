import { useEffect, useMemo, useState } from 'react'
import { api } from '../lib/api'
import { Select } from '../components/Select'
import type { CatalogModel, Deployment, Job } from '../lib/types'

const MAX_TOKENS_LIMIT = 32768

const STATUS: Record<string, { label: string; color: string; bg: string }> = {
  queued: { label: '排队中', color: 'var(--warning)', bg: '#fffbeb' },
  running: { label: '执行中', color: 'var(--primary)', bg: 'rgba(0,74,198,0.08)' },
  done: { label: '完成', color: 'var(--success)', bg: '#ecfdf5' },
  failed: { label: '失败', color: 'var(--error)', bg: '#ffdad6' },
  cancelled: { label: '已取消', color: 'var(--outline)', bg: 'var(--surface-container)' },
}

export function Jobs({ deployments }: { deployments: Deployment[] }) {
  const [jobs, setJobs] = useState<Job[]>([])
  const [catalog, setCatalog] = useState<CatalogModel[]>([])
  const [modelId, setModelId] = useState('')
  const [prompt, setPrompt] = useState('')
  const [maxTokens, setMaxTokens] = useState(256)
  const [priority, setPriority] = useState(0)
  const [err, setErr] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  const readyModels = useMemo(() => {
    const ids = new Set(deployments.filter((d) => d.status === 'ready').map((d) => d.modelId))
    return catalog.filter((c) => ids.has(c.id))
  }, [deployments, catalog])

  useEffect(() => {
    api.catalog().then(setCatalog)
    const load = () => api.jobs().then(setJobs)
    load()
    const t = setInterval(load, 1500)
    return () => clearInterval(t)
  }, [])

  useEffect(() => {
    if (!readyModels.length) {
      if (modelId) setModelId('')
      return
    }
    // A deployment can disappear while this page is open; never keep a model
    // selected that is no longer ready.
    if (!readyModels.some((m) => m.id === modelId)) setModelId(readyModels[0].id)
  }, [readyModels, modelId])

  async function submit() {
    if (!modelId || !prompt.trim()) {
      setErr('请先选择已部署的模型并填写任务内容')
      return
    }
    const tokens = Math.floor(maxTokens)
    if (!Number.isFinite(tokens) || tokens < 1 || tokens > MAX_TOKENS_LIMIT) {
      setErr(`最大 token 需在 1–${MAX_TOKENS_LIMIT} 之间`)
      return
    }
    setBusy(true)
    setErr(null)
    try {
      await api.submitJob(modelId, prompt, tokens, priority)
      setPrompt('')
      setJobs(await api.jobs())
    } catch (e) {
      setErr(String((e as Error).message ?? e))
    } finally {
      setBusy(false)
    }
  }

  const counts = jobs.reduce(
    (acc, j) => {
      acc[j.status] = (acc[j.status] ?? 0) + 1
      return acc
    },
    {} as Record<string, number>,
  )

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <div>
        <h1 className="h1">批处理队列</h1>
        <p className="sub">提交可排队的作业，由空闲副本按优先级执行，失败自动记录</p>
      </div>

      <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(110px, 1fr))', gap: 10 }}>
        {(['queued', 'running', 'done', 'failed', 'cancelled'] as const).map((k) => (
          <div
            key={k}
            style={{ padding: 14, borderRadius: 14, background: '#fff', border: '1px solid rgba(226,232,240,0.8)' }}
          >
            <div className="mono" style={{ fontSize: 22, fontWeight: 600, color: STATUS[k].color }}>
              {counts[k] ?? 0}
            </div>
            <div className="f11 muted">{STATUS[k].label}</div>
          </div>
        ))}
      </div>

      <div style={{ padding: 16, borderRadius: 16, border: '1px solid rgba(226,232,240,0.8)', background: '#fff' }}>
        <div className="f13 w600" style={{ marginBottom: 10 }}>
          新建作业
        </div>
        {readyModels.length === 0 ? (
          <div className="f12 muted">还没有已就绪的部署。先去「模型目录」部署一个模型。</div>
        ) : (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
            <div className="row gap8" style={{ flexWrap: 'wrap' }}>
              <Select
                value={modelId}
                onChange={setModelId}
                options={readyModels.map((m) => ({ value: m.id, label: m.name }))}
                ariaLabel="选择模型"
                width={200}
              />
              <label className="f11 muted row gap6">
                最大 token
                <input
                  type="number"
                  min={1}
                  max={MAX_TOKENS_LIMIT}
                  step={1}
                  value={maxTokens}
                  onChange={(e) => setMaxTokens(Number(e.target.value))}
                  onBlur={() =>
                    setMaxTokens((v) =>
                      Math.min(MAX_TOKENS_LIMIT, Math.max(1, Number.isFinite(v) ? Math.floor(v) : 1)),
                    )
                  }
                  style={{ width: 80, padding: '7px 8px', borderRadius: 8, border: '1px solid var(--outline-variant)', fontSize: 12 }}
                />
              </label>
              <label className="f11 muted row gap6">
                优先级
                <Select
                  value={String(priority)}
                  onChange={(v) => setPriority(Number(v))}
                  options={[
                    { value: '0', label: '普通' },
                    { value: '1', label: '高' },
                    { value: '2', label: '紧急' },
                  ]}
                  ariaLabel="优先级"
                  width={120}
                />
              </label>
            </div>
            <textarea
              value={prompt}
              onChange={(e) => setPrompt(e.target.value)}
              placeholder="任务内容，例如：总结这份文档的三个要点…"
              aria-label="任务内容"
              rows={3}
              style={{
                padding: '10px 12px',
                borderRadius: 10,
                border: '1px solid var(--outline-variant)',
                fontSize: 12,
                resize: 'vertical',
                fontFamily: 'inherit',
              }}
            />
            <div className="row between">
              {err ? <span className="f11" style={{ color: 'var(--error)' }}>{err}</span> : <span />}
              <button className="fire fire-primary" onClick={submit} disabled={busy} style={{ padding: '9px 18px' }}>
                {busy ? '提交中…' : '提交作业'}
              </button>
            </div>
          </div>
        )}
      </div>

      <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
        {jobs.length === 0 && <div className="f12 muted">暂无作业。</div>}
        {jobs.map((j) => {
          const s = STATUS[j.status] ?? STATUS.queued
          return (
            <div
              key={j.id}
              style={{
                padding: '12px 14px',
                borderRadius: 12,
                background: '#fff',
                border: '1px solid rgba(226,232,240,0.8)',
                display: 'flex',
                flexDirection: 'column',
                gap: 6,
              }}
            >
              <div className="row between">
                <div className="row gap8">
                  <span className="pill" style={{ background: s.bg, color: s.color, fontSize: 10 }}>
                    {s.label}
                  </span>
                  <span className="mono f11 muted">{j.id.slice(-6)}</span>
                  <span className="f11 muted">{j.modelId}</span>
                </div>
                <div className="row gap12 f11 muted mono">
                  {j.status === 'queued' && (
                    <>
                      <span>队列 #{j.queuePos}</span>
                      <span>ETA {j.etaSec}s</span>
                    </>
                  )}
                  {j.status === 'running' && <span>执行中{j.attempts ? ` · 第${j.attempts + 1}次` : ''}</span>}
                  {j.status === 'done' && <span>{j.tokens} tokens</span>}
                  <span>{j.maxTokens} 上限</span>
                  {(j.status === 'queued' || j.status === 'running') && (
                    <button
                      className="fire fire-ghost"
                      style={{ padding: '2px 8px', fontSize: 10 }}
                      onClick={async () => {
                        try {
                          await api.cancelJob(j.id)
                          setJobs(await api.jobs())
                        } catch (e) {
                          setErr(String((e as Error).message ?? e))
                        }
                      }}
                    >
                      取消
                    </button>
                  )}
                </div>
              </div>
              <div className="f12" style={{ color: 'var(--on-surface)', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                {j.prompt}
              </div>
              {j.result && (
                <div className="f11 muted" style={{ lineHeight: '17px', maxHeight: 60, overflow: 'hidden' }}>
                  {j.result}
                </div>
              )}
              {j.error && <div className="f11" style={{ color: 'var(--error)' }}>{j.error}</div>}
            </div>
          )
        })}
      </div>
    </div>
  )
}
