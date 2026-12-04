# 桌面应用、开机自启与自动更新说明

---

## 一、macOS 桌面应用（Magpie 风格菜单栏吸附）

### 1. 系统安装包选择
- **Apple Silicon M 系列芯片（M1 / M2 / M3 / M4+ · 首选最高效率）**：直接安装纯原生单架构 `HS-PRX-1.11.0-macos-arm64.dmg`（主程序与内置内核均为纯 `arm64`，无 `x86_64` 冗余切片，体积减半、启动与常驻效率最高）。
- **Intel Mac**：安装纯原生 `HS-PRX-1.11.0-macos-amd64.dmg`。
- **跨架构 / 一键含命令行**：另提供通用版 `.dmg` 与 `.pkg`（一键安装 `/Applications/HS-PRX.app` 并自动链接 `/usr/local/bin/hs-prx`），详见 [安装与卸载指南](install.md)。

### 2. 顶部菜单栏吸附与状态栏隐藏（Magpie 风格双视图）
- **默认菜单栏吸附模式**：`HS-PRX.app` 在 `Info.plist` 中启用 `LSUIElement = true`，启动时**不占用底部程序坞（Dock）**，在顶部菜单栏显示极简矢量模板图标（自动适配浅色/深色系统菜单栏与壁纸，全节点故障时点亮红色告警圆点）。
- **左键点击顶部图标**：在图标正下方弹出精致的 Magpie 风格 `NSPopover` 状态面板（`440 × 580`，Auto Layout 四边严格贴合无透明边框错位），右上角固定 **刷新 / 新窗口打开 / 设置** 三个快捷按钮，面板内展示代理总开关、今日流量与实时速率、近 14 天用量迷你热力图，以及仅显示真实延迟的快捷节点切换列表。
- **新窗口与独立控制**：点击弹出面板右上角「新窗口打开」或「设置」可直接打开完整可缩放原生主窗口（包含 `状态 / 节点 / 统计 / 分流 / 设置` 五大视图），顶栏色彩随浅色/深色主题自动无缝同步；右键顶部图标也可快速测速、切换分流模式或退出应用。
- **独立窗口与状态栏隐藏**：
  - 支持随时点击界面右上角按钮或在「设置 → 窗口、状态栏与开机自启」中切换为可自由缩放的**独立原生窗口**（共享同一 `WKWebView`，切换零重载、零断连）。
  - 支持独立控制 **隐藏程序坞（Dock）图标**、**隐藏顶部菜单栏图标**（开启时自动恢复程序坞图标并切回独立窗口，确保随时可重新打开）与 **隐藏界面顶部状态信息**。

### 3. 原生系统通知、休眠断网防误报与强提醒机制
- **macOS 原生通知中心（`UserNotifications.framework`）**：首次打开 `HS-PRX.app` 时自动请求 macOS 系统通知权限，并在 **系统设置 → 通知** 中显示 **HS-PRX** 条目；节点切换、DNS 故障切换与恢复均以原生前台/后台横幅推送（点击通知直接展开界面），全部节点故障时发送 `Time-Sensitive` 高优先级通知并同步触发原生 `NSAlert` 置顶强提醒弹窗。设置页实时显示通知授权状态并支持一键重新请求或直达系统通知设置。
- **macOS 休眠唤醒与 Wi-Fi 状态实时感知**：桌面应用内置 `NSWorkspaceWillSleepNotification` / `NSWorkspaceDidWakeNotification` 休眠唤醒监听与 `Network.framework` (`NWPathMonitor`) 实时网络路径监测，并结合直连公网核验；笔记本合盖休眠、关闭 Wi-Fi、首次开机尚未连网或宽带断网期间自动暂停故障告警，界面展示温和的“等待网络连接”提示而不误弹全节点故障弹窗，联网恢复后自动重测恢复。
- **离线矢量地区旗帜图标**：前端界面统一内置离线矢量 SVG 旗帜图标，同时对 macOS 原生菜单栏文本进行字体可用性检测与安全降级，彻底解决国行 macOS 隐藏中国台湾（`TW`）旗帜 Emoji 导致的图标空白问题。
- **Linux 原生通知中心**：桌面版调用 Freedesktop `notify-send`（绑定 `HS-PRX` 应用图标与 `hs-prx.desktop` 入口）向 GNOME / KDE 系统通知中心发送通知，全部节点故障触发 `GtkMessageDialog` 置顶强弹窗。

