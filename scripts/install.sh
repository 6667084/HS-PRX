#!/usr/bin/env sh
set -eu

REPO="6667084/HS-PRX"
OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"

FORCE_HEADLESS=0
WEB_CHOICE="auto"   # auto | yes | no
WEB_PORT="0"
WEB_USER=""
WEB_PASS=""
AUTO_FIREWALL=1
AUTO_SERVICE=1
GITHUB_MIRROR="${HS_PRX_GITHUB_MIRROR:-}"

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
    --web-port)
      if [ "$#" -lt 2 ]; then
        echo "错误：--web-port 需要指定端口号（0 表示随机）" >&2
        exit 2
      fi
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
      if [ "$#" -lt 2 ]; then
        echo "错误：--web-user 需要提供登录用户名" >&2
        exit 2
      fi
      WEB_USER="$2"
      WEB_CHOICE="yes"
      shift 2
      ;;
    --web-user=*)
      WEB_USER="${1#*=}"
      WEB_CHOICE="yes"
      shift
      ;;
    --web-pass)
      if [ "$#" -lt 2 ]; then
        echo "错误：--web-pass 需要提供登录密码（至少 4 位）" >&2
        exit 2
      fi
      WEB_PASS="$2"
      WEB_CHOICE="yes"
      shift 2
      ;;
    --web-pass=*)
      WEB_PASS="${1#*=}"
      WEB_CHOICE="yes"
      shift
      ;;
    --no-firewall)
      AUTO_FIREWALL=0
      shift
      ;;
    --no-service)
      AUTO_SERVICE=0
      shift
      ;;
    --mirror)
      if [ "$#" -lt 2 ]; then
        echo "错误：--mirror 需要提供 https:// 镜像前缀" >&2
        exit 2
      fi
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

选项（Linux 专项支持）：
  --headless          强制按纯终端无头服务模式安装
  --with-web / --web  开启可选的远程 Web 管理界面（默认随机端口 + 账号密码身份验证）
  --no-web            不开启 Web 管理界面（仅纯命令行 / 本机 API 模式）
  --web-port <PORT>   指定 Web 管理端口（默认 0，自动分配 20000-59999 随机空闲端口）
  --web-user <USER>   指定 Web 管理登录账号（默认 admin，可随时修改）
  --web-pass <PASS>   指定 Web 管理登录密码（留空则自动生成高强度随机密码，可随时修改）
  --no-firewall       跳过自动放行系统防火墙端口，仅输出手动放行命令提示
  --no-service        仅安装程序文件，不自动安装或启动 systemd 后台服务
  --mirror <URL>      指定 GitHub 下载镜像前缀（如 https://gh-proxy.com/）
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

