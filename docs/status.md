# 项目现状与交接

> **最后更新：2026-12-05**（1.11.0 发布后整理文档与智能体规范）。
> 本文件记录「现在是什么状态、还差什么、为什么这样设计」，是新接手的智能体或维护者首先要读的文件。**每次任务结束都要更新**（规则见 [AGENTS.md](../AGENTS.md) 第六节）。文档与代码或实测结果冲突时，以代码和实测为准，并修正本文件。

---

## 一、当前版本与发布状态

| 项目 | 状态 |
|---|---|
| 最新发布 | **v1.11.0 · 服务器部署优化**（2026-12-04）：<https://github.com/6667084/HS-PRX/releases/tag/v1.11.0> |
| 代码中的版本号 | `Makefile` `VERSION ?= 1.11.0`，`internal/app/engine.go` `Version = "1.11.0"` |
| 最近一次 CI / Release | CI 与 Release 工作流均成功（`gh run list --limit 5` 查看最新状态） |
| Release 附件 | 23 个：macOS `.dmg` ×3、`.pkg`、darwin `.tar.gz` ×2；Linux 无头版与桌面版 `.deb` / `.rpm`（amd64、arm64）及 `.tar.gz`；容器离线镜像包 `hs-prx-image_1.11.0_linux_{amd64,arm64}.tar.gz`；`compose.yml`、`compose.bridge.yml`；`SHA256SUMS.txt`（覆盖以上全部） |
| 容器镜像 | `ghcr.io/6667084/hs-prx:1.11.0` 与 `latest`，amd64 + arm64 多架构，**公开**（2026-12-04 实测可匿名拉取清单） |
| 内置内核 | 上游 sing-box **1.14.6**，以 `hs-prx-core` 之名分发；容器内使用官方静态 musl 版 |
| 开放议题 | 无（`gh issue list`） |

## 二、三种使用方式

| 方式 | 交付物 | 入口文档 | 1.11.0 验证情况 |
|---|---|---|---|
| 桌面版 | macOS `.dmg` / `.pkg`；Linux `hs-prx-desktop` deb / rpm | [install.md](install.md)、[desktop.md](desktop.md)、[user-guide.md](user-guide.md) | macOS：隔离目录 + 随机端口启动，按桌面窗口的方式在浏览器里访问界面，读写配置、内核更新正常。原生菜单栏外观与 Linux GTK 桌面未在真实桌面上复测 |
| 纯终端 | Linux `hs-prx` deb / rpm；`scripts/install.sh` | [server.md](server.md)、[install.md](install.md) | Debian 13 + systemd 容器内：全新安装、从 1.10.2 升级（含迁移）、回滚到 1.10.2 均通过；安装脚本在 Debian 13、Ubuntu 24.04 实测 |
| Docker 容器 | `ghcr.io/6667084/hs-prx`、`compose.yml`（host 网络）、`compose.bridge.yml` | [server.md](server.md) 第二、四、七、八节 | 在 Docker-in-Docker 里原样运行 `compose.yml`：加固参数、健康检查、`docker exec` 命令行、重建后配置保留、deb → 容器迁移均通过 |

## 三、验证覆盖

### 已验证（1.11.0）

- 单元测试：`go test -race ./...`、`go test -tags desktop -race ./...`、`go vet`（两种构建标签）、`make build` 全部通过；`go.mod` 无任何依赖。
- deb + systemd：服务开箱运行；进程为 `hs-prx-core run -c /var/lib/hs-prx/runtime/core.json`；不依赖 `HOME`；包内单元与 `daemon install --system` 生成的逐字节一致；`systemd-analyze security` 评分约 6.2。
- 从 1.10.2 升级：配置、节点、统计自动迁移，旧密码自动转哈希后仍能登录；回滚装回 1.10.2 可用。
- 反向代理：Nginx 与 Caddy 原样使用 `hs-prx web proxy-config` 生成的配置，浏览器登录、改账号、SSE 推送、跨站拒绝、未声明主机名拒绝、伪造 `X-Forwarded-For` 无法绕过锁定。
- 容器：非 root（65532）、只读根文件系统、能力全丢弃、`no-new-privileges`、内存上限与日志轮转生效；`port add --docker` 的网桥端口不带认证返回 407、带认证返回 200。
- 发布：Release 附件下载后 `sha256sum -c` 全部通过；amd64 离线镜像包可 `docker load` 且架构、用户、启动命令正确。
- 独立评审：另一模型做了一次代码评审，确认的 6 条问题已修复；对抗测试共 81 项，74 项通过，7 项失败经逐条核对属于可接受的边界约定（见第四节最后一条）。

