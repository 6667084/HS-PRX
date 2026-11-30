#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
VERSION="${VERSION:-0.1.0}"
GOARCH="${GOARCH:-$(go env GOARCH)}"
DIST_DIR="${DIST_DIR:-$ROOT_DIR/dist}"
MODE="${MODE:-both}" # headless | desktop | both

mkdir -p "$DIST_DIR"

build_headless() {
  local out="$DIST_DIR/linux-headless-${GOARCH}"
  rm -rf "$out"
  mkdir -p "$out"
  local ldflags="-s -w -X github.com/6667084/HS-PRX/internal/app.Version=${VERSION} -X github.com/6667084/HS-PRX/internal/app.BuildMode=headless"
  (
    cd "$ROOT_DIR"
    CGO_ENABLED=0 GOOS=linux GOARCH="$GOARCH" \
      go build -ldflags "$ldflags" -o "$out/hs-prx" ./cmd/hs-prx
  )
  tar -C "$out" -czf "$DIST_DIR/hs-prx-${VERSION}-linux-${GOARCH}.tar.gz" hs-prx
  echo "Built: $DIST_DIR/hs-prx-${VERSION}-linux-${GOARCH}.tar.gz"
}

build_desktop() {
  local out="$DIST_DIR/linux-desktop-${GOARCH}"
  rm -rf "$out"
  mkdir -p "$out"
  local ldflags="-s -w -X github.com/6667084/HS-PRX/internal/app.Version=${VERSION} -X github.com/6667084/HS-PRX/internal/app.BuildMode=desktop"
  (
    cd "$ROOT_DIR"
    CGO_ENABLED=1 GOOS=linux GOARCH="$GOARCH" \
      go build -tags desktop -ldflags "$ldflags" -o "$out/hs-prx" ./cmd/hs-prx
  )
  cat > "$out/hs-prx.desktop" <<EOF
[Desktop Entry]
Name=HS-PRX
Comment=AnyTLS Proxy Gateway
Exec=hs-prx app
Icon=network-transmit-receive
Terminal=false
Type=Application
Categories=Network;Utility;
EOF
  tar -C "$out" -czf "$DIST_DIR/hs-prx-${VERSION}-linux-${GOARCH}-desktop.tar.gz" hs-prx hs-prx.desktop
  echo "Built: $DIST_DIR/hs-prx-${VERSION}-linux-${GOARCH}-desktop.tar.gz"
}

case "$MODE" in
  headless) build_headless ;;
  desktop)  build_desktop ;;
  both)     build_headless; build_desktop ;;
  *)        echo "invalid MODE: $MODE" >&2; exit 2 ;;
esac
