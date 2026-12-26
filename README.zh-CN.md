<p align="center">
  <img src="docs/assets/icon.png" width="96" height="96" alt="Vane app icon" />
</p>

<h1 align="center">Vane</h1>

<p align="center">
  <strong>纯用户态跨平台多协议 VPN（IKEv2 / AnyConnect）→ 本地 SOCKS5 / HTTP 混合代理与可选系统代理接管工具。</strong><br />
  免 <code>sudo</code>、不建虚拟网卡（TUN/<code>utun</code>）、不改系统路由与 DNS，与现有本地代理工具、企业组网软件及系统网络配置零冲突共存。
</p>

<p align="center">
  <img alt="Go 1.26+" src="https://img.shields.io/badge/Go-1.26%2B-00ADD8?style=flat-square&logo=go&logoColor=white" />
  <img alt="Platforms" src="https://img.shields.io/badge/platform-macOS%20%7C%20Windows%20%7C%20Linux-555555?style=flat-square" />
  <img alt="Wails v3" src="https://img.shields.io/badge/GUI-Wails%20v3-DF0000?style=flat-square" />
  <img alt="Userspace" src="https://img.shields.io/badge/mode-userspace%20%C2%B7%20no%20root-5A52E5?style=flat-square" />
</p>

<p align="center">
  <a href="README.md">English</a> · <strong>简体中文</strong>
</p>

---

**Vane** 在纯用户态运行 **IKEv2/IPsec（NAT-T）** 与 **Cisco AnyConnect（CSTP）** VPN 客户端，面向经授权的企业内网与私有研发环境远程接入，并统一暴露为一个安静的本地 **SOCKS5 / HTTP** 混合代理端口（默认 `127.0.0.1:10808`），也支持在独立使用时无损接管系统代理。多个 VPN 连接可同时在线，并按规则精准分流。

## Vane 适合你吗？

传统的企业 VPN 客户端往往会接管默认路由、篡改 DNS，并和本地代理工具激烈冲突。Vane 专为想「各走各路」的开发者设计：

- **与现有本地代理与企业组网工具完美共存**：不创建 `utun` 虚拟网卡，不改系统路由表和 DNS，不影响增强模式。
- **免 `sudo`、无需内核扩展**：纯 Go 用户态 IPsec / AnyConnect CSTP + gVisor 协议栈，普通用户权限直接运行。
- **多 VPN 连接同时在线**：支持多个企业 VPN 会话并发运行、独立开关，按规则指定出口连接且离线 fail-closed 不泄露内网流量。
- **双网卡物理分流（`IP_BOUND_IF`）**：Wi-Fi 正常走公网，以太网（或 USB 网卡）专供 VPN 隧道出口。
- **为企业每日动态密码优化**：克制的快速改密码入口、断线自动重连与支持级别筛选的实时诊断日志。
- **单二进制覆盖桌面与无头场景**：基于 Wails v3 提供 macOS / Windows / Linux 桌面窗与系统托盘，也支持 `-tags nogui` 编译纯 Go 无头 Web UI。

## 核心功能

- **多协议用户态 VPN**：
  - **IKEv2/IPsec（NAT-T）**：支持 macOS 原生 IKEv2 用户名认证（**EAP-MSCHAPv2 / EAP-GTC**）与 **PSK** 认证、自定义 CA 根证书、自定义 MTU 与断线自动重连。
  - **Cisco AnyConnect（CSTP）**：内置纯 Go CSTP 协议驱动，复用同一套多会话隧道管理器与本地代理栈。
- **多连接并发与 Fail-Closed 规则分流**：
  - 多个 VPN 配置可同时保持在线，连接页提供右侧独立开关。
  - 规则按从上到下首条命中执行，可指定路由到具体 VPN 连接或直连；未命中流量走默认激活连接。
  - 目标 VPN 连接离线时 **fail-closed（不回落直连）**，避免内网域名或地址误走公网。
- **本地混合代理（`SOCKS5` + `HTTP`）**：统一监听 `127.0.0.1:10808`（可改），内网域名直接通过目标隧道下发的 DNS 解析，无需手动维护 hosts。
- **三模式路由 + 无损全局系统代理接管**：

| 路由模式（托盘角标） | 适用场景 | 流量走向 |
| --- | --- | --- |
| **外部代理模式**（`E` / `vpn_only`，推荐） | 配合上游本地代理或企业网络管理工具使用 | 所有进入 `127.0.0.1:10808` 的流量直接走 VPN 隧道；由上游代理客户端统一维护域名 / IP 分流规则。 |
| **内置规则分流模式**（`R` / `split_rules`） | 在 Vane 内独立维护分流规则 | 按 `DOMAIN`、`DOMAIN-SUFFIX`、`DOMAIN-KEYWORD`、`IP-CIDR` 自上而下匹配，路由到指定 VPN 连接或直连。 |
| **全局系统代理模式**（`G` / `global`） | 不搭配其他代理工具、独立全局代理使用 | 连接时自动接管系统代理（macOS `networksetup`、Windows `HKCU` WinINet 注册表、Linux GNOME `gsettings` / KDE `kioslaverc`）；断开、切换模式或退出时无损还原接管前快照。 |

