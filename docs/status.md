# 项目现状与交接

> **最后更新：2026-12-17**（**v1.16.1 已正式发布**：修复 Windows DNS 渲染崩溃与测试失效、macOS 初始 `no such host` 误报、远端/直连 DNS 排序与自动选优、设置页 DNS/缓存/Hosts 默认折叠、节点页一键折叠与持久化、UDP vs TCP/DoH 测速校准；全平台 5 路 CI 与 7 路 Release 全部通过，32 个附件、SHA-256、Ed25519 签名与离线镜像校验通过）。
> 本文件记录「现在是什么状态、还差什么、为什么这样设计」，是新接手的智能体或维护者首先要读的文件。**每次任务结束都要更新**（规则见 [AGENTS.md](../AGENTS.md) 第六节）。文档与代码或实测结果冲突时，以代码和实测为准，并修正本文件。

---

## 一、当前版本与发布状态

| 项目 | 状态 |
|---|---|
| 最新发布 | **v1.16.1 · 修复 Windows/macOS DNS 测试异常、DNS 排序与自动选优、默认折叠及节点一键折叠持久化**（2026-12-17）：<https://github.com/6667084/HS-PRX/releases/tag/v1.16.1> |
| 代码中的版本号 | `Makefile` `VERSION ?= 1.16.1`，`internal/app/engine.go` `Version = "1.16.1"` |
| 最近一次 CI / Release | CI（运行 `50070061040`：`test-linux`、`test-macos`、`container`、`test-windows`、`test-windows-arm64` 5/5 全部通过）与 Release 工作流（运行 `50071194923`：macOS / Linux / Windows `amd64`+`arm64` / 容器 7/7 全部通过） |
| Release 附件 | 32 个附件：macOS 6 + Linux 12 + Windows 8（Per-User `setup.exe` ×2、Machine `machine-setup.exe` ×2、便携 `.zip` ×2、无头 `-headless.zip` ×2）+ 容器离线镜像 2 + `compose*.yml` 2 + `SHA256SUMS.txt` + Ed25519 签名 `SHA256SUMS.txt.sig`；全部下载后 30/30 `shasum -a 256 -c` 校验通过、Ed25519 验签通过 |
| 容器镜像 | `ghcr.io/6667084/hs-prx:1.16.1` 与 `latest`（amd64 / arm64 多架构）；离线包 `hs-prx-image_1.16.1_linux_arm64.tar.gz` 已 `docker load` 验证（`arm64 65532:65532 [/usr/bin/hs-prx]`） |
| 内置内核 | 上游 sing-box **1.14.6**，以 `hs-prx-core` / `hs-prx-core.exe` 分发；容器内使用官方静态 musl 版；Windows 桌面额外内置对应架构 `WebView2Loader.dll`（1.0.4402.50，BSD-3） |
| 开放议题 | 无（`gh issue list`） |

## 二、三种使用方式

| 方式 | 交付物 | 入口文档 | 验证情况（1.11.0 起，1.12.0 补充） |
|---|---|---|---|
| 桌面版 | macOS `.dmg` / `.pkg`；Linux `hs-prx-desktop` deb / rpm；Windows `HS-PRX-*-setup.exe` / `machine-setup.exe` / `.zip` | [install.md](install.md)、[desktop.md](desktop.md)、[user-guide.md](user-guide.md) | macOS 与 Linux 见下方记录；Windows 已在 GitHub Actions `windows-latest`（`amd64`，`-race` + `-tags desktop` + Inno Setup 打包 + 隔离 CLI 冒烟）与 `windows-11-arm`（`arm64`，`-tags desktop` + Inno Setup 打包）全部实测通过，**真实 Windows 交互桌面 GUI / Wintun 驱动 / SCM 服务行为待 Windows 实机复测** |
| 纯终端 | Linux `hs-prx` deb / rpm；`scripts/install.sh`；Windows `-headless.zip` & `scripts/install.ps1` | [server.md](server.md)、[install.md](install.md) | Debian 13 + systemd 容器实测通过；Windows `amd64`/`arm64` 无头构建与隔离 CLI 冒烟已在 Windows CI 通过，`install.ps1` 待 Windows 实机复测 |
| Docker 容器 | `ghcr.io/6667084/hs-prx`、`compose.yml`（host 网络）、`compose.bridge.yml` | [server.md](server.md) 第二、四、七、八节 | 在 Docker-in-Docker 里原样运行 `compose.yml`：加固参数、健康检查、`docker exec` 命令行、重建后配置保留、deb → 容器迁移均通过 |

## 三、验证覆盖

### 已验证（1.16.1）

- 本地构建与测试：`node --check internal/ui/static/app.js`、`git diff --check`、`go vet ./...`、`go vet -tags desktop ./...`、`GOOS=windows GOARCH=amd64/arm64 CGO_ENABLED=0 go vet ./...`、`go test -race ./...`（19 包 302 项）、`go test -tags desktop -race ./...`（19 包 303 项）、`CGO_ENABLED=0 go build ./...`、`make build`、`make build-desktop`、`sing-box 1.14.6 check`（验证 TUN 精准直连 DNS 放行规则）全部通过；`go.mod` 零第三方依赖。
- 隔离浏览器端到端验证（Playwright / Chrome for Testing，隔离临时配置目录 + 随机端口）：
  - 默认折叠：设置页 `#dnsMainCard`、`#dnsAdvancedFold`、`#dnsCacheCard`、`#dnsHostsCard` 初始全部折叠；
  - 远端与直连 DNS 排序与策略：按钮与键盘 `ArrowUp`/`ArrowDown` 重排（含焦点保持）、WAI-ARIA `radiogroup` 键盘切换 `order`/`fastest`、未测速候选自动触发全池测速并按 `effective_score_ms` 重排、宽窄视口（1120px / 760px）浅深双主题 0 水平溢出；
  - 节点页一键折叠/展开（`#nodesToggleAllGroupsBtn`）及 `localStorage` 跨刷新持久化（全折叠 / 全展开 / 混合状态）；
  - 模拟 Windows 桌面环境（`os: "windows"`、`system_proxy_takeover: true`、`wintun_tun: true`）：`#winTakeoverCard` 与远端/直连 DNS 列表及测速均正常执行、0 `pageerror`。
- 独立只读代码审计：Codex Astra 6.3（`codex exec --sandbox read-only`）全面审计全部 14 个改动文件，报告 5 项 P1 + 12 项 P2，全部逐条核实修复并补齐回归测试。
- 全平台 CI 与 Release 校验：
  - CI（运行 `50070061040`：`test-linux`、`test-macos`、`test-windows`、`test-windows-arm64`、`container` 5/5 全绿）；顺手修复 macOS 15 `hdiutil create` 块边界空间估算不足问题（`scripts/package-macos.sh` 显式加 `+64 MiB` 余量）；
  - Release（运行 `50071194923`：7/7 全绿）；下载全部 32 个附件，`shasum -a 256 -c SHA256SUMS.txt` 30/30 OK，`cmd/sign-manifest -verify` Ed25519 验签 OK，`compose*.yml` 锚定 `1.16.1`，`hs-prx-image_1.16.1_linux_arm64.tar.gz` `docker load` 检查 OK；GitHub Release 标题与正文已更新为简体中文：<https://github.com/6667084/HS-PRX/releases/tag/v1.16.1>。

### 已验证（1.16.0）

- 全平台 5 路 CI（运行 `49828620672`）：
  - `test-windows`（`windows-latest`，`amd64`）：`go vet`（双标签）、`go test -race -v ./...`、`CC=x86_64-w64-mingw32-gcc go test -race -tags desktop ./internal/desktop/...`、Inno Setup 6（`ISCC.exe`）打包 `HS-PRX-1.16.0-windows-amd64-{setup,machine-setup}.exe` 与双 `.zip`、隔离目录 `hs-prx.exe` CLI 冒烟测试全部通过；
  - `test-windows-arm64`（`windows-11-arm`，`arm64`）：原生 ARM64 `go vet`（双标签）、`go test ./...`、`go test -tags desktop ./internal/desktop/...` 与 `build-windows.sh` 全部通过；
  - `test-macos`（`macos-15-intel`，交叉编译 Universal + arm64 + amd64）、`test-linux`（`ubuntu-24.04`）、`container`（Dockerfile / compose 校验 + amd64 容器冒烟）全部通过。
- 发布与签名（Release 运行 `49830042118`）：
  - 7 个任务（含 `build-windows-amd64` 与 `build-windows-arm64` 双架构 Inno Setup `.exe`）全部成功；
  - 下载全部 32 个 Release 附件，`shasum -a 256 -c SHA256SUMS.txt` 30/30 OK，`cmd/sign-manifest -verify` 验证 `SHA256SUMS.txt.sig` 通过；
  - 抽检核对 Windows `amd64`/`arm64` 共 4 个 PE 二进制（`hs-prx.exe`、`HS-PRX-Desktop.exe`）架构正确且均内嵌官方 Ed25519 公钥，macOS `darwin-{arm64,amd64}.tar.gz` 内 `hs-prx` 与 `hs-prx-core` Mach-O 架构正确，`compose*.yml` 默认镜像标签锚定 `1.16.0`，`hs-prx-image_1.16.0_linux_arm64.tar.gz` 离线包 `docker load` 与元数据检查通过。
- 独立评审：Codex Astra 6.3（`--sandbox read-only`）审查全部 V1+V2 代码，确认并修复 7 项 P1 + 6 项 P2（共 13 项）。

### 已验证（1.12.0）

