# CLI、REST API 与智能体指南 / CLI, REST API & Agent Guide

[中文](#中文) | [English](#english)

---

<a id="中文"></a>

## 中文

HS-PRX 的所有能力均同时暴露为命令行（CLI）与本地 HTTP JSON API，方便开发者脚本化编排（DX）以及 AI 智能体无歧义读写与验证（AX）。

### 1. CLI 命令速查

所有查询与变更命令均支持 `--json`（输出结构化 JSON）与 `--api <addr>`（指定控制面地址，默认 `http://127.0.0.1:23330`）。若后台服务尚未启动，配置类命令可直接原子读写本地配置文件。

| 命令 | 说明 |
|---|---|
| `hs-prx` / `hs-prx app` | 启动独立桌面托盘窗口应用（无图形环境自动降级为 `serve`） |
| `hs-prx serve [--api 127.0.0.1:23330]` | 前台运行代理核心与控制服务（含内嵌 Web UI） |
| `hs-prx status [--json]` | 查看内核状态、端口激活节点、延迟、路由模式与更新状态 |
| `hs-prx node ls [--json]` | 列出所有 AnyTLS 节点与健康状态 |
| `hs-prx node add --name HK --server host --port 443 --password pwd [--sni ...] [--insecure]` | 手动添加 AnyTLS 节点 |
| `hs-prx node import <uri\|file\|url> [--bind ep-default]` | 导入 `anytls://` 链接、多行文件或订阅 URL |
| `hs-prx node rm <id>` | 删除节点 |
| `hs-prx node probe [id]` | 立即探测全部或指定节点延迟与连通性 |
| `hs-prx port ls [--json]` | 列出所有本地/局域网代理端口与绑定队列 |
| `hs-prx port add --name LAN --protocol mixed --listen 0.0.0.0 --port 23334 [--auth-user u --auth-pass p]` | 新增代理端口 |
| `hs-prx port set <id> [--protocol ...] [--listen ...] [--port ...] [--auth-enabled true\|false]` | 修改端口参数与认证 |
| `hs-prx port bind <id> <node1,node2,...> \| --all` | 设置端口有序故障转移节点队列 |
| `hs-prx port use <id> <node-id>` | 手动切换端口当前激活节点 |
| `hs-prx port rm <id>` | 删除代理端口 |
| `hs-prx routing get [--json]` | 查看路由模式与白/黑/拦截规则 |
| `hs-prx routing mode <bypass_cn\|whitelist\|blacklist>` | 切换路由模式 |
| `hs-prx routing add <whitelist\|blacklist\|block> <pattern>` | 添加路由规则 |
| `hs-prx routing rm <whitelist\|blacklist\|block> <pattern>` | 移除路由规则 |
| `hs-prx dns get\|set [--remote ...] [--direct ...] [--hijack true\|false]` | 读写防泄露分流 DNS 配置 |
| `hs-prx update status [--json]` | 查看内核与规则版本及自动更新开关 |
| `hs-prx update core [--auto on\|off] [--interval 24]` | 立即更新 `sing-box` 内核或开关自动更新 |
| `hs-prx update rules [--auto on\|off] [--interval 24]` | 立即更新 `.srs` 规则集或开关自动更新 |
| `hs-prx alerts test [--critical]` | 发送测试提醒（普通通知或全节点故障强弹窗） |
| `hs-prx alerts events [--limit 50] [--json]` | 查看最近故障转移、恢复与更新事件 |
| `hs-prx daemon install\|uninstall\|status\|logs [--mode serve\|app] [--system]` | 管理 macOS `launchd` / Linux `systemd`（含 `linger`）开机自启服务 |
| `hs-prx version [--json]` | 输出版本、构建模式与平台信息 |

### 2. 本地 REST & SSE API

默认监听 `http://127.0.0.1:23330`。若配置了 `api.token`，需携带请求头 `Authorization: Bearer <token>`。

| 方法与路径 | 说明 |
|---|---|
| `GET /api/status` | 聚合状态快照（内核、端口、节点健康、路由、更新、活跃告警） |
| `GET /api/config` / `PUT /api/config` | 读取或整体更新配置（自动校验并热生效） |
| `GET /api/nodes` / `POST /api/nodes` / `PUT /api/nodes/{id}` / `DELETE /api/nodes/{id}` | 节点 CRUD |
| `POST /api/nodes/import` | 批量导入 `anytls://` 文本或订阅 URL（`{"input":"...","bind_endpoint_id":"..."}`） |
| `POST /api/nodes/probe` | 触发即时探测（可选 `{"node_id":"..."}`） |
| `GET /api/endpoints` / `POST /api/endpoints` / `PUT /api/endpoints/{id}` / `DELETE /api/endpoints/{id}` | 代理端口 CRUD |
| `POST /api/endpoints/{id}/select` | 手动切换端口当前节点（`{"node_id":"..."}`） |
| `GET /api/routing` / `PUT /api/routing` | 读写路由模式与规则列表 |
| `GET /api/health-config` / `PUT /api/health-config` | 读写健康检查与故障转移参数 |
| `GET /api/alerts` / `PUT /api/alerts` / `POST /api/alerts/test` | 读写告警配置与触发测试弹窗 |
| `GET /api/updates` / `PUT /api/updates` | 读写内核与规则独立自动更新开关 |
| `POST /api/updates/core` / `POST /api/updates/rules` | 立即触发内核或规则更新 |
| `POST /api/core/start` / `POST /api/core/stop` / `POST /api/core/restart` | 控制代理核心启停 |
| `GET /api/events` | 历史事件列表；带 `Accept: text/event-stream` 时建立 SSE 实时事件流 |

### 3. 退出码约定

- `0`：执行成功
- `1`：运行时错误或请求失败
- `2`：参数或配置校验错误

---

<a id="english"></a>

## English

Every capability in HS-PRX is exposed symmetrically through the CLI and the local HTTP JSON/SSE API, delivering first-class Developer Experience (DX) and Agent Experience (AX).

### 1. CLI Quick Reference

All commands support `--json` for machine-readable output and `--api <url>` (default `http://127.0.0.1:23330`). Configuration commands work even when the daemon is stopped by atomically updating `~/.config/hs-prx/config.json`.

- **Lifecycle**: `hs-prx` / `hs-prx app`, `hs-prx serve`, `hs-prx status --json`, `hs-prx daemon install|uninstall|status|logs`
- **Nodes**: `hs-prx node ls|add|import|rm|probe`
- **Endpoints**: `hs-prx port ls|add|set|bind|use|rm`
- **Routing**: `hs-prx routing get|mode|add|rm`
- **Updates**: `hs-prx update status|core|rules`
- **Alerts**: `hs-prx alerts test|events`

### 2. Local REST & SSE API

Default address: `http://127.0.0.1:23330`. If `api.token` is set, include `Authorization: Bearer <token>`.

- `GET /api/status` — Full runtime snapshot (core, endpoints, active nodes, latencies, routing, updates, critical alerts)
- `GET/PUT /api/config` — Read or atomically replace validated configuration
- `GET/POST /api/nodes`, `PUT/DELETE /api/nodes/{id}`, `POST /api/nodes/import`, `POST /api/nodes/probe`
- `GET/POST /api/endpoints`, `PUT/DELETE /api/endpoints/{id}`, `POST /api/endpoints/{id}/select`
- `GET/PUT /api/routing`, `GET/PUT /api/health-config`, `GET/PUT /api/alerts`, `POST /api/alerts/test`
- `GET/PUT /api/updates`, `POST /api/updates/core`, `POST /api/updates/rules`
- `POST /api/core/start|stop|restart`
- `GET /api/events` — JSON event history, or Server-Sent Events stream when `Accept: text/event-stream` is sent

### 3. Exit Codes

- `0`: Success
- `1`: Runtime or API error
- `2`: Usage or validation error
