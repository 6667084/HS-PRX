# HS-PRX

[中文](#中文) | [English](#english)

---

<a id="中文"></a>

## 中文

**HS-PRX** 是一个面向 macOS 与 Linux 的 AnyTLS 代理网关与桌面应用。接入 AnyTLS 节点后，在本地或局域网提供 HTTP / SOCKS5（含混合端口）代理服务，内置按优先级排序的节点故障转移、自动恢复、系统弹窗提醒、v2rayN 风格分流路由，以及内核与规则的独立自动更新。

设计遵循极简原则：无标语、无冗余提示、一套引擎同时服务桌面应用（UX）、命令行与配置（DX）及结构化 JSON 接口（AX）。

### 核心能力

- **AnyTLS 接入**：支持 `anytls://` 链接批量导入、订阅拉取与手动配置（SNI、ALPN、uTLS 指纹、不安全 TLS 开关、空闲会话参数）。
- **多端口代理与认证**：默认提供 `23333` 混合端口（HTTP + SOCKS5），支持任意新增/编辑自定义端口，独立配置协议（`mixed` / `http` / `socks5`）、监听地址（`127.0.0.1` 或 `0.0.0.0` 局域网）与可选账号密码认证。
- **高可用故障转移与自动恢复**：每个端口绑定有序 AnyTLS 节点队列（如 `N1 → N2 → N3`），独立探针持续检测真实代理连通性：
  1. **无缝故障转移**：当前节点连续失败达到阈值，热切至下一可用节点，代理端口不中断。
  2. **自动恢复**：更高优先级节点连续检测恢复后自动切回。
  3. **分级弹窗提醒**：切换与恢复发系统通知；端口下全部节点故障时触发置顶强弹窗提醒（无桌面环境自动降级为 Web 告警、日志与可选 Webhook）。
- **v2rayN 风格路由**：支持 **绕过中国大陆（默认）**、**白名单**、**黑名单** 三模式切换，且**未匹配规则默认代理**；支持 `domain:`、`full:`、`keyword:`、`regexp:` 与 IP/CIDR 自定义规则。
- **内核与规则独立自动更新**：`sing-box` 内核与 `.srs` 规则集（`geosite-cn`、`geoip-cn`、`geosite-private`）拥有各自独立的自动更新开关、周期与手动触发入口。
- **桌面应用 + CLI + API**：
  - **macOS**：原生菜单栏托盘 + WKWebView 独立窗口（`HS-PRX.app`）+ 原生 `NSAlert` / 系统通知 + `launchd` 服务。
  - **Linux**：GTK3 / WebKitGTK 桌面窗口与托盘 + 无头服务器零依赖静态构建 + `systemd --user` 服务。
  - **CLI 与 API**：全部命令支持 `--json`，开放本地 REST 与 SSE 事件流。

### 快速开始

#### 一键安装（macOS / Linux）

```bash
curl -fsSL https://raw.githubusercontent.com/6667084/HS-PRX/main/scripts/install.sh | sh
```

#### 从源码构建

```bash
# 构建 CLI 与后台服务
make build

# macOS 构建原生桌面应用 HS-PRX.app（菜单栏托盘 + 窗口）
make app-macos

# Linux 构建桌面版（需要 gtk+-3.0 与 webkit2gtk-4.1）或无头服务器静态版
make build-linux-desktop
make build-linux-headless
```

#### 常用命令

```bash
# 启动桌面托盘窗口应用（无图形环境自动回落为后台服务 + Web UI）
hs-prx

# 启动后台服务与内嵌 Web UI（默认 http://127.0.0.1:23330）
hs-prx serve

# 批量导入 AnyTLS 节点并绑定到默认 23333 端口
hs-prx node import "anytls://pass@hk1.example.com:443/?sni=hk1.example.com#HK-01"
hs-prx node import "anytls://pass@jp1.example.com:443/?sni=jp1.example.com#JP-02"
hs-prx node import "anytls://pass@sg1.example.com:443/?sni=sg1.example.com#SG-03"
hs-prx port bind ep-default --all

# 修改端口为局域网监听并启用认证
hs-prx port set ep-default --listen 0.0.0.0 --port 23333 --auth-user user --auth-pass secret

# 查看实时状态（支持 --json 供脚本与智能体使用）
hs-prx status --json

# 切换路由模式
hs-prx routing mode bypass_cn   # 绕过中国大陆（默认）
hs-prx routing mode whitelist   # 白名单
hs-prx routing mode blacklist   # 黑名单

# 独立开关并触发内核与规则更新
hs-prx update status
hs-prx update core --auto on
hs-prx update rules --auto on
hs-prx update core
hs-prx update rules

# 安装系统守护服务（macOS launchd / Linux systemd --user）
hs-prx daemon install
```

### 文档索引（中英双语）

- [架构与故障转移设计 / Architecture & Failover](docs/architecture.md)
- [CLI、REST API 与智能体指南 / CLI, API & Agent Guide](docs/cli-api.md)
- [桌面应用、守护服务与自动更新 / Desktop, Daemon & Updates](docs/desktop.md)
- [AI 智能体操作手册 / AGENTS.md](AGENTS.md)

---

<a id="english"></a>

## English

**HS-PRX** is a minimal AnyTLS proxy gateway and desktop application for macOS and Linux. It connects to AnyTLS upstream nodes and exposes local or LAN HTTP / SOCKS5 (and mixed) proxy endpoints with custom ports, optional authentication, ordered failover, automatic recovery, desktop alerts, v2rayN-style routing, and independent auto-updates for both the `sing-box` core and routing rule-sets.

Designed around simplicity — no slogans, no hint text, no secondary labels. One engine powers the native desktop tray app (UX), CLI & atomic config (DX), and structured JSON/SSE APIs (AX).

### Key Features

- **AnyTLS Upstream Support**: Batch `anytls://` URI import, subscription fetching, and manual configuration (SNI, ALPN, uTLS fingerprint, insecure TLS, idle session tuning).
- **Multi-Port Proxy & Auth**: Ships with a default `23333` mixed port (HTTP + SOCKS5). Add or edit custom `mixed` / `http` / `socks5` endpoints with local (`127.0.0.1`) or LAN (`0.0.0.0`) listen addresses and optional username/password authentication.
- **Ordered Failover & Auto-Recovery**: Each endpoint binds an ordered AnyTLS node queue (e.g. `N1 → N2 → N3`) monitored by real end-to-end proxy probes:
  1. **Seamless Failover**: Hot-switches to the next healthy node via `sing-box` selector API without dropping listener ports.
  2. **Auto-Recovery**: Automatically switches back when a higher-priority node passes consecutive health checks.
  3. **Tiered Alerts**: Desktop notification on failover/recovery; prominent modal alert popup when all nodes bound to an endpoint fail (gracefully degrades to Web UI banner, logs, and optional Webhook on headless Linux).
- **v2rayN-Style Routing**: Three switchable modes — **Bypass China (default)**, **Whitelist**, and **Blacklist** — all defaulting unmatched traffic to proxy, with v2rayN rule syntax (`domain:`, `full:`, `keyword:`, `regexp:`, IP/CIDR).
- **Independent Core & Rules Auto-Update**: Separate auto-update toggles, schedules, and manual triggers for the `sing-box` binary and `.srs` binary rule-sets.
- **Desktop App + CLI + API**: Native macOS menu bar tray + WKWebView window (`HS-PRX.app`), Linux GTK3/WebKitGTK desktop app + static headless server build, `launchd`/`systemd` daemon management, and `--json` CLI + REST/SSE APIs.

### Quick Start

```bash
# Install prebuilt binary / app (macOS & Linux)
curl -fsSL https://raw.githubusercontent.com/6667084/HS-PRX/main/scripts/install.sh | sh

# Or build from source
make build
make app-macos          # macOS native tray + window .app
```

### Documentation (Bilingual)

- [Architecture & Failover](docs/architecture.md)
- [CLI, REST API & Agent Guide](docs/cli-api.md)
- [Desktop, Daemon & Updates](docs/desktop.md)
- [AGENTS.md](AGENTS.md)
