#!/usr/bin/env sh
set -eu

REPO="6667084/HS-PRX"
BIN_DIR="${HS_PRX_BIN_DIR:-$HOME/.local/bin}"
OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"

case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  arm64|aarch64) ARCH="arm64" ;;
  *) echo "Unsupported architecture: $ARCH" >&2; exit 1 ;;
esac

TAG="$(curl -fsSL "https://api.github.com/repos/${REPO}/releases/latest" | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)"
if [ -z "$TAG" ]; then
  echo "Failed to resolve latest release tag" >&2
  exit 1
fi
VER="${TAG#v}"

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
mkdir -p "$BIN_DIR"

if [ "$OS" = "darwin" ]; then
  ASSET="hs-prx-${VER}-darwin-${ARCH}.tar.gz"
  URL="https://github.com/${REPO}/releases/download/${TAG}/${ASSET}"
  echo "Downloading ${URL}..."
  curl -fsSL "$URL" -o "$TMP/$ASSET"
  tar -xzf "$TMP/$ASSET" -C "$TMP"
  APP_DEST="/Applications/HS-PRX.app"
  if [ ! -w "/Applications" ]; then
    APP_DEST="$HOME/Applications/HS-PRX.app"
    mkdir -p "$HOME/Applications"
  fi
  rm -rf "$APP_DEST"
  mv "$TMP/HS-PRX.app" "$APP_DEST"
  ln -sf "$APP_DEST/Contents/MacOS/hs-prx" "$BIN_DIR/hs-prx"
  echo "Installed app: $APP_DEST"
  echo "Linked CLI:    $BIN_DIR/hs-prx"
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
  echo "Downloading ${URL}..."
  curl -fsSL "$URL" -o "$TMP/$ASSET"
  tar -xzf "$TMP/$ASSET" -C "$TMP"
  install -m 0755 "$TMP/hs-prx" "$BIN_DIR/hs-prx"
  if [ -f "$TMP/hs-prx.desktop" ]; then
    mkdir -p "$HOME/.local/share/applications"
    install -m 0644 "$TMP/hs-prx.desktop" "$HOME/.local/share/applications/hs-prx.desktop"
  fi
  echo "Installed CLI: $BIN_DIR/hs-prx"
else
  echo "Unsupported OS: $OS" >&2
  exit 1
fi

echo "Done. Ensure ${BIN_DIR} is in your PATH, then run: hs-prx"
