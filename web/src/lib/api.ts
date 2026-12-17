import type {
  CalibrationObservation,
  CatalogModel,
  Deployment,
  DiscoveredAgent,
  HFCandidate,
  HFDetail,
  HFRepo,
  Job,
  ModelFile,
  ModelProgress,
  Plan,
  Snapshot,
  UpdateInfo,
  UpdateProgress,
} from './types'

const base = ''

/** Access token for LAN access, remembered locally when the user sets one.
 *  The desktop app on the same machine is exempt (loopback), so this is only
 *  needed when the UI is opened from another device. */
const TOKEN_KEY = 'lanhive-token'

export function setLocalToken(tok: string) {
  if (tok) localStorage.setItem(TOKEN_KEY, tok)
  else localStorage.removeItem(TOKEN_KEY)
}

export function getLocalToken(): string {
  return localStorage.getItem(TOKEN_KEY) ?? ''
}

function authHeaders(extra?: Record<string, string>): Record<string, string> {
  const h: Record<string, string> = { ...(extra ?? {}) }
  const tok = getLocalToken()
  if (tok) h.Authorization = `Bearer ${tok}`
  return h
}

async function j<T>(res: Response): Promise<T> {
  if (!res.ok) {
    const body = await res.text()
    let msg = body
    try {
      msg = JSON.parse(body).error ?? body
    } catch {
      /* keep raw */
    }
    throw new Error(msg || `HTTP ${res.status}`)
  }
  return res.json() as Promise<T>
}

export interface NetworkInfo {
  addresses: string[] | null
  token: string
  /** The access token a browser on another machine must present. */
  accessToken?: string
  port: number
}

