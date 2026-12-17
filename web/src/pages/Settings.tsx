import { useEffect, useState, type ReactNode } from 'react'
import { api, getLocalToken, setLocalToken } from '../lib/api'
import type { Settings } from '../lib/types'
import { useUpdate } from '../lib/useUpdate'

const EMPTY: Settings = {
  mode: 'efficiency',
  engine: 'auto',
  autoDeploy: true,
  maxQueue: 64,
  idleUnloadMin: 30,
  allowSlowLink: false,
  authToken: '',
  enrollToken: '',
  listen: '0.0.0.0',
}

/** Settings that were previously API-only: every switch here is honoured by
 *  the planner, the router or the persistence layer. */
export function SettingsPage() {
  const [s, setS] = useState<Settings>(EMPTY)
  const [loaded, setLoaded] = useState(false)
  const [saved, setSaved] = useState(false)
  const [err, setErr] = useState<string | null>(null)

  useEffect(() => {
    api
      .getSettings()
      .then((raw) => {
        setS({ ...EMPTY, ...(raw as Partial<Settings>) })
        setLoaded(true)
      })
      .catch((e) => setErr(String((e as Error).message ?? e)))
  }, [])

  async function save(patch: Partial<Settings>) {
    const prev = s
    const next = { ...s, ...patch }
    setS(next)
    setErr(null)
    try {
      // The endpoint replaces the whole object, so always send it in full.
      await api.putSettings(next as unknown as Record<string, unknown>)
      setSaved(true)
      window.setTimeout(() => setSaved(false), 1800)
    } catch (e) {
      // Show what the server actually has, not the rejected edit.
      setS(prev)
      setErr(String((e as Error).message ?? e))
    }
  }

  // The access token is special: writing it to localStorage before the server
  // accepts it would leave this browser sending a token the server rejects,
  // locking the user out of every subsequent request.
  async function saveAuthToken(raw: string) {
    const token = raw.trim()
    const next = { ...s, authToken: token }
    setErr(null)
    try {
      await api.putSettings(next as unknown as Record<string, unknown>)
      setS(next)
      if (getLocalToken() !== token) setLocalToken(token)
      setSaved(true)
      window.setTimeout(() => setSaved(false), 1800)
    } catch (e) {
      setErr(String((e as Error).message ?? e))
    }
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16, maxWidth: 980 }}>
      <div>
        <h1 className="h1">设置</h1>
        <p className="sub">调度、恢复与安全策略。除监听地址外均立即生效；监听地址在下次启动时应用。</p>
      </div>

      {err && (
        <div style={{ padding: 10, borderRadius: 10, background: '#ffdad6', color: '#93000a', fontSize: 12 }}>
          {err}
        </div>
      )}

      {!loaded ? (
        <div className="f12 muted">加载中…</div>
      ) : (
        <>
          <Card title="调度" desc="决定规划器如何看待跨机切分与空闲资源">
            <Toggle
              label="允许慢链路切分"
              hint="千兆/2.5G 下跨机切分通常不如单机 CPU 卸载。开启后规划器会把它列为可行项。"
              value={s.allowSlowLink}
              onChange={(v) => save({ allowSlowLink: v })}
            />
            <Field
              label="空闲自动下线（分钟）"
              hint="部署在这么多分钟内没有请求就自动释放。0 表示关闭。"
              value={String(s.idleUnloadMin)}
              type="number"
              onCommit={(v) => save({ idleUnloadMin: Math.max(0, Number(v) || 0) })}
            />
          </Card>

          <Card title="推理引擎" desc="这台机器（以及用同样配置的节点）用哪个引擎跑模型">
            <div className="engine-grid">
              {[
                { v: 'auto', label: '自动', hint: '优先用节点上报的引擎；没有则用 Ollama' },
                { v: 'ollama', label: 'Ollama', hint: '最省事：按 tag 管理模型，部署时自动 pull' },
                { v: 'llamacpp', label: 'llama.cpp', hint: '用 GGUF 文件，支持远程下载与跨机切分' },
                { v: 'vllm', label: 'vLLM', hint: 'OpenAI 兼容，吞吐高，需单独部署服务' },
                { v: 'demo', label: '演示', hint: '合成输出，只用来预览界面，不能真推理' },
              ].map((o) => (
                <button
                  key={o.v}
                  className={`engine-option ${s.engine === o.v ? 'active' : ''}`}
                  onClick={() => save({ engine: o.v })}
                  aria-pressed={s.engine === o.v}
                >
                  <span className="engine-option-label">{o.label}</span>
                  <span className="engine-option-hint">{o.hint}</span>
                </button>
              ))}
            </div>
            <div className="f11 muted">改了立即生效，不需要重启。已部署的模型不受影响。</div>
          </Card>

          <Card title="重启恢复" desc="协调器重启后如何处理上次的部署">
            <Toggle
              label="重启后恢复部署"
              hint="开启：重启后按健康检查逐步恢复；关闭：重启即清空，需重新部署。"
              value={s.autoDeploy}
              onChange={(v) => save({ autoDeploy: v })}
            />
          </Card>

          <Card title="队列与安全" desc="批处理上限与访问控制">
            <Field
              label="队列上限"
              hint="排队中的作业超过此数量时拒绝新作业（HTTP 429）。"
              value={String(s.maxQueue)}
              type="number"
              onCommit={(v) => save({ maxQueue: Math.max(1, Number(v) || 1) })}
            />
            <Field
              label="访问令牌"
              hint="设置后，局域网内访问 /api 与 /v1 需带 Bearer 令牌；本机回环免鉴权。留空为信任局域网。"
              value={s.authToken}
              onCommit={saveAuthToken}
            />
          </Card>

          <div
            style={{
              padding: 14,
              borderRadius: 14,
              background: 'var(--surface-container-low)',
              fontSize: 11,
              lineHeight: '18px',
              color: 'var(--on-surface-variant)',
            }}
          >
            <strong style={{ color: 'var(--on-surface)' }}>当前状态：</strong>
            引擎 <code>{s.engine}</code> · 监听 <code>{s.listen}</code> · 加入令牌{' '}
            <code>{s.enrollToken || '未生成'}</code>
          </div>

          <AboutCard />
        </>
      )}

      {saved && (
        <div className="f11" style={{ color: 'var(--success)' }}>
          已保存
        </div>
      )}
    </div>
  )
}


