# 服务器部署指南

本文面向在 Linux 服务器（云主机、软路由、NAS、树莓派）或常开的 Mac 上运行 HS-PRX 的用户，覆盖三种部署方式、Web 管理界面的安全访问（SSH 隧道与 HTTPS 反向代理）、容器代理端口、自检、备份迁移以及从 1.10.x 升级的注意事项。

> 文中所有域名、用户名、密码、节点链接均为占位值（`prx.example.com`、`<你的域名>`、`<用户>`、`<密码>`、`anytls://<节点链接>`），请替换为你自己的值，不要把真实凭据写进脚本或提交到仓库。

---

## 一、三种装法怎么选

| | **deb / rpm 系统包** | **一键脚本 `scripts/install.sh`** | **Docker 容器** |
|---|---|---|---|
| 适用场景 | Debian / Ubuntu / RHEL 系长期运行的服务器，希望由 `apt` / `dnf` 统一管理 | 发行版不便装包、Alpine / Arch 等、想要最快上手、macOS 命令行安装 | 已用 Docker 管理服务、希望隔离与最小权限、需要快速迁移 / 回滚 |
| 安装包 | `hs-prx_<版本>_<amd64\|arm64>.deb`、`hs-prx-<版本>-1.<x86_64\|aarch64>.rpm` | 脚本自动下载对应架构压缩包并校验 `SHA256SUMS.txt` | `ghcr.io/6667084/hs-prx:<版本>`（scratch 镜像，非 root 用户 65532，只读根文件系统） |
| 配置目录 | `/etc/hs-prx`（权限 0700，`config.json` 为 0600） | root 安装（默认）使用 `/etc/hs-prx`（先自动迁移旧的 `/root` 目录）；以 `--user <非 root 用户>` 安装则为该用户的 `~/.config/hs-prx`；macOS 为 `~/.config/hs-prx` | 命名卷 `/data`（配置在 `/data/config`） |
| 数据目录 | `/var/lib/hs-prx` | root 安装为 `/var/lib/hs-prx`；`--user` 非 root 为 `~/.local/share/hs-prx`；macOS 为 `~/Library/Application Support/hs-prx` | 同一命名卷（`/data/state`） |
| 开机自启 | `sudo systemctl enable --now hs-prx`（装包后即可用，单元带安全加固） | 脚本自动注册 systemd 服务 | `restart: unless-stopped` |
| 升级方式 | 终端执行 `sudo hs-prx update app`（下载 deb/rpm、校验 SHA-256、由 dpkg/rpm 安装） | Web「一键升级」或 `hs-prx update app`（就地替换并重启） | 换镜像：`docker compose pull && docker compose up -d`（容器内应用自升级已禁用；内核与规则集更新写入数据卷） |
| 回滚 | 安装旧版本包（见第九节关于降级与配置兼容的说明） | 重新运行脚本安装旧版本 | 指回旧镜像标签 |

选择建议：

- **Linux 服务器首选 deb/rpm**：开箱即用、与系统包管理一致、systemd 加固单元默认开启。
- **已有 Docker 体系 / 想隔离**：选容器，Linux 服务器默认用 host 网络（`compose.yml`）。
- **macOS 常开机器**：桌面版见 [桌面应用说明](desktop.md)；Docker Desktop / OrbStack 请使用 `compose.bridge.yml`。
- **没有合适包 / 临时试用**：一键脚本。

---

## 二、安装步骤

### 方式 A：deb / rpm 系统包