export const api = {
  state: () => fetch(`${base}/api/state`, { headers: authHeaders() }).then((r) => j<Snapshot>(r)),
  /** Lanhive agents seen on the LAN, joined or not. */
  scan: () =>
    fetch(`${base}/api/scan`, { headers: authHeaders() }).then((r) => j<{ agents: DiscoveredAgent[] | null }>(r)),
  /** Check the release feed for a newer version. */
  updateCheck: () =>
    fetch(`${base}/api/update/check`, { headers: authHeaders() }).then((r) => j<UpdateInfo>(r)),
  /** Current installer download progress. */
  updateProgress: () =>
    fetch(`${base}/api/update/progress`, { headers: authHeaders() }).then((r) => j<UpdateProgress>(r)),
  /** Start downloading the installer. */
  updateDownload: () =>
    fetch(`${base}/api/update/download`, { method: 'POST', headers: authHeaders() }).then((r) =>
      j<UpdateProgress>(r),
    ),
  /** Run the downloaded installer and restart into the new version. */
  updateApply: () =>
    fetch(`${base}/api/update/apply`, { method: 'POST', headers: authHeaders() }).then((r) =>
      j<{ ok: boolean }>(r),
    ),
  version: () =>
    fetch(`${base}/api/version`, { headers: authHeaders() }).then((r) =>
      j<{ version: string; repo: string }>(r),
    ),
  /** Invite a machine on the LAN to join this cluster. */
  connectDevice: (host: string) =>
    fetch(`${base}/api/scan/connect`, {
      method: 'POST',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ host }),
    }).then((r) => j<{ ok: boolean; host: string }>(r)),
  catalog: () => fetch(`${base}/api/catalog`, { headers: authHeaders() }).then((r) => j<CatalogModel[]>(r)),
  /** LAN addresses the coordinator is reachable on, plus the current join token. */
  networks: () => fetch(`${base}/api/networks`, { headers: authHeaders() }).then((r) => j<NetworkInfo>(r)),
  /** Invalidate the current join token and return the replacement. */
  rotateEnrollToken: () =>
    fetch(`${base}/api/enroll/rotate`, { method: 'POST', headers: authHeaders() }).then((r) =>
      j<{ token: string }>(r),
    ),
  /** Measured-vs-predicted calibration observations. */
  calibration: () =>
    fetch(`${base}/api/calibration`, { headers: authHeaders() }).then((r) => j<CalibrationObservation[]>(r)),
  plan: (modelId: string, quant?: string, mode?: string, tier?: number, singleReplica?: boolean) => {
    const qs = new URLSearchParams()
    if (quant) qs.set('quant', quant)
    if (mode) qs.set('mode', mode)
    if (tier) qs.set('tier', String(tier))
    if (singleReplica) qs.set('replicas', '1')
    const suffix = qs.toString() ? `?${qs}` : ''
    return fetch(`${base}/api/plan/${modelId}${suffix}`, { headers: authHeaders() }).then((r) => j<Plan>(r))
  },
  deployments: () => fetch(`${base}/api/deployments`, { headers: authHeaders() }).then((r) => j<Deployment[]>(r)),
  jobs: () => fetch(`${base}/api/jobs`, { headers: authHeaders() }).then((r) => j<Job[]>(r)),
  deploy: (modelId: string, quant?: string, mode?: string, tier?: number, singleReplica?: boolean) =>
    fetch(`${base}/api/deploy`, {
      method: 'POST',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ modelId, quant, mode, tier, replicas: singleReplica ? 1 : 0 }),
    }).then((r) => j<{ id: string }>(r)),
  undeploy: (id: string) =>
    fetch(`${base}/api/deploy/${id}`, { method: 'DELETE', headers: authHeaders() }).then((r) => j<{ ok: boolean }>(r)),
  removeNode: (id: string) =>
    fetch(`${base}/api/nodes/${id}`, { method: 'DELETE', headers: authHeaders() }).then((r) => j<{ ok: boolean }>(r)),
  /** Add an existing engine by address, without installing an agent. */
  addManualNode: (address: string, name: string, engine: string) =>
    fetch(`${base}/api/nodes/manual`, {
      method: 'POST',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ address, name, engine }),
    }).then((r) =>
      j<{ ok: boolean; id: string; probe: { engine: string; models: string[] | null; detail: string } }>(r),
    ),
  setSharing: (id: string, sharing: boolean) =>
    fetch(`${base}/api/nodes/${id}/sharing`, {
      method: 'POST',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ sharing }),
    }).then((r) => j<{ ok: boolean }>(r)),
  submitJob: (modelId: string, prompt: string, maxTokens: number, priority = 0) =>
    fetch(`${base}/api/jobs`, {
      method: 'POST',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ modelId, prompt, maxTokens, priority }),
    }).then((r) => j<{ id: string }>(r)),
  cancelJob: (id: string) =>
    fetch(`${base}/api/jobs/${id}/cancel`, { method: 'POST', headers: authHeaders() }).then((r) => j<{ ok: boolean }>(r)),
  setMode: (mode: 'efficiency' | 'local') =>
    fetch(`${base}/api/mode`, {
      method: 'POST',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ mode }),
    }).then((r) => j<{ mode: string }>(r)),
  getSettings: () => fetch(`${base}/api/settings`, { headers: authHeaders() }).then((r) => j<Record<string, unknown>>(r)),
  putSettings: (s: Record<string, unknown>) =>
    fetch(`${base}/api/settings`, {
      method: 'PUT',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(s),
    }).then((r) => j<Record<string, unknown>>(r)),

  /** GGUF files on disk. */
  modelFiles: () =>
    fetch(`${base}/api/models/files`, { headers: authHeaders() }).then((r) =>
      j<{ files: ModelFile[]; dir: string; budgetGB: number; enabled: boolean }>(r),
    ),
  /** Start downloading a GGUF from a URL. */
  downloadModel: (url: string, name?: string, dir?: string) =>
    fetch(`${base}/api/models/download`, {
      method: 'POST',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ url, name, dir }),
    }).then((r) => j<{ ok: boolean }>(r)),
  /** Progress of one model download. */
  modelProgress: (name: string) =>
    fetch(`${base}/api/models/progress?name=${encodeURIComponent(name)}`, { headers: authHeaders() }).then((r) =>
      j<ModelProgress>(r),
    ),
  /** Delete a GGUF from disk. */
  deleteModel: (name: string) =>
    fetch(`${base}/api/models/files/${encodeURIComponent(name)}`, {
      method: 'DELETE',
      headers: authHeaders(),
    }).then((r) => j<{ ok: boolean }>(r)),
  /** List GGUF files in a Hugging Face repository. */
  searchModels: (repo: string) =>
    fetch(`${base}/api/models/search?repo=${encodeURIComponent(repo)}`, { headers: authHeaders() }).then((r) =>
      j<{ files: HFCandidate[] }>(r),
    ),
  /** The complete model card, for the "read more" action. */
  repoReadme: (repo: string) =>
    fetch(`${base}/api/models/search?repo=${encodeURIComponent(repo)}&readme=1`, { headers: authHeaders() }).then(
      (r) => j<{ readme: string }>(r),
    ),
  /** Full repository card: metadata, README and files. */
  repoDetail: (repo: string) =>
    fetch(`${base}/api/models/search?repo=${encodeURIComponent(repo)}&detail=1`, { headers: authHeaders() }).then(
      (r) => j<HFDetail>(r),
    ),
  /** Most downloaded GGUF repositories on the Hub. */
  trendingModels: (limit = 24) =>
    fetch(`${base}/api/models/trending?limit=${limit}`, { headers: authHeaders() }).then((r) =>
      j<{ repos: HFRepo[]; offline: boolean }>(r),
    ),
  /** Search the Hub for repositories, the way its own search box works. */
  searchRepos: (q: string, limit = 20) =>
    fetch(`${base}/api/models/search?q=${encodeURIComponent(q)}&limit=${limit}`, { headers: authHeaders() }).then((r) =>
      j<{ repos: HFRepo[] }>(r),
    ),
}

