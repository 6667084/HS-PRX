# 架构、故障转移与 DNS 防泄露设计

---

## 一、总体架构

HS-PRX 采用单二进制、零第三方 Go 依赖设计，由同一套核心引擎同时驱动原生桌面菜单栏应用、内嵌 Web 管理界面、命令行工具与系统守护服务：

```
┌────────────────────────────────────────────────────────────┐
│  原生桌面应用（macOS 菜单栏吸附 Popover / Linux GTK3 托盘）   │
│  内嵌管理界面（embed.FS） · 命令行（--json） · 智能体接口      │
└──────────────────────────┬─────────────────────────────────┘
                           │ 本地 REST / SSE（127.0.0.1:23330）
┌──────────────────────────▼─────────────────────────────────┐
│                     HS-PRX 核心引擎                         │
│  原子配置存储   │ 健康监测（真实延迟 + TCP Ping + 故障转移）  │
│  独立自动更新器 │ 分级告警分发（系统通知 / 强弹窗 / Webhook） │
└──────────────┬──────────────────────────┬──────────────────┘
               │ 编译配置 / 进程守护       │ Clash API 热切 + 内部探针通道
┌──────────────▼──────────────────────────▼──────────────────┐
│                内置代理内核（hs-prx-core）                  │
│  入站监听：23333（混合端口）/ 自定义多端口 / 内部认证探针入站 │
│  出口选择器：pool-<端口> → [node-1, node-2, node-3]         │
│  上游出站：AnyTLS 节点池 + direct                           │
│  分流路由：域名嗅探 → 自定义规则 → .srs 规则集 → 端口默认代理 │
└────────────────────────────────────────────────────────────┘
```

---

## 二、多端口与独立故障转移队列

每个代理端口（Endpoint）独立配置：
- **协议**：混合端口（`mixed`，同时支持 HTTP 与 SOCKS5）、仅 HTTP（`http`）或仅 SOCKS5（`socks5`）
- **监听地址**：`127.0.0.1`（仅本机）、`0.0.0.0`（局域网共享）或指定网卡 IP
- **可选认证**：独立用户名与密码
- **绑定的节点分组**：`group_id`（默认绑定内置「默认分组」`grp-default`，所有节点均归属某个分组；升级旧配置时原 `node_ids` 与未分组节点自动迁移到分组中）。每个分组支持两种路由策略：
  - `order`（默认）：按组内节点顺序自动故障转移，主节点恢复时自动切回；
  - `fastest`：按组内在线节点的真实代理延迟（`latency_ms`）实时自动优选最快节点（含 30ms 滞回防抖阈值，避免频繁来回抖动；手动锁定某节点时保持锁定直至该节点故障）。

编译器会为每个已启用端口生成独立的入站标签 `ep-<id>` 与出口选择器 `pool-<id>`，使不同端口互不干扰、独立故障转移。

---

## 三、真实延迟与 TCP Ping 并发探针及故障转移状态机

HS-PRX 每次探测节点时，会并发执行两项检测（零额外耗时叠加）：

1. **真实代理延迟（`latency_ms`）**：通过内核内部回环认证探针入站（仅监听 `127.0.0.1` 随机端口 + 运行时随机密码），使用 `auth_user = node-<id>` 将探针请求定向路由到对应 AnyTLS 节点，实际请求探测 URL（默认 `https://www.gstatic.com/generate_204`），测得完整 TLS + AnyTLS + 目标响应的端到端真实延迟。
2. **直连 TCP Ping（`tcp_ping_ms`）**：本机直接向节点的 `server:port` 发起 TCP 三次握手，测得纯网络往返延迟；即使代理核心暂未启动或节点密码错误，仍可独立反馈服务器端口是否可达。

> 故障转移健康决策严格以**真实代理延迟**探测结果为准，防止“TCP 端口通但代理认证失败或出网异常”导致的假健康误判。

### 节点状态转移与防误判防抖动

