# 命令行与本地接口手册

HS-PRX 的全部能力均同时提供命令行（CLI）与本地 HTTP JSON / SSE 接口，既便于日常快捷管理，也便于脚本编排与 AI 智能体自动化调用。

---

## 一、命令行速查

所有查询与配置变更命令均支持 `--json`（输出结构化 JSON）与 `--api <地址>`（指定控制面地址，默认 `http://127.0.0.1:23330`）。若后台服务尚未启动，配置类命令会自动原子读写本地 `~/.config/hs-prx/config.json`。

| 命令 | 说明 |
|---|---|
| `hs-prx` / `hs-prx app [--minimized]` | 启动原生桌面菜单栏应用（若后台守护服务已在运行则自动附着；无图形环境自动降级为 `serve`） |
| `hs-prx serve [--listen 127.0.0.1:23330] [--web-random] [--no-web] [--daemon]` | 运行代理核心、本地/远程 Web 管理界面与 API（`--web-random` 启用随机端口与登录认证，`--no-web` 仅运行纯 API/CLI 控制面并禁用静态 Web UI） |
| `hs-prx web <info\|on\|off\|enable\|passwd\|disable\|rotate-token> [--listen 0.0.0.0] [--port 0] [--user admin] [--pass <密码>] [--disable-ui]` | 开关或配置 Web 管理界面与账号密码认证：macOS 默认关闭外部 Web 界面，`on`/`off` 即时开关外部浏览器访问（桌面端与命令行不受影响），`enable` 开启远程随机端口与账号密码，`passwd` 在线/离线修改账号密码，`disable --disable-ui` 关闭远程并停用 Web 界面，`info` 查看状态与凭据 |
| `hs-prx status [--json]` | 查看内核状态、端口激活节点、国旗与真实延迟、今日流量汇总、分流模式、窗口配置与更新状态 |
| `hs-prx stats [reset] [--json]` | 查看流量统计、实时速率、近一年 52 周用量热力图与节点/端口排行（`reset` 清空统计） |
| `hs-prx group <ls\|add\|rename\|assign\|reorder\|rm>` | 管理节点分组：创建/重命名/删除分组、设置分组内节点归类与排序、调整分组排列顺序 |
| `hs-prx node ls [--json]` | 列出所有 AnyTLS 节点、所属分组、国旗、健康状态、真实延迟、TCP Ping 与真实下载速度 |
| `hs-prx node add --name 香港 --server 主机 --port 443 --password 密码 [--group 分组ID] [--country HK] [--sni ...] [--insecure]` | 手动添加 AnyTLS 节点 |
| `hs-prx node import <链接\|文件\|订阅URL> [--group 分组ID] [--bind ep-default]` | 导入 `anytls://` 链接、多行文本、Clash YAML 或在线订阅 |
| `hs-prx node country <节点ID> <2位ISO国家代码\|--auto>` | 为节点手动指定国家代码（如 `US`、`HK`、`JP`）或恢复 GeoIP 自动识别 |
| `hs-prx node rm <节点ID>` | 删除节点 |
| `hs-prx node probe [节点ID] [--mode real\|tcp\|speed\|all]` | 按需分别或逐一测试**真实代理延迟**、**TCP Ping** 与 **真实下载速度** |
| `hs-prx port ls [--json]` | 列出所有本地 / 局域网代理端口与绑定的分组或节点队列 |
| `hs-prx port add --name 局域网 --protocol mixed --listen 0.0.0.0 --port 23334 [--group 分组ID] [--auth-user u --auth-pass p]` | 新增代理端口（可直接绑定分组或指定节点） |
| `hs-prx port set <端口ID> [--protocol ...] [--listen ...] [--port ...] [--auth-enabled true\|false]` | 修改端口参数、监听地址与认证 |
| `hs-prx port bind <端口ID> <节点1,节点2,... \| --all \| --group 分组ID>` | 为端口绑定有序节点队列，或直接绑定分组（自动跟随组内节点排序路由） |
| `hs-prx port use <端口ID> <节点ID>` | 手动热切端口当前激活节点 |
| `hs-prx port reorder <端口1,端口2,...>` | 按指定顺序重排代理端口展示与配置顺序 |
| `hs-prx port rm <端口ID>` | 删除代理端口 |
| `hs-prx routing get [--json]` | 查看当前分流模式与白名单 / 黑名单 / 拦截规则 |
| `hs-prx routing mode <bypass_cn\|whitelist\|blacklist>` | 切换分流模式 |
| `hs-prx routing add <whitelist\|blacklist\|block> <规则>` | 添加分流规则 |
| `hs-prx routing rm <whitelist\|blacklist\|block> <规则>` | 删除分流规则 |
| `hs-prx dns get\|set [--remote ...] [--fallbacks 列表] [--direct ...] [--optimistic true\|false] [--auto-failover true\|false] [--cache-capacity 8192]` | 读写多厂商加密 DNS、乐观缓存与自动故障切换配置 |
| `hs-prx dns probe` / `hs-prx dns fastest` | 经当前代理出口并发测速全部候选加密 DNS，或一键优选切换至最快厂商 |
| `hs-prx update status [--json]` | 查看应用、内核与规则集版本、来源及自动更新配置 |
| `hs-prx update app [--check]` | 检查或一键在线升级 HS-PRX 应用本体（SHA-256 校验、原地替换并自动重启） |
| `hs-prx update core [--auto on\|off] [--interval 24]` | 立即更新 `sing-box` 内核或配置独立自动更新 |
| `hs-prx update rules [--auto on\|off] [--interval 24]` | 立即更新 `.srs` 规则集或配置独立自动更新 |
| `hs-prx alerts test [--critical]` | 发送测试提醒（普通系统通知或全节点故障置顶强弹窗） |
| `hs-prx alerts events [--limit 50] [--json]` | 查看最近故障转移、恢复与更新事件 |
| `hs-prx daemon install\|uninstall\|status\|logs [--mode serve\|app] [--system]` | 管理开机自启（桌面环境下 `--system` 自动弹出原生系统管理员授权窗口） |
| `hs-prx version [--json]` | 查看版本号、构建模式与系统架构 |

