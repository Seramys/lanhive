# 双机测试手册

按顺序做，每步都有"看到什么算通过"。全部通过后，把第 7 节的结果贴进 issue 即可。

---

## 0. 准备

| 机器 | 角色 | 需要 |
|---|---|---|
| A（建议常开） | 协调器 + 客户端 | `lanhive-server.exe` 或桌面端 |
| B | 算力节点 | `lanhive-agent.exe`、Ollama 或 llama.cpp |

两台机器在同一网段，能互相 ping 通。Windows 上用「专用网络」配置文件。

---

## 1. 放行防火墙（两台都做）

```powershell
New-NetFirewallRule -DisplayName "Lanhive" -Direction Inbound -Protocol TCP -LocalPort 7777,8080,11434,50052-50060 -Action Allow -Profile Private
New-NetFirewallRule -DisplayName "Lanhive Discovery" -Direction Inbound -Protocol UDP -LocalPort 47823,47824 -Action Allow -Profile Private
```

自检（在 B 上执行，IP 换成 A 的）：

```powershell
Test-NetConnection 192.168.1.10 -Port 7777
```

`TcpTestSucceeded : True` 才算通。**这一步不过，后面全白做。**

---

## 2. 启动协调器（A）

```powershell
.\lanhive-server.exe -addr :7777 -state C:\Lanhive -engine ollama
```

看到 `控制台 http://localhost:7777` 即为启动。浏览器打开它，左侧「添加设备」页记下**加入令牌**和**访问令牌**。

> 桌面端会自己分配端口，端口号看「添加设备」页里的协调器地址。

---

## 3. 加入节点（B）

先确认 B 上的引擎在跑：

```powershell
ollama list
# 没有模型就先拉一个
ollama pull qwen2.5:7b
```

然后加入：

```powershell
# 推荐：agent 自己托管 Ollama
.\lanhive-agent.exe -coordinator http://192.168.1.10:7777 -token <加入令牌> -engine ollama -supervise

# 或者 Ollama 已经在跑，agent 只上报
.\lanhive-agent.exe -coordinator http://192.168.1.10:7777 -token <加入令牌> -engine ollama
```

**通过标准**：A 的界面「多设备舞台」出现 B 的卡片，状态 online，显存数字与 B 的 `nvidia-smi` 一致。

如果一直不出现，看 B 的控制台有没有 `已接入 ... as node_xxx`。有接入但界面没有 → 刷新 A 的页面；没有接入 → 回第 1 步查端口。

---

## 4. 部署与推理

在 A 的界面「模型目录」选一个 B 装得下的模型（例如 7B/8B Q4），点部署。

**通过标准**：

- 部署状态从 loading 变 ready；
- 浏览器开发者工具里 `POST /v1/chat/completions` 的响应头 `X-Lanhive-Node` 指向 **B 的节点 ID**；
- 流式输出是真实模型的回答，不是「【...演示输出】」。

命令行等价验证（在 A 上）：

```powershell
curl.exe -N http://127.0.0.1:7777/v1/chat/completions `
  -H "Content-Type: application/json" `
  -d '{\"model\":\"qwen2.5-7b\",\"messages\":[{\"role\":\"user\",\"content\":\"用一句话介绍你自己\"}],\"stream\":true}'
```

> 模型 ID 用 `GET /v1/models` 返回的。

---

## 5. 故障与恢复

1. 在 B 上按 `Ctrl+C` 停掉 agent。
2. 等 60 秒。A 的界面上 B 变成 offline，承载它的部署变 degraded。
3. 重新启动同一条 agent 命令。
4. **通过标准**：10 秒内 B 回到 online，部署回到 ready，再次请求能正常出字。

---

## 6. 隐私模式

在 A 左侧「集群面板」切到「本地隐私」，重新部署同一个模型。

**通过标准**：`GET /api/deployments` 里该部署的 `replicaNodes` 只有 A 自己一台；在 B 上抓包（或看 Ollama 日志）没有任何来自 A 的请求。

---

## 7. 需要记录的结果

| 检查项 | 结果 |
|---|---|
| 端口自检 | |
| B 出现在设备列表 | |
| 部署 ready | |
| `X-Lanhive-Node` 指向 B | |
| 流式输出为真实模型 | |
| 离线 → 恢复 | |
| 隐私模式不跨机 | |
| 界面「网关路由」页显示的延迟与实测 tok/s | |

---

## 常见问题

**B 加入后 A 界面显示 online，但部署失败「部署没有引擎地址」**
B 的 agent 没上报 `engineAddr`。检查启动命令里有没有 `-engine ollama`；用 `-engine none` 时 agent 不会提供引擎。

**部署失败「Ollama 不可达」**
B 上 Ollama 只监听了 127.0.0.1。用 `-supervise` 让 agent 代管（它会设置 `OLLAMA_HOST=0.0.0.0`），或手动设置系统环境变量 `OLLAMA_HOST=0.0.0.0` 后重启 Ollama。

**发现不到协调器**
企业 Wi-Fi 常拦 UDP 广播。直接用 `-coordinator http://<A的IP>:7777 -token <令牌>`。

**A 从 B 的浏览器打开界面要求令牌**
用「添加设备」页显示的**访问令牌**，在设置页填一次即可（会记在 localStorage）。

**跨机切分（第 5 级）失败**
两台都要装 llama.cpp 的 `rpc-server.exe` / `llama-server.exe`，并且链路是万兆；千兆下规划器本来就会把切分标为不可行。
