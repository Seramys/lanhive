# Lanhive 品牌与发布资料

这份文件是给仓库发布用的：名字、About、topics、标语、生图提示词，全部按 Lanhive 定制。发布时直接复制对应区块即可。

## 一、名字

| 项 | 值 |
|---|---|
| 产品名 | **Lanhive** |
| 中文名 | **蜂巢** |
| GitHub 仓库名 | **`lanhive`** |
| 中文标语 | 把局域网里几台闲置电脑，筑成一窝 AI 超算。 |
| 英文标语 | Turn the spare PCs on your LAN into one hive of AI compute. |
| 品牌句 | 一台机器是一只蜂，一窝蜂是一台超算。 |
| 一句话解释 | 装得下就多副本，装不下就逐级降级。 |

## 二、为什么是 Lanhive，而不是 AetherGrid / Drystone / Drybond

GitHub 仓库名不要求全局唯一，但同名项目会抢走搜索结果。发布前实测（2026-12-14）：

| 候选 | GitHub 同名仓库（in:name） | 精确同名 | 最高星 | 结论 |
|---|---:|---:|---:|---|
| AetherGrid | 83 | — | ★33 | 弃用：`wycliffRotich-dev/aethergrid` 同赛道（分布式 AI 编排） |
| Drystone | 30 | — | ★2 | 语义好，但仍有 30 个同名，不满足“零重名” |
| Drybond | 0 | 0 | 无 | 零重名达标，但石墙“砌合”与产品定位不契合，弃用 |
| murmuration | 377 | 5 | ★16 | 有同名且偏长 |
| starling | 2311 | 8 | ★460 | 被 Swift 游戏引擎/消息队列占据 |
| **Lanhive** | **0** | **0** | **无** | **✅ 零重名 + 语义直写产品** |

补充（2026-12-14 实测）：`q=lanhive in:name` total_count = 0；GitHub 用户/组织名 lanhive 共 0 个；通用搜索里没有任何软件产品叫 Lanhive。唯一近似是域名销售页上的 "LAN Hive"（本地网络服务公司起名灵感页），不构成搜索竞争。

### 语义为什么贴合

- **LAN 写在名字里**：它管的就是局域网这一窝——搜 "lan" 相关项目时自带曝光。
- **Hive（蜂巢）**：蜂巢没有中央大脑。每只工蜂各自侦察、各自采蜜，回巢一抖，蜜就成了蜂群的。对应产品：每台机器各自探测显存 / CPU / GPU / 链路；装得下的模型多机各跑一份副本分摊吞吐，装不下的模型按层切开、几台机器接力跑同一个；对外只有一个巢口——OpenAI 兼容网关。
- **中文名“蜂巢”**：每个格子形状可以不同（机器异构），蜂蜜却是同一窝的（算力同一池）。
- **工蜂与故障转移**：一只蜂掉队，蜂群不散——对应 10 秒健康检查、连续 3 次失败摘除、首 token 前自动换健康副本。

## 三、GitHub About（直接复制）

```text
局域网 AI 蜂巢：自动发现并组池闲置电脑，每台机器各自探测显存/CPU/GPU/链路，对外只有一个 OpenAI 兼容巢口。装得下就多机副本分摊吞吐；一台装不下就按层切开，几台机器合力跑同一个模型（llama.cpp RPC），中间还有降量化、CPU 卸载、SSD 流式逐级兜底。健康检查、故障转移、按真实吞吐自我校准内建，单文件桌面端，零云依赖。| Lanhive turns the spare PCs on your LAN into one OpenAI-compatible hive of AI compute.
```

- 中文为核心，末尾一句英文，和 dshq / dsh-costacean / dsh-glassbox 的写法一致。
- 约 263 字符，低于 GitHub 的 350 字符上限。
- 关键词覆盖：局域网、AI 蜂巢、组池、OpenAI 兼容、副本、跨机切分、llama.cpp RPC、降量化、CPU 卸载、SSD 流式、健康检查、故障转移、自我校准、桌面端、零云依赖。
- 口径要点：必须同时说清两条路径——装得下多机副本分摊吞吐，装不下按层切开几台机器合力跑一个模型。只写“各自跑装得下的模型”会把产品说小一半。

## 四、Topics（直接复制，逗号分隔）

```text
local-llm, local-ai, llm-cluster, distributed-inference, inference-server, inference-gateway, gpu-cluster, openai-compatible, self-hosted, homelab, llama-cpp, ollama, vllm, gguf, model-deployment, ai-infrastructure, lan, windows, golang, local-first
```

