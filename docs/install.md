# 安装与卸载指南 / Installation & Uninstall Guide

[中文](#中文) | [English](#english)

---

<a id="中文"></a>

## 中文

HS-PRX 为 **macOS** 与 **Linux** 提供原生系统安装包（`.dmg`、`.pkg`、`.deb`、`.rpm`）以及轻量压缩包（`.tar.gz`）和一键安装脚本。所有发布包均可在 **[GitHub Releases](https://github.com/6667084/HS-PRX/releases/latest)** 获取。

---

### 1. macOS 安装

系统要求：**macOS 12.0（Monterey）及以上**，原生支持 Apple Silicon（M1 / M2 / M3 / M4）与 Intel 芯片。

#### 方式 1：`.dmg` 磁盘映像（推荐桌面用户）

1. 下载 `HS-PRX-<版本>-macos-universal.dmg`（或按需选择 `arm64.dmg` / `amd64.dmg`）。
2. 双击打开 `.dmg`，将 **HS-PRX.app** 拖入右侧 **Applications（应用程序）** 文件夹。
3. 在「应用程序」或聚焦搜索（Spotlight）中打开 **HS-PRX**。
4. （可选）如需同时在终端使用 `hs-prx` 命令，创建软链接：
   ```bash
   sudo mkdir -p /usr/local/bin
   sudo ln -sf /Applications/HS-PRX.app/Contents/MacOS/hs-prx /usr/local/bin/hs-prx
   hs-prx version
   ```

#### 方式 2：`.pkg` 原生安装向导（推荐同时需要 App + CLI）

1. 下载 `HS-PRX-<版本>-macos-universal.pkg`。
2. 双击运行安装向导（无需 Rosetta 2），自动完成：
   - 安装桌面应用至 `/Applications/HS-PRX.app`
   - 自动链接命令行工具 `/usr/local/bin/hs-prx`
3. 安装后既可从「应用程序」打开桌面托盘应用，也可直接在终端执行 `hs-prx status` 等命令。

#### 首次打开提示「无法验证开发者 / 已损坏」如何放行？

开源发布包默认采用 ad-hoc 本地签名（未付费购买 Apple Developer 公证证书），macOS Gatekeeper 首次启动可能拦截。任选其一放行即可：

- **图形界面**：打开「系统设置 → 隐私与安全性」，在底部找到 HS-PRX 提示并点击 **仍要打开**。
- **终端命令（一步放行）**：
  ```bash
  xattr -dr com.apple.quarantine /Applications/HS-PRX.app
  open /Applications/HS-PRX.app
  ```

#### macOS 配置系统重启自动启动

```bash
# 登录桌面时静默常驻顶部菜单栏托盘（推荐个人 Mac）
hs-prx daemon install --mode app

# 仅后台守护服务（不弹出窗口，通过 http://127.0.0.1:23330 或随时打开 HS-PRX.app 接管）
hs-prx daemon install

# （可选）Mac mini / 服务器无人值守：未登录桌面、通电重启即自动拉起
sudo hs-prx daemon install --system

# 检查重启就绪状态
hs-prx daemon status
```

#### macOS 卸载

```bash
# 1. 如安装过开机自启，先卸载守护服务
hs-prx daemon uninstall || true
# sudo hs-prx daemon uninstall --system || true

# 2. 删除应用与 CLI 软链接
rm -rf /Applications/HS-PRX.app
sudo rm -f /usr/local/bin/hs-prx

# 3. （可选）彻底清除本地配置、内核与规则数据
rm -rf ~/.config/hs-prx "$HOME/Library/Application Support/hs-prx"
```

---

### 2. Linux 安装

HS-PRX 为 Linux 提供两种发行变体（同一台机器二选一，包管理器自动互斥替换）：

- **桌面版（`hs-prx-desktop`）**：内置 GTK3 + WebKitGTK 4.1 独立窗口、系统托盘、桌面快捷方式、应用图标、CLI 与 systemd 服务单元。
- **服务器 / 无头版（`hs-prx`）**：纯静态编译（`CGO_ENABLED=0`），**零图形库依赖**，适合云服务器、软路由、Docker 宿主机与树莓派，内置 Web UI（`127.0.0.1:23330`）、CLI 与 systemd 服务单元。

#### Debian / Ubuntu / Linux Mint / Pop!_OS（`.deb`）

```bash
# 桌面环境（自动安装 libgtk-3 与 libwebkit2gtk-4.1 依赖）
sudo apt update
sudo apt install ./hs-prx-desktop_1.1.0_amd64.deb    # ARM64 请换为 arm64.deb

# 或无头服务器 / 仅命令行（零图形依赖）
sudo apt install ./hs-prx_1.1.0_amd64.deb            # ARM64 请换为 arm64.deb
```

#### Fedora / RHEL / Rocky Linux / AlmaLinux / openSUSE（`.rpm`）

```bash
# 桌面环境（Fedora / RHEL / Rocky）
sudo dnf install ./hs-prx-desktop-1.1.0-1.x86_64.rpm  # ARM64 请换为 aarch64.rpm

# 或无头服务器 / 仅命令行（零图形依赖）
sudo dnf install ./hs-prx-1.1.0-1.x86_64.rpm          # ARM64 请换为 aarch64.rpm

# openSUSE 用户可使用 zypper
sudo zypper install --allow-unsigned-rpm ./hs-prx-1.1.0-1.x86_64.rpm
```

#### Linux 配置系统重启自动启动

安装包已预置 `/usr/lib/systemd/system/hs-prx.service` 与 `/usr/lib/systemd/user/hs-prx.service`，推荐直接使用内置命令自动完成 `linger` 检测与服务注册：

```bash
# 当前用户后台自启（自动尝试启用 loginctl enable-linger，确保重启后无需登录即启动）
hs-prx daemon install

# 桌面环境登录自启托盘（写入 ~/.config/autostart/hs-prx.desktop）
hs-prx daemon install --mode app

# 无头服务器推荐：系统级服务（通电重启立即运行）
sudo hs-prx daemon install --system

# 检查运行状态与 reboot_ready
hs-prx daemon status
```

#### Linux 卸载

```bash
# 1. 停止并移除自启服务
hs-prx daemon uninstall || true
# sudo hs-prx daemon uninstall --system || true

# 2. 使用系统包管理器卸载
sudo apt remove hs-prx-desktop hs-prx       # Debian / Ubuntu
# sudo dnf remove hs-prx-desktop hs-prx     # Fedora / RHEL / Rocky

# 3. （可选）清除配置与数据目录
rm -rf ~/.config/hs-prx ~/.local/share/hs-prx
```

---

### 3. 一键安装脚本（快速部署）

适合 CI、远程 SSH 或个人快速安装最新稳定版（自动校验 `SHA256SUMS.txt`）：

```bash
curl -fsSL https://raw.githubusercontent.com/6667084/HS-PRX/main/scripts/install.sh | sh
```

可指定自定义安装目录：

```bash
HS_PRX_BIN_DIR=/usr/local/bin curl -fsSL https://raw.githubusercontent.com/6667084/HS-PRX/main/scripts/install.sh | sh
```

---

### 4. SHA-256 完整性校验

每次 GitHub Release 均附带 `SHA256SUMS.txt`：

```bash
# Linux
sha256sum -c --ignore-missing SHA256SUMS.txt

# macOS
shasum -a 256 -c --ignore-missing SHA256SUMS.txt
```

---

### 5. 从源码构建系统安装包

需要 Go 1.24+；构建 Linux `.deb` / `.rpm` 需安装 [`nfpm`](https://nfpm.goreleaser.com/)（macOS 可执行 `brew install nfpm`）：

```bash
# macOS：一键产出 Universal/arm64/amd64 .dmg、Universal .pkg 与 .tar.gz
VERSION=1.1.0 make package-macos

# macOS 或 Linux：交叉编译并打包 Linux 无头版 .deb / .rpm / .tar.gz（amd64 + arm64）
VERSION=1.1.0 make package-linux-headless

# Linux（需 libgtk-3-dev libwebkit2gtk-4.1-dev pkg-config + nfpm）：产出桌面版 + 无头版 .deb / .rpm
VERSION=1.1.0 make package-linux
```

所有生成的安装包均输出至项目根目录的 `dist/` 文件夹。

---

<a id="english"></a>

## English

HS-PRX provides native OS installers for **macOS** (`.dmg`, `.pkg`) and **Linux** (`.deb`, `.rpm`), alongside `.tar.gz` archives and a verified one-line install script. All assets are published on **[GitHub Releases](https://github.com/6667084/HS-PRX/releases/latest)**.

### 1. macOS

Requires **macOS 12.0+** (Apple Silicon & Intel natively supported).

- **`.dmg` Disk Image (Recommended for desktop)**: Download `HS-PRX-<ver>-macos-universal.dmg`, open it, and drag **HS-PRX.app** into **Applications**.
- **`.pkg` Installer (App + CLI)**: Download `HS-PRX-<ver>-macos-universal.pkg` and double-click to install `/Applications/HS-PRX.app` and symlink `/usr/local/bin/hs-prx` natively (no Rosetta 2 required).
- **Gatekeeper (unsigned open-source build)**: If macOS warns on first launch, allow it in **System Settings → Privacy & Security → Open Anyway**, or run:
  ```bash
  xattr -dr com.apple.quarantine /Applications/HS-PRX.app
  ```
- **Auto-Start on Reboot**:
  ```bash
  hs-prx daemon install --mode app       # Start minimized in menu bar on login
  hs-prx daemon install                  # Background daemon on login
  sudo hs-prx daemon install --system    # Pre-login LaunchDaemon (unattended reboot)
  ```
- **Uninstall**: `hs-prx daemon uninstall`, then remove `/Applications/HS-PRX.app` and `/usr/local/bin/hs-prx`.

### 2. Linux

Choose either **`hs-prx-desktop`** (GTK3 + WebKitGTK 4.1 tray app, desktop entry, icon, CLI, systemd units) or **`hs-prx`** (static zero-GUI headless build for servers, CLI, Web UI, systemd units):

- **Debian / Ubuntu (`.deb`)**:
  ```bash
  sudo apt install ./hs-prx-desktop_1.1.0_amd64.deb   # Desktop
  sudo apt install ./hs-prx_1.1.0_amd64.deb           # Headless server
  ```
- **Fedora / RHEL / Rocky / openSUSE (`.rpm`)**:
  ```bash
  sudo dnf install ./hs-prx-desktop-1.1.0-1.x86_64.rpm   # Desktop
  sudo dnf install ./hs-prx-1.1.0-1.x86_64.rpm           # Headless server
  ```
- **Auto-Start on Reboot**:
  ```bash
  hs-prx daemon install                  # systemd --user + loginctl enable-linger
  hs-prx daemon install --mode app       # Desktop tray autostart (~/.config/autostart)
  sudo hs-prx daemon install --system    # System-wide service (recommended for servers)
  hs-prx daemon status                   # Verify running state & reboot_ready
  ```

### 3. Checksums & Building From Source

Verify downloads with `sha256sum -c --ignore-missing SHA256SUMS.txt` (Linux) or `shasum -a 256 -c --ignore-missing SHA256SUMS.txt` (macOS). Build locally via `make package-macos`, `make package-linux-headless`, or `make package-linux` (requires Go 1.24+ and `nfpm`). Output artifacts appear in `dist/`.
