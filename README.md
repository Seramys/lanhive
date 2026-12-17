<div align="center">

<img src="assets/hero.png" alt="Lanhive · 蜂巢 — 一台装不下，几台一起跑。" width="100%" />

# Lanhive · 蜂巢

**把局域网里几台闲置电脑，筑成一窝 AI 超算** · 自动组池 · 五级部署阶梯 · 副本与切分 · OpenAI 兼容 · 单文件桌面端

<img alt="Go 1.24+" src="assets/readme/badges/go.svg">
<img alt="React 19" src="assets/readme/badges/react.svg">
<img alt="Windows 10 / 11" src="assets/readme/badges/windows.svg">
<img alt="OpenAI compatible" src="assets/readme/badges/openai-compatible.svg">
<img alt="Zero cloud" src="assets/readme/badges/cloud-zero.svg">
<img alt="MIT" src="assets/readme/badges/license-mit.svg">

> 「装不下就降级，装得下就多副本——蜂巢不报错，只是换一只蜂。」

**为局域网打造的模型部署决策器与 OpenAI 兼容网关。一台机器是一只蜂，一窝蜂是一台超算。**

[看效果](#看效果) · [三步上手](#三步上手) · [五级部署阶梯](#五级部署阶梯) · [副本与切分](#副本与切分是两种东西) · [HTTP 接口](#http-接口) · [FAQ](#faq) · [English](#english)

</div>

---

## 为什么是 Lanhive

蜂巢没有中央大脑。每只工蜂各自侦察、各自采蜜，回巢一抖，蜜就成了蜂群的——没有任何一只蜜蜂知道全局，但蜂群永远知道下一步该做什么。

Lanhive 就是这窝蜂。你的每台机器是一只工蜂：各自探测自己的显存、CPU、GPU 与链路，然后按同一套规则分工——

- **一只蜂扛得动**：模型装得进一台机器，就多机各跑一份副本，请求分摊出去，吞吐随机器线性增长。
- **一只蜂扛不动**：模型比任何一台机器都大，就把它的层切开，几台机器首尾接力跑同一个模型（llama.cpp RPC），一次请求穿过整窝蜂。

对外的蜂巢口只有一个——OpenAI 兼容网关；对内是一群各自很弱的设备，合起来是一窝超算。

**LAN 写在名字里**：它管的就是局域网这一窝，不上云、不出网、不把数据送出去。中文名**蜂巢**——每个格子形状可以不同，蜂蜜却是同一窝的。

## 它解决什么问题

<table>
  <thead>
    <tr><th align="left" width="34%"><img src="assets/readme/badges/situation.svg" alt="你现在的处境"></th><th align="left"><img src="assets/readme/badges/answer.svg" alt="Lanhive 的答案"></th></tr>
  </thead>
  <tbody>
    <tr><td><b>32B / 70B 模型，一台机器装不下</b></td><td>五级阶梯逐级降级：降量化 → CPU 卸载 → SSD 流式 → <b>把层切开，几台一起跑</b></td></tr>
    <tr><td><b>几台机器各有各的显存，闲置着浪费</b></td><td>自动发现、自动组池；装得下就每台一份副本，请求按负载分摊</td></tr>
    <tr><td><b>云 API 贵，数据还得出网</b></td><td>全程局域网，单文件桌面端，零云依赖</td></tr>
    <tr><td><b>现有方案只会“多副本”，不会“切分”</b></td><td>副本与切分是两种明确的数据结构，UI 不混淆</td></tr>
    <tr><td><b>部署决策靠猜，跑起来才知道慢</b></td><td>部署前用成本模型给五条路排序，跑完用真实吞吐校准</td></tr>
    <tr><td><b>界面数字是编的</b></td><td>每个数字都有真实来源，测试守着这条底线</td></tr>
  </tbody>
</table>

## 是什么 / 不是什么

<table>
  <thead>
    <tr><th align="left" width="50%"><img src="assets/readme/badges/is.svg" alt="是"></th><th align="left"><img src="assets/readme/badges/is-not.svg" alt="不是"></th></tr>
  </thead>
  <tbody>
    <tr><td>局域网内的模型部署决策器与 OpenAI 兼容网关</td><td>又一个单机模型管理器——那是 Ollama 的活</td></tr>
    <tr><td>五级成本模型：部署前算出哪一级最快</td><td>容器调度器——K8s 不理解显存、量化、模型层和 RTT</td></tr>
    <tr><td>副本与切分两种语义严格区分的算力池</td><td>只会在多台机器上复制同一份模型的“伪集群”</td></tr>
    <tr><td>单文件 Windows 桌面端 + 纯 Go 协调器</td><td>需要账号、需要出网的云端 SaaS</td></tr>
    <tr><td>面向可信局域网的本地基础设施</td><td>多租户公网平台或安全边界</td></tr>
  </tbody>
</table>

## 30 秒看懂

<table>
  <thead>
    <tr><th align="left" width="30%"><img src="assets/readme/badges/you-get.svg" alt="你得到的"></th><th align="left"><img src="assets/readme/badges/what.svg" alt="具体是什么"></th></tr>
  </thead>
  <tbody>
    <tr><td><b>一个算力池</b></td><td>局域网内自动发现设备，零配置加入；显存、CPU、GPU 全部来自真实探测</td></tr>
    <tr><td><b>一个部署决策器</b></td><td>五级阶梯评估每个模型，按预计 tok/s 选出最快的可行项</td></tr>
    <tr><td><b>一个 OpenAI 兼容网关</b></td><td>Cursor、SillyTavern、任何 OpenAI SDK 直接连</td></tr>
    <tr><td><b>两种多机语义</b></td><td>副本（每台跑完整模型）与切分（按层切开）在数据结构上严格区分</td></tr>
    <tr><td><b>一套自愈机制</b></td><td>10 秒健康检查、连续 3 次失败摘除、首 token 前自动换健康副本</td></tr>
    <tr><td><b>一个单文件桌面端</b></td><td>双击即用，不需要浏览器、命令行或云账号</td></tr>
  </tbody>
</table>

---

## 看效果

下面每一张都是 `-demo` 演示集群里的**真实界面截图**（4 台异构设备：4090×4、M2 Ultra、NAS、笔记本），不是设计稿。

<table>
  <tr>
    <td width="50%"><img src="assets/readme/dashboard.png" alt="多设备舞台：四台异构设备同屏，共享开关、显存与实时算力吞吐波形" /></td>
    <td width="50%"><img src="assets/readme/planner.png" alt="五级规划：Qwen2.5-72B 的五条部署路径按预计 tok/s 排名，第 2 级单机全量最优，右侧为静态体检与规划结论" /></td>
  </tr>
  <tr>
    <td align="center"><sub><b>多设备舞台</b> —— 谁在共享、谁在休眠，每秒出多少 token，一眼看完</sub></td>
    <td align="center"><sub><b>五级规划</b> —— 同一个模型五条路，预计 tok/s 算给你看，最优那条标「最优」</sub></td>
  </tr>
  <tr>
    <td><img src="assets/readme/routes.png" alt="网关路由：副本池四个部署的实时吞吐、路由日志与实时探测输入框" /></td>
    <td><img src="assets/readme/models.png" alt="模型目录：搜索 Hugging Face、热门 GGUF 一键下载、内置模型带架构参数" /></td>
  </tr>
  <tr>
    <td align="center"><sub><b>网关路由</b> —— 副本池、负载、每次请求走了哪个节点、为什么</sub></td>
    <td align="center"><sub><b>模型目录</b> —— 搜索 Hugging Face、热门 GGUF 一键下载，内置模型带完整架构参数</sub></td>
  </tr>
  <tr>
    <td><img src="assets/readme/devices.png" alt="添加设备：一条命令加入集群，自动生成加入令牌与三条 agent 命令" /></td>
    <td><img src="assets/readme/calibration.png" alt="实测校准：单机全量 Q4_K_M 规划预测 214.1 tok/s，实测 199.5 tok/s，修正系数 ×0.93 已生效" /></td>
  </tr>
  <tr>
    <td align="center"><sub><b>添加设备</b> —— 一条命令接入，加入令牌自动生成，不会写命令就复制粘贴</sub></td>
    <td align="center"><sub><b>实测校准</b> —— 预测 214.1 → 实测 199.5 tok/s，×0.93 自动生效，规划越跑越准</sub></td>
  </tr>
  <tr>
    <td><img src="assets/readme/jobs.png" alt="批处理队列：提交排队作业、设置最大 token 与优先级，完成后显示结果与 tokens 用量" /></td>
    <td><img src="assets/readme/settings.png" alt="设置：调度、推理引擎、重启恢复、队列上限与访问令牌" /></td>
  </tr>
  <tr>
    <td align="center"><sub><b>批处理队列</b> —— 排队、优先级、失败自动记录，闲时把算力榨干</sub></td>
    <td align="center"><sub><b>设置</b> —— 调度、引擎、重启恢复、队列与访问令牌，改完立即生效</sub></td>
  </tr>
</table>

界面一共八个页面：**多设备舞台 / 五级规划 / 网关路由 / 批处理 / 模型目录 / 实测校准 / 添加设备 / 设置**。

<table>
  <thead>
    <tr><th align="left" width="30%"><img src="assets/readme/badges/page.svg" alt="页面"></th><th align="left"><img src="assets/readme/badges/question.svg" alt="回答的问题"></th></tr>
  </thead>
  <tbody>
    <tr><td><b>多设备舞台</b> <code>Dashboard</code></td><td>这窝蜂现在有谁、在跑什么、每秒出多少 token</td></tr>
    <tr><td><b>五级规划</b> <code>Planner</code></td><td>这个模型该放在哪台机器、走哪一级、预计多少 tok/s</td></tr>
    <tr><td><b>网关路由</b> <code>Routes</code></td><td>刚才那个请求走了哪个副本、为什么、延迟多少</td></tr>
    <tr><td><b>批处理</b> <code>Jobs</code></td><td>排队作业跑到第几个、出了多少 token</td></tr>
    <tr><td><b>模型目录</b> <code>Models</code></td><td>有哪些模型可用、能否一键下载、多大、装得下吗</td></tr>
    <tr><td><b>实测校准</b> <code>Calibration</code></td><td>预测和实测差多少、修正系数生效了没有</td></tr>
    <tr><td><b>添加设备</b> <code>Devices</code></td><td>新机器怎么加入、令牌是多少、要放行哪些端口</td></tr>
    <tr><td><b>设置</b> <code>Settings</code></td><td>调度模式、引擎、自动下线、队列上限、访问令牌</td></tr>
  </tbody>
</table>

遥测通过 SSE 以 1Hz 推送，波形、KV 命中率、路由延迟都是实测值，不是合成的。

> [!TIP]
> 想先看看界面：`.\server\bin\Lanhive.exe -demo` 载入演示节点；正式使用时保持空集群，等真实设备加入。

---

## 三步上手

> [!TIP]
> 最短路径：**A 机装 `Lanhive-Setup`，B 机双击 `lanhive-agent.exe`，客户端把 Base URL 指到 A 机。**

### 1. 启动桌面端

从 [Releases](https://github.com/Seramys/lanhive/releases) 下载 `Lanhive-Setup-x.y.z.exe`，双击安装并打开；或者从源码构建：

```powershell
.\scripts\build-desktop.ps1 -Version 1.1.6   # 产出 server\bin\Lanhive.exe 与 Lanhive-Setup.exe
.\server\bin\Lanhive.exe
```

首次启动是**空集群**，这是刻意的：没有真实设备，就没有真实数字。演示数据只在你显式加 `-demo` 时载入。

```powershell
.\server\bin\Lanhive.exe                 # 桌面端（空集群）
.\server\bin\Lanhive.exe -demo           # 载入演示节点，仅用于界面预览
.\server\bin\Lanhive.exe -no-demo        # 连接真实节点
.\server\bin\Lanhive.exe -engine ollama  # 桌面端 + 真实推理引擎
```

数据存放在 `%APPDATA%\Lanhive`。

### 2. 添加设备

1. 打开应用左侧「添加设备」，记下**加入令牌**
2. 把 `lanhive-agent.exe` 拷到目标机器
3. 在那台机器上运行（或直接双击）：

```powershell
.\lanhive-agent.exe -discover
```

同一网段内会自动发现协调器、自动取令牌、自动注册，不需要填写任何 IP。设备随即出现在界面上，显存、CPU、GPU 全部来自真实探测。

发现不到时手动指定：

```powershell
.\lanhive-agent.exe -coordinator http://192.168.1.10:7777 -token ABC123
```

同时共享这台机器的 GPU 算力（agent 自己拉起 Ollama）：

```powershell
.\lanhive-agent.exe -discover -engine ollama -supervise
```

协调器监听 `0.0.0.0`，并在每个网卡上应答 UDP 47823 的发现广播。**每台机器都要放行**：

- TCP 协调器端口（默认 7777，桌面端由系统分配）
- UDP 47823（自动发现，协调器）
- UDP 47824（接入邀请，agent）
- 引擎端口：Ollama 11434、llama.cpp 8080、跨机切分 rpc-server 50052 起（只在参与推理的机器上需要）

Windows 首次运行会在防火墙弹窗里询问；选「专用网络」允许即可。放行命令：

```powershell
New-NetFirewallRule -DisplayName "Lanhive" -Direction Inbound -Protocol TCP -LocalPort 7777,8080,11434,50052-50060 -Action Allow -Profile Private
New-NetFirewallRule -DisplayName "Lanhive Discovery" -Direction Inbound -Protocol UDP -LocalPort 47823,47824 -Action Allow -Profile Private
```

**双机测试前先自检**：在 B 机执行 `Test-NetConnection 192.168.1.10 -Port 7777`（换成 A 机 IP），
`TcpTestSucceeded: True` 才说明端口通了。发现不到协调器时，直接用
`-coordinator http://<A机IP>:<端口> -token <令牌>` 加入，绕开 UDP 广播（很多企业 Wi-Fi 会拦截广播）。

完整的双机验收步骤见 [docs/TWO-MACHINE-TEST.md](docs/TWO-MACHINE-TEST.md)。

**已经装好 Ollama 的电脑可以不装 agent**：在「添加设备」页直接填 `http://<那台机器IP>:11434` 点「连接」即可
（那台机器需设置 `OLLAMA_HOST=0.0.0.0` 并放行 11434）。这种"手动节点"没有 agent，只能用它已经拉好的模型，
不能远程装载、也拿不到显存信息。要完整功能（远程装载、显存感知、故障转移）再装 agent。

加入令牌在「添加设备」页可见，可随时轮换；轮换只影响未加入的设备。

### 3. 把客户端指过来

把 Base URL 指向协调器，模型名用 `/v1/models` 返回的 ID。Cursor、SillyTavern、任何 OpenAI SDK 都一样接——详见[接入任何 OpenAI 客户端](#接入任何-openai-客户端)。

### 服务器模式

把协调器放在一台常开的机器上：

```powershell
.\server\bin\lanhive-server.exe -addr :7777 -token mysecret
```

每台参与共享的机器：

```powershell
.\server\bin\lanhive-agent.exe -coordinator http://192.168.1.10:7777 -token mysecret -name "书房PC"
```

---

## 接入任何 OpenAI 客户端

```bash
curl http://192.168.1.10:7777/v1/chat/completions \
  -H "Authorization: Bearer mysecret" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "qwen2.5-32b",
    "messages": [{"role": "user", "content": "用三句话解释蜂群为什么没有中央指挥。"}],
    "stream": true
  }'
```

```python
from openai import OpenAI

client = OpenAI(
    base_url="http://192.168.1.10:7777/v1",
    api_key="mysecret",
)

stream = client.chat.completions.create(
    model="qwen2.5-32b",
    messages=[{"role": "user", "content": "用三句话解释蜂群为什么没有中央指挥。"}],
    stream=True,
)
for chunk in stream:
    print(chunk.choices[0].delta.content or "", end="")
```

网关响应头 `X-Lanhive-Node` 与 `X-Lanhive-Reason` 会说明这次请求被路由到了哪个节点、为什么。

---

## 五级部署阶梯

规划器对每个模型依次评估五条路径，按预计 tok/s 排序，取**最快的可行项**。级别数字是分类，不是固定优先级。

<table>
  <thead>
    <tr><th align="left" width="9%"><img src="assets/readme/badges/level.svg" alt="级别"></th><th align="left" width="20%"><img src="assets/readme/badges/means.svg" alt="手段"></th><th align="left" width="24%"><img src="assets/readme/badges/cost.svg" alt="代价"></th><th align="left"><img src="assets/readme/badges/wins-when.svg" alt="何时胜出"></th></tr>
  </thead>
  <tbody>
    <tr><td><img src="assets/readme/badges/level-1.svg" alt="第 1 级"></td><td><b>降量化</b></td><td>精度略降</td><td>显存只差一点时，往往是最优解</td></tr>
    <tr><td><img src="assets/readme/badges/level-2.svg" alt="第 2 级"></td><td><b>单机全量</b></td><td>无跨机通信</td><td>装得下，永远优先</td></tr>
    <tr><td><img src="assets/readme/badges/level-3.svg" alt="第 3 级"></td><td><b>GPU + CPU 卸载</b></td><td>内存带宽成为瓶颈</td><td>千兆网络下常胜过跨机切分</td></tr>
    <tr><td><img src="assets/readme/badges/level-4.svg" alt="第 4 级"></td><td><b>SSD 流式</b></td><td>随机读延迟</td><td>MoE 模型：总参数大，但每 token 只读激活专家</td></tr>
    <tr><td><img src="assets/readme/badges/level-5.svg" alt="第 5 级"></td><td><b>跨机切分</b></td><td>每 token 每层两次往返</td><td>只有万兆以上低延迟链路才值得</td></tr>
  </tbody>
</table>

> [!IMPORTANT]
> **关键设计：决策在部署时做一次，不在每个请求上做。** 跨机切分的代价是每个 token 都要付的，而“这个模型装不装得下”是静态事实。把它放到请求路径上，等于每个请求都可能踩一次延迟陷阱。

<details>
<summary>五级成本模型的公式与常量</summary>

自回归解码每个 token 都要把激活的权重完整读一遍，所以 batch=1 时：

```
tok/s ≈ 有效带宽 / 每 token 字节数
```

<table>
  <thead>
    <tr><th align="left" width="22%"><img src="assets/readme/badges/level.svg" alt="级别"></th><th align="left" width="30%"><img src="assets/readme/badges/formula.svg" alt="公式"></th><th align="left"><img src="assets/readme/badges/constants.svg" alt="关键常量"></th></tr>
  </thead>
  <tbody>
    <tr><td><b>2 单机全量</b></td><td><code>BW_eff / bytes</code></td><td><code>effBW = 0.62</code>（62% 峰值带宽）</td></tr>
    <tr><td><b>2 CPU 全量</b></td><td><code>cpuBW·0.45 / bytes</code></td><td><code>cpuBW = 42 GB/s</code>（DDR4-3200 双通道）</td></tr>
    <tr><td><b>3 GPU+CPU 卸载</b></td><td><code>1 / (gpu_sec + cpu_sec)</code></td><td>GPU 层按显存比例，其余层按内存带宽</td></tr>
    <tr><td><b>4 SSD 流式</b></td><td><code>ssdBW·0.55 / bytes</code></td><td><code>ssdBW = 2.6 GB/s</code>（消费级 NVMe 随机读）</td></tr>
    <tr><td><b>5 跨机切分</b></td><td><code>1 / (Σ stage_sec + comm_sec)</code></td><td><code>rpcMs = 0.16</code>（每层边界 2 次往返 + 序列化）</td></tr>
  </tbody>
</table>

多卡节点使用全部 GPU 的**聚合带宽**，因为层分布到多卡后每张卡只读自己那部分权重。链路参数由 agent 实测上报，不再写死千兆 / 0.6 ms。

低于以下速率的方案不提供：跨机切分 `1.5 tok/s`，SSD 流式 `2.0 tok/s`。

完整推导见 [docs/COST-MODEL.md](docs/COST-MODEL.md)。
</details>

---

## 副本与切分是两种东西

<table>
  <thead>
    <tr><th align="left" width="18%"><img src="assets/readme/badges/dimension.svg" alt="维度"></th><th align="left" width="41%"><img src="assets/readme/badges/replica.svg" alt="副本 replica"></th><th align="left"><img src="assets/readme/badges/split.svg" alt="切分 split"></th></tr>
  </thead>
  <tbody>
    <tr><td><b>数据字段</b></td><td><code>replicaNodes</code></td><td><code>layerSplit</code></td></tr>
    <tr><td><b>每台机器</b></td><td>完整模型</td><td>部分层</td></tr>
    <tr><td><b>掉一台</b></td><td>只影响那台</td><td>整个请求作废</td></tr>
    <tr><td><b>单请求速度</b></td><td>不变</td><td>受链路延迟支配</td></tr>
    <tr><td><b>吞吐</b></td><td>线性增长</td><td>不变</td></tr>
  </tbody>
</table>

两者在 `PlanOption` / `Deployment` 上用不同字段表达，前端也分开渲染。早期版本把副本的节点列表当切分语义拼起来，导致 UI 显示“全量 · a + b + d”，这是已修复的真实缺陷。

---

## 支持哪些引擎

协调器本身不碰 CUDA。它通过可插拔 adapter 与引擎通信：

<table>
  <thead>
    <tr><th align="left" width="16%"><img src="assets/readme/badges/engine.svg" alt="引擎"></th><th align="left" width="50%"><img src="assets/readme/badges/desc.svg" alt="说明"></th><th align="left"><img src="assets/readme/badges/start.svg" alt="启动方式"></th></tr>
  </thead>
  <tbody>
    <tr><td><code>demo</code></td><td>确定性合成流，无 GPU 也能完整体验产品</td><td>默认</td></tr>
    <tr><td><code>ollama</code></td><td><code>POST /api/chat</code> 流式</td><td><code>-engine ollama</code></td></tr>
    <tr><td><code>llamacpp</code></td><td>OpenAI 兼容 <code>/v1/chat/completions</code> SSE</td><td><code>-engine llamacpp</code></td></tr>
    <tr><td><code>vllm</code></td><td>OpenAI 兼容 <code>/v1/chat/completions</code> SSE</td><td><code>-engine vllm</code></td></tr>
    <tr><td><code>rpc</code></td><td>跨机切分，由本机 llama-server 驱动远端 rpc-server</td><td><code>-engine rpc</code></td></tr>
  </tbody>
</table>

```powershell
.\server\bin\Lanhive.exe -engine ollama
.\server\bin\lanhive-agent.exe -coordinator http://<ip>:7777 -engine ollama
```

新增引擎只需实现 `engine.Adapter`（`Chat` + `Healthy`）；需要装载资源的引擎再实现 `engine.Lifecycle`（`Provision` + `Teardown`）。

**远程装载**：当目标节点上有匹配的 GGUF 且 agent 能找到 `llama-server` 时，协调器不再要求那台机器事先手动开好服务——它把 `load` 指令放进心跳响应，agent 按规划好的 `-ngl`、上下文长度启动进程，并在下一次心跳里回报地址。下线时同样通过 `unload` 指令回收进程。`-models-dir`（默认 `models`）决定 agent 扫描和装载的模型目录。

**设置页**：允许慢链路切分、空闲自动下线、重启恢复部署、队列上限、访问令牌都在界面「设置」里，除监听地址在下次启动时生效外，其余改动立即生效。

---

## 跨机切分是真的

切分不是模拟的。部署一个单机装不下的模型、且链路是万兆时，协调器会：

1. 在每个阶段节点上确认 `rpc-server` 在监听（协调器下发 `rpc-start`，agent 按需拉起）
2. 本机启动 `llama-server -m <gguf> --rpc <a>,<b> --tensor-split <w0>,<w1>`
3. 等待 `/health` 通过后把网关指向它

层分配、激活值传递、KV 放置全部由 llama.cpp 完成。

```powershell
# 协调器
.\server\bin\Lanhive.exe -engine llamacpp -llama-bin C:\llama.cpp -models D:\models

# 每个参与切分的节点
.\server\bin\lanhive-agent.exe -engine rpc -supervise -bin C:\llama.cpp -rpc-port 50052
```

`-supervise` 让 agent 自己拉起并看管引擎进程，不再需要另开终端：

```powershell
.\server\bin\lanhive-agent.exe -engine ollama -supervise
.\server\bin\lanhive-agent.exe -engine llamacpp -supervise -model D:\models\qwen2.5-32b-Q4_K_M.gguf
```

引擎随 agent 退出而被终止，Windows 下按进程树清理，不会残留进程占着显存。

---

## 它会越跑越准

规划器的常量来自公开基准，真实硬件总有偏差。每次请求结束时，系统用「首个 token 到最后一个 token」的耗时算出真实吞吐，按部署形态累计：

- 同一形态累计 3 次测量后开始生效
- 修正系数钳制在 ×0.25 ~ ×4，单次异常不会改变规划
- 修正后重新排序五级选项，可能改写最优选择
- 界面上的「实测校准」页可以看到每条形态的预测值、实测值与修正系数

实测吞吐同时会回写到部署的 `tokps`（EMA 加权），界面显示的就不再是初始估算值，且优先采用引擎上报的 `usage.completion_tokens` 而非 SSE 分块数。

---

## 界面上的每个数字都是真的

<table>
  <thead>
    <tr><th align="left" width="16%"><img src="assets/readme/badges/where.svg" alt="位置"></th><th align="left" width="42%"><img src="assets/readme/badges/was-fake.svg" alt="曾经的假数据"></th><th align="left"><img src="assets/readme/badges/now.svg" alt="现在"></th></tr>
  </thead>
  <tbody>
    <tr><td><b>波形图</b></td><td>预填 + <code>sin()</code> 合成曲线</td><td>每秒实际生成的 token 数</td></tr>
    <tr><td><b>KV 命中率</b></td><td><code>0.82 + rand()</code></td><td>会话粘性命中 / 总路由次数</td></tr>
    <tr><td><b>路由延迟</b></td><td><code>0.2 + rand()*0.4</code></td><td><code>time.Since(start)</code> 实测</td></tr>
    <tr><td><b>演示节点</b></td><td>桌面端默认载入 4 台假设备</td><td>默认空集群，<code>-demo</code> 才载入</td></tr>
    <tr><td><b>部署耗时</b></td><td>固定的 sleep 序列</td><td>引擎真实就绪（拉取 + 预热 / <code>/health</code>）</td></tr>
  </tbody>
</table>

`TestFreshClusterIsEmpty` 是这条原则的守卫：新建的协调器必须报告零节点、零显存、零吞吐、零 KV 命中、全零波形。

---

## HTTP 接口

<table>
  <thead>
    <tr><th align="left" width="13%"><img src="assets/readme/badges/method.svg" alt="方法"></th><th align="left" width="30%"><img src="assets/readme/badges/path.svg" alt="路径"></th><th align="left"><img src="assets/readme/badges/desc.svg" alt="说明"></th></tr>
  </thead>
  <tbody>
    <tr><td><img src="assets/readme/badges/get.svg" alt="GET"></td><td><code>/api/state</code></td><td>完整快照</td></tr>
    <tr><td><img src="assets/readme/badges/get.svg" alt="GET"></td><td><code>/api/stream</code></td><td>SSE 遥测流（1Hz）</td></tr>
    <tr><td><img src="assets/readme/badges/get.svg" alt="GET"></td><td><code>/api/catalog</code></td><td>模型目录</td></tr>
    <tr><td><img src="assets/readme/badges/get.svg" alt="GET"></td><td><code>/api/plan/{modelId}?quant=&amp;mode=</code></td><td>五级规划结果（<code>mode=local</code> 禁止跨机）</td></tr>
    <tr><td><img src="assets/readme/badges/post.svg" alt="POST"></td><td><code>/api/deploy</code></td><td>部署模型（可带 <code>mode</code>）</td></tr>
    <tr><td><img src="assets/readme/badges/delete.svg" alt="DELETE"></td><td><code>/api/deploy/{id}</code></td><td>下线（并释放引擎资源）</td></tr>
    <tr><td><img src="assets/readme/badges/post.svg" alt="POST"></td><td><code>/api/mode</code></td><td>切换并持久化调度模式 <code>efficiency</code> / <code>local</code></td></tr>
    <tr><td><img src="assets/readme/badges/post.svg" alt="POST"></td><td><code>/api/jobs</code></td><td>提交批处理作业（受 <code>maxQueue</code> 上限约束）</td></tr>
    <tr><td><img src="assets/readme/badges/post.svg" alt="POST"></td><td><code>/api/jobs/{id}/cancel</code></td><td>取消排队中或执行中的作业</td></tr>
    <tr><td><img src="assets/readme/badges/get.svg" alt="GET"> <img src="assets/readme/badges/post.svg" alt="POST"></td><td><code>/api/nodes/*</code></td><td>节点注册与心跳（注册、手动节点、共享、唤醒、删除）</td></tr>
    <tr><td><img src="assets/readme/badges/get.svg" alt="GET"></td><td><code>/api/link</code>、<code>/api/probe?mb=4</code></td><td>agent 实测 RTT / 带宽用的探针</td></tr>
    <tr><td><img src="assets/readme/badges/get.svg" alt="GET"> <img src="assets/readme/badges/post.svg" alt="POST"></td><td><code>/api/scan</code>、<code>/api/scan/connect</code></td><td>局域网扫描未接入的 Ollama / agent</td></tr>
    <tr><td><img src="assets/readme/badges/get.svg" alt="GET"></td><td><code>/v1/models</code></td><td>OpenAI 兼容</td></tr>
    <tr><td><img src="assets/readme/badges/post.svg" alt="POST"></td><td><code>/v1/chat/completions</code></td><td>OpenAI 兼容（<code>stream</code>、tools、content parts、stop、top_p、seed）</td></tr>
    <tr><td><img src="assets/readme/badges/post.svg" alt="POST"></td><td><code>/v1/completions</code></td><td>OpenAI 兼容补全（旧式 text 端点）</td></tr>
    <tr><td><img src="assets/readme/badges/post.svg" alt="POST"></td><td><code>/v1/embeddings</code></td><td>OpenAI 兼容嵌入（Ollama / llama.cpp / vLLM）</td></tr>
    <tr><td><img src="assets/readme/badges/get.svg" alt="GET"></td><td><code>/api/models/files</code></td><td>本地 GGUF 文件列表（大小、量化、最近使用）</td></tr>
    <tr><td><img src="assets/readme/badges/post.svg" alt="POST"></td><td><code>/api/models/download</code></td><td>从 URL 下载 GGUF（受磁盘预算与 LRU 约束）</td></tr>
    <tr><td><img src="assets/readme/badges/get.svg" alt="GET"></td><td><code>/api/models/progress?name=</code></td><td>下载进度</td></tr>
    <tr><td><img src="assets/readme/badges/delete.svg" alt="DELETE"></td><td><code>/api/models/files/{name}</code></td><td>删除本地 GGUF</td></tr>
    <tr><td><img src="assets/readme/badges/get.svg" alt="GET"></td><td><code>/api/models/search?repo=</code></td><td>列出 Hugging Face 仓库中的 GGUF</td></tr>
    <tr><td><img src="assets/readme/badges/get.svg" alt="GET"></td><td><code>/api/models/trending</code></td><td>Hugging Face 热门 GGUF 列表</td></tr>
    <tr><td><img src="assets/readme/badges/get.svg" alt="GET"></td><td><code>/api/update/check</code></td><td>检查 GitHub Releases 更新（minisign 验签）</td></tr>
    <tr><td><img src="assets/readme/badges/get.svg" alt="GET"></td><td><code>/metrics</code>、<code>/debug/pprof/</code></td><td>Prometheus 指标与性能分析（<code>-metrics</code> 开启，受鉴权保护）</td></tr>
  </tbody>
</table>

---

## 鉴权与安全

- 配置了 `-token`（或设置里的 `authToken`）后，来自非回环地址的 `/api/*` 与 `/v1/*` 请求必须带 `Authorization: Bearer <令牌>`；节点注册/心跳可用加入令牌。
- 桌面端本机回环访问免鉴权，界面照常工作；未配置令牌时保持“信任局域网”的默认行为。
- CORS 只回显回环来源，不再对任意网页放开 `*`。

> [!WARNING]
> **这是给可信局域网设计的。** 它不是多租户公网服务；如果要从公网访问，请自行加反向代理、TLS 与访问控制。

**健康检查与故障转移**：协调器每 10 秒对每个就绪部署做健康探测，连续 3 次失败或承载节点离线会将其置为 `degraded` 并摘除出路由；引擎恢复后自动回到 `ready`。请求在产出首个 token 前失败会自动重试到另一个健康副本。

**链路实测**：agent 启动时与每 5 分钟通过 `/api/link`（5 次取最小 RTT）和 `/api/probe`（4MB 下载测吞吐）实测到协调器的链路并上报，取代原先写死的 1000 Mbps / 0.6 ms；规划器的跨机切分判定因此基于真实链路。

---

## 兼容性

<table>
  <thead>
    <tr><th align="left" width="18%"><img src="assets/readme/badges/component.svg" alt="组件"></th><th align="left" width="38%"><img src="assets/readme/badges/platform.svg" alt="平台 / 形态"></th><th align="left"><img src="assets/readme/badges/status.svg" alt="状态"></th></tr>
  </thead>
  <tbody>
    <tr><td><b>桌面端</b></td><td>Windows 10 / 11（WebView2）</td><td><img src="assets/readme/badges/supported.svg" alt="已支持"></td></tr>
    <tr><td><b>协调器 / agent</b></td><td>Windows / Linux / macOS</td><td><img src="assets/readme/badges/cross-os.svg" alt="三平台可编译"> 纯 Go，CI 覆盖；桌面壳与安装器目前仅 Windows</td></tr>
    <tr><td><b>引擎</b></td><td>Ollama、llama.cpp、vLLM</td><td><img src="assets/readme/badges/connected.svg" alt="已接入"> 通过 adapter</td></tr>
    <tr><td><b>客户端</b></td><td>任何 OpenAI 兼容 SDK / 应用</td><td><img src="assets/readme/badges/ready.svg" alt="直接可用"></td></tr>
    <tr><td><b>切分节点</b></td><td>Windows + llama.cpp <code>rpc-server</code></td><td><img src="assets/readme/badges/supported.svg" alt="已支持"> 需 GGUF</td></tr>
  </tbody>
</table>

---

## 从源码构建

```powershell
.\scripts\build-desktop.ps1 -Version 1.1.6  # 桌面应用（单 exe + 安装包，内嵌 UI）
.\scripts\build.ps1                          # 服务器版：协调器 + agent 两个二进制
.\scripts\test.ps1                           # Go 测试 + 前端类型检查
```

要求：Go 1.24+、Node 20+、WebView2 运行时（Windows 10/11 自带）。发版签名（Authenticode / minisign）见 [docs/RELEASE.md](docs/RELEASE.md)。

---

## 仓库结构

```text
server/
  cmd/lanhive-desktop/     桌面应用入口（WebView2 单 exe）
  cmd/lanhive-setup/       安装 / 卸载程序入口
  cmd/lanhive/             协调器入口（服务器模式）
  cmd/lanhive-agent/       节点 agent 入口
  internal/planner/         五级成本模型（核心，纯函数）
  internal/hub/             部署生命周期 / 路由 / 作业队列 / 健康检查
  internal/store/           内存状态 + SSE 广播 + 持久化
  internal/engine/          可插拔推理引擎适配器 + llama.cpp RPC 切分
  internal/models/          GGUF 文件管理：下载、LRU、进度
  internal/agent/           硬件探测、心跳、链路实测、引擎托管
  internal/api/             HTTP 与 OpenAI 兼容网关
  internal/desktop/         桌面外壳（WebView2、无边框窗口、DPI）
  internal/setup/           安装、卸载、更新
  internal/minisign/        更新包签名校验
  internal/demo/            演示集群种子
  web/                      内嵌前端（构建产物）
web/                        React + TypeScript 前端源码（八个页面）
docs/                       设计文档（ARCHITECTURE / COST-MODEL / TWO-MACHINE-TEST / RELEASE）
```

---

## 已知边界

- 桌面壳与安装器只提供 Windows 10/11 版本；协调器与 agent 是纯 Go，Linux / macOS 均可编译运行（CI 覆盖三平台构建）。
- 跨机切分需要参与节点安装 llama.cpp 的 `rpc-server` / `llama-server`，模型需为 GGUF。协调器可通过心跳指令让 agent 按需启动 `rpc-server`，无需手工预启。
- 单个协调器，没有多活；状态持久化到本地 JSON。
- 规划器已建模 prefill（首 token 时间）与 batch > 1（并行槽吞吐），KV 量化按系数建模但需引擎侧开关配合。
- 面向可信局域网，不是多租户隔离环境；桌面端首次启动会生成访问令牌，局域网访问需携带。
- 模型文件管理（`/api/models/*`）只做"下载 / 列出 / 删除"，不做完整性校验（除更新包）；下载支持断点续传。
- 可观测性（`/metrics`、`/debug/pprof`）需显式 `-metrics` 开启，且与其它接口一样受访问令牌保护。

## 路线图

- Linux / macOS 桌面壳（协调器与 agent 已可编译）
- 多协调器高可用与状态复制
- KV 量化开关接入引擎参数（规划器已按 `kvQuantFactor` 建模）
- 更多引擎 adapter（社区贡献欢迎）

---

## FAQ

**需要几张显卡？**
一张也能跑，多台更好。没有独显的机器会走 CPU 卸载或 SSD 流式路径。

**和 Ollama 有什么区别？**
Ollama 管单机模型；Lanhive 管“多台机器上怎么放、请求往哪台走”。它可以把 Ollama 当引擎用。

**和 vLLM / llama.cpp 是什么关系？**
它们是推理引擎，Lanhive 是部署决策、路由与网关层。换引擎不动调度器。

**为什么不用 Kubernetes？**
K8s 调度的是容器，不理解显存、量化、模型层和链路 RTT。Lanhive 的规划器是模型级的成本模型，单二进制更适合家用局域网。

**数据会出网吗？**
不会。除非你自己把端口暴露到公网。

**能跑在 macOS 上吗？**
桌面壳目前只做 Windows；协调器与 agent 是纯 Go，但 macOS/Linux 尚未做完整验证。

**为什么默认是空集群？**
因为空集群才是真的。演示数据需要显式 `-demo`，避免把假设备当成真设备。

---

## 贡献

- 先读 [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) 与 [docs/COST-MODEL.md](docs/COST-MODEL.md)。
- 提交前跑 `.\scripts\test.ps1`；涉及界面的改动请在 `-demo` 模式下自查。
- Issue 里请带上网卡速率、显存、模型量化与引擎版本，规划器的偏差才可复现。

---

## English

Lanhive pools spare machines on your LAN into one self-hosted, OpenAI-compatible AI cluster. It decides once, at deploy time, whether a model fits on a single machine (then replicates it) or must be degraded through four fallbacks: lower quantization, GPU+CPU offload, SSD streaming, or real cross-machine layer splitting over llama.cpp RPC. Requests are then routed across healthy replicas, not re-planned. Auto-discovery, measured link quality, health checks, failover, and post-deploy calibration are built in. Single-binary desktop app, zero cloud dependency.

`local-llm` · `local-ai` · `local-first` · `llm-cluster` · `gpu-cluster` · `compute-pool` · `distributed-inference` · `model-orchestration` · `inference-server` · `openai-compatible` · `openai-api` · `self-hosted` · `homelab` · `llama-cpp` · `ollama` · `vllm` · `windows` · `golang` · `react` · `ai-infrastructure`

## License

MIT © Lanhive contributors