共 20 个，正好用满 GitHub 上限。排序按搜索价值：先放“本地大模型 / 集群 / 推理网关”，再放生态位、引擎与实现栈。

### 定制依据（2026-12-17 实测 GitHub topic 仓库数）

Topics 的价值 = 搜索该词的人有多少 × 你在该词的结果页能排多前。大词（几万仓库）带来流量但排不进前几页；小词（几个仓库）排第一但没人搜。下面按“流量池 / 生态位 / 精准长尾 / 平台”四层搭配：

| 层 | topic | 仓库数 | 作用 |
|---|---|---:|---|
| **流量池**（大词，蹭浏览量） | `ollama` | 40642 | 用户量最大的本地推理词，Lanhive 能当它的引擎 |
| | `local-llm` | 14870 | 本地大模型第一词，必占 |
| | `local-ai` | 10429 | 同上，覆盖不同拼写习惯 |
| | `vllm` | 5234 | 推理引擎生态词 |
| | `gguf` | 4058 | 模型格式词，切分/装载都基于 GGUF |
| | `llama-cpp` | 7973 | 跨机切分的实现基础 |
| | `self-hosted` | 72671 | 自托管大流量词 |
| | `homelab` | 15322 | 家用实验室人群，精准受众 |
| **生态位**（中词，能排进前几页） | `distributed-inference` | 257 | 产品本质的直接描述 |
| | `inference-server` | 305 | 同上 |
| | `inference-gateway` | 63 | “网关”定位词，竞品少 |
| | `openai-compatible` | 8703 | 客户端接入的搜索词 |
| | `gpu-cluster` | 115 | 集群定位词 |
| | `model-deployment` | 1043 | 部署决策词 |
| | `ai-infrastructure` | 2284 | 基建大词 |
| **精准长尾**（小词，稳占第一） | `llm-cluster` | 2 | 几乎无竞争，稳排第一 |
| | `lan` | 2504 | 名字里的 LAN，语义直连 |
| **平台**（开发者按语言过滤） | `windows` | 139497 | 桌面端平台 |
| | `golang` | 160203 | 实现语言 |
| | `local-first` | 43935 | 隐私人群的常用词 |

### 落选与原因

| 落选 | 原因 |
|---|---|
| `openai-api`（~1000+） | 与 `openai-compatible` 重复，二选一留大词 |
| `openai-gateway`（6） | 太小众没人搜，`inference-gateway` 更标准 |
| `compute-pool`（0） | 无人使用的词，纯浪费一个位置 |
| `model-orchestration`（28） | 词义偏 K8s 编排，`model-deployment` 更准 |
| `homelab-ai`（1）/ `gpu-pool`（1）/ `lan-inference`（1） | 过于生造，等有流量后再加 |
| `react` | 实现细节，不承担搜索入口；README 徽章里仍保留 |

### 维护建议

- 每季度复查一次上表数字：`inference-gateway`、`llm-cluster` 这类小词如果涨起来，说明赛道热了，保持；`compute-pool` 类死词直接换掉。
- 新 topics 候选池（现在不用）：`llm-gateway`（2459）、`exolabs` 类竞品关联词、`rdma`、`thunderbolt`（等支持了再加）。


## 五、Logo（已定稿）

最终 logo 已生成并入库：`assets/logo.png`（1024×1024，透明底），`assets/logo-512.png`、`assets/logo-256.png`、`assets/favicon.png` 为同源缩放。README 顶部、网页 favicon（`web/public/favicon.png`）与 GitHub 仓库头像都用这一张。

### 图形语言

- **一个巢口，一圈蜂群**：左侧深藏青的弧是“进来的那一窝机器”，右侧石板蓝的弧是“出去的那个巢口”；两条弧首尾咬合，围成一只完整的巢室。
- **中心的圆点**是协调器——所有算力汇到这里，对外只有一个 OpenAI 端点。
- **顶部两个尖角**是巢室的六边形顶点，不画蜂、不画翅膀：一眼是蜂巢，不是卡通。
- 两弧之间留出的缺口是“还能再加一台机器”的位置。

### 色板

| 用途 | 色值 |
|---|---|
| 主色（深藏青） | `#252F3A` |
| 辅色（石板蓝） | `#62829E` |
| 透明底 | `#00000000` |

### 需要重做时的提示词

