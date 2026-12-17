/**
 * The installer / uninstaller wizard.
 *
 * The setup binary loads the same bundle at /?setup=install (or =uninstall) in
 * a borderless window, so the installer is drawn with the product's own
 * tokens: the same type scale, the same blue, the same rounded cards. It talks
 * to Go through `window.lanhiveSetup`.
 */
import { useEffect, useMemo, useState } from 'react'
import logo from './assets/logo.png'
import './setup.css'

interface SetupInfo {
  mode: 'install' | 'uninstall'
  version: string
  defaultDir: string
  installed: boolean
  installDir: string
  payloadSize: number
}

interface SetupResult {
  ok: boolean
  error?: string
  dir?: string
}

// go-webview2 bindings are Promise-based: every call returns a promise that
// resolves with the Go function's return value.
interface SetupBridge {
  windowClose?: () => void
  startDrag?: () => void
  info?: () => Promise<SetupInfo>
  chooseDir?: () => Promise<string>
  install?: (req: string) => Promise<SetupResult>
  uninstall?: () => Promise<SetupResult>
  launch?: () => void
  close?: () => void
}

function bridge(): SetupBridge | undefined {
  return (window as unknown as { lanhiveSetup?: SetupBridge }).lanhiveSetup
}

type Step = 'welcome' | 'options' | 'working' | 'done'

