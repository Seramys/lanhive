import { displayOS } from '../lib/platform'
import sceneIdle from '../assets/scene-idle.png'
import sceneBusy from '../assets/scene-busy.png'
import sceneHot from '../assets/scene-hot.png'
import sceneSplit from '../assets/scene-split.png'
import sceneOffload from '../assets/scene-offload.png'
import sceneScan from '../assets/scene-scan.png'
import sceneMac from '../assets/scene-mac.png'
import sceneMobile from '../assets/scene-mobile.png'
import sceneSleep from '../assets/scene-sleep.png'

/**
 * Device art is a set of illustrated 3D scenes: a small robot at a desk, each
 * pose telling you what the node is doing. Which scene a node shows is derived
 * from its live state, so the picture is telemetry, not decoration.
 */

export type Scene =
  | 'idle' // 空闲待命
  | 'busy' // 满载输出
  | 'hot' // 过载告警
  | 'split' // 跨机切分
  | 'offload' // CPU/SSD 卸载
  | 'scan' // 检索权重
  | 'mac' // 统一内存长上下文
  | 'mobile' // 远程接入
  | 'sleep' // 休眠

const ART: Record<Scene, string> = {
  idle: sceneIdle,
  busy: sceneBusy,
  hot: sceneHot,
  split: sceneSplit,
  offload: sceneOffload,
  scan: sceneScan,
  mac: sceneMac,
  mobile: sceneMobile,
  sleep: sceneSleep,
}

export interface SceneInput {
  os: string
  name: string
  status: 'online' | 'sleeping' | 'offline'
  /** What this node is currently doing, if anything. */
  kind?: string
  load?: number
}

/** Chooses the scene that best describes a node's current state. */
export function sceneFor({ os, name, status, kind, load = 0 }: SceneInput): Scene {
  if (status !== 'online') return 'sleep'
  if (kind === 'split') return 'split'
  if (kind === 'offload' || kind === 'ssd') return 'offload'
  if (kind === 'quant') return 'scan'
  const osName = displayOS(os)
  if (kind === 'single') {
    // A serving node that is running hot shows the fan scene.
    if (load > 0.92) return 'hot'
    return osName === 'macOS' ? 'mac' : 'busy'
  }
  const n = name.toLowerCase()
  if (osName === 'macOS' || n.includes('m2') || n.includes('m3') || n.includes('m4')) return 'mac'
  if (osName === 'Windows' && (n.includes('笔记本') || n.includes('laptop'))) return 'mobile'
  return 'idle'
}

export function DeviceArt({
  scene,
  active,
  accent,
}: {
  scene: Scene
  active: boolean
  accent: string
}) {
  return (
    <div
      style={{
        position: 'relative',
        width: '100%',
        height: '100%',
        display: 'grid',
        placeItems: 'center',
      }}
    >
      {active && (
        <div
          aria-hidden="true"
          style={{
            position: 'absolute',
            inset: '-8% -4%',
            borderRadius: '50%',
            background: `radial-gradient(circle at 50% 58%, ${accent}1a 0%, ${accent}08 46%, transparent 72%)`,
            pointerEvents: 'none',
          }}
        />
      )}
      <img
        src={ART[scene]}
        alt=""
        draggable={false}
        style={{
          position: 'absolute',
          inset: 0,
          width: '100%',
          height: '100%',
          objectFit: 'contain',
          opacity: active ? 1 : 0.5,
          filter: active ? 'none' : 'grayscale(0.55)',
          transition: 'opacity 220ms ease-out, filter 220ms ease-out',
          userSelect: 'none',
        }}
      />
    </div>
  )
}
