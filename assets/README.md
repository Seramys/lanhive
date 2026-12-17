# 品牌资产

| 文件 | 规格 | 用途 |
|---|---|---|
| `logo.png` | 1024×1024，透明背景，无文字 | README 顶部图标、GitHub 仓库头像 |
| `logo-512.png` / `logo-256.png` | 同源缩放 | 需要小尺寸时用，避免浏览器二次缩放 |
| `favicon.png` | 64×64 | 网页标签页图标（`web/public/favicon.png`） |
| `hero.png` | 2880×1120 | README 首图 |
| `hero.source.html` | — | hero 的源文件，改文案后重新截图即可 |
| `social-preview.png` | 1280×640 | GitHub 仓库社交预览（Settings → Social preview） |
| `readme/*.png` | 1600px 宽 | README「看效果」的 8 张界面截图：dashboard / planner / routes / models / devices / calibration / jobs / settings |
| `readme/badges/*.svg` | 24px 高 | README 表格表头 / 方法 / 状态 / 顶部技术徽章（46 个本地 SVG，不走 shields.io 外链） |

**Logo 与 hero 已定稿**，色板：深藏青 `#252F3A` + 石板蓝 `#62829E`。

徽章全部是仓库内自带的 SVG 文件（相对路径引用），不依赖 shields.io 等外链，离线 / 国内网络也能显示。

hero 与界面截图都不是生图模型画的：hero 用 HTML 排版后无头 Chrome 截图；界面截图来自 `lanhive-server.exe -demo` 演示集群的真实页面（4 台演示设备 + 4 个演示部署）。生成方式与色板见 [../docs/BRAND.md](../docs/BRAND.md) 第五、六节。