```text
A premium, minimal vector logo mark for "Lanhive", a self-hosted AI compute product. Square 1:1, flat vector, no text, transparent background. Concept: a single honeycomb cell seen head-on, drawn as two thick arcs that interlock and leave a small gap at the top like two hexagon peaks; a solid round dot sits at the exact center as the coordinator. The left arc is deep navy (#252F3A); the right arc is slate blue (#62829E); the center dot is deep navy. Bold, geometric, organic silhouette, high contrast, crisp edges, no gradients, no shadows, no 3D, no bevels. Centered with generous padding, reads clearly at 32x32. Style: Swiss technical precision, calm, premium developer tool. Avoid: cartoon bees, wings, stingers, honey drips, robot heads, brains, clouds, letters, words.
```

## 六、Hero / 项目介绍图（已定稿）

`assets/hero.png`，2880×1120。**用 HTML 排版 + 无头 Chrome 截图生成，不是生图模型画的**——中文标题、五级阶梯数值、机器名都必须是像素级准确的，生图模型画不准。

- 源文件：`assets/hero.source.html`（改文案后重新截图即可）
- 生成命令：

```powershell
& "C:\Program Files\Google\Chrome\Application\chrome.exe" --headless=new --disable-gpu --hide-scrollbars --force-device-scale-factor=1 --window-size=2880,1120 --screenshot="E:/AetherGrid/assets/hero.png" "file:///E:/AetherGrid/assets/hero.source.html"
```

### 版面结构（与 dshq / dsh-costacean / dsh-glassbox 三仓首图同一套）

| 区域 | 内容 |
|---|---|
| 左上 | logo（`assets/logo.png`）+ 词标 Lanhive + 竖线 + 「局域网 AI 蜂巢 / LAN compute hive」 |
| 标题上 | 小标 `OPENAI COMPATIBLE · SELF-HOSTED · ZERO CLOUD` |
| 主标题 | 第一行深藏青「一台装不下，」第二行石板蓝「几台一起跑。」 |
| 副标题 | 两行，讲清两条路径（副本分摊 / 跨机切分）+ 一个 OpenAI 端点 + 不出网 |
| 底部 | 五个胶囊标签 + 深色命令条 `$.\Lanhive.exe -demo` |
| 右侧 | 部署规划卡片：五级阶梯逐项对比，第 5 级「跨机切分」高亮为已选；底部三台机器按层 0–13 / 14–27 / 28–39 接力 |

### 色板（与 logo 一致）

| 用途 | 色值 |
|---|---|
| 背景 | `#f5f7fa` |
| 主色 深藏青 | `#252f3a` |
| 辅色 石板蓝 | `#62829e` |
| 正文灰 | `#4b5a6a` / `#8a99a8` |
| 卡片底 | `#ffffff`，描边 `#e7ecf2` |

### 尺寸说明

README 里以 `width="100%"` 显示，2880 宽在 GitHub 上会自动缩放且保持清晰；GitHub 社交预览需要 1280×640，用同一张图裁切即可（标题在左侧、卡片在右侧，裁掉上下留白不会丢信息）。

## 七、标语备选

- 主：把局域网里几台闲置电脑，筑成一窝 AI 超算。
- 短：装得下就多副本，装不下就降级。
- 品牌：一台机器是一只蜂，一窝蜂是一台超算。
- 英文：One LAN. One hive. Zero cloud.

## 八、发布前检查

- [x] 代码已统一为 `Lanhive`（module `github.com/seramys/lanhive/server`、`cmd/lanhive*`、`%APPDATA%\Lanhive`、`LANHIVE_DISCOVER` 协议串、`X-Lanhive-*` 响应头、`lanhive-state.json`，2026-12-14 完成；Go 全部测试与前端 tsc 通过）
- [x] README 已按 dshq / dsh-costacean / dsh-glassbox 三仓结构重写（含 English 节与 topics 行），命名故事为蜂巢语义
- [x] `assets/logo.png` 已定稿（透明底 1024，含 512/256/favicon 同源缩放），已接入 README 顶部与网页 favicon
- [x] `assets/hero.png` 已定稿（2880×1120，HTML 排版截图，源文件 `assets/hero.source.html`）
- [ ] GitHub About 粘贴第三节；Topics 粘贴第四节
- [ ] 确认 `LICENSE` 版权人（当前写的是 `Lanhive contributors`）
- [x] 8 张界面截图已拍（`assets/readme/*.png`，`-demo` 演示集群真实界面，1600px 宽），已接入 README「看效果」一节
- [x] 发 Release 1.1.6（`release/` 下已有 Setup、agent、minisig 与 README-1.1.6.md）
- [ ] 推送到 GitHub `Seramys/lanhive`（仓库已创建但仍为空）
