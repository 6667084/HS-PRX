#!/usr/bin/env sh
set -eu

# 先于任何外部命令读取 Web 登录密码环境变量并移出环境，避免被子进程继承。
# 注意：安装进程自身的初始环境（/proc/<pid>/environ）仍对同用户与 root 可见，--web-pass-file 更安全。
ENV_WEB_PASS="${HS_PRX_WEB_PASS:-}"
unset HS_PRX_WEB_PASS 2>/dev/null || true

REPO="6667084/HS-PRX"
OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"

FORCE_HEADLESS=0
WEB_CHOICE="auto"     # auto | yes | no
WEB_LISTEN=""         # 留空：新安装仅本机 127.0.0.1；已是对外监听的保持原地址
WEB_PORT=""           # 留空：仅本机监听时默认 23330，对外监听时随机分配（由 hs-prx web enable 决定）
WEB_USER=""
WEB_PASS=""
WEB_PASS_FILE=""
WEB_PASS_INLINE=0
WEB_DOMAIN=""
FIREWALL_MODE="ask"   # ask：交互式询问、非交互式只打印命令 | yes：--open-firewall | no：--no-firewall
AUTO_SERVICE=1
NONINTERACTIVE="${HS_PRX_NONINTERACTIVE:-0}"
GITHUB_MIRROR="${HS_PRX_GITHUB_MIRROR:-}"

need_value() {
  if [ "$2" -lt 2 ]; then
    echo "错误：$1 需要一个参数值（使用 --help 查看帮助）" >&2
    exit 2
  fi
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --headless)
      FORCE_HEADLESS=1
      shift
      ;;
    --with-web|--web)
      WEB_CHOICE="yes"
      shift
      ;;
    --no-web)
      WEB_CHOICE="no"
      shift
      ;;
    --web-listen)
      need_value "$1" "$#"
      WEB_LISTEN="$2"
      WEB_CHOICE="yes"
      shift 2
      ;;
    --web-listen=*)
      WEB_LISTEN="${1#*=}"
      WEB_CHOICE="yes"
      shift
      ;;
    --web-port)
      need_value "$1" "$#"
      WEB_PORT="$2"
      WEB_CHOICE="yes"
      shift 2
      ;;
    --web-port=*)
      WEB_PORT="${1#*=}"
      WEB_CHOICE="yes"
      shift
      ;;
    --web-user)
      need_value "$1" "$#"
      WEB_USER="$2"
      WEB_CHOICE="yes"
      shift 2
      ;;
    --web-user=*)
      WEB_USER="${1#*=}"
      WEB_CHOICE="yes"
      shift
      ;;
    --web-pass-file)
      need_value "$1" "$#"
      WEB_PASS_FILE="$2"
      WEB_CHOICE="yes"
      shift 2
      ;;
    --web-pass-file=*)
      WEB_PASS_FILE="${1#*=}"
      WEB_CHOICE="yes"
      shift
      ;;
    --web-pass)
      need_value "$1" "$#"
      WEB_PASS="$2"
      WEB_PASS_INLINE=1
      WEB_CHOICE="yes"
      shift 2
      ;;
    --web-pass=*)
      WEB_PASS="${1#*=}"
      WEB_PASS_INLINE=1
      WEB_CHOICE="yes"
      shift
      ;;
    --web-domain)
      need_value "$1" "$#"
      WEB_DOMAIN="$2"
      WEB_CHOICE="yes"
      shift 2
      ;;
    --web-domain=*)
      WEB_DOMAIN="${1#*=}"
      WEB_CHOICE="yes"
      shift
      ;;
    --open-firewall)
      FIREWALL_MODE="yes"
      shift
      ;;
    --no-firewall)
      FIREWALL_MODE="no"
      shift
      ;;
    --no-service)
      AUTO_SERVICE=0
      shift
      ;;
    --non-interactive)
      NONINTERACTIVE=1
      shift
      ;;
    --mirror)
      need_value "$1" "$#"
      GITHUB_MIRROR="$2"
      shift 2
      ;;
    --mirror=*)
      GITHUB_MIRROR="${1#*=}"
      shift
      ;;
    -h|--help)
      cat <<'EOF'
HS-PRX 一键安装与升级脚本（支持 macOS 与 Linux 桌面/纯终端无头环境）

用法：
  curl -fsSL https://raw.githubusercontent.com/6667084/HS-PRX/main/scripts/install.sh | sh
  curl -fsSL https://raw.githubusercontent.com/6667084/HS-PRX/main/scripts/install.sh | sh -s -- [选项]

选项（Linux 纯终端无头版）：
  --headless              强制按纯终端无头服务模式安装
  --with-web / --web      开启 Web 管理界面（默认仅本机 127.0.0.1 监听，经 SSH 隧道或 HTTPS 反向代理远程访问）
  --no-web                不开启 Web 管理界面（仅命令行 / 本机 API）
  --web-listen <地址>     Web 管理监听地址（默认 127.0.0.1；0.0.0.0 表示所有网卡，明文 HTTP，有被窃听风险）
  --web-port <端口>       Web 管理端口（默认或 0：仅本机监听时沿用当前端口或 23330，对外监听时随机分配）
  --web-domain <域名>     经 HTTPS 反向代理访问的域名，安装结束时输出 Nginx / Caddy 配置片段
  --web-user <账号>       Web 登录账号（默认：交互式询问，回车或非交互式时随机生成）
  --web-pass-file <路径>  从文件第一行读取 Web 登录密码（推荐；也可用环境变量 HS_PRX_WEB_PASS，
                          但它会留在安装进程的初始环境里，同用户与 root 可读）
  --web-pass <密码>       直接指定 Web 登录密码（兼容旧用法，不推荐：会留在 shell 历史和进程列表里）
                          未指定密码时自动生成高强度随机密码，只在安装结束时显示一次
  --open-firewall         Web 对外监听时自动在 ufw / firewalld 中放行端口（检测到 1Panel 时仍只提示）
  --no-firewall           不修改防火墙，只打印放行命令（非交互式安装的默认行为）
  --no-service            仅安装程序文件，不自动安装或启动 systemd 后台服务
  --non-interactive       不询问任何问题，sudo 也不提示密码（也可设置环境变量 HS_PRX_NONINTERACTIVE=1）
  --mirror <URL>          指定 GitHub 下载镜像前缀（如 https://gh-proxy.com/）

