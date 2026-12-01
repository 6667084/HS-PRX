# 图文使用手册 / Illustrated User Guide

[中文](#中文) | [English](#english)

---

<a id="中文"></a>

## 中文

本手册结合真实界面截图，完整演示如何从零开始配置并使用 **HS-PRX**：体验参考 **Magpie** 设计的极简浅色 / 深色界面，接入 AnyTLS 节点，配置多端口与局域网认证，使用实时拓扑流图掌控故障转移与强弹窗提醒，配置智能分流路由（借鉴 v2rayN 实用路由思路并取长补短），防范 DNS 泄露，开启内核与规则独立自动更新，以及接入各类客户端。

---

### 第一步：启动应用（内置内核与规则开箱即用）

完成安装（参见 [安装指南](install.md)，**Apple Silicon M 系列 Mac 请直接安装 `arm64.dmg` 获得最高效率**）后：

- **桌面端**：打开 **HS-PRX**，应用常驻顶部菜单栏 / 系统托盘并打开主控制窗口（关闭窗口不会退出代理，服务继续在后台运行）。右上角支持一键切换 **浅色 / 深色模式**、**中文 / English** 与内核总开关。
- **服务器 / 无头模式**：运行 `hs-prx serve` 后，浏览器访问 `http://127.0.0.1:23330`（或通过 SSH 端口转发访问）。

官方安装包已内置对应架构的 **`sing-box` 内核** 与 **3 套默认 `.srs` 路由规则集**（`geosite-cn.srs`、`geoip-cn.srs`、`geosite-private.srs`），且默认同时开启两者的 **自动更新** 开关：

1. 首次启动即可直接运行，无需先连接 GitHub 下载内核。
2. 当你按第二步导入 AnyTLS 节点并连通上线后，HS-PRX 会**自动通过已连通的代理通道**静默检查并在有新版时原子升级 `sing-box` 内核与规则集，后续按周期自动保持最新。
3. 你也可以随时前往 **设置** 标签页手动点击 **立即更新**，或在 **异常提醒与镜像** 中配置 `GitHub 镜像前缀`（如 `https://gh-proxy.com/`）。

> 命令行等价操作：`hs-prx update core && hs-prx update rules`（仅源码裸编译且未内置内核时需要手动运行）

---

### 第二步：导入与管理 AnyTLS 节点

点击顶部 **节点** 标签页，所有 AnyTLS 上游节点以 Magpie 风格分组列表呈现，直观展示健康圆点、实时延迟、TLS SNI / uTLS 指纹以及每个节点当前所绑定的代理端口（如 `:23333`、`:23334`）：

![AnyTLS 节点列表](images/02-nodes-list-zh.png)

#### 批量导入（推荐）

点击右上角（或列表底部）的 **导入链接 / 订阅** 打开毛玻璃弹窗：

![批量导入 AnyTLS 链接或订阅](images/03-import-modal-zh.png)

支持以下任意输入格式：
- **单条或多行 `anytls://` 链接**（支持 `?sni=...&fp=chrome&alpn=h2,http/1.1&insecure=1#节点名称`）
- **Base64 编码节点列表**
- **Clash / Mihomo YAML 节点片段**
- **在线订阅 URL（`https://...`）**

在底部 **导入后绑定到端口** 下拉框中直接选择 `Default (:23333)`，点击 **导入** 即可一步完成节点录入与端口绑定；随后点击 **全部检测**（或顶栏刷新图标 `↻`）立即验证所有节点真实连通性与延迟。

> 如需逐项手动微调参数（如空闲会话超时、自定义 uTLS 指纹等），点击节点行或 **+ 添加节点** 即可。

---

### 第三步：实时故障转移拓扑、多端口共享与认证

点击顶部 **端口** 标签页，上半屏为参考 Magpie 设计的 **实时故障转移拓扑流图**，下半屏为分组端口列表，支持浅色与深色模式无缝自适应：

![代理端口与实时故障转移拓扑（浅色模式）](images/01-ports-overview-zh.png)

![代理端口与实时故障转移拓扑（深色模式）](images/08-ports-dark-zh.png)

#### 端口列表与一键开关

- **默认端口 `127.0.0.1:23333`**：开箱即用的 `mixed`（HTTP + SOCKS5 混合）本机端口，无需额外配置。
- **自定义新增端口（如 `0.0.0.0:23334`）**：点击 **+ 添加端口** 可添加任意数量的新端口，独立设置：
  - **协议**：`mixed`（HTTP + SOCKS5）、`http` 或 `socks5`
  - **监听地址**：`127.0.0.1`（仅本机）或 `0.0.0.0`（开放局域网给手机、平板、同网段设备使用）
  - **账号密码认证**：打开「开启账号密码认证」并设置用户名与密码，开启后行内显示绿色 `已认证` 标签（**强烈建议对所有 `0.0.0.0` 局域网端口开启认证**）
- **行尾单色开关**：可直接启用或暂停任意端口，点击左侧端口名即可切换上方拓扑图聚焦该端口。
- **一键复制代理地址**：点击端口行右侧的 **HTTP** 或 **SOCKS5** 按钮，直接复制标准代理 URL（SOCKS5 默认复制为 `socks5h://`，确保域名在 HS-PRX 侧安全解析，避免本地 DNS 泄露）。

#### 多语言一键切换

点击右上角 **EN / 中文** 按钮，界面、菜单栏托盘与弹窗提醒即时在中英文间切换：

![HS-PRX 英文界面](images/07-ports-overview-en.png)

---

### 第四步：故障转移、自动恢复与异常弹窗

在 **实时故障转移** 拓扑卡片中，左侧列出所有代理端口，中间为 **HS-PRX** 按序转移网关，右侧从上到下展示当前聚焦端口的优先级节点栈（`#1 → #2 → #3`）：

- **视觉一眼辨态**：
  - **实线黑框 + 绿色虚线连线**：当前正在承载流量的活跃节点（例如 `当前出口 · 28 ms`）；
  - **细实线框 + 浅灰连线**：健康在线的备用节点（例如 `备用 · 54 ms`）；
  - **红虚线框 + 红色虚线连线**：探测异常的故障节点（例如 `故障 · timeout`）。
- **直观交互**：点击任意节点行即可立即热切到该节点；悬停可点 `↑` / `↓` 调整优先级或 `×` 解绑，底部 `+ 绑定备用节点` 可随时追加节点。
- **故障转移与强提醒机制**：
  1. **无缝切换**：当 `#1` 主节点连续失败达到故障阈值（默认 `2` 次），HS-PRX 通过 `sing-box` 选择器 API 毫秒级热切至 `#2` 可用节点，**代理端口不中断、无需重启内核**，同时发送系统通知。
  2. **自动恢复**：开启「高优先级节点恢复时自动切回」后，当 `#1` 连续探测成功达到恢复阈值（默认 `2` 次），自动切回 `#1` 并发送恢复通知。
  3. **全部节点故障强提醒**：当某个端口绑定的**全部节点**均不可用时，HS-PRX 立即：
     - 在桌面弹出**系统置顶强提醒弹窗**（macOS `NSAlert` / Linux `GtkMessageDialog`）；
     - 在界面顶部显示红色告警栏并在拓扑图中标红全部故障节点（同一故障周期仅弹窗一次，避免轰炸）；
     - 在无桌面服务器上自动写入结构化日志、SSE 事件流并推送至可选的 Webhook URL。

![实时故障转移热切与全节点故障红色告警](images/04-failover-alert-zh.png)

> 如上所示：当 `23334` 端口下全部绑定节点同时离线时，顶部自动亮起红色告警条，拓扑图与底栏 KPI 实时反映故障端口数，点击 **立即检测** 可随时手动重测。

---

### 第五步：智能分流路由（借鉴 v2rayN 路由思路，极简重构）

HS-PRX 并非传统 v2rayN 界面风格，而是取其高效的分流路由思路并取长补短：在极简的 **分流** 标签页中一键切换三种模式，摒弃冗杂规则面板，且**所有模式下未匹配流量均默认走代理**，避免新站或海外服务漏代理：

![智能分流路由页面](images/05-routing-rules-zh.png)

| 分流模式 | 直连流量 | 代理 / 拦截流量 | 未匹配流量（默认） |
|---|---|---|---|
| **绕过中国大陆（默认）** | 局域网/私有地址 + 自定义白名单 + `geosite-cn` + `geoip-cn` | 自定义拦截（`reject`）+ 自定义黑名单（强制走代理） | **走当前端口代理** |
| **白名单模式** | 仅局域网/私有地址 + 自定义白名单（不绕过中国大陆） | 自定义拦截（`reject`） | **走当前端口代理** |
| **黑名单模式** | 局域网/私有地址 + 自定义白名单例外 | 自定义拦截（`reject`）；黑名单按「黑名单动作」走强制代理或拦截 | **走当前端口代理** |

#### 支持的规则语法（每行一条，`#` 开头为注释）

| 前缀 / 格式 | 含义 | 示例 |
|---|---|---|
| `domain:`（或省略前缀） | 域名及其全部子域名后缀匹配 | `domain:openai.com`、`github.com` |
| `full:` | 精确完整域名匹配 | `full:nas.local` |
| `keyword:` | 域名关键字匹配 | `keyword:anthropic` |
| `regexp:` | 正则表达式匹配域名 | `regexp:^cdn[0-9]+\.example\.com$` |
| IP / CIDR | 精确 IP 或网段匹配 | `10.0.0.0/8`、`1.1.1.1` |

每栏右上角实时显示有效规则条数；修改后点击右上角 **保存**，配置经校验后原子写入并自动热重载生效。

---

### 第六步：系统设置、DNS 防泄露、自动更新与重启自启

点击顶部 **设置** 标签页，所有底层保障能力以分组卡片与单色开关清晰呈现：

![系统设置、独立自动更新、DNS 防泄露与开机自启](images/06-system-settings-zh.png)

1. **内核与规则独立自动更新**：
   - **sing-box 内核** 与 **路由规则集** 各自拥有独立的「自动更新」开关与更新周期（小时）。
   - 内核下载自动执行 **SHA-256 完整性校验** 及版本可执行检查后再原子替换；规则集先校验 `.srs` 文件头后再整批原子切换，绝不会因网络中断损坏现有配置。
2. **故障转移与健康检测**：可按线路质量调整探测间隔（默认 `15s`）、超时（`4000ms`）、故障/恢复阈值（默认均为 `2`）与探测 URL。
3. **异常提醒与镜像**：分别开关普通通知与全节点故障强弹窗，支持填入飞书/钉钉/企业微信/自定义 JSON **Webhook URL**，并提供 **测试通知** / **测试强弹窗** 按钮即时验证。
4. **DNS 防泄露**：
   - 远端加密 DNS 默认 `https://1.1.1.1/dns-query`，经每个端口自身活跃代理池转发；
   - 直连 DNS（默认 `local`）仅用于中国大陆域名、局域网与节点域名引导；
   - 建议保持开启「劫持代理端口 DNS 请求」与「IP / GeoIP 规则前走加密分流解析」。
5. **系统重启自启服务**：
   - 点击 **后台自启**（`serve` 模式）或 **托盘自启**（`app --minimized` 模式），卡片右上角变为绿色 **已就绪** 即表示系统重启后自动拉起。
6. **事件流**：底部按时间倒序记录每一次故障转移、主节点自动恢复、内核与规则更新事件。

---

### 第七步：常用客户端接入方式

以默认端口 `127.0.0.1:23333` 为例（如使用局域网认证端口，将地址替换为 `http://user:pass@<主机IP>:23334` 或 `socks5h://user:pass@<主机IP>:23334`）：

#### 1. macOS 系统代理
打开 **系统设置 → 网络 → 当前网络 → 详细信息 → 代理**：
- 勾选 **网页代理（HTTP）**：服务器 `127.0.0.1`，端口 `23333`
- 勾选 **安全网页代理（HTTPS）**：服务器 `127.0.0.1`，端口 `23333`
- 勾选 **SOCKS 代理**：服务器 `127.0.0.1`，端口 `23333`

#### 2. 终端（zsh / bash）
```bash
export http_proxy="http://127.0.0.1:23333"
export https_proxy="http://127.0.0.1:23333"
export ALL_PROXY="socks5h://127.0.0.1:23333"
export NO_PROXY="localhost,127.0.0.1,::1,192.168.0.0/16,10.0.0.0/8"
```

#### 3. 浏览器（Chrome / Edge / Firefox）
- **Firefox**：设置 → 网络设置 → 手动配置代理 → SOCKS 主机 `127.0.0.1`，端口 `23333`，勾选 **使用 SOCKS v5 时代理 DNS**（防止浏览器本地 DNS 泄露）。
- **Chrome / Edge（SwitchyOmega / ZeroOmega）**：新建情景模式，协议选 `SOCKS5` 或 `HTTP`，服务器 `127.0.0.1`，端口 `23333`。

#### 4. Git / curl / 局域网其他设备
```bash
# curl 验证出口 IP 与国内直连分流
curl -x socks5h://127.0.0.1:23333 https://api.ipify.org
curl -x http://127.0.0.1:23333 https://myip.ipip.net

# Git 仅对 GitHub 走代理
git config --global http.https://github.com.proxy socks5h://127.0.0.1:23333
```

---

### 第八步：常见问题与排错（FAQ）

- **Q：Apple Silicon（M1 / M2 / M3 / M4）Mac 应该选哪个安装包？**
  A：直接选择 **`HS-PRX-<版本>-macos-arm64.dmg`**。它只包含纯原生 `arm64` 代码，体积约为通用版的一半，零 Rosetta 2、运行效率最高。
- **Q：从源码自己 `go build` 运行提示找不到 `sing-box`？**
  A：官方 Release 安装包均已内置 `sing-box` 内核与 `.srs` 规则开箱即用；如果直接从源码编译裸二进制，前往「设置」页点击 `sing-box 内核` 的 **立即更新**（或执行 `hs-prx update core`）即可自动下载。
- **Q：如何验证 DNS 没有泄露？**
  A：确保客户端使用 `http://` 或 **`socks5h://`**（注意末尾的 **`h`**，勿用 `socks5://`），通过代理访问 `https://browserleaks.com/dns` 或 `https://ipleak.net`，应仅看到代理节点出口侧的 Cloudflare / 远端 DoH DNS，而不会出现本地宽带运营商 DNS。
- **Q：局域网其他设备连不上 `0.0.0.0:23334`？**
  A：检查宿主机防火墙是否放行对应 TCP/UDP 端口（Linux `sudo ufw allow 23334/tcp` / `firewall-cmd --add-port=23334/tcp --permanent`；macOS 隐私与安全性 → 防火墙允许 HS-PRX 入站连接）。
- **Q：Linux 桌面关闭窗口后找不到图标？**
  A：在 GNOME/Wayland 默认未安装 AppIndicator 托盘扩展的环境中，HS-PRX 会自动检测托盘是否已挂载；若托盘未挂载，关闭窗口会正常退出而不会把窗口藏到不可达状态；也可以随时通过 `http://127.0.0.1:23330` 访问控制面板。
- **Q：如何查看运行日志与备份配置？**
  A：运行 `hs-prx daemon logs` 查看实时日志；配置文件位于 `~/.config/hs-prx/config.json`（权限 `0600`），仅备份该单个 JSON 文件即可迁移所有节点、端口、分流与告警设置。

---

<a id="english"></a>

## English

This illustrated guide walks through setting up and using **HS-PRX** end to end on macOS and Linux — featuring a **Magpie-inspired Light & Dark UI** and pragmatic **smart 3-mode routing** (drawing selectively from v2rayN's routing model while keeping the UI clean and leak-free).

### 1. First Launch (Out-of-the-Box Core & Rules)

1. Install **HS-PRX** (on Apple Silicon M1–M4+ Macs, install **`HS-PRX-<ver>-macos-arm64.dmg`** for pure native `arm64` efficiency) and launch from Applications, your Linux app menu, or `hs-prx serve` (`http://127.0.0.1:23330`).
2. Official installers already bundle the matching-arch `sing-box` core and 3 `.srs` rule-sets (`geosite-cn`, `geoip-cn`, `geosite-private`) with **Auto update** enabled for both. Once you import an AnyTLS node and it comes online, HS-PRX automatically checks and upgrades both core and rules through the active proxy. You can also trigger manual updates anytime under **Settings** (or run `hs-prx update core && hs-prx update rules`).

### 2. Import AnyTLS Nodes

Open the **Nodes** tab and click **Import URI / Sub**. Paste one or more `anytls://` links (or Base64, Clash YAML, or a subscription URL), select `Default (:23333)` under **Bind imported nodes to endpoint**, and click **Import**. Click **Probe all** (or `↻` in the top bar) to verify live end-to-end latency.

### 3. Live Failover Topology, Multi-Port Endpoints & Auth

Open the **Ports** tab (`docs/images/07-ports-overview-en.png`):
- The top **Live Failover** topology connects every endpoint on the left through the **HS-PRX** hub to its ordered AnyTLS failover stack on the right (solid dark border = active serving node, hairline border = standby, dashed red border = down). Click any endpoint to inspect its queue, or click any node row to hot-switch immediately.
- The inset grouped **Proxy Endpoints** list below includes the default `127.0.0.1:23333` mixed port, one-click `HTTP` / `SOCKS5` (`socks5h://`) copy buttons, and monochrome enable switches. Click **+ Add endpoint** to expose LAN ports (`0.0.0.0:23334`) with username/password authentication.

### 4. Ordered Failover, Auto-Recovery & Critical Alerts

- When `#1` fails `fail_threshold` consecutive probes (default `2`), HS-PRX hot-switches to `#2` without dropping active listeners and sends a desktop notification.
- When `#1` passes `recover_threshold` consecutive probes (default `2`), HS-PRX automatically switches back.
- When **all** bound nodes on an endpoint fail, HS-PRX fires a critical modal alert popup once per outage, highlights the endpoint and failing nodes in red (`docs/images/04-failover-alert-zh.png`), logs the event, and dispatches to any configured Webhook URL.

### 5. Smart 3-Mode Routing

Open the **Routing** tab to switch between **Bypass CN (default)**, **Whitelist**, and **Blacklist** — unmatched traffic always uses the endpoint's proxy pool. Custom rules support `domain:`, `full:`, `keyword:`, `regexp:`, and IP/CIDR entries (one per line) with live rule counts.

### 6. DNS Leak Protection & Reboot Auto-Start

Open the **Settings** tab to review encrypted remote DoH (`https://1.1.1.1/dns-query` routed via each endpoint's active proxy pool), direct DNS (`local` restricted to CN/LAN/bootstrap), DNS hijacking, and one-click **Daemon** / **Tray Login** reboot persistence.

### 7. Client Configuration (Leak-Free)

```bash
export http_proxy="http://127.0.0.1:23333"
export https_proxy="http://127.0.0.1:23333"
export ALL_PROXY="socks5h://127.0.0.1:23333"   # Use socks5h:// so hostnames resolve remotely
curl -x socks5h://127.0.0.1:23333 https://api.ipify.org
```
