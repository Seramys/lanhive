/**
 * Minimal i18n.
 *
 * The app is a single-binary desktop product with no network at runtime, so a
 * library is unnecessary: a typed dictionary and one hook cover it. Messages
 * are looked up by key, which makes a missing translation a compile error
 * rather than a blank label at runtime.
 *
 * Adding a language: extend `Messages` with the same keys, then add it to
 * `dictionaries`. TypeScript reports every key the new language is missing.
 */

export type Lang = 'zh' | 'en'

/** Every user-visible string in the app. */
export interface Messages {
  // Navigation
  navDashboard: string
  navPlanner: string
  navRoutes: string
  navJobs: string
  navModels: string
  navCalibration: string
  navDevices: string
  navSettings: string

  // Common
  commonCancel: string
  commonClose: string
  commonSave: string
  commonSaved: string
  commonDelete: string
  commonLoading: string
  commonSearching: string
  commonDownload: string
  commonDownloaded: string
  commonRetry: string
  commonError: string
  commonUnknown: string

  // Models page
  modelsTitle: string
  modelsSubtitle: string
  modelsSearchPlaceholder: string
  modelsFromHub: string
  modelsLocal: string
  modelsLocalSub: string
  modelsRepoCount: string
  modelsNoMatch: string
  modelsTrending: string
  modelsTrendingSub: string
  modelsBuiltin: string
  modelsBuiltinSub: string
  modelsViewPlan: string
  modelsDeploy: string
  modelsDeploying: string
  modelsRedeploy: string
  modelsKvUpper: string
  modelsDownloads: string
  modelsLikes: string
  modelsDetailTitle: string
  modelsReadme: string
  modelsExpand: string
  modelsLoadingText: string
  modelsDownloadTo: string
  modelsDefaultDir: string
  modelsLocalFile: string
  modelsLocalPath: string
  modelsLastUsed: string
  modelsDeleteFile: string
  modelsFileSize: string

  // Planner
  plannerTitle: string
  plannerSubtitle: string
  plannerAuto: string
  plannerSingle: string
  plannerSplit: string
  plannerScope: string
  plannerQuant: string
  plannerFirstToken: string
  plannerFullLoad: string
  plannerBest: string
  plannerCannotDeploy: string

  // Settings
  settingsTitle: string
  settingsSubtitle: string
  settingsEngine: string
  settingsEngineDesc: string
  settingsSchedule: string
  settingsQueue: string
  settingsToken: string
  settingsRestart: string
  settingsCheckUpdate: string
  settingsVersion: string

  // Dashboard / cluster
  dashTitle: string
  dashNodes: string
  dashSharedVram: string
  dashOnline: string
  dashQueue: string
  dashRequestsToday: string
  dashTokensToday: string
  dashMode: string
  dashModeEfficiency: string
  dashModeLocal: string
  dashTraces: string
  dashNoEvents: string

  // Devices
  devicesTitle: string
  devicesSubtitle: string
  devicesManualAdd: string
  devicesJoinToken: string
  devicesAccessToken: string
  devicesConnected: string
  devicesRotate: string
  devicesCopy: string
  devicesCopied: string

  // Statuses
  statusReady: string
  statusLoading: string
  statusPlanning: string
  statusDegraded: string
  statusFailed: string

  // Update
  updateAvailable: string
  updateDownloading: string
  updateReady: string
  updateApply: string
  updateLatest: string
}