说明：
  - 交互式安装（有终端）会询问是否开启 Web、登录账号与密码，以及是否放行防火墙；
    非交互式安装默认开启仅本机的 Web 管理、随机生成账号密码，且从不修改防火墙。
  - 重复运行本脚本升级时，若已配置过 Web 登录凭据且未传 Web 相关参数，保持原有 Web 配置不变。
EOF
      exit 0
      ;;
    *)
      echo "未知参数：$1（使用 --help 查看帮助）" >&2
      exit 2
      ;;
  esac
done

case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  arm64|aarch64) ARCH="arm64" ;;
  *) echo "不支持的 CPU 架构：$ARCH" >&2; exit 1 ;;
esac

if [ -n "${HS_PRX_BIN_DIR:-}" ]; then
  BIN_DIR="$HS_PRX_BIN_DIR"
elif [ "$OS" = "linux" ] && [ "$(id -u)" -eq 0 ]; then
  BIN_DIR="/usr/local/bin"
else
  BIN_DIR="$HOME/.local/bin"
fi

# 交互式：标准输出是终端且能打开 /dev/tty（curl | sh 时标准输入是管道，问题从 /dev/tty 读取）。
INTERACTIVE=0
if [ "$NONINTERACTIVE" != "1" ] && [ -t 1 ] && (exec </dev/tty) 2>/dev/null; then
  INTERACTIVE=1
fi

# Privilege helper (root directly or passwordless/interactive sudo)
SUDO=""
if [ "$(id -u)" -ne 0 ] && command -v sudo >/dev/null 2>&1; then
  SUDO="sudo"
  # 非交互模式：sudo 不得等待人工输入密码（无缓存凭据时直接失败，走无权限分支）。
  if [ "$NONINTERACTIVE" = "1" ]; then
    SUDO="sudo -n"
  fi
fi

run_priv() {
  if [ "$(id -u)" -eq 0 ]; then
    "$@"
  elif [ -n "$SUDO" ]; then
    $SUDO "$@"
  else
    return 1
  fi
}

with_mirror() {
  raw="$1"
  if [ -n "$GITHUB_MIRROR" ]; then
    prefix="${GITHUB_MIRROR%/}"
    printf '%s/%s' "$prefix" "$raw"
  else
    printf '%s' "$raw"
  fi
}

fetch_url() {
  src="$1"
  dst="$2"
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL "$src" -o "$dst"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "$dst" "$src"
  else
    echo "错误：系统缺少 curl 与 wget，无法下载安装包" >&2
    return 1
  fi
}

fetch_stdout() {
  src="$1"
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL "$src"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO- "$src"
  else
    echo "错误：系统缺少 curl 与 wget，无法请求版本信息" >&2
    return 1
  fi
}

verify_sha256() {
  file="$1"
  sums="$2"
  base="$(basename "$file")"
  expected="$(awk -v f="$base" '$2 == f || $2 == ("*" f) { print $1; exit }' "$sums")"
  if [ -z "$expected" ]; then
    echo "警告：SHA256SUMS.txt 中未找到 $base 的校验记录" >&2
    return 1
  fi
  if command -v sha256sum >/dev/null 2>&1; then
    actual="$(sha256sum "$file" | awk '{print $1}')"
  elif command -v shasum >/dev/null 2>&1; then
    actual="$(shasum -a 256 "$file" | awk '{print $1}')"
  elif command -v openssl >/dev/null 2>&1; then
    actual="$(openssl dgst -sha256 "$file" | awk '{print $NF}')"
  else
    echo "未找到 sha256sum、shasum 或 openssl 校验工具" >&2
    return 1
  fi
  if [ "$actual" != "$expected" ]; then
    echo "SHA-256 校验失败：${base}（实得 ${actual}，期望 ${expected}）" >&2
    return 1
  fi
  echo "SHA-256 校验通过：$base"
}

# ============================================================
# 交互与输出解析辅助
# ============================================================

# ask_tty <提示>：从 /dev/tty 读一行（可见输入），结果在 REPLY_TTY。
ask_tty() {
  printf '%s' "$1" > /dev/tty
  IFS= read -r REPLY_TTY < /dev/tty || REPLY_TTY=""
}

# ask_secret <提示>：从 /dev/tty 读一行且不回显，结果在 REPLY_SECRET；返回 1 表示无法关闭回显（未读取）。
# 先保存终端设置，确认关闭回显成功后才读取；正常结束与中断时都恢复原设置。
ask_secret() {
  REPLY_SECRET=""
  TTY_SAVED="$(stty -g < /dev/tty 2>/dev/null)" || TTY_SAVED=""
  if [ -z "$TTY_SAVED" ] || ! stty -echo < /dev/tty 2>/dev/null; then
    return 1
  fi
  trap 'stty "$TTY_SAVED" </dev/tty 2>/dev/null || true; printf "\n" >/dev/tty 2>/dev/null || true; exit 130' INT TERM HUP
  printf '%s' "$1" > /dev/tty
  IFS= read -r REPLY_SECRET < /dev/tty || REPLY_SECRET=""
  stty "$TTY_SAVED" < /dev/tty 2>/dev/null || true
  trap - INT TERM HUP
  printf '\n' > /dev/tty
}

# json_get <键>：从标准输入的 JSON（hs-prx --json 的缩进输出）读取顶层键的字符串 / 数字 / 布尔值，
# 字符串按 JSON 转义规则还原（含 \n 多行片段）。不依赖 jq。
json_get() {
  awk -v key="$1" '
    function hexval(h,    i, c, v) {
      v = 0
      for (i = 1; i <= length(h); i++) {
        c = index("0123456789abcdef", tolower(substr(h, i, 1))) - 1
        v = v * 16 + c
      }
      return v
    }
    {
      pat = "^[ \t]*\"" key "\"[ \t]*:[ \t]*"
      if (!match($0, pat)) next
      rest = substr($0, RSTART + RLENGTH)
      if (substr(rest, 1, 1) != "\"") {
        sub(/[ \t]*,?[ \t\r]*$/, "", rest)
        print rest
        exit
      }
      out = ""
      n = length(rest)
      for (i = 2; i <= n; i++) {
        c = substr(rest, i, 1)
        if (c == "\\") {
          i++
          c = substr(rest, i, 1)
          if (c == "n") out = out "\n"
          else if (c == "t") out = out "\t"
          else if (c == "r") out = out ""
          else if (c == "u") {
            code = hexval(substr(rest, i + 1, 4))
            i += 4
            out = out (code < 128 ? sprintf("%c", code) : "?")
          } else out = out c
        } else if (c == "\"") {
          break
        } else {
          out = out c
        }
      }
      print out
      exit
    }'
}

