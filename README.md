<p align="center">
  <img src="docs/assets/icon.png" width="96" height="96" alt="Vane app icon" />
</p>

<h1 align="center">Vane</h1>

<p align="center">
  <strong>Pure userspace multi-protocol VPN (IKEv2 / AnyConnect) to local SOCKS5 / HTTP proxy gateway with optional system proxy takeover.</strong><br />
  No <code>sudo</code>, no virtual TUN/<code>utun</code> interface, zero routing or DNS conflicts with existing local proxies, mesh VPNs, or corporate network tools.
</p>

<p align="center">
  <img alt="Go 1.26+" src="https://img.shields.io/badge/Go-1.26%2B-00ADD8?style=flat-square&logo=go&logoColor=white" />
  <img alt="Platforms" src="https://img.shields.io/badge/platform-macOS%20%7C%20Windows%20%7C%20Linux-555555?style=flat-square" />
  <img alt="Wails v3" src="https://img.shields.io/badge/GUI-Wails%20v3-DF0000?style=flat-square" />
  <img alt="Userspace" src="https://img.shields.io/badge/mode-userspace%20%C2%B7%20no%20root-5A52E5?style=flat-square" />
</p>

<p align="center">
  <strong>English</strong> · <a href="README.zh-CN.md">简体中文</a>
</p>

---

**Vane** runs **IKEv2/IPsec (NAT-T)** and **Cisco AnyConnect (CSTP)** VPN clients completely in pure userspace for authorized access to corporate intranets and private development networks, exposing them through a single local **SOCKS5 / HTTP** mixed proxy (`127.0.0.1:10808`) — with optional lossless global system proxy takeover when you want standalone routing. Multiple VPN sessions can stay online simultaneously and route traffic per rule.

## Is Vane for you?

Corporate VPN clients usually want to take over your routing table, hijack DNS, and fight with every other network tool you use. Vane is built for developers who want the opposite:

- **Coexist peacefully with existing local proxy tools and mesh VPNs** — no `utun` adapter, no system route changes, no DNS leaks or broken enhanced mode.
- **No `sudo` or kernel extensions required** — pure Go userspace IPsec / AnyConnect CSTP + gVisor TCP/IP stack; runs cleanly as a regular user.
- **Multiple concurrent VPN connections** — keep several corporate VPNs online at the same time with independent toggles, per-rule target policies, and fail-closed isolation.
- **Dual-NIC outbound binding (`IP_BOUND_IF`)** — keep Wi-Fi on the public internet while pinning the outer VPN tunnel exclusively to Ethernet (or USB LAN).
- **Built for daily rotating VPN passwords** — restrained quick-password refresh entry points, auto-reconnect, and level-filtered live logs.
- **One binary, desktop or headless** — native macOS menu bar popover & window, Windows/Linux desktop tray app via Wails v3, and a pure-Go `-tags nogui` Web UI for servers or containers.

## Key Features

- **Multi-Protocol Userspace VPN**:
  - **IKEv2/IPsec (NAT-T)**: Supports **EAP-MSCHAPv2 / EAP-GTC** username authentication (compatible with macOS native IKEv2 profiles) and **PSK**, custom CA root certificates, configurable MTU, and automatic reconnect.
  - **Cisco AnyConnect (CSTP)**: Pure-Go CSTP client driver integrated into the same multi-session tunnel manager and local proxy stack.
- **Concurrent Multi-VPN & Fail-Closed Split Routing**:
  - Run multiple VPN profiles online simultaneously with individual enable/disable switches.
  - Split rules match top-down (first match wins) and route traffic to a chosen VPN profile or direct; unmatched traffic uses the default active profile.
  - If a rule's target VPN connection is offline, Vane **fails closed** instead of silently falling back to direct, preventing internal traffic leaks.
- **Local Mixed Proxy (`SOCKS5` + `HTTP`)**: Exposes a single configurable listener (default `127.0.0.1:10808`) that resolves internal hostnames inside the target VPN tunnel using server-pushed DNS.
- **Three Routing Modes & Lossless Global System Proxy Takeover**:

| Mode (Tray Badge) | Best For | How Traffic Flows |
| --- | --- | --- |
| **External Proxy Mode** (`E`, `vpn_only`) *(recommended)* | Pairing with an upstream local proxy or enterprise network tool | Every request sent to `127.0.0.1:10808` enters the VPN tunnel; your upstream proxy decides which domains/CIDRs use it. |
| **Built-in Split Rules Mode** (`R`, `split_rules`) | Rule-based routing inside Vane | Evaluates `DOMAIN`, `DOMAIN-SUFFIX`, `DOMAIN-KEYWORD`, and `IP-CIDR` rules top-down; routes to the specified VPN connection or direct. |
| **Global System Proxy Mode** (`G`, `global`) | Standalone desktop use without another proxy client | Automatically configures the OS system proxy when connected (macOS `networksetup`, Windows `HKCU` WinINet registry, Linux GNOME `gsettings` / KDE `kioslaverc`) and restores the previous snapshot on disconnect, mode switch, or exit. |

- **Cross-Platform Single Binary (Wails v3)**:
  - **macOS**: Native `WKWebView` with inset traffic lights, translucent menu bar quick panel, `E`/`R`/`G` mode badge, optional crisp dual-line live rate readout in the menu bar (`off` / `connected` / `always`), and dynamic Dock visibility.
  - **Windows / Linux**: Same embedded HTML/CSS/JS frontend driving WebView2 / GTK 3 WebKitGTK and a system tray with `E`/`R`/`G` mode badges.
  - **Headless Web UI (`-tags nogui`)**: Pure Go binary (`CGO_ENABLED=0`) running `vane-nogui web` with the exact same dashboard in any browser.
- **Lightweight Mode & Memory Reclamation**:
  - Closing the main window only hides it and **never disconnects active VPN tunnels or stops the local proxy**.
  - After ~30–60s of idle hidden time, Vane releases the hidden main/panel WebViews (detaching `WKWebView` on macOS so `WebContent` processes exit; lowering the WebView2 memory target on Windows) and recreates them lazily on demand.
- **Desktop Ergonomics & Preferences**:
  - **Cross-platform login autostart**: Single source of truth backed by OS records (macOS LaunchAgent with Login Items approval detection, Windows `HKCU\...\Run`, Linux XDG autostart desktop entry).
  - **Localization & Customization**: Built-in Chinese/English UI (i18n), cross-platform system font picker (CoreText / DirectWrite / `fc-list`), text scaling up to 150%, configurable show-window-on-start, searchable settings, and live process-tree memory readout in **About**.
  - **Native Quit Confirmation**: Optional confirmation prompt on main-window `Cmd+Q`, Dock, or Settings quit to avoid interrupting active tunnels; tray quick quit and OS logout/restart/shutdown always proceed immediately.
  - **Level-Filtered Logs**: Filter live logs by `ALL / DEBUG / INFO / WARN / ERROR` combined with keyword search, with synchronized copy output.

## Quick Start

### Download Prebuilt Releases