const zh: Messages = {
  navDashboard: '多设备舞台',
  navPlanner: '五级规划',
  navRoutes: '网关路由',
  navJobs: '批处理',
  navModels: '模型目录',
  navCalibration: '实测校准',
  navDevices: '添加设备',
  navSettings: '设置',

  commonCancel: '取消',
  commonClose: '关闭',
  commonSave: '保存',
  commonSaved: '已保存',
  commonDelete: '删除',
  commonLoading: '加载中…',
  commonSearching: '搜索中…',
  commonDownload: '下载',
  commonDownloaded: '已下载',
  commonRetry: '重试',
  commonError: '出错了',
  commonUnknown: '未知',

  modelsTitle: '模型目录',
  modelsSubtitle: '搜索 Hugging Face，或从下方热门模型里挑一个；点开卡片看详情',
  modelsSearchPlaceholder: '搜索 Hugging Face，例如 deepseek、qwen2.5、llama3',
  modelsFromHub: '来自 Hugging Face',
  modelsLocal: '本机模型',
  modelsLocalSub: '个文件 · 已下载到本地',
  modelsRepoCount: '个仓库',
  modelsNoMatch: '没有找到匹配的模型，换个关键词试试。',
  modelsTrending: 'Hugging Face 热门',
  modelsTrendingSub: '按下载量排序',
  modelsBuiltin: '内置模型（含架构参数）',
  modelsBuiltinSub: '这些模型带层数、KV、量化等完整信息，规划器能精确估算速度',
  modelsViewPlan: '查看规划',
  modelsDeploy: '部署',
  modelsDeploying: '部署中…',
  modelsRedeploy: '再部署',
  modelsKvUpper: 'KV 上限',
  modelsDownloads: '下载',
  modelsLikes: '赞',
  modelsDetailTitle: 'Hugging Face 仓库详情',
  modelsReadme: '模型说明',
  modelsExpand: '展开全文',
  modelsLoadingText: '正在读取仓库信息…',
  modelsDownloadTo: '下载到',
  modelsDefaultDir: '留空使用默认模型目录',
  modelsLocalFile: '本机模型文件',
  modelsLocalPath: '路径',
  modelsLastUsed: '最近使用',
  modelsDeleteFile: '删除文件',
  modelsFileSize: '大小',

  plannerTitle: '五级规划器',
  plannerSubtitle: '同一个模型，五条部署路径。Lanhive 逐级比较预计速度，选出最优的那一条',
  plannerAuto: '自动（最快）',
  plannerSingle: '单副本',
  plannerSplit: '多机切分',
  plannerScope: '部署范围',
  plannerQuant: '量化',
  plannerFirstToken: '首 token',
  plannerFullLoad: '满载',
  plannerBest: '最优',
  plannerCannotDeploy: '无法部署',

  settingsTitle: '设置',
  settingsSubtitle: '调度、恢复与安全策略。除监听地址外均立即生效',
  settingsEngine: '推理引擎',
  settingsEngineDesc: '这台机器（以及用同样配置的节点）用哪个引擎跑模型',
  settingsSchedule: '调度',
  settingsQueue: '队列与安全',
  settingsToken: '访问令牌',
  settingsRestart: '重启恢复',
  settingsCheckUpdate: '检查更新',
  settingsVersion: '当前版本',

  dashTitle: '多设备舞台',
  dashNodes: '联通设备',
  dashSharedVram: '共享显存',
  dashOnline: '在线',
  dashQueue: '队列',
  dashRequestsToday: '请求',
  dashTokensToday: 'tokens',
  dashMode: '调度模式',
  dashModeEfficiency: '效率协同',
  dashModeLocal: '本地隐私',
  dashTraces: '事件流',
  dashNoEvents: '暂无事件',

  devicesTitle: '添加设备',
  devicesSubtitle: '在另一台电脑上运行一条命令，它就会出现在这个集群里',
  devicesManualAdd: '已有 Ollama？直接填地址（不用装 agent）',
  devicesJoinToken: '加入令牌',
  devicesAccessToken: '访问令牌（局域网浏览器用）',
  devicesConnected: '已接入',
  devicesRotate: '轮换',
  devicesCopy: '复制',
  devicesCopied: '已复制',

  statusReady: '就绪',
  statusLoading: '装载中',
  statusPlanning: '规划中',
  statusDegraded: '降级',
  statusFailed: '失败',

  updateAvailable: '有新版本',
  updateDownloading: '下载中',
  updateReady: '可以安装',
  updateApply: '重启并更新',
  updateLatest: '已是最新版本',
}

