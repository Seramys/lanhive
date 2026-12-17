# 架构说明

## 分层

```
┌──────────────────────────────────────────────────────────────┐
│ 前端（React 19 + TS + Vite）                                   │
│   Dashboard / Planner / Models / Routes / Jobs                │
│   SSE 订阅遥测，REST 下发控制，fetch 读流式网关                 │
└───────────────────────────┬──────────────────────────────────┘
                            │ JSON / SSE
┌───────────────────────────┴──────────────────────────────────┐
│ 协调器（Go，单二进制，内嵌前端）                                │
│                                                              │
│  api      HTTP 路由 / OpenAI 兼容网关 / SSE                    │
│  hub      部署生命周期 · 请求路由 · 作业队列 · 遥测             │
│  planner  五级成本模型（纯函数，可单测）                        │
│  store    内存状态 · 广播 · JSON 持久化                        │
│  engine   可插拔推理引擎适配器                                  │
│  agent    硬件探测 · 心跳（也被 agent 二进制复用）               │
└───────────────────────────┬──────────────────────────────────┘
                            │ 注册 / 心跳（HTTP）
┌───────────────────────────┴──────────────────────────────────┐
│ 节点 agent（Go，单二进制，无依赖）                              │
│   nvidia-smi / sysctl / PowerShell 探测                       │
│   可选：托管本地 Ollama / llama.cpp / vLLM                     │
└──────────────────────────────────────────────────────────────┘
```

## 三个关键设计决策

### 1. 部署时决策，请求时路由

"这个模型装不装得下"是模型级的静态事实。跨机切分的代价（每 token 每层两次
往返）是请求级要反复付的。所以：

- **部署时**：`planner.Plan` 跑一次五级评估，产出 `Deployment`。
- **请求时**：`hub.Route` 只在已就绪的副本之间选择，O(1)。

如果把"切不切"放到每个请求上，等于每个请求都可能踩一次延迟陷阱。

### 2. 副本与切分是两种不同的东西

| | 副本 | 切分 |
|---|---|---|
| 数据 | `ReplicaNodes` | `LayerSplit` |
| 每台机器 | 完整模型 | 部分层 |
| 掉一台 | 只影响那台 | 整个请求作废 |
| 单请求速度 | 不变 | 受链路延迟支配 |
| 吞吐 | 线性增长 | 不变 |

两者在 `PlanOption` / `Deployment` 上用不同字段表达，前端也分开渲染。
早期版本把副本的节点列表当切分语义拼起来，导致 UI 显示"全量 · a + b + d"，
这是已修复的真实缺陷。

### 3. 引擎是适配器，控制面不碰 CUDA

`engine.Adapter` 只有两个方法：`Chat`（流式）和 `Healthy`。已实现 demo /
ollama / llamacpp / vllm。换引擎不动调度器和网关。

## 数据流：一次请求

```
客户端 POST /v1/chat/completions
  → api.handleChat
  → hub.CompleteWithRoute
      → hub.Route          选副本（队列最短 → 会话粘性 → 吞吐最高）
      → 立即写 X-Lanhive-Node / X-Lanhive-Reason 响应头
      → engine.Chat        流式产出 token
  → api 逐块写 "data: {...}\n\n" 并 Flush
  → hub 结束时更新计数、写 trace、广播快照
```

**为什么响应头必须在流开始前写**：第一个 SSE 块 flush 之后，HTTP 头已经
上线，之后 `Header().Set` 不再生效。所以 `CompleteWithRoute` 在返回流之前
就把路由决策交出来。

## 状态与并发

- `store` 用单个 `RWMutex` 保护全部状态。
- **不可重入**：`UpdateDeployment` 的回调里不能再调用 `store.Node` 等方法，
  否则死锁。挂载部署到节点必须在回调外做——这是已修复的真实缺陷。
- 广播通过每个订阅者一个有缓冲的 channel，满了就丢帧（快照是幂等的）。

## 前端

- 无 UI 框架依赖，只有 React + 手写 CSS 变量体系（`styles.css` 顶部的设计令牌）。
- 图标是内联 SVG，不依赖字体 CDN——自托管产品不能要求外网。
- 图表：波形用 Catmull-Rom 转三次贝塞尔，环图用 `stroke-dasharray`。
- 状态：`App` 持有快照，页面组件是纯展示 + 局部交互。

## 桌面外壳

`internal/desktop` 把协调器包成一个桌面应用：

- **无边框窗口**：`SetWindowLongPtrW` 去掉 `WS_CAPTION`，页面自身即窗口。
  顶部 30px 是拖动区，右上角三个按钮通过 `webview.Bind` 回调到 Go。
- **DPI 感知**：`SetProcessDpiAwareness(PER_MONITOR_AWARE_V2)` 必须在建窗之前调用，
  否则 Windows 会整窗位图拉伸，字全部发虚。这是 init() 而不是 main() 里的原因。
- **端口**：监听 `127.0.0.1:0` 由系统分配，永不冲突。
- **数据**：`%APPDATA%\Lanhive`，退出时落盘校准数据并回收 RPC 进程。