# 与服务端判定一致（含 IPv4 映射形式 ::ffff:127.x.x.x）；地址可带或不带方括号。
is_loopback_host() {
  h="$(printf '%s' "$1" | tr -d '[]' | tr '[:upper:]' '[:lower:]')"
  case "$h" in
    127.*|localhost|::1|0:0:0:0:0:0:0:1|::ffff:127.*|0:0:0:0:0:ffff:127.*) return 0 ;;
    *) return 1 ;;
  esac
}

detect_1panel() {
  if command -v 1pctl >/dev/null 2>&1 || [ -x /usr/local/bin/1pctl ] || [ -x /usr/bin/1pctl ] || [ -d /opt/1panel ]; then
    return 0
  fi
  for unit in /etc/systemd/system/1panel*.service /lib/systemd/system/1panel*.service /usr/lib/systemd/system/1panel*.service; do
    [ -e "$unit" ] && return 0
  done
  return 1
}

# ============================================================
# Linux: OS/Distro detection & automatic dependency installer
# ============================================================
LINUX_DISTRO_ID="unknown"
LINUX_DISTRO_LIKE=""
LINUX_PRETTY_NAME="Linux"
PKG_MGR=""

detect_linux_distro() {
  if [ -r /etc/os-release ]; then
    # shellcheck disable=SC1091
    . /etc/os-release
    LINUX_DISTRO_ID="${ID:-unknown}"
    # shellcheck disable=SC2034 # 保留供后续按发行版家族判断使用
    LINUX_DISTRO_LIKE="${ID_LIKE:-}"
    LINUX_PRETTY_NAME="${PRETTY_NAME:-${NAME:-Linux}}"
  elif [ -r /etc/alpine-release ]; then
    LINUX_DISTRO_ID="alpine"
    LINUX_PRETTY_NAME="Alpine Linux $(cat /etc/alpine-release)"
  elif [ -r /etc/redhat-release ]; then
    LINUX_DISTRO_ID="rhel"
    LINUX_PRETTY_NAME="$(cat /etc/redhat-release)"
  fi

  if command -v apt-get >/dev/null 2>&1; then
    PKG_MGR="apt"
  elif command -v dnf >/dev/null 2>&1; then
    PKG_MGR="dnf"
  elif command -v yum >/dev/null 2>&1; then
    PKG_MGR="yum"
  elif command -v pacman >/dev/null 2>&1; then
    PKG_MGR="pacman"
  elif command -v apk >/dev/null 2>&1; then
    PKG_MGR="apk"
  elif command -v zypper >/dev/null 2>&1; then
    PKG_MGR="zypper"
  fi
  echo "检测到系统：${LINUX_PRETTY_NAME}（发行版：${LINUX_DISTRO_ID} · 架构：${ARCH} · 包管理器：${PKG_MGR:-未识别}）"
}

ensure_linux_deps() {
  need_curl=0
  need_tar=0
  need_gzip=0
  need_ca=0
  need_ss=0

  command -v curl >/dev/null 2>&1 || need_curl=1
  command -v tar >/dev/null 2>&1 || need_tar=1
  command -v gzip >/dev/null 2>&1 || need_gzip=1
  if [ ! -f /etc/ssl/certs/ca-certificates.crt ] && [ ! -f /etc/pki/tls/certs/ca-bundle.crt ] && [ ! -f /etc/ssl/ca-bundle.pem ]; then
    need_ca=1
  fi
  command -v ss >/dev/null 2>&1 || need_ss=1

  if [ "$need_curl" -eq 0 ] && [ "$need_tar" -eq 0 ] && [ "$need_gzip" -eq 0 ] && [ "$need_ca" -eq 0 ] && [ "$need_ss" -eq 0 ]; then
    echo "系统运行依赖检查通过（curl / tar / gzip / ca-certificates / iproute2 均已就绪）"
    return 0
  fi

  if [ -z "$PKG_MGR" ]; then
    if [ "$need_tar" -eq 1 ] || [ "$need_gzip" -eq 1 ] || { [ "$need_curl" -eq 1 ] && ! command -v wget >/dev/null 2>&1; }; then
      echo "错误：缺少基础依赖（curl/wget、tar、gzip）且未识别包管理器，请手动安装后重试。" >&2
      exit 1
    fi
    return 0
  fi

  if [ "$(id -u)" -ne 0 ] && [ -z "$SUDO" ]; then
    if [ "$need_tar" -eq 1 ] || [ "$need_gzip" -eq 1 ] || { [ "$need_curl" -eq 1 ] && ! command -v wget >/dev/null 2>&1; }; then
      echo "错误：当前用户无 root/sudo 权限，无法自动安装缺失依赖（curl、tar、gzip、ca-certificates）。" >&2
      echo "请使用 root 权限安装上述组件后重新运行本脚本。" >&2
      exit 1
    fi
    echo "提示：当前无 root/sudo 权限，已跳过可选依赖自动安装，将继续用户级安装。"
    return 0
  fi

  echo "正在自动安装缺失的系统依赖组件（包管理器：${PKG_MGR}）..."
  case "$PKG_MGR" in
    apt)
      DEBIAN_FRONTEND=noninteractive run_priv apt-get update -qq || true
      DEBIAN_FRONTEND=noninteractive run_priv apt-get install -y -qq curl tar gzip ca-certificates iproute2 || true
      ;;
    dnf)
      run_priv dnf install -y -q curl tar gzip ca-certificates iproute || true
      ;;
    yum)
      run_priv yum install -y -q curl tar gzip ca-certificates iproute || true
      ;;
    apk)
      run_priv apk add --no-cache curl tar gzip ca-certificates iproute2 || true
      ;;
    pacman)
      run_priv pacman -Sy --noconfirm --needed curl tar gzip ca-certificates iproute2 || true
      ;;
    zypper)
      run_priv zypper --non-interactive install curl tar gzip ca-certificates iproute2 || true
      ;;
  esac

  if ! command -v tar >/dev/null 2>&1 || ! command -v gzip >/dev/null 2>&1 || { ! command -v curl >/dev/null 2>&1 && ! command -v wget >/dev/null 2>&1; }; then
    echo "错误：基础依赖（curl/wget、tar、gzip）安装未完成，请手动安装后重试。" >&2
    exit 1
  fi
}