- 初始状态为 `unknown`：首次真实探测成功立即置为 `healthy`；连续失败达 `fail_threshold`（新装默认 `3`）置为 `down`。
- `healthy` → 首次真实探测失败时立即等待 250ms 后使用独立备用探测 URL（如 `cp.cloudflare.com/generate_204`）复验一次，过滤单次探测目标偶发波动；复验仍失败计为 `degraded`（保留历史延迟避免单次抖动清零），连续失败达 `fail_threshold` 置为 `down`。
- **被动真实流量保活保护**：统计采集器按当前内核代际（`coreGen`）记录各节点的真实非探针下载流量；当活跃节点正在稳定传输用户真实下载且统计未过期时，后台探测对其额外给予 `+2` 次失败宽限，避免大流量打满带宽时因探针偶发超时误踢活跃节点。
- **手动探测隔离**：用户在界面点击单测或全测仅更新展示指标，不累加生产故障转移计数。
- `down` → 滞回保护：必须连续成功达 `recover_threshold`（新装默认 `3`）才恢复为 `healthy`；后台高优先级自动切回受 `90s` 冷却期保护，「最快节点」策略需连续 2 轮胜出且受 `45s` 冷却期保护，彻底避免节点来回抖动切换。
- **分级后台巡检**：活跃节点按配置间隔探测，主备/恢复观察节点间隔 `>=20s`，其余已绑定节点 `>=60s`，未绑定节点 `>=120s`，后台 TCP Ping `>=60s`，显著降低探测开销；热切换通过 `interrupt_exist_connections: false` 保留已有长连接不断流。

### 端口切换、本机断网防误报与自动恢复

1. **本机网络与休眠唤醒防误报**：在记录全部节点失败或触发全节点故障强提醒前，监控器依次执行三层核验——① 本机网卡与内核默认路由快速零流量检测（以及 macOS 原生 `NWPathMonitor` 路径事件）；② `NSWorkspaceWillSleep/DidWake` 系统休眠/唤醒通知与挂钟/单调钟双时钟跳变检测（锚定上一轮探测结束后计时，避免慢探测误判系统唤醒）；③ 绕过任何代理（`Proxy: nil`）并发直连多源公网连通性核验（拒绝 Captive Portal 302 劫持）。若确认为本机未连 Wi-Fi、路由器断网或休眠恢复中，自动将 `host_network.online` 置为 `false`、暂停故障累计并抑制全部节点故障弹窗，恢复联网后自动重测恢复。
2. **毫秒级故障转移**：当前活跃节点进入 `down` 后，按队列顺序查找下一个可用节点（优先 `healthy`），通过内核 Clash API `PUT /proxies/pool-<id>` 实时热切，不重启内核、不中断端口既有连接，并发送**系统通知**；配置保存未改变拓扑（如修改告警/DNS）时不重置热切选路。
3. **全节点故障强提醒**：仅在本机公网可达且端口绑定的全部节点均处于 `down` 时，标记端口为 `all_down`（同一次故障周期仅弹窗一次，不刷屏），弹出**系统置顶强提醒对话框**（macOS `NSAlert` / `osascript`，Linux `GtkMessageDialog` / `zenity`），并同步推送界面红色告警栏、SSE 事件流、日志与可选 Webhook。
4. **高优先级自动恢复**：开启 `auto_recover`（默认开启）时，队列中更高优先级节点恢复为 `healthy` 并满足防抖动冷却期后自动切回，发送恢复通知。

---

## 四、IPv6 速拒与增强三模式智能分流（支持代理 / 直连兜底）

