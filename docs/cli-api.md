# 命令行与本地接口手册

HS-PRX 的全部能力均同时提供命令行（CLI）与本地 HTTP JSON / SSE 接口，既便于日常快捷管理，也便于脚本编排与 AI 智能体自动化调用。

---

## 一、命令行速查

全局参数可放在命令任意位置：

- `--json`：输出结构化 JSON；
- `--scope <user|system>`：放在子命令之前，强制选择用户作用域（Windows `%LOCALAPPDATA%\HS-PRX`）或系统服务作用域（Windows `%ProgramData%\HS-PRX` / Linux `/etc/hs-prx`），避免混写两套目录；
- `--api <地址>`：指定控制面地址。默认先读数据目录 `runtime/api-listen.json` 里记录的实际监听地址，再读配置里的 `api.listen`，最后用 `http://127.0.0.1:23330`。显式指定的地址连不上时命令以退出码 `1` 失败，**不会**改去读写本地配置文件（自 1.12.0 起）；
- `--token <令牌>`：指定 Bearer 令牌，默认读取本地配置里的令牌。

若后台服务尚未启动（且没有显式指定 `--api`），配置类命令会自动原子读写本地配置文件：

- 默认 `~/.config/hs-prx/config.json`；
- deb/rpm 系统服务使用 `/etc/hs-prx/config.json`；Linux 上 root 用户在 `/etc/hs-prx` 已存在时（deb/rpm 或 `daemon install --system` 会创建）也用这份配置，否则沿用 `~/.config/hs-prx`；
- 容器内为 `/data/config/config.json`。