---

## 二、本地 REST 与 SSE 接口

默认监听 `http://127.0.0.1:23330`。支持 **账号密码登录会话 Cookie（`hs_prx_session`，`HttpOnly; SameSite=Strict`）** 与 **Bearer 令牌（`Authorization: Bearer <令牌>`）** 两种身份验证方式；macOS 默认关闭外部浏览器 Web 管理界面（`api.web_ui_enabled: false`，外部访问返回 `404`，桌面客户端经本机隔离密钥 `hs_prx_desktop` Cookie 正常运行）。所有写接口均强制校验 Host、同源策略及 `Content-Type: application/json`。

| 方法与路径 | 说明 |
|---|---|
| `GET /api/auth/info` | 查询当前登录验证模式（是否需登录、Web 管理界面是否开启、是否桌面客户端会话、账号密码/令牌验证状态及用户名） |
| `POST /api/auth/login` / `POST /api/auth/logout` | 使用账号密码（或令牌）登录签发 `HttpOnly` 会话 Cookie（含单 IP 防暴力破解限流），或退出并吊销当前会话 |
| `PUT /api/auth/credentials` | 校验当前密码（或 CLI 令牌）后在线修改 Web 管理账号与密码，并自动使其他浏览器旧会话失效 |
| `PUT /api/web` | 实时开关外部浏览器 Web 管理界面（`{"enabled":true\|false}`；关闭时自动吊销外部浏览器登录会话，不影响原生桌面端与命令行） |
| `GET /api/status` | 聚合运行快照（内核、本机网络连通状态 `host_network`、端口、节点真实延迟与 TCP Ping、分流、窗口配置、更新状态与告警事件） |
| `GET /api/config` / `PUT /api/config` | 读取或整体更新配置（返回自动脱敏，校验通过后原子落盘并热生效） |
| `GET /api/desktop` / `PUT /api/desktop` | 读写窗口与状态栏设置（`popover_mode`、`hide_dock_icon`、`hide_menu_bar_icon`、`hide_status_bar`） |
| `POST /api/desktop/power-network` | 供本地桌面客户端上报系统休眠/唤醒与网络路径切换事件（`sleep\|wake\|network_online\|network_offline`，外部 Web 拒绝访问） |
| `GET /api/geo/countries` | 获取完整 ISO 3166-1 alpha-2 国家/地区代码目录（含国旗、中英文名与常用地区标识） |
| `GET /api/groups` / `POST /api/groups` / `PUT /api/groups/{id}` / `DELETE /api/groups/{id}` | 节点分组增删改查（删除分组仅移回未分组并无缝保留端口路由） |
| `POST /api/groups/reorder` | 原子调整节点分组排列顺序（`{"group_ids":["grp-2","grp-1"]}`） |
| `GET /api/nodes` / `POST /api/nodes` / `PUT /api/nodes/{id}` / `DELETE /api/nodes/{id}` | 节点增删改查 |
| `PUT /api/nodes/{id}/country` | 手动指定节点 2 位国家代码（`{"country_code":"US"}`）或传空串恢复自动识别（不中断内核） |
| `POST /api/nodes/reorder` | 原子重排节点顺序及跨分组归类（`{"nodes":[{"id":"...","group_id":"..."}]}`） |
| `GET /api/nodes/{id}/uri` | 导出指定节点的标准 `anytls://` 分享链接 |
| `POST /api/nodes/import` | 批量导入节点或在线订阅（`{"input":"...","bind_endpoint_id":"..."}`） |
| `POST /api/nodes/probe` / `POST /api/nodes/probe/cancel` | 触发指定模式测速（`{"node_id":"...","mode":"real\|tcp\|speed\|all","async":true}`）或取消批量测速 |
| `GET /api/stats` / `POST /api/stats/reset` | 查询完整流量统计报告（52 周用量热力图、实时速率曲线、24 小时柱状分布、节点与端口排行）或清空统计 |
| `GET /api/endpoints` / `POST /api/endpoints` / `PUT /api/endpoints/{id}` / `DELETE /api/endpoints/{id}` | 代理端口增删改查 |
| `POST /api/endpoints/reorder` | 原子调整代理端口排列顺序（`{"endpoint_ids":["ep-2","ep-1"]}`） |
| `POST /api/endpoints/{id}/select` | 手动热切端口当前活跃节点（`{"node_id":"..."}`） |
| `GET /api/routing` / `PUT /api/routing` | 读写分流模式与规则列表 |
| `GET /api/dns` / `PUT /api/dns` | 读写多厂商加密 DNS、缓存容量、乐观缓存与自动故障切换配置 |
| `POST /api/dns/probe` / `POST /api/dns/select-fastest` | 经当前代理出口并发测试全部候选远端 DNS 延迟，或自动切换至最快可用厂商 |
| `GET /api/health-config` / `PUT /api/health-config` | 读写健康检测与故障转移阈值参数 |
| `GET /api/alerts` / `PUT /api/alerts` / `POST /api/alerts/test` | 读写告警配置或触发测试通知/弹窗 |
| `GET /api/alerts/permission` / `POST /api/alerts/request-permission` | 查询原生系统通知权限状态，或弹出 macOS 授权请求 / 直达系统通知设置 |
| `GET /api/updates` / `PUT /api/updates` | 读写应用、内核与规则更新状态及自动更新开关与周期 |
| `POST /api/updates/app/check` / `POST /api/updates/app` | 检查 HS-PRX 新版本，或一键下载、SHA-256 校验、原子替换并自动重启应用 |
| `POST /api/updates/core` / `POST /api/updates/rules` | 立即检查并更新内核或规则集 |
| `GET /api/daemon/status` | 查询系统级与用户级开机自启综合状态 |
| `POST /api/daemon/install` / `POST /api/daemon/uninstall` | 安装或卸载开机自启（系统级操作自动弹出原生管理员授权窗口） |
| `POST /api/core/start` / `POST /api/core/stop` / `POST /api/core/restart` | 控制代理核心启动、停止与重启 |
| `GET /api/logs` | 读取代理核心最近运行日志 |
| `GET /api/events` | 查询事件历史；携带 `Accept: text/event-stream` 或 `?stream=1` 时建立 SSE 实时状态推送流 |

---

## 三、退出码约定

- `0`：执行成功
- `1`：运行时错误、网络异常或权限被取消
- `2`：命令行参数或配置校验错误
