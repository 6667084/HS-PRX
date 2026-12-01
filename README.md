<div align="center">
  <img src="assets/icon.svg" alt="HS-PRX Logo" width="84" height="84" />
  <h1>HS-PRX</h1>
  <p><strong>macOS & Linux 原生 AnyTLS 代理网关与 Magpie 风格桌面应用 · 故障转移 · 自动恢复 · 智能分流 · DNS 防泄露</strong></p>
  <p>Minimal AnyTLS Proxy Gateway & Magpie-Inspired Native Desktop App for macOS and Linux — Ordered Failover, Auto-Recovery, Smart Routing & DNS Leak Protection</p>

  <p>
    <a href="https://github.com/6667084/HS-PRX/releases/latest"><img src="https://img.shields.io/github/v/release/6667084/HS-PRX?style=flat-square&color=18181b" alt="Latest Release" /></a>
    <a href="https://github.com/6667084/HS-PRX/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/6667084/HS-PRX/ci.yml?branch=main&style=flat-square" alt="CI Status" /></a>
    <img src="https://img.shields.io/badge/platform-macOS%20(M--Series%20arm64%20%7C%20Intel)%20%7C%20Linux-18181b?style=flat-square" alt="Platform" />
    <img src="https://img.shields.io/badge/Go%20deps-0%20third--party-16a34a?style=flat-square" alt="Zero Third-Party Go Deps" />
    <a href="LICENSE"><img src="https://img.shields.io/github/license/6667084/HS-PRX?style=flat-square&color=52525b" alt="MIT License" /></a>
  </p>

  <p>
    <a href="#中文"><strong>中文（默认）</strong></a> ·
    <a href="#english">English</a> ·
    <a href="https://github.com/6667084/HS-PRX/releases/latest">下载安装包 / Download</a> ·
    <a href="docs/user-guide.md">图文手册 / User Guide</a> ·
    <a href="docs/install.md">安装指南 / Install</a>
  </p>
</div>

---

<a id="中文"></a>

## 中文

**HS-PRX** 是一个基于 `sing-box` 内核的极简 **AnyTLS 代理网关与原生桌面应用**（零第三方 Go 依赖，单二进制同时驱动桌面端、Web UI、CLI 与系统守护服务）。