# ============================================================
# Linux: 防火墙——只在 Web 对外监听时涉及；默认不修改，
# 交互式先询问，非交互式只打印命令，--open-firewall 才自动放行。
# ============================================================
FW_SUMMARY=""
configure_linux_firewall() {
  port="$1"
  if [ -z "$port" ] || [ "$port" = "0" ]; then
    return 0
  fi

  # 1Panel 自带防火墙管理：脚本绕过面板直接改规则会与面板冲突，任何情况下都只提示。
  if detect_1panel; then
    FW_SUMMARY="检测到 1Panel 面板：请在面板的防火墙里放行 TCP 端口 ${port}，避免与面板规则冲突（脚本未修改防火墙）"
    return 0
  fi

  has_ufw=0
  has_firewalld=0
  command -v ufw >/dev/null 2>&1 && has_ufw=1
  command -v firewall-cmd >/dev/null 2>&1 && has_firewalld=1
  manual=""
  if [ "$has_ufw" -eq 1 ]; then
    manual="sudo ufw allow ${port}/tcp"
  fi
  if [ "$has_firewalld" -eq 1 ]; then
    manual="${manual:+$manual ；}sudo firewall-cmd --permanent --add-port=${port}/tcp && sudo firewall-cmd --reload"
  fi
  if [ -z "$manual" ]; then
    FW_SUMMARY="未发现 ufw / firewalld；如启用了 nftables、iptables 等防火墙，请手动放行 TCP 端口 ${port}（例：sudo iptables -I INPUT -p tcp --dport ${port} -j ACCEPT，并按发行版保存规则）"
    return 0
  fi

  do_open=0
  case "$FIREWALL_MODE" in
    yes)
      do_open=1
      ;;
    ask)
      if [ "$INTERACTIVE" -eq 1 ]; then
        ask_tty "Web 管理将对外监听 TCP 端口 ${port}。是否现在自动在防火墙（ufw / firewalld）中放行？[y/N]: "
        case "$REPLY_TTY" in
          y|Y|yes|YES) do_open=1 ;;
        esac
      fi
      ;;
  esac
  if [ "$do_open" -eq 0 ]; then
    FW_SUMMARY="未修改防火墙。如需放行，请手动执行：${manual}"
    return 0
  fi
  if [ "$(id -u)" -ne 0 ] && [ -z "$SUDO" ]; then
    FW_SUMMARY="当前无 root/sudo 权限，未修改防火墙。请手动执行：${manual}"
    return 0
  fi

  # 1) UFW (Ubuntu / Debian)
  if [ "$has_ufw" -eq 1 ]; then
    ufw_status="$(run_priv ufw status 2>/dev/null || true)"
    if printf '%s' "$ufw_status" | grep -qi "Status: active"; then
      echo "检测到活跃防火墙：ufw，正在放行 Web 管理端口 ${port}/tcp..."
      if run_priv ufw allow "${port}/tcp" comment "HS-PRX Web UI" >/dev/null 2>&1 || run_priv ufw allow "${port}/tcp" >/dev/null 2>&1; then
        FW_SUMMARY="ufw 已放行 TCP 端口 ${port}"
        return 0
      fi
      FW_SUMMARY="ufw 自动放行失败，请手动执行：sudo ufw allow ${port}/tcp"
      return 0
    fi
  fi

  # 2) firewalld (RHEL / CentOS / Rocky / Alma / Fedora / openSUSE)
  if [ "$has_firewalld" -eq 1 ]; then
    if run_priv firewall-cmd --state >/dev/null 2>&1; then
      echo "检测到活跃防火墙：firewalld，正在放行 Web 管理端口 ${port}/tcp..."
      if run_priv firewall-cmd --permanent --add-port="${port}/tcp" >/dev/null 2>&1 && run_priv firewall-cmd --reload >/dev/null 2>&1; then
        FW_SUMMARY="firewalld 已放行 TCP 端口 ${port}（已永久保存并重载）"
        return 0
      fi
      FW_SUMMARY="firewalld 自动放行失败，请手动执行：sudo firewall-cmd --permanent --add-port=${port}/tcp && sudo firewall-cmd --reload"
      return 0
    fi
  fi

  FW_SUMMARY="ufw / firewalld 未处于启用状态，未做修改（如使用其他防火墙，请手动放行 TCP 端口 ${port}）"
}

if [ "$OS" = "linux" ]; then
  detect_linux_distro
  ensure_linux_deps
fi

LATEST_API="$(with_mirror "https://api.github.com/repos/${REPO}/releases/latest")"
TAG="$(fetch_stdout "$LATEST_API" | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)"
if [ -z "$TAG" ]; then
  echo "获取最新版本信息失败，请检查网络连接（国内服务器可尝试传 --mirror https://gh-proxy.com/）" >&2
  exit 1
fi
VER="${TAG#v}"
echo "最新版本：HS-PRX ${TAG}"

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
mkdir -p "$BIN_DIR"

SUMS_URL="$(with_mirror "https://github.com/${REPO}/releases/download/${TAG}/SHA256SUMS.txt")"
fetch_url "$SUMS_URL" "$TMP/SHA256SUMS.txt"