- **单二进制跨平台架构（Wails v3）**：
  - **macOS**：原生 `WKWebView` + 内嵌标题栏红绿灯 + 毛玻璃菜单栏快捷面板 + `E`/`R`/`G` 模式角标 + 可选矢量双行实时网速（关闭 / 仅连接时 / 始终显示）+ 动态 Dock 显隐。
  - **Windows / Linux**：同一套嵌入 HTML/CSS/JS 前端驱动 WebView2 / GTK 3 WebKitGTK 桌面窗与带 `E`/`R`/`G` 角标的系统托盘。
  - **无头 Web 模式（`-tags nogui`）**：纯 Go 静态二进制（`CGO_ENABLED=0`），通过浏览器访问完全一致的控制台。
- **轻量模式与 WebView 内存回收**：
  - 关闭主窗口只隐藏界面，**绝不断开活动 VPN 隧道或停止本地代理**。
  - 窗口或面板隐藏闲置约 30–60 秒后自动释放 WebView（macOS 分离 `WKWebView` 彻底退出 `WebContent` 进程；Windows 切换 WebView2 低内存目标），再次打开按需重建。
- **桌面交互与偏好设置**：
  - **跨平台开机自启**：以操作系统记录为唯一真值（macOS LaunchAgent + 登录项授权状态检测、Windows `HKCU\...\Run`、Linux XDG Autostart）。
  - **多语言与个性化**：内置中英文双语界面（i18n）、跨平台系统字体选择（CoreText / DirectWrite / `fc-list`）、最高 150% 文字缩放、启动显示窗口控制、顶栏查找设置，以及「关于」页实时进程树内存统计。
  - **原生退出确认弹窗**：主窗口 `Cmd+Q`、Dock 或设置页退出时弹出原生确认提示防止误断连接（可在设置中开关）；托盘快捷退出与系统关机/注销/重启自动放行。
  - **日志级别筛选**：支持按 `全部 / DEBUG / INFO / WARN / ERROR` 与关键字联合筛选，并同步作用于一键复制与空态提示。

## 快速开始

### 下载预编译安装包

