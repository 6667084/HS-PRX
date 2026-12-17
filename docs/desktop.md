# 桌面应用、开机自启与自动更新说明

---

## 一、macOS 桌面应用（Magpie 风格菜单栏吸附）

### 1. 系统安装包选择
- **Apple Silicon M 系列芯片（M1 / M2 / M3 / M4+ · 首选最高效率）**：直接安装纯原生单架构 `HS-PRX-1.16.1-macos-arm64.dmg`（主程序与内置内核均为纯 `arm64`，无 `x86_64` 冗余切片，体积减半、启动与常驻效率最高）。
- **Intel Mac**：安装纯原生 `HS-PRX-1.16.1-macos-amd64.dmg`。
- **跨架构 / 一键含命令行**：另提供通用版 `.dmg` 与 `.pkg`（一键安装 `/Applications/HS-PRX.app` 并自动链接 `/usr/local/bin/hs-prx`），详见 [安装与卸载指南](install.md)。

### 2. 顶部菜单栏吸附与状态栏隐藏（Magpie 风格双视图）
- **默认菜单栏吸附模式**：`HS-PRX.app` 在 `Info.plist` 中启用 `LSUIElement = true`，启动时**不占用底部程序坞（Dock）**，在顶部菜单栏显示极简矢量模板图标（自动适配浅色/深色系统菜单栏与壁纸，全节点故障时点亮红色告警圆点）。
- **左键点击顶部图标**：在图标正下方弹出精致的 Magpie 风格 `NSPopover` 状态面板（`356pt` 紧凑宽度、随内容自适应高度，Auto Layout 四边严格贴合无透明边框错位），右上角固定 **刷新 / 新窗口打开 / 设置** 三个快捷按钮，面板内展示代理总开关与分流方式（均可在设置或状态卡「整理」模式中自由隐藏以防误触）、今日流量与实时速率、支持 **7 天 / 14 天 / 1 个月** 切换的用量迷你热力图，以及仅显示真实延迟的快捷节点切换列表。
- **状态卡自定义「整理」模式与自适应贴合**：滑到状态卡正文最下方左下角，点击小号 **整理** 文字按钮即可进入整理模式——可上下拖动调整 4 个显示块的排序、逐项显示或隐藏显示块，并独立控制是否展示「代理开关」与「分流方式」；隐藏功能项后，状态卡会自动向上紧凑对齐并同步收缩原生 `NSPopover` 窗口高度，不再残留底部大片空白；点击「完成」即刻保存生效。
- **右键状态栏图标菜单**：无论状态卡中是否隐藏了「代理开关」或「分流方式」，右键点击顶部菜单栏图标（macOS）或系统托盘图标（Linux）均可随时一键 **启动/停止代理内核**、切换 **分流模式**、立即检测节点、打开主窗口/设置或退出应用。
- **实时流量动效卡（自 1.12.0 起）**：
  - 只显示**正在使用**的端口和线路（最多各 4 个，其余折叠为「+N」）；端口绑定的是节点分组时，右侧直接显示组内实际承载流量的节点，悬停可看到所属分组；
  - 没有流量时停止全部动效，只保留**最近一次使用**的端口和线路（静态连线，顶部注明「最近使用 N 分钟前」）；这份记录存在数据目录的 `stats.json` 里，重启后仍在；
  - 从未产生过代理流量时，只显示一行提示。
  - 主窗口「状态」页的拓扑规则相同，见 [使用手册第四步](user-guide.md#第四步故障转移自动恢复与全节点故障强提醒)。
- **新窗口与独立控制**：点击弹出面板右上角「新窗口打开」或「设置」可直接打开完整可缩放原生主窗口（包含 `状态 / 节点 / 统计 / 分流 / 设置` 五大视图），顶栏色彩随浅色/深色主题自动无缝同步；右键顶部图标也可快速测速、切换分流模式或退出应用。
- **独立窗口与状态栏隐藏**：
  - 支持随时点击界面右上角按钮或在「设置 → 窗口、状态栏与开机自启」中切换为可自由缩放的**独立原生窗口**（共享同一 `WKWebView`，切换零重载、零断连）。
  - 支持独立控制 **隐藏程序坞（Dock）图标**、**隐藏顶部菜单栏图标**（开启时自动恢复程序坞图标并切回独立窗口，确保随时可重新打开）与 **隐藏界面顶部状态信息**。

### 3. 原生系统通知、休眠断网防误报与强提醒机制
- **macOS 原生通知中心（`UserNotifications.framework`）与分类开关**：首次打开 `HS-PRX.app` 时自动请求 macOS 系统通知权限，并在 **系统设置 → 通知** 中显示 **HS-PRX** 条目；节点切换、DNS 故障切换、更新提醒与恢复均以原生前台/后台横幅推送（点击通知直接展开界面），全部节点故障时发送 `Time-Sensitive` 高优先级通知并同步触发原生 `NSAlert` 置顶强提醒弹窗。设置页「系统通知与异常提醒 → 通知分类开关」支持按场景（分组自动切换最快节点、节点故障转移、高优先级节点恢复切回、全部节点故障、远端加密 DNS 切换、应用/内核/规则更新、内核与端口系统异常）独立静音，静音事件仍会保留在运行事件流中。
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

## 二、Windows 桌面版（WebView2 + 系统代理 + Wintun TUN）

- **双程序与零黑框体验**：Windows 桌面入口为 `HS-PRX-Desktop.exe`（Windows GUI 子系统、内嵌 Per-Monitor V2 高分屏清单与多尺寸图标，启动零命令行黑框），与同目录控制台程序 `hs-prx.exe`、内置内核 `hs-prx-core.exe` 及 `WebView2Loader.dll` 协同工作。
- **系统托盘与任务栏吸附状态卡**：
  - 常驻任务栏托盘（含正常 / 全节点故障 / 已停止状态图标），Windows Explorer 重启后自动重建托盘图标；
  - 支持开启「吸附任务栏状态卡」，左键点击托盘图标弹出带 Windows 11 原生圆角与多边任务栏自适应定位的精简状态卡；
  - 右键托盘菜单支持快速启停代理内核、切换 **系统代理自动接管（WinINet）**、切换 **Wintun TUN 虚拟网卡模式**、立即测速、切换分流模式与一键升级跳转。
- **系统代理自动接管与 Wintun TUN 模式**：
  - **系统代理自动接管**：无需管理员权限，启用后自动将 `HKCU\...\Internet Settings` 指向所选本地混合/HTTP 端口并配置回环/局域网绕过；停止内核、退出应用或内核崩溃时自动安全还原（严格保留接管前原始备份，绝不覆盖用户后续手动修改的代理）；
  - **Wintun TUN 虚拟网卡模式**：基于内置 `sing-box` 嵌入式 Wintun 与动态 WFP 会话（异常退出内核自动回收规则与网卡），接管本机全局 TCP/UDP 流量并自动劫持 DNS；开启需要管理员权限或附着到已启用 TUN 权限的 Windows 系统服务。
- **Windows 系统服务附着与一键迁移向导**：
  - 个人桌面版支持在「设置 → 系统重启自启服务」开启免管理员「登录后托盘自启」（`HKCU\...\Run`）；
  - 当本机运行受保护的 Windows 系统服务（`HS-PRX`，数据位于 `%ProgramData%\HS-PRX`）时，`HS-PRX-Desktop.exe` 自动经受信任跨权限命名管道（`\\.\pipe\hs-prx-system-svc`）识别并附着到系统服务，设置页展示「已附着系统服务」徽章，避免端口冲突；
  - 个人桌面版支持在设置页点击「迁移为系统服务」向导，将配置与规则安全迁移至 `%ProgramData%\HS-PRX` 并可选授予 `LocalSystem` 权限以支持 Wintun TUN（需先通过机器级安装包安装至 `Program Files`）。
- **通知中心、休眠感知与安全认证**：
  - 注册显式 `AppUserModelID`（`HSPRX.Desktop`），系统通知以 Windows 通知中心横幅推送且点击可唤起主窗口；监听 `WM_POWERBROADCAST` 休眠唤醒与 `NotifyIpInterfaceChange` 网卡变更，断网或休眠期间避免误报；
  - Windows 本地管理 API 强制认证，WebView2 通过精确同源 `WebResourceRequested` 自动注入 `X-HS-PRX-Desktop-Key` 请求头，不向 URL 或 Cookie 写入长效密钥。

---

## 三、Linux 桌面版与无头服务器版

- **系统安装包**：提供原生 `.deb`（Debian / Ubuntu / Mint）与 `.rpm`（Fedora / RHEL / Rocky / openSUSE），均区分 `hs-prx-desktop`（桌面版）与 `hs-prx`（无头服务器版），内置对应架构内核、8 套 `.srs` 规则集与 `systemd` 服务单元。
- **桌面版**：基于 GTK3 + WebKitGTK 4.1，左键点击系统托盘图标可展开/隐藏主窗口（Linux 没有 macOS 那样的弹出状态卡，实时流量显示在主窗口「状态」页），右键打开全中文快捷菜单；支持隐藏任务栏图标与托盘图标；在设置页点击 **开机后台自启** 自动调用 `pkexec` 弹出系统 Polkit 授权窗口完成安装。
  - 只运行一个实例：应用已在运行时再次从应用菜单打开，会把已有窗口调到前台（自 1.12.0 起，经数据目录 `runtime/desktop-activate.sock` 通知）；
  - 桌面环境没有系统托盘（如未装 AppIndicator 扩展的 GNOME）时，即使设置了最小化启动，约 5 秒后也会自动显示主窗口，关闭窗口即退出程序，避免程序在后台运行却无处可点。
- **无头服务器版**：纯静态编译（`CGO_ENABLED=0`），零图形库依赖，通过 `hs-prx serve` 或 `sudo hs-prx daemon install --system` 开机自启（deb/rpm 安装后直接 `sudo systemctl enable --now hs-prx`；容器、反向代理与安全建议见 [服务器部署指南](server.md)）；全节点故障告警自动降级为界面红色告警栏、结构化日志、SSE 推送与可选 Webhook。

---

## 四、配置文件与数据目录

- **配置文件**（权限 `0600` / Windows 受保护 NTFS DACL，原子写入）：
  - macOS / Linux：`~/.config/hs-prx/config.json`（Linux 系统包服务为 `/etc/hs-prx/config.json`，可通过 `HS_PRX_CONFIG_DIR` 覆盖）；
  - Windows 个人版：`%LOCALAPPDATA%\HS-PRX\config\config.json`（同目录存在 `hs-prx.portable` 时切换至程序旁便携目录）；
  - Windows 系统服务：`%ProgramData%\HS-PRX\config\config.json`（通过 `--scope system` 访问，仅 `SYSTEM` / `Administrators` / `NT SERVICE\HS-PRX` 可读写）。
- **数据目录**（已更新的内核、规则集、运行日志）：
  - macOS：`~/Library/Application Support/hs-prx`
  - Linux：`~/.local/share/hs-prx`（系统服务为 `/var/lib/hs-prx`）
  - Windows 个人版：`%LOCALAPPDATA%\HS-PRX\data`（WebView2 缓存位于 `webview2/`）
  - Windows 系统服务：`%ProgramData%\HS-PRX\data`
- **内核文件**：内置内核统一命名为 `hs-prx-core`（Windows 为 `hs-prx-core.exe`；macOS 位于 `HS-PRX.app/Contents/MacOS/hs-prx-core`，Linux 位于 `/usr/lib/hs-prx/hs-prx-core`，Windows 位于安装目录旁；托管更新写入数据目录 `bin/`，Windows 采用按版本号子目录存放并支持启动失败自动回滚）；运行时文件为 `runtime/core.json` 与 `core.pid`。旧文件名在升级后自动接管改名

---

## 五、内置资源与代理通道独立自动更新

- 官方安装包已内置内核与 8 套默认 `.srs` 规则集，首次启动零前置下载即可运行。
- 当节点连通上线后，HS-PRX 自动通过内部代理通道检查更新，并在有新版本时原子写入 `<数据目录>/bin/hs-prx-core` 与 `<数据目录>/rules/*.srs` 后平滑重载。
- 内核与规则集在 **设置** 页、命令行及配置文件中各自拥有独立的自动更新开关与更新间隔（小时），也支持配置 `GitHub 更新镜像前缀`。