| 命令 | 说明 |
|---|---|
| `hs-prx` / `hs-prx app [--minimized]` | 启动原生桌面菜单栏应用（若后台守护服务已在运行则自动附着；无图形环境自动降级为 `serve`） |
| `hs-prx serve [--listen 127.0.0.1:23330] [--web-random] [--no-web] [--daemon] [--service-run]` | 运行代理核心、本地/远程 Web 管理界面与 API。参数：<br>• `--listen`：覆盖控制面监听地址，`127.0.0.1:0` 为随机端口；<br>• `--web-random`：仅在尚未设置 Web 登录凭据时开启 Web 管理，并自动生成账号密码，只在终端显示、不写日志，不改变监听地址；<br>• `--no-web`：只运行 API / 命令行控制面，禁用静态 Web 页面；<br>• `--daemon`：守护服务模式，桌面端正在运行时静默待机；<br>• `--service-run`：供 Windows SCM 系统服务内部启动使用（强制 `--scope system`）。 |
| `hs-prx web <info\|on\|off\|enable\|passwd\|domain\|proxy-config\|token\|disable>` | 开关或配置 Web 管理界面（`hs-prx web help` 查看完整用法）。`info` 查看状态、访问地址与账号（**不显示密码与令牌**）；`on`/`off` 即时开关外部浏览器访问（桌面端与命令行不受影响）；`enable [--listen 127.0.0.1] [--public] [--port 端口] [--domain 域名]... [--user 账号] [--pass-stdin\|--pass-file 文件] [--rotate-token]` 开启 Web 管理，**默认只监听 `127.0.0.1`**（不指定 `--port` 时沿用当前端口，本机监听默认 23330、被占用时随机选择；并输出 SSH 隧道命令），`--public` 等同 `--listen 0.0.0.0`（明文 HTTP，有风险提示）；`passwd [--user 账号] [--pass-stdin\|--pass-file 文件]` 修改账号或密码（不提供密码则自动生成并只显示一次，密码最短 8 位）；`disable [--disable-ui]` 关闭远程访问并切回仅本机监听 |
| `hs-prx web domain <ls\|add\|rm\|clear> [域名...]` | 管理经 HTTPS 反向代理访问的对外域名（可逗号分隔）；只有声明过的域名 + `https://` 才被放行，其余主机名一律拒绝 |
| `hs-prx web proxy-config [--domain 域名]` | 重新打印 Nginx / Caddy 反向代理片段与 1Panel 操作说明 |
| `hs-prx web token [--show\|--rotate]` | 查看是否已设置 API 令牌；`--show` 显示令牌，`--rotate` 轮换令牌（`web rotate-token` 为兼容别名） |
| `hs-prx config export [--scope all\|nodes] [--format json\|uris] [-o 文件]` | 导出全部配置或仅节点（`uris` 只用于 `--scope nodes`；不加 `-o` 输出到标准输出）；完整导出会清除 Web 密码哈希、令牌与对外域名 |
| `hs-prx config import [--scope all\|nodes] [--mode merge\|replace] <备份文件 \| ->` | 导入备份，文件参数为 `-` 时读取标准输入；`--scope nodes` 默认 `merge`（合并去重） |
| `hs-prx doctor [--json]` | 一次检查服务状态、监听端口、Web 管理与对外域名、节点数量与连通性、代理出口、内核来源与安装方式，每项给出结论（`ok`/`warn`/`error`/`skip`）与修复建议，有 `error` 时退出码为 `1` |
| `hs-prx healthcheck` | 容器健康检查专用：检查本机 `GET /healthz`，健康时静默退出 `0`，否则输出原因并退出 `1` |
| `hs-prx status [--json]` | 查看内核状态、端口激活节点、国旗与真实延迟、今日流量汇总、分流模式、窗口配置与更新状态 |
| `hs-prx stats [reset] [--json]` | 查看流量统计、实时速率、近一年 52 周用量热力图与节点/端口排行（`reset` 清空统计） |
| `hs-prx group <ls\|add\|rename\|strategy\|assign\|reorder\|rm>` | 管理节点分组：创建/重命名/删除分组、设置分组路由策略（`order` 按顺序故障转移 / `fastest` 按真实延迟自动切换最快节点）、设置组内节点归类与排序、调整分组顺序。`group add <名称> [--strategy order\|fastest] [--nodes 节点1,节点2]` 可在创建时指定策略与节点；`group strategy <分组ID> <order\|fastest>` 切换策略；内置默认分组 `grp-default` 不可删除，删除其他分组时组内节点与绑定端口自动迁入默认分组 |
| `hs-prx node ls [--json]` | 列出所有 AnyTLS 节点、所属分组、国旗、健康状态、真实延迟、TCP Ping 与真实下载速度 |
| `hs-prx node add --name 香港 --server 主机 --port 443 --password <密码> [--group 分组ID] [--country HK] [--sni ...] [--alpn h2,http/1.1] [--fp 指纹] [--insecure] [--bind 端口ID]` | 手动添加 AnyTLS 节点（`--fp` 为 uTLS 指纹，`--bind` 同时绑定到端口）。注意 `--password` 会留在 shell 历史中，可把链接写进文件后用 `node import <文件>` 导入 |
| `hs-prx node import <链接\|文件\|订阅URL> [--group 分组ID] [--bind ep-default]` | 导入 `anytls://` 链接、多行文本、Clash YAML 或在线订阅 |
| `hs-prx node country <节点ID> <2位ISO国家代码\|--auto>` | 为节点手动指定国家代码（如 `US`、`HK`、`JP`）或恢复 GeoIP 自动识别 |
| `hs-prx node rm <节点ID>` | 删除节点 |
| `hs-prx node probe [节点ID] [--mode real\|tcp\|speed\|all]` | 按需分别或逐一测试**真实代理延迟**、**TCP Ping** 与 **真实下载速度** |
| `hs-prx port ls [--json]` | 列出所有本地 / 局域网代理端口与绑定的分组或节点队列 |
| `hs-prx port add --name 局域网 --protocol mixed --listen 0.0.0.0 --port 23334 [--group 分组ID \| --nodes 节点1,节点2] [--auth-user <用户> --auth-pass-stdin\|--auth-pass-file 文件]` | 新增代理端口（可直接绑定分组或指定节点；非本机监听请务必开启认证，保存时不会拦截，`hs-prx doctor` 会报错；端口认证密码推荐 `--auth-pass-stdin` / `--auth-pass-file`，原 `--auth-pass` 仍兼容但会留在 shell 历史与进程列表中） |
| `hs-prx port add --docker [--bridge 网桥 \| --listen IP] [--port 端口] [--name 名称] [--auth-user 用户] [--auth-pass-stdin\|--auth-pass-file 文件]` | 新增给 Docker 容器 / 局域网使用的 mixed 代理端口：默认绑定 docker0 网桥 IPv4 地址，强制账号密码（未提供密码则自动生成并只显示一次），默认从 23334 起选空闲端口；输出容器代理环境变量、`docker run` / compose 写法与防火墙放行命令。详见 [服务器部署指南](server.md) |
| `hs-prx port set <端口ID> [--name ...] [--protocol ...] [--listen ...] [--port ...] [--auth-user ...] [--auth-pass-stdin\|--auth-pass-file 文件] [--auth-enabled true\|false] [--enabled true\|false]` | 修改端口参数、监听地址与认证，或启停端口 |
| `hs-prx port bind <端口ID> <节点1,节点2,... \| --all \| --group 分组ID>` | 为端口绑定有序节点队列，或直接绑定分组（自动跟随组内节点排序路由） |
| `hs-prx port use <端口ID> <节点ID>` | 手动热切端口当前激活节点 |
| `hs-prx port reorder <端口1,端口2,...>` | 按指定顺序重排代理端口展示与配置顺序 |
| `hs-prx port rm <端口ID>` | 删除代理端口 |
| `hs-prx routing get [--json]` | 查看当前分流模式、未命中流量兜底策略（`final_action`）、IPv6 处理策略、广告/QUIC 拦截开关与白名单 / 黑名单 / 拦截规则 |
| `hs-prx routing mode <bypass_cn\|whitelist\|blacklist>` | 切换分流模式（在线直发单字段 `PATCH`） |
| `hs-prx routing final <proxy\|direct>` | 设置未命中流量兜底策略：`proxy`（默认，走当前端口代理）或 `direct`（本地直连，兼容「默认直连 / 按需代理」习惯；未绑定节点的端口仍拒绝，`bypass_cn` 下缺失海外规则集时自动安全退回代理兜底） |
| `hs-prx routing ipv6 <reject\|allow>` | 设置 IPv6 流量处理策略：`reject`（默认，公网 IPv6 立即拒连 + AAAA 返回空 NOERROR 避免超时）或 `allow` |
| `hs-prx routing ads <on\|off>` | 开关广告与追踪域名拦截（`geosite-category-ads-all`，置于用户白名单之后，允许白名单覆盖误杀） |
| `hs-prx routing udp443 <on\|off>` | 开关 UDP 443（QUIC / HTTP/3）拦截，回落至更稳定的 TCP/TLS 传输 |
| `hs-prx routing add <whitelist\|blacklist\|block> <规则>` | 添加分流规则（在线携带 `If-Match` 局部 `PATCH`） |
| `hs-prx routing rm <whitelist\|blacklist\|block> <规则>` | 删除分流规则（在线携带 `If-Match` 局部 `PATCH`） |
| `hs-prx dns get\|set [--remote ...] [--fallbacks 列表] [--remote-strategy order\|fastest] [--direct ...] [--direct-fallbacks 列表] [--direct-strategy order\|fastest] [--strategy prefer_ipv4\|ipv4_only\|prefer_ipv6\|ipv6_only\|""] [--split-mode direct_proxy\|cn_whitelist\|strict] [--hijack true\|false] [--resolve-ip true\|false] [--optimistic true\|false] [--auto-failover true\|false] [--cache-capacity 8192]` | 读写多厂商远端 DNS（默认经代理直通 UDP 含 OpenDNS，支持纯 IP DoH）、多厂商直连 DNS 冗余候选池（`--direct-fallbacks ""` 在线/离线一致清空备用池仅保留主用）、远端与直连选路策略（`order` 顺序优先 / `fastest` 自动选优最快）、国内外分流解析模式、IP 解析策略、DNS 劫持、前置远端解析开关、乐观缓存（512–65536）与运行时故障切换配置 |
| `hs-prx dns probe [--direct]` / `hs-prx dns fastest [--direct]` | 经代理出口测速远端 DNS 候选池，或追加 `--direct` 本机直连测速直连 DNS 候选池；`fastest` 一键切换至有效延迟最低的可用厂商 |
| `hs-prx dns cache [flush]` | 查看 DNS 缓存状态、配置容量、预设目录与最近手动解析记录；追加 `flush` 免重启清空内核内存 DNS 缓存 |
| `hs-prx dns query <域名> [--type A\|AAAA\|HTTPS\|CNAME\|TXT]` | 通过当前运行内核的 Clash API 实时测试域名解析并返回应答、TTL 与耗时 |
| `hs-prx dns hosts ls\|set\|rm` | 管理手动解析（自定义 Hosts）：`ls` 查看列表、`set <域名> <IP1,IP2> [--comment 备注] [--enabled true\|false]` 新增或更新、`rm <域名>` 删除 |
| `hs-prx sysproxy <status\|on\|off\|restore> [--endpoint ep-default] [--bypass 规则] [--force]` | 管理 Windows 系统代理自动接管（WinINet，免管理员权限）：`on` 接管所选未开启认证的 mixed/http 端口并备份原设置，`off`/`restore` 安全还原并关闭自动接管（`--force` 强制还原） |
| `hs-prx tun <status\|on\|off> [--endpoint ep-default] [--stack mixed\|system\|gvisor] [--mtu 9000] [--strict-route true\|false] [--disable-sysproxy true\|false]` | 管理 Windows Wintun TUN 虚拟网卡模式（需管理员权限或已开启 `--tun` 的 Windows 系统服务） |
| `hs-prx update status [--json]` | 查看应用、内核与规则集版本、来源及自动更新配置 |
| `hs-prx update app [--check]` | 检查或一键在线升级 HS-PRX 应用本体。tarball / 脚本安装：SHA-256 校验后原地替换并自动重启；**deb / rpm 安装请用 `sudo hs-prx update app`**：下载对应 deb/rpm、按 `SHA256SUMS.txt` 校验并由 dpkg/rpm 安装；容器内禁用（更换镜像） |
| `hs-prx update core [--auto on\|off] [--interval 24]` | 立即更新内核（`hs-prx-core`）或配置独立自动更新 |
| `hs-prx update rules [--auto on\|off] [--interval 24]` | 立即更新 `.srs` 规则集或配置独立自动更新 |
| `hs-prx alerts get [--json]` | 查看当前系统通知、强提醒弹窗、Webhook 与各分类通知开关状态（服务未运行时直接读取本地配置） |
| `hs-prx alerts set [--desktop on\|off] [--critical on\|off] [--webhook <地址\|clear>] [--event-all-down on\|off] [--event-failover on\|off] [--event-recovered on\|off] [--event-fastest on\|off] [--event-dns on\|off] [--event-updates on\|off] [--event-system on\|off] [--json]` | 局部更新系统通知总开关、强弹窗、Webhook 或各分类通知开关（支持在线与离线原子修改；连接旧版本服务端时自动兼容或拒绝不支持的分类字段，避免误清空配置） |
| `hs-prx alerts test [--critical]` | 发送测试提醒（普通系统通知或全节点故障置顶强弹窗） |
| `hs-prx alerts events [--limit 30] [--json]` | 查看最近故障转移、恢复与更新事件 |
| `hs-prx daemon install\|uninstall\|status [--mode serve\|app] [--system] [--tun] [--user 用户] [--config-dir 目录] [--data-dir 目录] [--memory-max 512M]` | 管理开机自启（桌面环境下 `--system` 自动弹出原生系统管理员授权窗口；Windows 下 `--system` 注册 SCM 服务，默认最小权限 `NT SERVICE\HS-PRX`，追加 `--tun` 使用 `LocalSystem` 以支持 Wintun TUN；`--memory-max` 写入 systemd `MemoryMax=`，仅 Linux） |
| `hs-prx daemon migrate-windows [--tun] [--from-config-dir 目录] [--from-data-dir 目录] [--dry-run] [--json]` | 将 Windows 个人版配置与规则集原子迁移至 `%ProgramData%\HS-PRX` 并注册启动 Windows 系统服务（仅接受受管理员保护目录中的 `hs-prx.exe`） |
| `hs-prx daemon attach-info [--json]` | 检查 Windows 系统服务跨权限命名管道（`\\.\pipe\hs-prx-system-svc`）可达性与所有者信任状态 |
| `hs-prx daemon logs [-n 100]` | 查看最近的运行日志（默认最后 100 行） |
| `hs-prx daemon migrate [--dry-run] [--no-restart] [--json]` | 把 1.10.x 的 `/root/.config/hs-prx`、`/root/.local/share/hs-prx` 迁移到系统目录（deb/rpm 升级时自动执行；旧目录保留并写 `MIGRATED.txt`） |
| `hs-prx daemon unit [--system] [--user 用户] [--bin 路径] [--memory-max 512M] [--json]` | 打印将要使用的 systemd 单元（含安全加固配置） |
| `hs-prx version [--json]` | 查看版本号、构建模式与系统架构 |