每个版本的全平台安装包与 SHA256 校验文件自动发布在 [GitHub Releases](https://github.com/vvard3n/Vane/releases)：

| 平台 | 资产文件 |
| --- | --- |
| macOS Apple Silicon | `Vane-<tag>-darwin-arm64.dmg` |
| macOS Intel | `Vane-<tag>-darwin-amd64.dmg` |
| Windows x64 / ARM64 | `Vane-<tag>-windows-amd64.zip` / `Vane-<tag>-windows-arm64.zip` |
| Linux x64（桌面版） | `Vane-<tag>-linux-amd64.tar.gz` |
| Linux x64 / ARM64（无头版） | `Vane-<tag>-nogui-linux-amd64.tar.gz` / `Vane-<tag>-nogui-linux-arm64.tar.gz` |
| 校验和 | `checksums.txt` |

> **macOS 提示**：当前发布包使用免费临时自签名（`codesign --sign -`）。首次打开若被系统拦截提示无法验证开发者，执行以下命令放行即可：
> ```bash
> xattr -cr /Applications/Vane.app
> ```

### 前提条件（源码构建）

- **Go 1.26+**（在 macOS 上若需将 `App.icon` 编译为 Liquid Glass `Assets.car`，请安装 Xcode / `actool`）。
- 使用 **IKEv2** 时服务端需支持 **NAT-T（UDP 4500 封装 ESP）**——现代 strongSwan 与大多数企业网关默认均已开启（免 root 用户态模式必需）。

### 从源码构建与运行

```bash
# macOS：构建并启动签名后的 .app（Wails v3 单二进制）
make app
open dist/Vane.app

# macOS：打包带 /Applications 快捷拖拽链接的 .dmg
make dmg

# 仅以菜单栏 / 系统托盘模式启动
./build/bin/Vane --tray

# 无头 Web 模式（纯 Go，CGO_ENABLED=0，无需桌面环境）
make nogui
./build/bin/vane-nogui web --addr 127.0.0.1:10809
```

也可以将 `dist/Vane.app` 直接拖入 `/Applications`。

### 命令行参数

| 命令 / 参数 | 说明 |
| --- | --- |
| `app` / `gui`（默认） | 启动桌面应用（按设置决定是否自动打开主窗口）。 |
| `tray` | 启动后仅驻留菜单栏 / 系统托盘。 |
| `web` | 启动浏览器 Web UI 与本地 JSON API。 |
| `version` | 输出版本号并退出。 |
| `--config <path>` | 指定自定义 `config.json` 路径。 |
| `--addr <host:port>` | `web` 模式监听地址（默认 `127.0.0.1:10809`）。 |
| `--tray` | 桌面模式启动时隐藏主窗口，仅驻留托盘。 |
| `--connect` | 启动时自动连接当前默认激活的 VPN 配置。 |

## 上游代理接入示例

连接成功后，可直接打开 Vane「代理配置」页一键复制，或手动把 Vane 加为普通 `socks5` 节点：

**INI 风格代理规则示例：**

```ini
[Proxy]
Corp-VPN = socks5, 127.0.0.1, 10808

[Rule]
DOMAIN-SUFFIX, corp.internal, Corp-VPN
IP-CIDR, 10.20.0.0/16, Corp-VPN, no-resolve
```

**YAML 风格代理规则示例：**

```yaml
proxies:
  - name: Corp-VPN
    type: socks5
    server: 127.0.0.1
    port: 10808

rules:
  - DOMAIN-SUFFIX,corp.internal,Corp-VPN
  - IP-CIDR,10.20.0.0/16,Corp-VPN,no-resolve
```

**终端命令行：**

```bash
ALL_PROXY=socks5h://127.0.0.1:10808 curl https://git.corp.internal
```

> 使用 `socks5h://` 可让内网域名直接经由 VPN 隧道 DNS 解析，避免本地 DNS 无法解析内网地址。

## 双线路配置（Wi-Fi 公网 + 以太网 VPN）

1. 在 macOS「系统设置 → 网络 → 设定服务顺序」中，将 **Wi-Fi** 拖到 **以太网** 上方，确保默认路由走 Wi-Fi。
2. 在 Vane「连接」页编辑配置，将 **出口网卡** 选为你的以太网网卡（如 `Ethernet (en0)` 或 `USB LAN (en7)`）。
3. 点击「保存并启用连接」，外层 VPN 数据包会通过 `IP_BOUND_IF` 强制经以太网发出。

## 配置文件与日志

Vane 将连接配置、分流规则与界面偏好保存在单个原子写入、权限为 `0600` 的 JSON 文件中：

- **macOS / Linux / Windows**：`${XDG_CONFIG_HOME:-~/.config}/vane/config.json`（首次启动时自动从旧版 `~/Library/Application Support/Vane/config.json` 或 `%AppData%\Vane\config.json` 无损迁移）

运行日志按 5 MiB 自动轮转落盘（`app.log` / `app.old.log`）：

- **macOS**：`~/Library/Logs/vane/app.log`
- **Windows**：`%LOCALAPPDATA%\vane\logs\app.log`
- **Linux**：`${XDG_STATE_HOME:-~/.local/state}/vane/app.log`

## 架构与开发

- **隧道与代理核心**：`internal/tunnel`（多会话管理器）、`internal/tunnel/{ikev2,anyconnect}`（协议驱动）、`internal/{proxy,rules,netif,config,api}`。
- **平台集成能力**：`internal/{autostart,fonts,sysinfo,sysproxy}`（跨平台开机自启、系统字体枚举、进程树内存统计与安全打开辅助、无损系统代理接管后端）。
- **桌面与 Web 层**：`internal/gui/`（Wails v3 桌面壳、轻量模式生命周期、原生退出确认弹窗、零构建依赖且支持 i18n 的嵌入 HTML/CSS/JS 前端）。
- **设计规范**：[docs/design-system.md](docs/design-system.md)（静谧单底面视觉体系，灵感来自 [`yetone/magpie`](https://github.com/yetone/magpie)）。
- **开发与迭代约束**：[AGENTS.md](AGENTS.md)。

```bash
gofmt -l .
go vet ./...
go test -race ./...
GOOS=linux go build -tags nogui -o /dev/null .
```

## 合规与免责声明

- Vane 是基于标准企业 VPN 协议（IKEv2/IPsec 与 Cisco AnyConnect CSTP）的开源用户态客户端，仅用于经授权的企业内网与私有研发网络合法接入。
- 本项目不提供、不内置、不出售亦不推荐任何 VPN 服务器、代理节点或网络接入服务。
- 使用者须严格遵守所在地法律法规及所属机构的网络安全管理规定；任何未经授权或违法违规的使用行为均与本项目无关，后果由使用者自行承担。

## 致谢

- 视觉设计规范与 Wails v3 单二进制架构灵感来自 [`yetone/magpie`](https://github.com/yetone/magpie)。
- 用户态 IPsec/IKEv2 能力基于 [`go-ipsec`](https://github.com/n0madic/go-ipsec) 与 [`gVisor`](https://github.com/google/gvisor)。