### 未验证（下次相关改动或发版时补测）

- RHEL 系（Fedora / Rocky / Alma）上真实安装 rpm 并运行 systemd 服务（只验证了 rpm 能构建）。
- amd64 架构的 deb 在真实机器上运行（端到端测试在 arm64 容器里做）。
- 真实的「1.11.0 → 下一版本」包管理器升级：`sudo hs-prx update app` 只在模拟的发布源上走通过，下次发版时用真实 Release 实测。
- macOS 原生菜单栏 / 弹出面板的外观与交互、Linux GTK 托盘窗口。

## 四、已知限制与取舍

- **`ProtectHome=read-only` 而不是 `yes`**：旧配置可能把自定义内核放在 `/root` 下，完全隐藏会让这些安装起不来。`PrivateDevices`、`MemoryDenyWriteExecute`、`CapabilityBoundingSet` 未加，因为无法确认不影响内核功能。
- **加固后的系统服务不能自改开机自启**：Web 里的「开机自启」在 deb / rpm 下改为提示在终端执行命令。
- **主机名被拒页面带修复命令**：页面里有 `hs-prx web enable --domain` 命令（方便运维自助修复），与「未登录不暴露产品名」略有冲突，只在 Host 配置错误时出现。
- **`PATH` 里的 `sing-box` 仍作最低优先级兜底**：此时 `hs-prx doctor` 会告警。
- **容器默认不生成密码**：`serve --daemon` 不在日志里输出凭据，首次使用需 `docker exec -it hs-prx hs-prx web passwd`。
- **Docker 网桥端口可能延迟监听**：开机时 docker0 可能还不存在，该端口先跳过并告警，地址出现后自动开始监听（每 15 秒检查一次），避免整个内核起不来。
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
2. **GitHub 镜像源下的校验**：配置第三方 GitHub 镜像时，安装包与 `SHA256SUMS.txt` 来自同一镜像，校验无法证明来源。可考虑校验文件始终从 GitHub 直连获取，或给 Release 加签名。
3. **bridge 网络下的登录限流**：桥接模式里所有外部请求都来自 Docker 网关 IP，按来源锁定会变成「所有人共用一个计数」。
4. **迁移目标文件加锁**：`daemon migrate` 与 postinst 并发执行时没有文件锁（目前靠 dpkg 自身的串行）。
5. **GitHub Actions 版本**：Actions 提示 Node.js 20 将弃用，需升级 `actions/checkout@v4`、`setup-go@v5` 等。
6. **端到端脚本入库**：1.11.0 的端到端测试脚本是临时写的，没有进仓库；做法已整理到 [development.md](development.md) 第五节，可以考虑固化到 `scripts/e2e/`。
7. 补测第三节「未验证」各项。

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

## 七、外部依赖与资源

- **上游内核**：[SagerNet/sing-box](https://github.com/SagerNet/sing-box) 官方发布包（版本见 `scripts/*.sh` 的 `SINGBOX_VERSION`）；容器用 `-musl` 静态包，校验值写在 `scripts/build-image.sh`。
- **规则集**：`SagerNet/sing-geosite` 与 `sing-geoip` 的 `rule-set` 分支（`geosite-cn`、`geoip-cn`、`geosite-private`）。
- **发布平台**：GitHub Releases（`6667084/HS-PRX`）与 GHCR，工作流用自带的 `GITHUB_TOKEN`，无额外密钥。
- **生产部署**：线上服务器的运维与迁移记录不放在本仓库，本仓库只交付版本与通用迁移步骤（[server.md](server.md) 第八、九节）。

## 八、最近任务记录（新的写在最上面）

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
