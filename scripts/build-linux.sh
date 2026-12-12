#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
VERSION="${VERSION:-1.14.1}"
GOARCH="${GOARCH:-$(go env GOARCH)}"
DIST_DIR="${DIST_DIR:-$ROOT_DIR/dist}"
MODE="${MODE:-both}" # headless | desktop | both
PACKAGE="${PACKAGE:-0}" # 1 to also build .deb and .rpm via nfpm
BUNDLE_ASSETS="${BUNDLE_ASSETS:-1}"
SINGBOX_VERSION="${SINGBOX_VERSION:-1.14.6}"

mkdir -p "$DIST_DIR"

BUNDLED_DIR=""
if [ "$BUNDLE_ASSETS" = "1" ]; then
  BUNDLED_DIR="$DIST_DIR/.bundled-linux-${GOARCH}"
  rm -rf "$BUNDLED_DIR"
  TARGET_OS=linux TARGET_ARCH="$GOARCH" SINGBOX_VERSION="$SINGBOX_VERSION" OUT_DIR="$BUNDLED_DIR" \
    "$ROOT_DIR/scripts/fetch-bundled-assets.sh"
fi

copy_bundled_to_stage() {
  local stage="$1"
  if [ -n "$BUNDLED_DIR" ] && [ -f "$BUNDLED_DIR/hs-prx-core" ]; then
    install -m 0755 "$BUNDLED_DIR/hs-prx-core" "$stage/hs-prx-core"
    mkdir -p "$stage/rules"
    cp "$BUNDLED_DIR/rules/"*.srs "$stage/rules/"
    cp "$BUNDLED_DIR/THIRD_PARTY_NOTICES.txt" "$stage/THIRD_PARTY_NOTICES.txt"
  fi
}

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
  copy_bundled_to_stage "$out"
  local tar_items=(hs-prx)
  if [ -f "$out/hs-prx-core" ]; then
    tar_items+=(hs-prx-core rules THIRD_PARTY_NOTICES.txt)
  fi
  tar -C "$out" -czf "$DIST_DIR/hs-prx-${VERSION}-linux-${GOARCH}.tar.gz" "${tar_items[@]}"
  echo "Built: $DIST_DIR/hs-prx-${VERSION}-linux-${GOARCH}.tar.gz"

  if [ "$PACKAGE" = "1" ]; then
    VERSION="$VERSION" GOARCH="$GOARCH" VARIANT="headless" BINARY="$out/hs-prx" BUNDLED_DIR="$BUNDLED_DIR" DIST_DIR="$DIST_DIR" \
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
  copy_bundled_to_stage "$out"
  local tar_items=(hs-prx hs-prx.desktop)
  if [ -f "$ROOT_DIR/assets/icon.svg" ]; then
    cp "$ROOT_DIR/assets/icon.svg" "$out/hs-prx.svg"
    tar_items+=(hs-prx.svg)
  fi
  if [ -f "$out/hs-prx-core" ]; then
    tar_items+=(hs-prx-core rules THIRD_PARTY_NOTICES.txt)
  fi
  tar -C "$out" -czf "$DIST_DIR/hs-prx-${VERSION}-linux-${GOARCH}-desktop.tar.gz" "${tar_items[@]}"
  echo "Built: $DIST_DIR/hs-prx-${VERSION}-linux-${GOARCH}-desktop.tar.gz"

  if [ "$PACKAGE" = "1" ]; then
    VERSION="$VERSION" GOARCH="$GOARCH" VARIANT="desktop" BINARY="$out/hs-prx" BUNDLED_DIR="$BUNDLED_DIR" DIST_DIR="$DIST_DIR" \
      "$ROOT_DIR/scripts/package-linux.sh"
  fi
}

case "$MODE" in
  headless) build_headless ;;
  desktop)  build_desktop ;;
  both)     build_headless; build_desktop ;;
  *)        echo "invalid MODE: $MODE" >&2; exit 2 ;;
esac