- **IPv6 快速拒绝（`ipv6_mode: "reject"`，默认开启）**：
  - 在路由 `sniff` 之前，对来自用户代理入站的公网 IPv6 字面量目标立即返回 `reject`（`method: "default", no_drop: true`，避免触发 sing-box 限频后降级为静默 `drop` 造成客户端长超时）；私有/局域网 IPv6 在开启 `bypass_private` 时仍允许直连；
  - 在 DNS 规则最前面仅针对代理入站将 `AAAA` 查询返回空 `NOERROR`（`action: "predefined", rcode: "NOERROR"`），消除客户端等待 IPv6 超时，同时保留默认 DNS 解析器使 IPv6-only 的 AnyTLS 上游服务器依然可以正常引导连接；
  - 直连出站 `direct` 绑定 `ipv4_only` 解析器，路由 `resolve` 同步使用 `ipv4_only`。
- **精细化 `.srs` 规则集（8 套官方 SagerNet 规则集，参考 `v2ray-rules-dat-enhanced` 优先级）**：
  - `bypass_cn` 模式自上而下顺序：自定义拦截 → 可选 UDP 443（QUIC）拦截 → 自定义黑名单 → 自定义白名单 → 可选广告拦截（`geosite-category-ads-all`，位于白名单之后以便用户放行误杀）→ `geosite-private` → `geosite-google`（强制代理，优先于 CN 规则避免 google.cn/gvt 等误直连）→ `geosite-cn` + `geosite-tld-cn` + `geosite-apple@cn`（直连）→ `geosite-geolocation-!cn`（直接走代理，跳过不必要的 DNS 预解析）→ 路由 `resolve` → IP 规则（`ip_is_private`、`geoip-cn`）→ 端口兜底出口（默认代理，可选本地直连）→ 全局兜底 `reject`。
- **未命中流量兜底策略（`routing.final_action`）与安全边界**：
  - 支持 `proxy`（默认，主流「未知流量走代理」）与 `direct`（兼容传统「默认直连 / 按需代理」习惯，例如配合黑名单模式实现仅黑名单走代理、其余全部直连，或配合绕过大陆实现仅已知海外域名走代理、其余直连）；
  - **Fail-Closed 边界不变**：未绑定节点的启用端口仍在所有直连规则前被立即 `reject`，全局最终规则仍为无条件 `reject`；在 `bypass_cn` + `final_action: "direct"` 下，若海外核心规则集（`geosite-google` 或 `geosite-geolocation-!cn`）缺失，编译器自动安全退回代理兜底（`FinalDirectFallback`）而不静默直连泄露。

| 模式 | 直连规则 | 代理 / 拦截规则 | 未匹配兜底出口（`final_action`） |
|---|---|---|---|
| `bypass_cn`（默认 · 绕过中国大陆） | 自定义白名单 + 局域网/私有地址 + `geosite-private` + `geosite-cn` + `geosite-tld-cn` + `geosite-apple@cn` + `geoip-cn` | 自定义拦截（拒绝）、可选广告/UDP 443 拦截、自定义黑名单、`geosite-google`、`geosite-geolocation-!cn`（强制代理） | 默认走代理 `pool-<ep>`；设为 `direct` 时走本机直连 |
| `whitelist`（白名单模式） | 仅自定义白名单 + 局域网/私有地址（不绕过中国大陆） | 自定义拦截（拒绝）、可选广告/UDP 443 拦截 | 默认走代理 `pool-<ep>`；设为 `direct` 时全局直连 |
| `blacklist`（黑名单模式） | 自定义白名单例外 + 局域网/私有地址 | 自定义拦截（拒绝）、可选广告/UDP 443 拦截；黑名单按 `blacklist_action` 执行代理或拦截 | 默认走代理 `pool-<ep>`；设为 `direct` 时按需精准代理 |

---

## 五、国内外分流 DNS、极速代理直通、缓存管理与自定义 Hosts