function Card({ title, desc, children }: { title: string; desc: string; children: ReactNode }) {
  return (
    <div
      style={{
        padding: 16,
        borderRadius: 16,
        border: '1px solid rgba(226,232,240,0.8)',
        background: '#fff',
        display: 'flex',
        flexDirection: 'column',
        gap: 14,
      }}
    >
      <div>
        <div className="f13 w600">{title}</div>
        <div className="f11 muted">{desc}</div>
      </div>
      {children}
    </div>
  )
}

function Toggle({
  label,
  hint,
  value,
  onChange,
}: {
  label: string
  hint: string
  value: boolean
  onChange: (v: boolean) => void
}) {
  return (
    <div className="row between" style={{ gap: 16 }}>
      <div style={{ flex: 1 }}>
        <div className="f12 w600">{label}</div>
        <div className="f11 muted">{hint}</div>
      </div>
      <button
        className="chip"
        aria-pressed={value}
        onClick={() => onChange(!value)}
        style={{
          minWidth: 64,
          padding: '6px 12px',
          background: value ? 'var(--primary)' : 'var(--surface-container)',
          color: value ? '#fff' : 'var(--on-surface-variant)',
          border: 'none',
        }}
      >
        {value ? '开启' : '关闭'}
      </button>
    </div>
  )
}

function Field({
  label,
  hint,
  value,
  type,
  onCommit,
}: {
  label: string
  hint: string
  value: string
  type?: string
  onCommit: (v: string) => void
}) {
  const [draft, setDraft] = useState(value)
  useEffect(() => setDraft(value), [value])
  return (
    <div className="row between" style={{ gap: 16 }}>
      <div style={{ flex: 1 }}>
        <div className="f12 w600">{label}</div>
        <div className="f11 muted">{hint}</div>
      </div>
      <input
        type={type}
        value={draft}
        onChange={(e) => setDraft(e.target.value)}
        onBlur={() => draft !== value && onCommit(draft)}
        onKeyDown={(e) => {
          if (e.key === 'Enter') e.currentTarget.blur()
        }}
        style={{
          width: type === 'number' ? 80 : 180,
          padding: '7px 10px',
          borderRadius: 9,
          border: '1px solid var(--outline-variant)',
          fontSize: 12,
        }}
      />
    </div>
  )
}