if [ "$OS" = "darwin" ]; then
  ASSET="hs-prx-${VER}-darwin-${ARCH}.tar.gz"
  URL="$(with_mirror "https://github.com/${REPO}/releases/download/${TAG}/${ASSET}")"
  echo "正在下载 ${URL}..."
  fetch_url "$URL" "$TMP/$ASSET"
  verify_sha256 "$TMP/$ASSET" "$TMP/SHA256SUMS.txt"
  tar -xzf "$TMP/$ASSET" -C "$TMP"
  if [ ! -x "$TMP/HS-PRX.app/Contents/MacOS/hs-prx" ]; then
    echo "压缩包中的 HS-PRX.app 结构无效" >&2
    exit 1
  fi
  APP_DEST="/Applications/HS-PRX.app"
  if [ ! -w "/Applications" ]; then
    APP_DEST="$HOME/Applications/HS-PRX.app"
    mkdir -p "$HOME/Applications"
  fi
  WAS_RUNNING=0
  APP_BIN="${APP_DEST}/Contents/MacOS/hs-prx"
  RUNNING_PIDS="$(ps -eo pid=,command= | awk -v target="$APP_BIN" '$2 == target { print $1 }')"
  if [ -n "$RUNNING_PIDS" ]; then
    WAS_RUNNING=1
    echo "检测到正在运行的旧版 HS-PRX，正在安全停止以便原地升级..."
    for p in $RUNNING_PIDS; do
      kill -TERM "$p" 2>/dev/null || true
    done
    i=0
    while [ "$i" -lt 25 ]; do
      STILL=""
      for p in $RUNNING_PIDS; do
        if kill -0 "$p" 2>/dev/null; then
          STILL="$STILL $p"
        fi
      done
      [ -z "$STILL" ] && break
      sleep 0.2
      i=$((i + 1))
    done
  fi
  # Atomic stage-then-swap so an interrupted install never leaves the app missing.
  STAGE="${APP_DEST}.new.$$"
  BACKUP="${APP_DEST}.old.$$"
  rm -rf "$STAGE" "$BACKUP"
  mv "$TMP/HS-PRX.app" "$STAGE"
  if [ -d "$APP_DEST" ]; then
    mv "$APP_DEST" "$BACKUP"
  fi
  mv "$STAGE" "$APP_DEST"
  rm -rf "$BACKUP"
  if command -v xattr >/dev/null 2>&1; then
    xattr -dr com.apple.quarantine "$APP_DEST" 2>/dev/null || true
  fi
  ln -sf "$APP_DEST/Contents/MacOS/hs-prx" "$BIN_DIR/hs-prx"
  if [ -L "/usr/local/bin/hs-prx" ] && [ -w "/usr/local/bin" ]; then
    ln -sf "$APP_DEST/Contents/MacOS/hs-prx" "/usr/local/bin/hs-prx"
  fi
  echo "已安装/升级应用至 v${VER}：$APP_DEST"
  echo "已链接命令行：$BIN_DIR/hs-prx"
  if [ "$WAS_RUNNING" = "1" ]; then
    echo "正在重新启动最新版 HS-PRX v${VER}..."
    open -n "$APP_DEST"
  fi
  echo "安装完成。请确保 ${BIN_DIR} 已加入 PATH，随后可直接运行：hs-prx"
  exit 0
fi

if [ "$OS" != "linux" ]; then
  echo "不支持的操作系统：$OS" >&2
  exit 1
fi

WANT_DESKTOP=0
if [ "$FORCE_HEADLESS" -eq 0 ] && { [ -n "${DISPLAY:-}" ] || [ -n "${WAYLAND_DISPLAY:-}" ]; }; then
  if PATH="$PATH:/sbin:/usr/sbin" ldconfig -p 2>/dev/null | grep -q "libwebkit2gtk-4.1"; then
    WANT_DESKTOP=1
  fi
fi

if [ "$WANT_DESKTOP" -eq 1 ]; then
  ASSET="hs-prx-${VER}-linux-${ARCH}-desktop.tar.gz"
  echo "检测到 Linux 桌面环境（GTK3/WebKitGTK），将安装桌面托盘版。"
else
  ASSET="hs-prx-${VER}-linux-${ARCH}.tar.gz"
  echo "检测到纯终端/无头 Linux 环境，将安装无头服务版（内嵌完整 Web 管理界面）。"
fi

URL="$(with_mirror "https://github.com/${REPO}/releases/download/${TAG}/${ASSET}")"
echo "正在下载 ${URL}..."
fetch_url "$URL" "$TMP/$ASSET"
verify_sha256 "$TMP/$ASSET" "$TMP/SHA256SUMS.txt"
tar -xzf "$TMP/$ASSET" -C "$TMP"

PREFIX_DIR="$(dirname "$BIN_DIR")"
install_file() {
  mode="$1"
  src="$2"
  dst="$3"
  dir="$(dirname "$dst")"
  if [ -w "$dir" ] 2>/dev/null || [ ! -e "$dir" ] && mkdir -p "$dir" 2>/dev/null; then
    install -m "$mode" "$src" "$dst"
  else
    run_priv mkdir -p "$dir"
    run_priv install -m "$mode" "$src" "$dst"
  fi
}

remove_file() {
  target="$1"
  if [ -w "$(dirname "$target")" ]; then
    rm -f "$target"
  else
    run_priv rm -f "$target" || true
  fi
}

install_file 0755 "$TMP/hs-prx" "$BIN_DIR/hs-prx"
CORE_DIR="$PREFIX_DIR/lib/hs-prx"
if [ -f "$TMP/hs-prx-core" ]; then
  install_file 0755 "$TMP/hs-prx-core" "$CORE_DIR/hs-prx-core"
  # 1.11 起内置内核统一叫 hs-prx-core，删除旧文件名，避免残留旧内核。
  if [ -e "$CORE_DIR/sing-box" ]; then
    remove_file "$CORE_DIR/sing-box"
  fi
  echo "已安装内置内核：$CORE_DIR/hs-prx-core"
elif [ -f "$TMP/sing-box" ]; then
  # 1.11 之前的安装包：随附的旧版程序只认 sing-box 这个文件名，保持原名（升级到新版后会自动改名）。
  install_file 0755 "$TMP/sing-box" "$CORE_DIR/sing-box"
  echo "已安装内置内核：$CORE_DIR/sing-box"
fi
if [ -d "$TMP/rules" ]; then
  for f in "$TMP/rules/"*.srs; do
    [ -f "$f" ] || continue
    install_file 0644 "$f" "$PREFIX_DIR/share/hs-prx/rules/$(basename "$f")"
  done
  echo "已安装内置路由规则集：$PREFIX_DIR/share/hs-prx/rules"
fi
if [ "$WANT_DESKTOP" -eq 1 ]; then
  if [ -f "$TMP/hs-prx.desktop" ]; then
    mkdir -p "$HOME/.local/share/applications"
    sed "s|^Exec=.*|Exec=\"${BIN_DIR}/hs-prx\" app|" "$TMP/hs-prx.desktop" > "$HOME/.local/share/applications/hs-prx.desktop"
  fi
  if [ -f "$TMP/hs-prx.svg" ]; then
    mkdir -p "$HOME/.local/share/icons/hicolor/scalable/apps"
    install -m 0644 "$TMP/hs-prx.svg" "$HOME/.local/share/icons/hicolor/scalable/apps/hs-prx.svg"
  fi
  echo "已安装桌面版命令行：$BIN_DIR/hs-prx"
  echo "安装完成。请确保 ${BIN_DIR} 已加入 PATH，随后可直接运行：hs-prx"
  exit 0
fi

