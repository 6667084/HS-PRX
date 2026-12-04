# AGENTS.md — HS-PRX 智能体协作指南

本文件是所有 AI 智能体（Claude Code、Codex、Antigravity / Gemini 等）在本仓库工作的**统一指令入口**。为兼容各工具对规则文件的大小限制，本文件保持在 12 KB 以内；操作细节写在 `docs/development.md`，项目状态写在 `docs/status.md`。

## 一、接手先读

1. **`docs/status.md`**：当前版本与发布状态、已验证 / 未验证、已知限制、待办、关键设计决定、最近任务记录。
2. 本文件的红线与流程。
3. **`docs/development.md`**：仓库结构、隔离构建测试、端到端验证、发布流水线、踩坑记录。
4. 与任务相关的用户文档（见第六节文档地图）。
5. 核对实际状态：`git status`、`git log --oneline -10`、`git describe --tags`、`gh run list --limit 5`。文档与代码冲突时以代码和实测为准，并顺手修正文档。

## 二、项目概览

- **HS-PRX**：AnyTLS 代理网关。Go 1.24 单二进制，同时提供桌面菜单栏 / 托盘应用、内嵌 Web 界面、命令行（全部支持 `--json`）、本地 REST / SSE 接口与系统服务；代理转发由内置内核 `hs-prx-core`（上游 sing-box）完成。
- **三种交付形态**：
  - 桌面版：macOS `.dmg` / `.pkg`，Linux `hs-prx-desktop` 的 deb / rpm；
  - 纯终端：Linux `hs-prx` 的 deb / rpm，或 `scripts/install.sh`；
  - Docker 容器：`ghcr.io/6667084/hs-prx` + `compose.yml`。
- **版本号来源**：`Makefile` 的 `VERSION`，与 `internal/app/engine.go` 的 `Version` 保持一致。

## 三、红线（强制）

1. **不碰本机已安装的 HS-PRX 与系统代理**：
   - 禁止使用 `/Applications/HS-PRX.app` 或本机正在运行的 HS-PRX 服务（`127.0.0.1:23330`、`23333` 等）做开发测试，禁止向其发送任何写入 / 修改请求；
   - 禁止改动 `~/.config/hs-prx/`、`~/Library/Application Support/hs-prx/`、本机 LaunchDaemon / LaunchAgent 及系统代理设置。
2. **测试一律隔离**：
   - 用独立临时目录（`t.TempDir()`，或自定义 `HS_PRX_CONFIG_DIR` 与 `HS_PRX_DATA_DIR`）和随机端口（`127.0.0.1:0`）；
   - 指定了这两个变量而隔离目录里没有运行中的实例时，严禁回退连接默认 `127.0.0.1:23330`；
   - systemd、deb / rpm、防火墙等系统级行为放到容器或虚拟机里测，不在开发机上安装。
3. **零第三方 Go 依赖**：只用标准库，`go.mod` 不得出现 `require`。
4. **密钥与隐私**：
   - 密码、令牌、节点链接、真实域名与服务器地址不写进代码、测试夹具、日志、文档示例和提交记录；
   - 示例一律用占位值，如 `<密码>`、`prx.example.com`、`anytls://<节点链接>`；
   - 本仓库公开，个人路径和真实部署信息也不要写进来。
5. **对外发布先确认**：推送 `main`、打标签、发 Release、推镜像之前，向用户确认一次范围；授权只对当次任务有效。
6. **只停自己启动的进程**：记录 PID，停之前用 `ps -p <PID> -o pid,lstart,command=` 核对；不用 `pkill` / `killall` 按名称杀进程。

## 四、开发约定

- **面向用户的文字用简体中文**，包括界面、命令行输出、错误信息和日志。代码标识符和注释可以用英文。
- **配置读写**：只经 `config.Store` 校验后原子写入，文件权限 `0600`。
  - 配置文件位置：`$HS_PRX_CONFIG_DIR/config.json`；默认 `~/.config/hs-prx/config.json`；deb / rpm 服务（以及 `/etc/hs-prx` 已存在时的 Linux root）为 `/etc/hs-prx/config.json`；容器为 `/data/config/config.json`。判定规则见 `docs/development.md` 第三节。
  - 新增敏感字段必须脱敏（`Redacted()`），并确认不会进入日志、状态快照和导出文件。
- **命令行**：新增命令要同时支持 `--json` 输出；服务未运行时，配置类命令直接读写本地配置。收密码的参数一律提供 `--pass-stdin` / `--pass-file`。
- **构建标签**：桌面代码使用构建标签 `desktop`（`internal/desktop`）；无头构建（`CGO_ENABLED=0`）必须始终能通过。
- **systemd 单元**：`packaging/linux/hs-prx.service` 必须与生成器输出逐字节一致。改了单元模板后，执行 `HS_PRX_UPDATE_GOLDEN=1 go test ./internal/daemon/ -run TestPackagedSystemUnitMatchesGenerator` 重新生成。
- **安全相关改动**（认证、Host / Origin、转发头、密码、升级、目录迁移）：必须补正反两面的测试，并请另一个模型或智能体做独立评审；评审结论复现或读代码确认后再改。
- **不为假想需求加功能**：清单以外认为必须做的，先完成清单再提出来。
- **提交信息**：用简体中文，格式 `<范围>：<做了什么>`，例如 `认证：…`、`文档：…`、`镜像：…`、`发布：…`；一个提交只做一件事。多个智能体并行时各用 `git worktree` + 分支，合并后删除。