- **极速零额外 RTT 与三档国内外分流解析模式（`dns.split_mode`）**：
  - **`direct_proxy`（默认 · 极速直交）**：新装默认 `resolve_for_ip_rules: false`。已知中国大陆、私有与白名单域名走 `dns-direct`，其余海外与未收录域名不经本地 DNS 解析，直接随代理连接交由远端 AnyTLS 节点出口就近解析（0 额外本地 RTT，且零本地域名泄露）。老用户升级保持原配置不破坏，并在界面提供非破坏性一键提速入口。
  - **`cn_whitelist`（国内 IP 白名单加速）**：基于 `sing-box 1.14` `evaluate` + `match_response` + `geoip-cn`（`china_ip_list`）+ `race` + `speculative`，未收录域名由 `dns-direct` 与远端 DNS 并行竞速——命中中国大陆 IP 立即零代理等待返回，命中非大陆或被污染 IP 则无缝采用远端解析结果。
  - **`strict`（严防泄露复查）**：未收录域名优先由远端 DNS 解析，仅当应答落入 `geoip-cn` 时再交由 `dns-direct` 复查获取就近国内 CDN，绝不向国内解析器发送海外域名。
- **远端与直连双池 DNS 冗余、内核逐次容灾与预设目录**：
  - **远端 DNS 候选池（含 OpenDNS）**：远端 DNS 流量已位于加密的 AnyTLS 隧道之内，无需再叠加 TLS-over-TLS：新装默认内置 5 家代理直通 UDP 预设（`Cloudflare 1.1.1.1`、`Google 8.8.8.8`、`Quad9 9.9.9.9`、`AdGuard 94.140.14.14`、`OpenDNS 208.67.222.222`），同时提供 5 家纯 IP 加密 DoH 预设（含 OpenDNS `https://146.112.41.2/dns-query`）。
  - **直连 DNS 冗余候选池（`dns.direct_dns_list`）与逐次容灾**：新装默认内置国内与系统默认多候选（`local`、阿里 DoH/UDP、腾讯 DNSPod DoH/UDP），并支持本机直连并发测速与一键优选最快；旧配置升级时**不静默注入外部公共 DNS**，严格保留原有信任边界。当 `auto_failover` 开启且存在备选时，编译器同时生成 `dns-direct` + `dns-direct-backup`，基于 `sing-box 1.14` `evaluate + match_response` 实现单次查询 1.5s 超时/失败即时回退，并在直连出站规则前定向插入 `action: "resolve"` 使普通直连流量同样受益（零影响代理流量）；`geosite-private` 私有域名绝不回退至公网备用 DNS，防止内网主机名泄露；关闭 `auto_failover` 时完全禁用逐次容灾与后台切换。
  - **运行时兜底不覆盖用户配置**：后台监控周期巡检当前活跃的远端与直连 DNS；连续失败后仅在运行时临时切至最快可用备选并把失效主选移至运行时备用队尾，**不改写 `config.json` 中用户保存的偏好主选**，主选恢复后自动回切。`h3://` 因零依赖不伪装为 TCP `https://` 探测，诚实标注不支持直接测速且不误切走。
- **DNS 缓存管理（免重启清空 + 实时解析测试）**：
  - 默认启用 **RFC 8767 乐观缓存（8192 条）**；通过 `POST /api/dns/cache/flush` 调用内核 Clash API `POST /cache/dns/flush` 实时免重启清空内存缓存，通过 `POST /api/dns/query` 实测域名解析并保留最近手动查询记录（因上游 sing-box Clash API 不提供全量内存缓存条数与枚举接口，界面与接口如实标注限制而不直接读取运行中的 `cache.db`）。
- **手动解析（自定义 Hosts）双层生效**：
  - `dns.hosts` 支持精确域名映射到单个或多个 IPv4/IPv6，同时编译为内核最高优先级的 `dns-hosts`（`path: []`，避免加载宿主机 `/etc/hosts` 污染）与 `sniff` 前的 `route-options` `override_address` 规则：既在直连与代理（含 `resolve_for_ip_rules: false`）双路径同时生效，又保留原始域名用于路由匹配与 TLS SNI，且不影响客户端直连字面量 IP。