# ============================================================
# Headless Linux: Web 管理（默认仅本机）+ 防火墙（默认不改）+ systemd + 自检
# ============================================================
ENABLE_WEB=1
WEB_KEEP_EXISTING=0
# 读取现有 Web 配置（升级场景）；只取监听地址、账号与是否已设凭据，不读取也不显示密码。
EXISTING_WEB="$("$BIN_DIR/hs-prx" web info --json </dev/null 2>/dev/null || true)"
CUR_WEB_LISTEN="$(printf '%s\n' "$EXISTING_WEB" | json_get listen)"
CUR_WEB_AUTH="$(printf '%s\n' "$EXISTING_WEB" | json_get web_auth_enabled)"
CUR_WEB_USER="$(printf '%s\n' "$EXISTING_WEB" | json_get username)"
CUR_WEB_PORT="$(printf '%s\n' "$EXISTING_WEB" | json_get port)"
CUR_WEB_URLS="$(printf '%s\n' "$EXISTING_WEB" | sed -n 's/^[[:space:]]*"\(https\{0,1\}:\/\/[^"]*\)",\{0,1\}[[:space:]]*$/\1/p')"
EXISTING_WEB=""
CUR_WEB_HOST="${CUR_WEB_LISTEN%:*}"
CUR_WEB_REMOTE=0
if [ -n "$CUR_WEB_LISTEN" ] && ! is_loopback_host "$CUR_WEB_HOST"; then
  # 对外监听的配置一定带有登录凭据或 API 令牌（服务端校验），升级时不得改回本机。
  CUR_WEB_REMOTE=1
fi
if [ "$WEB_CHOICE" = "no" ]; then
  ENABLE_WEB=0
elif [ "$WEB_CHOICE" = "auto" ]; then
  # 升级场景：已配置过 Web 登录凭据或已对外监听，且未传 Web 参数时，保持原有 Web 配置不变。
  if [ "$CUR_WEB_AUTH" = "true" ] || [ "$CUR_WEB_REMOTE" -eq 1 ]; then
    WEB_KEEP_EXISTING=1
  elif [ "$INTERACTIVE" -eq 1 ]; then
    ask_tty "是否开启 Web 管理界面？（默认仅本机 127.0.0.1，经 SSH 隧道或 HTTPS 反向代理远程管理）[Y/n]: "
    case "$REPLY_TTY" in
      n|N|no|NO) ENABLE_WEB=0 ;;
    esac
  fi
fi

if [ "$ENABLE_WEB" -eq 1 ] && [ "$WEB_KEEP_EXISTING" -eq 0 ]; then
  # 密码来源优先级：--web-pass-file > --web-pass > 环境变量 HS_PRX_WEB_PASS > 交互式输入 > 自动生成。
  if [ -n "$WEB_PASS_FILE" ]; then
    if [ "$WEB_PASS_INLINE" -eq 1 ]; then
      echo "错误：--web-pass 与 --web-pass-file 只能指定一个" >&2
      exit 2
    fi
    if [ ! -r "$WEB_PASS_FILE" ]; then
      echo "错误：无法读取密码文件：$WEB_PASS_FILE" >&2
      exit 2
    fi
    WEB_PASS="$(head -n 1 "$WEB_PASS_FILE" | tr -d '\r')"
    if [ -z "$WEB_PASS" ]; then
      echo "错误：密码文件第一行为空：$WEB_PASS_FILE" >&2
      exit 2
    fi
  elif [ "$WEB_PASS_INLINE" -eq 0 ] && [ -n "$ENV_WEB_PASS" ]; then
    WEB_PASS="$ENV_WEB_PASS"
  fi
  if [ "$WEB_PASS_INLINE" -eq 1 ]; then
    echo "提示：--web-pass 会让密码留在 shell 历史与进程列表中，建议改用 --web-pass-file 或环境变量 HS_PRX_WEB_PASS。"
  fi

  if [ "$INTERACTIVE" -eq 1 ] && [ -z "$WEB_USER" ]; then
    ask_tty "请设置 Web 管理登录账号（直接回车随机生成）: "
    WEB_USER="$REPLY_TTY"
  fi
  if [ "$INTERACTIVE" -eq 1 ] && [ -z "$WEB_PASS" ]; then
    tries=0
    while [ "$tries" -lt 3 ]; do
      if ! ask_secret "请设置 Web 管理登录密码（至少 8 位，输入不回显；直接回车自动生成随机密码）: "; then
        echo "无法关闭终端回显，为避免密码显示在屏幕上，将自动生成随机密码。"
        break
      fi
      [ -z "$REPLY_SECRET" ] && break
      if [ "${#REPLY_SECRET}" -lt 8 ]; then
        echo "密码至少 8 位，请重新输入。" > /dev/tty
        tries=$((tries + 1))
        continue
      fi
      first_secret="$REPLY_SECRET"
      ask_secret "请再次输入密码确认: " || REPLY_SECRET=""
      if [ "$REPLY_SECRET" = "$first_secret" ]; then
        WEB_PASS="$first_secret"
        break
      fi
      echo "两次输入不一致，请重新输入。" > /dev/tty
      tries=$((tries + 1))
    done
    first_secret=""
    REPLY_SECRET=""
    if [ "$tries" -ge 3 ]; then
      echo "多次输入无效，将自动生成随机密码。"
    fi
  fi
fi

WEB_OK=0
WEB_LISTEN_ACTUAL=""
WEB_PORT_ACTUAL=""
WEB_USER_ACTUAL=""
WEB_PASS_SHOWN=""
WEB_PASS_NOTE=""
WEB_URLS=""
WEB_SSH_TUNNEL=""
WEB_NGINX=""
WEB_CADDY=""
WEB_1PANEL=""
if [ "$ENABLE_WEB" -eq 1 ] && [ "$WEB_KEEP_EXISTING" -eq 1 ]; then
  echo "检测到已有 Web 管理配置，保持原有监听地址与账号密码不变（如需调整：hs-prx web enable / hs-prx web passwd）。"
  if [ -n "$ENV_WEB_PASS" ]; then
    echo "提示：已有 Web 登录凭据，未使用环境变量 HS_PRX_WEB_PASS；如需改密码请执行：hs-prx web passwd --pass-stdin"
  fi
  WEB_OK=1
  WEB_LISTEN_ACTUAL="$CUR_WEB_LISTEN"
  WEB_PORT_ACTUAL="$CUR_WEB_PORT"
  WEB_USER_ACTUAL="$CUR_WEB_USER"
  WEB_URLS="$CUR_WEB_URLS"
  if [ "$CUR_WEB_AUTH" = "true" ]; then
    WEB_PASS_NOTE="沿用原有密码（忘记时执行 hs-prx web passwd 重置）"
  else
    WEB_PASS_NOTE="未设置 Web 账号密码（当前仅 API 令牌保护；需要时执行 hs-prx web passwd 设置）"
  fi
  FW_SUMMARY="保持原状（脚本未修改防火墙）"
  ENV_WEB_PASS=""
elif [ "$ENABLE_WEB" -eq 1 ]; then
  # 监听地址：显式 --web-listen 优先；否则已对外监听的保持原地址，其余一律仅本机。
  if [ -z "$WEB_LISTEN" ]; then
    WEB_LISTEN="127.0.0.1"
    if [ "$CUR_WEB_REMOTE" -eq 1 ]; then
      WEB_LISTEN="$(printf '%s' "$CUR_WEB_HOST" | tr -d '[]')"
    fi
  fi
  if ! is_loopback_host "$WEB_LISTEN"; then
    echo "警告：Web 管理将以明文 HTTP 监听 ${WEB_LISTEN}，登录密码与会话可能在网络中被窃听或篡改。"
    echo "      更安全的做法：保持默认仅本机监听，通过 SSH 隧道访问，或用 --web-domain 配合 HTTPS 反向代理。"
  fi
  echo "正在配置 Web 管理界面（监听 ${WEB_LISTEN}）..."
  set -- web enable --json --listen "$WEB_LISTEN"
  if [ -n "$WEB_PORT" ]; then
    set -- "$@" --port "$WEB_PORT"
  fi
  if [ -n "$WEB_USER" ]; then
    set -- "$@" --user "$WEB_USER"
  fi
  if [ -n "$WEB_DOMAIN" ]; then
    set -- "$@" --domain "$WEB_DOMAIN"
  fi
  # 密码只经标准输入传给 hs-prx（printf 是 shell 内建命令），任何子进程的命令行参数里都不会出现密码。
  web_rc=0
  if [ -n "$WEB_PASS" ]; then
    set -- "$@" --pass-stdin
    WEB_JSON="$(printf '%s\n' "$WEB_PASS" | "$BIN_DIR/hs-prx" "$@")" || web_rc=$?
  else
    WEB_JSON="$("$BIN_DIR/hs-prx" "$@" </dev/null)" || web_rc=$?
  fi
  if [ "$web_rc" -eq 0 ]; then
    WEB_OK=1
    WEB_LISTEN_ACTUAL="$(printf '%s\n' "$WEB_JSON" | json_get listen)"
    WEB_PORT_ACTUAL="$(printf '%s\n' "$WEB_JSON" | json_get port)"
    WEB_USER_ACTUAL="$(printf '%s\n' "$WEB_JSON" | json_get username)"
    WEB_URLS="$(printf '%s\n' "$WEB_JSON" | sed -n 's/^[[:space:]]*"\(https\{0,1\}:\/\/[^"]*\)",\{0,1\}[[:space:]]*$/\1/p')"
    WEB_SSH_TUNNEL="$(printf '%s\n' "$WEB_JSON" | json_get ssh_tunnel)"
    WEB_NGINX="$(printf '%s\n' "$WEB_JSON" | json_get nginx_snippet)"
    WEB_CADDY="$(printf '%s\n' "$WEB_JSON" | json_get caddy_snippet)"
    WEB_1PANEL="$(printf '%s\n' "$WEB_JSON" | json_get onepanel_guide)"
    if [ -n "$WEB_PASS" ]; then
      WEB_PASS_NOTE="已按你提供的值设置（不回显）"
    else
      pass_generated="$(printf '%s\n' "$WEB_JSON" | json_get password_generated)"
      if [ -z "$pass_generated" ] && [ "$CUR_WEB_AUTH" != "true" ]; then
        pass_generated="true"
      fi
      if [ "$pass_generated" = "true" ]; then
        WEB_PASS_SHOWN="$(printf '%s\n' "$WEB_JSON" | json_get password)"
      fi
      if [ -z "$WEB_PASS_SHOWN" ]; then
        WEB_PASS_NOTE="沿用原有密码（忘记时执行 hs-prx web passwd 重置）"
      fi
    fi
    if [ -n "$WEB_LISTEN_ACTUAL" ]; then
      WEB_LISTEN_HOST="${WEB_LISTEN_ACTUAL%:*}"
      if ! is_loopback_host "$WEB_LISTEN_HOST"; then
        configure_linux_firewall "$WEB_PORT_ACTUAL"
      fi
    fi
  else
    echo "警告：Web 管理配置失败（见上方错误信息），安装继续；稍后可手动执行：hs-prx web enable" >&2
  fi
  WEB_JSON=""
  WEB_PASS=""
  ENV_WEB_PASS=""
else
  echo "已按您的选择关闭 Web 管理界面（仅启用命令行与本机回环控制面）。"
  "$BIN_DIR/hs-prx" web disable --disable-ui </dev/null >/dev/null 2>&1 || true
fi

SERVICE_NOTE="未自动安装后台服务（使用 --no-service 跳过）"
SERVICE_STARTED=0
if [ "$AUTO_SERVICE" -eq 1 ]; then
  if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
    if [ "$(id -u)" -eq 0 ]; then
      if "$BIN_DIR/hs-prx" daemon install --mode serve --system </dev/null >/dev/null 2>&1; then
        SERVICE_NOTE="systemd 系统级后台服务已启动并设为开机自启（hs-prx.service）"
        SERVICE_STARTED=1
      else
        SERVICE_NOTE="systemd 服务配置未自动启动，请手动执行：hs-prx daemon install --mode serve --system"
      fi
    elif [ -n "$SUDO" ]; then
      CUR_USER="$(id -un)"
      CFG_DIR="${HS_PRX_CONFIG_DIR:-$HOME/.config/hs-prx}"
      DATA_DIR="${HS_PRX_DATA_DIR:-${XDG_DATA_HOME:-$HOME/.local/share}/hs-prx}"
      mkdir -p "$CFG_DIR" "$DATA_DIR" 2>/dev/null || true
      if $SUDO "$BIN_DIR/hs-prx" daemon install --mode serve --system --user "$CUR_USER" --config-dir "$CFG_DIR" --data-dir "$DATA_DIR" </dev/null >/dev/null 2>&1; then
        SERVICE_NOTE="systemd 系统级后台服务已启动并设为开机自启（运行用户：${CUR_USER}）"
        SERVICE_STARTED=1
      elif "$BIN_DIR/hs-prx" daemon install --mode serve </dev/null >/dev/null 2>&1; then
        SERVICE_NOTE="systemd 用户级后台服务已启动并设为自启"
        SERVICE_STARTED=1
      else
        SERVICE_NOTE="未能自动注册 systemd 服务，请手动运行：hs-prx serve（或 sudo hs-prx daemon install --mode serve --system）"
      fi
    else
      if "$BIN_DIR/hs-prx" daemon install --mode serve </dev/null >/dev/null 2>&1; then
        SERVICE_NOTE="systemd 用户级后台服务已启动并设为自启"
        SERVICE_STARTED=1
      else
        SERVICE_NOTE="当前会话无 systemd 用户总线，可手动后台运行：nohup ${BIN_DIR}/hs-prx serve >/tmp/hs-prx.log 2>&1 &"
      fi
    fi
  else
    SERVICE_NOTE="当前环境无 systemd（如容器或 Alpine OpenRC），可手动后台运行：nohup ${BIN_DIR}/hs-prx serve >/tmp/hs-prx.log 2>&1 &"
  fi
fi

# 自检：hs-prx doctor（命令不存在或发现问题都不影响安装结果，只展示）。
if [ "$SERVICE_STARTED" -eq 1 ]; then
  sleep 2
fi
echo ""
echo "------------------------------------------------------------"
echo "  自检（hs-prx doctor）"
echo "------------------------------------------------------------"
doctor_rc=0
if command -v timeout >/dev/null 2>&1; then
  DOCTOR_OUT="$(timeout 60 "$BIN_DIR/hs-prx" doctor </dev/null 2>&1)" || doctor_rc=$?
else
  DOCTOR_OUT="$("$BIN_DIR/hs-prx" doctor </dev/null 2>&1)" || doctor_rc=$?
fi
if [ "$doctor_rc" -ne 0 ] && printf '%s\n' "$DOCTOR_OUT" | grep -q 'unknown command'; then
  echo "  当前版本不支持 hs-prx doctor，已跳过自检。"
else
  printf '%s\n' "$DOCTOR_OUT"
  if [ "$doctor_rc" -ne 0 ]; then
    echo "  自检发现需要处理的项目（不影响安装结果），处理后可再次执行：hs-prx doctor"
  fi
fi

echo ""
echo "============================================================"
echo "  HS-PRX v${VER}（Linux 纯终端无头版）安装完成"
echo "============================================================"
echo "  可执行文件：${BIN_DIR}/hs-prx"
echo "  服务状态  ：${SERVICE_NOTE}"
if [ "$ENABLE_WEB" -eq 1 ] && [ "$WEB_OK" -eq 1 ]; then
  echo "  Web 监听  ：${WEB_LISTEN_ACTUAL:-未知}"
  if [ -n "$WEB_URLS" ]; then
    printf '%s\n' "$WEB_URLS" | while IFS= read -r u; do
      [ -n "$u" ] && echo "  Web 地址  ：${u}"
    done
  fi
  if [ -n "$WEB_USER_ACTUAL" ]; then
    echo "  登录账号  ：${WEB_USER_ACTUAL}"
  fi
  if [ -n "$WEB_PASS_SHOWN" ]; then
    echo "  登录密码  ：${WEB_PASS_SHOWN}"
    echo "              （自动生成，只显示这一次，请立即妥善保存；忘记时执行 hs-prx web passwd 重置）"
  elif [ -n "$WEB_PASS_NOTE" ]; then
    echo "  登录密码  ：${WEB_PASS_NOTE}"
  fi
  if is_loopback_host "${WEB_LISTEN_ACTUAL%:*}"; then
    echo "  远程访问  ：Web 仅本机可访问。在你自己的电脑上建立 SSH 隧道："
    if [ -n "$WEB_SSH_TUNNEL" ]; then
      echo "                ${WEB_SSH_TUNNEL}"
    else
      echo "                ssh -N -L ${WEB_PORT_ACTUAL}:127.0.0.1:${WEB_PORT_ACTUAL} <用户>@<服务器地址>"
    fi
    echo "              然后在浏览器打开 http://127.0.0.1:${WEB_PORT_ACTUAL}"
    if [ -z "$WEB_DOMAIN" ]; then
      echo "              或绑定域名走 HTTPS 反向代理：hs-prx web enable --domain <你的域名>"
    fi
  else
    echo "  防火墙    ：${FW_SUMMARY:-未处理}"
    echo "  云安全组  ：若部署在云服务器，请在云控制台安全组中放行 TCP 端口 ${WEB_PORT_ACTUAL}"
    echo "  安全提示  ：当前为明文 HTTP 对外监听，建议改为仅本机（hs-prx web enable --listen 127.0.0.1）+ SSH 隧道或 HTTPS 反代"
  fi
  if [ -n "$WEB_NGINX" ] || [ -n "$WEB_CADDY" ]; then
    echo "------------------------------------------------------------"
    echo "  HTTPS 反向代理（域名：${WEB_DOMAIN}）"
    if [ -n "$WEB_NGINX" ]; then
      echo "  —— Nginx 配置片段 ——"
      printf '%s\n' "$WEB_NGINX"
    fi
    if [ -n "$WEB_CADDY" ]; then
      echo "  —— Caddy 配置片段 ——"
      printf '%s\n' "$WEB_CADDY"
    fi
    if [ -n "$WEB_1PANEL" ] && detect_1panel; then
      printf '%s\n' "$WEB_1PANEL"
    fi
  fi
elif [ "$ENABLE_WEB" -eq 1 ]; then
  echo "  Web 界面  ：配置未完成，可稍后执行：hs-prx web enable"
else
  echo "  Web 界面  ：未启用（纯终端模式；后续如需开启可执行：hs-prx web enable）"
fi
echo "------------------------------------------------------------"
echo "  常用终端命令："
echo "    hs-prx web info                                 # 查看 Web 地址与登录账号（不显示密码）"
echo "    hs-prx web passwd                               # 重置 Web 登录密码（新随机密码只显示一次）"
echo "    hs-prx web passwd --user 新账号 --pass-stdin     # 修改账号，并从标准输入读入新密码"
echo "    hs-prx status                                   # 查看内核与端口状态"
echo "    hs-prx node import \"anytls://...\" --bind ep-default  # 导入节点"
echo "    hs-prx doctor                                   # 运行自检"
echo "    hs-prx daemon logs                              # 查看运行日志"
echo "============================================================"
