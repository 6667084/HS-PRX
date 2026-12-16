<div align="center">
  <img src="assets/icon.svg" alt="HS-PRX 图标" width="84" height="84" />
  <h1>HS-PRX</h1>
  <p><strong>macOS & Linux 原生 AnyTLS 代理网关与 Magpie 风格菜单栏应用 · 故障转移 · 用量热力图统计 · 三维节点测速 · 智能分流 · DNS 防泄露</strong></p>

  <p>
    <a href="https://github.com/6667084/HS-PRX/releases/latest"><img src="https://img.shields.io/github/v/release/6667084/HS-PRX?style=flat-square&color=18181b" alt="最新版本" /></a>
    <a href="https://github.com/6667084/HS-PRX/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/6667084/HS-PRX/ci.yml?branch=main&style=flat-square" alt="构建状态" /></a>
    <img src="https://img.shields.io/badge/支持平台-macOS%20(M系列%20arm64%20%7C%20Intel)%20%7C%20Linux-18181b?style=flat-square" alt="支持平台" />
    <img src="https://img.shields.io/badge/Go%20第三方依赖-0-16a34a?style=flat-square" alt="零第三方依赖" />
    <a href="LICENSE"><img src="https://img.shields.io/github/license/6667084/HS-PRX?style=flat-square&color=52525b" alt="MIT 许可协议" /></a>
  </p>

  <p>
    <a href="https://github.com/6667084/HS-PRX/releases/latest"><strong>下载安装包</strong></a> ·
    <a href="docs/install.md">安装与卸载指南</a> ·
    <a href="docs/server.md">服务器部署指南</a> ·
    <a href="docs/user-guide.md">图文使用手册</a> ·
    <a href="docs/architecture.md">架构与防泄露原理</a> ·
    <a href="docs/cli-api.md">命令行与接口文档</a>
  </p>
</div>

---

## 选择你的安装方式

Linux 与 macOS 都有三种体验方式，按使用场景选一种即可：

| 方式 | 适合谁 | 怎么装 | 文档 |
|---|---|---|---|
| **桌面版** | 个人电脑，要菜单栏 / 托盘图形界面 | macOS：`.dmg` / `.pkg`；Linux：`hs-prx-desktop` 的 `.deb` / `.rpm` | [安装与卸载指南](docs/install.md)、[桌面应用说明](docs/desktop.md) |
| **纯终端** | 云服务器、软路由、无图形界面的机器 | Debian / Ubuntu / RHEL 系的 `hs-prx` `.deb` / `.rpm`（装完 `sudo systemctl enable --now hs-prx`），或一键脚本 `scripts/install.sh` | [服务器部署指南](docs/server.md)、[安装与卸载指南](docs/install.md) |
| **Docker 容器** | 已用 Docker 管理服务、要最小权限与易迁移 | 官方镜像 `ghcr.io/6667084/hs-prx:<版本>` + `compose.yml`（Linux 服务器默认 host 网络）；macOS Docker Desktop / OrbStack 或需网络隔离时用 `compose.bridge.yml` | [服务器部署指南](docs/server.md) |

> 服务器用户请直接阅读 **[服务器部署指南](docs/server.md)**：三种装法对比、Nginx / Caddy / 1Panel 反向代理、SSH 隧道、`hs-prx doctor` 自检、备份迁移与 1.10.x 升级注意事项。

---

## 产品简介

**HS-PRX** 是一款基于 `sing-box` 内核的极简 **AnyTLS 代理网关与原生菜单栏桌面应用**（零第三方 Go 依赖，单二进制同时驱动桌面端、内嵌 Web 界面、命令行与系统开机自启服务）：