前端通过 `window.lanhive` 判断自己是否运行在桌面壳里，浏览器中这三个按钮
不渲染。

## 跨机切分的执行链路

```
planner.Plan          产出 model.Stage 列表（节点 + 层数 + 默认端口）
hub.Deploy            用节点上报的 Host/RPCPort 覆盖地址，engine 置为 "rpc"
hub.provision         adapter 实现 Lifecycle → 交给 RPCManager.Provision
hub.Deploy            对远端阶段下发 rpc-start 指令（agent 按需拉起 rpc-server）
RPCManager.Provision  本地阶段起 rpc-server → 等所有端口 → 起 llama-server
                      -m <gguf> --rpc a,b --tensor-split w0,w1
                      等 /health 200 → 记录 http 端口
hub.finishOnline      状态置 ready，EngineAddr 写入部署
gateway               普通 OpenAI 请求打到那个 llama-server
hub.Undeploy          RPCManager.Teardown 杀掉整棵进程树
```

失败路径同样重要：缺二进制、缺 GGUF、端口 30 秒不响应，都会让部署进入
`failed` 并把原因写进步骤与事件流，而不是静默卡在 loading。

## 实测校准的闭环

```
请求结束
  → 用首个 token 到最后一个 token 的耗时算真实 tok/s
  → Calibrator.Record(kind, quant, nodes, measured, predicted)
  → EMA(α=0.25)，样本数 +1
下次 PlanFor
  → Calibrator.Factor() 返回 clamped 比例（样本 <3 时恒为 1）
  → 每个可行选项的 tokps ×= factor，备注标注「实测修正 ×N」
  → 重新挑选最优项
```

校准数据存在 `calibration.json`，键是 `kind|quant|排序后的节点列表`，
与节点顺序无关。这一层让规划器随集群运行时间变长而变准。

## 真实数据原则

界面上的每个数字都必须来自真实来源。历史版本里有过几处编造，现已全部移除：

| 位置 | 曾经的假数据 | 现在 |
|---|---|---|
| 波形图 | `18+i%11` 预填 + `sin()` 合成曲线 | 每秒实际生成的 token 数 |
| KV 命中率 | `0.82 + rand()` | 会话粘性命中 / 总路由次数 |
| 路由延迟 | `0.2 + rand()*0.4` | `time.Since(start)` 实测 |
| 演示节点 | 桌面端默认载入 4 台假设备 | 默认空集群，`-demo` 才载入 |
| 部署耗时 | 固定的 sleep 序列 | 引擎真实就绪（拉取 + 预热 / `/health`） |

`TestFreshClusterIsEmpty` 是这条原则的守卫：新建的协调器必须报告零节点、
零显存、零吞吐、零 KV 命中、全零波形。

## 设备加入链路

```
新设备                     局域网                    协调器
  │                          │                         │
  │ UDP 广播 LANHIVE_DISCOVER (每个网卡子网)          │
  ├─────────────────────────>│────────────────────────>│ 47823 每个网卡
  │                          │                         │
  │<─────────────────────────│─────────────────────────┤ {host, port, token}
  │                          │                         │
  │ POST /api/nodes/register (X-Lanhive-Token)      │
  ├─────────────────────────>│────────────────────────>│ 校验令牌 → 写入节点表
  │                          │                         │
  │ 每 5 秒心跳 + 硬件探测                                │
  ├─────────────────────────>│────────────────────────>│ UI 实时更新
```

**为什么每个网卡单独监听**：多网卡机器上绑定 `0.0.0.0` 的 UDP 套接字可能从
错误的网卡回复，发送方永远收不到。协调器为每个本地 IPv4 单独开套接字，
并用收到探测的那个地址作为回复地址，保证路由可用。

agent 端同样向每个子网的定向广播地址各发一次，而不是只走默认路由。

## 链路实测与模式持久化

- **链路实测**：agent 启动时与每 5 分钟通过 `/api/link` 做 5 次 RTT 采样取最小值、
  通过 `/api/probe?mb=4` 下载 4MB 测吞吐，把真实 `LinkMbps` / `LinkRTTms` 随心跳上报。
  此前这两个字段是写死的 1000 Mbps / 0.6 ms，使规划器的第五级判定形同虚设。
- **多卡带宽**：规划器使用 `Node.GPUAggregateBW()`（节点上全部 GPU 带宽之和）而非
  最快单卡，因为层分布到多卡时每张卡只读自己那部分权重。
- **模式持久化**：`POST /api/mode` 把 `efficiency` / `local` 写入设置；前端开关调用
  它，并在部署与规划请求里带上 `mode`。本地隐私模式下不跨机：第五级（切分）不可行，
  第二级也只选单台机器、不做跨机副本。
- **设置即时生效**：`PUT /api/settings` 解码为补丁（未提交的字段保持原值），引擎改动
  通过 `hub.ApplyEngine` 立即换适配器并补建 RPC 管理器；只有监听地址需要下次启动生效，
  界面明确标注。

## 健康检查与故障转移

- `hub.healthLoop` 每 10 秒检查所有 `ready` / `degraded` 部署：承载节点全部离线或
  `Adapter.Healthy` 连续 3 次失败 → 置 `degraded` 并移出路由；恢复后自动回到 `ready`。