- **性能与平滑重载优化**：
  - **定向协议嗅探（Scoped Sniff）**：仅对端口 53 DNS 与字面量 IP 流量启用 `100ms` 定向嗅探，消除已带明文域名的代理首包嗅探等待。
  - **AnyTLS 热会话池**：为已绑定节点配置空闲会话保活（`30s` 检查 / `90s` 超时）并为活跃端口 Top 2 节点预热 `min_idle_session: 1`（全局上限 8），避免空闲后重握 TLS。
  - **指纹跳过与单次校验重载**：配置变更通过编译指纹比对跳过无实质内核差异的重载；确需重载时仅在停旧内核前执行 1 次 `sing-box check`，大幅缩短切换中断窗口。
  - **增量 SSE 与按需标签页渲染**：`/api/events` 将实时速率与保活拆为轻量 `traffic` / `heartbeat` 事件，避免频繁推送整包状态和全量重绘。
- **代理端口 DNS 劫持与兜底拒绝（Fail-Closed）**：支持 `hijack_dns`，界面复制 SOCKS5 默认输出 `socks5h://`，未绑定节点的端口与全局兜底路由均为 `reject`。

---

## 六、原生操作系统通知与强提醒架构

- **macOS（`UserNotifications.framework`）**：桌面应用启动时绑定 `UNUserNotificationCenterDelegate`，首次运行自动调用 `requestAuthorizationWithOptions:` 弹出 macOS 系统原生通知授权弹窗，并在**系统设置 → 通知**中注册 `HS-PRX`（`io.hsprx.desktop`）；前台显示横幅与声音，全节点故障推送 `UNNotificationInterruptionLevelTimeSensitive` 紧急通知并同步触发原生 `NSAlert` 置顶强弹窗。
- **Linux（Freedesktop 通知服务）**：调用 `notify-send -a HS-PRX -i hs-prx -h string:desktop-entry:hs-prx` 接入 GNOME / KDE 原生通知中心，全节点故障触发 `GtkMessageDialog` / `zenity` 置顶强弹窗。
- **无头服务器降级**：未检测到桌面会话时，自动回退为前端红色告警栏、SSE 事件流、结构化日志与可选 Webhook。

---

## 七、内置资源与代理通道独立自动更新

- **首次安装零前置下载**：所有官方安装包均内置对应架构的内核二进制（`hs-prx-core`）与 8 套 `.srs` 规则集；启动时优先在内置版本与用户已更新版本之间自动选择更高有效版本。
- **代理通道自动升级**：当任意 AnyTLS 节点探测上线后，更新器自动经内部认证代理通道检查更新（无代理且已内置资源时静默等待，不产生离线报错）；内核经官方 SHA-256 校验及版本可执行验证后原子替换，`.srs` 规则集校验二进制魔数后整批原子更新，两者各自拥有独立的自动更新开关与周期。

---

## 八、目录布局、内核文件与运行时文件

| 场景 | 配置目录 | 数据目录 | 内置内核 |
|---|---|---|---|
| macOS 桌面版 | `~/.config/hs-prx` | `~/Library/Application Support/hs-prx` | `HS-PRX.app/Contents/MacOS/hs-prx-core` |
| Linux 桌面 / 普通用户 | `~/.config/hs-prx` | `~/.local/share/hs-prx` | `/usr/lib/hs-prx/hs-prx-core`（系统包）或随安装目录 |
| Linux deb / rpm 系统服务（及系统目录已存在时 root 在终端运行） | `/etc/hs-prx` | `/var/lib/hs-prx` | `/usr/lib/hs-prx/hs-prx-core` |
| Docker 容器 | `/data/config`（命名卷 `/data`） | `/data/state`（同一命名卷） | 镜像内置 `/usr/lib/hs-prx/hs-prx-core`（官方 musl 静态版） |

