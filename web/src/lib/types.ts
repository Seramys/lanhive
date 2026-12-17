export type NodeStatus = 'online' | 'sleeping' | 'offline'

export interface GPU {
  index: number
  name: string
  vramTotalMB: number
  vramUsedMB: number
  memBwGBps: number
  computeCap?: string
}

export interface Node {
  id: string
  name: string
  os: string
  arch: string
  host: string
  status: NodeStatus
  sharing: boolean
  agentVersion: string
  cpu: string
  cpuCores: number
  ramTotalMB: number
  ramUsedMB: number
  gpus: GPU[] | null
  diskFreeGB: number
  ssdBps: number
  linkMbps: number
  linkRttMs: number
  tags: string[] | null
  modelFiles: string[] | null
  engine: string
  engineAddr: string
  /** Port this node's rpc-server listens on for cross-node splits. */
  rpcPort?: number
  uptimeSec: number
  lastSeen: string
  tokps: number
  load: number
  deployments: string[] | null
  /** Agent actions this node can perform on request ("load" starts llama-server). */
  capabilities?: string[] | null
  /** Deployment id -> engine address loaded by the agent, or "error: ..." on failure. */
  engineLoads?: Record<string, string> | null
}

/** One stage of a cross-node llama.cpp RPC split. */
export interface Stage {
  nodeId: string
  layers: number
  rpcAddr?: string
}

export interface PlanStep {
  title: string
  detail: string
  status: 'done' | 'active' | 'pending' | 'warn'
}

export interface PlanOption {
  tier: number
  kind: string
  label: string
  nodes: string[] | null
  replicaNodes?: string[] | null
  layerSplit?: Record<string, number>
  stages?: Stage[]
  tokps: number
  viable: boolean
  note: string
  reason: string
  quant: string
  replicas: number
  gpuLayers?: number
  ttftMs?: number
  batchTokps?: number
}

export interface Plan {
  modelId: string
  modelName: string
  mode: string
  chosen: PlanOption
  options: PlanOption[]
  steps: PlanStep[]
  fileGB: number
  kvCacheGB: number
  prefillMs?: number
  createdAt: string
}

export interface Deployment {
  id: string
  modelId: string
  modelName: string
  quant: string
  tier: number
  kind: string
  mode: string
  nodes: string[]
  replicaNodes?: string[] | null
  /** Replica host -> engine address serving that copy. */
  replicaAddrs?: Record<string, string>
  layerSplit?: Record<string, number>
  status: 'planning' | 'loading' | 'ready' | 'degraded' | 'failed'
  engine: string
  /** Where this deployment's serving process listens. */
  engineAddr?: string
  /** Engine-side model name (Ollama tag or GGUF path). */
  engineModel?: string
  /** Ordered pipeline for a split deployment. */
  stages?: Stage[]
  localEnginePid?: number
  tokps: number
  reason: string
  steps: PlanStep[]
  replicas: number
  createdAt: string
  readyAt?: string
  /** Layer count handed to the engine at load time. */
  ngl?: number
  /** True when a node agent started the engine process for this deployment. */
  loadedByAgent?: boolean
  /** Drives idle unloading; absent means never used since it became ready. */
  lastUsedAt?: string
  requests: number
  tokens: number
  kvHitRate: number
}

export interface Job {
  id: string
  modelId: string
  prompt: string
  maxTokens: number
  priority: number
  status: 'queued' | 'running' | 'done' | 'failed' | 'cancelled'
  nodeId?: string
  deploymentId?: string
  queuePos: number
  etaSec: number
  tokens: number
  attempts?: number
  result?: string
  error?: string
  createdAt: string
  startedAt?: string
  finishedAt?: string
}

export interface Trace {
  id: string
  kind: string
  title: string
  detail: string
  status: string
  at: string
  durationMs: number
}

export interface Stats {
  sharedVramGB: number
  nodesOnline: number
  nodesTotal: number
  peakTokps: number
  kvHitRate: number
  totalTokps: number
  queueLen: number
  routeLatencyMs: number
  fullReplicaPct: number
  splitPct: number
  ssdPct: number
  requestsToday: number
  tokensToday: number
}

export interface Snapshot {
  nodes: Node[] | null
  deployments: Deployment[] | null
  jobs: Job[] | null
  traces: Trace[] | null
  stats: Stats
  wave: number[] | null
  ts: number
}

/** A Lanhive agent seen on the LAN that has not joined this cluster. */
export interface DiscoveredAgent {
  host: string
  name: string
  os: string
  arch: string
  cpuCores: number
  ramTotalMb: number
  gpuName: string
  vramGb: number
  engine: string
  joined: boolean
  lastSeen: number
}

/** A GGUF file on disk. */
export interface ModelFile {
  name: string
  path: string
  sizeGb: number
  modelId?: string
  quant?: string
  lastUsed: string
}

/** Download progress for a model file. */
export interface ModelProgress {
  running: boolean
  done: boolean
  error?: string
  received: number
  total: number
  percent: number
}

/** A Hugging Face repository that publishes GGUF files. */
export interface HFRepo {
  id: string
  name: string
  downloads: number
  likes: number
  updated?: string
}

/** Full detail for one Hugging Face repository. */
export interface HFDetail {
  id: string
  author: string
  downloads: number
  downloadsAllTime?: number
  likes: number
  pipelineTag?: string
  license?: string
  languages?: string[]
  baseModel?: string
  created?: string
  updated?: string
  gated: boolean
  /** GGUF metadata computed by the Hub (absent for non-GGUF repos). */
  ggufTotalGB?: number
  ggufArch?: string
  ggufContext?: number
  readme?: string
  readmeTruncated?: boolean
  files: HFCandidate[]
}

/** A GGUF file available in a Hugging Face repository. */
export interface HFCandidate {
  repo: string
  file: string
  size: number
  url: string
  quant?: string
}

/** Result of checking the release feed. */
export interface UpdateInfo {
  current: string
  latest: string
  available: boolean
  notes: string
  url: string
  asset: string
  assetName: string
  size: number
  published: string
}

/** Download progress for the installer. */
export interface UpdateProgress {
  running: boolean
  done: boolean
  error?: string
  received: number
  total: number
  percent: number
  version: string
}

export interface Quant {
  name: string
  bytesPerWeight: number
}

/** One measured-vs-predicted calibration observation from /api/calibration. */
export interface CalibrationObservation {
  key: string
  measured: number
  samples: number
  predicted: number
  lastSeen: string
}

/** Server-side settings object returned by GET/PUT /api/settings. */
export interface Settings {
  mode: string
  engine: string
  autoDeploy: boolean
  maxQueue: number
  idleUnloadMin: number
  allowSlowLink: boolean
  authToken: string
  enrollToken: string
  listen: string
}

export interface CatalogModel {
  id: string
  name: string
  family: string
  paramsB: number
  layers: number
  contextLen: number
  arch: string
  experts: number
  activeExperts: number
  defaultQuant: string
  quants: Quant[]
  fileGB: number
  kvCacheGB: number
  downloads: number
  license: string
  description: string
}
