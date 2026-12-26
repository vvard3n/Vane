# AGENTS.md — Vane 开发与迭代规范

本文件为所有参与 **Vane** 后续开发的 Coding Agents 与贡献者提供强制遵循的工程与设计约束。

## 1. 强制设计规范（Design System — 必读）

在进行**任何** UI 样式、页面布局、组件新增、交互调整或托盘面板改动之前，**必须先阅读并严格遵从**已沉淀的设计规范文档：

- **[docs/design-system.md](docs/design-system.md)**（基于 `yetone/magpie` 静谧单底面视觉体系）

### 不可违背的 UI 红线

1. **只用设计 Token，禁止硬编码颜色**：所有背景、文字、边框、状态色必须使用 `internal/gui/assets/app.css` 中定义的 CSS 变量（如 `--bg`、`--card`、`--line`、`--line-2`、`--fg`、`--muted`、`--accent`、`--green`/`--green-soft` 等），并确保浅色、深色、高对比度与托盘面板（`body.panel`）均视觉协调且满足 WCAG AA ≥ 4.5:1。
2. **统一静谧底面 + 分组白卡**：侧边栏与主画布共用 `--bg`；内容组织使用 1px 细描边 `.list` 分组卡片与内部 `1px solid var(--line-2)` 分割线；KPI 指标使用单容器 4 列 `.stats`；严禁使用花哨渐变卡片、霓虹发光或彩色左边框条纹（`border-left`）。
3. **严禁使用原生 `<select>`**：所有下拉选择器必须使用自定义 `.pop` 菜单组件（支持键盘与 `Escape` 关闭）。
4. **分段控件排序**：所有开关类 `.segs` 分段器必须保持「关闭在左、开启在右」（含「跟随系统/自动」时放最左）。
5. **图标与多行文字顶部对齐**：单行居中、多行（带 `.sub`）靠首行文字顶部对齐，遵循 `.list` / `.row` 公共规则，不逐页手调像素偏移。
6. **尊重减弱动态效果与可选中文本**：所有动画遵循 `prefers-reduced-motion` 及 `data-motion="reduce"`；日志、域名、IP、配置片段、错误信息必须支持文本选中复制。
7. **保持精简入口与核心行为**：
   - 快速改密码入口仅保留 3 处（托盘面板连接列表单配置钥匙按钮、活动页网关卡「改密码」、连接列表单配置钥匙按钮），不要随意在顶栏或菜单底部重复增加。
   - 关闭主窗口仅隐藏窗口（配合轻量模式收回 Dock 图标与暂停前端高频轮询），**绝不断开 IKEv2 隧道或停止本地混合代理**。

## 2. 架构与代码规范

- **单二进制架构（Wails v3 + Go 核心）**：
  - 核心隧道、分流规则、双网卡出口绑定、混合代理（SOCKS5/HTTP）及控制 API 位于 `internal/{tunnel,proxy,rules,netif,config,api}`。
  - 桌面壳（Wails v3 托盘 + 快捷面板 + 主窗口）与无头 Web 模式位于 `internal/gui/`。
  - 前端静态资源位于 `internal/gui/assets/`（纯 HTML + 原生 CSS + 模块化原生 JS，零构建打包依赖，通过 `//go:embed assets` 嵌入）。
  - 平台专属能力（macOS 标题栏红绿灯嵌入、Dock 动态显隐、Windows 无边框控制、Linux 兼容）必须使用 Go build tags（`*_darwin.go`、`*_windows.go`、`*_linux.go`、`*_other.go`）隔离，保证 `GOOS=linux go build -tags nogui` 与跨平台 `go vet` 均可编译通过。
- **Go 编码约定**：
  - 使用 `any` 而非 `interface{}`。
  - 严禁在持有锁期间执行阻塞 I/O 或通道发送。
  - 配置文件写入必须保持原子写（写临时文件再 `os.Rename`）与 `0600` 权限，且向后兼容既有 `config.json` 字段。
  - 所有单元测试严禁访问外网或污染用户真实的 `~/Library/Application Support/Vane/config.json`。