- 可用环境变量 `HS_PRX_CONFIG_DIR` / `HS_PRX_DATA_DIR` 覆盖；systemd 系统单元显式设置这两个变量，因此**不再依赖 `HOME`**。Linux 上只要 `/etc/hs-prx` 已存在（deb / rpm 或 root 执行 `daemon install --system` 时创建），root 在终端直接运行 `hs-prx ...` 就会自动使用 `/etc/hs-prx` 与 `/var/lib/hs-prx`，与服务使用同一份配置；脚本安装的 root 沿用 `$HOME` 下的目录。
- **内核文件名为 `hs-prx-core`**：托管更新位于数据目录 `bin/hs-prx-core`，运行时生成 `runtime/core.json` 与 `core.pid`；内核进程的 `argv[0]` 固定为 `hs-prx-core`，进程列表里不再出现上游名称。旧文件名（`sing-box`）在升级后自动接管并改名。上游项目名称与 GPL 许可声明仍保留在 `THIRD_PARTY_NOTICES.txt`。
- 配置文件权限 `0600`，原子写入。
- 系统服务单元带加固：`NoNewPrivileges`、`ProtectSystem=strict`、`ProtectHome`、`PrivateTmp`、`ProtectKernel*`、`RestrictAddressFamilies` 等；可用 `hs-prx daemon unit --system` 查看，`--memory-max` 写入 `MemoryMax=`。1.10.x 的 `/root/.config/hs-prx`、`/root/.local/share/hs-prx` 由 postinst 或 `hs-prx daemon migrate` 迁移到系统目录。

---

## 九、认证与反向代理信任模型

- **三类调用方**：本机桌面客户端（隔离 Cookie）、本机命令行（读取 `0600` 配置里的令牌，以 `Authorization: Bearer` 调用）、外部浏览器（账号密码登录后的 `sid` 会话 Cookie）。
- **密码存储**：`api.web_password_hash`，PBKDF2-SHA256；老配置里的明文密码首次加载自动迁移；密码最短 8 位。1.11.0 之前的版本读不了哈希，降级前请备份配置。
- **监听与 Host 校验**：默认监听 `127.0.0.1`。只放行本机与已声明的对外域名（`api.public_hosts`），并要求对外域名使用 `https://`，其他主机名一律拒绝（防 DNS 重绑定），被拒时浏览器看到说明页与修复命令。
- **反向代理**：经反代到达的请求必须已设置账号密码并通过 HTTPS 登录；只有当对端是本机回环时才信任 `X-Forwarded-For` / `X-Forwarded-Proto`，登录限流据此按真实来源计；HTTPS 反代下会话 Cookie 带 `Secure`。界面依赖 SSE 长连接，反代需关闭缓冲（`proxy_buffering off`）、放宽超时（`proxy_read_timeout 3600s`）、使用 HTTP/1.1。站点层再加 Basic 认证兼容（`Authorization: Basic` 不影响会话登录）。
- **登录限流**：连续失败 5 次按来源锁定，1 分钟起、逐次翻倍、封顶 15 分钟；只按来源不按账号。
- **未登录最小暴露**：未登录访客只看到中性登录页，`/api/auth/info` 只返回 `{"auth_required":true,"authenticated":false}`；`GET /healthz` 免登录只返回 `ok`。
- **令牌**：只在服务器本地通过 `hs-prx web token` 管理；`POST /api/web/token/rotate` 不接受外部浏览器会话。

---

## 十、安装方式与升级路径

