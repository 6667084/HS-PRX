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

verify_sha256() {
  file="$1"
  sums="$2"
  base="$(basename "$file")"
  expected="$(awk -v f="$base" '$2 == f || $2 == ("*" f) { print $1; exit }' "$sums")"
  if [ -z "$expected" ]; then
    echo "Warning: checksum entry missing for $base" >&2
    return 1
  fi
  if command -v sha256sum >/dev/null 2>&1; then
    actual="$(sha256sum "$file" | awk '{print $1}')"
  elif command -v shasum >/dev/null 2>&1; then
    actual="$(shasum -a 256 "$file" | awk '{print $1}')"
  else
    echo "Neither sha256sum nor shasum found" >&2
    return 1
  fi
  if [ "$actual" != "$expected" ]; then
    echo "SHA-256 mismatch for $base (got $actual, expected $expected)" >&2
    return 1
  fi
  echo "Verified SHA-256: $base"
}

SUMS_URL="https://github.com/${REPO}/releases/download/${TAG}/SHA256SUMS.txt"
curl -fsSL "$SUMS_URL" -o "$TMP/SHA256SUMS.txt"

if [ "$OS" = "darwin" ]; then
  ASSET="hs-prx-${VER}-darwin-${ARCH}.tar.gz"
  URL="https://github.com/${REPO}/releases/download/${TAG}/${ASSET}"
  echo "Downloading ${URL}..."
  curl -fsSL "$URL" -o "$TMP/$ASSET"
  verify_sha256 "$TMP/$ASSET" "$TMP/SHA256SUMS.txt"
  tar -xzf "$TMP/$ASSET" -C "$TMP"
  if [ ! -x "$TMP/HS-PRX.app/Contents/MacOS/hs-prx" ]; then
    echo "Invalid HS-PRX.app bundle in archive" >&2
    exit 1
  fi
  APP_DEST="/Applications/HS-PRX.app"
  if [ ! -w "/Applications" ]; then
    APP_DEST="$HOME/Applications/HS-PRX.app"
    mkdir -p "$HOME/Applications"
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
  verify_sha256 "$TMP/$ASSET" "$TMP/SHA256SUMS.txt"
  tar -xzf "$TMP/$ASSET" -C "$TMP"
  install -m 0755 "$TMP/hs-prx" "$BIN_DIR/hs-prx"
  PREFIX_DIR="$(dirname "$BIN_DIR")"
  if [ -f "$TMP/sing-box" ]; then
    mkdir -p "$PREFIX_DIR/lib/hs-prx"
    install -m 0755 "$TMP/sing-box" "$PREFIX_DIR/lib/hs-prx/sing-box"
    echo "Installed core: $PREFIX_DIR/lib/hs-prx/sing-box"
  fi
  if [ -d "$TMP/rules" ]; then
    mkdir -p "$PREFIX_DIR/share/hs-prx/rules"
    for f in "$TMP/rules/"*.srs; do
      [ -f "$f" ] || continue
      install -m 0644 "$f" "$PREFIX_DIR/share/hs-prx/rules/$(basename "$f")"
    done
    echo "Installed rules: $PREFIX_DIR/share/hs-prx/rules"
  fi
  if [ -f "$TMP/hs-prx.desktop" ]; then
    mkdir -p "$HOME/.local/share/applications"
    sed "s|^Exec=.*|Exec=\"${BIN_DIR}/hs-prx\" app|" "$TMP/hs-prx.desktop" > "$HOME/.local/share/applications/hs-prx.desktop"
  fi
  if [ -f "$TMP/hs-prx.svg" ]; then
    mkdir -p "$HOME/.local/share/icons/hicolor/scalable/apps"
    install -m 0644 "$TMP/hs-prx.svg" "$HOME/.local/share/icons/hicolor/scalable/apps/hs-prx.svg"
  fi
  echo "Installed CLI: $BIN_DIR/hs-prx"
else
  echo "Unsupported OS: $OS" >&2
  exit 1
fi

echo "Done. Ensure ${BIN_DIR} is in your PATH, then run: hs-prx"