- 单元测试：`go vet`（两种构建标签）、`go test -race ./...`、`go test -tags desktop -race ./...`、`make build`、`CGO_ENABLED=0 go build ./...` 全部通过；Linux 桌面构建标签的 `go vet` 与 `go test` 在 Debian 13 容器里通过。
- 流量动效：隔离实例 + 真实内核端到端验证 `live_routes` 与 `recent_routes`（重启后仍保留）；浏览器里用模拟状态覆盖实时 / 最近 / 无记录、单端口视图、分组自动展开到在用节点、手动折叠保持、共享节点、停用端口、全部节点故障但走直连、被删节点、特殊 ID（`__proto__`、`constructor`、含冒号的分组 ID），控制台无报错。
- Linux 桌面（容器 + Xvfb）：第二次启动经 `runtime/desktop-activate.sock` 唤起已运行实例；无托盘时最小化启动约 5 秒后显示窗口；强提醒对话框打开时 SIGTERM 正常退出并清理套接字；关闭窗口退出码 0。
- 显式 `--api` 连不上时退出码 1，且不在隔离目录里创建或修改配置。
- 独立评审：Codex 评审前端 / 统计 / 桌面改动（16 条，修 14 条，2 条判定为原有设计）与整体改动；Antigravity CLI 与 Codex 各做一次全项目审查，确认的问题已修复（见第八节）。

### 已验证（1.11.0）

- 单元测试：`go test -race ./...`、`go test -tags desktop -race ./...`、`go vet`（两种构建标签）、`make build` 全部通过；`go.mod` 无任何依赖。
- deb + systemd：服务开箱运行；进程为 `hs-prx-core run -c /var/lib/hs-prx/runtime/core.json`；不依赖 `HOME`；包内单元与 `daemon install --system` 生成的逐字节一致；`systemd-analyze security` 评分约 6.2。
- 从 1.10.2 升级：配置、节点、统计自动迁移，旧密码自动转哈希后仍能登录；回滚装回 1.10.2 可用。
- 反向代理：Nginx 与 Caddy 原样使用 `hs-prx web proxy-config` 生成的配置，浏览器登录、改账号、SSE 推送、跨站拒绝、未声明主机名拒绝、伪造 `X-Forwarded-For` 无法绕过锁定。
- 容器：非 root（65532）、只读根文件系统、能力全丢弃、`no-new-privileges`、内存上限与日志轮转生效；`port add --docker` 的网桥端口不带认证返回 407、带认证返回 200。
- 发布：Release 附件下载后 `sha256sum -c` 全部通过；amd64 离线镜像包可 `docker load` 且架构、用户、启动命令正确。
- 独立评审：另一模型做了一次代码评审，确认的 6 条问题已修复；对抗测试共 81 项，74 项通过，7 项失败经逐条核对属于可接受的边界约定（见第四节最后一条）。

### 未验证（下次相关改动或发版时补测）

- **Windows 实机端到端验证（1.16.0 新增；原生 Windows 编译、单测、Inno Setup 打包与隔离 CLI 冒烟已在 GitHub Windows CI 通过，以下交互与内核驱动链路待 Windows 实机补测）**：
  - `HS-PRX-Desktop.exe` 在真实 Windows 10/11 上的 WebView2 渲染、Per-Monitor V2 DPI 缩放、Windows 11 圆角任务栏 Popover 与通知中心横幅；
  - WinINet 系统代理接管与异常退出恢复、Wintun TUN 网卡创建与动态 WFP 规则回收；
  - Windows Service SCM（`NT SERVICE\HS-PRX` 与 `LocalSystem`）、跨权限命名管道附着、一键迁移向导及外部更新协调器静默升级链路；
  - `scripts/install.ps1` 在真实 PowerShell 5.1 / 7 上的运行表现。
- RHEL 系（Fedora / Rocky / Alma）上真实安装 rpm 并运行 systemd 服务（只验证了 rpm 能构建）。
- amd64 架构的 deb 在真实机器上运行（端到端测试在 arm64 容器里做）。
- 真实的「1.11.0 → 1.12.0」包管理器升级：`sudo hs-prx update app` 只在模拟的发布源上走通过，可用本次 Release 实测。
- macOS 原生菜单栏 / 弹出面板的外观与交互（界面逻辑只在浏览器里验证）、真实 GNOME / KDE 上的 GTK 托盘窗口。
- Alpine（musl）上运行 glibc 版内核、Linux WebKitGTK 里的文件下载与 `FreshURL` 刷新：审查中提出，未复现也未修改。

## 四、已知限制与取舍

- **`ProtectHome=read-only` 而不是 `yes`**：旧配置可能把自定义内核放在 `/root` 下，完全隐藏会让这些安装起不来。`PrivateDevices`、`MemoryDenyWriteExecute`、`CapabilityBoundingSet` 未加，因为无法确认不影响内核功能。
- **加固后的系统服务不能自改开机自启**：Web 里的「开机自启」在 deb / rpm 下改为提示在终端执行命令。
- **主机名被拒页面带修复命令**：页面里有 `hs-prx web enable --domain` 命令（方便运维自助修复），与「未登录不暴露产品名」略有冲突，只在 Host 配置错误时出现。
- **`PATH` 里的 `sing-box` 仍作最低优先级兜底**：此时 `hs-prx doctor` 会告警。
- **容器默认不生成密码**：`serve --daemon` 不在日志里输出凭据，首次使用需 `docker exec -it hs-prx hs-prx web passwd`。
- **Docker 网桥端口可能延迟监听**：开机时 docker0 可能还不存在，该端口先跳过并告警，地址出现后自动开始监听（每 15 秒检查一次），避免整个内核起不来。
- **「最近使用」只看真实字节**：只靠估算归属（端口唯一时的突发流量）的线路不写入 `recent_routes`；零字节的新连接仍算「正在使用」，会短暂触发动效。
- **Linux 唤起依赖套接字路径长度**：`runtime/desktop-activate.sock` 超过约 100 字节（很长的自定义 `HS_PRX_DATA_DIR`）时改用 `XDG_RUNTIME_DIR`；两者都不可用时第二次启动只会静默退出。
- **对抗测试中保留的 7 个边界行为**：
  - `localhost.` 和展开写法的 IPv6 回环地址被当作非本机拒绝；
  - 声明了域名但没设密码时，403 页面带修复命令；
  - 迁移目标是悬空符号链接，或迁移过程中目标被并发创建；
  - 密码输入里连续 `\r`、恰好 64 KB 加 CRLF、从命名管道读取时多读了后续行。

## 五、待办与建议（按优先级）

1. **对外监听的代理端口不强制认证**：
   - `hs-prx port set <端口> --listen 0.0.0.0` 不带认证也能保存，命令行只输出 `updated port …`，没有风险提示（2026-12-05 在隔离环境实测）；
   - 界面上也只显示「局域网」标签；
   - 目前只有 `hs-prx doctor` 会提示：普通安装报 error，容器内只报 warn（因为容器内看不到端口映射）；`port add --docker` 已强制认证；
   - 在公网服务器上，这样的端口就是开放代理。建议非回环监听且未开认证时拒绝保存，或至少在保存时明确告警。
2. **凭据设置前的本机 Web 无认证**：执行 `hs-prx web passwd` 之前，本机回环上的 Web 管理不需要任何认证（原生安装与 host 网络容器都是如此）。建议无头模式下强制先设凭据或要求桌面密钥。
3. **GitHub 镜像源下的校验**：v1.16.0 起已上线 Ed25519 `SHA256SUMS.txt.sig` 签名、Windows 内置公钥验签及 `install.ps1` 优先直连官方 GitHub 拉取 `SHA256SUMS.txt`；macOS / Linux `self_update` 与 `scripts/install.sh` 后续也可复用同一 Ed25519 验签体系。
4. **bridge 网络下的登录限流**：桥接模式里所有外部请求都来自 Docker 网关 IP，按来源锁定会变成「所有人共用一个计数」。
5. **迁移目标文件加锁**：`daemon migrate` 与 postinst 并发执行时没有文件锁（目前靠 dpkg 自身的串行）。
6. **GitHub Actions 版本**：Actions 提示 Node.js 20 将弃用，需升级 `actions/checkout@v4`、`setup-go@v5` 等。
7. **端到端脚本入库**：1.11.0 的端到端测试脚本是临时写的，没有进仓库；做法已整理到 [development.md](development.md) 第五节，可以考虑固化到 `scripts/e2e/`。1.12.0 的 Linux 桌面 Xvfb 测试（单实例唤起、无托盘、强提醒退出）同样可以入库。
8. **附着模式的桌面端**：macOS 附着到已运行服务时未申请通知权限；对外监听（`0.0.0.0`）时桌面窗口地址的处理；Linux 附着模式的系统通知。均为审查提出、未修改。
9. **等待监听端口报错文案**：等待监听的端口改了端口号且新端口被占用时，提示文案仍写「地址不在任何网卡上」。（原条目中的「命令行 `apiDo` 收到 2xx 但 JSON 解析失败误走离线改盘」已于 2026-12-15 修复：包装为 `apiProtocolError` 禁止静默回落离线写，且离线写全过程持有实例排他锁。）
10. **发布重跑**：构建产物不是逐字节可复现的（tar 包里有构建时间），所以上传中断后重跑，会因已有附件摘要不同而在上传前失败。这是有意的，防止 `SHA256SUMS.txt` 和附件不一致；处理办法是删掉草稿再重跑。复用原运行的构建产物可以彻底解决。
11. **附着桌面的小竞态**（已全部修复）：
    - （已于 2026-12-15 修复：macOS / Linux 附着桌面托盘操作改为单字段 `PATCH /api/routing` 等接口，不再执行 GET + 整包 PUT；）
    - （已于 2026-12-14 修复：SSE 告警通过 `SubscribeDispatched()` 随事件固化产生时刻的脱敏配置快照，不再在发送时刻重读。）
12. 补测第三节「未验证」各项。

## 六、关键设计决定

改动以下行为前先读对应理由；确需推翻时，在本节记录新的决定和原因。