## 五、验证与发布

### 改代码后必须全部通过

```bash
go vet ./... && go vet -tags desktop ./...
go test -race ./...
go test -tags desktop -race ./...
make build
```

涉及打包、安装、容器、反向代理的改动，还要按 `docs/development.md` 第五节做端到端验证。

### 什么时候必须发版

- 改了会进入发布物的内容，必须走完整发布流程，旧版本用户才能通过「设置 → HS-PRX 应用程序 → 一键升级」或 `hs-prx update app` 拿到。这类内容包括：Go 代码、`internal/ui/static`、`packaging/`、`scripts/`、`Dockerfile`、`compose*.yml`、工作流。
- 只改文档（`*.md`、`docs/`）不升版本号、不打标签，经用户确认后推送 `main` 即可。用户从 `main` 读取 README 与 `scripts/install.sh`。

### 发布流程（命令与失败处理见 `docs/development.md` 第六节）

1. **递增版本号**：
   - 修改 `Makefile`、`internal/app/engine.go`、`scripts/build-linux.sh`、`build-macos-app.sh`、`package-linux.sh`、`package-macos.sh`、`compose.yml`、`compose.bridge.yml`；
   - 修改 README 与 `docs/*.md` 中指向当前版本的安装包文件名与镜像标签；
   - 「自 1.11.0 起」这类历史表述不改。
2. **写记录**：`CHANGELOG.md` 顶部新增条目，更新 `docs/status.md`。
3. **验证**：隔离环境下通过全部验证。
4. **推送**：提交并推送 `main`，等 CI 通过。
5. **打标签**：推送 `vX.Y.Z` 标签，触发 `.github/workflows/release.yml`，等全部任务成功。
6. **核对附件**：安装包、离线镜像包、`compose*.yml` 与 `SHA256SUMS.txt` 都已发布；下载后校验通过。
7. **Release 说明**：改写为简体中文，标题 `HS-PRX vX.Y.Z · <主题>`。

## 六、文档地图与维护规范

| 文件 | 内容 | 什么时候改 |
|---|---|---|
| `docs/status.md` | 项目现状、待办、设计决定、任务记录 | **每次任务结束** |
| `CHANGELOG.md` | 版本历史要点 | 每次发版 |
| `docs/development.md` | 开发、测试、发布手册与踩坑记录 | 构建、测试、发布流程变化或踩到新坑 |
| `README.md` | 产品介绍、三种安装方式入口、文档导航 | 新功能、安装方式或文档结构变化 |
| `docs/server.md` | 服务器部署：deb / rpm / 脚本 / 容器、反代、备份迁移、版本升级 | 服务器、容器、反代、迁移相关改动 |
| `docs/install.md` | 各平台安装、升级、卸载、校验、源码打包 | 安装包、安装脚本参数变化 |
| `docs/user-guide.md` | 图文使用手册与常见问题 | 界面操作变化 |
| `docs/desktop.md` | 菜单栏 / 托盘、开机自启、目录、自动更新 | 桌面端行为变化 |
| `docs/architecture.md` | 架构、故障转移、分流、DNS、认证与信任模型、目录布局 | 模块设计或安全模型变化 |
| `docs/cli-api.md` | 命令、参数、环境变量、REST / SSE 接口、退出码 | 增删改命令、参数或接口 |

**写作规范**：

- 用简体中文；命令、路径、标识符保持原样并加反引号。
- 只写实测过或对照代码核对过的内容；拿不准的标「未验证」。
- 命令示例要能直接复制运行；敏感值用占位符；密码用 `--pass-stdin` / `--pass-file` 传入，不写成明文参数。
- 同一件事只在一处详细说明，其他地方链接过去；例如服务器部署细节以 `docs/server.md` 为准。
- 改了命令或接口，同步 `docs/cli-api.md`；改了行为，同步对应的用户文档。

**交接（每次任务结束必做）**：更新 `docs/status.md`，下一位智能体只读这份文件就应能接手。

- 当前版本与发布状态；
- 在「最近任务记录」最上面加一条：做了什么、没做什么、为什么；
- 新发现的限制、待办和设计决定；
- 哪些还没验证。

## 七、常用确定性命令

优先用 `--json` 命令行或本地 REST / SSE 接口（默认 `http://127.0.0.1:23330/api/*`），不要解析给人看的表格或抓取 HTML。以下命令只能在隔离环境里执行（见红线第 2 条）：

```bash
hs-prx status --json
hs-prx doctor --json
hs-prx node ls --json
hs-prx node import "anytls://<节点链接>" --bind ep-default --json
hs-prx node probe --json
hs-prx port ls --json
printf '%s\n' '<密码>' | hs-prx port set ep-default --listen 0.0.0.0 --port 23333 --auth-user <用户> --auth-pass-stdin --json
hs-prx routing mode bypass_cn --json
hs-prx update status --json
hs-prx update core --auto on --json
hs-prx update rules --auto on --json
hs-prx alerts events --limit 20 --json
hs-prx daemon status --json
```

完整命令、接口与退出码见 `docs/cli-api.md`。