/** Opens the telemetry SSE stream and calls `onSnap` for every snapshot. */
export function openStream(onSnap: (s: Snapshot) => void, onError?: (e: Event) => void): () => void {
  const tok = getLocalToken()
  const es = new EventSource(`${base}/api/stream${tok ? `?token=${encodeURIComponent(tok)}` : ''}`)
  es.onmessage = (ev) => {
    try {
      onSnap(JSON.parse(ev.data) as Snapshot)
    } catch {
      /* ignore malformed frame */
    }
  }
  es.onerror = (e) => onError?.(e)
  return () => es.close()
}

export interface ChatCallbacks {
  onRoute?: (node: string, reason: string) => void
  onDelta?: (text: string) => void
  onDone?: (full: string) => void
  onError?: (err: string) => void
}

/** Streams a chat completion through the OpenAI-compatible gateway. */
export async function streamChat(
  model: string,
  messages: { role: string; content: string }[],
  maxTokens: number,
  cb: ChatCallbacks,
  signal?: AbortSignal,
): Promise<void> {
  const res = await fetch(`${base}/v1/chat/completions`, {
    method: 'POST',
    headers: authHeaders({ 'Content-Type': 'application/json' }),
    body: JSON.stringify({ model, messages, max_tokens: maxTokens, stream: true }),
    signal,
  })
  if (!res.ok) {
    const txt = await res.text()
    let msg = txt
    try {
      msg = JSON.parse(txt).error ?? txt
    } catch {
      /* keep */
    }
    cb.onError?.(msg || `HTTP ${res.status}`)
    return
  }
  cb.onRoute?.(res.headers.get('X-Lanhive-Node') ?? '', res.headers.get('X-Lanhive-Reason') ?? '')

  const reader = res.body?.getReader()
  if (!reader) {
    cb.onError?.('浏览器不支持流式读取')
    return
  }
  const decoder = new TextDecoder()
  let buf = ''
  let full = ''
  for (;;) {
    const { value, done } = await reader.read()
    if (done) break
    buf += decoder.decode(value, { stream: true })
    const parts = buf.split('\n\n')
    buf = parts.pop() ?? ''
    for (const part of parts) {
      const line = part.trim()
      if (!line.startsWith('data:')) continue
      const payload = line.slice(5).trim()
      if (payload === '[DONE]') {
        cb.onDone?.(full)
        return
      }
      try {
        const chunk = JSON.parse(payload)
        if (chunk.error) {
          cb.onError?.(String(chunk.error))
          continue
        }
        // The gateway reports the chosen replica in the first chunk: headers
        // are already committed by the time the stream starts.
        const meta = chunk.x_lanhive
        if (meta && (meta.node || meta.reason)) {
          cb.onRoute?.(String(meta.node ?? ''), String(meta.reason ?? ''))
        }
        const delta = chunk.choices?.[0]?.delta?.content
        if (delta) {
          full += delta
          cb.onDelta?.(delta)
        }
      } catch {
        /* ignore partial frames */
      }
    }
  }
  cb.onDone?.(full)
}
