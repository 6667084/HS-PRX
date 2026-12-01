#!/usr/bin/env sh
set -eu

REPO="6667084/HS-PRX"
BIN_DIR="${HS_PRX_BIN_DIR:-$HOME/.local/bin}"
OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"

case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  arm64|aarch64) ARCH="arm64" ;;
  *) echo "不支持的 CPU 架构：$ARCH" >&2; exit 1 ;;
esac

TAG="$(curl -fsSL "https://api.github.com/repos/${REPO}/releases/latest" | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)"
if [ -z "$TAG" ]; then
  echo "获取最新版本信息失败，请检查网络连接" >&2
  exit 1
fi
VER="${TAG#v}"

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
mkdir -p "$BIN_DIR"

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
  else
    echo "未找到 sha256sum 或 shasum 校验工具" >&2
    return 1
  fi
  if [ "$actual" != "$expected" ]; then
    echo "SHA-256 校验失败：$base（实得 $actual，期望 $expected）" >&2
    return 1
  fi
  echo "SHA-256 校验通过：$base"
}

SUMS_URL="https://github.com/${REPO}/releases/download/${TAG}/SHA256SUMS.txt"
curl -fsSL "$SUMS_URL" -o "$TMP/SHA256SUMS.txt"

if [ "$OS" = "darwin" ]; then
  ASSET="hs-prx-${VER}-darwin-${ARCH}.tar.gz"
  URL="https://github.com/${REPO}/releases/download/${TAG}/${ASSET}"
  echo "正在下载 ${URL}..."
  curl -fsSL "$URL" -o "$TMP/$ASSET"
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
elif [ "$OS" = "linux" ]; then
  WANT_DESKTOP=0
  if [ -n "${DISPLAY:-}" ] || [ -n "${WAYLAND_DISPLAY:-}" ]; then
    if ldconfig -p 2>/dev/null | grep -q "libwebkit2gtk-4.1"; then
      WANT_DESKTOP=1
    fi
  fi
  if [ "$WANT_DESKTOP" = "1" ]; then
    ASSET="hs-prx-${VER}-linux-${ARCH}-desktop.tar.gz"
  else
    ASSET="hs-prx-${VER}-linux-${ARCH}.tar.gz"
  fi
  URL="https://github.com/${REPO}/releases/download/${TAG}/${ASSET}"
  echo "正在下载 ${URL}..."
  curl -fsSL "$URL" -o "$TMP/$ASSET"
  verify_sha256 "$TMP/$ASSET" "$TMP/SHA256SUMS.txt"
  tar -xzf "$TMP/$ASSET" -C "$TMP"
  install -m 0755 "$TMP/hs-prx" "$BIN_DIR/hs-prx"
  PREFIX_DIR="$(dirname "$BIN_DIR")"
  if [ -f "$TMP/sing-box" ]; then
    mkdir -p "$PREFIX_DIR/lib/hs-prx"
    install -m 0755 "$TMP/sing-box" "$PREFIX_DIR/lib/hs-prx/sing-box"
    echo "已安装内置内核：$PREFIX_DIR/lib/hs-prx/sing-box"
  fi
  if [ -d "$TMP/rules" ]; then
    mkdir -p "$PREFIX_DIR/share/hs-prx/rules"
    for f in "$TMP/rules/"*.srs; do
      [ -f "$f" ] || continue
      install -m 0644 "$f" "$PREFIX_DIR/share/hs-prx/rules/$(basename "$f")"
    done
    echo "已安装内置规则：$PREFIX_DIR/share/hs-prx/rules"
  fi
  if [ -f "$TMP/hs-prx.desktop" ]; then
    mkdir -p "$HOME/.local/share/applications"
    sed "s|^Exec=.*|Exec=\"${BIN_DIR}/hs-prx\" app|" "$TMP/hs-prx.desktop" > "$HOME/.local/share/applications/hs-prx.desktop"
  fi
  if [ -f "$TMP/hs-prx.svg" ]; then
    mkdir -p "$HOME/.local/share/icons/hicolor/scalable/apps"
    install -m 0644 "$TMP/hs-prx.svg" "$HOME/.local/share/icons/hicolor/scalable/apps/hs-prx.svg"
  fi
  echo "已安装命令行：$BIN_DIR/hs-prx"
else
  echo "不支持的操作系统：$OS" >&2
  exit 1
fi

echo "安装完成。请确保 ${BIN_DIR} 已加入 PATH，随后可直接运行：hs-prx"
