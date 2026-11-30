# 图文使用手册 / Illustrated User Guide

[中文](#中文) | [English](#english)

---

<a id="中文"></a>

## 中文

本手册结合真实界面截图，完整演示如何从零开始配置并使用 **HS-PRX**：接入 AnyTLS 节点、配置多端口与局域网认证、验证故障转移与强弹窗提醒、设置 v2rayN 分流路由、防范 DNS 泄露、开启内核与规则独立自动更新，以及接入各类客户端。

---

### 第一步：启动应用并初始化内核与规则

完成安装（参见 [安装指南](install.md)）后：

- **桌面端**：打开 **HS-PRX**，应用常驻顶部菜单栏 / 系统托盘并打开主控制窗口（关闭窗口不会退出代理，服务继续在后台运行）。
- **服务器 / 无头模式**：运行 `hs-prx serve` 后，浏览器访问 `http://127.0.0.1:23330`（或通过 SSH 端口转发访问）。

首次运行需下载底层 `sing-box` 内核与 `.srs` 路由规则集：

1. 点击顶部导航栏的 **系统** 标签页。
2. 在 **sing-box 内核** 与 **路由规则集** 两张卡片中分别点击 **立即更新**，并勾选各自的 **自动更新** 开关。
3. 若所在网络访问 GitHub 较慢，可先在右侧 **异常提醒与镜像** 卡片中填写 `GitHub 镜像前缀`（例如 `https://gh-proxy.com/`）并保存后再更新。

> 命令行等价操作：`hs-prx update core && hs-prx update rules`

---

### 第二步：导入与管理 AnyTLS 节点

点击顶部 **节点** 标签页，可集中管理所有 AnyTLS 上游节点，实时查看健康状态绿/黄/红点、地址、TLS SNI / uTLS 指纹与真实端到端延迟：

![AnyTLS 节点列表](images/02-nodes-list-zh.png)

#### 批量导入（推荐）

点击右上角 **导入链接 / 订阅** 打开导入弹窗：

![批量导入 AnyTLS 链接或订阅](images/03-import-modal-zh.png)

支持以下任意输入格式：
- **单条或多行 `anytls://` 链接**（支持 `?sni=...&fp=chrome&alpn=h2,http/1.1&insecure=1#节点名称`）
- **Base64 编码节点列表**
- **Clash / Mihomo YAML 节点片段**
- **在线订阅 URL（`https://...`）**

在底部 **导入后绑定到端口** 下拉框中直接选择 `Default (:23333)`，点击 **导入** 即可一步完成节点录入与端口绑定；随后点击 **全部检测** 立即验证所有节点真实连通性与延迟。

> 如需逐项手动微调参数（如空闲会话超时 `idle_session_check_interval`、自定义 uTLS 指纹等），点击 **+ 节点** 或行尾 **编辑** 即可。

---

### 第三步：配置代理端口、局域网共享与认证

点击顶部 **端口** 标签页，即可看到所有已配置的本地 / 局域网代理端口及其绑定的有序故障转移队列：

![代理端口与多节点故障转移队列](images/01-ports-overview-zh.png)

#### 端口卡片说明

- **默认端口 `127.0.0.1:23333`**：开箱即用的 `mixed`（HTTP + SOCKS5 混合）本机端口，无需额外配置。
- **自定义新增端口（如 `0.0.0.0:23334`）**：点击右上角 **+ 端口** 可添加任意数量的新端口，独立设置：
  - **协议**：`mixed`（HTTP + SOCKS5）、`http` 或 `socks5`
  - **监听地址**：`127.0.0.1`（仅本机）或 `0.0.0.0`（开放局域网给手机、平板、同网段设备使用）
  - **账号密码认证**：勾选「开启账号密码认证」并设置用户名与密码，开启后卡片显示绿色 `已认证` 标签（**强烈建议对所有 `0.0.0.0` 局域网端口开启认证**）
- **一键复制代理地址**：点击端口卡片右侧的 **HTTP** 或 **SOCKS5** 按钮，即可直接复制标准代理 URL（SOCKS5 默认复制为 `socks5h://`，确保域名在 HS-PRX 侧安全解析，避免本地 DNS 泄露）。

#### 多语言一键切换

点击右上角 **EN / 中文** 按钮，界面、菜单栏托盘与弹窗提醒即时在中英文间切换：

![HS-PRX 英文界面](images/07-ports-overview-en.png)

---

### 第四步：故障转移、自动恢复与异常弹窗

每个代理端口下方展示一条从左到右按优先级排序的节点链（例如 `#1 HK-01 → #2 JP-02 → #3 SG-03`），黑框高亮表示当前正在承载流量的活跃节点：

- **调整优先级**：点击节点卡片内的 `←` / `→` 按钮即可实时调整故障转移顺序；点击 `+ 绑定节点` 追加备用节点，点击 `×` 解绑。
- **手动临时指定**：点击队列中任意其他节点芯片即可立即热切到该节点。
- **故障转移机制**：
  1. **无缝切换**：当 `#1` 主节点连续失败达到故障阈值（默认 `2` 次），HS-PRX 通过 `sing-box` 选择器 API 毫秒级热切至 `#2` 可用节点，**代理端口不中断、无需重启内核**，同时发送系统通知。
  2. **自动恢复**：开启「高优先级节点恢复时自动切回」后，当 `#1` 连续探测成功达到恢复阈值（默认 `2` 次），自动切回 `#1` 并发送恢复通知。
  3. **全部节点故障强提醒**：当某个端口绑定的**全部节点**均不可用时，HS-PRX 立即：
     - 在桌面弹出**系统置顶强提醒弹窗**（macOS `NSAlert` / Linux `GtkMessageDialog`）；
     - 在界面顶部显示红色告警栏并标红对应端口卡片（同一故障周期仅弹窗一次，避免轰炸）；
     - 在无桌面服务器上自动写入结构化日志、SSE 事件流并推送至可选的 Webhook URL。

![故障转移热切与全节点故障红色告警](images/04-failover-alert-zh.png)

> 如上所示：`23333` 端口在 `#1 HK-01` 离线后无缝切换至 `#2 JP-02`（端口保持绿点可用）；而 `23334` 端口下两个绑定节点同时故障，顶部自动亮起红色告警条，点击 **立即检测** 可随时手动重测。

---

### 第五步：v2rayN 风格分流路由

点击顶部 **路由** 标签页，可一键在三种模式间切换并编辑自定义规则：

![v2rayN 风格路由规则页面](images/05-routing-rules-zh.png)

| 路由模式 | 直连流量 | 代理 / 拦截流量 | 未匹配流量（默认） |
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

修改后点击右上角 **保存**，配置经校验后原子写入并自动热重载生效。

---

### 第六步：系统维护、DNS 防泄露、自动更新与重启自启

点击顶部 **系统** 标签页，所有底层保障能力集中呈现在清晰卡片中：

![系统设置、独立自动更新、DNS 防泄露与开机自启](images/06-system-settings-zh.png)

1. **内核与规则独立自动更新**：
   - **sing-box 内核** 与 **路由规则集** 各自独立开关「自动更新」与更新周期（小时）。
   - 内核下载自动执行 **SHA-256 完整性校验** 及版本可执行检查后再原子替换；规则集先校验 `.srs` 文件头后再整批原子切换，绝不会因网络中断损坏现有配置。
2. **故障转移与健康检测**：可按线路质量调整探测间隔（默认 `15s`）、超时（`4000ms`）、故障/恢复阈值（默认均为 `2`）与探测 URL。
3. **异常提醒与镜像**：分别开关普通通知与全节点故障强弹窗，支持填入飞书/钉钉/企业微信/自定义 JSON **Webhook URL**，并提供 **测试通知** / **测试强弹窗** 按钮即时验证。
4. **DNS 防泄露**：
   - 远端加密 DNS 默认 `https://1.1.1.1/dns-query`，经每个端口自身活跃代理池转发；
   - 直连 DNS（默认 `local`）仅用于中国大陆域名、局域网与节点域名引导；
   - 建议保持勾选「劫持代理端口 DNS 请求」与「IP / GeoIP 规则前走加密分流解析」。
5. **系统重启自启服务**：
   - 点击 **安装后台自启**（`serve` 模式）或 **托盘自启**（`app --minimized` 模式），卡片右上角变为 **已就绪** 即表示系统重启后自动拉起。
6. **实时事件流**：底部按时间倒序记录每一次故障转移、主节点自动恢复、内核与规则更新事件。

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

- **Q：首次点击「启动」提示找不到 `sing-box`？**
  A：前往「系统」页点击 `sing-box 内核` 的 **立即更新**（或执行 `hs-prx update core`）自动下载官方内核。
- **Q：如何验证 DNS 没有泄露？**
  A：确保客户端使用 `http://` 或 **`socks5h://`**（注意末尾的 **`h`**，勿用 `socks5://`），通过代理访问 `https://browserleaks.com/dns` 或 `https://ipleak.net`，应仅看到代理节点出口侧的 Cloudflare / 远端 DoH DNS，而不会出现本地宽带运营商 DNS。
- **Q：局域网其他设备连不上 `0.0.0.0:23334`？**
  A：检查宿主机防火墙是否放行对应 TCP/UDP 端口（Linux `sudo ufw allow 23334/tcp` / `firewall-cmd --add-port=23334/tcp --permanent`；macOS 隐私与安全性 → 防火墙允许 HS-PRX 入站连接）。
- **Q：Linux 桌面关闭窗口后找不到图标？**
  A：在 GNOME/Wayland 默认未安装 AppIndicator 托盘扩展的环境中，HS-PRX 会自动检测托盘是否已挂载；若托盘未挂载，关闭窗口会正常退出而不会把窗口藏到不可达状态；也可以随时通过 `http://127.0.0.1:23330` 访问控制面板。
- **Q：如何查看运行日志与备份配置？**
  A：运行 `hs-prx daemon logs` 查看实时日志；配置文件位于 `~/.config/hs-prx/config.json`（权限 `0600`），仅备份该单个 JSON 文件即可迁移所有节点、端口、路由与告警设置。

---

<a id="english"></a>

## English

This illustrated guide walks through setting up and using **HS-PRX** end to end on macOS and Linux.

### 1. First Launch & Core/Rules Initialization

1. Launch **HS-PRX** from Applications (macOS), your Linux application menu, or `hs-prx serve` (`http://127.0.0.1:23330`).
2. Open the **System** tab and click **Update now** on both **sing-box Core** and **Rule Sets** (or run `hs-prx update core && hs-prx update rules`). Enable **Auto update** independently for each.

### 2. Import AnyTLS Nodes

Open the **Nodes** tab and click **Import URI / Sub**. Paste one or more `anytls://` links (or Base64, Clash YAML, or a subscription URL), select `Default (:23333)` under **Bind imported nodes to endpoint**, and click **Import**. Click **Probe All** to verify live end-to-end latency.

### 3. Manage Multi-Port Endpoints & LAN Auth

Open the **Ports** tab (`docs/images/07-ports-overview-en.png`):
- The default `127.0.0.1:23333` mixed endpoint serves both HTTP and SOCKS5 immediately.
- Click **+ Port** to create additional endpoints (e.g., `0.0.0.0:23334` for LAN devices) with optional username/password authentication.
- Click **HTTP** or **SOCKS5** on any card to copy ready-to-use proxy URLs (`socks5h://` is used by default to prevent local DNS leaks).

### 4. Ordered Failover, Auto-Recovery & Critical Alerts

Each endpoint card displays its priority chain (`#1 → #2 → #3`). Use `←`/`→` to reorder priority or click any node chip to switch manually:
- When `#1` fails `fail_threshold` consecutive probes (default `2`), HS-PRX hot-switches to `#2` without dropping active listeners and sends a desktop notification.
- When `#1` passes `recover_threshold` consecutive probes (default `2`), HS-PRX automatically switches back.
- When **all** bound nodes on an endpoint fail, HS-PRX fires a critical modal alert popup once per outage, highlights the endpoint in red (`docs/images/04-failover-alert-zh.png`), logs the event, and dispatches to any configured Webhook URL.

### 5. v2rayN-Style Routing

Open the **Routing** tab to switch between **Bypass CN (default)**, **Whitelist**, and **Blacklist** — unmatched traffic always uses the endpoint's proxy pool. Custom rules support `domain:`, `full:`, `keyword:`, `regexp:`, and IP/CIDR entries (one per line).

### 6. DNS Leak Protection & Reboot Auto-Start

Open the **System** tab to review encrypted remote DoH (`https://1.1.1.1/dns-query` routed via each endpoint's active proxy pool), direct DNS (`local` restricted to CN/LAN/bootstrap), DNS hijacking, and one-click **Install Daemon** / **Tray Login** reboot persistence.

### 7. Client Configuration (Leak-Free)

```bash
export http_proxy="http://127.0.0.1:23333"
export https_proxy="http://127.0.0.1:23333"
export ALL_PROXY="socks5h://127.0.0.1:23333"   # Use socks5h:// so hostnames resolve remotely
curl -x socks5h://127.0.0.1:23333 https://api.ipify.org
```
