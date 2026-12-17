import { useEffect, useState } from 'react'
import { api } from '../lib/api'
import type { CalibrationObservation } from '../lib/types'
import { Icon } from '../components/Icon'
import { kindLabel } from '../lib/format'

/** Parses "kind|quant|["a","b"]" into readable parts. */
function parseKey(key: string) {
  const [kind, quant, nodesJSON] = key.split('|')
  let nodes: string[] = []
  try {
    nodes = JSON.parse(nodesJSON ?? '[]')
  } catch {
    /* ignore */
  }
  return { kind, quant, nodes }
}

export function Calibration() {
  const [obs, setObs] = useState<CalibrationObservation[]>([])
  const [err, setErr] = useState<string | null>(null)

  useEffect(() => {
    const load = () =>
      api
        .calibration()
        .then(setObs)
        .catch((e) => setErr(String((e as Error).message ?? e)))
    load()
    const t = setInterval(load, 3000)
    return () => clearInterval(t)
  }, [])

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <div>
        <h1 className="h1">实测校准</h1>
        <p className="sub">
          规划器先用解析式估算，再用真实请求的吞吐反哺。同一个部署形态累计 3 次测量后，
          规划会自动按实测值修正，并可能改写最优选择
        </p>
      </div>

      {err && <div style={{ padding: 10, borderRadius: 10, background: '#ffdad6', color: '#93000a', fontSize: 12 }}>{err}</div>}

      {obs.length === 0 ? (
        <div
          style={{
            padding: 32,
            borderRadius: 16,
            border: '1px dashed var(--outline-variant)',
            textAlign: 'center',
            color: 'var(--on-surface-variant)',
            fontSize: 12,
          }}
        >
          还没有实测数据。部署一个模型并发送几次请求，这里会出现每条部署形态的
          预测值与实测值对比。
        </div>
      ) : (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
          {obs.map((o) => {
            const { kind, quant, nodes } = parseKey(o.key)
            const ratio = o.predicted > 0 ? o.measured / o.predicted : 1
            const trusted = o.samples >= 3
            const color = ratio >= 1 ? 'var(--success)' : ratio >= 0.7 ? 'var(--warning)' : 'var(--error)'
            return (
              <div
                key={o.key}
                style={{
                  padding: 16,
                  borderRadius: 14,
                  background: '#fff',
                  border: '1px solid rgba(226,232,240,0.8)',
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 10,
                }}
              >
                <div className="row between">
                  <div className="row gap8">
                    <span className="f13 w600">{kindLabel(kind)}</span>
                    <span className="pill pill-primary" style={{ fontSize: 10 }}>
                      {quant}
                    </span>
                    {!trusted && (
                      <span className="pill pill-warning" style={{ fontSize: 10 }}>
                        样本不足 {o.samples}/3
                      </span>
                    )}
                  </div>
                  <span className="mono f11 muted">{new Date(o.lastSeen).toLocaleTimeString('zh-CN', { hour12: false })}</span>
                </div>

                <div className="row gap12" style={{ alignItems: 'flex-end' }}>
                  <Metric label="规划预测" value={`${o.predicted.toFixed(1)}`} unit="tok/s" color="var(--on-surface-variant)" />
                  <Icon name="route" size={16} className="muted" style={{ marginBottom: 10 }} />
                  <Metric label="实测" value={`${o.measured.toFixed(1)}`} unit="tok/s" color="var(--primary)" />
                  <div style={{ flex: 1 }} />
                  <div style={{ textAlign: 'right' }}>
                    <div className="mono" style={{ fontSize: 20, fontWeight: 600, color }}>
                      ×{ratio.toFixed(2)}
                    </div>
                    <div className="f11 muted">{trusted ? '已生效' : '待累计'}</div>
                  </div>
                </div>

                <div className="row gap6 f11 muted" style={{ flexWrap: 'wrap' }}>
                  <span>节点：</span>
                  {nodes.map((n) => (
                    <span key={n} className="mono" style={{ padding: '1px 6px', borderRadius: 4, background: 'var(--surface-container)' }}>
                      {n}
                    </span>
                  ))}
                  <span style={{ marginLeft: 'auto' }}>{o.samples} 次测量</span>
                </div>
              </div>
            )
          })}
        </div>
      )}

      <div style={{ padding: 16, borderRadius: 14, background: 'var(--surface-container-low)', fontSize: 11, lineHeight: '18px', color: 'var(--on-surface-variant)' }}>
        <strong style={{ color: 'var(--on-surface)' }}>修正被钳制在 ×0.25 ~ ×4。</strong>
        单次异常请求不会改变规划；只有连续测量一致时才采纳。实测值用首个 token 到最后一个
        token 的时间计算，因此不含提示词处理时间。
      </div>
    </div>
  )
}

function Metric({ label, value, unit, color }: { label: string; value: string; unit: string; color: string }) {
  return (
    <div>
      <div className="f11 muted">{label}</div>
      <div className="mono" style={{ fontSize: 18, fontWeight: 600, color }}>
        {value}
        <span style={{ fontSize: 10, fontWeight: 400, marginLeft: 3 }}>{unit}</span>
      </div>
    </div>
  )
}
