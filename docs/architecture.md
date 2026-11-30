# 架构与故障转移设计 / Architecture & Failover

[中文](#中文) | [English](#english)

---

<a id="中文"></a>

## 中文

### 1. 总体架构

HS-PRX 采用单二进制、零第三方 Go 依赖架构，由一个核心引擎同时驱动桌面应用、内嵌 Web UI、CLI 与后台守护服务：

```
┌────────────────────────────────────────────────────────────┐
│  Desktop Tray App (macOS Cocoa/WKWebView · Linux GTK3)     │
│  Web UI (embed.FS)  ·  CLI (--json)  ·  AI Agents (AX)     │
└──────────────────────────┬─────────────────────────────────┘
                           │ Local REST / SSE (127.0.0.1:23330)
┌──────────────────────────▼─────────────────────────────────┐
│                     HS-PRX Engine                          │
│  Config Store (原子写入) │ Health Monitor (故障转移/恢复)  │
│  Updater (内核/规则独立) │ Notifier (系统通知/强弹窗/Hook) │
└──────────────┬──────────────────────────┬──────────────────┘
               │ 生成配置 / 进程管理      │ Clash API 热切换 + 独立探针通道
┌──────────────▼──────────────────────────▼──────────────────┐
│                     sing-box Core                          │
│  Inbounds: 23333 (mixed) / 自定义端口 / 内部探针端口        │
│  Selectors: pool-<ep> → [node-1, node-2, node-3]           │
│  Outbounds: AnyTLS 节点列表 + direct                        │
│  Route: sniff → 自定义规则 → 规则集(.srs) → 端口默认代理    │
└────────────────────────────────────────────────────────────┘
```

### 2. 多端口与独立故障转移队列

每个监听端口（Endpoint）独立定义：
- 协议：`mixed`（HTTP + SOCKS5 混合）、`http` 或 `socks5`
- 监听地址：`127.0.0.1`（仅本机）或 `0.0.0.0`（局域网）或任意指定网卡地址
- 可选认证：用户名 + 密码
- 绑定队列：`node_ids` 有序列表，索引越靠前优先级越高（例如 `[N1, N2, N3]`）

编译器会为每个已启用端口生成独立入站标签 `ep-<id>` 与选择器出站 `pool-<id>`，从而做到不同端口互相隔离、各自故障转移且互不影响。

### 3. 探针与故障转移状态机

为避免单次抖动误切，同时确保真实代理链路可用性，HS-PRX 通过 `sing-box` 内部回环认证探针入站（仅监听 `127.0.0.1` 随机端口 + 运行时随机密钥），按 `auth_user = node-<id>` 将探针请求精准路由至对应 AnyTLS 节点，并发探测每个节点的真实 HTTPS/HTTP 连通性与延迟（ms）。

#### 节点状态转移

- 初始状态为 `unknown`：首次探测成功立即置为 `healthy`；连续失败达到 `fail_threshold`（默认 `2`）置为 `down`。
- `healthy` → 单次失败置为 `degraded`；连续失败达 `fail_threshold` 置为 `down`。
- `down` → 连续成功达 `recover_threshold`（默认 `2`）置为 `healthy`。

#### 端口切换与自动恢复

1. **故障转移**：若当前激活节点进入 `down`，按队列顺序查找下一个非 `down` 节点（优先 `healthy`），通过 `sing-box` Clash API `PUT /proxies/pool-<id>` 毫秒级热切，不重启内核、不中断监听端口，并发送**系统通知**。
2. **全节点故障**：若端口绑定的全部节点均为 `down`，标记端口为 `all_down`（同一次故障周期仅弹窗一次，防止轰炸），触发**强提醒弹窗**（macOS `NSAlert` / `osascript`、Linux `GtkMessageDialog` / `zenity` / `notify-send -u critical`），并同步推送 Web 告警、SSE 事件与可选 Webhook。
3. **自动恢复**：开启 `auto_recover`（默认开启）时，只要更高优先级节点恢复为 `healthy`（或全挂后任意节点恢复为 `healthy`），立即热切回最高优先级可用节点并发送恢复通知。

### 4. 三模式路由语义（未匹配默认代理）

所有路由规则均先执行 `action: sniff` 嗅探域名，随后按自上而下顺序匹配：

| 模式 | 直连规则 | 代理 / 拦截规则 | 未匹配默认出口 |
|---|---|---|---|
| `bypass_cn`（默认 · 绕过中国大陆） | 自定义白名单 + 局域网/私有地址 + `geosite-cn` + `geoip-cn` | 自定义拦截（`reject`）、自定义黑名单（强制走当前端口代理） | 当前端口代理 `pool-<ep>` |
| `whitelist`（白名单模式） | 仅自定义白名单 + 局域网/私有地址（不绕过中国大陆） | 自定义拦截（`reject`） | 当前端口代理 `pool-<ep>` |
| `blacklist`（黑名单模式） | 自定义白名单例外 + 局域网/私有地址 | 自定义拦截（`reject`）；黑名单按 `blacklist_action` 走强制代理或拦截 | 当前端口代理 `pool-<ep>` |

### 5. DNS 防泄露设计

- **分流加密解析**：
  - `dns-direct`（默认 `local`）仅用于 AnyTLS 节点域名引导、局域网/私有域、自定义白名单与 `bypass_cn` 模式下的中国大陆域名（`geosite-cn`）。
  - `dns-remote`（默认 `https://1.1.1.1/dns-query`，通过活跃代理池 `pool-*` 转发）作为默认解析出口，确保非直连与未知域名**绝不泄露至本地 ISP DNS**，也避免 DNS 污染；节点故障转移时远端 DNS 随选择器自动切换。
- **代理端口 DNS 劫持**：默认启用 `hijack_dns`，经代理端口发出的原始 DNS 请求由分流 DNS 引擎统一接管。
- **客户端推荐协议**：界面一键复制 SOCKS5 链接默认输出 `socks5h://`，确保域名发往 HS-PRX 侧解析而非在客户端本地提前泄露。
- **Fail-Closed 路由尾规则**：未绑定节点的端口与全局未匹配流量的兜底规则均为 `reject`，避免意外直连泄露。

### 6. 内核与规则独立自动更新

- **内核更新（Core）**：查询 `SagerNet/sing-box` 最新 Release，按当前 OS/Arch 下载官方压缩包，校验完整性并验证 `sing-box version` 可执行后原子替换，平滑重启内核。
- **规则更新（Rules）**：独立拉取官方 `geosite-cn.srs`、`geosite-private.srs`、`geoip-cn.srs`，写入临时文件并校验非空与 SHA-256 变化，仅在内容变化时原子替换并热重载内核。
- 两者拥有独立的开关（`core_auto_update` / `rules_auto_update`）、检查周期与更新状态记录。

---

<a id="english"></a>

## English

### 1. System Architecture

HS-PRX is a single-binary, zero-third-party-Go-dependency gateway where one core engine powers the native desktop tray app, embedded Web UI, CLI, and system daemon simultaneously:

- **Control Plane**: Atomic JSON config store (`~/.config/hs-prx/config.json`), local REST + SSE API (`127.0.0.1:23330`), health monitor, independent updaters, and tiered cross-platform alert dispatcher.
- **Data Plane**: Managed `sing-box` process compiled dynamically from HS-PRX config with per-endpoint `mixed`/`http`/`socks` inbounds, per-endpoint `selector` pools, AnyTLS outbounds, and local binary `.srs` rule-sets.

### 2. Multi-Endpoint Priority Queues

Each endpoint defines its own protocol (`mixed` / `http` / `socks5`), listen address (`127.0.0.1`, `0.0.0.0`, or custom IP), optional username/password authentication, and ordered list of AnyTLS `node_ids`. Each enabled endpoint maps to an isolated `ep-<id>` inbound and `pool-<id>` selector outbound.

### 3. Probing, Failover & Auto-Recovery State Machine

HS-PRX mounts an internal loopback probe inbound inside `sing-box` (bound strictly to `127.0.0.1` on an ephemeral port with a per-run random password). Each probe authenticates as `node-<id>`, which `sing-box` routes directly to that exact AnyTLS outbound via `auth_user` matching — testing the real TLS + AnyTLS + upstream HTTP path without affecting active user traffic.

- **Node states**: `unknown` → `healthy` (1 success on boot) / `degraded` (1 failure) / `down` (`consecutive_fails >= fail_threshold`, default 2) → `healthy` (`consecutive_ok >= recover_threshold`, default 2).
- **Failover**: When the active node becomes `down`, HS-PRX immediately selects the next non-down node via `PUT /proxies/pool-<id>` without restarting `sing-box` and dispatches a system notification.
- **All-Down Alert**: When all bound nodes on an endpoint are `down`, HS-PRX fires a critical modal alert popup once per outage (macOS `NSAlert` / `osascript`, Linux `GtkMessageDialog` / `zenity` / `notify-send -u critical`), plus Web UI banner, SSE event, log entry, and optional Webhook.
- **Auto-Recovery**: When a higher-priority node returns to `healthy`, HS-PRX automatically switches back and emits a recovery notification.

### 4. Three Routing Modes (Unmatched Always Proxied)

1. **`bypass_cn` (Default)**: Direct for custom whitelist, private/LAN networks, `geosite-cn`, and `geoip-cn`; force-proxy for custom blacklist; reject for custom block; unmatched → endpoint proxy pool.
2. **`whitelist`**: Direct only for custom whitelist and private/LAN networks (does not bypass Mainland China); reject for custom block; unmatched → endpoint proxy pool.
3. **`blacklist`**: Applies custom blacklist as forced proxy or block (`blacklist_action`), respects custom whitelist direct exceptions and private/LAN; unmatched → endpoint proxy pool.

### 5. DNS Leak Protection

- **Split Encrypted DNS**: `dns-direct` (`local`) resolves only outbound bootstrap hostnames, LAN/private domains, explicit whitelist domains, and `geosite-cn` (in `bypass_cn` mode). All other domains default to `dns-remote` (`https://1.1.1.1/dns-query` detoured through the active proxy selector), preventing ISP DNS leaks and poisoning while automatically following node failover.
- **DNS Hijacking & Client Hygiene**: Raw DNS packets arriving over proxy ports are intercepted via `action: hijack-dns`, and copied SOCKS5 URLs use `socks5h://` so clients do not leak hostnames locally.
- **Fail-Closed Default**: Endpoints with zero bound nodes and the global fallback route reject instead of failing open to direct.

### 6. Independent Core & Rules Auto-Updates

`sing-box` core updates and `.srs` rule-set updates run on separate toggles (`core_auto_update`, `rules_auto_update`), independent intervals, and atomic verified swaps.
