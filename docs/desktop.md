# 桌面应用、守护服务与自动更新 / Desktop, Daemon & Updates

[中文](#中文) | [English](#english)

---

<a id="中文"></a>

## 中文

### 1. macOS 桌面应用与菜单栏托盘

- **应用包**：`HS-PRX.app` 内置完整 `hs-prx` 二进制。启动后常驻 macOS 顶部菜单栏，展示实时状态点与各端口激活节点。
- **独立窗口**：原生 `NSWindow` + `WKWebView` 渲染内嵌极简控制面板；关闭窗口仅隐藏至托盘，代理服务持续在后台运行。
- **提醒机制**：
  - 节点切换 / 自动恢复：发送 macOS 系统通知。
  - 全节点故障：触发原生 `NSAlert` 置顶强弹窗（后台无窗口模式自动回落 `osascript display alert`）。
- **开机自启守护服务**：
  ```bash
  hs-prx daemon install    # 写入 ~/Library/LaunchAgents/io.hsprx.daemon.plist 并启动
  hs-prx daemon status
  hs-prx daemon uninstall
  ```

### 2. Linux 桌面版与无头服务器版

- **桌面版（Desktop）**：使用 GTK3 + WebKitGTK 4.1 提供原生窗口、系统托盘与强提醒对话框（`GtkMessageDialog` / `zenity` / `notify-send`），附 `.desktop` 菜单项。
- **无头服务器版（Headless）**：纯静态编译（`CGO_ENABLED=0`），零图形依赖，通过 `hs-prx serve` 或 `systemd --user` 运行；当无桌面会话时，全节点故障告警自动记录至结构化日志、推送 Web UI 置顶警告栏，并可转发至自定义 HTTP Webhook（JSON 负载，兼容飞书/钉钉/Slack/自定义服务）。
- **守护服务**：
  ```bash
  hs-prx daemon install    # 写入 ~/.config/systemd/user/hs-prx.service 并启用
  hs-prx daemon status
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

- **App Bundle**: `HS-PRX.app` wraps the native `hs-prx` binary with a macOS menu bar icon showing live core status, per-endpoint active nodes, and quick routing-mode switching.
- **Window**: Native `NSWindow` + `WKWebView` displaying the embedded UI. Closing the window hides it to the menu bar while proxy ports stay active.
- **Alerts**: macOS system notifications on failover/recovery; native `NSAlert` critical dialog (or `osascript display alert` in headless daemon mode) when all nodes on an endpoint fail.
- **LaunchAgent**: `hs-prx daemon install|status|logs|uninstall` manages `~/Library/LaunchAgents/io.hsprx.daemon.plist`.

### 2. Linux Desktop & Headless Server Builds

- **Desktop Build**: Native GTK3 + WebKitGTK 4.1 window, tray integration, `.desktop` menu entry, and `GtkMessageDialog` / `notify-send` alerts.
- **Headless Build**: Zero-dependency static binary (`CGO_ENABLED=0`) for servers. On systems without a graphical session, critical alerts degrade cleanly to persistent Web UI banners, structured logs, SSE events, and optional JSON Webhooks.
- **Systemd User Service**: `hs-prx daemon install|status|logs|uninstall` manages `~/.config/systemd/user/hs-prx.service`.

### 3. File Locations

- Config: `~/.config/hs-prx/config.json` (override with `HS_PRX_CONFIG_DIR`)
- Data (`bin/sing-box`, `rules/*.srs`, logs): `~/Library/Application Support/hs-prx` on macOS, `~/.local/share/hs-prx` on Linux (override with `HS_PRX_DATA_DIR`)

### 4. Independent Core & Rules Auto-Updates

Core (`sing-box`) and routing rule-sets (`.srs`) maintain independent `auto_update` flags, schedules, version metadata, and atomic verified replacements, with optional `github_mirror` support.
