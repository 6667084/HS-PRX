# 桌面应用、守护服务与自动更新 / Desktop, Daemon & Updates

[中文](#中文) | [English](#english)

---

<a id="中文"></a>

## 中文

### 1. macOS 桌面应用与菜单栏托盘

- **系统安装包**：提供 Universal `.dmg`（Apple Silicon + Intel 通用，拖入「应用程序」）与 Universal `.pkg`（一键安装 `/Applications/HS-PRX.app` 并自动链接 `/usr/local/bin/hs-prx`），完整安装与 Gatekeeper 说明见 [安装指南](install.md)。
- **应用包**：`HS-PRX.app` 内置完整 `hs-prx` 通用二进制与高清 `AppIcon.icns`。启动后常驻 macOS 顶部菜单栏，展示实时状态点与各端口激活节点。
- **独立窗口**：原生 `NSWindow` + `WKWebView` 渲染内嵌极简控制面板；关闭窗口仅隐藏至托盘，代理服务持续在后台运行。
- **提醒机制**：
  - 节点切换 / 自动恢复：发送 macOS 系统通知。
  - 全节点故障：触发原生 `NSAlert` 置顶强弹窗（后台无窗口模式自动回落 `osascript display alert`）。
- **开机自启守护服务**：
  ```bash
  hs-prx daemon install              # 后台守护模式（~/Library/LaunchAgents/io.hsprx.daemon.plist，含完整 PATH 与环境）
  hs-prx daemon install --mode app   # 登录自启桌面托盘（--minimized 静默驻留菜单栏）
  hs-prx daemon status               # 检查真实运行 PID 与重启就绪状态
  hs-prx daemon uninstall
  ```
  - 当后台守护服务已在运行时再次打开 `HS-PRX.app`，应用通过进程锁（`flock`）自动识别并附着至已运行服务，避免端口冲突或重复启动内核。

### 2. Linux 桌面版与无头服务器版

- **系统安装包**：提供原生 `.deb`（Debian / Ubuntu / Mint）与 `.rpm`（Fedora / RHEL / Rocky / openSUSE），均区分 `hs-prx-desktop`（桌面版）与 `hs-prx`（无头服务器版），内置应用图标、`.desktop` 入口与 `/usr/lib/systemd/{system,user}/hs-prx.service`；详情见 [安装指南](install.md)。
- **桌面版（Desktop）**：使用 GTK3 + WebKitGTK 4.1 提供原生窗口、系统托盘与强提醒对话框（`GtkMessageDialog` / `zenity` / `notify-send`），附 `.desktop` 菜单项；支持 `hs-prx daemon install --mode app` 写入 `~/.config/autostart/hs-prx.desktop`。
- **无头服务器版（Headless）**：纯静态编译（`CGO_ENABLED=0`），零图形依赖，通过 `hs-prx serve` 或 `systemd` 运行；当无桌面会话时，全节点故障告警自动记录至结构化日志、推送 Web UI 置顶警告栏，并可转发至自定义 HTTP Webhook。
- **系统重启自动启动**：
  ```bash
  hs-prx daemon install              # 安装 ~/.config/systemd/user/hs-prx.service 并自动启用 loginctl enable-linger
  sudo hs-prx daemon install --system # （无头服务器推荐）安装系统级 /etc/systemd/system/hs-prx.service，无人值守重启即起
  hs-prx daemon status               # 检查运行状态、linger 状态与 reboot_ready
  hs-prx daemon logs
  hs-prx daemon uninstall
  ```

### 3. 数据与配置目录

- 配置文件：`~/.config/hs-prx/config.json`（可通过 `HS_PRX_CONFIG_DIR` 覆盖）
- 数据目录（内核、规则集、运行日志）：
  - macOS：`~/Library/Application Support/hs-prx`
  - Linux：`~/.local/share/hs-prx`（可通过 `HS_PRX_DATA_DIR` 覆盖）

### 4. 内核与规则独立自动更新

- `sing-box` 内核存储在 `<dataDir>/bin/sing-box`，规则集存储在 `<dataDir>/rules/*.srs`。
- 两者可在界面「系统」页、CLI 或配置文件中**分别**开关自动更新与独立配置更新间隔（默认小时数）。
- 支持配置 `github_mirror` 前缀（如加速镜像）以应对直连 GitHub 受限的网络环境。

---

<a id="english"></a>

## English

### 1. macOS Desktop App & Menu Bar Tray

- **Native Installers**: Distributed as Universal `.dmg` (Apple Silicon + Intel) and Universal `.pkg` (installs `/Applications/HS-PRX.app` + `/usr/local/bin/hs-prx` CLI). See [Installation Guide](install.md).
- **App Bundle**: `HS-PRX.app` wraps the native universal `hs-prx` binary and `AppIcon.icns` with a macOS menu bar icon showing live core status, per-endpoint active nodes, and quick routing-mode switching.
- **Window**: Native `NSWindow` + `WKWebView` displaying the embedded UI. Closing the window hides it to the menu bar while proxy ports stay active.
- **Alerts**: macOS system notifications on failover/recovery; native `NSAlert` critical dialog (or `osascript display alert` in headless daemon mode) when all nodes on an endpoint fail.
- **LaunchAgent**: `hs-prx daemon install|status|logs|uninstall` manages `~/Library/LaunchAgents/io.hsprx.daemon.plist`.

### 2. Linux Desktop & Headless Server Builds

- **Native Packages**: Distributed as `.deb` (Debian / Ubuntu) and `.rpm` (Fedora / RHEL / Rocky / openSUSE) in both `hs-prx-desktop` and zero-GUI `hs-prx` variants with systemd unit files, desktop launcher, and SVG/PNG icons. See [Installation Guide](install.md).
- **Desktop Build**: Native GTK3 + WebKitGTK 4.1 window, tray integration, `.desktop` menu entry, and `GtkMessageDialog` / `notify-send` alerts.
- **Headless Build**: Zero-dependency static binary (`CGO_ENABLED=0`) for servers. On systems without a graphical session, critical alerts degrade cleanly to persistent Web UI banners, structured logs, SSE events, and optional JSON Webhooks.
- **Systemd User Service**: `hs-prx daemon install|status|logs|uninstall` manages `~/.config/systemd/user/hs-prx.service`.

### 3. File Locations

- Config: `~/.config/hs-prx/config.json` (override with `HS_PRX_CONFIG_DIR`)
- Data (`bin/sing-box`, `rules/*.srs`, logs): `~/Library/Application Support/hs-prx` on macOS, `~/.local/share/hs-prx` on Linux (override with `HS_PRX_DATA_DIR`)

### 4. Independent Core & Rules Auto-Updates

Core (`sing-box`) and routing rule-sets (`.srs`) maintain independent `auto_update` flags, schedules, version metadata, and atomic verified replacements, with optional `github_mirror` support.