- **全平台与测试约束**：
  - **三端同步实现（强制）**：除明确的操作系统平台限制或已约定的平台独占能力（如 macOS 状态栏实时网速、macOS 程序坞显隐）外，所有功能与修复**必须同步完成 macOS / Windows / Linux 三端实现**（并确保 `-tags nogui` 无头模式可正常编译与运行），平台差异通过 build tags 隔离；严禁只做单端而在其他平台静默留空（no-op stub）。
  - **未实现项必须显式说明**：凡是因平台能力限制、约定独占或其他客观原因导致某一端未实现、存在降级差异或未在目标平台实机验证的部分，**必须在交付汇报中明确列出具体平台、功能点与原因**，严禁静默略过。
  - **单测必写**：任何功能或缺陷修复完成后，必须补充对应的单元测试覆盖核心逻辑与边界条件。
  - **当前开发平台真实运行态自动化测试**：对于涉及原生窗口、WebView 生命周期、托盘/菜单栏、系统能力等无法仅靠纯逻辑单测覆盖的改动，如认为有必要，应编写并执行当前开发平台的真实运行态自动化测试（例如 macOS 下以 `ActivationPolicyProhibited` + 隔离 `CFFIXED_USER_HOME` 子进程运行真实 Wails/WKWebView 回归测试），严禁污染用户真实配置与 `~/Library` 数据目录。

## 3. 提交前必跑验证

每次修改完成后，至少执行并确认以下检查全部通过：

```bash
gofmt -l .
go vet ./...
go test -race ./...
make app          # macOS 上验证 Wails v3 完整 .app 打包与签名
GOOS=linux go build -tags nogui -o /dev/null .   # 验证无头跨平台构建
```

## 4. 版本升级与发版规范（Release & Changelog — 强制）

在升级版本号、打包发版或创建 `v*` Git Tag 前，**必须严格按以下清单执行**（由单元测试与 CI 共同校验）：

1. **四处版本号同步更新**：目标版本号 `X.Y.Z`（不带前缀 `v`）必须在以下 4 个文件中保持完全一致：
   - `main.go`（`var version = "X.Y.Z"`）
   - `Makefile`（`VERSION ?= X.Y.Z`）
   - `build/darwin/Info.plist`（`CFBundleShortVersionString`）
   - `internal/gui/assets/app.js`（`state.meta.version` 默认值）
2. **必须先填充 [CHANGELOG.md](CHANGELOG.md) 更新日志**：
   - 严禁只提交 `chore(release): bump version` 而漏写更新说明，也严禁在 Release 正文中只留单行 `Full Changelog` 对比链接。
   - 在 `CHANGELOG.md` 顶部新增 `# vX.Y.Z (YYYY-MM-DD)` 章节，严格遵循以下二级标题契约（直接驱动客户端 `whatsnew.js` 左右分栏目录、分类计数与 CI `scripts/release-notes.sh` 提取）：
     - **一级大类（`##`）**：按顺序选用 `## 新功能`、`## 改进`、`## 性能改进`、`## 错误修复`、`## 安全`。
     - **二级子模块（`###`）**：选用 `### 隧道`、`### 路由`、`### 代理`、`### 规则`、`### 界面`、`### 托盘`、`### 设置`、`### 更新`。
     - **变更条目（`- `）**：汇总自上一正式版本以来的所有用户可感知改动，用简洁通俗的中文写清改动点与实际效果，剔除纯内部重构、测试或版本号变更噪音。
3. **预览与打 Tag 顺序**：
   - 执行 `sh ./scripts/release-notes.sh vX.Y.Z` 确认提取出的 Markdown 顶层为 `## <一级大类>` 且无遗漏；
   - 执行第 3 节「提交前必跑验证」确保版本一致性与 `CHANGELOG.md` 单测全部通过；
   - 先提交版本号与 `CHANGELOG.md` 变更，再在该提交上创建并推送 `vX.Y.Z` Tag，触发 `.github/workflows/release.yml` 自动填充 GitHub Release 正文。