# Vane 设计规范（Magpie Quiet Surface Design System）

本规范直接沉淀自 [`yetone/magpie`](https://github.com/yetone/magpie) 的视觉语言、配色体系、组件几何与前端工程准则，作为 **Vane**（Wails v3 + 跨平台 HTML/CSS/JS 单一前端）后续所有 UI/UX 迭代的**唯一设计事实来源（Single Source of Truth）**。

> **核心设计理念**：*One quiet surface, crisp hairlines, controls that read as native pop-up buttons.*
> 一张克制静谧的统一底面，1px 精细描边分组白卡，零视觉噪音、高信息密度与原生桌面级触感。

---

## 1. 架构与跨平台原则

1. **单一前端驱动全端**：桌面主窗口（`body.window`）、菜单栏/托盘快捷面板（`body.panel`）与无头浏览器模式（`body.web`）共用同一套 `internal/gui/assets/` 下的纯 HTML + 原生 CSS + 模块化原生 ES JS（零 React/Vite 打包链），通过 `//go:embed assets` 编译进单一 Go 二进制。
2. **Wails v3 + 原生 WebView**：
   - macOS：`WKWebView` + `MacTitleBarHiddenInset`（红绿灯嵌入侧边栏顶栏）+ `MacWindowClassPanel` 毛玻璃非激活托盘面板 + 动态 Dock 策略。
   - Windows：`WebView2` + 无边框自定义标题栏控制按钮（`#wincap`）+ 托盘隐藏任务栏面板。
   - Linux：`GTK 3 + WebKitGTK 4.1`（`-tags gtk3`）+ 不透明托盘面板 + 顶栏圆形关闭按钮（`#winclose`）。
   - 无桌面/服务器：`-tags nogui` 编译纯 Go 静态二进制，通过 `vane web` 提供完全一致的 Web UI。
3. **无绑定生成器**：前端与 Go 后端完全通过同源本地 JSON HTTP API（`/api/*`）通信；桌面宿主能力（打开主窗口、隐藏/自适应托盘面板高度、系统剪贴板、系统文件选择器、退出应用、窗口最小化/最大化）统一走 `/api/ui/*`。

---

## 2. 色彩系统（Design Tokens）

所有界面元素**严禁硬编码十六进制色值**，必须严格使用 `internal/gui/assets/app.css` 中定义的 CSS 变量。所有正文与说明文字均满足 **WCAG AA ≥ 4.5:1** 对比度标准。

### 2.1 浅色主题（Light — `:root` 默认）

| 类别 | Token | 色值 | 用途 |
| --- | --- | --- | --- |
| 底面与容器 | `--bg` | `#f4f4f6` | 窗口与侧边栏**统一底色**（不做深浅割裂） |
| | `--card` | `#ffffff` | 分组列表卡片、设置卡片、弹窗、选中侧栏项背景 |
| | `--card-2` | `#f9f9fb` | 表头、次级内嵌区域、卡片 hover / 展开区 |
| 控件表面 | `--pill` | `#f1f1f4` | 胶囊按钮、分段控制器轨道、标签底色、进度条底槽 |
| | `--pill-hover` | `#e9e9ee` | 胶囊与图标按钮 hover 底色 |
| | `--seg-track` | `#e6e6eb` | 顶栏/高频分段器轨道 |
| | `--seg-thumb` | `var(--card)` | 分段器选中滑块 |
| | `--seg-edge` | `0 1px 2px rgba(0,0,0,.14), 0 0 0 .5px rgba(0,0,0,.08)` | 滑块与选中导航项微投影 + 0.5px 细边 |
| 边框分割 | `--line` | `#e3e3e8` | 卡片外描边、侧栏分割线、输入框描边、按钮描边 |
| | `--line-2` | `#ececf0` | 卡片内行间 1px 细分割线、弹窗头尾分割线 |
| 文字层级 | `--fg` | `#1c1c21` | 主标题、主数值、正文、选中项文字 |
| | `--fg-2` | `#4b4b53` | 次级正文、导航未选中文字、次级按钮文字 |
| | `--ctl-fg` | `#63636b` | 控件静谧文字（未选中分段、文字按钮） |
| | `--muted` | `#68686f` | 帮助文案、分组小标题、面包屑父级、副标题（≥ 4.5:1） |
| | `--faint` | `#6e6e76` | 图标默认色、次要元数据、占位提示 |
| 强调色 | `--accent` | `#4f46e5` | 主操作按钮、焦点环、主图谱、进度填充（默认靛蓝 Indigo） |
| | `--accent-soft` | `#eeedfd` | 强调色柔和胶囊背景 |
| | `--accent-fg` | `#ffffff` | 强调色填充按钮前景色 |
| | `--sel` | `#ecebfb` | 列表/菜单选中高亮底色 |
| | `--mark` | `var(--fg)` | 当前激活页的侧边栏图标/分段文字色（默认石墨黑，自定义强调色时跟随强调色） |
| 语义状态 | `--green` / `--green-soft` | `#189a58` / `#e4f6ec` | 已连接、在线指示灯、今日已更新密码、成功 Toast |
| | `--red` / `--red-soft` | `#c13232` / `#fbe9e9` | 连接失败、断开/删除危险操作、错误日志 |
| | `--confirm-fill` / `--confirm-fg` | `var(--red)` / `#ffffff` | 危险确认实心按钮 |
| | `--amber` / `--amber-soft` | `#b45309` / `#fbf0df` | 正在握手、待更新密码提醒、警告日志与模式提示 |
| 浮层与阴影 | `--pop-bg` | `rgba(255, 255, 255, .94)` | 下拉菜单与浮层背景（配 `backdrop-filter: blur(24px)`） |
| | `--shadow` | `0 16px 44px rgba(20,22,30,.16), 0 2px 8px rgba(20,22,30,.06), 0 0 0 .5px rgba(20,22,30,.1)` | 浮层菜单阴影 |
| 语法与图表 | `--tk-s/k/f/n/v/o/c` | `#1a7f45` `#7c3aed` `#1d4ed8` `#b45309` `#0e7490` `#a21caf` `#6e6e76` | INI / 配置代码高亮 |
| | `--c1`..`--c7` | `#2563eb` `#d97706` `#059669` `#db2777` `#0891b2` `#7c3aed` `#64748b` | 图表与数据区分色 |

### 2.2 深色主题（Dark — `@media (prefers-color-scheme: dark)` 与 `:root[data-theme="dark"]`）

| 类别 | Token | 色值 |
| --- | --- | --- |
| 底面与容器 | `--bg` / `--card` / `--card-2` | `#1a1a1e` / `#232327` / `#1f1f23` |
| 控件表面 | `--pill` / `--pill-hover` | `#2d2d33` / `#36363d` |
| | `--seg-track` / `--seg-thumb` | `rgba(255,255,255,.035)` / `rgba(255,255,255,.15)` |
| | `--seg-edge` | `inset 0 .5px 0 rgba(255,255,255,.08), 0 1px 2px rgba(0,0,0,.3)` |
| 边框分割 | `--line` / `--line-2` | `#333339` / `#2c2c32` |
| 文字层级 | `--fg` / `--fg-2` / `--muted` / `--faint` / `--ctl-fg` | `#ededf1` / `#b9b9c1` / `#9c9ca6` / `#90909a` / `#a1a1aa` |
| 强调色 | `--accent` / `--accent-soft` / `--accent-fg` / `--sel` | `#a5b4fc` / `#2b2c47` / `#14142a` / `#33345a` |
| 语义状态 | `--green` / `--green-soft` | `#6fd99b` / `#1e3a2b` |
| | `--red` / `--red-soft` / `--confirm-fg` | `#f28b82` / `#45272a` / `#14142a` |
| | `--amber` / `--amber-soft` | `#f2b544` / `#3f3220` |
| 浮层 | `--pop-bg` | `rgba(38, 38, 43, .96)` |

### 2.3 托盘面板表面（`body.panel`）

- macOS 托盘面板位于毛玻璃 `NSVisualEffectView` 上，采用半透明混合底色：`--panel-tint: color-mix(in srgb, var(--bg) 93%, transparent)`，`border-radius: 12px`。
- 浅色面板卡片改用柔和轮廓阴影（`--card-edge: 0 0 0 1px rgba(0,0,0,.05), 0 1px 2px rgba(0,0,0,.04)`）；深色面板卡片改用微内高光描边（`inset 0 0 0 1px rgba(255,255,255,.06)`），圆角收紧至 `10px`。
- Linux 面板使用不透明底色（`--panel-tint: var(--bg)`）避免 WebKitGTK 滚动重绘残影。

### 2.4 可选强调色与高对比度

- 强调色预设（设置页圆点色盘）：靛蓝（默认 `#4f46e5`/`#a5b4fc`）、钴蓝、翠绿、青碧、琥珀、珊瑚红、玫红、石墨灰。
- 增加对比度（`:root[data-contrast="1"]`）：加深 `--line`、`--line-2` 与 `--muted` / `--faint` 对比度。
- 必须声明 `color-scheme: light dark`，手动锁定浅色/深色时在 `body` 上设置 `color-scheme: light only` / `dark`，防止浏览器/WebView 强制反色。

---

## 3. 排版与字体（Typography）

- **UI 字体栈**：
  - macOS / Linux：`-apple-system, BlinkMacSystemFont, "SF Pro Text", "Segoe UI", system-ui, sans-serif`
  - Windows（`:root.win`）：`"Segoe UI Variable Text", "Segoe UI", "Microsoft YaHei UI", "Microsoft YaHei", system-ui, sans-serif`
- **等宽代码字体栈**：
  - macOS / Linux：`ui-monospace, "SF Mono", Menlo, Consolas, monospace`
  - Windows（`:root.win`）：`"Cascadia Mono", Consolas, "Microsoft YaHei UI", "Microsoft YaHei", monospace`
- **基础字号与行高**：`13px / 1.4`（全局基线），支持设置页文字缩放（`100% / 110% / 115% / 120% / 125%`）。
- **字号阶梯**：
  - KPI 大数字：`20px`，`font-weight: 600`，`letter-spacing: -0.01em`，强制 `font-variant-numeric: tabular-nums`（等宽数字防跳动）。
  - 顶栏面包屑 / 品牌名：`13.5px`，父级 `--muted`，当前页 `600` + `--fg`。
  - 列表主标题 / 导航项：`13px`，`font-weight: 500`。
  - 按钮 / 分段 / 过滤框 / 代码：`12px`（代码 `11.5px`–`12px`）。
  - 辅助说明 / 副标题 / 状态胶囊：`11.5px` / `11px`。
  - 分组标题（`.label` / `.nav-gl`）：`11px`，`font-weight: 500–600`，`letter-spacing: 0.04em–0.05em`，`color: var(--muted)`。
- **可选中文本策略**：
  - 窗口装饰（顶栏拖拽区、侧边栏、菜单、按钮、标签、分段器、开关）禁止文本选中（`user-select: none`）。
  - 内容区、弹窗正文、错误提示、代码片段、日志、域名、IP 与状态浮条**必须允许选中复制**（`user-select: text`），方便用户排障与反馈。

---

## 4. 布局与空间体系（Layout & Geometry）

### 4.1 主窗口骨架（`body.window.side-nav`）

- **最小尺寸**：`920 × 620`，默认尺寸 `1080 × 700`。
- **左侧边栏（`.sidebar`）**：
  - 默认宽度 `--side-w: 212px`（窄窗 `< 860px` 自动收窄为 `184px`，支持拖拽右边缘 `.side-edge` 在 `172px–280px` 间调整，并支持顶栏按钮收起/展开）。
  - 与主画布共用 `--bg`，仅以 `0.5px solid var(--line)` 右边框轻分隔。
  - 顶部 `.side-top`：高度 `46px`（macOS 下为 `calc(50px / var(--zoom, 1))`，左侧预留 `calc(96px / var(--zoom, 1))` 给红绿灯），展示侧边栏切换按钮 + 品牌图标与 `Vane`。
  - 导航分组（`.nav-gl`）：间距清爽；导航行高度 `30px`、`border-radius: 7px`、`padding: 0 8px`、`gap: 9px`。
  - **激活态**：浮起的白底圆角卡片（`background: var(--card); box-shadow: var(--seg-edge); font-weight: 500;`），绝不使用大块高饱和色条或左侧彩色竖条。
  - **侧边栏底部（`.side-foot`）**：以 `0.5px solid var(--line-2)` 分隔，固定放置 `设置` 入口与实时代理状态行（`.side-gw`：`7px` 状态圆点 + 微光晕 `box-shadow: 0 0 0 3px var(--green-soft)` + `代理 127.0.0.1:10808`）。
- **右侧顶栏（`.top`）**：
  - 高度与 `.side-top` 严格齐平（macOS `50px` / 其他 `46px`），整体 `--wails-draggable: drag`，内部交互控件标记 `--wails-draggable: no-drag`。
  - 左侧仅展示面包屑（如 `隧道与分流 / 连接`、`观测 / 活动`、`设置 / 常规`），**页面内部不再重复堆砌大号 Page Title**，最大化内容通透感。
  - 右侧放置克制的 `26 × 26px` 图标按钮（刷新、置顶等）。
- **主内容区（`main.view`）**：
  - 内容最大阅读宽度居中约束：`padding-left: max(18px, calc(50% - 560px))`，大屏下视野聚焦不拉散。
  - 始终保留滚动条槽宽（`overflow-y: scroll`）配 8px 极细圆角滚动条，防止内容展开/折叠时整页横向抖动。
  - 卡片之间标准纵向间距 `12px–14px`，分组头 `.row-head` 上方 `14px`、下方 `6px`。

### 4.2 托盘快捷面板（`body.panel`）

- 固定宽度 `348px`，高度由页面内容驱动并实时调用 `/api/ui/fit-panel` 动态平滑贴合（上限为屏幕工作区高度减 `24px`）。
- 顶部紧凑标题栏 + 关键全局动作（复制终端代理命令 + 打开控制台），主体由 1–2 个 `.list` 分组卡片构成（每条连接行右侧含改密码钥匙按钮与开关），底部简洁动作条。

---

## 5. 核心组件规范（Components）

1. **分组卡片（`.list`）**：
   - `background: var(--card); border: 1px solid var(--line); border-radius: 12px; overflow: hidden;`
   - 内部行 `.row` 最小高度 `48px`（面板 `40px`），行间通过 `.row + .row { border-top: 1px solid var(--line-2); }` 分割；严禁给每一行套独立外卡片。
2. **统一 KPI 指标条（`.stats`）**：
   - 4 列等宽网格（`grid-template-columns: repeat(4, 1fr)`）位于**单一 `.list` 容器内**，单元格 `.kpi` 通过 `box-shadow: -1px 0 0 var(--line), 0 -1px 0 var(--line)` 绘制 1px 细分割线，严禁拆成 4 个悬浮小方块。
3. **按钮层级（`.text`）**：
   - **主按钮（`.text.primary`）**：`background: var(--accent); color: var(--accent-fg); font-weight: 500; height: 27px; padding: 0 11px; border-radius: 7px;`；每块区域最多 1 个主按钮。
   - **静谧次级按钮（`.text`，默认）**：透明底、无边框、`color: var(--ctl-fg); height: 27px; padding: 0 9px; border-radius: 7px;`；hover 出现 `var(--pill)` 浅灰圆角胶囊底色与 `var(--fg)` 主字色，active 使用 `var(--pill-hover)`。不再使用带边框白底的 `.text.action`（边框仅保留给 `.pick-btn` 下拉选择器与输入框）。
   - **危险按钮（`.text.danger` / `.text.danger-fill`）**：`.text.danger` 默认无边框透明红字，hover 出现 `var(--red-soft)` 底色；`.text.danger-text` 默认灰字 hover 变红底红字；断开/删除主确认使用 `.text.danger-fill`（`--confirm-fill` + `--confirm-fg` 实心红底）。
   - **图标按钮（`.icon`）**：`26 × 26px`、`border-radius: 7px`、`color: var(--muted)`，hover/激活显露 `--pill`。
4. **分段控制器（`.segs`）**：
   - 轨道 `padding: 2px; border-radius: 7px; background: var(--pill);`；选项 `.opt` 高度 `22px`、`padding: 0 10px`、`font-size: 12px`；激活项白底滑块（深色为 `rgba(255,255,255,.15)`）配 `--seg-edge`。
   - **强制排序规范（Off → On）**：凡包含关闭态的二选一分段器，**必须「关闭 / 暂停 / 隐藏」在左、「开启」在右**（含「自动/跟随系统」时置于最左），与 macOS 原生开关方向一致。
5. **自定义下拉菜单（`.pop`）**：
   - **禁止使用浏览器原生 `<select>`**。全部下拉选择统一使用应用自定义 `.pop` 浮层菜单（`background: var(--pop-bg); backdrop-filter: blur(24px); border-radius: 11px; box-shadow: var(--shadow);`），自动探测上下视口空间防截断，按 `Escape` 优先关闭菜单。
6. **开关（`.lib-switch`）**：
   - 尺寸 `32 × 19px`（紧凑 `28 × 16px`），关闭态轨道 `--line`，开启态 `--fg`（或 `--accent`），白色圆形滑块带微投影。
7. **表单与弹窗（`.modal` + `.dialog` + `.editor.framed`）**：
   - 遮罩 `rgba(0, 0, 0, .28)` + `blur(8px)`（Windows WebView2 下关闭模糊防 GPU 卡顿）。
   - 弹窗圆角 `14px`、`background: var(--card)`，采用三段式固定结构：顶部 `.ehead`（`48px`，底分割线）+ 中部滚动 `.ebody` + 底部 `.bar`（`48px`，顶分割线，右对齐「取消 / 保存 / 主操作」）。
   - 输入框统一 `border: 1px solid var(--line); border-radius: 7px; background: var(--card); height: 28px–30px;`，focus 时描边切换为 `--accent`。
8. **列表详情行与详情卡片浮层（`.row.conn-row` + `.modal.detail-modal` + `.dialog.profile-dialog`）**：
   - **列表详情行**：行尾保持克制，仅保留必要高频入口（如改密码钥匙按钮）、主开关（`.lib-switch`）与右侧引导箭头（`.row-chev`）；低频管理操作（编辑/复制/移除）收拢进详情卡片，避免行尾图标堆砌。整行空白处支持点击（及键盘 `Enter` / `Space`）进入详情卡片，拖拽选中文本时不误触发跳转。
   - **详情卡片浮层**：使用 `.modal.detail-modal` 从顶栏下方开始覆盖（`top: var(--top-h)`），使窗口红绿灯、品牌与三级面包屑（如 `隧道与分流 / 连接 / <名称>`）完整露在模糊遮罩上方。
   - **详情卡片三段式结构**：
     - 顶栏 `.ehead.profile-head`：左侧 `< 返回` 按钮 + 状态图标（`.ic-tile.sm`）+ 配置名称/协议副标题；右侧状态简讯（已连接 IP / 连接中 / 连接失败 / 服务器）+ 连接开关（`.lib-switch`）。
     - 主体 `.ebody.profile-body`：错误横幅（`.profile-err-banner`，如有）+ 左标签右控件表单（`.detail-form`），组间使用 1px `.detail-sep` 分割线；后台状态轮询仅局部刷新顶栏状态与错误提示，不重建表单节点以免打断输入。
     - 底栏 `.ebar.profile-foot`：左下角放置静谧操作「移除 / 复制」（`.ebar-left`），右下角放置「关闭」与主按钮「保存」（`.ebar-right`）。
9. **状态浮条（`.status`）**：
   - 主窗口底部居中浮出胶囊（`border-radius: 999px`），成功用 `--green`、告警用 `--amber`、错误用 `--red`，带 `color-mix(in srgb, currentColor 16%, var(--card))` 柔和底色与 1px 同色细边；普通提示不拦截鼠标点击（`pointer-events: none`），错误提示保持可选中复制。

---

## 6. 强制性前端与视觉编码铁律（源自 Magpie `code-standards.md`）

后续任何迭代修改 UI 时，必须逐条核查以下强制规范：

1. **严禁彩色左边框条纹**：绝不使用 `border-left: 3px solid ...` 标识状态；统一用状态圆点（`6px–7px`）、柔和底色语义胶囊（`--green-soft` / `--amber-soft` / `--red-soft` / `--accent-soft`）或图标着色表达状态。
2. **严禁原生 `<select>`**：所有下拉列表必须使用自定义 `.pop` 菜单组件，保证浅/深色、键盘导航（↑/↓/Enter/Esc）与跨平台视觉完全一致。
3. **点击绝不引发意外滚动**：按钮、切换开关、展开行不得触发浏览器自动滚动跳动；仅在用户主动触发的导航/过滤跳转时允许有意识滚动。
4. **图标与文字几何对齐铁律**：
   - 单行文字旁的 SVG 图标必须在 `viewBox` 内视觉居中，依靠容器 `align-items: center` 对齐，禁止用零散的 `margin-top` / `translateY` 打补丁。
   - **多行文字（主标题 + `.sub` 副标题）旁的图标必须靠首行文字顶部对齐**（`align-self: flex-start` + 统一首行大写字母顶部偏移），而非整块垂直居中，保证不同行数列表项视觉对齐工整。
5. **分段器 Off-On 顺序铁律**：所有开关类分段控件一律 `关闭` 在左、`开启` 在右。
6. **快速改密码入口克制原则（产品约定）**：仅保留 3 处高频改密码入口——① 托盘快捷面板连接列表单条配置钥匙按钮；② 主窗口「活动」网关卡「改密码」按钮；③「连接」配置列表单条配置钥匙按钮。**不要在顶栏或其他位置重复堆砌入口。**
7. **无障碍与动态效果尊重**：
   - 所有交互按钮提供 `:focus-visible` 焦点环（`2px solid var(--accent)`）。
   - 所有动画必须响应 `@media (prefers-reduced-motion: reduce)` 与设置页 `:root[data-motion="reduce"]`，关闭位移动画仅保留淡入淡出或静态切换。
   - 失败/错误状态除红色外必须伴随形状或文字差异（图标/标签），不单独依赖红绿色盲难以区分的纯色圆点。
8. **关闭窗口不断连**：主窗口点击关闭按钮（`×`）永远只隐藏窗口（并按轻量模式收回 Dock / 降频轮询），绝不断开 IKEv2 隧道或终止代理；仅「退出 Vane」或 `⌘Q` 才真正退出。
