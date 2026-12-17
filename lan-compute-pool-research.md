# 局域网算力共享跑本地模型 — 开源项目调研

调研日期：2026-12-14

## 0. 先分清两个完全不同的问题

"用所有设备的算力跑本地模型"有两种含义，技术路线、性能表现、工程量差一个数量级：

| | A. 一个请求切开用多台机器 | B. 多个请求分给多台机器 |
|---|---|---|
| 叫什么 | 模型并行（pipeline / tensor parallel） | 副本 + 路由 / 作业调度 |
| 典型项目 | exo、llama.cpp RPC、distributed-llama、Petals | GPUStack、Kalavai、LiteLLM、llama-swap、Ray |
| 适用 | 模型单机装不下（如 70B 塞进 3 台 24G 卡） | 模型单机装得下，想提高吞吐/并发 |
| 代价 | 每个 token 都要跨机传激活值，**受网络延迟支配**；一台掉线全废 | 几乎无额外代价，掉线只影响那台 |
| 单请求速度 | 通常**比单机还慢**（除万兆以上互联） | 不变 |
| 总吞吐 | 不变或略降 | **线性提升** |

结论：**朋友场景 90% 的价值在 B，不在 A。** 只有确实要跑超出单机显存的模型时才上 A。

## 1. 关键性能事实（有实测依据）

- llama.cpp RPC 在千兆有线下的实测：推理时网络吞吐只有 30–50 Mb/s，瓶颈不是带宽而是**每层每 token 两次往返的 RTT**；即使升到 2.5GbE，拆分后仍被"单机 + 更多 CPU 卸载"反超近一倍（Discussion #9136）。
- 优化 PR #24122 把单轮 RPC 流量从 ~287MB 压到 ~150MB，并指出 43 层模型每 token 有 86 次往返——延迟敏感是结构性的。
- 两机 + Wi-Fi 的对照测试：8B 慢 >50%，70B 慢 18%，**每一种拆分都比单机慢**。
- 10GbE 直连（0.17ms 往返）时才有正面收益，社区普遍建议 10GbE 起。
- 结论：**千兆有线 = 能跑但难受；Wi-Fi = 别想；2.5GbE = 勉强；10GbE/雷电 = 舒服。**

## 2. 项目清单

### 2.1 单模型跨机切分（路线 A）

**exo** — github.com/exo-explore/exo，Apache-2.0，~48k stars
- 无主从的 P2P 架构，Zenoh 自动发现局域网设备，无需配置。
- 按各设备可用内存自动分配层数，ring 拓扑 pipeline parallel，也支持 tensor parallel；新版后端是 MLX（Mac 优先），旧版支持 tinygrad/PyTorch/llama.cpp。
- 每台设备自带 API + 面板，端口 52415。
- 官方口径：pipeline parallel 是"池化显存"，不加速单请求；弱设备加入会拉高吞吐但拉低单请求延迟。
- 已实现 prefill/decode 分离：DGX Spark 做 prefill + Mac Studio 做 decode，实测 2.8×。
- 借鉴点：**自动发现 + 按内存比例切层 + 一键加入的体验**。

**llama.cpp RPC** — github.com/ggml-org/llama.cpp/tree/master/tools/rpc
- 每台从机跑 `rpc-server -H 0.0.0.0 -p 50052`，主机 `llama-server --rpc host1:50052,host2:50052`。
- 权重和 KV cache 按各设备可用显存**自动按比例切分**，`--tensor-split` 可手动覆盖。
- 支持 CUDA / ROCm / Metal / CPU 混合，异构友好。
- 坑：rpc-server **没有认证**，必须显式 `--allow-lan`；有 RDMA 分支（microsoft/llama.cpp-nd-usb4）解决 TCP 延迟。
- 借鉴点：**最通用的"借力"底座，几行命令就能验证你们的网络到底行不行**。

**distributed-llama** — github.com/b4rtaz/distributed-llama，~2.9k stars
- 纯 CPU（x86 AVX2 / ARM），C++，`make dllama dllama-api`。
- 纯 tensor parallel：每个节点持有**每一层**的一个切片，每个 token 每一层都交换激活值。
- 固定 2/4/8 节点，无 GPU 也能跑。
- 借鉴点：**极简实现，读源码理解 tensor parallel 通信开销的最佳样本**；生产不建议。

**Petals** — bigscience-workshop/petals
- 层切片 + DHT 记录"第 N 层在哪台机器"，面向公网大模型。
- 借鉴点：DHT 那套在局域网用不上，但**层位置寻址**的思路值得看。

### 2.2 多机副本 + 调度 + 路由（路线 B，推荐）

**GPUStack** — gpustack.ai，开源，最贴近"算力池"的成熟方案
- 架构：Server（API Server + Scheduler + Controllers）+ Worker（Runtime 探测 GPU、Serving Manager 管实例生命周期、Metric Exporter）。
- 调度器两阶段 **Filter → Score**：
  - Filter：集群 → GPU 匹配 → 标签匹配 → 后端兼容性 → 本地路径可用性 → **资源能否装下**。
  - Score：含 **model-file locality scorer**，优先派给已经缓存了模型文件的节点（冷启动快）。