# Privilege helper (root directly or passwordless/interactive sudo)
SUDO=""
if [ "$(id -u)" -ne 0 ] && command -v sudo >/dev/null 2>&1; then
  SUDO="sudo"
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
    echo "SHA-256 校验失败：$base（实得 $actual，期望 $expected）" >&2
    return 1
  fi
  echo "SHA-256 校验通过：$base"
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
# Linux: Firewall detection, safe port opening & user guidance
# ============================================================
FW_SUMMARY=""
configure_linux_firewall() {
  port="$1"
  if [ -z "$port" ] || [ "$port" = "0" ]; then
    return 0
  fi

  # 1) UFW (Ubuntu / Debian)
  if command -v ufw >/dev/null 2>&1; then
    ufw_status="$(run_priv ufw status 2>/dev/null || ufw status 2>/dev/null || true)"
    if printf '%s' "$ufw_status" | grep -qi "Status: active"; then
      if [ "$AUTO_FIREWALL" -eq 1 ] && { [ "$(id -u)" -eq 0 ] || [ -n "$SUDO" ]; }; then
        echo "检测到活跃防火墙：ufw，正在自动放行 Web 管理端口 ${port}/tcp..."
        if run_priv ufw allow "${port}/tcp" comment "HS-PRX Web UI" >/dev/null 2>&1 || run_priv ufw allow "${port}/tcp" >/dev/null 2>&1; then
          FW_SUMMARY="ufw 已自动放行 TCP 端口 ${port}"
          echo "已放行：ufw allow ${port}/tcp"
          return 0
        fi
      fi
      FW_SUMMARY="检测到 ufw 防火墙已启用，请手动执行：sudo ufw allow ${port}/tcp"
      return 0
    fi
  fi

  # 2) firewalld (RHEL / CentOS / Rocky / Alma / Fedora / openSUSE)
  if command -v firewall-cmd >/dev/null 2>&1; then
    if run_priv firewall-cmd --state >/dev/null 2>&1 || firewall-cmd --state >/dev/null 2>&1; then
      if [ "$AUTO_FIREWALL" -eq 1 ] && { [ "$(id -u)" -eq 0 ] || [ -n "$SUDO" ]; }; then
        echo "检测到活跃防火墙：firewalld，正在自动放行 Web 管理端口 ${port}/tcp..."
        if run_priv firewall-cmd --permanent --add-port="${port}/tcp" >/dev/null 2>&1 && run_priv firewall-cmd --reload >/dev/null 2>&1; then
          FW_SUMMARY="firewalld 已自动放行 TCP 端口 ${port}（已永久保存并重载）"
          echo "已放行：firewall-cmd --permanent --add-port=${port}/tcp && firewall-cmd --reload"
          return 0
        fi
      fi
      FW_SUMMARY="检测到 firewalld 正在运行，请手动执行：sudo firewall-cmd --permanent --add-port=${port}/tcp && sudo firewall-cmd --reload"
      return 0
    fi
  fi

  # 3) nftables (custom rulesets — guide user instead of blindly mutating unknown chains)
  if command -v nft >/dev/null 2>&1; then
    nft_out="$(run_priv nft list ruleset 2>/dev/null || true)"
    if printf '%s' "$nft_out" | grep -qiE "policy drop|reject"; then
      FW_SUMMARY="检测到自定义 nftables 防火墙策略（含 drop/reject），为避免影响现有网络规则未自动修改，请按您的表/链名称手动放行 TCP 端口 ${port}（例：sudo nft add rule inet filter input tcp dport ${port} accept）"
      return 0
    fi
  fi

  # 4) iptables (custom rulesets — guide user safely)
  if command -v iptables >/dev/null 2>&1; then
    ipt_out="$(run_priv iptables -S INPUT 2>/dev/null || true)"
    if printf '%s' "$ipt_out" | grep -qiE "^-P INPUT (DROP|REJECT)|-j (DROP|REJECT)"; then
      FW_SUMMARY="检测到自定义 iptables 入站限制规则，为避免影响现有防火墙编排未自动修改，请手动执行：sudo iptables -I INPUT -p tcp --dport ${port} -j ACCEPT（并按发行版保存规则）"
      return 0
    fi
  fi

  FW_SUMMARY="未检测到拦截入站的本机防火墙（如系统后续开启防火墙，请放行 TCP 端口 ${port}）"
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
  if ldconfig -p 2>/dev/null | grep -q "libwebkit2gtk-4.1"; then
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

install_file 0755 "$TMP/hs-prx" "$BIN_DIR/hs-prx"
if [ -f "$TMP/sing-box" ]; then
  install_file 0755 "$TMP/sing-box" "$PREFIX_DIR/lib/hs-prx/sing-box"
  echo "已安装内置内核：$PREFIX_DIR/lib/hs-prx/sing-box"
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
# Headless Linux: Optional Web UI (Random Port + User/Pass Auth) + Firewall + Systemd
# ============================================================
ENABLE_WEB=1
if [ "$WEB_CHOICE" = "no" ]; then
  ENABLE_WEB=0
elif [ "$WEB_CHOICE" = "auto" ]; then
  if [ -t 0 ] && [ -r /dev/tty ]; then
    printf "是否开启可选的远程 Web 管理界面？（默认随机端口 + 账号密码身份验证）[Y/n]: " > /dev/tty
    IFS= read -r ans < /dev/tty || ans=""
    case "$ans" in
      n|N|no|NO)
        ENABLE_WEB=0
        ;;
      *)
        ENABLE_WEB=1
        if [ -z "$WEB_USER" ]; then
          printf "请设置 Web 管理登录账号（直接回车使用默认 admin）: " > /dev/tty
          IFS= read -r in_user < /dev/tty || in_user=""
          [ -n "$in_user" ] && WEB_USER="$in_user"
        fi
        if [ -z "$WEB_PASS" ]; then
          printf "请设置 Web 管理登录密码（至少 4 位，直接回车自动生成高强度随机密码）: " > /dev/tty
          IFS= read -r in_pass < /dev/tty || in_pass=""
          [ -n "$in_pass" ] && WEB_PASS="$in_pass"
        fi
        ;;
    esac
  fi
fi

