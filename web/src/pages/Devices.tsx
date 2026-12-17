import { useEffect, useState } from 'react'
import { api, type NetworkInfo } from '../lib/api'
import type { Node } from '../lib/types'
import { displayOS } from '../lib/platform'
import { Icon } from '../components/Icon'
import { Select } from '../components/Select'
import { DeviceArt, sceneFor } from '../components/DeviceArt'

/** "Add device" panel: everything a new machine needs to join, in one place. */
export function Devices({ nodes, onClose }: { nodes: Node[]; onClose: () => void }) {
  const [net, setNet] = useState<NetworkInfo | null>(null)
  const [copied, setCopied] = useState<string | null>(null)
  const [err, setErr] = useState<string | null>(null)
  const [rotating, setRotating] = useState(false)
  const [manualAddr, setManualAddr] = useState('')
  const [manualName, setManualName] = useState('')
  const [manualEngine, setManualEngine] = useState('ollama')
  const [adding, setAdding] = useState(false)
  const [manualMsg, setManualMsg] = useState<string | null>(null)

  useEffect(() => {
    api
      .networks()
      .then(setNet)
      .catch((e) => setErr(String((e as Error).message ?? e)))
  }, [])

  const primary = net?.addresses?.[0] ?? ''
  const token = net?.token ?? ''

  const commands = [
    {
      label: '自动发现（推荐）',
      desc: '同一网段内自动找到协调器并加入',
      cmd: 'lanhive-agent.exe -discover',
    },
    {
      label: '手动指定地址',
      desc: primary ? `协调器在 ${primary}` : '等待网络地址…',
      cmd: `lanhive-agent.exe -coordinator http://${primary || '<协调器IP>:<端口>'} -token ${token || '<令牌>'}`,
    },
    {
      label: '带上本地引擎',
      desc: '由 agent 自己拉起 Ollama 并共享这台机器的算力',
      cmd: 'lanhive-agent.exe -discover -engine ollama -supervise',
    },
  ]

  async function copy(text: string, key: string) {
    try {
      await navigator.clipboard.writeText(text)
      setCopied(key)
      setTimeout(() => setCopied((c) => (c === key ? null : c)), 1800)
    } catch {
      setErr('剪贴板不可用，请手动选中命令复制')
    }
  }

  async function rotate() {
    setRotating(true)
    setErr(null)
    try {
      const r = await api.rotateEnrollToken()
      setNet((n) => (n ? { ...n, token: r.token } : n))
    } catch (e) {
      setErr(String((e as Error).message ?? e))
    } finally {
      setRotating(false)
    }
  }

  async function removeNode(id: string) {
    setErr(null)
    try {
      await api.removeNode(id)
    } catch (e) {
      setErr(String((e as Error).message ?? e))
    }
  }

  async function addManual() {
    if (!manualAddr.trim()) return
    setAdding(true)
    setErr(null)
    setManualMsg(null)
    try {
      const r = await api.addManualNode(manualAddr.trim(), manualName.trim(), manualEngine)
      setManualMsg(r.probe.detail || '已添加')
      setManualAddr('')
      setManualName('')
    } catch (e) {
      setErr(String((e as Error).message ?? e))
    } finally {
      setAdding(false)
    }
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 18 }}>
      <div className="row between" style={{ alignItems: 'flex-start' }}>
        <div>
          <h1 className="h1">添加设备</h1>
          <p className="sub">在另一台电脑上运行一条命令，它就会出现在这个集群里</p>
        </div>
        <button className="rail-btn" onClick={onClose} aria-label="关闭">
          <Icon name="close" size={18} />
        </button>
      </div>

      {err && (
        <div style={{ padding: 10, borderRadius: 10, background: '#ffdad6', color: '#93000a', fontSize: 12 }}>
          {err}
        </div>
      )}

      <div
        style={{
          padding: 16,
          borderRadius: 16,
          border: '1px solid rgba(0,74,198,0.25)',
          background: '#fff',
          display: 'flex',
          flexDirection: 'column',
          gap: 10,
        }}
      >
        <div>
          <div className="f13 w600">已有 Ollama？直接填地址（不用装 agent）</div>
          <div className="f11 muted">
            那台电脑只要在跑 Ollama，填它的地址就能加入集群并直接用它已经拉好的模型。没有 agent 时：不能远程装载新模型、拿不到真实显存（按 8 GB 保守估算）、下线不会去动它的引擎。
          </div>
        </div>
        <div className="row gap8" style={{ flexWrap: 'wrap' }}>
          <input
            value={manualAddr}
            onChange={(e) => setManualAddr(e.target.value)}
            placeholder="http://192.168.1.20:11434"
            aria-label="引擎地址"
            style={{ flex: 2, minWidth: 200, padding: '8px 10px', borderRadius: 10, border: '1px solid var(--outline-variant)', fontSize: 12 }}
          />
          <input
            value={manualName}
            onChange={(e) => setManualName(e.target.value)}
            placeholder="显示名（可选）"
            aria-label="显示名"
            style={{ flex: 1, minWidth: 120, padding: '8px 10px', borderRadius: 10, border: '1px solid var(--outline-variant)', fontSize: 12 }}
          />
          <Select
            value={manualEngine}
            onChange={setManualEngine}
            options={[
              { value: 'ollama', label: 'Ollama' },
              { value: 'llamacpp', label: 'llama.cpp' },
            ]}
            ariaLabel="引擎类型"
            width={130}
          />
          <button className="fire fire-primary" onClick={addManual} disabled={adding}>
            {adding ? '连接中…' : '连接'}
          </button>
        </div>
        {manualMsg && <div className="f11" style={{ color: 'var(--success)' }}>{manualMsg}</div>}
      </div>

      <div
        style={{
          padding: 16,
          borderRadius: 16,
          border: '1px solid rgba(226,232,240,0.8)',
          background: 'var(--surface-container-low)',
          display: 'grid',
          gridTemplateColumns: 'repeat(auto-fit, minmax(min(100%, 220px), 1fr))',
          gap: 14,
        }}
      >
        <div>
          <div className="f11 muted">协调器地址</div>
          <div className="mono f13" style={{ marginTop: 2 }}>
            {primary || '—'}
          </div>
          {(net?.addresses?.length ?? 0) > 1 && (
            <div className="f11 muted" style={{ marginTop: 2 }}>
              另有 {net!.addresses!.length - 1} 个网卡地址
            </div>
          )}
        </div>
        <div>
          <div className="f11 muted">访问令牌（局域网浏览器用）</div>
          <div className="row gap8" style={{ marginTop: 2 }}>
            <span className="mono f13" style={{ letterSpacing: '0.06em' }}>
              {net?.accessToken || '未设置（信任局域网）'}
            </span>
            {net?.accessToken && (
              <button
                className="fire fire-ghost"
                style={{ padding: '2px 8px', fontSize: 10 }}
                onClick={() => copy(net.accessToken ?? '', 'access')}
              >
                {copied === 'access' ? '已复制' : '复制'}
              </button>
            )}
          </div>
        </div>
        <div>
          <div className="f11 muted">加入令牌</div>
          <div className="row gap8" style={{ marginTop: 2, minWidth: 150, maxWidth: '100%' }}>
            <span
              className="mono f13"
              style={{ letterSpacing: '0.12em', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}
            >
              {token || '—'}
            </span>
            <button
              className="fire fire-ghost"
              style={{ padding: '2px 8px', fontSize: 10, flexShrink: 0 }}
              onClick={rotate}
              disabled={rotating}
            >
              {rotating ? '轮换中…' : '轮换'}
            </button>
          </div>
        </div>
        <div>
          <div className="f11 muted">已接入</div>
          <div className="mono f13" style={{ marginTop: 2 }}>
            {nodes.length} 台
          </div>
        </div>
      </div>

      <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
        <div className="section-label">在目标机器上运行</div>
        {commands.map((c, i) => (
          <div
            key={i}
            style={{
              padding: 14,
              borderRadius: 14,
              border: '1px solid rgba(226,232,240,0.8)',
              background: '#fff',
            }}
          >
            <div className="row between" style={{ marginBottom: 6 }}>
              <div>
                <div className="f13 w600">{c.label}</div>
                <div className="f11 muted">{c.desc}</div>
              </div>
              <button
                className="fire fire-primary"
                style={{ padding: '5px 12px', fontSize: 11 }}
                onClick={() => copy(c.cmd, `c${i}`)}
              >
                {copied === `c${i}` ? '已复制' : '复制'}
              </button>
            </div>
            <pre
              className="mono"
              style={{
                margin: 0,
                padding: '9px 11px',
                borderRadius: 9,
                background: 'var(--inverse-surface)',
                color: '#E2E8F0',
                fontSize: 11,
                lineHeight: '17px',
                overflowX: 'auto',
                whiteSpace: 'pre-wrap',
                wordBreak: 'break-all',
              }}
            >
              {c.cmd}
            </pre>
          </div>
        ))}
      </div>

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
        <strong style={{ color: 'var(--on-surface)' }}>需要什么：</strong>
        目标机器和这台在同一个局域网；把 <code>lanhive-agent.exe</code> 拷过去即可，它是单文件、无需安装。
        防火墙需要放行 TCP（协调器端口）与 UDP 47823（自动发现）。令牌只用于加入，已接入的设备不受轮换影响。
      </div>

      <div>
        <div className="section-label" style={{ marginBottom: 10 }}>
          当前设备
        </div>
        {nodes.length === 0 ? (
          <div
            style={{
              padding: 28,
              borderRadius: 14,
              border: '1px dashed var(--outline-variant)',
              textAlign: 'center',
              color: 'var(--on-surface-variant)',
              fontSize: 12,
            }}
          >
            还没有设备接入。在另一台电脑上运行上面的命令即可。
          </div>
        ) : (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
            {nodes.map((n) => {
              const vram = (n.gpus ?? []).reduce((a, g) => a + g.vramTotalMB, 0)
              return (
                <div
                  key={n.id}
                  className="row gap12"
                  style={{
                    padding: 10,
                    borderRadius: 12,
                    background: '#fff',
                    border: '1px solid rgba(226,232,240,0.8)',
                  }}
                >
                  <div style={{ width: 54, height: 54, flexShrink: 0 }}>
                    <DeviceArt
                      scene={sceneFor({ os: n.os, name: n.name, status: n.status })}
                      active={n.status === 'online'}
                      accent="#2563EB"
                    />
                  </div>
                  <div style={{ flex: 1, minWidth: 0 }}>
                    <div className="f13 w600">{n.name}</div>
                    <div className="f11 muted">
                      {displayOS(n.os)} · {n.cpu || '—'} · {Math.round(vram / 1024)}G 显存 · 本地模型{' '}
                      {n.modelFiles?.length ?? 0}
                    </div>
                  </div>
                  <div style={{ textAlign: 'right' }}>
                    <div className="mono f11">{n.host || '—'}</div>
                    <div className="f11 muted">{n.engine || '无引擎'}</div>
                  </div>
                  <button
                    className="rail-btn"
                    title="移除此设备"
                    aria-label={`移除设备 ${n.name}`}
                    onClick={() => removeNode(n.id)}
                    style={{ color: 'var(--outline)' }}
                  >
                    <Icon name="close" size={15} />
                  </button>
                </div>
              )
            })}
          </div>
        )}
      </div>
    </div>
  )
}