const en: Messages = {
  navDashboard: 'Stage',
  navPlanner: 'Planner',
  navRoutes: 'Gateway',
  navJobs: 'Jobs',
  navModels: 'Models',
  navCalibration: 'Calibration',
  navDevices: 'Add device',
  navSettings: 'Settings',

  commonCancel: 'Cancel',
  commonClose: 'Close',
  commonSave: 'Save',
  commonSaved: 'Saved',
  commonDelete: 'Delete',
  commonLoading: 'Loading…',
  commonSearching: 'Searching…',
  commonDownload: 'Download',
  commonDownloaded: 'Downloaded',
  commonRetry: 'Retry',
  commonError: 'Something went wrong',
  commonUnknown: 'Unknown',

  modelsTitle: 'Models',
  modelsSubtitle: 'Search Hugging Face, or pick one from the popular list below; open a card for details',
  modelsSearchPlaceholder: 'Search Hugging Face, e.g. deepseek, qwen2.5, llama3',
  modelsFromHub: 'From Hugging Face',
  modelsLocal: 'On this machine',
  modelsLocalSub: 'files · already downloaded',
  modelsRepoCount: 'repositories',
  modelsNoMatch: 'Nothing matched. Try a different keyword.',
  modelsTrending: 'Popular on Hugging Face',
  modelsTrendingSub: 'sorted by downloads',
  modelsBuiltin: 'Built-in models (with architecture detail)',
  modelsBuiltinSub: 'These carry layer, KV and quantisation data, so the planner can estimate speed precisely',
  modelsViewPlan: 'View plan',
  modelsDeploy: 'Deploy',
  modelsDeploying: 'Deploying…',
  modelsRedeploy: 'Deploy again',
  modelsKvUpper: 'KV at max ctx',
  modelsDownloads: 'downloads',
  modelsLikes: 'likes',
  modelsDetailTitle: 'Hugging Face repository',
  modelsReadme: 'Model card',
  modelsExpand: 'Show all',
  modelsLoadingText: 'Reading repository…',
  modelsDownloadTo: 'Download to',
  modelsDefaultDir: 'Leave empty for the default models directory',
  modelsLocalFile: 'Local model file',
  modelsLocalPath: 'Path',
  modelsLastUsed: 'Last used',
  modelsDeleteFile: 'Delete file',
  modelsFileSize: 'Size',

  plannerTitle: 'Planner',
  plannerSubtitle: 'One model, five deployment paths. Lanhive compares predicted speed and picks the fastest',
  plannerAuto: 'Auto (fastest)',
  plannerSingle: 'Single copy',
  plannerSplit: 'Split across machines',
  plannerScope: 'Scope',
  plannerQuant: 'Quantisation',
  plannerFirstToken: 'First token',
  plannerFullLoad: 'At full load',
  plannerBest: 'Best',
  plannerCannotDeploy: 'Cannot deploy',

  settingsTitle: 'Settings',
  settingsSubtitle: 'Scheduling, recovery and security. Everything except the listen address applies immediately',
  settingsEngine: 'Inference engine',
  settingsEngineDesc: 'Which engine this machine (and nodes with the same setting) uses',
  settingsSchedule: 'Scheduling',
  settingsQueue: 'Queue and security',
  settingsToken: 'Access token',
  settingsRestart: 'Restore on restart',
  settingsCheckUpdate: 'Check for updates',
  settingsVersion: 'Current version',

  dashTitle: 'Stage',
  dashNodes: 'Devices',
  dashSharedVram: 'Shared VRAM',
  dashOnline: 'online',
  dashQueue: 'Queue',
  dashRequestsToday: 'Requests',
  dashTokensToday: 'tokens',
  dashMode: 'Scheduling mode',
  dashModeEfficiency: 'Efficiency',
  dashModeLocal: 'Local only',
  dashTraces: 'Event stream',
  dashNoEvents: 'No events yet',

  devicesTitle: 'Add device',
  devicesSubtitle: 'Run one command on another computer and it joins this cluster',
  devicesManualAdd: 'Already running Ollama? Enter its address (no agent needed)',
  devicesJoinToken: 'Join token',
  devicesAccessToken: 'Access token (for LAN browsers)',
  devicesConnected: 'Joined',
  devicesRotate: 'Rotate',
  devicesCopy: 'Copy',
  devicesCopied: 'Copied',

  statusReady: 'Ready',
  statusLoading: 'Loading',
  statusPlanning: 'Planning',
  statusDegraded: 'Degraded',
  statusFailed: 'Failed',

  updateAvailable: 'Update available',
  updateDownloading: 'Downloading',
  updateReady: 'Ready to install',
  updateApply: 'Restart and update',
  updateLatest: 'Up to date',
}

const dictionaries: Record<Lang, Messages> = { zh, en }

const LANG_KEY = 'lanhive-lang'

/** Detect the initial language: stored choice, then the OS, then Chinese. */
export function initialLang(): Lang {
  const stored = localStorage.getItem(LANG_KEY)
  if (stored === 'zh' || stored === 'en') return stored
  const nav = navigator.language.toLowerCase()
  return nav.startsWith('zh') ? 'zh' : 'en'
}

export function storeLang(lang: Lang) {
  localStorage.setItem(LANG_KEY, lang)
}

export function messages(lang: Lang): Messages {
  return dictionaries[lang] ?? zh
}

export const LANGUAGES: { value: Lang; label: string }[] = [
  { value: 'zh', label: '中文' },
  { value: 'en', label: 'English' },
]