- **Magpie 风格紧凑顶部菜单栏交互**：macOS 默认常驻顶部菜单栏并隐藏程序坞（Dock）图标，点击图标下拉展开精简卡片（右上角提供 **刷新 / 新窗口打开 / 设置** 三按钮）；支持 **3 枚图标分段按钮一键直选分流模式**（绕过大陆 / 白名单 / 黑名单）；多代理端口默认折叠显示当前出口国旗与真实延迟，点击丝滑展开或收起节点列表。
- **动态流量拓扑、分组自动路由与全页面拖拽排序**：首个「状态」界面默认仅展示清晰直观的**真实代理延迟**，并以**实时流动虚线与光点动效**直观呈现当前代理端口经哪条链路、从哪个节点出海（只显示正在使用的端口与线路，分组自动展开到实际在用的节点；没有流量时停止动画、保留最近使用的线路）；每个代理端口支持**指定具体节点队列**或**直接指定节点分组**（按分组内排序自动路由与故障转移）；支持在状态页、端口编辑弹窗与节点页**上下拖动调整端口、分组与组内/跨组节点顺序**。
- **节点出口 IP 自动识别国旗 + 手动搜索选择国家代码**：自动通过节点代理出口 IP（离线时回退节点服务器 IP）识别国家/地区并展示国旗表情（如 🇺🇸 🇯🇵 🇭🇰 🇸🇬 🇩🇪），持久化本地缓存；当部分节点无法获取国家信息（或需手动归属地区）时，**点击国旗/地球图标即可搜索并选择 250 个 ISO 国家/地区代码**，亦可一键恢复自动识别。
- **节点分组管理与跨组拖拽归类**：在「节点」页可按地区或用途新建分组（如 `US`、`香港`），支持按国家一键批量勾选归类、拖拽调整分组顺序以及在分组内与跨分组间自由拖动节点；删除分组自动移回未分组并无缝迁移已绑定端口，零断流。
- **可选 Web 管理界面开关与按运行能力自适应**：macOS 桌面端默认关闭外部浏览器 Web 管理界面（桌面应用与命令行经本机隔离密钥正常运行），需浏览器访问时可在「设置 → Web 管理界面」一键开启或执行 `hs-prx web on`；开启后**默认只监听本机 `127.0.0.1`**，远程访问推荐 SSH 隧道或声明域名后走 HTTPS 反向代理；外部 Web 管理界面支持**可修改的账号密码身份验证**（密码以 PBKDF2-SHA256 哈希存储、最短 8 位、失败自动锁定），并按服务端实际能力自动隐藏桌面窗口、系统通知权限与不可用的开机自启项。
- **流量统计与近一年用量热力图**：实时采集代理流量、上传/下载速率曲线（近 2 分钟）、近 24 小时柱状分布、代理/直连占比、节点与端口累计排行，以及持久化 **52 周用量热力图**（自动排除内部探针与测速流量）。
- **节点三维独立 / 逐一测速**：在「节点」页可分别点击单项指标或自动逐一按序测试 **真实延迟**、**TCP Ping 延迟** 与 **真实下载速度**（顺序测速不互相抢占带宽）。
- **纯终端 / 无头 Linux / Docker 开箱即用**：deb / rpm 装完 `sudo systemctl enable --now hs-prx` 即可运行（系统服务固定使用 `/etc/hs-prx` 与 `/var/lib/hs-prx`，带 systemd 安全加固）；一键安装脚本自动识别发行版并补齐依赖，**不再静默修改防火墙**，只询问或打印所需命令；也提供官方容器镜像与 `compose.yml`；`hs-prx doctor` 一次完成服务、端口、Web、节点与出口的自检。
- **应用本体 + 内核 + 规则三位一体一键升级**：支持在「设置 → HS-PRX 应用程序」中一键检测、经代理通道下载、SHA-256 校验、原地原子替换并自动重启（自动保留全部本地配置；deb / rpm 安装请在终端执行 `sudo hs-prx update app`，容器请更换镜像）；全平台安装包均已**内置对应架构的内核与 3 套默认 `.srs` 路由规则集**，开箱即用。
- **多厂商加密 DNS 高可用与高速解析**：内置 Cloudflare / Google / Quad9 / AdGuard 4 家纯 IP DoH 候选池（免引导解析、支持 `https://` / `h3://` / `tls://`），支持经当前代理通道实测各家解析延迟与一键优选最快厂商；主厂商故障自动切换备选，并默认启用 RFC 8767 乐观缓存（8192 条，命中 0ms 瞬回）。
- **macOS / Linux 原生系统通知与权限引导**：macOS 接入原生 `UserNotifications.framework`，首次启动自动请求系统通知授权、支持前台横幅与高优先级强提醒；Linux 接入 Freedesktop 原生通知中心。
- **一键原生弹窗授权开机自启**：在设置页点击「开机后台自启」自动弹出系统管理员授权窗口（macOS 触控 ID / 密码、Linux Polkit），同意后自动完成系统级自启配置，无需在终端手敲命令。
- **智能分流（借鉴 v2rayN 路由理念并取长补短）**：保留高效实用的「绕过中国大陆 / 白名单 / 黑名单」三模式与 `domain:` / `full:` / `keyword:` / `regexp:` / IP CIDR 语法，摒弃繁杂界面，默认**未匹配流量全部走代理**并内置分流加密 DoH 防 DNS 泄露。