| 决定 | 原因 | 代码位置 |
|---|---|---|
| 零第三方 Go 依赖 | 降低供应链风险、便于审计和交叉编译 | `go.mod` |
| 内核以 `hs-prx-core` 之名运行，运行时文件为 `core.json` / `core.pid` | 降低进程列表里的可识别特征；旧文件名升级后自动接管并清理残留进程 | `internal/singbox/legacy.go`、`manager.go`、`bundled.go` |
| Linux 系统服务固定 `/etc/hs-prx` + `/var/lib/hs-prx`，单元显式设置目录变量 | 1.10.x 依赖 `HOME`，systemd 下启动失败；root 在终端运行与服务共用同一份配置 | `internal/config/paths.go`、`internal/daemon/daemon.go` |
| 1.10.x 的 `/root` 目录自动迁移，旧目录保留并写 `MIGRATED.txt` | 可重复执行、可回滚到旧版 | `internal/config/paths_migrate.go`、`internal/daemon/migrate.go`、`packaging/linux/postinstall-*.sh` |
| 包内单元文件由生成器决定，测试逐字节比对 | 避免 deb / rpm 与 `daemon install --system` 两套单元不一致 | `internal/daemon/unit_test.go` |
| deb / rpm 的应用升级交给 dpkg / rpm；查不清文件归属就拒绝 | 1.10.2 就地替换 `/usr/bin` 导致包数据库与实际文件不一致；加固后的服务也写不了 `/usr` | `internal/updater/install_kind.go`、`package_update.go` |
| 容器镜像 scratch + 非 root + 只读根，内核用官方静态 musl 版，应用自升级禁用 | 最小权限；glibc 版内核在 scratch 里无法执行；镜像应整体替换而不是在容器内改文件 | `Dockerfile`、`scripts/build-image.sh` |
| Web 密码 PBKDF2-SHA256（600000 次迭代），明文配置首次加载自动迁移 | 配置文件泄露时不直接暴露密码；只用标准库 `crypto/pbkdf2` | `internal/config/password.go` |
| Web 默认只监听 `127.0.0.1`；对外访问走 HTTPS 反代并声明域名（`api.public_hosts`） | 防止明文 HTTP 暴露和 DNS 重绑定 | `internal/api/server.go`、`internal/config/hosts.go` |
| 只在对端是本机回环时信任 `X-Forwarded-*`，来源取 `X-Forwarded-For` 最右一项 | 反代追加的最右一项才可信；防止伪造来源绕过登录锁定 | `internal/api/proxy_trust.go` |
| 登录失败按来源锁定（5 次，1 分钟起翻倍，最长 15 分钟），不按账号 | 按账号锁定会被他人用来锁死管理员 | `internal/api/login_guard.go` |
| 未登录只见中性登录页，`/api/auth/info` 只返回两个布尔值，`/healthz` 免登录只返回 `ok` | 降低公网扫描时的可识别特征 | `internal/api/neutral_pages.go`、`internal/ui/static/login.html` |
| 安装脚本不静默改防火墙，`--open-firewall` 才放行 | 避免在用户不知情时暴露端口 | `scripts/install.sh` |
| Windows 双入口（`hs-prx.exe` 控制台/服务 + `HS-PRX-Desktop.exe` GUI）与纯 C11 `WebView2.h` 集成 | 避免 GUI 弹出控制台黑框，保持零第三方 Go 依赖，严格同目录加载 `WebView2Loader.dll` | `cmd/hs-prx/`、`cmd/hs-prx-desktop/`、`internal/desktop/*_windows.*` |
| Windows 本地控制 API 默认强制认证、禁 `?dk=` 与桌面 Cookie、仅允许 WebView2 精确同源请求头注入 | 防止本机恶意网页或低权限进程未经授权控制代理或窃取凭据 | `internal/api/server.go`、`internal/desktop/webview_windows.c` |
| Windows 系统服务默认最小权限 `NT SERVICE\HS-PRX`，Wintun TUN 模式按需使用 `LocalSystem`，严禁对普通用户可写目录注册服务或提权 | 兼顾最小权限与 Wintun 驱动权限要求，杜绝本地提权路径 | `internal/daemon/windows_service.go`、`windows_policy.go`、`internal/fileutil/fileutil_windows.go` |
| Windows 跨权限命名管道（`\\.\pipe\hs-prx-system-svc`）强制防抢占、`SECURITY_IDENTIFICATION` 防冒充且绝不向非管理员返回 `desktop_key` | 桌面端安全发现并附着系统服务，同时严格守住权限隔离边界 | `internal/daemon/win_pipe_ipc*.go` |
| Windows 流量接管同时支持免 UAC WinINet 系统代理（保留原备份 + 崩溃自动还原）与内置 sing-box Wintun TUN（动态 WFP 会话） | 兼顾免管理员开箱即用与全流量接管能力，避免残留断网 | `internal/sysproxy/*`、`internal/singbox/compiler.go`、`internal/app/engine.go` |

## 七、外部依赖与资源