### 4. 开机自动启动（自动弹窗获取权限）
- 在界面 **设置** 页点击 **开机后台自启**：
  - 自动弹出 macOS 原生管理员授权窗口（支持触控 ID / 密码）；
  - 授权同意后自动写入 `/Library/LaunchDaemons/io.hsprx.daemon.plist`（配置当前用户 `UserName` 与相同配置/数据目录，避免 root 权限冲突）并加载生效，**电脑重启后无需登录桌面即可自动运行代理**；
  - 若此时桌面端正在运行，后台服务会以 `--daemon` 待机模式安静等待（零报错、零刷屏），待退出桌面端时无缝接管；系统重启后再打开 `HS-PRX.app`，桌面端通过进程锁自动附着至运行中的后台服务，并完整保留菜单栏吸附与实时推送体验。
- 点击 **登录后托盘自启**：免管理员密码，写入 `~/Library/LaunchAgents/io.hsprx.daemon.plist`，登录桌面后自动静默驻留顶部菜单栏。
- 点击 **卸载自启**：一键清理所有已安装的用户级与系统级自启服务（含系统级服务时自动弹窗授权确认）。

---

## 二、Linux 桌面版与无头服务器版

- **系统安装包**：提供原生 `.deb`（Debian / Ubuntu / Mint）与 `.rpm`（Fedora / RHEL / Rocky / openSUSE），均区分 `hs-prx-desktop`（桌面版）与 `hs-prx`（无头服务器版），内置对应架构内核、3 套 `.srs` 规则集与 `systemd` 服务单元。
- **桌面版**：基于 GTK3 + WebKitGTK 4.1，左键点击系统托盘图标可展开/隐藏窗口，右键打开全中文快捷菜单；支持隐藏任务栏图标与托盘图标；在设置页点击 **开机后台自启** 自动调用 `pkexec` 弹出系统 Polkit 授权窗口完成安装。
- **无头服务器版**：纯静态编译（`CGO_ENABLED=0`），零图形库依赖，通过 `hs-prx serve` 或 `sudo hs-prx daemon install --system` 开机自启（deb/rpm 安装后直接 `sudo systemctl enable --now hs-prx`；容器、反向代理与安全建议见 [服务器部署指南](server.md)）；全节点故障告警自动降级为界面红色告警栏、结构化日志、SSE 推送与可选 Webhook。

---

## 三、配置文件与数据目录

- **配置文件**（权限 `0600`，原子写入）：`~/.config/hs-prx/config.json`（可通过环境变量 `HS_PRX_CONFIG_DIR` 覆盖）；Linux 系统包（deb/rpm）安装的服务固定使用 `/etc/hs-prx/config.json`，root 在终端运行 `hs-prx` 时自动使用同一份配置
- **数据目录**（已更新的内核、规则集、运行日志）：
  - macOS：`~/Library/Application Support/hs-prx`
  - Linux：`~/.local/share/hs-prx`（可通过环境变量 `HS_PRX_DATA_DIR` 覆盖）；系统服务使用 `/var/lib/hs-prx`
- **内核文件**：内置内核统一命名为 `hs-prx-core`（macOS 位于 `HS-PRX.app/Contents/MacOS/hs-prx-core`，Linux 位于 `/usr/lib/hs-prx/hs-prx-core`，托管更新位于数据目录 `bin/hs-prx-core`）；运行时文件为 `runtime/core.json` 与 `core.pid`。旧文件名在升级后自动接管改名

---

## 四、内置资源与代理通道独立自动更新

- 官方安装包已内置内核与 3 套默认 `.srs` 规则集，首次启动零前置下载即可运行。
- 当节点连通上线后，HS-PRX 自动通过内部代理通道检查更新，并在有新版本时原子写入 `<数据目录>/bin/hs-prx-core` 与 `<数据目录>/rules/*.srs` 后平滑重载。
- 内核与规则集在 **设置** 页、命令行及配置文件中各自拥有独立的自动更新开关与更新间隔（小时），也支持配置 `GitHub 更新镜像前缀`。
