# 发版与代码签名

## 为什么必须签名

未签名的 exe 在 Windows 上会遇到三件事：

1. **SmartScreen 拦截**：「Windows 已保护你的电脑」，要点「更多信息 → 仍要运行」
2. **显示未知发布者**：安装对话框、UAC 提示都写「未知发布者」
3. **部分企业策略直接拒绝运行**

签名后这三点都消失，用户双击即可安装。

## 证书怎么选

| 类型 | 价格 | 说明 |
|---|---|---|
| **OV 代码签名证书** | ¥1000–3000/年 | 仍需积累 SmartScreen 信誉，新证书前几周可能仍提示 |
| **EV 代码签名证书** | ¥3000–6000/年 | 硬件令牌，**立即获得 SmartScreen 信誉**，推荐正式发布 |
| **Azure Trusted Signing** | 约 $10/月 | 微软云签名，无需硬件令牌，适合持续集成 |

个人/小团队建议先买 OV，正式对外发布换 EV 或 Azure Trusted Signing。

## 构建时签名

```powershell
# 方式一：pfx 文件
.\scripts\build-desktop.ps1 -Version 1.1.1 -PfxPath "D:\certs\lanhive.pfx" -PfxPassword "你的密码"

# 方式二：证书已导入当前用户证书存储，按指纹选择
.\scripts\build-desktop.ps1 -Version 1.1.1 -CertThumbprint "A1B2C3..."

# 自定义时间戳服务器（默认 DigiCert）
.\scripts\build-desktop.ps1 -Version 1.1.1 -PfxPath ... -TimestampUrl "http://timestamp.sectigo.com"
```

脚本会：

1. 找到 `signtool.exe`（PATH 或 Windows SDK）
2. 用 SHA256 + 时间戳签名 `Lanhive.exe`
3. **用已签名的 Lanhive.exe 重新构建安装包**（否则安装包里的主程序仍是未签名的）
4. 签名 `Lanhive-Setup.exe`
5. 用 `Get-AuthenticodeSignature` 校验两者，状态不是 `Valid` 就报错退出

## 发布到 GitHub Releases（自动更新的来源）

程序读取：

```
GET https://api.github.com/repos/seramys/lanhive/releases/latest
```

所以发版步骤：

1. 构建并签名
2. 计算校验和：
   ```powershell
   Get-FileHash .\server\bin\Lanhive-Setup.exe -Algorithm SHA256
   ```
3. 在 GitHub 创建 Release：
   - Tag：`v1.1.1`（必须带 `v` 前缀或纯版本号，程序两种都能解析）
   - 上传 `Lanhive-Setup.exe` 作为附件
   - 可选：把哈希写进 release 说明，格式 `<64位hex>  Lanhive-Setup.exe`，
     程序会校验下载的文件
4. 用户点「设置 → 检查更新」即可看到

## 版本号从哪来

- 构建时 `-Version 1.1.1` 写入 `api.Version`
- 程序比较 release tag 与自己的版本
- 同时写入 `setup.Version`（卸载列表显示）和 `agent.Version`（节点版本）

## 不签名的后果（当前 1.1.x）

用户第一次运行会看到 SmartScreen，需要手动点「仍要运行」。功能不受影响，
但企业环境可能被策略拦截。

---

# 更新签名（minisign）

## 为什么这个比 Authenticode 更重要

| | Authenticode | minisign |
|---|---|---|
| 解决什么 | 用户看到「未知发布者」、SmartScreen 拦截 | **证明更新包是你签发的** |
| 谁能绕过 | — | — |
| 私钥在哪 | 证书里 | 你的机器上，永不上传 |
| 被篡改的包 | 仍可运行（签名只校验来源，不阻止执行） | **拒绝安装** |
| 需要花钱 | 是（证书） | **否** |

关键区别：更新包是从 GitHub 下载的。SHA-256 校验值也来自同一个 GitHub release，
**攻击者能改安装包，就能同时改校验值**。所以 SHA-256 只能防传输损坏，
防不了篡改。minisign 用编译进程序的公钥验证，私钥从不离开你的机器。

## 一次性准备

```powershell
cd server
go run tools/minisign-key.go gen -out ..\keys\lanhive
```

生成两个文件：

- `keys\lanhive.pub` — 公钥，**可以提交**，构建时嵌入
- `keys\lanhive.key` — 私钥，**离线保管，绝不提交**

把 `keys\` 加入 `.gitignore`（私钥部分）。

## 每次发版

```powershell
.\scripts\build-desktop.ps1 -Version 1.1.2 -MinisignKey "keys\lanhive.key"
```

脚本会：

1. 读 `lanhive.pub`，把公钥编译进程序（`api.MinisignPublicKey`）
2. 构建
3. 给 `Lanhive.exe` 和 `Lanhive-Setup.exe` 各生成一个 `.minisig`
4. 上传 Release 时把 `.exe` 和 `.exe.minisig` **都传上去**

## 更新时的校验流程

```
GET releases/latest
  → 下载 Lanhive-Setup.exe
  → 下载 Lanhive-Setup.exe.minisig
  → 用内置公钥验证
      ├─ 通过 → 安装
      └─ 失败 → 拒绝，提示"更新签名校验失败，已拒绝安装"
```

配置了公钥后，**没有签名的更新包一律拒绝**——这正是攻击者会做的事。

## 与 Authenticode 的关系

两者独立，可以只用一个：

- 只做 minisign：更新安全，但用户首次安装仍有 SmartScreen 提示
- 只做 Authenticode：安装体验好，但更新可被篡改
- **两个都做**：既无提示，又不可篡改（推荐）
