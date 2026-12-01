#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
VERSION="${VERSION:-1.2.2}"
GOARCH="${GOARCH:-amd64}"
VARIANT="${VARIANT:-headless}" # headless | desktop
DIST_DIR="${DIST_DIR:-$ROOT_DIR/dist}"
BINARY="${BINARY:-$DIST_DIR/linux-${VARIANT}-${GOARCH}/hs-prx}"

if ! command -v nfpm >/dev/null 2>&1; then
  echo "error: nfpm not found (install via 'brew install nfpm' or 'go install github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.49.0')" >&2
  exit 1
fi
if [ ! -f "$BINARY" ]; then
  echo "error: Linux binary not found at $BINARY" >&2
  exit 1
fi

case "$GOARCH" in
  amd64) RPM_ARCH="x86_64" ;;
  arm64) RPM_ARCH="aarch64" ;;
  *) echo "error: unsupported GOARCH $GOARCH" >&2; exit 2 ;;
esac

mkdir -p "$DIST_DIR"
TMP_CFG="$(mktemp)"
trap 'rm -f "$TMP_CFG"' EXIT

if [ "$VARIANT" = "desktop" ]; then
  PKG_NAME="hs-prx-desktop"
  DESC="HS-PRX AnyTLS proxy gateway and Magpie-inspired GTK3/WebKitGTK desktop tray app with ordered failover, auto-recovery, smart 3-mode routing, DNS leak protection, and independent core/rules auto-updates."
  cat > "$TMP_CFG" <<EOF
name: "${PKG_NAME}"
arch: "${GOARCH}"
platform: "linux"
version: "${VERSION}"
release: "1"
section: "net"
priority: "optional"
maintainer: "HS-PRX Maintainers <https://github.com/6667084/HS-PRX>"
description: "${DESC}"
homepage: "https://github.com/6667084/HS-PRX"
license: "MIT"
provides:
  - hs-prx
conflicts:
  - hs-prx
replaces:
  - hs-prx
overrides:
  deb:
    depends:
      - libgtk-3-0t64 | libgtk-3-0
      - libwebkit2gtk-4.1-0
  rpm:
    depends:
      - gtk3
      - "(webkit2gtk4.1 or libwebkit2gtk-4_1-0)"
contents:
  - src: "${BINARY}"
    dst: "/usr/bin/hs-prx"
    file_info:
      mode: 0755
  - src: "${ROOT_DIR}/packaging/linux/hs-prx.desktop"
    dst: "/usr/share/applications/hs-prx.desktop"
    file_info:
      mode: 0644
  - src: "${ROOT_DIR}/assets/icon.svg"
    dst: "/usr/share/icons/hicolor/scalable/apps/hs-prx.svg"
    file_info:
      mode: 0644
  - src: "${ROOT_DIR}/assets/icon-256.png"
    dst: "/usr/share/icons/hicolor/256x256/apps/hs-prx.png"
    file_info:
      mode: 0644
  - src: "${ROOT_DIR}/packaging/linux/hs-prx.service"
    dst: "/usr/lib/systemd/system/hs-prx.service"
    file_info:
      mode: 0644
  - src: "${ROOT_DIR}/packaging/linux/hs-prx-user.service"
    dst: "/usr/lib/systemd/user/hs-prx.service"
    file_info:
      mode: 0644
scripts:
  postinstall: "${ROOT_DIR}/packaging/linux/postinstall-desktop.sh"
  preremove: "${ROOT_DIR}/packaging/linux/preremove.sh"
EOF
else
  PKG_NAME="hs-prx"
  DESC="HS-PRX AnyTLS proxy gateway (CLI, Magpie-inspired local Web UI, REST/SSE API, and systemd daemon) with ordered failover, auto-recovery, smart 3-mode routing, DNS leak protection, and independent core/rules auto-updates."
  cat > "$TMP_CFG" <<EOF
name: "${PKG_NAME}"
arch: "${GOARCH}"
platform: "linux"
version: "${VERSION}"
release: "1"
section: "net"
priority: "optional"
maintainer: "HS-PRX Maintainers <https://github.com/6667084/HS-PRX>"
description: "${DESC}"
homepage: "https://github.com/6667084/HS-PRX"
license: "MIT"
conflicts:
  - hs-prx-desktop
replaces:
  - hs-prx-desktop
contents:
  - src: "${BINARY}"
    dst: "/usr/bin/hs-prx"
    file_info:
      mode: 0755
  - src: "${ROOT_DIR}/packaging/linux/hs-prx.service"
    dst: "/usr/lib/systemd/system/hs-prx.service"
    file_info:
      mode: 0644
  - src: "${ROOT_DIR}/packaging/linux/hs-prx-user.service"
    dst: "/usr/lib/systemd/user/hs-prx.service"
    file_info:
      mode: 0644
scripts:
  postinstall: "${ROOT_DIR}/packaging/linux/postinstall-headless.sh"
  preremove: "${ROOT_DIR}/packaging/linux/preremove.sh"
EOF
fi

DEB_OUT="$DIST_DIR/${PKG_NAME}_${VERSION}_${GOARCH}.deb"
RPM_OUT="$DIST_DIR/${PKG_NAME}-${VERSION}-1.${RPM_ARCH}.rpm"

nfpm package --config "$TMP_CFG" --packager deb --target "$DEB_OUT"
nfpm package --config "$TMP_CFG" --packager rpm --target "$RPM_OUT"
echo "DEB: $DEB_OUT"
echo "RPM: $RPM_OUT"