先在 [GitHub Releases](https://github.com/6667084/HS-PRX/releases/latest) 下载对应架构的安装包与 `SHA256SUMS.txt`，校验后安装：

```bash
sha256sum -c --ignore-missing SHA256SUMS.txt

# Debian / Ubuntu
sudo apt install ./hs-prx_1.14.0_amd64.deb        # ARM64 换成 arm64.deb

# Fedora / RHEL / Rocky / Alma
sudo dnf install ./hs-prx-1.14.0-1.x86_64.rpm     # ARM64 换成 aarch64.rpm

# 启动并设置开机自启
sudo systemctl enable --now hs-prx
sudo hs-prx doctor
```

要点：

- 系统级服务固定使用 `/etc/hs-prx`（配置）与 `/var/lib/hs-prx`（数据），单元里显式设置了 `HS_PRX_CONFIG_DIR` 与 `HS_PRX_DATA_DIR`，不再依赖 `HOME`。
- 用 root 在终端直接运行 `hs-prx ...` 会自动使用同一份配置，无需额外环境变量。
- 内置内核文件为 `/usr/lib/hs-prx/hs-prx-core`，随包自带，无需先联网下载。
- 单元带有安全加固（`NoNewPrivileges`、`ProtectSystem=strict`、`ProtectHome`、`PrivateTmp`、`ProtectKernel*`、`RestrictAddressFamilies` 等），可用 `hs-prx daemon unit --system` 查看完整单元。
- 限制内存：`sudo hs-prx daemon install --system --memory-max 512M`，或 `sudo systemctl edit hs-prx` 写入 drop-in：

  ```ini
  [Service]
  MemoryMax=512M
  ```

- 由于加固，Web 界面里的「安装 / 卸载开机自启」会提示改在终端执行 systemctl；Web「一键升级」也会提示在终端执行 `sudo hs-prx update app`。

导入节点（节点链接为占位示例）：

```bash
sudo hs-prx node import "anytls://<节点链接>" --bind ep-default
sudo hs-prx node probe
curl -x http://127.0.0.1:23333 https://api.ipify.org
```

### 方式 B：一键脚本

```bash
curl -fsSL https://raw.githubusercontent.com/6667084/HS-PRX/main/scripts/install.sh | sh
```

脚本自动识别发行版并补齐依赖、下载并校验安装包、注册 systemd 服务，结束时自动运行 `hs-prx doctor`。脚本安装的单元与升级方式（就地自升级）保持原样。

安装脚本 1.11.0 的 Web 与防火墙相关参数：

| 参数 | 说明 |
|---|---|
| `--with-web` / `--no-web` | 开启 / 不开启 Web 管理界面（仅命令行时用 `--no-web`） |
| `--web-listen <地址>` | Web 管理监听地址，默认仅本机 `127.0.0.1`；对外监听（如 `0.0.0.0`）是明文 HTTP，会给出风险提示 |
| `--web-port <端口>` | 不填或填 `0`：仅本机监听时沿用当前端口（新装为 23330），对外监听时随机分配 |
| `--web-domain <域名>` | 声明经 HTTPS 反向代理访问的域名，安装结束时输出 Nginx / Caddy 片段；检测到 1Panel 时附面板操作说明 |
| `--web-user <账号>` | 登录账号；交互时可输入（回车随机），非交互时随机生成 |
| `--web-pass-file <路径>` | 从文件第一行读取密码（推荐）；也可用环境变量 `HS_PRX_WEB_PASS`（脚本读取后立即 unset，但仍会短暂存在于安装进程的初始环境里） |
| `--web-pass <密码>` | 兼容旧用法，**不推荐**：密码会留在 shell 历史与进程列表中 |
| `--open-firewall` | Web 对外监听时才自动在 ufw / firewalld 放行端口；检测到 1Panel 时即使指定也只提示，请在面板防火墙放行 |
| `--no-firewall` | 不改防火墙，只打印放行命令（非交互安装的默认行为） |
| `--non-interactive` | 不询问任何问题（也可设 `HS_PRX_NONINTERACTIVE=1`） |
| `--no-service`、`--mirror <URL>`、`--headless` | 只装文件不注册服务 / 指定 GitHub 镜像前缀 / 强制按无头模式安装 |

交互模式下，密码输入不回显且需确认，防火墙操作会先询问；非交互模式下随机账号、密码只在结尾汇总显示一次。脚本**不再静默修改防火墙**，结束时自动运行 `hs-prx doctor`（失败不影响安装）。安装脚本需与 1.11.0 或更新的版本一起使用；完整参数以 `sh install.sh --help` 为准。

### 方式 C：Docker 容器

官方镜像 `ghcr.io/6667084/hs-prx:1.14.0`（公开可拉）：

- scratch 基础镜像，约 35 MB（压缩），常驻内存约 20 MB；内含 `/usr/bin/hs-prx`、`/usr/lib/hs-prx/hs-prx-core`（官方 musl 静态版内核）、规则集、CA 证书，以及 `/usr/share/doc/hs-prx/` 下的 LICENSE 与第三方声明。
- 非 root 用户 `65532:65532`，只读根文件系统，所有可写内容都在卷 `/data`；环境变量 `HS_PRX_CONFIG_DIR=/data/config`、`HS_PRX_DATA_DIR=/data/state`、`HS_PRX_CONTAINER=1`。
- 默认命令 `serve --daemon`（**不会自动生成密码到日志**）；`HEALTHCHECK` 为 `hs-prx healthcheck`。
- 不含 tzdata，日志时间为 UTC；需要本地时区时只读挂载 `/usr/share/zoneinfo` 并设置 `TZ`。

#### C1. Linux 服务器（默认推荐：`compose.yml`，host 网络）

```bash
docker compose up -d
docker exec hs-prx hs-prx status
# 首次使用：生成登录账号与密码（只在终端显示一次）
docker exec -it hs-prx hs-prx web passwd
# 或同时声明对外域名并输出反代片段（见第三节）
docker exec -it hs-prx hs-prx web enable --domain prx.example.com
docker exec hs-prx hs-prx node import "anytls://<节点链接>" --bind ep-default
```

`compose.yml` 要点：host 网络、Web（`127.0.0.1:23330`）与代理端口（`127.0.0.1:23333`）只监听回环；`init: true`、`user: 65532:65532`、`read_only: true`、`cap_drop: [ALL]`、`no-new-privileges`、`mem_limit: 512m`（小内存 VPS 可调到 256m）、json-file 日志 10m x 3、健康检查、`restart: unless-stopped`；命名卷 `hs-prx_data`（compose 项目名 `hs-prx`）。镜像版本可在同目录 `.env` 写 `HS_PRX_VERSION=x.y.z` 覆盖。

取舍：简单，新增代理端口无需改 compose，宿主机上的反代与命令行用法不变；但**没有网络隔离**，容器能访问宿主机所有回环端口，不适合 macOS。远程管理请用 SSH 隧道，或让宿主机上的 Nginx / Caddy 反代到 `127.0.0.1:23330`（务必 HTTPS）。

#### C2. macOS（Docker Desktop / OrbStack）或需要隔离的 Linux（`compose.bridge.yml`）

bridge 网络，端口只发布到宿主机的 `127.0.0.1`（宿主机端口可用环境变量 `HS_PRX_WEB_PORT` / `HS_PRX_PROXY_PORT` 修改，避免与桌面版冲突）；卷名 `hs-prx-bridge_data`，与 host 版相互独立。容器内 Web 与代理端口必须监听 `0.0.0.0`，因此 Web 始终需要账号密码登录。首次部署三步（第 1、2 步须在服务未运行时执行）：

```bash
# 1) 让 Web 监听容器内 0.0.0.0:23330，并生成账号密码（只显示这一次，请立即保存）
docker compose -f compose.bridge.yml run --rm hs-prx web enable --listen 0.0.0.0 --port 23330
#    自定义密码：从文件读入，不进入命令行与历史
docker compose -f compose.bridge.yml run --rm -T hs-prx web enable --listen 0.0.0.0 --port 23330 \
  --user <用户> --pass-stdin < <密码文件>
# 2) 让默认代理端口监听容器内 0.0.0.0:23333
docker compose -f compose.bridge.yml run --rm hs-prx port set ep-default --listen 0.0.0.0
# 3) 启动
docker compose -f compose.bridge.yml up -d
```

然后在宿主机浏览器打开 `http://127.0.0.1:23330` 登录，代理地址为 `127.0.0.1:23333`。已经先 `up` 过的：

```bash
docker exec -it hs-prx hs-prx web enable --listen 0.0.0.0 --port 23330
docker exec hs-prx hs-prx port set ep-default --listen 0.0.0.0
docker compose -f compose.bridge.yml restart
```

注意：bridge 下登录限流的「来源」都是网关 IP，所有访问者共用一份失败计数；每新增一个代理端口，都要在 compose 的 `ports` 里加一行映射（容器内监听 `0.0.0.0`）。

#### C3. 升级、离线导入与本地构建

- **升级**：修改 `.env` 里的 `HS_PRX_VERSION`，或 `pull` / `load` 新镜像后执行 `docker compose up -d`。容器内应用自升级被禁用；内核与规则集的自动更新写入数据卷（容器里自动选用 musl 版内核）。
- **无法拉取 GHCR 的服务器（如中国大陆）**：在开发机从 Release 下载 `hs-prx-image_1.14.0_linux_<amd64|arm64>.tar.gz`、`SHA256SUMS.txt` 与 `compose.yml`（或 `compose.bridge.yml`）：

  ```bash
  sha256sum -c SHA256SUMS.txt --ignore-missing
  scp hs-prx-image_1.14.0_linux_amd64.tar.gz compose.yml <用户>@<服务器地址>:~
  ssh <用户>@<服务器地址> 'docker load -i hs-prx-image_1.14.0_linux_amd64.tar.gz && docker compose up -d'
  ```

  `docker load` 能直接读 gzip；导入后的标签就是 `ghcr.io/6667084/hs-prx:1.14.0`。
- **本地构建镜像（开发者）**：`make image` 或 `./scripts/build-image.sh`，设置 `SAVE=1` 可导出镜像包。
- 在容器里执行命令：`docker exec hs-prx hs-prx <子命令>`；需要输入密码的命令加 `-it`。

---

## 三、Web 管理界面与反向代理

### 3.1 默认只监听本机

`hs-prx web enable` 默认只绑定 `127.0.0.1`（端口默认 23330），并输出 SSH 隧道命令。已有安装升级到 1.11.0 后监听地址不会改变。

```bash
sudo hs-prx web enable
```

需要从公网用域名访问时，**推荐 HTTPS 反向代理**；不推荐直接把管理端口暴露到公网（`--listen 0.0.0.0` / `--public` 是明文 HTTP，命令会给出风险提示）。

### 3.2 SSH 隧道（最简单、最安全）

在你自己的电脑上执行。`hs-prx web enable` / `web info` 会按**实际监听地址**生成这条命令，请直接复制它的输出（默认监听 `127.0.0.1:23330` 时如下）：

```bash
ssh -N -L 23330:127.0.0.1:23330 <用户>@<服务器地址>
```

随后在本机浏览器打开 `http://127.0.0.1:23330`。

### 3.3 声明对外域名，再复制反代片段

流程只有两步：

1. **在服务器上声明域名**（可多次或用逗号分隔）：

   ```bash
   sudo hs-prx web enable --domain prx.example.com
   # 或对已启用的 Web 增删域名
   sudo hs-prx web domain add prx.example.com
   sudo hs-prx web domain ls
   sudo hs-prx web domain rm prx.example.com
   sudo hs-prx web domain clear
   ```

   声明后命令会直接输出可粘贴的 Nginx、Caddy 片段与 1Panel 操作说明；之后随时可用 `hs-prx web proxy-config [--domain prx.example.com]` 重新打印。

2. **把片段粘贴到你的反向代理里**并启用 HTTPS。

安全模型（与反代相关）：

- 只有声明过的域名并且使用 `https://` 才会被放行，其他主机名一律拒绝（防 DNS 重绑定）；被拒时浏览器看到说明页与修复命令。
- 经反向代理访问**必须已设置账号密码**，且**必须通过 HTTPS 登录**；HTTPS 反代下会话 Cookie 带 `Secure`。
- 只在对端是本机回环时才信任 `X-Forwarded-For` / `X-Forwarded-Proto`；登录限流按真实来源计算。
- 前面再套一层站点 Basic 认证也兼容（`Authorization: Basic` 不影响会话登录）。

> 界面依赖 SSE 长连接推送实时状态，反向代理**必须**：`proxy_buffering off`、`proxy_read_timeout 3600s`、`proxy_http_version 1.1`，并传递 `Host $host`、`X-Forwarded-For`、`X-Forwarded-Proto`。缺少这些设置会出现页面能打开但数据不刷新、频繁断线。

**Nginx**（`hs-prx web proxy-config` 输出的片段，证书路径按实际调整）：

```nginx
server {
    listen 80;
    server_name prx.example.com;
    return 301 https://$host$request_uri;
}

server {
    listen 443 ssl;
    server_name prx.example.com;

    ssl_certificate     /etc/letsencrypt/live/prx.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/prx.example.com/privkey.pem;

    client_max_body_size 8m;

    location / {
        proxy_pass http://127.0.0.1:23330;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Connection "";
        proxy_buffering off;
        proxy_cache off;
        proxy_read_timeout 3600s;
        proxy_send_timeout 3600s;
    }
}
```

**Caddy**（自动申请并续期证书，自动传递 `Host` 与 `X-Forwarded-*`）：

```caddyfile
prx.example.com {
    reverse_proxy 127.0.0.1:23330 {
        flush_interval -1
    }
}
```

**1Panel**：

1. 「网站」→「创建网站」→「反向代理」，主域名填 `prx.example.com`，代理地址填 `http://127.0.0.1:23330`。
2. 进入该网站「HTTPS」页，申请或选择证书并启用 HTTPS，建议开启「HTTP 自动跳转 HTTPS」。
3. 「反向代理」→「源文」，确认 location 中含 `proxy_http_version 1.1;`、`proxy_buffering off;`、`proxy_read_timeout 3600s;` 以及 `Host`、`X-Forwarded-For`、`X-Forwarded-Proto` 三个头。
4. **只支持 OpenResty 使用 host 网络（1Panel 默认）反代到 `127.0.0.1`**。若你把 OpenResty 改成了桥接网络，`127.0.0.1` 指向容器自身，请求会改从其他地址到达，经域名登录会被拒绝（只放行本机回环对端的转发头与已声明域名），需要改回 host 网络。
5. 如需再加一层站点 Basic 认证，可在 1Panel 站点里开启，与 HS-PRX 自身登录叠加使用。

### 3.4 账号与密码

- 新安装不再默认 `admin`：交互终端会提示输入账号（回车则随机），非交互时随机生成（形如 `u` 加 7 位字母数字）。已有账号保持不变。
- 密码只在生成或重置的那一次显示；`hs-prx web info` **不再显示密码和令牌**。忘记密码：`sudo hs-prx web passwd`（生成新密码并显示一次），或自定义：

  ```bash
  printf '%s\n' '<密码>' | sudo hs-prx web passwd --pass-stdin
  sudo hs-prx web passwd --pass-file /path/to/secret    # 读取文件第一行
  # 或交互读取，避免进入历史记录
  read -rs P && printf '%s\n' "$P" | sudo hs-prx web passwd --pass-stdin
  ```

- 密码最短 8 位。所有收密码的参数都支持标准输入与文件：`--pass-stdin`、`--pass-file <文件>`；端口认证为 `--auth-pass-stdin`、`--auth-pass-file`。原 `--pass` / `--auth-pass` / `--web-pass` 仍兼容，但会留在 shell 历史与进程列表中，不推荐。
- Web 界面「设置 → Web 管理界面 → 修改账号 / 密码」可同时修改账号和密码（新密码留空 = 只改账号）。
- API 令牌：`hs-prx web token [--show|--rotate]`（`web rotate-token` 为兼容别名）。命令行会自己从 0600 的配置文件读取令牌，通常无需亲眼看到它。
- 登录连续失败 5 次后按来源锁定：1 分钟起、逐次翻倍、封顶 15 分钟；只按来源计、不按账号计，攻击者无法把正常用户锁在外面。
- 未登录访客只看到中性登录页（不显示产品名、版本、部署环境、用户名）；`/api/auth/info` 未登录只返回 `{"auth_required":true,"authenticated":false}`。
- 健康检查 `GET /healthz` 免登录，只返回 `ok`；本机发起的请求不校验 Host。

---

## 四、给容器使用的代理端口

宿主机上的其他容器要使用 HS-PRX 代理时，新增一个绑定 docker0 网桥地址、强制账号密码的端口：

```bash
sudo hs-prx port add --docker
# 自定义账号与密码（密码从标准输入或文件读取，不进入历史记录）
printf '%s\n' '<密码>' | sudo hs-prx port add --docker --auth-user <用户> --auth-pass-stdin
```

参数：

| 参数 | 说明 |
|---|---|
| `--docker` | 添加给容器 / 局域网使用的端口，固定 `mixed` 协议（HTTP + SOCKS5），**强制开启账号密码认证** |
| `--bridge <网桥>` | 绑定指定网桥的 IPv4 地址，默认 `docker0`；compose / 1Panel 自建网络用 `br-xxxx`（`ip -br addr` 可查） |
| `--listen <IP>` | 直接指定网卡地址（与 `--bridge` 二选一；不能是回环或 `0.0.0.0`），用于给局域网设备使用 |
| `--port <端口>` | 默认从 23334 起自动选择第一个空闲端口 |
| `--name <名称>` | 默认「Docker 容器代理」 |
| `--auth-user <用户>` | 默认随机生成 |
| `--auth-pass-stdin` / `--auth-pass-file <文件>` | 自定义密码；不提供则自动生成，**密码只在本次输出显示一次**，请立即保存 |
| `--group <分组ID>` / `--nodes <节点1,节点2>` | 节点绑定；不指定时沿用 `ep-default` 的绑定，立即可用 |

命令会输出可直接粘贴的代理环境变量、`docker run -e` 与 compose `environment` 两种写法，以及放行防火墙的命令。示例（占位值）：

```bash
# 环境变量
HTTP_PROXY=http://<用户>:<密码>@<docker0网桥地址>:<端口>
HTTPS_PROXY=http://<用户>:<密码>@<docker0网桥地址>:<端口>
ALL_PROXY=http://<用户>:<密码>@<docker0网桥地址>:<端口>
NO_PROXY=localhost,127.0.0.1,::1,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16

# docker run
docker run -d \
  -e HTTP_PROXY="http://<用户>:<密码>@<docker0网桥地址>:<端口>" \
  -e HTTPS_PROXY="http://<用户>:<密码>@<docker0网桥地址>:<端口>" \
  -e NO_PROXY="localhost,127.0.0.1,::1,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16" \
  <镜像名>
```

```yaml
# docker compose
services:
  <服务名>:
    environment:
      HTTP_PROXY: "http://<用户>:<密码>@<docker0网桥地址>:<端口>"
      HTTPS_PROXY: "http://<用户>:<密码>@<docker0网桥地址>:<端口>"
      NO_PROXY: "localhost,127.0.0.1,::1,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16"
```

注意：

- 密码含 `@ : / # %` 等特殊字符时，写进代理地址前需做 URL 编码（`@` 写成 `%40`，`:` 写成 `%3A`）。
- 部分程序只认小写变量（`http_proxy` / `https_proxy` / `all_proxy` / `no_proxy`），建议同时设置一份；`NO_PROXY` 里请再加上 compose 中其他服务名（如 `db,redis`），避免容器之间的访问也走代理。
- 宿主机启用 ufw / firewalld 时，需放行容器网段访问该端口（命令会随输出给出）。例如 ufw：

  ```bash
  sudo ufw allow from <容器网段> to <docker0网桥地址> port <端口> proto tcp
  ```

  compose / 1Panel 自建网络（常见 172.18 至 172.31 网段）里的容器同样通过该地址访问，来源网段可放宽为 `172.16.0.0/12`。
- 代理端口绑定的地址暂不存在（例如开机时 Docker 尚未启动、docker0 还没建立）时，该端口会被暂时跳过并告警，其余端口照常工作；地址出现后自动开始监听。
- macOS 的 Docker Desktop 没有 docker0：容器内直接用 `host.docker.internal:23333` 访问本机默认端口即可；给局域网设备用则 `--listen <本机局域网IP>`。
- host 网络模式的容器可直接使用默认端口 `127.0.0.1:23333`，无需此命令。

---

## 五、安全建议

- **不要裸奔 `0.0.0.0`**：管理端口与代理端口默认只监听 `127.0.0.1`。确实要对局域网开放代理端口时，务必开启账号密码认证（`--auth-user` + `--auth-pass-stdin`）。
- 管理界面对外只走 **HTTPS 反向代理** 或 **SSH 隧道**；不要使用 `--public` 的明文 HTTP 暴露到公网。
- 配置防火墙 / 云安全组，只放行确实需要的端口（例如反代的 80、443）；管理端口 23330 与代理端口无需对公网开放。
- 使用强密码，不要把密码写入脚本；使用 `--pass-stdin` / `--pass-file`。
- 配置文件、令牌权限为 0600，请勿把 `/etc/hs-prx`、命名卷内容提交到仓库或公开分享。
- 需要时限制内存：`--memory-max 512M`（见方式 A）。
- 定期执行 `sudo hs-prx doctor` 自检。

---

## 六、自检：`hs-prx doctor`

```bash
sudo hs-prx doctor          # 人类可读
sudo hs-prx doctor --json   # 结构化输出，便于脚本与智能体
```

一次检查并给出结论与修复建议；只读，不修改配置，不输出密码、令牌与节点链接；一键脚本结束时会自动运行。

检查项（`id`）：配置文件（`config`）、服务状态（`service`）、开机自启（`autostart`）、Web 管理（`web`）、对外域名（`public_host:<域名>`，含经域名访问 `/healthz` 的探测；未声明则 `skip`）、每个代理端口（`port:<端口ID>`，无启用端口时为 `ports` 警告）、代理内核（`core`，含内核来源）、节点（`nodes`，数量与连通性）、代理出口（`egress`，经代理端口访问探测地址）、安装方式与升级（`install`）。

状态含义：`ok` 正常；`warn` 警告，可运行但建议处理；`error` 错误，需要修复；`skip` 不适用而跳过。**只要有 `error`，退出码为 1**（否则为 0），`--json` 同样如此，方便脚本判断。

`--json` 结构：

```json
{
  "items": [
    {"id": "service", "title": "服务状态", "status": "ok", "detail": "...", "fix": ""}
  ],
  "summary": {"ok": 0, "warn": 0, "error": 0}
}
```

人类可读输出每行形如 `标记 标题：详情  → 修复建议`（`✓` 正常、`!` 警告、`✗` 错误、`-` 跳过）。

**`hs-prx healthcheck`**：供容器 `HEALTHCHECK` 与外部监控使用（scratch 镜像里没有 curl）。检查本机服务的 `GET /healthz` 是否返回 `ok`：健康时静默退出 0，否则向标准错误输出原因并退出 1。

---

## 七、备份与迁移

### 7.1 导出 / 导入配置（跨设备、跨安装方式）

```bash
# 导出全部配置（节点、端口、分流、DNS 等）
sudo hs-prx config export --scope all -o ~/hs-prx-backup.json
# 仅导出节点与分组（也可导出为 anytls:// 链接文本）
sudo hs-prx config export --scope nodes -o ~/hs-prx-nodes.json
sudo hs-prx config export --scope nodes --format uris -o ~/hs-prx-nodes.txt

# 导入：--scope all|nodes，--mode merge|replace（nodes 默认 merge）；文件参数为 - 时读标准输入
sudo hs-prx config import --scope all ~/hs-prx-backup.json
sudo hs-prx config import --scope nodes --mode merge ~/hs-prx-nodes.json
```

导出文件为 0600 权限，**含节点密码，请妥善保管**。注意：完整导出（`--scope all`）会**清除** Web 密码（哈希）、API 令牌与对外域名声明与内核路径；导入到新环境后需要重新执行 `hs-prx web passwd`、`hs-prx web domain add ...` 等。

### 7.2 直接备份目录（保留全部状态）

```bash
# deb/rpm 安装：先停服务再打包，保证文件一致
sudo systemctl stop hs-prx
sudo tar -czf hs-prx-backup.tar.gz -C / etc/hs-prx var/lib/hs-prx
sudo systemctl start hs-prx
```

`/etc/hs-prx/config.json` 已包含密码哈希、令牌与域名，原样恢复即可保留登录凭据。

### 7.3 备份容器命名卷

最简单的办法是用 `docker cp` 直接复制，不需要额外镜像（适合无法访问 Docker Hub 的服务器）：

```bash
docker compose stop
sudo docker cp -a hs-prx:/data ./hs-prx-data-backup     # -a 保留 65532 属主与权限
docker compose start

# 恢复（例如到新机器）：先 docker compose create，再把备份放回卷
docker compose create
sudo docker cp -a ./hs-prx-data-backup/. hs-prx:/data/
docker compose start
```

也可以用带 `tar` 的镜像（如 `alpine`、`busybox`）打包成单个文件（HS-PRX 镜像是 scratch，没有 `tar`）：

```bash
docker compose stop
docker run --rm -v hs-prx_data:/data:ro -v "$PWD":/backup alpine tar czf /backup/hs-prx-data.tgz -C /data .
docker compose start

# 恢复到一个空卷：解压回卷，并修正属主与权限
docker run --rm -v hs-prx_data:/data -v "$PWD":/backup alpine \
  sh -c 'tar xzf /backup/hs-prx-data.tgz -C /data && chown -R 65532:65532 /data && chmod 700 /data/config && chmod 600 /data/config/config.json'
```

卷名：`compose.yml` 为 `hs-prx_data`，`compose.bridge.yml` 为 `hs-prx-bridge_data`（也可用 `docker volume ls` 确认）。只备份配置时：`docker cp hs-prx:/data/config/config.json ./`（保留密码哈希、令牌与域名），或 `docker exec hs-prx hs-prx config export --scope all > backup.json`（会清除凭据与域名，参数见 7.1；容器根文件系统只读，不要用 `-o` 写到容器内）。

---

## 八、从 deb 安装迁移到容器

适用于 deb/rpm 安装想改用容器运行的场景。**整个过程不改动原 deb 安装的配置与数据，可随时回滚。** 下面的步骤只依赖 HS-PRX 镜像本身，不需要额外拉取其他镜像（适合无法访问 Docker Hub 的服务器），已按 1.10.2 deb 的真实目录布局实测。

配置文件位置：1.11.0 及以后的 deb/rpm 为 `/etc/hs-prx/config.json`；尚未升级的 1.10.x deb 为 `/root/.config/hs-prx/config.json`（明文密码会在容器首次加载时自动转成哈希）。

1. **导入镜像并放好 `compose.yml`**（离线导入见 C3），在 `compose.yml` 所在目录执行后续命令。

2. **停用并禁用 systemd 服务**（容器与它使用相同端口）：

   ```bash
   sudo systemctl disable --now hs-prx
   ```

3. **准备迁移目录**：属主必须是容器用户 65532，目录 0700、`config.json` 0600。

   ```bash
   sudo install -d -m 700 -o 65532 -g 65532 /tmp/hsprx-mig /tmp/hsprx-mig/config /tmp/hsprx-mig/state
   sudo install -m 600 -o 65532 -g 65532 /etc/hs-prx/config.json /tmp/hsprx-mig/config/config.json
   # 可选：保留流量统计（1.10.x 为 /root/.local/share/hs-prx/stats.json）
   sudo install -m 600 -o 65532 -g 65532 /var/lib/hs-prx/stats.json /tmp/hsprx-mig/state/stats.json
   ```

   不要复制数据目录里的 `bin/`（服务器上托管更新的内核是 glibc 版，容器里用不了；镜像自带静态内核）和 `runtime/`（旧进程的运行时文件）。规则集镜像自带，并会自动更新。

4. **创建容器、把配置放进数据卷、启动**：

   ```bash
   docker compose create
   sudo docker cp -a /tmp/hsprx-mig/. hs-prx:/data/
   docker compose start
   sudo rm -rf /tmp/hsprx-mig      # 含节点密码，确认后删除
   ```

   `docker cp -a` 会保留 65532 属主。原配置里的 Web 监听地址、账号、密码（哈希）、令牌、对外域名与节点都会原样带入；host 网络下建议监听保持 `127.0.0.1`，可用 `docker exec hs-prx hs-prx web info` 确认。

5. **验证**：

   ```bash
   docker inspect -f '{{.State.Health.Status}}' hs-prx    # healthy
   docker exec hs-prx hs-prx doctor
   curl -x http://127.0.0.1:23333 https://api.ipify.org
   ```

   宿主机上的反向代理（Nginx / Caddy / 1Panel OpenResty）仍指向 `127.0.0.1:23330`，无需改动。

6. **回滚**：

   ```bash
   docker compose down
   sudo systemctl enable --now hs-prx
   sudo hs-prx doctor
   ```

   迁移过程没有改动原配置与数据目录，回滚后即回到迁移前状态；在容器内产生的新配置变更不会同步回来，需要时先用 `docker cp hs-prx:/data/config/config.json ./` 取出。

   备选方案：`sudo hs-prx config export --scope all -o <文件>` 导出、在容器里 `config import`。它会**清除** Web 密码哈希、API 令牌与对外域名，迁移后需重新执行 `web passwd` 与 `web domain add`。

---

## 九、从 1.10.x 升级

1. **deb / rpm**：`sudo apt install ./hs-prx_1.14.0_amd64.deb`（或 `dnf install`）。postinst 会自动把 `/root/.config/hs-prx`、`/root/.local/share/hs-prx` 迁移到 `/etc/hs-prx`、`/var/lib/hs-prx`（服务在运行则先停、迁移、再自动重启）。旧目录保留作回滚用，并写入 `MIGRATED.txt`。也可手动执行：

   ```bash
   sudo hs-prx daemon migrate --dry-run   # 只检查
   sudo hs-prx daemon migrate             # 实际迁移（可加 --json）
   ```

2. 1.10.x 时为绕过启动失败而加的 drop-in `Environment=HOME=/root` 现在可以删除（若打算回滚到 1.10.x，回滚完成前请保留）。
3. 一键脚本 / tarball 安装：照常用 Web「一键升级」或 `hs-prx update app`。
4. 升级后所有人需要**重新登录一次**（会话 Cookie 已改名）。
5. **降级注意**：1.11.0 起密码以 PBKDF2-SHA256 哈希存储（`api.web_password_hash`）。1.11.0 之前的版本读不到哈希，会报「开启 Web 账号密码认证时必须设置密码」并拒绝加载配置（服务起不来，`hs-prx web passwd` 也执行不了）。降级有两种办法：
   - deb / rpm 升级时自动保留了迁移前的旧目录（`/root/.config/hs-prx`、`/root/.local/share/hs-prx`），回滚到 1.10.x 时直接使用那份配置即可（升级后新增的节点和设置不会包含在内）。
   - 或在降级前手工编辑 `config.json`：把 `api` 段里的 `"web_password_hash": "pbkdf2-sha256$…"` 整行替换为 `"web_password": "<新密码>"`，1.10.x 即可正常加载并用这个密码登录（以后再升级到 1.11.0 会自动重新转成哈希）。

---

## 十、1.11.0 行为变更

| 变更 | 说明 |
|---|---|
| 默认监听改为回环 | `hs-prx web enable` 默认只绑 `127.0.0.1`；对外需显式 `--listen 0.0.0.0` / `--public`（明文 HTTP，有风险提示）或使用域名 + 反向代理。已有安装的监听地址不会因升级而改变 |
| 安装脚本不再静默改防火墙 | 交互安装时先询问；非交互默认不改，只打印所需命令；可用 `--open-firewall` 明确同意。检测到 1Panel 时提示在面板防火墙里放行 |
| 密码与令牌不再回显 | 密码只在生成或重置时显示一次，`web info` 不显示密码与令牌；令牌用 `web token --show` 取用 |
| 新安装不再默认 `admin` | 交互提示输入（回车随机），非交互随机生成；已有账号不变 |
| 密码哈希存储且最短 8 位 | 以 PBKDF2-SHA256 存储；老配置里的明文密码首次加载时自动迁移；降级注意见第九节 |
| 内核文件改名 `hs-prx-core` | Linux `/usr/lib/hs-prx/hs-prx-core`，macOS `HS-PRX.app/Contents/MacOS/hs-prx-core`，托管更新位于数据目录 `bin/hs-prx-core`；运行时文件为 `runtime/core.json`、`core.pid`；进程列表不再出现上游名称，旧文件名升级后自动接管改名。上游项目名称与 GPL 许可声明仍保留在 `THIRD_PARTY_NOTICES.txt`，登录后界面里的内核版本信息照常显示 |
| 系统包使用系统目录并自动迁移 | 配置 `/etc/hs-prx`、数据 `/var/lib/hs-prx`，不再依赖 `HOME`；postinst 自动迁移旧目录 |
| 系统包升级改用 `sudo hs-prx update app` | 不再就地替换文件，由 dpkg/rpm 安装，包数据库与实际文件保持一致；Web「一键升级」只给出提示 |
| 会话 Cookie 改名为 `sid` | 升级后需要重新登录一次 |
| 未登录只见中性登录页 | 不显示产品名、版本、部署环境、用户名；`/api/auth/info` 未登录只返回最小字段 |
| 新增 | `hs-prx doctor`、`hs-prx healthcheck`、`GET /healthz`、官方容器镜像与 compose、`port add --docker`、`web domain` / `proxy-config` / `token`、`daemon migrate` / `unit` / `--memory-max`、`--pass-stdin` / `--pass-file` |
