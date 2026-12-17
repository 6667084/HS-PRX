# 开发、测试与发布手册

面向维护者和接手的智能体：仓库怎么组织、怎么在隔离环境里构建和测试、发版前要做哪些端到端验证、发布流水线怎么跑，以及踩过的坑。强制规则以 [AGENTS.md](../AGENTS.md) 为准，项目当前状态见 [status.md](status.md)。

---

## 一、环境要求

| 用途 | 需要 |
|---|---|
| 编译与单元测试 | Go 1.24 及以上（CI 固定 1.24）。只用标准库，不需要拉依赖 |
| macOS 桌面版 | Xcode 命令行工具（CGO 编译 Cocoa / WebKit 代码），`MACOSX_DEPLOYMENT_TARGET=12.0`（Makefile 已默认） |
| Linux 桌面版 | `libgtk-3-dev`、`libwebkit2gtk-4.1-dev`、`pkg-config`，只能在 Linux 上构建 |
| deb / rpm 打包 | [nfpm](https://nfpm.goreleaser.com/)（macOS：`brew install nfpm`） |
| 容器镜像 | Docker 与 buildx 插件；构建 CA 证书层需要能拉取 `alpine:3.22`（拉不到时设 `CERTS_IMAGE`） |
| 端到端验证 | Docker（Docker Desktop、OrbStack 均可），见第五节 |
| 内置资源下载 | 能访问 GitHub；设置 `GITHUB_TOKEN` 可避免 API 限流 |

## 二、仓库结构

| 路径 | 职责 |
|---|---|
| `cmd/hs-prx/main.go` | 命令行入口：全局参数（`--json`、`--api`、`--token`）、子命令分发与大部分子命令实现 |
| `cmd/hs-prx/web.go` | `hs-prx web …`：启用、改密、对外域名、反代配置片段、令牌 |
| `cmd/hs-prx/doctor.go`、`healthcheck.go` | `hs-prx doctor` 与容器健康检查 |
| `cmd/hs-prx/port_docker.go` | `port add --docker`：探测 docker0 网桥地址、生成容器代理写法 |
| `cmd/hs-prx/credinput.go`、`tty_*.go` | `--pass-stdin` / `--pass-file` 读取、终端不回显输入 |
| `internal/app` | 核心引擎 `Engine`（配置热更新、内核生命周期、状态快照）、**版本号 `Version`**、部署环境识别、DNS 监控、监听地址守护 |
| `internal/api` | 本地 REST / SSE 接口与内嵌 Web：路由注册在 `server.go`；登录锁定 `login_guard.go`；转发头信任 `proxy_trust.go`；未登录中性页面 `neutral_pages.go`；Web 未启用提示页与升级指引 `web_prompt.go` |
| `internal/config` | 配置结构与校验、原子存储 `Store`、目录解析 `paths.go`、1.10.x 目录迁移 `paths_migrate.go`、密码哈希 `password.go`、对外域名 `hosts.go`、导入导出 `backup.go`、分流规则 `rules.go`、`anytls://` 链接解析 `uri.go` |
| `internal/singbox` | 生成内核配置 `compiler.go`、内核进程管理 `manager.go`、查找内置内核与规则 `bundled.go`、旧文件名接管 `legacy.go`、Clash API 热切 `clash.go` |
| `internal/health` | 节点健康探测、故障转移状态机、本机断网与休眠识别 |
| `internal/updater` | 内核与规则自动更新 `updater.go`、应用自升级 `self_update.go`、deb / rpm 包升级 `package_update.go`、安装方式识别 `install_kind.go` |
| `internal/daemon` | systemd / launchd 单元生成与安装、进程锁、系统目录迁移 |
| `internal/doctor` | 自检项与探测逻辑 |
| `internal/desktop` | 原生桌面：macOS（`desktop_darwin.go` + `.m`）、Linux GTK（`desktop_linux.go` + `.c`），构建标签 `desktop`；无头构建用 `desktop_headless.go` 空实现 |
| `internal/ui/static` | 内嵌前端：`index.html`、`app.js`、`app.css`、`login.html`（无构建步骤，直接编辑） |
| `internal/geoip`、`notify`、`stats` | 国家代码与国旗、系统通知、流量统计与热力图 |
| `packaging/linux` | systemd 单元（`hs-prx.service` 由生成器决定，见第四节）、桌面入口、postinstall / preremove 脚本 |
| `scripts/` | `fetch-bundled-assets.sh`（下载内核与规则）、`build-linux.sh`、`package-linux.sh`、`build-macos-app.sh`、`package-macos.sh`、`build-image.sh`、`install.sh`（一键安装脚本，用户从 `main` 分支直接下载） |
| `Dockerfile`、`compose.yml`、`compose.bridge.yml` | scratch 镜像与两种编排（host 网络 / bridge 网络） |
| `.github/workflows` | `ci.yml`（推送 `main` 与 PR）、`release.yml`（推送 `v*` 标签） |
| `docs/`、`assets/` | 用户文档与截图、应用图标 |
| `dist/`、`.cache/` | 构建产物与下载缓存（已忽略，不提交） |

## 三、运行时目录

| 场景 | 配置目录 | 数据目录 |
|---|---|---|
| macOS | `~/.config/hs-prx` | `~/Library/Application Support/hs-prx` |
| Linux 普通用户 / 桌面版 / 脚本安装 | `~/.config/hs-prx` | `~/.local/share/hs-prx`（设置了 `XDG_DATA_HOME` 时为 `$XDG_DATA_HOME/hs-prx`） |
| deb / rpm 系统服务；以及 `/etc/hs-prx` 已存在时的 Linux root | `/etc/hs-prx` | `/var/lib/hs-prx` |
| 容器 | `/data/config` | `/data/state` |

- Linux root 使用系统目录的条件（`internal/config/paths.go` 的 `systemDirsActive`）：`/etc/hs-prx/config.json` 已存在；或 `/etc/hs-prx` 目录存在、且 `~/.config/hs-prx/config.json` 不存在。deb / rpm 与 root 执行 `daemon install --system` 会创建系统目录；脚本安装的 root 沿用 `$HOME` 布局。
- `HS_PRX_CONFIG_DIR` / `HS_PRX_DATA_DIR` 覆盖以上全部；设置后，若该目录下没有运行中的实例，命令行**不会**回退连接默认的 `127.0.0.1:23330`。
- 数据目录下：`bin/hs-prx-core`（托管更新的内核）、`rules/*.srs`、`runtime/`（`core.json`、`core.pid`、`api-listen.json` 实际监听地址、`desktop.key` 桌面密钥、`hs-prx.lock`）、`stats.json`、`updater-state.json`、`hs-prx.log`。
- 其他环境变量：
  - `HS_PRX_BUNDLED_DIR`：只在该目录查找内置内核与规则，测试与自定义布局用；
  - `HS_PRX_CONTAINER=1`：镜像内设置，标记容器安装；
  - `HS_PRX_DEPLOY_ENV`：覆盖部署环境识别；
  - `HS_PRX_UPDATE_GOLDEN=1`：重新生成测试金样。

## 四、构建与测试

### 常用命令

```bash
go vet ./... && go vet -tags desktop ./...
go test -race ./...                     # 无头构建的全部测试
go test -tags desktop -race ./...       # 桌面构建（macOS 上需要 CGO）
make build                              # dist/hs-prx（当前平台）
make build-desktop                      # dist/hs-prx-desktop（macOS 桌面）
make package-macos-arm64                # Apple Silicon .dmg + tar.gz
make package-linux-headless             # Linux 无头版 deb / rpm / tar.gz（amd64 + arm64，可在 macOS 交叉构建）
make image                              # 本机架构镜像，加载到本地 Docker
make image-save                         # amd64 + arm64 离线镜像包
```

版本号默认取 `Makefile` 的 `VERSION`，可用 `VERSION=x.y.z make …` 临时覆盖。

### 在隔离环境里手动运行

```bash
export HS_PRX_CONFIG_DIR="$(mktemp -d)" HS_PRX_DATA_DIR="$(mktemp -d)"
make build
./dist/hs-prx serve --listen 127.0.0.1:0 &     # 随机端口；实际地址写入 $HS_PRX_DATA_DIR/runtime/api-listen.json
echo $! > /tmp/hs-prx-dev.pid
./dist/hs-prx status --json                    # 命令行自动读取上面的实际地址
kill "$(cat /tmp/hs-prx-dev.pid)"              # 停之前可用 ps -p <PID> -o pid,lstart,command= 核对
```

需要真实内核时，先执行 `scripts/fetch-bundled-assets.sh`（输出到 `dist/.bundled-<os>-<arch>/`），再设 `HS_PRX_BUNDLED_DIR` 指向该目录。

桌面版：`make build-desktop` 后用同样的环境变量运行 `./dist/hs-prx-desktop app --listen 127.0.0.1:0`。要在浏览器里以桌面窗口的身份访问，打开 `http://<实际地址>/?desktop=1&dk=<$HS_PRX_DATA_DIR/runtime/desktop.key 的内容>`。浏览器只用 Chrome for Testing 等隔离浏览器，不要用日常浏览器。

### 测试约定

- 测试一律用 `t.TempDir()` 与 `127.0.0.1:0`，不得读写用户真实目录或连接本机正在运行的 HS-PRX。
- 修复 bug 先写能复现的测试；安全相关逻辑（认证、Host / Origin、转发头、密码、升级、迁移）必须有正反两面的用例。
- **包内单元金样**：`packaging/linux/hs-prx.service` 必须与生成器输出逐字节一致（`TestPackagedSystemUnitMatchesGenerator`）。改了 `internal/daemon` 的单元模板后执行：
  ```bash
  HS_PRX_UPDATE_GOLDEN=1 go test ./internal/daemon/ -run TestPackagedSystemUnitMatchesGenerator
  ```
- CI 还会检查：`compose*.yml` 的默认镜像版本与 `Makefile` 一致、`docker buildx build --check .`、`shellcheck scripts/install.sh scripts/build-image.sh`。改这些文件前可在本地先跑一遍。

## 五、端到端验证

单元测试覆盖不到系统集成。按改动范围选做下表中的项目，结果写进 [status.md](status.md) 第三节。

| 改动范围 | 验证方法 | 必须看到 |
|---|---|---|
| deb / rpm、systemd 单元、postinstall、目录迁移 | 带 systemd 的容器（见下）里 `dpkg -i` / `rpm -i` 新包 | `systemctl enable --now hs-prx` 后为 active；进程为 `hs-prx-core run -c /var/lib/hs-prx/runtime/core.json`；`/etc/hs-prx`、`/var/lib/hs-prx` 权限 0700；`hs-prx doctor` 无错误 |
| 升级与回滚 | 同一容器先装上一版本并写入配置，再装新版本，最后装回旧版本 | 配置、节点、密码迁移正确；`MIGRATED.txt` 存在；旧版本仍能启动 |
| 认证、Host / Origin、反向代理 | Nginx 或 Caddy 原样使用 `hs-prx web proxy-config` 的输出，自签证书 | 中性登录页；`Set-Cookie` 带 `Secure`；写操作后能收到 SSE；跨站 Origin 和未声明主机名被拒；伪造 `X-Forwarded-For` 不能绕过锁定 |
| 容器、`compose*.yml`、`Dockerfile` | Docker-in-Docker 里原样运行 `compose.yml`（host 网络必须在 dind 里测，避免占用本机端口） | 健康检查 healthy；用户 65532、只读根、`CapDrop [ALL]`；`docker exec hs-prx hs-prx status` 可用；`docker logs` 里没有密码；重建后配置还在 |
| `scripts/install.sh` | systemd 容器里以 `--non-interactive` 运行真实脚本，用本地 HTTP 服务模拟 GitHub Release（`HS_PRX_GITHUB_MIRROR` 指向它） | 防火墙规则没变（除非传 `--open-firewall`）；配置里没有明文密码；journal 里没有密码 |
| 桌面端 | 第四节的桌面隔离运行 + 浏览器 | 界面能读写配置；没有页面报错 |
| 应用升级链路 | 本地模拟发布源，或发版后用真实 Release | 自升级 / 包升级后版本正确，服务自动重启 |

**带 systemd 的测试容器**：

```dockerfile
FROM debian:13
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update && apt-get install -y --no-install-recommends systemd systemd-sysv dbus ca-certificates curl procps iproute2 \
 && apt-get clean && systemctl mask getty@tty1.service systemd-logind.service console-getty.service
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]
```

```bash
docker build -t hsprx-e2e-systemd:debian13 <上面 Dockerfile 所在目录>
docker run -d --name hsprx-e2e --privileged --cgroupns=private --tmpfs /run --tmpfs /run/lock \
  -v "$PWD/dist:/pkgs:ro" hsprx-e2e-systemd:debian13
docker exec hsprx-e2e sh -c 'systemctl is-system-running --wait; dpkg -i /pkgs/hs-prx_<版本>_<架构>.deb && systemctl enable --now hs-prx'
```

**Docker-in-Docker**：`docker run -d --privileged --name hsprx-dind docker:dind`，把 `compose.yml` 和离线镜像包拷进去，用 `docker exec hsprx-dind docker load -i …` 与 `docker compose up -d` 测试。

测试结束删除自己创建的容器和镜像（按名称删除，不要清理别的容器）。

**独立评审**：安全相关或大范围改动完成后，请另一个模型或智能体做一次代码评审，再做一次对抗测试（为校验逻辑找边界条件并写测试验证）。评审结论要复现或读代码确认后再改。

## 六、发布流水线

### 工作流

- **`ci.yml`**（推送 `main`、PR）：
  - `test-linux`：vet、测试、构建 deb / rpm；
  - `test-macos`：vet、测试、构建 `.app` 与安装包；
  - `container`：compose 与 Dockerfile 检查、shellcheck、构建 amd64 镜像并冒烟测试。
- **`release.yml`**（推送 `v*` 标签，或手动触发并传入标签）：
  1. `build-macos`：`.dmg` ×3、`.pkg`、darwin `.tar.gz`；
  2. `build-linux-amd64`：amd64 桌面版 + 无头版，arm64 无头版；
  3. `build-linux-arm64-desktop`：在 arm64 运行器上构建 arm64 桌面版；
  4. `build-image`：先推送多架构镜像到 GHCR（`<版本>` 与 `latest`），再逐架构拉回导出离线镜像包；
  5. `publish`：附上 `compose*.yml`（默认镜像标签固定为本版本），生成覆盖全部附件的 `SHA256SUMS.txt`，创建 Release。

### 发版步骤

1. **递增版本号**：
   - 修改 `Makefile`、`internal/app/engine.go`、`scripts/build-linux.sh`、`build-macos-app.sh`、`package-linux.sh`、`package-macos.sh`、`compose.yml`、`compose.bridge.yml`；
   - 用 `grep -rn '<旧版本>' README.md docs/` 找出文档里指向「当前版本」的安装包文件名与镜像标签并替换；
   - 「自 1.11.0 起」「1.11.0 行为变更」这类历史表述保持不变。
2. **写记录**：在 [CHANGELOG.md](../CHANGELOG.md) 顶部写新版本条目，更新 [status.md](status.md)。
3. **验证**：跑完第四节全部命令和第五节相关的端到端验证。
4. **推送 `main`**（先向用户确认发布范围），等 CI 通过：`gh run watch <运行 ID>`。
5. **打标签**：`git tag vX.Y.Z && git push origin vX.Y.Z`，等 Release 工作流全部成功。
6. **核对附件**：
   ```bash
   gh release view vX.Y.Z --json assets --jq '.assets[].name'
   mkdir -p /tmp/rel && gh release download vX.Y.Z -D /tmp/rel && (cd /tmp/rel && sha256sum -c SHA256SUMS.txt)
   docker load -i /tmp/rel/hs-prx-image_X.Y.Z_linux_amd64.tar.gz
   docker image inspect ghcr.io/6667084/hs-prx:X.Y.Z --format '{{.Architecture}} {{.Config.User}} {{.Config.Cmd}}'
   ```
   macOS 上用 `shasum -a 256 -c`。
7. **改写 Release 说明**：标题 `HS-PRX vX.Y.Z · <主题>`，正文用简体中文，至少包括：
   - 本次更新；
   - 升级方式（应用内、`sudo hs-prx update app`、容器换镜像）；
   - 行为变更与注意事项；
   - 附件说明。

   改写命令：`gh release edit vX.Y.Z --title … --notes-file …`。

### 发版失败怎么办

- **Release 还没创建**（例如构建任务失败，`publish` 被跳过）：修复后提交，删除远端和本地标签（`git push origin :refs/tags/vX.Y.Z && git tag -d vX.Y.Z`），在修复后的提交上重新打同名标签推送。
- **Release 已经发布**：不要移动已发布的标签（用户和自升级可能已拉到），改发补丁版本 `vX.Y.(Z+1)`。
- **GHCR 新包默认私有**：第一次推送后要在 GitHub 包设置里手动设为 Public（工作流令牌没有修改可见性的权限）。`hs-prx` 包已是公开的。

### 升级内置内核版本

1. 修改 `scripts/fetch-bundled-assets.sh`、`build-linux.sh`、`build-macos-app.sh`、`package-macos.sh` 里的 `SINGBOX_VERSION`。
2. 在 `scripts/build-image.sh` 的 `expected_musl_sha256` 里加入新版本 amd64 / arm64 musl 包的 SHA-256。不加也行，但脚本会改为通过 GitHub API 读取，需要 `jq`。
3. 检查上游配置格式是否有不兼容变更（`internal/singbox/compiler.go`），并跑完整端到端验证。

## 七、踩坑记录

| 现象 | 原因与处理 |
|---|---|
| 镜像任务导出第二个架构时报 `cannot overwrite digest` | 经典镜像存储下，按同一清单摘要拉取第二个架构会冲突。`build-image.sh` 在每次拉取前先删除本地同名引用 |
| 官方 Linux 内核在 scratch 镜像里无法执行 | 默认包是 glibc 动态链接；镜像改用官方 `-musl` 静态包，容器内的内核更新也选 musl 版 |
| 1.10.x 系统服务报 `$HOME is not defined` | systemd 系统服务没有 `HOME`；1.11.0 起单元显式设置 `HS_PRX_CONFIG_DIR` / `HS_PRX_DATA_DIR`，并且路径解析不再依赖 `HOME` |
| 1.10.2 在 deb 安装上自升级后，`dpkg -V` 报文件不一致 | 自升级就地替换了包管理的文件；1.11.0 起 deb / rpm 只能经 dpkg / rpm 升级 |
| 开机时 Docker 网桥端口导致内核起不来 | docker0 可能晚于服务出现；监听地址不存在时先跳过该端口，出现后自动重载 |
| 反代后界面不刷新 | SSE 被缓冲；反代必须 `proxy_buffering off`、`proxy_read_timeout 3600s`、HTTP/1.1 |
| `GET /api/events` 返回 JSON 而不是事件流 | 事件流需要 `Accept: text/event-stream` 或 `?stream=1` |
| macOS 12–15 打不开（v1.2.1 修复） | 在新 SDK 上构建未设最低系统版本；必须设 `MACOSX_DEPLOYMENT_TARGET=12.0` |
| macOS 应用无响应（v1.2.2 修复） | AppKit 必须跑在主线程，`runtime.LockOSThread()` 要在 `init` 阶段调用 |
| 降级到 1.10.x 后服务起不来 | 旧版读不了密码哈希；见 [server.md](server.md) 第九节「降级注意」 |
| Linux 桌面第二次启动后，已运行的实例崩溃（1.12.0 开发中发现） | WebKitGTK 的 JavaScriptCore 用 `SIGUSR1` 暂停 GC 线程，不能再用这个信号做单实例唤起；改用数据目录 `runtime/desktop-activate.sock` |
| 让其他模型 / 智能体审查时动到了宿主的系统服务 | 非只读模式的审查会运行 `daemon install/uninstall`、`app` 等代码路径，曾对用户域 `io.hsprx.daemon` 执行 `launchctl bootout`。审查一律用只读模式，或在提示词里禁止这些命令并要求记录 PID；系统级行为放进容器里测 |
| 在无窗口管理器的 Xvfb 里用 `xdotool windowclose` 测关闭窗口，程序报 `BadDrawable` 退出码 1 | 该命令直接销毁 X 窗口，不是真实的关闭操作；测试要发送 `WM_DELETE_WINDOW` 客户端消息 |
| `llvm-windres` 编译 `.rc` 时传 `-D STR="1.16.0"` 或给 `aarch64-w64-mingw32-windres` 传 `-F pe-arm64` 报错 | `scripts/build-windows.sh` 改为生成临时 `version.rh` 并在 `.rc` 中直接使用数值常量（不 `#include <winver.h>`），前缀版 `*-windres` 不传 `-F` |
| Go `-race` 在 `windows/arm64` 上不受上游支持 | CI 的 `test-windows`（`windows-latest` `amd64`）跑 `go test -race`，`test-windows-arm64`（`windows-11-arm`）跑 `go test ./...` |
| `scripts/fetch-bundled-assets.sh` 读取环境变量 `OUT_DIR` 而非位置参数 `$1` | `scripts/build-windows.sh` 必须显式传入 `OUT_DIR="$STAGE_DIR"`，避免覆盖外层 `OUT_DIR` |
| macOS 15 上 `hdiutil create -srcfolder` 未传 `-size` 时偶发 `No space left on device` | `scripts/package-macos.sh` 现先用 `du -sm` 估算目录大小并追加 `+64 MiB` 余量传 `-size "${size_mb}m"`，同时每个 DMG 打包完成后及时清理临时 stage 目录 |

---

## Windows 交叉构建与 Ed25519 发布签名配置

- **本地交叉构建（macOS / Linux + LLVM-MinGW UCRT）**：
  - 安装 `llvm-mingw` UCRT 工具链并加入 `PATH`，执行：
    ```bash
    GOARCH=amd64 MODE=both PACKAGE=0 ./scripts/build-windows.sh
    GOARCH=arm64 MODE=both PACKAGE=0 ./scripts/build-windows.sh
    ```
  - 在装有 Inno Setup 6（`ISCC.exe`）的 Windows 主机或 GitHub Actions（`windows-latest` / `windows-11-arm`）上设置 `PACKAGE=1` 即可同时产出 Per-User 与 Machine `.exe` 安装包。
- **Ed25519 发布清单签名（`SHA256SUMS.txt.sig`）**：
  - 使用内置工具生成密钥对：`go run ./cmd/sign-manifest -keygen -out-key release.key`；
  - 将公钥 hex 写入 GitHub 仓库变量 `RELEASE_SIGNING_PUBLIC_KEYS`，将私钥写入受保护的 GitHub Secret `RELEASE_SIGNING_PRIVATE_KEY`（两者必须同时配置，Release 工作流会在发布前强制校验签名与公钥匹配）。