- **上游内核**：[SagerNet/sing-box](https://github.com/SagerNet/sing-box) 官方发布包（版本见 `scripts/*.sh` 的 `SINGBOX_VERSION`）；容器用 `-musl` 静态包，校验值写在 `scripts/build-image.sh`。
- **规则集**：`SagerNet/sing-geosite` 与 `sing-geoip` 的 `rule-set` 分支（8 套：`geosite-private`、`geosite-google`、`geosite-cn`、`geosite-tld-cn`、`geosite-apple@cn`、`geosite-geolocation-!cn`、`geosite-category-ads-all`、`geoip-cn`）。
- **发布平台**：GitHub Releases（`6667084/HS-PRX`）与 GHCR，工作流使用自带 `GITHUB_TOKEN`；另配置仓库 Secret `RELEASE_SIGNING_PRIVATE_KEY` 与 Variable `RELEASE_SIGNING_PUBLIC_KEYS`（Ed25519 密钥对）用于签发 `SHA256SUMS.txt.sig` 并在编译期注入 Windows 二进制公钥。
- **生产部署**：线上服务器的运维与迁移记录不放在本仓库，本仓库只交付版本与通用迁移步骤（[server.md](server.md) 第八、九节）。

## 八、最近任务记录（新的写在最上面）

### 2026-12-17 · v1.16.1 Windows/macOS DNS 测试修复、DNS 排序与自动选优、默认折叠、节点一键折叠持久化与 UDP/TCP 测速校准（Antigravity CLI + Codex 独立审计）

- **改动内容（覆盖用户全部 6 项要求 + Codex 独立只读审计 5 P1 / 12 P2 全部修复）**：
  1. **修复 Windows DNS 测试失效与 macOS 初始 `no such host` 误报**：
     - 定位并修复 Windows 桌面版致命前端缺陷：`internal/ui/static/app.js` `renderWindowsTakeoverCard()` 调用未定义的 `escapeHtml()`，导致 Windows 下 `renderSystem()` 抛出 `ReferenceError` 中断，后续 DNS 卡片与测速按钮无法渲染/刷新；同步修复 `windows_service` 判断与 `desktop_windows.c` 文件保存回执状态（`ok`/`canceled`），为 DNS 测速接口加显式 55s 超时和中文 `AbortError` 提示；
     - 修复 macOS 初始打开显示 `异常 · lookup www.taobao.com: no such host`：本机系统 DNS 探测改为优先 IPv4 + IPv6-only 回退 + 瞬态重试；断网/休眠期间不记录 `down`；新增合并防抖的唤醒/联网恢复自愈（覆盖单候选 `local` 与非主选 `down` 条目）；中文化 `no such host` 与 Windows Socket 错误。
  2. **远端与直连 DNS 排序及「顺序优先 / 自动选优最快」策略**：
     - 新增 `dns.remote_strategy` / `dns.direct_strategy`（`order` / `fastest`），贯通 `config`、`engine`、`api`、`cli`（`--remote-strategy` / `--direct-strategy`）与设置页双候选池 UI；
     - 支持拖拽排序（捕获拖拽起始 `baseRev` 与候选集合防 SSE 并发覆盖，`pointercancel`/`Esc` 干净取消）、`↑`/`↓` 按钮与键盘方向键排序（聚焦保持与无障碍播报）、以及「按延迟排序」（存在未测速或 >120s 过期候选时先触发全池测速，统一使用后端 `effective_score_ms`）；
     - 后台 `fastest` 评估按 5m 间隔 / 2m 冷却 / 15ms 防抖门槛运行，提交前在 `lifeMu` 内校验完整 DNS 配置快照，内核重载失败时自动恢复旧配置并重启旧内核。
  3. **默认折叠与节点页一键折叠/持久化**：
     - 设置页 `#dnsMainCard`、`#dnsAdvancedFold`、`#dnsCacheCard`、`#dnsHostsCard` 统一改为默认折叠（`<details>` 无 `open`，深链自动展开）；
     - 节点页新增 `#nodesToggleAllGroupsBtn`（`全部折叠` / `全部展开`，同步 `aria-expanded`），并将 `collapsedNodeGroups` 持久化至 `localStorage`。
  4. **UDP vs TCP/DoH 跨机器延迟差异根因定位与修复**：
     - 严格 RFC 1035 回答区校验（拒绝 `ANCOUNT=0`、`TC=1` 与截断回答）；
     - Wintun TUN 下在 `sniff`/`hijack-dns` 之前仅针对 `hs-prx` 宿主进程发往已配置直连 DNS 目标与端口的流量精准放行（杜绝 UDP/53 命中 1ms 本地缓存，且绝不绕过用户代理/拦截规则）；
     - DoH 通过 `httptrace.ClientTrace`（`GotConnInfo.Reused`）真实区分长连接复用与重连，TCP/DoT 通过 OS 级错误码（Windows `WSAECONNRESET` 10054 / `WSAECONNABORTED` 10053，Unix `ECONNRESET`/`ECONNABORTED`/`EPIPE`）识别单次连接服务端，不再吞掉后续真实错误，三态 `conn_reused`（`true`/`false`/`nil`）消除预算不足时的误标，统一预热与采样域名、移除对正常 TLS 握手的激进惩罚并缩短 Happy Eyeballs 延迟至 100ms。
  5. **安全与一致性加固**：拒绝带查询参数/片段的 DNS URL 且校验/运行错误脱敏，补齐探测代际防旧结果回写、Context 取消即刻中断 Socket 阻塞读、`ProbeRemoteDNS` `active` 一致性与 `409` `current_revision`。
- **发版与全量校验**：
  - 修复 macOS 15 `hdiutil create` 自动估算 DMG 空间触发 `No space left on device` 的问题（`scripts/package-macos.sh` 显式追加 `+64 MiB` 余量，`17e26d4`）；
  - CI 运行 `50070061040`（5/5 全绿）与 Release 运行 `50071194923`（7/7 全绿）全部通过；下载 32 个附件完成 30/30 SHA-256 校验、Ed25519 验签、`compose*.yml` 版本核对与 `hs-prx-image_1.16.1_linux_arm64.tar.gz` `docker load` 验证，并发布简体中文 Release 说明：<https://github.com/6667084/HS-PRX/releases/tag/v1.16.1>。
- **没做 / 待实机复测**：
  - 真实 Windows 10/11 机器上的 WebView2 UI 与 Wintun TUN 进程路径匹配（`process_path`）需待 Windows 实机验证（已在 macOS 隔离 Playwright 模拟 Windows 桌面状态及 GitHub Windows CI 验证编译与单测）。

### 2026-12-16 · v1.16.0 Windows 全形态版本（V1 + V2）、系统代理自动接管与 Wintun TUN 模式（Antigravity CLI + Codex 交叉评审）

- **改动内容（按方案顺序完成全部 V1 P0–P4 与 V2 1–3，零第三方 Go 依赖）**：
  1. **V1-P0 双入口与构建工具链**：抽离 `internal/cli/`，建立 `cmd/hs-prx`（无头 CLI + Windows SCM 服务）与 `cmd/hs-prx-desktop`（`-tags desktop -H=windowsgui`）；引入微软官方 BSD-3 `WebView2.h`；扩展 `scripts/fetch-bundled-assets.sh` 支持拉取校验 Windows `amd64`/`arm64` 版 `sing-box v1.14.6` 与 `WebView2Loader.dll`。
  2. **V1-P1 跨平台核心、流量接管与强制本地认证**：
     - 新建 `internal/fileutil`（原子写入含 Windows 共享冲突重试、高位哨兵字节锁、受保护 SDDL 目录创建、NTFS DACL 非管理员可写检查、`FileIdentity`、共享桌面激活管道名）；
     - 落地 Windows Known Folder 作用域隔离（`--scope user|system`，`%LOCALAPPDATA%\HS-PRX` 与 `%ProgramData%\HS-PRX`，可选 `hs-prx.portable`）；
     - 落地 Windows 强制本地认证（关闭匿名回环放行、禁 `?dk=` 与桌面 Cookie、新增正反安全单测 `local_auth_test.go`）；
     - 落地 WinINet 系统代理自动接管（`internal/sysproxy`：原始备份保护、不覆盖用户外部修改、崩溃与停核自动还原、异常残留启动恢复 `RecoverStale`）、Wintun TUN 编译器与权限检查（`internal/singbox/compiler.go`、`internal/app/engine.go`）、`PROC_THREAD_ATTRIBUTE_JOB_LIST` 原子绑定 Job Object、版本化内核目录与失败自动隔离回滚、CLI `sysproxy`/`tun` 与 API `/api/sysproxy`、`/api/tun`。
  3. **V1-P2 个人桌面版与 WebView2 集成**：纯 C11 `WebView2.h` 宿主（精确同源 `X-HS-PRX-Desktop-Key` 请求头注入、外部链接放行、崩溃自恢复、初始化失败中文诊断弹窗）、Win32 高分屏 Per-Monitor V2 DPI、深色标题栏、托盘图标与右键菜单（含系统代理与 Wintun TUN 快捷开关）、同用户命名管道单实例唤起、设置页「Windows 流量接管」卡片。
  4. **V1-P3 Windows Service (SCM) 与作用域隔离**：纯 Go `advapi32.dll` 实现 `HKCU\...\Run` 登录后托盘自启、SCM 系统服务安装/卸载/只读状态查询（默认 `NT SERVICE\HS-PRX`，`--tun` 为 `LocalSystem`，严禁对普通用户可写目录注册或提权）及原生 `StartServiceCtrlDispatcherW` 服务运行时（支持休眠唤醒事件与重启退出码）。
  5. **V1-P4 打包、三通道受信任升级、Ed25519 签名与 CI/Release**：实现 Per-User 安装器 / 便携 ZIP / 机器级安装器三通道外部协调器升级（`__win-apply-update`）、白名单防穿越 ZIP 解压、Ed25519 签名工具 `cmd/sign-manifest`、多尺寸 `.ico` 生成器 `scripts/gen-win-ico.go`、Windows `.manifest`/`.rc`/Inno Setup `.iss`、`scripts/build-windows.sh`、`Makefile` Windows 目标以及 `.github/workflows/ci.yml`（`test-windows` + `test-windows-arm64`）与 `release.yml`（含公钥/私钥一致性强校验）。
  6. **V2-1 跨权限命名管道与服务附着**：实现 `\\.\pipe\hs-prx-system-svc`（`FILE_FLAG_FIRST_PIPE_INSTANCE` + `PIPE_REJECT_REMOTE_CLIENTS` + 客户端 `SECURITY_IDENTIFICATION` + 所有者 SID 防抢占校验 + 仅管理员返回 `desktop_key`），`HS-PRX-Desktop.exe` 自动发现并附着运行中的 Windows 系统服务，设置页展示「已附着系统服务」徽章。
  7. **V2-2 一键升级为 Windows 系统服务向导**：新增 `internal/daemon/win_migrate*.go`、`POST /api/daemon/migrate-to-service`、`hs-prx daemon migrate-windows [--tun]` 与设置页迁移向导弹窗（原子迁移配置/规则/统计、不复制桌面密钥与运行锁、绝不对用户可写目录提权）。
  8. **V2-3 任务栏 Popover、Action Center 通知与 `install.ps1`**：为任务栏吸附状态卡补充 Windows 11 原生圆角（`DWMWA_WINDOW_CORNER_PREFERENCE`）、四边任务栏自适应定位与 Esc 关闭，注册显式 `HSPRX.Desktop` AppUserModelID 接入 Windows 通知中心，新增 `scripts/install.ps1`（优先直连官方 GitHub 校验 `SHA256SUMS.txt`）。
- **独立安全与可靠性交叉评审（Codex Astra 6.3 `--sandbox read-only`）与全量修复**：
  - 共确认并修复 **7 项 P1 + 6 项 P2（全部 13 项）**：
    - 内核崩溃停机/重试前立即恢复 WinINet 系统代理防止断网残留；
    - `sysproxy.Restore()` 读注册表出错返回错误并保留备份，且用户主动关闭代理后不再强制恢复旧代理；`wininetBackend.Read()` 不吞注册表读错；
    - 统一桌面端激活管道与升级协调器退出管道至共享 `fileutil.DesktopActivatePipeName` 并校验 JSON 退出回执；
    - 便携版升级回滚失败保留对应备份并汇总报错；系统服务迁移失败按原有配置状态准确恢复或清理；
    - `installWindowsSystem` 与机器级更新协调器严格确认旧服务进入 `SERVICE_STOPPED` 后再修改/安装，重启失败显式报错；
    - `/api/sysproxy/restore` 与离线 `hs-prx sysproxy restore` 统一持久化关闭自动接管并校验写入错误；
    - WebView2 异步初始化与控制器创建失败释放残余 COM 对象并给出中文错误提示；
    - `scripts/install.ps1` 明确拒绝 `-Headless`/`-Portable` 与 `-InstallService`/`-EnableTUN` 冲突组合；
    - `.github/workflows/release.yml` 强制检查公钥与私钥配置一致并在发布前用内置公钥实测验签 `SHA256SUMS.txt.sig`。
- **本地验证情况**：
  - `go vet ./...`、`go vet -tags desktop ./...`、`go test -race ./...`（19 包 294 项）、`go test -tags desktop -race ./...`（19 包 295 项）、`make build`、`node --check internal/ui/static/app.js`、`shellcheck scripts/build-windows.sh scripts/fetch-bundled-assets.sh` 全部通过，`go.mod` 零第三方依赖；
  - `GOOS=windows GOARCH=amd64/arm64 CGO_ENABLED=0 go vet ./...` 及 LLVM-MinGW UCRT `scripts/build-windows.sh` 双架构完整构建通过，产出 `hs-prx-1.16.0-windows-{amd64,arm64}.zip` 与 `-headless.zip`（含嵌入 `.ico`/`.manifest`/`VERSIONINFO` `.syso`、校验过的 `hs-prx-core.exe`、`WebView2Loader.dll` 与 8 套 `.srs` 规则）；`cmd/sign-manifest` 密钥生成 / 签名 / 验签回环通过。
- **Windows CI 适配与发布校验**：
  - 生成并配置 Ed25519 发布签名密钥对（私钥直传 GitHub Secret `RELEASE_SIGNING_PRIVATE_KEY`，公钥写入 Repository Variable `RELEASE_SIGNING_PUBLIC_KEYS`，本地临时私钥立即删除）；
  - 逐轮修复 Windows 原生 CI 发现的问题：修正 `install_kind` 路径斜杠与 `self_update` 未校验分支顺序、适配原 Unix 假定测试（`0912c99`、`5d645a6`、`7807b40`）、为 Git Bash 下 `fetch-bundled-assets.sh` 补齐 `unzip → python3 → PowerShell` 回退（`9e233bc`）、修复 Git Bash 调用 `ISCC.exe` 时 `/D` 参数被 MSYS2 路径转换（`7102146`）；因 GitHub Actions `macos-latest`（macOS arm64）池持续拥堵超时，将 CI/Release macOS 运行器切至 `macos-15-intel` 标准免费主机（`566c555`，仍交叉产出 arm64 / amd64 / Universal 全部产物）；
  - CI（运行 `49828620672`：5/5 全绿）与 Release 工作流（运行 `49830042118`：7/7 全绿）全部通过；
  - 下载全部 32 个 Release 附件完成校验：`shasum -a 256 -c SHA256SUMS.txt` 30/30 OK、`SHA256SUMS.txt.sig` Ed25519 验签 OK、4 个 Windows 二进制均内置官方公钥且 PE 架构（x86-64 / Aarch64）正确、macOS `darwin-{arm64,amd64}.tar.gz` Mach-O 架构正确、`compose*.yml` 默认版本为 `1.16.0`、`hs-prx-image_1.16.0_linux_arm64.tar.gz` 离线包 `docker load` 与元数据检查通过；
  - GitHub Release 标题与正文已改写为简体中文：<https://github.com/6667084/HS-PRX/releases/tag/v1.16.0>。
- **没做 / 待验证**：
  - Windows 实机交互桌面 GUI（WebView2 / Popover / 托盘）、WinINet 系统代理、Wintun TUN 驱动、SCM 系统服务与 `install.ps1` 真实 PowerShell 行为待 Windows 实机手工复测。

### 2026-12-15 · v1.15.1 直连 DNS 冗余测速、未命中流量直连兜底、DNS 分流整合、节点图标快切与设置页/动效精修（Antigravity CLI）

- **改动内容（覆盖用户 6 项需求 + Codex 独立评审 16 项全量修复）**：
  1. **设置页「远端 DNS 候选池」精简与强迫症级对齐**：精简左侧说明文案，移除冗余「+ 添加 OpenDNS」按钮（OpenDNS 已自然内置于候选列表与预设中），将预设切换收拢为与「测速全部 / 优选最快 / 保存参数」严格等高（28px）单行对齐的下拉菜单，顶部提供直达分流页的「分流解析」徽章入口。
  2. **多厂商直连 DNS 冗余候选池与本机测速优选**：
     - 新增 `dns.direct_dns_list`、`POST /api/dns/direct/probe`、`POST /api/dns/direct/select-fastest`、CLI `hs-prx dns set --direct-fallbacks` / `hs-prx dns probe|fastest --direct`、`DNSCacheStatus.ActiveDirectBackupDNS` 与 `StatusSnapshot.DirectDNSStatus`；
     - 新装默认内置多候选（`local`、阿里 DoH/UDP、腾讯 DNSPod DoH/UDP），设置页折叠区提供 DoH/UDP 预设下拉、增删候选、主用切换、直连测速与优选最快；
     - 开启 `auto_failover` 时编译 `dns-direct-backup` + `sing-box 1.14` `evaluate + match_response` 单次查询 1.5s 即时容灾，并在直连路由规则前定向插入 `action: "resolve"` 使普通直连流量同样享受逐次 DNS 容灾（不影响代理流量），后台定时巡检在运行时临时切换且不覆盖持久化主选。
  3. **国内外 DNS 分流整合至分流页**：将「国内外 DNS 分流解析（极速直交 / 国内 IP 白名单 / 严防泄露复查）」及老配置「一键提速关闭」横幅整合进分流页，并与「未命中流量兜底」文案动态联动；设置页保留快捷跳转徽章。
  4. **分流页新增「未命中流量兜底（走代理节点 / 本地直连）」**：
     - 新增 `routing.final_action`（`proxy` 默认 / `direct`）、CLI `hs-prx routing final <proxy|direct>` 与前端分段切换器；状态页与状态卡同步展示「兜底直连 / 直连兜底」胶囊提示；
     - 严格守住 Fail-Closed 边界：未绑定节点的启用端口与全局最终兜底仍无条件 `reject`；`bypass_cn` + `final_action=direct` 在海外核心规则集（`geosite-google` / `geosite-geolocation-!cn`）缺失时自动安全降级为代理兜底（`CompiledMeta.FinalDirectFallback`）。
  5. **节点页组内直切重构为紧凑图标与多端口浮层菜单**：移除节点行内重复的端口号文字，单端口分组改用纯图标按钮一键热切，多端口分组改用带角标数字的图标按钮弹出浮层菜单（展示端口名、当前节点与 `:端口` 胶囊，支持 `ArrowUp`/`ArrowDown`/`Home`/`End`/`Escape`/`Tab` 键盘焦点管理、视口钳制与外部滚动自动关闭）。
  6. **整体界面与状态卡动效打磨**：统一过渡曲线、Toast 进退场、状态卡入场微动效与 `prefers-reduced-motion` 降级保护；顺手修复了新建样式中的无效 `font: ... inherit` 简写以及分流页长说明截断。
- **独立代码评审（Codex Astra 6.3 `--sandbox read-only`）与修复汇总**：
  - 共报告 2 High、8 Medium、6 Low，全部逐条读代码确认并修复、补齐回归测试：
    - **H1**：`bypass_cn` + `final_action=direct` 缺失海外规则集时安全降级回代理兜底；
    - **H2**：旧配置升级不含 `direct_dns_list` 时不静默注入外部公共 DNS；关闭 `auto_failover` 时彻底抑制 `dns-direct-backup` 逐次容灾；`geosite-private` 绝不回退泄露至公网备用 DNS；
    - **M1 / M6 / M7**：远端/直连 `select-fastest`、前端远端/直连 DNS 候选池增删改与 CLI `routing` 命令全部补齐 `If-Match` / 单字段 `PATCH` 并发防覆盖闭环（修复探测前捕获基线修订号与主选防覆盖竞态）；
    - **M2**：修复 `strict` 模式 `appendDirectDNS` 的 `okRule`/`nxRule` 残留外层 `rule_set: ["geoip-cn"]` 导致误触发第三次解析的问题；
    - **M3**：为直连域名与 `final_action=direct` 路由前定向补充 `action: "resolve"`，使普通直连 HTTP 请求在主用直连 DNS 挂死时同样无缝回退备用直连 DNS（已用真实 `sing-box 1.14.6` 在 AnyTLS 物理断开时实测通过）；
    - **M4**：`h3://` 不再伪装成 TCP `https://` 误报健康，零依赖探测诚实返回不支持且后台跳过误切走；
    - **M5**：DNS 批量探测并发提升至 4 且预填超时结果，消除 16 候选批次超时零值空条目；
    - **M8**：`validateDNSAddress` 严格对齐编译器校验空主机名、端口范围 `1..65535`、空白字符与凭据段；
    - **L1–L6**：后端导出真实 `active_direct_backup_dns` 对齐前端「第一兜底」标签；配置提交时裁剪 `dnsStates`/`directDNSStates` 防历史缓存无限增长；统一 `--direct-fallbacks ""` 在线/离线清空行为；修复分流与设置项保存失败后 in-flight 锁释放顺序确保即时回滚控件；修复多端口菜单监听容器、视口钳制与完整键盘焦点管理。
- **验证情况**：
  - `node --check internal/ui/static/app.js`、`git diff --check`、`go vet ./...`、`go vet -tags desktop ./...`、`go test -race ./...`（14 包 263 项）、`go test -tags desktop -race ./...`（14 包 264 项）、`CGO_ENABLED=0 go build ./...`、`make build`、`make build-desktop` 全部通过；`go.mod` 仍零第三方依赖；
  - 真实隔离 `sing-box 1.14.6` 端到端测试（`TestIsolatedRealSingboxDirectDNSBackupAndFinalDirect`）通过：3 种分流模式 `sing-box check`、主用直连 DNS 挂死时手动解析与普通直连 HTTP 请求（AnyTLS 物理断开下）经 `dns-direct-backup` 均成功、黑名单流量走真实 AnyTLS、未绑定端口继续 fail-closed 拒绝；
  - 隔离目录 + 随机端口 + Playwright（Chrome for Testing）真实视觉走查通过：设置页（1120px 宽窗与 840px 窄窗头部四控件严格单行等高对齐、直连 DNS 候选池与缓存/Hosts 卡片完整）、分流页（说明换行无截断、切换直连兜底与 DNS 分流实时联动）、节点页（单端口图标按钮与多端口浮层菜单布局/聚焦正常）、状态卡（356×600 浅色/深色主题与精致「直连兜底」胶囊），全部 0 水平溢出、0 控制台错误与告警。
- **发布与校验**：
  - CI（运行 `49544359955`：`container`、`test-linux`、`test-macos`）与 Release 工作流（运行 `49545101395`：`build-macos`、`build-linux-arm64-desktop`、`build-linux-amd64`、`build-image`、`publish`）全部成功；
  - 23 个 Release 附件下载后对照 `SHA256SUMS.txt` 全量 `shasum -a 256 -c` 校验通过（22/22 OK）；`compose.yml` 与 `compose.bridge.yml` 均指向 `ghcr.io/6667084/hs-prx:${HS_PRX_VERSION:-1.15.1}`；
  - `hs-prx-image_1.15.1_linux_arm64.tar.gz` 离线包 `docker load` 成功，核对 `Arch=arm64`、`OS=linux`、`User=65532:65532`、`Entrypoint=[/usr/bin/hs-prx]`、`Cmd=[serve --daemon]` 并已清理；
  - GitHub Release 标题与正文已改写为简体中文：<https://github.com/6667084/HS-PRX/releases/tag/v1.15.1>。
- **没做 / 待验证**：
  - 原生 macOS `NSPopover` 与 Linux GTK 托盘外观未在真实系统 GUI 上手工目视复测。

### 2026-12-15 · v1.15.0 代理提速、国内外分流 DNS、缓存管理、自定义 Hosts、OpenDNS、配置防覆盖与精准故障转移（Antigravity CLI）

- **改动内容（P0 + P1 全量落地并正式发布 v1.15.0）**：
  1. **极速解析与三档国内外分流 DNS + OpenDNS**：
     - 新装默认关闭 `dns.resolve_for_ip_rules`（`direct_proxy` 模式），已知国内/私有域名走 `dns-direct`，海外与未收录域名直接随代理连接交由远端 AnyTLS 节点就近解析（0 额外本地 RTT）；远端 DNS 默认改为经加密 AnyTLS 隧道直通 UDP/53 5 家预设（含 OpenDNS `208.67.222.222`），同时提供 5 家纯 IP DoH 预设（含 OpenDNS `https://146.112.41.2/dns-query`）及阿里/腾讯国内直连 DoH 快捷选项。老用户升级保留原有配置，界面提供非破坏性「一键提速关闭」提示条。
     - 新增 `dns.split_mode`：`direct_proxy`（默认）、`cn_whitelist`（基于 sing-box 1.14 `evaluate` + `match_response` + `geoip-cn` / `china_ip_list` + `race` + `speculative` 并行竞速加速）、`strict`（远端先查 + 命中大陆 IP 再走直连复查防泄露）。
     - 内部探针入站 `hs-probe-in` 升级为 `mixed`，UDP 远端 DNS 经真实 SOCKS5 UDP ASSOCIATE 探测；后台 DNS 故障切换仅在运行时临时生效且不改写磁盘主选，调用 `applyRuntimeRemoteDNSIfRunning` 绝不重启已停止的内核。
  2. **DNS 缓存管理一期与手动解析（自定义 Hosts）**：
     - 新增 `GET /api/dns/cache`、`POST /api/dns/cache/flush`（调用 Clash API 免重启清缓存）、`POST /api/dns/query`（实时解析测试与最近查询历史，如实披露上游 sing-box Clash API 不支持全量缓存枚举；无绑定代理端口时拒绝外部查询防泄露）、`POST /api/dns/hosts/parse` 及对应 CLI（`hs-prx dns cache [flush]`、`dns query`、`dns hosts ls|set|rm`）与设置页交互卡片。
     - 新增 `dns.hosts`：支持单域名多 IPv4/IPv6 与标准 `/etc/hosts` 批量导入，编译为最高优先级 `dns-hosts`（`path: []`）+ `sniff` 前 `route-options` `override_address`（直连与代理双生效且保留 Host/SNI，被 IPv6/IPv4 策略过滤空时显式 fail-closed 拒绝而不静默回退普通 DNS）。
  3. **6 层配置防覆盖与并发一致性**：
     - 统一 `DecodeConfigBytes()` 与 `ValidateFullConfigJSON()`（拒绝空/单字段/`null` 分段及畸形 `{"config":{}}` 备份，保留未传 `api.listen`、跨组显式 `ep.node_ids` 及外部 Web 的宿主机 `notify_events`）；
     - 6 大配置子资源新增 `PATCH` 指针局部合并与原子 `ConfigWithRevision()` / `UpdateConfigSmartCheckedRev()`、`If-Match` `409 Conflict` 并发保护（启动时间戳基准版本防止重启碰撞，非法 `If-Match` 明确返回 `400`）；
     - 离线写盘经 `daemon.WithInstanceLock` 全程持有实例排他锁，`serve --daemon --no-web` 改在获锁后落盘生效；前端全面改为单字段 `PATCH` + 基准版本 `If-Match` + 分草稿区脏状态保护 + 单调 revision 拦截迟到 GET/SSE，补全 `dnsStrategy` 的 `ipv6_only` 选项并保护显式自定义节点队列。
  4. **代理链路提速与节点故障转移精准化**：
     - 定向协议嗅探（Scoped Sniff，仅对端口 53 与字面量 IP 启用 `100ms` 嗅探）、AnyTLS 绑定节点空闲会话保活与 Top-2 预热（`min_idle_session: 1`，上限 8）、选择器 `interrupt_exist_connections: false`、编译指纹跳过无实质变化重载 + 单次 `sing-box check` 预编译热重载（`PrepareConfig` + `ReloadPrepared`，预编译复用 `PreviewActiveMap` 尊重队列优先级变化）、缺失规则首次补齐立即重载、监听守卫在指纹跳过时同步登记等待端口；
     - 节点探测新增首败 250ms 备用源复验、严格 HTTP 状态校验、按内核代际校验的被动真实流量下载保活（`+2` 次失败宽限，解耦锁获取彻底消除 ABBA 死锁）、手动探测完全隔离不污染生产状态、实时读取最新健康阈值、分级后台巡检、默认 `FailThreshold=3`/`RecoverThreshold=3` + 后台 90s 自动恢复冷却 + 最快节点 2 连胜 & 45s 冷却、慢探测防误唤醒；
     - 增量 SSE（`traffic` / `heartbeat` 拆分）与前端按需标签页懒渲染。
- **验证与独立评审**：
  - `node --check internal/ui/static/app.js`、`git diff --check`、`go vet ./...`、`go vet -tags desktop ./...`、`go test -race ./...`（257 项）、`go test -tags desktop -race ./...`（258 项）、`make build`、`make build-desktop`、`CGO_ENABLED=0 go build ./...` 全部通过；`go.mod` 仍零第三方依赖；
  - 隔离真实 `sing-box 1.14.6` 端到端测试（`TestIsolatedRealSingboxDNSSplitHostsCacheAndReload`，`t.TempDir()` + 随机端口 + `tcpGate`）实测通过：三种分流模式 `sing-box check`、自定义 Hosts 直连与经 AnyTLS 代理（验证 `tcpGate` 字节增量且 0 远端 DNS 查询）、真实 SOCKS5 UDP ASSOCIATE 远端 DNS 探测、免重启清缓存（PID 不变）、`cn_whitelist` 命中 `geoip-cn` 与非大陆回落远端、`strict` 零泄露复查；
  - Codex Astra 6.3（`--sandbox read-only`，high）独立代码评审发现 5 项严重（ABBA 死锁、全量配置 `null`/空信封误覆盖、DNS 后台切换误启停核、客户端 `If-Match` 闭环、`--no-web` 待机接管）、16 项中等与 4 项低风险及 2 项安全/测试缺口；除 L1（采样间隙短连接统计固有边界）外全部逐条核实并修复、补齐回归测试后全量竞态复测通过。
- **发布与校验**：
  - CI（运行 `49514667405`：`test-linux`、`test-macos`、`container`）与 Release 工作流（运行 `49515464167`：`build-macos`、`build-linux-amd64`、`build-linux-arm64-desktop`、`build-image`、`publish`）全部成功；
  - 23 个 Release 附件下载后对照 `SHA256SUMS.txt` 全量 `shasum -a 256 -c` 校验通过；`compose.yml` 与 `compose.bridge.yml` 均指向 `ghcr.io/6667084/hs-prx:${HS_PRX_VERSION:-1.15.0}`；
  - `hs-prx-image_1.15.0_linux_arm64.tar.gz` 离线包 `docker load` 成功，核对 `Arch=arm64`、`OS=linux`、`User=65532:65532`、`Entrypoint=[/usr/bin/hs-prx]`、`Cmd=[serve --daemon]` 并已清理；
  - GitHub Release 标题与正文已改写为简体中文：<https://github.com/6667084/HS-PRX/releases/tag/v1.15.0>。
- **没做 / 待验证**：
  - 新版设置页（国内外分流 DNS、DNS 缓存管理、自定义 Hosts）尚未在真实浏览器视觉截图走查（前端语法、逻辑与接口测试全绿）。

### 2026-12-12 · v1.14.1 状态卡 356pt 紧凑布局与节点页组内直切出口节点（Antigravity CLI）

- **改动内容**：
  1. **顶部状态卡收窄与内部布局优化**：
     - `internal/desktop/desktop_darwin.m` 将 `NSPopover` 默认/最大宽度由 `424pt` 收窄为 `356pt`（`minW` 降为 `300pt`），统一由文件顶部常量驱动，保留动态高度自适应逻辑。
     - `internal/ui/static/index.html`、`app.css`、`app.js` 同步收紧状态卡边距与字号，将热力图统计摘要（`活跃 X 天 · 连续 Y 天`）与「查看统计 ›」拆至热力图底部细行避免窄宽挤压，优化拓扑三列间距与 34px 枢纽尺寸、为端口长分组名增加截断防挤压，并修复 `.pop-range-pill` / `.pop-organize-btn` / `.pop-update-pill` 无效 `font: ... inherit` 简写导致的字号回退。
  2. **节点页分组内原地切换端口节点**：
     - `internal/ui/static/app.js` 与 `app.css` 在 `renderNodeRowHtml` 中按端口 `effective_node_ids` 计算当前行可切入的已启用端口：单端口时在节点名旁直接渲染 `切 :<端口>` 按钮一键调用 `POST /api/endpoints/{id}/select`；多端口绑定同一分组时渲染紧凑 `切换端口…` 下拉选择器（列出各端口及当前节点），选后立即热切并给出含锁定状态提示的 toast；阻止冒泡避免误打开节点编辑弹窗，多选模式下自动隐藏，内核停止时禁用并提示。
  3. **递增版本与同步文档**：更新 `Makefile`、`internal/app/engine.go`、构建打包脚本、`compose*.yml`、`README.md`、`CHANGELOG.md`、`docs/desktop.md`、`docs/install.md`、`docs/user-guide.md`、`docs/server.md` 与本文件至 `v1.14.1`。
- **验证**：
  - `node --check internal/ui/static/app.js`、`git diff --check`、`go vet ./...`、`go vet -tags desktop ./...`、`go test -race ./...`、`go test -tags desktop -race ./...`、`make build`、`make build-desktop`、`CGO_ENABLED=0 go build ./...` 全部通过；
  - 隔离预览服务 + Playwright（Chrome for Testing）实测：356×600 状态卡（默认态、展开端口、30 天热力图、整理模式）0 水平溢出、0 控制台告警；980×740 与 800×640 节点页单端口一键切换、多端口下拉切换、不误触编辑弹窗、多选模式隐藏均通过。
- **发布与校验**：
  - CI（运行 `48909075455`：`test-macos`、`test-linux`、`container`）与 Release 工作流（运行 `48909523473`：`build-macos`、`build-linux-amd64`、`build-linux-arm64-desktop`、`build-image`、`publish`）全部通过；
  - 23 个 Release 附件下载后对照 `SHA256SUMS.txt` 全量校验通过；`compose.yml` 与 `compose.bridge.yml` 均指向 `ghcr.io/6667084/hs-prx:${HS_PRX_VERSION:-1.14.1}`；
  - `hs-prx-image_1.14.1_linux_arm64.tar.gz` 离线包 `docker load` 成功，核对 `Arch=arm64`、`OS=linux`、`User=65532:65532`、`Entrypoint=[/usr/bin/hs-prx]`、`Cmd=[serve --daemon]` 并已清理；
  - GitHub Release 标题与正文已更新为简体中文。
- **没做 / 待验证**：
  - 原生 macOS `NSPopover` 356pt 外观未在真实系统菜单栏 GUI 上手工目视复测。

### 2026-12-11 · v1.14.0 状态卡自适应对齐、分组与在用节点直显、测速选路优化、通知分类开关与设置页布局重构（Antigravity CLI）

- **需求（6 项全部落地、经 Codex 只读对抗审计修复 18 项问题并发布 v1.14.0）**：
  1. **状态卡关闭功能自动向上对齐**：前端 `.popover-shell` / `.pop-body` 改为自然紧缩流，新增 `.pop-body-inner` + `ResizeObserver` 精准测量内容高度并通过 `resizePopover` 消息动态更新 macOS `NSPopover.contentSize`（不触碰 `popoverVC.view.frame`，且按可见屏幕安全限制边界）；隐藏分流方式时清除控制卡多余分隔线与底部留白。
  2. **节点页分组策略直显与一键切换**：每个分组头部常驻显示「顺序转移」或「最快节点」策略徽章按钮，支持点击仅发 `{strategy}` 局部更新一键切换；状态页展开分组同步标出策略与说明。
  3. **展开分组直显当前端口在用节点**：修复分组模式下节点行未显示端口使用状态的问题；内核运行且端口正常监听时在用节点行以绿色高亮并展示 `使用中 :<端口>`（含锁定标记），内核停止或等待监听时清晰显示中性 `已选 :<端口>`；分组头部同时摘要当前在用节点。
  4. **DNS 与节点延迟精准测速及最低延迟选路**：
     - 节点真实延迟改用 Keep-Alive 预热 + `httptrace` 确认真实连接复用 + 64 KiB 读满 EOF 检查 + 自适应 2~3 次热采样中位数 + 冷建连异常惩罚；TCP Ping 先预解析全部 IP（IPv4 优先且支持多 IP/IPv6 回退）再对连通地址多采样计时；
     - Monitor 维护最近 3 次平滑中位数与抖动值（`smoothed_latency_ms` / `latency_jitter_ms`），选路采用平滑中位数 + 抖动惩罚、相对/绝对双滞回（`max(25ms, 15%)`）、20 秒后台冷却与在用节点优先探测；节点连接参数变化时自动清空旧历史；
     - 远端加密 DNS（DoH / DoT / TCP）改为同连接预热 + 多域名热采样，严格区分连接关闭与真实错误（不把后续失败误判健康），2 并发 + 45 秒总预算 + 取消丢弃 + 配置写锁内一致性核对；候选上限 16 个；当前健康 DNS 与最快候选差距 < 10 ms 时返回 `kept_current: true` 避免无谓重载内核。
  5. **细粒度通知分类开关管理**：
     - 新增 `AlertConfig.NotifyEvents`（7 项：`all_down`、`failover`、`recovered`、`fastest_switch`、`dns_switch`、`updates`、`system`，旧配置缺省自动全开）及独立事件类型 `fastest_switch`、`dns_switch`、`app_update`；`ShouldDesktopNotify` / `ShouldCriticalPopup` / `ShouldWebhook` / `IsEventMuted` 统一收敛到 `internal/notify`，并由 `SubscribeDispatched()` 在事件产生时固化脱敏配置快照随 SSE 发送；
     - 外部 Web 会话继续严格限制仅可修改 `webhook_url`（不可越权改宿主机通知或分类开关）；设置页与分组编辑弹窗（「最快节点」全局快捷静音，先关通知再切策略）仅提交脏字段；新增 `hs-prx alerts get|set`（兼容旧服务端防误清空 + `Store.Update` 单排他锁原子写）。
  6. **设置页双列独立流与原生折叠面板重构**：重构 `#view-system` 为顶部全宽卡 + 双列独立垂直流（`.sys-columns`）+ 底部全宽 DNS/事件流，搭配原生 `<details class="sys-fold">` 折叠状态卡细项、7 项通知分类、更新镜像、高级 DNS 与事件流；实测桌面端双列默认高度分别为 959px / 953px（仅差 6px），展开任意面板不产生同行空白。
- **验证与独立审计**：
  - `node --check`、`git diff --check`、`go vet ./...`、`go vet -tags desktop ./...`、`go test -race ./...`（248 项）、`go test -tags desktop -race ./...`（249 项）、`make build`、`make build-desktop`、`CGO_ENABLED=0 go build ./...` 全部通过；`go.mod` 仍零第三方依赖；
  - 隔离环境 + Playwright（Google Chrome for Testing）端到端验证主窗口与弹出状态卡（全显 544px → 隐藏模块后紧缩 281px、底部间隙 8px，设置页双列 959px vs 953px，控制台 0 报错）；
  - Codex（`--sandbox read-only`，xhigh）深度对抗审计提出 22 项，逐条核实并修复确认的 18 项高/中/低优先级问题（其余为既有协议限制或已同步文档说明），修复后全量竞态测试复测全绿。
- **发布与校验**：
  - CI（运行 `48821452117`：`test-macos`、`test-linux`、`container`）与 Release 工作流（运行 `48828114239`：`build-macos`、`build-linux-amd64`、`build-linux-arm64-desktop`、`build-image`、`publish`）全部通过；
  - 23 个 Release 附件下载后对照 `SHA256SUMS.txt` 全量校验通过；`compose.yml` 与 `compose.bridge.yml` 均指向 `ghcr.io/6667084/hs-prx:${HS_PRX_VERSION:-1.14.0}`；
  - `hs-prx-image_1.14.0_linux_arm64.tar.gz` 离线包 `docker load` 成功，核对 `Arch=arm64`、`OS=linux`、`User=65532:65532`、`Entrypoint=[/usr/bin/hs-prx]`、`Cmd=[serve --daemon]`；
  - GitHub Release 标题与正文已更新为简体中文。
- **发布与校验**：
  - CI（运行 `48909075455`：`test-macos`、`test-linux`、`container`）与 Release 工作流（运行 `48909523473`：`build-macos`、`build-linux-amd64`、`build-linux-arm64-desktop`、`build-image`、`publish`）全部通过；
  - 23 个 Release 附件下载后对照 `SHA256SUMS.txt` 全量校验通过；`compose.yml` 与 `compose.bridge.yml` 均指向 `ghcr.io/6667084/hs-prx:${HS_PRX_VERSION:-1.14.1}`；
  - `hs-prx-image_1.14.1_linux_arm64.tar.gz` 离线包 `docker load` 成功，核对 `Arch=arm64`、`OS=linux`、`User=65532:65532`、`Entrypoint=[/usr/bin/hs-prx]`、`Cmd=[serve --daemon]` 并已清理；
  - GitHub Release 标题与正文已更新为简体中文。
- **没做 / 待验证**：
  - 真实 macOS 原生 `NSPopover` 动态收缩动画外观未在真实桌面 GUI 上手工目视复测（已编译验证并通过浏览器弹出视图与尺寸计算逻辑核对）。

### 2026-12-11 · v1.13.0 IPv6 速拒与增强分流、分组自动最快、二维码分享与状态卡自定义（Antigravity CLI）

- **需求（6 项全部落地并发布 v1.13.0）**：
  1. **IPv6 速拒与增强分流规则**：核实原编译器未拒绝 IPv6 与 AAAA 导致无 IPv6 出口时长时间超时；参考社区最佳实践与 `johnnyliat/v2ray-rules-dat-enhanced` 优先级，经 Codex（只读核对 sing-box 1.14.6 上游源码）探讨后落地（注：Claude Code CLI 当时触发 5 小时额度上限未能参与）：
     - `routing.ipv6_mode`（默认 `reject`，对代理入站公网 IPv6 字面量在 `sniff` 前 `reject + no_drop`，对代理入站 `AAAA` 返回 `predefined NOERROR`，`direct` 出站与 `resolve` 使用 `ipv4_only`，保留默认引导 DNS 使 IPv6-only 节点可正常连接；旧 `prefer_ipv6`/`ipv6_only` 配置升级自动保留 `allow`）；
     - 规则集扩充至 8 套官方 SagerNet `.srs`（`geosite-private`、`geosite-google`、`geosite-cn`、`geosite-tld-cn`、`geosite-apple@cn`、`geosite-geolocation-!cn`、`geosite-category-ads-all`、`geoip-cn`），按需加载（未启用功能不编入规则集），有自定义 IP 规则时不让 `geosite-geolocation-!cn` 绕过自定义 IP 拦截；
     - 新增可选开关 `routing.block_ads` 与 `routing.block_udp_443`（默认关闭）及 CLI `hs-prx routing ipv6|ads|udp443`。
  2. **节点页交互重构与离线二维码分享**：
     - 节点列表隐藏 `SNI`（保留在编辑弹窗中查看修改）；行操作合并为 **分享** 与 **编辑**（保留延迟/速度胶囊与「全测」）；
     - 新增零依赖纯前端 ISO/IEC 18004 二维码编码器 `internal/ui/static/qrcode.js`（已用 Apple Vision `VNDetectBarcodesRequest` 与 `libqrencode` 实测校验），点击「分享」弹出二维码 + 点击即复制的 `anytls://` 链接；
     - 单节点删除移入编辑弹窗左下角，点击后立即隐藏节点并弹出带撤回图标按钮的 5 秒倒计时条，撤回无损恢复且不重载内核，5 秒后或 `pagehide` 时提交删除。
  3. **端口仅绑分组 + 内置默认分组**：
     - 端口统一绑定分组（内置受保护默认分组 `grp-default`），旧配置 `node_ids` 与未分组节点在 `Normalize()` 自动迁移；原先刻意空绑定的旧端口在默认分组非空时隔离至独立空分组，避免升级后意外放通。
  4. **默认仅测当前已展开分组**：
     - `Monitor.ProbeNodesWithMode` / `Engine.ProbeNodesWithMode` / `POST /api/nodes/probe` 新增可选 `node_ids` 子集参数；节点页顶部四模式测速默认只提交当前展开分组内的启用节点，后台健康巡检不受影响。
  5. **分组自动切换最快节点（可选策略）**：
     - `NodeGroup.Strategy` 支持 `order`（默认）与 `fastest`（按组内在线节点真实代理延迟自动切换，含 30ms 滞回防抖、严格遵守 `FailThreshold` 与 `ManualPinned`，切换策略经 `EvaluateNow` 热切且不重启内核）。
  6. **状态卡自定义整理、用量周期与右键菜单增强**：
     - `DesktopConfig` 新增 `popover_show_switch`、`popover_show_routing`、`popover_usage_days`（`7|14|30`）、`popover_order`、`popover_hidden`；`PUT /api/desktop` 改为指针部分更新防覆盖；
     - `stats.Summary.RecentHeatmap` 扩至 30 天，设置页与状态卡用量卡片均支持 7 天 / 14 天 / 1 个月切换；
     - 状态卡正文最下方左下角新增小号「整理」按钮，支持拖动块排序、隐藏块与独立开关代理开关/分流方式；macOS 与 Linux 托盘右键菜单均提供「启动/停止代理内核」与「分流模式」子菜单。
- **验证**：
  - `go vet ./...`、`go vet -tags desktop ./...`、`go test -race ./...`、`go test -tags desktop -race ./...`、`make build`、`make build-desktop`、`CGO_ENABLED=0 go build ./...` 全部通过，`go.mod` 仍零第三方依赖；
  - 用真实 `sing-box 1.14.6` 二进制验证新路由规则语法；用 Apple Vision 验证二维码扫码解码；在隔离目录 + 随机端口启动服务并用 Chrome for Testing（Playwright MCP）端到端验证主窗口与弹出状态卡，控制台 0 报错；
  - Codex 只读独立审查（xhigh）发现的高/中/低优先级确凿问题已逐项核对并修复（含旧 IPv6 升级兼容、空端口迁移安全隔离、自定义 IP 拦截优先级、按需加载规则集、自动最快并发锁与故障阈值、5 秒撤回期间拖动与页面关闭、`PUT /api/desktop` / `PUT /api/routing` 部分更新保护、Linux 托盘开关竞态等）。
- **发布与校验**：
  - CI（运行 `48821452117`：`test-macos`、`test-linux`、`container`）与 Release 工作流（运行 `48828114239`：`build-macos`、`build-linux-amd64`、`build-linux-arm64-desktop`、`build-image`、`publish`）全部通过；
  - 23 个 Release 附件下载后对照 `SHA256SUMS.txt` 全量校验通过；`compose.yml` 与 `compose.bridge.yml` 均指向 `ghcr.io/6667084/hs-prx:${HS_PRX_VERSION:-1.14.0}`；
  - `hs-prx-image_1.14.0_linux_arm64.tar.gz` 离线包 `docker load` 成功，核对 `Arch=arm64`、`OS=linux`、`User=65532:65532`、`Entrypoint=[/usr/bin/hs-prx]`、`Cmd=[serve --daemon]`；
  - GitHub Release 标题与正文已更新为简体中文。
- **发布与校验**：
  - CI（运行 `48909075455`：`test-macos`、`test-linux`、`container`）与 Release 工作流（运行 `48909523473`：`build-macos`、`build-linux-amd64`、`build-linux-arm64-desktop`、`build-image`、`publish`）全部通过；
  - 23 个 Release 附件下载后对照 `SHA256SUMS.txt` 全量校验通过；`compose.yml` 与 `compose.bridge.yml` 均指向 `ghcr.io/6667084/hs-prx:${HS_PRX_VERSION:-1.14.1}`；
  - `hs-prx-image_1.14.1_linux_arm64.tar.gz` 离线包 `docker load` 成功，核对 `Arch=arm64`、`OS=linux`、`User=65532:65532`、`Entrypoint=[/usr/bin/hs-prx]`、`Cmd=[serve --daemon]` 并已清理；
  - GitHub Release 标题与正文已更新为简体中文。
- **没做 / 待验证**：
  - 真实 macOS 原生菜单栏外观与 Linux GTK 桌面托盘右键菜单未在真实桌面 GUI 上手工点击复测（已编译验证并通过单元测试与浏览器弹出视图验证）。

### 2026-12-05 · v1.12.0 流量动效只显示正在使用的线路（Claude Code）

- **需求**：菜单栏状态卡与状态页只显示正在使用的端口和线路；无流量时停止动画、保留最近使用的线路；在用节点属于分组时展开分组，动效线指到组内实际在用的节点。
- **实现**：
  - 后端 `stats.recent_routes`（持久化，`stats reset` 清空，只记真实字节）；
  - 前端统一由 `computeFlowFocus` 决定实时 / 最近 / 无记录三种状态，弹出卡片与状态页共用；
  - 分组自动展开，手动折叠后保持。
- **多平台检查**：先后由 Antigravity CLI（16 条）、Codex（全项目审查）、Codex（功能改动评审 16 条）、Codex（发布前最终评审）检查。修复内容：
  - 前端：SSE 401 循环、编辑中被覆盖、拖动、IPv6、主题等；
  - Linux 桌面：悬空指针、对话框退出、无托盘、单实例唤起（WebKitGTK 占用 SIGUSR1，改用 Unix 套接字）；
  - macOS：通知权限查询的跨线程读写；
  - 后端 12 条：配置接口、显式 `--api`、导出权限、监听守卫、信号、附着告警与重连、`daemon` 启动错误、分组冲突、Clash `alpn`、规则回滚、`group assign --clear`；
  - 脚本与发布工作流。
- **发布**：
  - CI（运行 47461718913）与 Release 工作流（运行 47462118723）全部成功；
  - 23 个附件下载后，对照 `SHA256SUMS.txt` 全部通过；
  - GHCR 上 `1.12.0` 与 `latest` 为同一个多架构摘要；
  - arm64 离线镜像包 `docker load` 后运行 `--version` 正常；
  - Release 说明已改为中文。
- **没做**：第五节第 8–11 条与第三节新增的未验证项；Actions Node 20 升级（第 6 条）。
- **事故记录**：Codex 全项目审查（非只读模式，在仓库副本里跑）时执行过宿主 `launchctl bootout`，作用于用户 GUI 域的 `io.hsprx.daemon`，并启动过未记录 PID 的子进程。事后只读核对：
  - 本机正在运行的 HS-PRX 应用与内核进程未受影响；
  - `system/io.hsprx.daemon` 仍已加载；
  - 用户域的 LaunchAgent plist 文件完好，下次登录会重新加载，但当时是否已加载无法确认；
  - 没有残留的审查进程。

  以后派审查一律用 `--ro`，或在提示词里明确禁止 `daemon install/uninstall`、`launchctl`、`systemctl`、`app` 等会碰宿主服务的命令（见 [development.md](development.md)）。

### 2026-12-05 · 文档与智能体规范整理（Claude Code）

- 重写 `AGENTS.md` 为所有智能体的统一入口；新增本文件、[development.md](development.md)、[CHANGELOG.md](../CHANGELOG.md)。
- 按代码核对 `cli-api.md`：
  - 补全遗漏的接口：配置导入导出、批量操作、语言、升级指引页；
  - 补全全局参数、环境变量与子命令参数；
  - 修正 `serve --web-random`、`alerts events` 默认条数、`config export|import` 参数、应用升级接口的状态码（deb / rpm 为 409，容器为 400）。
- 修正 root 使用系统目录的条件：`/etc/hs-prx` 已存在才用，脚本安装的 root 沿用 `$HOME`。涉及 `cli-api.md`、`architecture.md`、`development.md`、`AGENTS.md`。
- README 改正「`0.0.0.0` 须开启认证」的说法：实际不强制，已列为待办第 1 条。
- 修正 `install.md` 源码构建示例中过时的版本号。
- 新文档由子代理对照代码独立核对一遍，确认的问题均已修正。
- 不涉及代码改动，未发版。

### 2026-12-04 · v1.11.0 服务器部署优化（Claude Code，接手自 Antigravity CLI）

- 完成 A–J 十组需求：deb / rpm 开箱可用与目录迁移、反向代理与对外域名、账号认证与 PBKDF2、默认更安全、降低可识别特征、容器部署、容器代理端口、包管理器升级、`hs-prx doctor` 与 `/healthz`、服务器部署文档。
- 核实结论：
  - 「界面改不了账号」：功能本来就有，只是入口不明显，现在入口始终可见；
  - 「自升级与包管理器冲突」：1.10.2 确实存在，1.11.0 改为交给包管理器修复。
- 发布时镜像任务因经典镜像存储报 `cannot overwrite digest` 失败过一次；修复 `scripts/build-image.sh` 后，在 Release 创建前移动标签重新构建。
- 详细变更见 [CHANGELOG.md](../CHANGELOG.md) 与 Release 说明。
