# 安装与卸载指南

> 服务器部署（deb / rpm / 一键脚本 / Docker 容器的对比、反向代理、SSH 隧道、备份迁移与 1.10.x 升级注意事项）请阅读 **[服务器部署指南](server.md)**。

HS-PRX 为 **Windows**、**macOS** 与 **Linux** 提供原生系统安装包（`.exe`、`.dmg`、`.pkg`、`.deb`、`.rpm`）、轻量压缩包（`.zip`、`.tar.gz`）以及一键安装脚本（`install.ps1` / `install.sh`）。所有官方安装包均**内置对应架构的内核与 8 套默认 `.srs` 路由规则集**，首次安装无需先连接 GitHub 即可直接启动使用；接入节点连通后自动经代理通道检查更新。所有发布包均可在 **[GitHub Releases](https://github.com/6667084/HS-PRX/releases/latest)** 获取。

---

## 零、Windows 安装（个人桌面版 / 系统服务版 / 便携版 / 无头版）

系统要求：**Windows 10 21H2+ / Windows 11**（原生支持 `x64 / amd64` 与 `ARM64`）。桌面界面使用系统内置的 **Microsoft Edge WebView2 Runtime**（Windows 11 默认自带；如 Windows 10 缺失，启动时会弹出中文引导提示）。

### 方式 1（推荐 · 免管理员）：个人桌面安装器或 PowerShell 一键安装

- 下载 **`HS-PRX-1.16.1-windows-amd64-setup.exe`**（ARM64 下载 `HS-PRX-1.16.1-windows-arm64-setup.exe`）双击安装，默认装入 `%LOCALAPPDATA%\Programs\HS-PRX`，无需管理员权限；
- 或在 PowerShell 中一行安装（自动检测架构并先从官方校验 `SHA256SUMS.txt`）：
  ```powershell
  irm https://raw.githubusercontent.com/6667084/HS-PRX/main/scripts/install.ps1 | iex
  ```
- 安装后提供开始菜单快捷方式 `HS-PRX`（指向 `HS-PRX-Desktop.exe`），并将 `hs-prx.exe` 自动加入当前用户 `PATH`；
- 默认可使用 **系统代理自动接管（WinINet，免 UAC）** 与「登录后托盘自启」（`HKCU\...\Run`）；后续可在设置页点击「升级为 HS-PRX 应用」静默无感升级。

### 方式 2（开机免登录 / Wintun TUN 推荐）：机器级安装器与 Windows 系统服务

如需开机无需登录后台运行、多用户共享代理网关，或免 UAC 稳定启用 **Wintun TUN 虚拟网卡模式**，请以管理员身份安装机器级安装包 **`HS-PRX-1.16.1-windows-amd64-machine-setup.exe`**（装入受管理员保护的 `C:\Program Files\HS-PRX`），或在管理员 PowerShell 中执行：

```powershell
# 注册最小权限虚拟账号（NT SERVICE\HS-PRX）系统服务（推荐纯代理网关）
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/6667084/HS-PRX/main/scripts/install.ps1))) -Scope System -InstallService

# 或授予 LocalSystem 权限以支持 Wintun TUN 虚拟网卡模式
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/6667084/HS-PRX/main/scripts/install.ps1))) -Scope System -InstallService -EnableTUN
```

- 机器级系统服务使用受保护权限目录 `%ProgramData%\HS-PRX`，与个人版 `%LOCALAPPDATA%\HS-PRX` 完全隔离；
- 升级机器级安装时请以管理员身份运行新版 `machine-setup.exe`，或在管理员终端执行 `hs-prx --scope system update app`。

### 方式 3：便携版 / 无头服务器版（`.zip`）

- 桌面便携版：`hs-prx-1.16.1-windows-<amd64|arm64>.zip`（在程序同目录新建空文件 `hs-prx.portable` 可启用完全便携目录存储）；
- 无头纯终端版：`hs-prx-1.16.1-windows-<amd64|arm64>-headless.zip`（零 WebView2 依赖，仅含 `hs-prx.exe`、`hs-prx-core.exe` 与规则集）。

### Windows 校验与卸载

- **SHA-256 校验（PowerShell）**：
  ```powershell
  Get-FileHash -Algorithm SHA256 .\HS-PRX-1.16.1-windows-amd64-setup.exe
  ```
- **卸载**：在「Windows 设置 → 应用 → 已安装的应用」中找到 **HS-PRX** 卸载（机器级安装包会自动先卸载 `HS-PRX` 系统服务）；如需同时清除数据，手动删除 `%LOCALAPPDATA%\HS-PRX` 或 `%ProgramData%\HS-PRX`。

---

## 一、macOS 安装

系统要求：**macOS 12.0（Monterey）及以上**，原生支持 Apple Silicon（M1 / M2 / M3 / M4 等 M 系列芯片）与 Intel 芯片。

### 方式 1（首选 · M 系列芯片最高效率）：单架构原生 `.dmg`

- **Apple Silicon（M1 / M2 / M3 / M4+）**：直接下载 **`HS-PRX-1.16.1-macos-arm64.dmg`**。
  - 主程序与内置内核均为纯原生单架构 `arm64` Mach-O 二进制，不含 `x86_64` 胖二进制冗余切片，零 Rosetta 2、体积减半、启动与运行效率最高。
  - 可在终端执行 `uname -m` 确认架构：输出 `arm64` 即为 M 系列芯片。
- **Intel Mac（`x86_64`）**：下载 **`HS-PRX-1.16.1-macos-amd64.dmg`**。

安装步骤：
1. 双击打开对应的 `.dmg`（M 系列芯片认准 `arm64.dmg`）。
2. 将 **HS-PRX.app** 拖入右侧 **Applications（应用程序）** 文件夹。
3. 在「应用程序」或聚焦搜索（Spotlight）中打开 **HS-PRX**。
4. 启动后应用默认吸附在**顶部菜单栏**（并隐藏程序坞图标），点击顶部菜单栏图标即可直接展开完整界面。
5. （可选）如需在终端直接使用 `hs-prx` 命令，可创建软链接：
   ```bash
   sudo mkdir -p /usr/local/bin
   sudo ln -sf /Applications/HS-PRX.app/Contents/MacOS/hs-prx /usr/local/bin/hs-prx
   hs-prx version
   ```

### 方式 2（跨芯片分发 / 一键含命令行）：通用版 `.dmg` 或 `.pkg`

- 如需在同时存在 Apple Silicon 与 Intel 的多台 Mac 上统一分发，可选择 `HS-PRX-1.16.1-macos-universal.dmg`。
- 如希望通过安装向导一步同时安装 `/Applications/HS-PRX.app` 与 `/usr/local/bin/hs-prx` 命令，可双击安装 `HS-PRX-1.16.1-macos-universal.pkg`（原生支持 `arm64` 与 `x86_64`，无需 Rosetta 2）。

### 已安装旧版本如何升级？（全部配置自动保留）

HS-PRX 的所有节点、端口、分流与 DNS 配置均独立存放在 `~/.config/hs-prx/config.json`（Linux 系统包为 `/etc/hs-prx/config.json`），升级软件**绝不会丢失任何配置**：

- **从 `v1.5.0` 及以上版本升级（推荐 · 应用内一键升级）**：
  - 打开 **HS-PRX → 设置 → HS-PRX 应用程序**，点击 **一键升级**（或在终端执行 `hs-prx update app`）；
  - 程序会自动经代理或直连下载对应芯片的纯原生更新包，完成 SHA-256 与版本双重校验后原子替换应用并自动重启。
- **从更早的旧版本（`v1.2.x` / `v1.3.0` / `v1.4.0`）升级到最新 `v1.16.1`**：
  - **方法 A（终端一行命令原地升级，自动停止旧版并重启最新版）**：
    ```bash
    # 若需通过本机已运行的 HS-PRX 代理下载，可直接附加 HTTPS_PROXY=http://127.0.0.1:23333
    curl -fsSL https://raw.githubusercontent.com/6667084/HS-PRX/main/scripts/install.sh | sh
    ```
  - **方法 B（图形化覆盖替换）**：
    1. 右键退出正在运行的旧版 HS-PRX；
    2. 下载最新 `HS-PRX-1.16.1-macos-arm64.dmg`（Intel 下载 `amd64.dmg`），将 `HS-PRX.app` 拖入「应用程序」并点击 **替换**，重新打开即可。

### 首次打开提示「无法验证开发者 / 已损坏」如何放行？

开源发布包默认使用本地签名（未购买付费 Apple 开发者公证证书），macOS 门禁（Gatekeeper）首次启动可能提示拦截，任选以下一种方式放行即可：

- **图形界面**：打开「系统设置 → 隐私与安全性」，在底部找到 HS-PRX 提示并点击 **仍要打开**。
- **终端命令（一步放行）**：
  ```bash
  xattr -dr com.apple.quarantine /Applications/HS-PRX.app
  open /Applications/HS-PRX.app
  ```

### macOS 配置开机自动启动（推荐界面一键授权）

- **图形界面一键配置（推荐）**：打开 HS-PRX → **设置** → **系统重启自启服务**：
  - 点击 **开机后台自启**：系统自动弹出原生管理员授权窗口（支持触控 ID 或密码），同意后自动安装系统级 `LaunchDaemon`，重启电脑无需登录即可自动运行代理服务。
  - 点击 **登录后托盘自启**：无需管理员密码，登录后自动静默驻留顶部菜单栏。
- **命令行配置（可选）**：
  ```bash
  # 安装系统级开机后台自启（桌面环境下自动弹出系统授权窗口）
  hs-prx daemon install --system

  # 仅登录桌面后静默驻留顶部菜单栏（无需管理员权限）
  hs-prx daemon install --mode app

  # 查看自启状态
  hs-prx daemon status
  ```

### macOS 卸载

1. 打开 HS-PRX → **设置** → 点击 **卸载自启**（如安装过系统级自启会自动弹出授权窗口确认卸载），或在终端运行 `hs-prx daemon uninstall`。
2. 删除应用与命令行软链接：
   ```bash
   rm -rf /Applications/HS-PRX.app
   sudo rm -f /usr/local/bin/hs-prx
   ```
3. （可选）彻底清除本地配置、内核与规则数据：
   ```bash
   rm -rf ~/.config/hs-prx "$HOME/Library/Application Support/hs-prx"
   ```

---

## 二、Linux 安装（桌面版 & 纯终端无头服务器）

HS-PRX 为 Linux 提供两种发行变体（同一台机器二选一，包管理器自动互斥替换）：

- **桌面版（`hs-prx-desktop`）**：内置 GTK3 + WebKitGTK 4.1 原生窗口、系统托盘、桌面快捷方式、应用图标、内置内核与规则集、命令行与 systemd 服务。
- **服务器 / 无头版（`hs-prx`）**：纯静态编译（`CGO_ENABLED=0`），**零图形库依赖**，适合云服务器、软路由、容器宿主机与树莓派，内置内核与规则集、与桌面版完全一致的 **Web 管理界面**、命令行与 systemd 服务。装完 `sudo systemctl enable --now hs-prx` 即可使用，系统服务固定使用 `/etc/hs-prx`（配置）与 `/var/lib/hs-prx`（数据）。
- **Docker 容器**：官方镜像 `ghcr.io/6667084/hs-prx:<版本>` 与 `compose.yml`，详见 [服务器部署指南](server.md)。

### 方式 A：Linux 纯终端一键安装（推荐 · 自动补齐依赖 / 可选 Web 管理与账号认证 / 防火墙放行）

```bash
curl -fsSL https://raw.githubusercontent.com/6667084/HS-PRX/main/scripts/install.sh | sh
```

脚本在纯终端 Linux 上会自动完成以下工作：

1. **自动识别发行版与包管理器并安装依赖**：自动读取 `/etc/os-release`，支持 Debian / Ubuntu (`apt`)、CentOS / Rocky / Alma / RHEL / Fedora (`dnf`/`yum`)、Alpine (`apk`)、Arch (`pacman`)、openSUSE (`zypper`)，自动检查并补齐 `curl`、`tar`、`gzip`、`ca-certificates`、`iproute2`。
2. **可选开启 Web 管理界面**：
   - 交互式终端安装时会询问是否启用 Web 管理界面；新安装**不再默认账号 `admin`**，可自行输入账号（回车则随机生成），密码留空则自动生成并只显示这一次；
   - 如只需纯命令行使用，可选择不开启（或传入 `--no-web`），仅保留本机 CLI 控制接口；
   - Web 管理默认只监听本机 `127.0.0.1`，远程访问请用 SSH 隧道或声明域名后走 HTTPS 反向代理（见 [服务器部署指南](server.md)）；
   - 开启后支持 `HttpOnly; SameSite=Strict` 会话 Cookie 登录；随时可在 Web 界面 **设置 → Web 管理界面 → 修改账号 / 密码** 或终端执行 `hs-prx web passwd` 修改；`hs-prx web info` 只显示访问地址与账号，**不显示密码与令牌**。
3. **防火墙不再静默修改**：交互安装时先询问是否放行；非交互默认不改，只打印所需的放行命令；检测到 1Panel 时提示在面板防火墙里放行；云服务器用户请同时在云控制台安全组放行对应端口。
4. **自动注册 systemd 后台自启服务**，结束时自动运行 `hs-prx doctor` 自检。常用参数：`--headless`、`--with-web`、`--no-web`、`--web-user`、`--web-port`、`--no-firewall`、`--no-service`、`--mirror https://gh-proxy.com/`。

1.11.0 新增参数：`--web-listen <地址>`、`--web-domain <域名>`（结尾输出 Nginx / Caddy 片段）、`--web-pass-file <路径>`（或环境变量 `HS_PRX_WEB_PASS`）、`--open-firewall`（仅对外监听时放行端口；检测到 1Panel 时只提示）、`--non-interactive`；`--web-pass` 仍兼容但会留在进程列表中，不推荐。完整说明见 [服务器部署指南](server.md#方式-b一键脚本) 或 `sh install.sh --help`。

### Debian / Ubuntu / Linux Mint / Pop!_OS（`.deb`）

```bash
# 桌面环境（自动安装 libgtk-3 与 libwebkit2gtk-4.1 依赖）
sudo apt update
sudo apt install ./hs-prx-desktop_1.16.1_amd64.deb    # ARM64 请换为 arm64.deb

# 或无头服务器 / 仅命令行（零图形依赖）
sudo apt install ./hs-prx_1.16.1_amd64.deb            # ARM64 请换为 arm64.deb
sudo systemctl enable --now hs-prx                    # 系统服务开箱即用，使用 /etc/hs-prx 与 /var/lib/hs-prx
```

### Fedora / RHEL / Rocky Linux / AlmaLinux / openSUSE（`.rpm`）

```bash
# 桌面环境（Fedora / RHEL / Rocky）
sudo dnf install ./hs-prx-desktop-1.16.1-1.x86_64.rpm  # ARM64 请换为 aarch64.rpm

# 或无头服务器 / 仅命令行（零图形依赖）
sudo dnf install ./hs-prx-1.16.1-1.x86_64.rpm          # ARM64 请换为 aarch64.rpm
sudo systemctl enable --now hs-prx

# openSUSE 用户可使用 zypper
sudo zypper install --allow-unsigned-rpm ./hs-prx-1.16.1-1.x86_64.rpm
```

#### 从 1.10.x 升级系统包

直接安装新版 deb / rpm 即可：postinst 会自动把 `/root/.config/hs-prx`、`/root/.local/share/hs-prx` 迁移到 `/etc/hs-prx`、`/var/lib/hs-prx`（服务在运行时先停、迁移、再自动重启），旧目录保留作回滚并写入 `MIGRATED.txt`；也可手动执行 `sudo hs-prx daemon migrate [--dry-run] [--json]`。此后系统包的应用升级请在终端执行 `sudo hs-prx update app`（下载对应 deb/rpm、按 `SHA256SUMS.txt` 校验并由 dpkg/rpm 安装），Web「一键升级」只会给出这条提示。详见 [服务器部署指南](server.md)。

### Linux 配置系统重启自动启动

- **桌面环境一键配置**：在界面 **设置** 页点击 **开机后台自启**，自动调用系统 Polkit（`pkexec`）弹窗获取管理员授权后完成配置；点击 **登录后托盘自启** 则写入 `~/.config/autostart/hs-prx.desktop` 与用户级 systemd。
- **无头服务器命令行配置**（deb / rpm 已自带系统服务，只需 `sudo systemctl enable --now hs-prx`）：
  ```bash
  # 系统级服务（通电重启无需登录即运行，推荐服务器使用；可选 --memory-max 512M 限制内存）
  sudo hs-prx daemon install --system

  # 查看将要使用的系统级 systemd 单元
  hs-prx daemon unit --system

  # 或用户级后台服务（自动开启 loginctl enable-linger）
  hs-prx daemon install

  # 检查运行状态与重启就绪情况
  hs-prx daemon status
  ```

### Linux 卸载

```bash
# 1. 停止并移除自启服务
hs-prx daemon uninstall || true

# 2. 使用系统包管理器卸载
sudo apt remove hs-prx-desktop hs-prx       # Debian / Ubuntu
# sudo dnf remove hs-prx-desktop hs-prx     # Fedora / RHEL / Rocky

# 3. （可选）清除配置与数据目录（删除前请确认已备份）
sudo rm -rf /etc/hs-prx /var/lib/hs-prx          # 系统包 / root 安装
rm -rf ~/.config/hs-prx ~/.local/share/hs-prx    # 桌面版 / 普通用户安装
```

---

## 三、一键安装脚本（自动识别芯片架构）

适合快速安装最新稳定版（自动下载对应架构纯原生包并校验 `SHA256SUMS.txt`）：

```bash
curl -fsSL https://raw.githubusercontent.com/6667084/HS-PRX/main/scripts/install.sh | sh
```

如需指定自定义命令行目录：

```bash
HS_PRX_BIN_DIR=/usr/local/bin curl -fsSL https://raw.githubusercontent.com/6667084/HS-PRX/main/scripts/install.sh | sh
```

---

## 四、Docker 容器

官方镜像 `ghcr.io/6667084/hs-prx:<版本>` 与 `compose.yml`（Linux 服务器默认 host 网络）、`compose.bridge.yml`（macOS Docker Desktop / OrbStack 或需要网络隔离）的使用方法、无法拉取 GHCR 时的离线镜像包 `hs-prx-image_<版本>_linux_<amd64|arm64>.tar.gz` 以及从 deb 迁移到容器的步骤，见 [服务器部署指南](server.md)。

---

## 五、SHA-256 完整性校验

每次版本发布均附带 `SHA256SUMS.txt` 校验清单：

```bash
# macOS
shasum -a 256 -c --ignore-missing SHA256SUMS.txt

# Linux
sha256sum -c --ignore-missing SHA256SUMS.txt
```

---

## 六、从源码构建系统安装包

需安装 Go 1.24+；构建 Linux `.deb` / `.rpm` 需安装 `nfpm`（macOS 可运行 `brew install nfpm`）：

```bash
# Apple Silicon M 系列 Mac：仅快速产出纯原生 arm64.dmg 与 tar.gz
make package-macos-arm64

# macOS 全量：产出 arm64/amd64/universal .dmg、universal .pkg 与 .tar.gz
make package-macos

# macOS 或 Linux：交叉编译并打包 Linux 无头版 .deb / .rpm / .tar.gz（amd64 + arm64）
make package-linux-headless

# Linux（需安装 libgtk-3-dev libwebkit2gtk-4.1-dev pkg-config 与 nfpm）：产出桌面版 + 无头版
make package-linux
```

所有生成的安装包均输出至项目根目录的 `dist/` 文件夹。版本号默认取 `Makefile` 的 `VERSION`，可用 `VERSION=x.y.z make …` 临时覆盖。容器镜像、测试与发布流程见 [开发、测试与发布手册](development.md)。