| 安装方式 | 单元 / 进程 | 应用升级 | 内核与规则更新 |
|---|---|---|---|
| macOS 应用 / tarball / 一键脚本 | LaunchDaemon / LaunchAgent / systemd（脚本沿用原单元） | Web「一键升级」或 `hs-prx update app`：SHA-256 校验、原地原子替换并自动重启（`app_update_mode=self`） | 数据目录，经代理通道自动更新 |
| Linux deb / rpm | 加固的系统级单元 | `sudo hs-prx update app`：下载对应 deb/rpm，按 `SHA256SUMS.txt` 校验后由 dpkg/rpm 安装，保持包数据库一致（`app_update_mode=package`，Web 只给提示） | `/var/lib/hs-prx` |
| Docker 容器 | 容器内运行 `hs-prx serve --daemon`，健康检查 `hs-prx healthcheck` | 更换镜像（`app_update_mode=container`，容器内自升级禁用） | 写入数据卷 `/data`；无 glibc 加载器时选用静态 musl 内核资产 |
| Windows 个人安装器（Per-User Inno Setup） | `HS-PRX-Desktop.exe` + `HKCU\...\Run`（免管理员） | 应用内一键升级或 `hs-prx update app`：Ed25519（配置公钥时）+ `SHA256SUMS.txt` 校验，交由安装目录外的外部更新协调器静默运行新版 `setup.exe` 并重启（`app_update_mode=installer`） | `%LOCALAPPDATA%\HS-PRX\data\bin\<版本>\`（按版本隔离 + 失败自动回滚） |
| Windows 便携版 / 无头压缩包（`.zip`） | `HS-PRX-Desktop.exe` / `hs-prx.exe`（禁止自动提权） | 校验 + 白名单解压后由外部更新协调器原子替换，失败按文件回滚（`app_update_mode=self`） | 同上（或 `hs-prx.portable` 同目录） |
| Windows 机器级安装器 / 系统服务（SCM） | `C:\Program Files\HS-PRX\hs-prx.exe --scope system serve --service-run`（默认 `NT SERVICE\HS-PRX`，TUN 模式用 `LocalSystem`） | 管理员终端执行 `hs-prx --scope system update app` 或运行新版 `machine-setup.exe`（`app_update_mode=package`） | `%ProgramData%\HS-PRX\data`（受保护 NTFS DACL） |

`GET /api/updates` 的 `app_update_mode` 与 `app_update_hint` 字段告知前端当前应显示哪种升级入口与提示文案。

---

## 十一、Windows 安全隔离与流量接管模型

- **双入口与零黑框**：`cmd/hs-prx` 编译为控制台/服务二进制 `hs-prx.exe`（`CGO_ENABLED=0`），`cmd/hs-prx-desktop` 编译为 GUI 子系统 `HS-PRX-Desktop.exe`（`CGO_ENABLED=1 -tags desktop -ldflags="-H=windowsgui"`，内置微软 BSD-3 `WebView2.h` 并严格从同目录加载 `WebView2Loader.dll`）。
- **强制本地认证与精确同源注入**：Windows 上 `requireLocalAuth` 与 `disableDesktopCookie` 默认开启，彻底关闭回环匿名放行、禁用 `?dk=` 与桌面 Cookie；WebView2 仅对精确匹配 `http://127.0.0.1:<当前端口>` 的请求注入 `X-HS-PRX-Desktop-Key` 请求头。
- **跨权限命名管道与防提权边界**：
  - 系统服务托管 `\\.\pipe\hs-prx-system-svc`（`FILE_FLAG_FIRST_PIPE_INSTANCE` + `PIPE_REJECT_REMOTE_CLIENTS` + 受保护 SDDL），仅对已认证的管理员/SYSTEM 客户端返回 `desktop_key`，普通交互用户仅获知发现信息；桌面客户端使用 `SECURITY_IDENTIFICATION` 并校验管道内核对象所有者 SID 防本地管道抢占；
  - 严禁对普通用户可写目录中的可执行文件注册系统服务或发起 UAC 提权（`fileutil.IsDirWritableByNonAdmins` 检查 NTFS DACL）。
- **子进程隔离与流量接管**：`hs-prx-core.exe` 创建时通过 `PROC_THREAD_ATTRIBUTE_JOB_LIST` 原子绑定 `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` 作业对象与句柄白名单，防止孤儿进程；WinINet 系统代理在接管前完整备份原注册表项且崩溃/停核时自动恢复；Wintun TUN 基于 sing-box 内置 Wintun 与动态 WFP 会话，异常退出内核自动回收网卡与防火墙规则。