Prebuilt artifacts and SHA256 checksums are published automatically on [GitHub Releases](https://github.com/vvard3n/Vane/releases):

| Platform | Artifact |
| --- | --- |
| macOS Apple Silicon | `Vane-<tag>-darwin-arm64.dmg` |
| macOS Intel | `Vane-<tag>-darwin-amd64.dmg` |
| Windows x64 / ARM64 | `Vane-<tag>-windows-amd64.zip` / `Vane-<tag>-windows-arm64.zip` |
| Linux x64 (desktop) | `Vane-<tag>-linux-amd64.tar.gz` |
| Linux x64 / ARM64 (headless) | `Vane-<tag>-nogui-linux-amd64.tar.gz` / `Vane-<tag>-nogui-linux-arm64.tar.gz` |
| Checksums | `checksums.txt` |

> **macOS note:** Release builds are currently ad-hoc signed (`codesign --sign -`). If Gatekeeper blocks the first launch, run:
> ```bash
> xattr -cr /Applications/Vane.app
> ```

### Prerequisites (Building from Source)

- **Go 1.26+** (and **Xcode Command Line Tools** / `actool` on macOS if compiling `App.icon` into `Assets.car`).
- For **IKEv2** profiles, the gateway must support **NAT-T (ESP over UDP 4500)** — enabled by default on modern strongSwan and most enterprise gateways (required for rootless userspace mode).

### Build & Run from Source

```bash
# macOS: build and launch the signed .app bundle (Wails v3 single binary)
make app
open dist/Vane.app

# macOS: build a drag-to-Applications .dmg
make dmg

# Launch minimized to the menu bar / system tray
./build/bin/Vane --tray

# Headless Web UI (pure Go, CGO_ENABLED=0, no desktop environment needed)
make nogui
./build/bin/vane-nogui web --addr 127.0.0.1:10809
```

On macOS, you can also drag `dist/Vane.app` directly into `/Applications`.

### CLI Commands & Flags

| Command / Flag | Description |
| --- | --- |
| `app` / `gui` *(default)* | Launch the desktop app (respects the show-window-on-start setting). |
| `tray` | Start minimized to the menu bar / system tray. |
| `web` | Serve the browser-based Web UI and local JSON API. |
| `version` | Print the Vane version and exit. |
| `--config <path>` | Override the path to `config.json`. |
| `--addr <host:port>` | Listen address for `web` mode (default `127.0.0.1:10809`). |
| `--tray` | Start minimized to the tray when launching the desktop app. |
| `--connect` | Automatically connect the active VPN profile on startup. |

## Upstream Proxy Integration

Once connected, open the **Proxy Config** tab in Vane to copy ready-to-use snippets, or add Vane as an ordinary `socks5` node:

**INI-style proxy rules:**

```ini
[Proxy]
Corp-VPN = socks5, 127.0.0.1, 10808

[Rule]
DOMAIN-SUFFIX, corp.internal, Corp-VPN
IP-CIDR, 10.20.0.0/16, Corp-VPN, no-resolve
```

**YAML-style proxy rules:**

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

**Terminal / CLI tools:**

```bash
ALL_PROXY=socks5h://127.0.0.1:10808 curl https://git.corp.internal
```

> Using `socks5h://` lets Vane resolve internal hostnames through the VPN tunnel's DNS instead of your local DNS.

## Dual-NIC Split Routing (Wi-Fi + Ethernet)

Keep normal internet traffic on Wi-Fi while dedicating a wired interface to the corporate VPN tunnel:

1. In macOS **System Settings → Network → Set Service Order**, drag **Wi-Fi** above **Ethernet** so Wi-Fi holds the default route.
2. Open Vane → **Connections**, edit your profile, and set **Outbound Interface** to your Ethernet adapter (for example `Ethernet (en0)` or `USB LAN (en7)`).
3. Save and connect. Outer VPN UDP/TCP packets are pinned to that interface via `IP_BOUND_IF`.

## Configuration & Logs

Vane stores profiles, rules, and UI preferences in a single JSON file with `0600` permissions (written atomically):

- **macOS / Linux**: `${XDG_CONFIG_HOME:-~/.config}/vane/config.json` (automatically migrates existing configs from `~/Library/Application Support/Vane/config.json` on macOS)
- **Windows**: `${XDG_CONFIG_HOME:-~/.config}/vane/config.json` (automatically migrates from `%AppData%\Vane\config.json`)

Runtime logs are rotated at 5 MiB (`app.log` / `app.old.log`) and stored in:

- **macOS**: `~/Library/Logs/vane/app.log`
- **Windows**: `%LOCALAPPDATA%\vane\logs\app.log`
- **Linux**: `${XDG_STATE_HOME:-~/.local/state}/vane/app.log`

## Architecture & Development

- **Tunnel & proxy core**: `internal/tunnel` (multi-session manager), `internal/tunnel/{ikev2,anyconnect}` (protocol drivers), `internal/{proxy,rules,netif,config,api}`.
- **Platform integration**: `internal/{autostart,fonts,sysinfo,sysproxy}` (OS autostart, system font enumeration, process-tree memory & safe open helpers, lossless system proxy backends).
- **Desktop & Web UI**: `internal/gui/` (Wails v3 shell, lightweight mode lifecycle, native quit confirmation, and embedded zero-build HTML/CSS/JS frontend with i18n).
- **Design system**: [docs/design-system.md](docs/design-system.md) (inspired by the quiet-surface design system of [`yetone/magpie`](https://github.com/yetone/magpie)).
- **Contributor & agent guidelines**: [AGENTS.md](AGENTS.md).

```bash
gofmt -l .
go vet ./...
go test -race ./...
GOOS=linux go build -tags nogui -o /dev/null .
```

## Legal & Compliance Notice

- Vane is an open-source userspace client for standard enterprise VPN protocols (IKEv2/IPsec and Cisco AnyConnect CSTP), designed strictly for authorized access to corporate intranets and private development networks.
- Vane does not provide, bundle, sell, or recommend any VPN servers, proxy nodes, or network access services.
- Users must comply with all applicable local laws, regulations, and organizational security policies. Any unauthorized or unlawful use is strictly prohibited and is solely the responsibility of the user.

## Acknowledgments

- Visual design system and single-binary Wails v3 architecture inspired by [`yetone/magpie`](https://github.com/yetone/magpie).
- Userspace IPsec/IKEv2 powered by [`go-ipsec`](https://github.com/n0madic/go-ipsec) and [`gVisor`](https://github.com/google/gvisor).