- 网关请求在首个 token 产出前失败会自动换一个健康副本重试一次。响应头仍在流开始前写出。
- 服务重启后，持久化的部署以 `degraded` 恢复；`hub.Restore` 会重新下发装载指令，
  引擎可达后由健康循环提升回 `ready`。
- 节点心跳即在线：心跳会把被标记离线的节点恢复为 `online`（休眠状态除外）。

## 鉴权

- 配置了 `-token` 或设置里的 `authToken` 时，来自非回环地址的 `/api/*` 与 `/v1/*`
  必须携带 `Authorization: Bearer <令牌>`（或 `X-Lanhive-Token`）。桌面端首次启动会
  自动生成一个访问令牌，局域网默认关闭。
- 回环免鉴权的判定同时检查来源地址与 `Host`：DNS rebinding 的请求带的是攻击者域名，
  不会命中。带请求体的 POST/PUT 必须是 `application/json`，跨站表单无法伪造。
- 加入令牌只允许注册与心跳两个端点，不能删节点、改共享或唤醒。
- 每个节点在注册时获得独立凭据（`X-Lanhive-Node-Secret`），心跳凭据不符即 403，
  加入令牌无法冒充已注册机器。
- 接受局域网邀请前，agent 会向对方协调器核对加入令牌，非私网地址一律拒绝。
- CORS 只回显精确匹配的回环来源（`url.Parse` 解析后比较主机），不再接受
  `http://localhost.evil.com` 这类前缀伪装。
- 更新端点要求访问令牌，并校验发布方提供的 SHA-256（发布流程附带 `.sha256`）。

## 副本内路由（replica targets）

一个 `Deployment` 现在可以包含多个真正可服务的副本：

- `ReplicaNodes` 记录副本主机，`ReplicaAddrs` 记录每台主机上的引擎地址；
- `replicaTargets()` 把部署展开成若干 `(host, addr, key)` 目标，路由、健康检查、作业派发都在目标粒度工作；
- 负载键是 `depID|nodeID`，在飞 token 数、请求数、并发上限都按副本统计；
- 会话粘性绑定到副本（KV 前缀缓存存在于某个引擎上），但当该副本明显更忙时会让位给负载最轻的副本；
- 单副本部署与多副本部署走同一套代码路径。

没有 `ReplicaAddrs` 时，"3 个副本"只会有 1 个引擎在服务——这是本轮修复的功能缺口。

## 远程装载（agent 指令通道）

协调器不需要在节点上开新端口，也不需要跨机管理进程：

```
coordinator: Store.PushCommand(nodeID, {action:"load", gguf, ngl, ctx})
      ↓ 随下一次 /api/nodes/heartbeat 响应下发
agent: Loader.load → llama-server -m <gguf> -ngl <n> -c <ctx> -np <n> --port <free> --host 0.0.0.0
      ↓ 下一次心跳 Node.EngineLoads[depID] = "http://<节点局域网地址>:<port>"
coordinator: waitRemoteLoads → Deployment.ReplicaAddrs / EngineAddr → ready
```

**为什么是局域网地址**：引擎绑定 `0.0.0.0`，agent 上报 `lanAddr()` 推导出的地址。
早期版本上报 `127.0.0.1`，协调器从自己机器连过去必然失败——这是多机推理不可用的真实缺陷。

下线时下发 `unload`，agent 终止对应进程。装载失败会写成 `error: ...` 回传，部署进入
`failed` 并带上原因，不会静默卡在 loading。

切分阶段同理：`hub.Deploy` 对每个远端阶段下发 `rpc-start`（带端口），agent 拉起
`rpc-server -H 0.0.0.0 -p <port>` 并在心跳里回报 `RPCPort` / `RPCRunning`；下线时下发
`rpc-stop`。

## 持久化与计数

- `Store.Save()` 只置脏标记，由 `StartPersist` 每秒最多落盘一次；`save()` 在锁内复制值，
  避免与并发更新产生数据竞争。
- 部署记录随状态文件恢复（以 `degraded` 起，`AutoDeploy=false` 时丢弃），`TokensToday` / `RequestsToday` 跨日清零；重启前处于 running 的作业会回到队列。
- 路由负载按在飞 token 数（`max_tokens` 之和）计算，会话粘性条目 30 分钟过期清理。
- `IdleUnloadMin` 到点自动下线部署并释放引擎资源；0 关闭。

## 设置项的实际落点

| 设置 | 生效位置 |
|---|---|
| `mode` | 规划器第五级、部署记录；UI 开关与 `/api/mode` |
| `allowSlowLink` | `planner.tier5Split`：低于 2.5GbE 的切分是否可行 |
| `idleUnloadMin` | `hub.checkIdle`：空闲部署自动下线 |
| `autoDeploy` | `hub.StartWorkers`：重启后是否保留恢复的部署 |
| `maxQueue` | `POST /api/jobs` 的容量校验 |
| `authToken` | `/api/*` 与 `/v1/*` 的 Bearer 鉴权（回环豁免） |
| `listen` | 桌面端绑定的网卡地址 |