/**
 * 关于 — the version, the update check and the in-app updater.
 *
 * This is the place a user goes when they want to know what they are running,
 * so it shows the current version, offers a manual check, and drives the same
 * download/install flow the title-bar badge uses.
 */
function AboutCard() {
  const update = useUpdate(false)
  const [version, setVersion] = useState('')
  const [repo, setRepo] = useState('')

  useEffect(() => {
    api
      .version()
      .then((v) => {
        setVersion(v.version)
        setRepo(v.repo)
      })
      .catch(() => {})
  }, [])

  const { phase, info, progress, error, check, download, apply } = update
  const pct = Math.round(progress?.percent ?? 0)

  return (
    <Card title="关于" desc="版本信息与更新">
      <div className="row between" style={{ gap: 16 }}>
        <div style={{ flex: 1 }}>
          <div className="f12 w600">Lanhive</div>
          <div className="f11 muted">
            当前版本 <code>{version || '—'}</code>
            {repo && (
              <>
                {' · '}
                <a
                  href={`https://github.com/${repo}/releases`}
                  target="_blank"
                  rel="noreferrer"
                  style={{ color: 'var(--primary)' }}
                >
                  GitHub 发布页
                </a>
              </>
            )}
          </div>
        </div>
        <button className="fire fire-ghost" disabled={phase === 'checking' || phase === 'downloading'} onClick={check}>
          {phase === 'checking' ? '检查中…' : '检查更新'}
        </button>
      </div>

      {phase === 'idle' && info && (
        <div className="f11" style={{ color: 'var(--success)' }}>
          已是最新版本（{info.latest}）
        </div>
      )}

      {error && (
        <div className="f11" style={{ color: 'var(--error)' }}>
          {error}
        </div>
      )}

      {info?.available && phase !== 'idle' && (
        <div
          style={{
            padding: 14,
            borderRadius: 12,
            background: 'var(--surface-container-low)',
            display: 'flex',
            flexDirection: 'column',
            gap: 10,
          }}
        >
          <div className="row between" style={{ gap: 12 }}>
            <div style={{ flex: 1 }}>
              <div className="f12 w600">
                新版本 {info.latest}
                {info.size > 0 && (
                  <span className="f11 muted" style={{ marginLeft: 8 }}>
                    {(info.size / 1024 / 1024).toFixed(1)} MB
                  </span>
                )}
              </div>
              {info.published && (
                <div className="f11 muted">发布于 {new Date(info.published).toLocaleDateString('zh-CN')}</div>
              )}
            </div>
            {phase === 'available' && (
              <button className="fire fire-primary" onClick={download}>
                下载更新
              </button>
            )}
            {phase === 'ready' && (
              <button className="fire fire-primary" onClick={apply}>
                重启并安装
              </button>
            )}
            {phase === 'applying' && (
              <button className="fire fire-ghost" disabled>
                正在安装…
              </button>
            )}
          </div>

          {phase === 'downloading' && (
            <div>
              <div className="row between f11" style={{ marginBottom: 5 }}>
                <span className="muted">正在下载安装包…</span>
                <span className="mono">{pct}%</span>
              </div>
              <div className="bar-track">
                <div
                  className="bar-fill"
                  style={{ width: `${pct}%`, background: 'var(--secondary)' }}
                />
              </div>
            </div>
          )}

          {info.notes && (
            <div
              className="f11"
              style={{
                whiteSpace: 'pre-wrap',
                maxHeight: 140,
                overflowY: 'auto',
                color: 'var(--on-surface-variant)',
                lineHeight: '17px',
              }}
            >
              {info.notes}
            </div>
          )}
        </div>
      )}
    </Card>
  )
}