<p align="center">
  <img src="docs/images/09-menubar-popover-zh.png" alt="HS-PRX 顶部状态栏弹出面板（右上角刷新、新窗口打开、设置三按钮）" width="420" />
</p>
<p align="center">
  <img src="docs/images/01-ports-overview-zh.png" alt="HS-PRX 极简主界面与实时故障转移拓扑（浅色模式，默认仅显示真实延迟）" width="920" />
</p>
<p align="center">
  <img src="docs/images/07-stats-heatmap-zh.png" alt="HS-PRX 流量统计与近一年用量热力图" width="920" />
</p>
<p align="center">
  <img src="docs/images/08-ports-dark-zh.png" alt="HS-PRX 极简主界面与实时故障转移拓扑（深色模式）" width="920" />
</p>

---

## 下载系统安装包（推荐）

前往 **[GitHub Releases 最新版本](https://github.com/6667084/HS-PRX/releases/latest)** 下载对应系统的原生安装包（所有安装包均附带 `SHA256SUMS.txt` 校验文件，并内置内核与默认规则集）：

> **Apple Silicon（M1 / M2 / M3 / M4 等 M 系列芯片）Mac 用户**：请直接单独安装 **`HS-PRX-1.16.0-macos-arm64.dmg`** —— 主程序与内置内核均为纯原生 `arm64` 单架构二进制，不含 x86_64 冗余切片、零 Rosetta 2、体积减半，冷启动与常驻运行效率最高。

| 系统与硬件 | 推荐安装包 | 说明 |
|---|---|---|
| **Windows · 个人桌面版（推荐 · 免管理员）** | **`HS-PRX-1.16.0-windows-amd64-setup.exe`** / `arm64-setup.exe` | 原生 Win32 + WebView2 桌面端，内置内核与规则、托盘与任务栏状态卡、支持系统代理自动接管（免 UAC） |
| **Windows · 机器级 / 系统服务版（支持 Wintun TUN）** | `HS-PRX-1.16.0-windows-amd64-machine-setup.exe` / `arm64` | 安装至 `Program Files`，支持注册 Windows 系统服务与 Wintun TUN 虚拟网卡模式 |
| **Windows · 便携版 / 无头 CLI 版** | `hs-prx-1.16.0-windows-amd64.zip` / `-headless.zip` | 免安装解压即用（同时提供 `arm64`）；无头版零图形依赖 |
| **macOS · Apple Silicon M 系列（首选 · 最高效率）** | **`HS-PRX-1.16.0-macos-arm64.dmg`** | M1 / M2 / M3 / M4+ 专属纯原生 `arm64` 磁盘映像，内置内核与规则集，拖入「应用程序」即用 |
| **macOS · Intel 芯片** | `HS-PRX-1.16.0-macos-amd64.dmg` | Intel `x86_64` 专属纯原生磁盘映像，内置内核与规则集，拖入「应用程序」即用 |
| **macOS · 通用版 / 一键含命令行** | `HS-PRX-1.16.0-macos-universal.dmg` / `.pkg` | 跨架构分发用通用包；`.pkg` 向导同步创建 `/usr/local/bin/hs-prx` 命令 |
| **Debian / Ubuntu 桌面版** | `hs-prx-desktop_1.16.0_amd64.deb` / `arm64.deb` | 原生 GTK3 + WebKitGTK 托盘窗口应用 + 内置内核与规则 + 桌面图标 + 命令行 + systemd 服务 |
| **Debian / Ubuntu 服务器版** | `hs-prx_1.16.0_amd64.deb` / `arm64.deb` | 纯静态零图形依赖 + 内置内核与规则 + systemd 服务，适合云服务器与无头环境 |
| **Fedora / RHEL / openSUSE 桌面版** | `hs-prx-desktop-1.16.0-1.x86_64.rpm` / `aarch64.rpm` | RPM 原生桌面安装包（含内置内核与规则、应用菜单入口、图标与 systemd 服务） |
| **Fedora / RHEL / openSUSE 服务器版** | `hs-prx-1.16.0-1.x86_64.rpm` / `aarch64.rpm` | RPM 无头服务器与命令行安装包，含内置内核与规则，零图形库依赖 |

> 详细安装步骤、旧版本升级方式、macOS 首次放行说明、校验与卸载方法请参阅 **[安装与卸载指南](docs/install.md)**。

### 一键安装或从旧版本原地升级（自动按芯片架构下载纯原生包）

- **macOS / Linux**：
  ```bash
  curl -fsSL https://raw.githubusercontent.com/6667084/HS-PRX/main/scripts/install.sh | sh
  ```
- **Windows（PowerShell，默认免管理员安装个人桌面版）**：
  ```powershell
  irm https://raw.githubusercontent.com/6667084/HS-PRX/main/scripts/install.ps1 | iex
  ```

> 在 M 系列芯片 Mac 上，脚本会自动下载纯原生 `darwin-arm64` 应用包并做 SHA-256 校验；如本机正在运行旧版 `HS-PRX.app`，会自动安全停止、原地替换为最新版并重新启动，**所有节点、端口与分流配置 100% 保留**。`v1.5.0` 及以上版本可直接在软件 **设置 → HS-PRX 应用程序 → 一键升级** 完成。

---

## 核心能力一览

| 模块 | 能力说明 |
|---|---|
| **Magpie 风格菜单栏吸附与状态栏控制** | 默认隐藏程序坞图标、常驻顶部菜单栏，左键点击图标直接下拉展开完整界面，右键弹出快捷菜单；支持一键弹出为独立窗口，也支持按需隐藏程序坞、顶部菜单栏图标或界面顶栏状态信息（含防失联保护）。 |
| **AnyTLS 协议全面接入与离线矢量地区图标** | 支持 `anytls://` 链接批量粘贴、Base64 / Clash YAML / 在线订阅地址导入、节点分组与手动/自动 GeoIP 归属地识别；前端内置离线矢量 SVG 旗帜图标，在国行 macOS（含中国台湾 `TW` 节点）、Linux 与 Windows 浏览器中均稳定清晰显示，无缺失空白。 |
| **真实延迟 + TCP Ping 双测速** | 并发实测每个节点的端到端**真实代理延迟**（经 AnyTLS 节点请求探测地址）与直连服务器的 **TCP Ping 握手延迟**，快速区分链路问题与认证/TLS 问题。 |
| **多端口独立代理与认证** | 开箱自带 `127.0.0.1:23333` 混合端口（同时支持 HTTP 与 SOCKS5），可任意新增多端口（混合 / HTTP / SOCKS5）、切换本机或局域网监听（监听 `0.0.0.0` 时请务必同时开启账号密码认证：保存时不会拦截，`hs-prx doctor` 会报错提示）、开启账号密码认证与行内一键启停。 |
| **故障转移 + 自动恢复 + 断网防误报强提醒** | 每个端口绑定有序节点队列（如 `#1 香港 → #2 日本 → #3 新加坡`）：主节点异常时毫秒级热切至下一节点、端口不中断；高优先级节点恢复后自动切回；支持本机路由 / 直连公网连通性核验与 macOS 休眠唤醒 / `NWPathMonitor` 感知，**本机断网、关闭 Wi-Fi 或合盖休眠唤醒期间绝不误报为节点故障**，仅在排除本机断网后的真实全节点故障时弹出系统置顶强提醒弹窗（无桌面自动降级为界面告警、日志与 Webhook）。 |
| **智能三模式分流** | 支持 **绕过中国大陆（默认）**、**白名单**、**黑名单** 三种模式与 `domain:`、`full:`、`keyword:`、`regexp:`、IP/CIDR 规则；所有模式下未匹配流量一律默认走代理。 |
| **全链路多厂商加密 DNS 防泄露与提速** | 内置 Cloudflare (`1.1.1.1`) / Google (`8.8.8.8`) / Quad9 (`9.9.9.9`) / AdGuard (`94.140.14.14`) 4 家纯 IP DoH 候选池（支持新增 `h3://`/`tls://`/`https://`），全部经活跃代理出口加密解析；支持经代理测速全部厂商与一键优选最快厂商，主厂商连续异常自动故障切换，默认开启 RFC 8767 乐观缓存（8192 条 · 0ms 命中），彻底兼顾稳定性、防泄露与访问速度。 |
| **原生系统通知与强提醒弹窗** | macOS 调用原生 `UserNotifications` 框架（首次启动自动弹出系统通知权限授权、支持前台横幅与 Time-Sensitive 紧急通知、全节点故障同步弹出 `NSAlert` 强提醒）；Linux 调用 Freedesktop 原生通知中心（`notify-send` 绑定桌面图标与入口）；设置页实时展示通知权限状态并可一键请求授权或直达系统通知设置。 |
| **开箱即用 + 代理通道自动更新** | 安装包内置对应架构内核与 3 套 `.srs` 规则集，首次启动零下载可用；节点连通后自动通过代理通道检查并原子升级（内核经 SHA-256 校验），两者均提供独立自动更新开关与更新周期。 |
| **弹窗授权一键开机自启** | 在设置页点击「开机后台自启」自动弹出原生系统管理员授权窗口，同意后自动完成系统级开机自启配置（重启无需登录即运行）；也支持免密码的「登录后托盘自启」。 |
| **服务器 Web 管理与账号认证** | Web 管理界面**按需可选开启**，默认仅监听 `127.0.0.1`；`hs-prx web enable --domain <你的域名>` 声明对外域名后输出可直接粘贴的 Nginx / Caddy 片段与 1Panel 操作说明；新安装不再默认 `admin`，密码只显示一次，可用 `--pass-stdin` / `--pass-file` 输入；未登录只见中性登录页，登录失败按来源递增锁定。详见 [服务器部署指南](docs/server.md)。 |
| **桌面端 + 命令行 + 本地接口一体** | 图形桌面应用、简洁命令行、全命令 `--json` 结构化输出与本地 REST/SSE 接口（`127.0.0.1:23330`）能力完全一致。 |

---

## 界面预览

### 1. AnyTLS 节点列表与「真实延迟 + TCP Ping」双测速

节点列表直观展示每个节点的健康状态、**真实代理延迟**与 **TCP Ping** 双指标、TLS 参数及已绑定端口；支持批量粘贴 `anytls://` 链接、订阅地址或 Clash YAML 并一步绑定到默认端口：

<p align="center">
  <img src="docs/images/02-nodes-list-zh.png" alt="AnyTLS 节点列表与真实延迟、TCP Ping 双测速" width="920" />
</p>
<p align="center">
  <img src="docs/images/03-import-modal-zh.png" alt="批量导入 AnyTLS 链接或订阅弹窗" width="920" />
</p>

### 2. 实时故障转移拓扑与全节点故障强提醒

顶部实时拓扑流图连接左侧代理端口与右侧有序节点队列，活跃出口以实线黑框标注、故障节点以虚线红框标注；当某一端口下全部绑定节点故障时，顶部亮起红色告警栏并弹出系统置顶强提醒对话框：

<p align="center">
  <img src="docs/images/04-failover-alert-zh.png" alt="实时故障转移拓扑与全部节点故障告警" width="920" />
</p>

### 3. 智能分流路由配置

默认「绕过中国大陆」（内置 `geosite-cn.srs`、`geoip-cn.srs`、`geosite-private.srs`），一键切换「白名单」或「黑名单」模式，自定义规则即时热重载生效：

<p align="center">
  <img src="docs/images/05-routing-rules-zh.png" alt="智能三模式分流路由配置" width="920" />
</p>

### 4. 窗口与状态栏控制、弹窗授权开机自启、独立自动更新与 DNS 防泄露

在设置页中一站式管理菜单栏吸附、程序坞/顶部图标/顶栏状态隐藏、原生弹窗授权开机自启、内核与规则独立自动更新、健康探针阈值、异常通知、分流防泄露 DNS 与实时运行事件流：

<p align="center">
  <img src="docs/images/06-system-settings-zh.png" alt="系统设置：窗口状态栏控制、弹窗授权开机自启、自动更新与 DNS 防泄露" width="920" />
</p>

---

## 三分钟快速上手

### 方式一：图形桌面端（推荐）

1. **安装并启动（开箱即用）**：
   - **Windows**：下载 **`HS-PRX-1.16.0-windows-amd64-setup.exe`**（ARM64 下载 `arm64-setup.exe`）双击免管理员安装，或用上方 PowerShell 一键安装；支持在设置页或托盘右键开启「系统代理自动接管」或「Wintun TUN 模式」。
   - **macOS（M1/M2/M3/M4 等 M 系列芯片）**：下载 **`HS-PRX-1.16.0-macos-arm64.dmg`**，拖入「应用程序」打开（Intel Mac 下载 `amd64.dmg`）。
   - **Linux**：安装 `.deb` 或 `.rpm` 桌面包，从应用菜单启动 **HS-PRX**（或终端执行 `hs-prx`）。
   - 启动后图标吸附在顶部菜单栏，**点击顶部图标即可直接展开完整界面**；程序已内置内核与 3 套 `.srs` 规则集，无需先下载即可直接运行。
2. **导入节点并测速**：切到 **节点** 页 → 点击 **导入链接 / 订阅** → 粘贴一个或多个 `anytls://...` 链接 → 选择绑定到 `默认端口 (:23333)` → 点击 **立即导入** → 点击 **全部测速** 同时查看每个节点的**真实延迟**与 **TCP Ping**。节点连通后会自动检查并保持内核与规则集最新。
3. **开启开机自启（可选）**：切到 **设置** 页 → 点击 **开机后台自启** → 在系统弹出的管理员授权窗口中验证触控 ID 或密码即可自动完成。
4. **使用代理**：切回 **端口** 页，点击 `HTTP` 或 `SOCKS5` 一键复制代理地址（默认 `http://127.0.0.1:23333` / `socks5h://127.0.0.1:23333`）填入系统代理、浏览器或终端即可。

### 方式二：命令行与无头服务器

> 服务器（deb / rpm / 一键脚本 / Docker）的完整部署、反向代理与安全建议见 **[服务器部署指南](docs/server.md)**；下面以命令行基本操作为例。

```bash
# 1. 导入 3 个 AnyTLS 节点并按优先级绑定到默认 23333 端口（安装包已自带内核与规则，默认开启自动更新）
hs-prx node import "anytls://<节点链接>" --bind ep-default
hs-prx node import "anytls://<节点链接>" --bind ep-default
hs-prx node import "anytls://<节点链接>" --bind ep-default

# 2. 执行双维测速（真实代理延迟 + TCP Ping）
hs-prx node probe

# 3. 可选：开放局域网端口并开启账号密码认证（密码从标准输入读取，不留在历史记录里）
printf '%s\n' '<密码>' | hs-prx port set ep-default --listen 0.0.0.0 --port 23333 --auth-user <用户> --auth-pass-stdin

# 4. 配置开机自启服务（桌面环境下 --system 会自动弹出系统授权窗口）
hs-prx daemon install --system

# 5. 可选：开启 Web 管理（默认仅本机，远程用 SSH 隧道或 HTTPS 反向代理，见服务器部署指南）
hs-prx web enable

# 6. 自检、验证代理与查看结构化状态
hs-prx doctor
curl -x http://127.0.0.1:23333 https://api.ipify.org
curl -x socks5h://127.0.0.1:23333 https://api.ipify.org
hs-prx status --json
```

### 终端代理环境变量示例

```bash
# 推荐使用 socks5h:// 确保域名在 HS-PRX 侧加密解析，避免本地 DNS 泄露
export http_proxy="http://127.0.0.1:23333"
export https_proxy="http://127.0.0.1:23333"
export ALL_PROXY="socks5h://127.0.0.1:23333"
export NO_PROXY="localhost,127.0.0.1,::1,10.0.0.0/8,192.168.0.0/16"

# 若开启了局域网认证（例如 23334 端口）
export ALL_PROXY="socks5h://<用户>:<密码>@<局域网地址>:23334"
```

---

## 从源码构建安装包

```bash
make test                         # 运行完整竞态测试（-race）
make package-macos-arm64          # 快速构建 Apple Silicon 纯原生 arm64.dmg
make package-macos                # 构建全部 macOS .dmg（arm64/amd64/universal）与 .pkg
make package-linux-headless       # 构建 Linux 无头版 .deb 与 .rpm（需安装 nfpm）
make package-linux                # 在 Linux（含 GTK3/WebKitGTK 开发头文件与 nfpm）构建桌面版与无头版
make image                        # 构建本机架构的容器镜像并加载到本地 Docker
```

参与开发或接手维护请先读 [智能体协作规范（AGENTS.md）](AGENTS.md) 与 [项目现状与交接](docs/status.md)，构建、测试与发布细节见 [开发、测试与发布手册](docs/development.md)。

---

## 完整中文文档导航

| 文档 | 内容说明 |
|---|---|
| **[服务器部署指南](docs/server.md)** | deb / rpm / 一键脚本 / Docker 三种装法对比、反向代理（Nginx / Caddy / 1Panel）、SSH 隧道、容器代理端口、`doctor` 自检、备份迁移、从 1.10.x 升级与 1.11.0 行为变更 |
| **[安装与卸载指南](docs/install.md)** | macOS M 系列 `arm64.dmg` / Intel `amd64.dmg` / `.pkg`、Linux `.deb`/`.rpm`/无头部署、首次放行说明、SHA-256 校验与从源码打包 |
| **[图文使用手册](docs/user-guide.md)** | 含浅色/深色全套中文截图的完整上手教程：菜单栏吸附与状态栏隐藏、双维测速、故障转移、智能分流、弹窗授权开机自启与常见问题 |
| **[架构、故障转移与 DNS 防泄露](docs/architecture.md)** | 内部架构、真实延迟与 TCP Ping 并发探针原理、故障转移状态机、三模式分流与 DNS 防泄露设计 |
| **[命令行与本地接口手册](docs/cli-api.md)** | 全量命令行速查、本地 HTTP REST / SSE 接口表与退出码约定 |
| **[桌面应用、开机自启与自动更新](docs/desktop.md)** | macOS 菜单栏吸附与原生授权自启、Linux 托盘与 systemd、数据目录与镜像加速 |
| **[变更日志](CHANGELOG.md)** | 各版本要点（完整说明见 GitHub Releases） |
| **[开发、测试与发布手册](docs/development.md)** | 仓库结构、隔离构建测试、端到端验证、发布流水线与踩坑记录 |
| **[项目现状与交接](docs/status.md)** | 当前版本与发布状态、已验证 / 未验证、已知限制、待办与关键设计决定 |
| **[智能体协作规范（AGENTS.md）](AGENTS.md)** | 面向 AI 智能体的统一指令：接手顺序、红线、开发约定、发布流程与文档维护规范 |