- **界面设计参考 [Magpie](https://usemagpie.ai/docs/start)**：极简浅色 / 深色自适应界面、居中分段导航、实时故障转移拓扑流图、分组列表与单色切换开关，砍掉多余标语和冗杂面板，让状态一眼看清。
- **路由能力借鉴 v2rayN 并取长补短**：吸收其高效的「绕过中国大陆 / 白名单 / 黑名单」三模式与 `domain:` / `full:` / `keyword:` / `regexp:` / CIDR 规则语法，同时不做传统繁琐界面，改为**未匹配流量默认走代理**、**内置分流加密 DoH 防 DNS 泄露**与 **`.srs` 二进制规则自动热更新**。

<p align="center">
  <img src="docs/images/01-ports-overview-zh.png" alt="HS-PRX Magpie 风格主界面与实时故障转移拓扑（浅色模式）" width="920" />
</p>
<p align="center">
  <img src="docs/images/08-ports-dark-zh.png" alt="HS-PRX Magpie 风格主界面与实时故障转移拓扑（深色模式）" width="920" />
</p>

---

### 下载系统安装包（推荐）

前往 **[GitHub Releases 最新版本](https://github.com/6667084/HS-PRX/releases/latest)** 直接下载原生系统安装包（所有安装包均**内置对应架构的 `sing-box` 内核与 3 套默认 `.srs` 路由规则集**，首次安装零前置下载、开箱即用，且附带 `SHA256SUMS.txt` 校验文件）：

> **Apple Silicon（M1 / M2 / M3 / M4 等 M 系列芯片）Mac 用户**：请直接单独安装 **`HS-PRX-1.3.0-macos-arm64.dmg`** —— 主程序与内置 `sing-box` 均为纯原生 `arm64` 单架构二进制，不含 x86_64 冗余切片、零 Rosetta 2、安装包体积减半，冷启动与常驻运行效率最高。

| 系统与硬件 | 推荐安装包 | 说明 |
|---|---|---|
| **macOS · Apple Silicon M 系列（首选 · 最高效率）** | **`HS-PRX-1.3.0-macos-arm64.dmg`** | M1 / M2 / M3 / M4+ 专属纯原生 `arm64` 磁盘映像，内置 `sing-box` 内核与规则集，拖入「应用程序」即用 |
| **macOS · Intel 芯片** | `HS-PRX-1.3.0-macos-amd64.dmg` | Intel `x86_64` 专属纯原生磁盘映像，内置 `sing-box` 内核与规则集，拖入「应用程序」即用 |
| **macOS · 通用版 / 一键含 CLI** | `HS-PRX-1.3.0-macos-universal.dmg` / `.pkg` | 跨架构分发用 Universal 包；`.pkg` 向导同步创建 `/usr/local/bin/hs-prx` 命令 |
| **Debian / Ubuntu 桌面版** | `hs-prx-desktop_1.3.0_amd64.deb` / `arm64.deb` | 原生 GTK3 + WebKitGTK 托盘窗口应用 + 内置 `sing-box`/规则 + 桌面图标 + CLI + systemd 服务 |
| **Debian / Ubuntu 服务器版** | `hs-prx_1.3.0_amd64.deb` / `arm64.deb` | 纯静态零图形依赖 + 内置 `sing-box`/规则 + systemd 服务，适合无头服务器 |
| **Fedora / RHEL / openSUSE 桌面版** | `hs-prx-desktop-1.3.0-1.x86_64.rpm` / `aarch64.rpm` | RPM 原生桌面安装包（含内置内核/规则、菜单快捷方式、图标与 systemd 服务） |
| **Fedora / RHEL / openSUSE 服务器版** | `hs-prx-1.3.0-1.x86_64.rpm` / `aarch64.rpm` | RPM 无头服务器与命令行安装包，含内置内核/规则，零图形库依赖 |

> 完整安装、macOS Gatekeeper 放行、校验与卸载步骤见 **[安装与卸载指南](docs/install.md)**。

#### 一键脚本安装（自动按芯片架构下载纯原生包）

```bash
curl -fsSL https://raw.githubusercontent.com/6667084/HS-PRX/main/scripts/install.sh | sh
```

> 在 M 系列 Mac 上，脚本会自动匹配并安装纯原生 `darwin-arm64` 应用包（非通用胖二进制），同时链接 `hs-prx` 命令行。

---

### 核心能力一览

| 模块 | 能力说明 |
|---|---|
| **Magpie 风格原生桌面端** | 极简浅色 / 深色自适应界面（macOS Cocoa/WKWebView、Linux GTK3/WebKitGTK）、实时故障转移拓扑流图、Inset Grouped 列表与单色开关；关闭窗口自动常驻托盘。 |
| **AnyTLS 协议接入** | 支持 `anytls://` 链接批量粘贴、Base64 / Clash YAML / 订阅 URL 导入及手动配置（SNI、ALPN、uTLS 指纹、不安全 TLS、会话复用参数）。 |
| **多端口独立代理与认证** | 开箱自带 `127.0.0.1:23333` 混合端口（同时支持 HTTP 与 SOCKS5），可任意新增多端口（`mixed` / `http` / `socks5`）、切换本机或 `0.0.0.0` 局域网监听、开启独立账号密码认证与一键启停。 |
| **故障转移 + 自动恢复 + 强弹窗** | 每个端口绑定有序节点队列（如 `#1 HK → #2 JP → #3 SG`）：主节点异常时毫秒级热切至下一节点、端口不中断；主节点恢复后自动切回；切换/恢复发系统通知，**全部节点故障时触发置顶强提醒弹窗**（无桌面自动降级为 Web 告警、日志与 Webhook）。 |
| **智能三模式分流（借鉴 v2rayN 取长补短）** | 保留 **绕过中国大陆（默认）**、**白名单**、**黑名单** 三模式与 `domain:`、`full:`、`keyword:`、`regexp:`、IP/CIDR 语法，改进为**未匹配规则一律默认走代理**、零冗杂配置面板与 `.srs` 二进制规则热更新。 |
| **DNS 防泄露** | 分流加密解析：非直连与未知域名强制经当前活跃代理池走加密 DoH（默认 `https://1.1.1.1/dns-query`），绝不泄露至本地 ISP DNS；自动劫持代理端口 DNS 请求，复制链接默认 `socks5h://`，未绑定节点端口默认 `reject`（Fail-Closed）。 |
| **开箱即用 + 代理自动更新** | 全平台安装包已内置对应架构 `sing-box` 内核与 3 套 `.srs` 路由规则集，首次安装无需先连 GitHub 即可直接启动；接入 AnyTLS 节点连通后，自动经本地代理通道检查并原子升级内核（SHA-256 校验）与规则集，两者均保留独立自动更新开关与周期，支持配置 GitHub 镜像前缀。 |
| **系统重启自动启动** | 内置 `hs-prx daemon install` 一键配置 macOS `launchd`（LaunchAgent / LaunchDaemon）与 Linux `systemd`（自动启用 `loginctl enable-linger` 或系统级 `--system`），重启即用、无端口冲突。 |
| **UX + DX + AX 一体** | 原生桌面托盘窗口（UX）、简洁 CLI 与原子配置（DX）、全命令 `--json` + 本地 REST/SSE API + `AGENTS.md`（AX）。 |

---

### 界面与功能预览

#### 1. 节点管理与批量导入
Magpie 风格分组节点列表：一眼查看各 AnyTLS 节点健康状态、延迟、TLS 参数与已绑定端口；支持批量粘贴 `anytls://` 链接、订阅 URL 或 Clash YAML 并一步绑定到默认 `23333` 端口：

<p align="center">
  <img src="docs/images/02-nodes-list-zh.png" alt="AnyTLS 节点列表与延迟检测" width="920" />
</p>
<p align="center">
  <img src="docs/images/03-import-modal-zh.png" alt="批量导入 AnyTLS 链接或订阅" width="920" />
</p>

#### 2. 实时故障转移拓扑与全节点故障强提醒
如下示意：顶部拓扑流图实时连接左侧端口与右侧有序节点栈 —— 活跃出口以实线黑框标注、故障节点以虚线红框标注；当 `23334` 端口下全部绑定节点故障时，顶部出现红色告警栏并同步弹出系统置顶强提醒对话框：

<p align="center">
  <img src="docs/images/04-failover-alert-zh.png" alt="实时故障转移拓扑与全部节点故障告警" width="920" />
</p>

#### 3. 智能分流路由（借鉴 v2rayN 路由能力，极简重构）
默认「绕过中国大陆」（`geosite-cn.srs` + `geoip-cn.srs` + `geosite-private.srs`），一键切换「白名单」或「黑名单」模式，未匹配流量始终默认走代理，自定义规则即时热重载：

<p align="center">
  <img src="docs/images/05-routing-rules-zh.png" alt="智能三模式分流路由配置" width="920" />
</p>

#### 4. 内核/规则独立自动更新、DNS 防泄露与开机自启
统一分组设置页，配合单色开关管理 `sing-box` 内核与规则集独立自动更新、健康探针阈值、系统通知与强弹窗、分流防泄露 DNS、重启自启守护状态及实时事件流：

<p align="center">
  <img src="docs/images/06-system-settings-zh.png" alt="系统设置、自动更新、DNS 防泄露与事件流" width="920" />
</p>

---

### 三分钟快速上手

#### 方式 A：图形界面（推荐日常桌面用户）

1. **安装并启动（开箱即用）**：
   - **macOS（M1/M2/M3/M4 等 M 系列芯片）**：下载 **`HS-PRX-1.3.0-macos-arm64.dmg`**，拖入「应用程序」以纯原生 `arm64` 最高效率运行（Intel Mac 下载 `amd64.dmg`）。
   - **Linux**：安装 `.deb` 或 `.rpm` 桌面包，从应用菜单启动 **HS-PRX**（或终端运行 `hs-prx`）。
   - 首次启动会自动加载内置的 `sing-box` 内核与默认 3 套 `.srs` 分流规则集，无需先翻墙下载。
2. **导入 AnyTLS 节点**：切到「节点」页 → 点击 **导入链接 / 订阅** → 粘贴一个或多个 `anytls://...` 链接 → 选择绑定到 `Default (:23333)` → 点击 **导入**。节点连通上线后，HS-PRX 会自动经代理通道检查并保持 `sing-box` 内核与规则集最新。
3. **使用代理**：切回「端口」页，点击 `HTTP` 或 `SOCKS5` 一键复制代理地址（默认 `http://127.0.0.1:23333` / `socks5h://127.0.0.1:23333`）填入浏览器、系统代理或终端即可。

#### 方式 B：命令行与服务器（CLI / Headless）

```bash
# 1. 导入 3 个 AnyTLS 节点并按优先级绑定到默认 23333 端口（安装包已自带 sing-box 内核与 .srs 规则，且默认开启自动更新）
hs-prx node import "anytls://pass@hk-01.example.com:443/?sni=hk-01.example.com#HK-01" --bind ep-default
hs-prx node import "anytls://pass@jp-02.example.com:443/?sni=jp-02.example.com#JP-02" --bind ep-default
hs-prx node import "anytls://pass@sg-03.example.com:443/?sni=sg-03.example.com#SG-03" --bind ep-default

# 2. 可选：开放局域网端口并开启账号密码认证
hs-prx port set ep-default --listen 0.0.0.0 --port 23333 --auth-user team --auth-pass strongpass

# 3. 安装开机自启服务（系统重启后自动恢复运行；节点上线后自动经代理检查更新内核与规则）
hs-prx daemon install                  # macOS LaunchAgent / Linux systemd --user (自动开启 linger)
# sudo hs-prx daemon install --system  # 无头 Linux / macOS 无人值守开机即起

# 4. 验证代理与查看结构化状态（如需手动立即更新可执行 hs-prx update core / hs-prx update rules）
curl -x http://127.0.0.1:23333 https://api.ipify.org
curl -x socks5h://127.0.0.1:23333 https://api.ipify.org
hs-prx status --json
```

#### 终端与常用工具代理配置示例

```bash
# macOS / Linux Shell（推荐使用 socks5h:// 确保域名在 HS-PRX 侧加密解析，防止本地 DNS 泄露）
export http_proxy="http://127.0.0.1:23333"
export https_proxy="http://127.0.0.1:23333"
export ALL_PROXY="socks5h://127.0.0.1:23333"
export NO_PROXY="localhost,127.0.0.1,::1,10.0.0.0/8,192.168.0.0/16"

# 若开启了局域网认证（例如 23334 端口）
export ALL_PROXY="socks5h://team:strongpass@192.168.1.10:23334"
```

---

### 完整文档导航（中英双语）

| 文档 | 内容说明 |
|---|---|
| **[安装与卸载指南 / Installation Guide](docs/install.md)** | macOS M 系列 `arm64.dmg` / Intel `amd64.dmg` / `.pkg`、Linux `.deb`/`.rpm`/无头部署、Gatekeeper 放行、SHA-256 校验与从源码打包 |
| **[图文使用手册 / Illustrated User Guide](docs/user-guide.md)** | 含浅色/深色全套截图的从零上手教程：节点导入、实时故障转移拓扑、多端口认证、智能分流、客户端配置与常见排错 |
| **[架构、故障转移与 DNS 防泄露 / Architecture & Failover](docs/architecture.md)** | 内部架构、认证探针与状态机原理、三模式路由表与 DNS 防泄露机制 |
| **[CLI、REST API 与智能体指南 / CLI, API & Agent Guide](docs/cli-api.md)** | 全量 CLI 命令速查、本地 HTTP REST / SSE 接口表与退出码约定 |
| **[桌面应用、开机自启与自动更新 / Desktop, Daemon & Updates](docs/desktop.md)** | macOS 托盘与 `launchd`、Linux GTK3 与 `systemd`、配置文件路径与镜像加速 |
| **[AI 智能体协作规范 / AGENTS.md](AGENTS.md)** | 面向 AI Agent 的确定性 `--json` 接口与安全约束 |

---

<a id="english"></a>

## English

**HS-PRX** is a minimal, zero-third-party-Go-dependency **AnyTLS proxy gateway and native desktop app** for macOS and Linux, powered by `sing-box`.

- **Magpie-inspired UI**: Clean Light & Dark native interface inspired by [Magpie](https://usemagpie.ai/docs/start) — centered pill navigation, live failover topology flow diagram, inset grouped lists, and monochrome toggle switches with zero marketing clutter.
- **Pragmatic smart routing (taking the best of v2rayN's routing model, without v2rayN's UI bloat)**: Supports **Bypass China (default)**, **Whitelist**, and **Blacklist** modes with familiar `domain:` / `full:` / `keyword:` / `regexp:` / CIDR rules, enhanced with unmatched-always-proxied semantics, built-in split encrypted DoH DNS leak protection, and automatic `.srs` binary rule-set updates.

<p align="center">
  <img src="docs/images/07-ports-overview-en.png" alt="HS-PRX Magpie-Inspired Live Failover Topology & Endpoints (English UI)" width="920" />
</p>

### Download Native System Installers

Download ready-to-install packages from **[GitHub Releases (Latest)](https://github.com/6667084/HS-PRX/releases/latest)** (every installer **bundles the native `sing-box` core and 3 default `.srs` routing rule-sets** for zero-download first launch, and all assets are verified via `SHA256SUMS.txt`):

> **Apple Silicon (M1 / M2 / M3 / M4+) Macs**: Install **`HS-PRX-1.3.0-macos-arm64.dmg`** directly for peak efficiency — both `hs-prx` and the bundled `sing-box` core are pure single-arch `arm64` binaries with half the footprint, zero x86_64 slice overhead, and zero Rosetta 2.

| Platform & CPU | Recommended Package | Details |
|---|---|---|
| **macOS · Apple Silicon M-Series (Best Efficiency)** | **`HS-PRX-1.3.0-macos-arm64.dmg`** | Pure native `arm64` `.app` + bundled `sing-box` & `.srs` rules for M1–M4+ Macs — drag to `/Applications` |
| **macOS · Intel (x86_64)** | `HS-PRX-1.3.0-macos-amd64.dmg` | Pure native Intel `.app` + bundled `sing-box` & `.srs` rules — drag to `/Applications` |
| **macOS · Universal / App + CLI `.pkg`** | `HS-PRX-1.3.0-macos-universal.dmg` / `.pkg` | Multi-arch universal image or `.pkg` installer (with bundled core/rules) that also symlinks `/usr/local/bin/hs-prx` |
| **Debian / Ubuntu Desktop** | `hs-prx-desktop_1.3.0_amd64.deb` / `arm64.deb` | Native GTK3 + WebKitGTK tray app + bundled `sing-box`/rules + desktop icon + CLI + systemd units |
| **Debian / Ubuntu Server** | `hs-prx_1.3.0_amd64.deb` / `arm64.deb` | Zero-GUI-dependency static binary + bundled `sing-box`/rules + systemd units for headless servers |
| **Fedora / RHEL / openSUSE Desktop** | `hs-prx-desktop-1.3.0-1.x86_64.rpm` / `aarch64.rpm` | Native RPM desktop package with bundled core/rules, app launcher, icon & systemd units |
| **Fedora / RHEL / openSUSE Server** | `hs-prx-1.3.0-1.x86_64.rpm` / `aarch64.rpm` | Static headless RPM package with bundled core/rules and zero GUI dependencies |

Or install via one-line shell script (automatically downloads pure native `arm64` on M-series Macs):

```bash
curl -fsSL https://raw.githubusercontent.com/6667084/HS-PRX/main/scripts/install.sh | sh
```

### Highlights

- **Magpie-Inspired Native UI**: Light & Dark theme support, live failover topology flow diagram, inset grouped endpoint & node lists, and crisp monochrome macOS pill switches.
- **AnyTLS Upstream Support**: Batch `anytls://` URI import, Base64/Clash YAML/subscription fetching, and manual TLS configuration (SNI, ALPN, uTLS fingerprint, insecure toggle, idle session tuning).
- **Multi-Port Proxy & Auth**: Default `127.0.0.1:23333` mixed port (HTTP + SOCKS5), plus unlimited custom `mixed` / `http` / `socks5` endpoints on loopback or LAN (`0.0.0.0`) with optional username/password authentication and one-click enable switches.
- **Ordered Failover, Auto-Recovery & Alerts**: Each port binds an ordered queue (`#1 → #2 → #3`). Real end-to-end probes hot-switch via `sing-box` selector API without dropping listeners, auto-recover when higher-priority nodes return, send desktop notifications on switch/recovery, and trigger a prominent modal popup when all nodes on a port fail (gracefully degrading to Web banner, logs, SSE & Webhook on headless servers).
- **Smart 3-Mode Routing**: Drawing selectively from practical routing modes (`bypass_cn` default, `whitelist`, `blacklist`) and concise rule prefixes while eliminating bloated UIs — unmatched traffic always routes through the endpoint's proxy pool.
- **Built-In DNS Leak Protection**: Split encrypted DoH (`https://1.1.1.1/dns-query` detoured through each endpoint's active proxy pool) for all non-direct/unknown domains, raw DNS hijacking on proxy ports, `socks5h://` clipboard URLs, and fail-closed `reject` fallback.
- **Out-of-the-Box Core + Proxy-Aware Auto-Updates**: Official installers bundle the matching-arch `sing-box` binary and 3 `.srs` rule-sets so first launch works immediately without prior GitHub access. Once an AnyTLS node comes online, HS-PRX automatically checks and upgrades both `sing-box` (SHA-256 verified) and `.srs` rule-sets through the active proxy with independent auto-update controls.
- **Reboot Auto-Start**: Built-in `hs-prx daemon install` (`launchd` on macOS, `systemd --user` with `loginctl enable-linger` or `--system` on Linux).
- **UX + DX + AX**: Native desktop tray window, `--json` CLI, local REST + SSE API (`127.0.0.1:23330`), and `AGENTS.md`.

### Quick CLI Example

```bash
# Official installers already bundle sing-box & .srs rules with auto-updates enabled:
hs-prx node import "anytls://pass@hk-01.example.com:443/?sni=hk-01.example.com#HK-01" --bind ep-default
hs-prx node import "anytls://pass@jp-02.example.com:443/?sni=jp-02.example.com#JP-02" --bind ep-default
hs-prx daemon install
curl -x socks5h://127.0.0.1:23333 https://api.ipify.org
hs-prx status --json
```

### Build Native Installers From Source

```bash
make test                         # Run full test suite with -race
make package-macos-arm64          # Fast Apple Silicon native arm64 .dmg build
make package-macos                # Build all macOS .dmg (arm64/amd64/universal) & .pkg
make package-linux-headless       # Build Linux headless .deb & .rpm (requires nfpm)
make package-linux                # On Linux with GTK3/WebKitGTK headers + nfpm
```

### Documentation (Bilingual ZH / EN)

- [Installation & Uninstall Guide](docs/install.md)
- [Illustrated User Guide (with Screenshots)](docs/user-guide.md)
- [Architecture, Failover & DNS Leak Protection](docs/architecture.md)
- [CLI, REST API & Agent Guide](docs/cli-api.md)
- [Desktop App, Auto-Start & Auto-Updates](docs/desktop.md)
- [AI Agent Guide (AGENTS.md)](AGENTS.md)