**密码与敏感输入**：所有收密码的参数都支持标准输入或文件——`--pass-stdin`、`--pass-file <文件>`（读取第一行）；端口认证为 `--auth-pass-stdin`、`--auth-pass-file`。推荐写法：

```bash
printf '%s\n' '<密码>' | hs-prx web passwd --pass-stdin
read -rs P && printf '%s\n' "$P" | hs-prx web passwd --pass-stdin
```

原 `--pass` / `--auth-pass` / `--web-pass` 仍兼容，但会留在 shell 历史与进程列表中。

### 环境变量

| 变量 | 作用 |
|---|---|
| `HS_PRX_CONFIG_DIR` | 配置目录，覆盖默认位置 |
| `HS_PRX_DATA_DIR` | 数据目录（内核、规则、运行时文件、统计、日志），覆盖默认位置。设置了它或 `HS_PRX_CONFIG_DIR` 后，若该目录下没有运行中的实例，命令行**不会**回退连接默认 `127.0.0.1:23330` |
| `HS_PRX_BUNDLED_DIR` | 只在该目录查找内置内核 `hs-prx-core` 与规则集（自定义布局与测试用） |
| `HS_PRX_CONTAINER=1` | 标记容器安装（官方镜像已设置）：应用自升级禁用，`hs-prx healthcheck` 与 `doctor` 按容器判断 |
| `HS_PRX_DEPLOY_ENV` | 覆盖部署环境自动识别（影响 Web 提示页与升级指引） |