- AI Gateway 基于 Higress，负责把请求路由到正确实例并负载均衡。
- 支持 vLLM / SGLang / TensorRT-LLM / MindIE 等后端；异构（NVIDIA/AMD/昇腾）统一管理。
- 分布式推理：按需拉起 **Ray 集群**跑跨机 vLLM。
- 借鉴点：**调度器的 filter/score 设计、模型本地性打分、gateway 与 worker 解耦**，几乎就是你要的那套链路的标准答案。

**Kalavai** — github.com/kalavai-net/kalavai-client
- 定位原话就是 "Aggregates compute from spare GPU capacity"，自托管。
- 一个 **seed 节点**（同一网络或共享 VPN 内），其他机器 `kalavai pool join <token>` 加入。
- 内置模板：vllm、llamacpp、sglang、aphrodite、petals、litellm、gpustack、boinc、ray。
- 借鉴点：**seed + join token 的极简入网流程**，以及"模板化 workload"的产品形态。你们要做的很可能就是它的一个子集。

**LiteLLM Proxy** — docs.litellm.ai
- 把每台机器上的 Ollama/vLLM 注册成**同名模型的多个 deployment**，router 自动负载均衡。
- 支持轮询/加权、session affinity、失败 cooldown 与 fallback、多实例共享状态（Redis）。
- 借鉴点：**"统一 OpenAI 接口 + 多副本路由"这层不要自己写**，直接用。

**llama-swap** — llama-swap.ai
- 单机上按需加载/卸载模型（省显存），**Peers** 功能可把请求转发到其他 llama-swap 实例或任意 `/v1` 服务。
- 与 LiteLLM 的分工：llama-swap 管"每台机器上跑哪个模型"，LiteLLM 管"这个请求去哪台机器"。

**Ray** — ray-project/ray
- Serve 做在线服务（OpenAI 兼容、prefix-aware 路由），Jobs 做批处理作业队列，跨节点天然支持。
- vLLM 多机直接 `--distributed-executor-backend ray`。
- 借鉴点：**要"提交任务、排队、失败重试"语义时，Ray Jobs 是最省事的现成积木**。

### 2.3 其他可参考

- **LocalAI**：自带 P2P 集群能力（不限局域网）。
- **KServe / Kubernetes + GPU Operator**：企业级，朋友场景太重。
- **SkyPilot / Slurm / Nomad**：作业调度成熟，但为集群设计，学习成本高于收益。
- **Ollama**：单机最省事，本身不做集群；社区靠 LiteLLM / llama-swap 把它拼成池。

## 3. 一条完整链路的组成（自己写也只写这几块）

```
发现(mDNS/Zenoh) → 注册/心跳(上报GPU/显存/已缓存模型)
      → 调度(Filter: 装得下吗 → Score: 空闲度/模型本地性/延迟)
      → 路由(Gateway 把 OpenAI 请求转给选中副本)
      → 执行(Ollama/vLLM/llama.cpp)
      → 流式回流 token
      ↑ 队列(提交→排队→派发→失败重试→超时回收)
```

## 4. 推荐路线（分阶段，不重复造轮子）

**阶段 0（半天，先验证可行性）**
每台机器装 Ollama 或 vLLM，其中一台装 LiteLLM，配置成同名模型多 deployment。
→ 立刻得到"请求自动分给空闲机器"的效果，且能顺便实测各机器真实 tok/s。

**阶段 1（1–2 天，真正的算力池）**
上 **GPUStack**（要调度器/面板/异构）或 **Kalavai**（要"一键加入"的体验）。
两者都自带节点管理、模型部署、OpenAI 兼容网关。

**阶段 2（按需）**
只有确实要跑单机装不下的模型，再上 **exo**（Mac 多）或 **llama.cpp RPC**（NVIDIA/AMD 混合）。
上线前必须先跑 RPC 实测：千兆大概率不划算。

**自己写的部分**：只写胶水层——一个提交任务/看队列的小网页或 CLI，把任务翻译成 OpenAI 请求打给 LiteLLM/GPUStack；批量作业走 Ray Jobs 或自己写一个带 SQLite 的简单队列。

## 5. 已验证的坑

1. **网络**：千兆 RTT 是模型并行的头号杀手；Wi-Fi 直接排除。
2. **异构**：不同显卡/系统混跑时，pipeline 按显存切层，最慢那台决定整体速度（木桶效应）。
3. **模型加载时间**：几十 GB 权重从磁盘加载一次几十秒到几分钟，必须做"模型常驻 + 本地性调度"，否则每次请求都在等加载。
4. **显存碎片**：同时跑多个模型会 OOM，需要 llama-swap 这类按需换载或显存预留策略。
5. **节点掉线**：路线 B 无感；路线 A 整个请求作废，必须有重试到单机的 fallback。
6. **安全**：局域网内也别裸奔——rpc-server 无认证、Ollama 默认无鉴权，至少加 token。