export default function SetupWizard() {
  const mode = useMemo<'install' | 'uninstall'>(
    () => (new URLSearchParams(window.location.search).get('setup') === 'uninstall' ? 'uninstall' : 'install'),
    [],
  )
  const [info, setInfo] = useState<SetupInfo | null>(null)
  const [step, setStep] = useState<Step>('welcome')
  const [dir, setDir] = useState('')
  const [desktopShortcut, setDesktopShortcut] = useState(true)
  // The app is only started when the user asks for it, on the final step.
  // Launching straight out of the installer surprised people: they had not
  // clicked anything and a window appeared behind the wizard.
  const [launchAfter, setLaunchAfter] = useState(false)
  const [error, setError] = useState('')
  const [progress, setProgress] = useState(0)
  const [stage, setStage] = useState('')

  useEffect(() => {
    const b = bridge()
    if (!b?.info) {
      // Browser preview: a stand-in so the design can be reviewed.
      setInfo({
        mode,
        version: '1.0.0',
        defaultDir: 'E:\\Lanhive',
        installed: false,
        installDir: 'E:\\Lanhive',
        payloadSize: 10.7 * 1024 * 1024,
      })
      setDir('E:\\Lanhive')
      return
    }
    b.info().then((i) => {
      setInfo(i)
      setDir(i.defaultDir)
    }).catch(() => {
    })
  }, [mode])

  // The Go side is synchronous, so the wizard advances the progress bar on its
  // own while the call runs, then snaps to the real result.
  function runInstall() {
    setError('')
    setStep('working')
    const stages: [number, string][] = [
      [12, '准备安装目录'],
      [30, '写入主程序'],
      [48, '写入卸载程序'],
      [64, '创建快捷方式'],
      [86, '注册卸载信息'],
    ]
    let idx = 0
    const timer = window.setInterval(() => {
      if (idx >= stages.length) return
      setProgress(stages[idx][0])
      setStage(stages[idx][1])
      idx++
    }, 180)

    window.setTimeout(() => {
      const call = bridge()?.install?.(
        JSON.stringify({ dir, desktopShortcut, launch: launchAfter }),
      )
      Promise.resolve<SetupResult>(call ?? { ok: true, dir }).then((res) => {
        window.clearInterval(timer)
        setProgress(100)
        setStage('完成')
        if (!res.ok) {
          setError(res.error ?? '安装失败')
          setStep('options')
          return
        }
        setStep('done')
      })
    }, 260)
  }

  function runUninstall() {
    setError('')
    setStep('working')
    setProgress(30)
    setStage('移除快捷方式与注册表')
    window.setTimeout(() => {
      const call = bridge()?.uninstall?.()
      Promise.resolve<SetupResult>(call ?? { ok: true }).then((res) => {
        setProgress(100)
        setStage('完成')
        if (!res.ok) {
          setError(res.error ?? '卸载失败')
          setStep('options')
          return
        }
        setStep('done')
      })
    }, 300)
  }

  // Uninstalling ends with the process exiting: Windows will not delete the
  // uninstaller while it is running, and the purge helper waits for this
  // process. Closing the window after a short pause is what completes the
  // removal, so the folder and uninstall.exe do not linger.
  useEffect(() => {
    if (mode !== 'uninstall' || step !== 'done') return
    const t = window.setTimeout(() => {
      try {
        bridge()?.close?.()
      } catch {
        /* ignore */
      }
    }, 2500)
    return () => window.clearTimeout(t)
  }, [mode, step])

  function chooseDir() {
    bridge()?.chooseDir?.().then((picked) => {
      if (picked) setDir(picked)
    })
  }

  const sizeMB = info ? (info.payloadSize / 1024 / 1024).toFixed(1) : '0'
  const isUninstall = mode === 'uninstall'

  return (
    <div className="setup-root">
      <div className="setup-drag" onPointerDown={() => bridge()?.startDrag?.()} />

      <aside className="setup-side">
        <div className="setup-brand">
          <img src={logo} alt="" className="setup-logo" />
          <div>
            <div className="setup-brand-name">Lanhive</div>
            <div className="setup-brand-sub">自适应模型编排器</div>
          </div>
        </div>

        <ol className="setup-steps">
          {(isUninstall
            ? [
                ['确认', '移除程序与快捷方式'],
                ['清理', '删除注册表项'],
                ['完成', '释放磁盘空间'],
              ]
            : [
                ['欢迎', '选择安装位置'],
                ['选项', '快捷方式与启动'],
                ['安装', '写入文件'],
                ['完成', '开始使用'],
              ]
          ).map(([title, sub], i) => {
            const active =
              (step === 'welcome' && i === 0) ||
              (step === 'options' && i === 1) ||
              (step === 'working' && i === 2) ||
              (step === 'done' && i === 3)
            const done =
              (step === 'options' && i === 0) ||
              (step === 'working' && i < 2) ||
              (step === 'done' && i < 3)
            return (
              <li key={title} className={`setup-step ${active ? 'is-active' : ''} ${done ? 'is-done' : ''}`}>
                <span className="setup-step-dot">{done ? '✓' : i + 1}</span>
                <span>
                  <span className="setup-step-title">{title}</span>
                  <span className="setup-step-sub">{sub}</span>
                </span>
              </li>
            )
          })}
        </ol>

        <div className="setup-side-foot">v{info?.version ?? '1.0.0'} · Windows</div>
      </aside>

      <main className="setup-main">
        <div className="setup-chrome">
          <button className="setup-close" onClick={() => bridge()?.windowClose?.()} aria-label="关闭">
            <svg width="12" height="12" viewBox="0 0 12 12">
              <path d="m3 3 6 6M9 3 3 9" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" />
            </svg>
          </button>
        </div>

        {step === 'welcome' && (
          <section className="setup-pane">
            <h1 className="setup-h1">{isUninstall ? '卸载 Lanhive' : '安装 Lanhive'}</h1>
            <p className="setup-lead">
              {isUninstall
                ? '将从这台电脑移除 Lanhive、它的快捷方式与卸载信息。模型文件和你自己的数据不会被删除。'
                : '把局域网里的几台电脑，叠成一台 AI 超算。安装只需几秒，之后随时可以从「应用和功能」卸载。'}
            </p>

            <div className="setup-card">
              <div className="setup-row">
                <div>
                  <div className="setup-label">{isUninstall ? '安装位置' : '安装到'}</div>
                  <div className="setup-path">{info?.installDir || dir || '…'}</div>
                </div>
                {!isUninstall && (
                  <button className="setup-ghost" onClick={chooseDir}>
                    更改
                  </button>
                )}
              </div>
              {!isUninstall && (
                <div className="setup-meta">
                  需要 {sizeMB} MB 磁盘空间 · 仅当前用户 · 无需管理员权限
                </div>
              )}
            </div>

            <div className="setup-actions">
              <button className="setup-ghost" onClick={() => bridge()?.windowClose?.()}>
                取消
              </button>
              <button
                className={isUninstall ? 'setup-primary is-danger' : 'setup-primary'}
                onClick={() => (isUninstall ? setStep('options') : setStep('options'))}
              >
                {isUninstall ? '继续卸载' : '继续'}
              </button>
            </div>
          </section>
        )}

        {step === 'options' && (
          <section className="setup-pane">
            <h1 className="setup-h1">{isUninstall ? '确认卸载' : '安装选项'}</h1>
            <p className="setup-lead">
              {isUninstall
                ? '以下内容将被删除。已部署的模型配置会保留在 %APPDATA%\\Lanhive，重新安装后可继续使用。'
                : '选择安装完成后的行为。之后也可以随时修改。'}
            </p>

            {error && <div className="setup-error">{error}</div>}

            {isUninstall ? (
              <div className="setup-card">
                <ul className="setup-list">
                  <li>程序目录：{info?.installDir || dir}</li>
                  <li>开始菜单与桌面快捷方式</li>
                  <li>Windows「应用和功能」中的卸载项</li>
                </ul>
              </div>
            ) : (
              <div className="setup-card">
                <Toggle
                  label="创建桌面快捷方式"
                  hint="在桌面放一个 Lanhive 图标"
                  value={desktopShortcut}
                  onChange={setDesktopShortcut}
                />
                <div className="setup-hr" />
                <Toggle
                  label="安装完成后立即启动"
                  hint="不勾选时安装完只关闭窗口，之后从开始菜单或桌面打开"
                  value={launchAfter}
                  onChange={setLaunchAfter}
                />
              </div>
            )}

            <div className="setup-actions">
              <button className="setup-ghost" onClick={() => setStep('welcome')}>
                上一步
              </button>
              <button
                className={isUninstall ? 'setup-primary is-danger' : 'setup-primary'}
                onClick={isUninstall ? runUninstall : runInstall}
              >
                {isUninstall ? '卸载' : '安装'}
              </button>
            </div>
          </section>
        )}

        {step === 'working' && (
          <section className="setup-pane setup-center">
            <div className="setup-ring">
              <svg viewBox="0 0 120 120">
                <circle cx="60" cy="60" r="52" className="setup-ring-track" />
                <circle
                  cx="60"
                  cy="60"
                  r="52"
                  className="setup-ring-fill"
                  style={{ strokeDashoffset: 327 - (327 * progress) / 100 }}
                />
              </svg>
              <span className="setup-ring-num">{Math.round(progress)}%</span>
            </div>
            <div className="setup-stage">{stage || '准备中…'}</div>
            <div className="setup-hint">{isUninstall ? '正在清理…' : '请不要关闭此窗口'}</div>
          </section>
        )}

        {step === 'done' && (
          <section className="setup-pane setup-center">
            <div className={`setup-check ${isUninstall ? 'is-danger' : ''}`}>
              <svg width="34" height="34" viewBox="0 0 34 34" fill="none">
                {isUninstall ? (
                  <path d="M10 10l14 14M24 10 10 24" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" />
                ) : (
                  <path d="m9 17.5 5.5 5.5L25 12" stroke="currentColor" strokeWidth="2.6" strokeLinecap="round" strokeLinejoin="round" />
                )}
              </svg>
            </div>
            <h1 className="setup-h1">{isUninstall ? '已卸载' : '安装完成'}</h1>
            <p className="setup-lead">
              {isUninstall
                ? 'Lanhive 已从这台电脑移除。感谢使用。'
                : 'Lanhive 已安装到你的电脑，可以从开始菜单随时打开。'}
            </p>

            <div className="setup-actions setup-actions-center">
              {!isUninstall && (
                <button
                  className="setup-primary"
                  onClick={() => {
                    bridge()?.launch?.()
                    bridge()?.close?.()
                  }}
                >
                  启动 Lanhive
                </button>
              )}
              <button className="setup-ghost" onClick={() => bridge()?.close?.()}>
                关闭
              </button>
            </div>
          </section>
        )}
      </main>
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
    <div className="setup-toggle-row">
      <div>
        <div className="setup-toggle-label">{label}</div>
        <div className="setup-toggle-hint">{hint}</div>
      </div>
      <button
        className={`setup-switch ${value ? 'is-on' : ''}`}
        role="switch"
        aria-checked={value}
        onClick={() => onChange(!value)}
      >
        <span className="setup-switch-knob" />
      </button>
    </div>
  )
}