一键安装脚本 `scripts/install.sh` 另有自己的环境变量与参数（如 `HS_PRX_GITHUB_MIRROR`、`HS_PRX_WEB_PASS`、`HS_PRX_BIN_DIR`），以 `sh install.sh --help` 为准；容器的 `HS_PRX_VERSION` 见 [服务器部署指南](server.md)。

---

## 二、本地 REST 与 SSE 接口

默认监听 `http://127.0.0.1:23330`。支持 **账号密码登录会话 Cookie（`sid`，`HttpOnly; SameSite=Strict`；经 HTTPS 反代时带 `Secure`）** 与 **Bearer 令牌（`Authorization: Bearer <令牌>`）** 两种身份验证方式；macOS 默认关闭外部浏览器 Web 管理界面（`api.web_ui_enabled: false`，外部访问返回 `404`，桌面客户端经本机隔离密钥 Cookie 正常运行）。所有写接口均强制校验 Host、同源策略及 `Content-Type: application/json`。

| 方法与路径 | 说明 |
|---|---|
| `GET /api/auth/info` | 查询当前登录验证模式。**未登录时只返回 `{"auth_required":true,"authenticated":false}`**（不泄露产品名、版本、部署环境、用户名）；登录后返回是否需登录、Web 管理界面是否开启、是否桌面客户端会话、账号密码/令牌验证状态及用户名 |
| `GET /healthz` | 免登录健康检查，只返回 `ok`；本机发起的请求不校验 Host（容器 `HEALTHCHECK`、systemd 使用） |
| `POST /api/auth/login` / `POST /api/auth/logout` | 使用账号密码（或令牌）登录签发 `HttpOnly` 会话 Cookie（连续失败 5 次后按来源递增锁定：1 分钟起、翻倍、封顶 15 分钟，只按来源不按账号），或退出并吊销当前会话 |
| `PUT /api/auth/credentials` | 校验当前密码（或 CLI 令牌）后在线修改 Web 管理账号与密码，并自动使其他浏览器旧会话失效 |
| `GET /api/web/domains` / `PUT /api/web/domains` | 读取或整体替换经 HTTPS 反向代理访问的对外域名（`{"public_hosts":["prx.example.com"]}`） |
| `POST /api/web/token/rotate` | 轮换 API 令牌并仅返回一次新令牌；只允许本机（命令行等非外部 Web 客户端）调用，浏览器会话会被拒绝 |
| `PUT /api/web` | 实时开关外部浏览器 Web 管理界面（`{"enabled":true\|false}`；关闭时自动吊销外部浏览器登录会话，不影响原生桌面端与命令行） |
| `GET /api/status` | 聚合运行快照（含单调递增 `config_revision`、内核、本机网络连通状态 `host_network`、端口、节点真实延迟与 TCP Ping、分流、远端与直连 DNS 探测状态 `dns_status`/`direct_dns_status`、`dns_cache` 缓存状态/实际内核第一备用 `active_direct_backup_dns`/预设目录/最近查询记录、窗口配置、更新状态与告警事件）。其中 `stats.live_routes` 是正在传输的「端口 → 出口节点 / 直连」路径；`stats.recent_routes` 是最近一次有流量时使用的路径（`endpoint_id`、`node_id`、`is_direct`、`last_active_at`），流量停止和重启后仍保留（存于数据目录的 `stats.json`），`hs-prx stats reset` 时清空 |
| `GET /api/config` / `PUT /api/config` | 读取或整体更新配置（返回自动脱敏，校验通过后原子落盘并热生效）。请求体必须包含至少 2 个核心配置分段，空对象或单字段 JSON 返回 400 且不改动配置 |
| `GET /api/config/export?scope=all\|nodes&format=json\|uris` | 导出配置备份：`all` 只支持 `json`，会清除 Web 密码哈希、令牌与对外域名；`nodes` 支持 `json` 或 `uris`（`anytls://` 链接列表） |
| `POST /api/config/import` | 导入备份（`{"scope":"all\|nodes","mode":"merge\|replace","raw":"<文本>"}` 或用 `data` 传 JSON 对象；`scope=all` 仅支持 `replace`），返回导入摘要与脱敏后的配置 |
| `PUT /api/language` | 切换界面语言（`{"language":"zh\|en"}`） |
| `GET /api/desktop` / `PUT`·`PATCH /api/desktop` | 读写窗口与状态栏设置（支持指针局部更新与 `X-Config-Revision` / `If-Match` 乐观并发校验，过旧版本返回 `409 Conflict`） |
| `POST /api/desktop/power-network` | 供本地桌面客户端上报系统休眠/唤醒与网络路径切换事件（`sleep\|wake\|network_online\|network_offline`，外部 Web 拒绝访问） |
| `GET /api/geo/countries` | 获取完整 ISO 3166-1 alpha-2 国家/地区代码目录（含国旗、中英文名与常用地区标识） |
| `GET /api/groups` / `POST /api/groups` / `PUT /api/groups/{id}` / `DELETE /api/groups/{id}` | 节点分组增删改查（含 `strategy`：`order\|fastest` 与 `is_default`）；内置默认分组 `grp-default` 受保护不可删除，删除其他分组时组内节点与绑定端口自动迁入默认分组 |
| `POST /api/groups/reorder` | 原子调整节点分组排列顺序（`{"group_ids":["grp-2","grp-1"]}`） |
| `GET /api/nodes` / `POST /api/nodes` / `PUT /api/nodes/{id}` / `DELETE /api/nodes/{id}` | 节点增删改查。未指定分组时自动归入默认分组；新增节点时若同时绑定的端口跟随另一个分组（与节点所属分组不同），返回 400 并说明原因 |
| `PUT /api/nodes/{id}/country` | 手动指定节点 2 位国家代码（`{"country_code":"US"}`）或传空串恢复自动识别（不中断内核） |
| `POST /api/nodes/reorder` | 原子重排节点顺序及跨分组归类（`{"nodes":[{"id":"...","group_id":"..."}]}`） |
| `POST /api/nodes/batch-delete` | 批量删除节点（`{"node_ids":["..."]}`） |
| `POST /api/nodes/batch-move` | 批量移动节点到分组，`group_id` 为空时自动移入默认分组（`{"node_ids":["..."],"group_id":"..."}`） |
| `GET /api/nodes/{id}/uri` | 导出指定节点的标准 `anytls://` 分享链接 |
| `POST /api/nodes/import` | 批量导入节点或在线订阅（`{"input":"...","group_id":"..."}`）；未指定分组时自动归入默认分组 |
| `POST /api/nodes/probe` / `POST /api/nodes/probe/cancel` | 触发指定模式测速（支持 `node_id` 单测、`node_ids` 子集测速如仅测已展开分组，或省略测试全部启用节点；`mode` 可选 `real\|tcp\|speed\|all`，`async:true` 异步执行）或取消批量测速 |
| `GET /api/stats` / `POST /api/stats/reset` | 查询完整流量统计报告（52 周用量热力图、近 30 天状态卡热力图、实时速率曲线、24 小时柱状分布、节点与端口排行）或清空统计 |
| `GET /api/endpoints` / `POST /api/endpoints` / `PUT /api/endpoints/{id}` / `DELETE /api/endpoints/{id}` | 代理端口增删改查（端口统一绑定节点分组，默认绑定 `grp-default`） |
| `POST /api/endpoints/reorder` | 原子调整代理端口排列顺序（`{"endpoint_ids":["ep-2","ep-1"]}`） |
| `POST /api/endpoints/batch-delete` | 批量删除代理端口（`{"endpoint_ids":["..."]}`） |
| `POST /api/endpoints/batch-bind-group` | 批量把端口绑定到分组（`{"endpoint_ids":["..."],"group_id":"..."}`）；`group_id` 不能为空 |
| `POST /api/endpoints/{id}/select` | 手动热切端口当前活跃节点（`{"node_id":"..."}`） |
| `GET /api/routing` / `PUT`·`PATCH /api/routing` | 读写分流模式、未命中流量兜底（`final_action`：`proxy\|direct`）、IPv6 处理策略（`ipv6_mode`）、广告/UDP 443 拦截开关（`block_ads`、`block_udp_443`）与规则列表（支持指针局部合并与 `If-Match` `409` 防覆盖） |
| `GET /api/dns` / `PUT`·`PATCH /api/dns` | 读写远端 DNS 候选池、直连 DNS 冗余候选池（`direct_dns_list`）、远端与直连选路策略（`remote_strategy` / `direct_strategy`：`order\|fastest`）、国内外分流模式（`split_mode`：`direct_proxy\|cn_whitelist\|strict`）、手动解析（`hosts`）、缓存容量、乐观缓存与运行时自动故障切换配置（支持指针局部合并与 `If-Match` `409` 防覆盖；DNS 地址拒绝查询参数与片段） |
| `GET /api/dns/cache` / `POST /api/dns/cache/flush` | 查看 DNS 缓存元数据（容量、乐观缓存、远端/直连实际生效与第一备用地址、当前策略、最近清空时间与次数、预设目录、最近手动解析记录及上游内核枚举限制说明）或免重启清空内核内存 DNS 缓存 |
| `POST /api/dns/query` | 通过运行内核实时解析指定域名（`{"domain":"example.com","type":"A"}`）并记入最近手动查询历史 |
| `POST /api/dns/hosts/parse` | 解析并校验标准 `/etc/hosts` 文本（`{"text":"10.0.0.8 api.example # 备注"}`），返回结构化条目供批量导入 |
| `POST /api/dns/probe` / `POST /api/dns/select-fastest` | 经当前代理出口预热多采样测速全部候选远端 DNS 稳态延迟、抖动（`jitter_ms`）、综合评分（`effective_score_ms`）、首连握手耗时（`cold_ms`）与长连接复用标志（`conn_reused`），或自动切换至有效延迟最低的可用厂商（`select-fastest` 支持 `If-Match` `409` 乐观并发校验并返回 `current_revision`；差距 < 10 ms 时返回 `kept_current: true` 保持不重载；`h3://` 因零依赖诚实返回不支持直接探测而不误报） |
| `POST /api/dns/direct/probe` / `POST /api/dns/direct/select-fastest` | 本机直连并发测速全部候选直连 DNS 稳态延迟、抖动、综合评分（`effective_score_ms`）、首连耗时（`cold_ms`）与连接复用标志（`conn_reused`），或自动切换至最快可用直连 DNS（`select-fastest` 支持 `If-Match` `409` 乐观并发校验与 10 ms 防抖动阈值） |
| `GET /api/health-config` / `PUT`·`PATCH /api/health-config` | 读写健康检测与故障转移阈值参数（支持指针局部合并与 `If-Match` `409`） |
| `GET /api/alerts` / `PUT`·`PATCH /api/alerts` / `POST /api/alerts/test` | 读写告警配置（含 `notify_events` 分类开关；支持指针局部合并与 `If-Match` `409`，外部 Web 会话仅可修改 `webhook_url` 而不可改宿主机通知与分类开关）或触发测试通知/弹窗 |
| `GET /api/alerts/permission` / `POST /api/alerts/request-permission` | 查询原生系统通知权限状态，或弹出 macOS 授权请求 / 直达系统通知设置 |
| `GET /api/updates` / `PUT`·`PATCH /api/updates` | 读写应用、内核与规则更新状态及自动更新开关与周期（支持指针局部合并与 `If-Match` `409`，返回 `{"config":…,"state":…}`）。`state` 中的 `app_update_mode`（`self` 就地升级 / `package` deb·rpm 请在终端执行 `sudo hs-prx update app` / `container` 更换镜像）与 `app_update_hint`（非 `self` 时给出的升级提示文案） |
| `GET` 或 `POST /api/updates/app/check` / `POST /api/updates/app` | 检查 HS-PRX 新版本，或一键下载、SHA-256 校验、原子替换并自动重启应用。不能就地升级时 `POST /api/updates/app` 返回错误：<br>• deb / rpm 安装返回 HTTP 409，`error` 字段即 `app_update_hint` 那句提示，含命令 `sudo hs-prx update app`；<br>• 容器及其他不支持应用内升级的部署环境返回 HTTP 400，提示访问 `/update-guide` 查看升级步骤（容器请更换镜像）。 |
| `POST /api/updates/core` / `POST /api/updates/rules` | 立即检查并更新内核或规则集 |
| `GET /api/sysproxy` / `PUT /api/sysproxy` / `POST /api/sysproxy/restore` | 读写 Windows 系统代理自动接管配置与状态，或恢复系统代理并持久化关闭自动接管（`{"force":false\|true}`） |
| `GET /api/tun` / `PUT /api/tun` | 读写 Windows Wintun TUN 虚拟网卡模式配置与权限/运行状态 |
| `GET /api/daemon/status` | 查询系统级与用户级开机自启综合状态 |
| `POST /api/daemon/install` / `POST /api/daemon/uninstall` | 安装或卸载开机自启（Windows 系统级安装支持 `{"enable_tun":true}`） |
| `POST /api/daemon/migrate-to-service` | Windows 一键将个人版配置迁移至 `%ProgramData%\HS-PRX` 并注册启动系统服务（`{"enable_tun":bool,"dry_run":bool}`；缺少受保护机器级安装时返回 `409 Conflict` 与安装指引） |
| `POST /api/core/start` / `POST /api/core/stop` / `POST /api/core/restart` | 控制代理核心启动、停止与重启 |
| `GET /api/logs` | 读取代理核心最近运行日志 |
| `GET /api/events` | 查询事件历史（事件类型含 `failover`、`recovered`、`fastest_switch`、`dns_switch`、`all_down`、`core_updated`、`rules_updated`、`app_update`、`system`、`test`）；携带 `Accept: text/event-stream` 或 `?stream=1` 时建立增量 SSE 推送流：全量配置/节点变化发 `status`、实时速率更新仅发轻量 `traffic`、保活发 `heartbeat`、`alert` 附带产生时刻的脱敏 `alert_config` 与 `muted` 标记 |
| `GET /update-guide` | 升级指引网页（按部署环境给出 Docker、无头服务器或桌面版的升级方法）；未登录时跳转到登录页 |

---

## 三、退出码约定

- `0`：执行成功
- `1`：运行时错误、网络异常或权限被取消
- `2`：命令行参数或配置校验错误
