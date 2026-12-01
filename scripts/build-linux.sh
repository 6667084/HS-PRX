#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
VERSION="${VERSION:-1.2.1}"
GOARCH="${GOARCH:-$(go env GOARCH)}"
DIST_DIR="${DIST_DIR:-$ROOT_DIR/dist}"
MODE="${MODE:-both}" # headless | desktop | both
PACKAGE="${PACKAGE:-0}" # 1 to also build .deb and .rpm via nfpm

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

  if [ "$PACKAGE" = "1" ]; then
    VERSION="$VERSION" GOARCH="$GOARCH" VARIANT="headless" BINARY="$out/hs-prx" DIST_DIR="$DIST_DIR" \
      "$ROOT_DIR/scripts/package-linux.sh"
  fi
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
  cp "$ROOT_DIR/packaging/linux/hs-prx.desktop" "$out/hs-prx.desktop"
  if [ -f "$ROOT_DIR/assets/icon.svg" ]; then
    cp "$ROOT_DIR/assets/icon.svg" "$out/hs-prx.svg"
    tar -C "$out" -czf "$DIST_DIR/hs-prx-${VERSION}-linux-${GOARCH}-desktop.tar.gz" hs-prx hs-prx.desktop hs-prx.svg
  else
    tar -C "$out" -czf "$DIST_DIR/hs-prx-${VERSION}-linux-${GOARCH}-desktop.tar.gz" hs-prx hs-prx.desktop
  fi
  echo "Built: $DIST_DIR/hs-prx-${VERSION}-linux-${GOARCH}-desktop.tar.gz"

  if [ "$PACKAGE" = "1" ]; then
    VERSION="$VERSION" GOARCH="$GOARCH" VARIANT="desktop" BINARY="$out/hs-prx" DIST_DIR="$DIST_DIR" \
      "$ROOT_DIR/scripts/package-linux.sh"
  fi
}

case "$MODE" in
  headless) build_headless ;;
  desktop)  build_desktop ;;
  both)     build_headless; build_desktop ;;
  *)        echo "invalid MODE: $MODE" >&2; exit 2 ;;
esac