WEB_PORT_ACTUAL=""
WEB_USER_ACTUAL=""
WEB_PASS_ACTUAL=""
WEB_URLS=""
if [ "$ENABLE_WEB" -eq 1 ]; then
  echo "正在为纯终端无头模式配置 Web 管理界面（随机端口 + 账号密码认证）..."
  set -- web enable --listen 0.0.0.0 --port "$WEB_PORT" --json
  if [ -n "$WEB_USER" ]; then
    set -- "$@" --user "$WEB_USER"
  fi
  if [ -n "$WEB_PASS" ]; then
    set -- "$@" --pass "$WEB_PASS"
  fi
  WEB_JSON="$("$BIN_DIR/hs-prx" "$@")"
  WEB_PORT_ACTUAL="$(printf '%s\n' "$WEB_JSON" | sed -n 's/.*"port"[[:space:]]*:[[:space:]]*\([0-9][0-9]*\).*/\1/p' | head -n 1)"
  WEB_USER_ACTUAL="$(printf '%s\n' "$WEB_JSON" | sed -n 's/.*"username"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)"
  WEB_PASS_ACTUAL="$(printf '%s\n' "$WEB_JSON" | sed -n 's/.*"password"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)"
  WEB_URLS="$(printf '%s\n' "$WEB_JSON" | sed -n 's/^[[:space:]]*"\(http:\/\/[^"]*\)".*/\1/p')"
  if [ -n "$WEB_PORT_ACTUAL" ]; then
    configure_linux_firewall "$WEB_PORT_ACTUAL"
  fi
else
  echo "已按您的选择关闭 Web 管理界面（仅启用命令行与本机回环控制面）。"
  "$BIN_DIR/hs-prx" web disable --disable-ui >/dev/null 2>&1 || true
fi

SERVICE_NOTE="未自动安装后台服务（使用 --no-service 跳过）"
if [ "$AUTO_SERVICE" -eq 1 ]; then
  if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
    if [ "$(id -u)" -eq 0 ]; then
      if "$BIN_DIR/hs-prx" daemon install --mode serve --system >/dev/null 2>&1; then
        SERVICE_NOTE="systemd 系统级后台服务已启动并设为开机自启（hs-prx.service）"
      else
        SERVICE_NOTE="systemd 服务配置未自动启动，请手动执行：hs-prx daemon install --mode serve --system"
      fi
    elif [ -n "$SUDO" ]; then
      CUR_USER="$(id -un)"
      CFG_DIR="${HS_PRX_CONFIG_DIR:-$HOME/.config/hs-prx}"
      DATA_DIR="${HS_PRX_DATA_DIR:-$HOME/.local/share/hs-prx}"
      if $SUDO "$BIN_DIR/hs-prx" daemon install --mode serve --system --user "$CUR_USER" --config-dir "$CFG_DIR" --data-dir "$DATA_DIR" >/dev/null 2>&1; then
        SERVICE_NOTE="systemd 系统级后台服务已启动并设为开机自启（运行用户：${CUR_USER}）"
      elif "$BIN_DIR/hs-prx" daemon install --mode serve >/dev/null 2>&1; then
        SERVICE_NOTE="systemd 用户级后台服务已启动并设为自启"
      else
        SERVICE_NOTE="未能自动注册 systemd 服务，请手动运行：hs-prx serve（或 sudo hs-prx daemon install --mode serve --system）"
      fi
    else
      if "$BIN_DIR/hs-prx" daemon install --mode serve >/dev/null 2>&1; then
        SERVICE_NOTE="systemd 用户级后台服务已启动并设为自启"
      else
        SERVICE_NOTE="当前会话无 systemd 用户总线，可手动后台运行：nohup ${BIN_DIR}/hs-prx serve >/tmp/hs-prx.log 2>&1 &"
      fi
    fi
  else
    SERVICE_NOTE="当前环境无 systemd（如容器或 Alpine OpenRC），可手动后台运行：nohup ${BIN_DIR}/hs-prx serve >/tmp/hs-prx.log 2>&1 &"
  fi
fi

echo ""
echo "============================================================"
echo "  HS-PRX v${VER}（Linux 纯终端无头版）安装完成"
echo "============================================================"
echo "  可执行文件：${BIN_DIR}/hs-prx"
echo "  服务状态  ：${SERVICE_NOTE}"
if [ "$ENABLE_WEB" -eq 1 ] && [ -n "$WEB_PORT_ACTUAL" ]; then
  echo "  Web 端口  ：${WEB_PORT_ACTUAL}（随机分配，界面与桌面版一致）"
  if [ -n "$WEB_URLS" ]; then
    printf '%s\n' "$WEB_URLS" | while IFS= read -r u; do
      [ -n "$u" ] && echo "  Web 地址  ：${u}"
    done
  else
    echo "  Web 地址  ：http://<服务器IP>:${WEB_PORT_ACTUAL}"
  fi
  if [ -n "$WEB_USER_ACTUAL" ]; then
    echo "  登录账号  ：${WEB_USER_ACTUAL}"
  fi
  if [ -n "$WEB_PASS_ACTUAL" ]; then
    echo "  登录密码  ：${WEB_PASS_ACTUAL}"
  fi
  echo "  防火墙    ：${FW_SUMMARY}"
  echo "  云安全组  ：若部署在云服务器（阿里云/腾讯云/AWS/GCP/甲骨文等），"
  echo "              请务必在云控制台安全组中放行 TCP 端口 ${WEB_PORT_ACTUAL}！"
else
  echo "  Web 界面  ：未启用（纯终端模式；后续如需开启可执行：hs-prx web enable）"
fi
echo "------------------------------------------------------------"
echo "  常用终端命令："
echo "    hs-prx web info                                 # 随时查看 Web 地址与登录账号密码"
echo "    hs-prx web passwd --user 新账号 --pass 新密码   # 随时修改 Web 登录账号与密码"
echo "    hs-prx status                                   # 查看内核与端口状态"
echo "    hs-prx node import \"anytls://...\" --bind ep-default  # 导入节点"
echo "    hs-prx daemon logs                              # 查看运行日志"
echo "============================================================"
