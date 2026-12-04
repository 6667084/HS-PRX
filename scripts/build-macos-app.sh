#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
VERSION="${VERSION:-1.10.2}"
GOARCH="${GOARCH:-$(go env GOARCH)}"
DIST_DIR="${DIST_DIR:-$ROOT_DIR/dist}"
APP_DIR="${APP_DIR:-$DIST_DIR/HS-PRX.app}"
CREATE_TARBALL="${CREATE_TARBALL:-1}"
BUNDLE_ASSETS="${BUNDLE_ASSETS:-1}"
SINGBOX_VERSION="${SINGBOX_VERSION:-1.14.6}"
MACOSX_DEPLOYMENT_TARGET="${MACOSX_DEPLOYMENT_TARGET:-12.0}"
export MACOSX_DEPLOYMENT_TARGET

WORK_TMP="$(mktemp -d)"
trap 'rm -rf "$WORK_TMP"' EXIT

verify_macos_minos() {
  local bin="$1"
  local expected="$2"
  local found
  found="$(otool -arch all -l "$bin" | awk '
    /cmd LC_BUILD_VERSION/ { mode="bv"; next }
    /cmd LC_VERSION_MIN_MACOSX/ { mode="vm"; next }
    mode=="bv" && /^[[:space:]]*minos[[:space:]]+/ { print $2; mode=""; next }
    mode=="vm" && /^[[:space:]]*version[[:space:]]+/ { print $2; mode=""; next }
  ')"
  if [ -z "$found" ]; then
    echo "Error: could not determine macOS minos version from $bin" >&2
    exit 1
  fi
  while IFS= read -r ver; do
    if [ "$ver" != "$expected" ] && [ "$ver" != "${expected}.0" ]; then
      echo "Error: $bin targets macOS $ver, expected $expected (set MACOSX_DEPLOYMENT_TARGET)" >&2
      exit 1
    fi
  done <<< "$found"
  echo "Verified Mach-O minos=${expected} for $bin"
}

build_icns() {
  local src_png="$ROOT_DIR/assets/icon-1024.png"
  local out_icns="$1"
  if [ ! -f "$src_png" ]; then
    echo "Warning: $src_png not found; skipping AppIcon.icns" >&2
    return 0
  fi
  if ! command -v sips >/dev/null 2>&1 || ! command -v iconutil >/dev/null 2>&1; then
    echo "Warning: sips/iconutil unavailable; skipping AppIcon.icns" >&2
    return 0
  fi
  local tmp_dir
  tmp_dir="$(mktemp -d)"
  local iconset="$tmp_dir/AppIcon.iconset"
  mkdir -p "$iconset"

  sips -z 16 16     "$src_png" --out "$iconset/icon_16x16.png" >/dev/null
  sips -z 32 32     "$src_png" --out "$iconset/icon_16x16@2x.png" >/dev/null
  sips -z 32 32     "$src_png" --out "$iconset/icon_32x32.png" >/dev/null
  sips -z 64 64     "$src_png" --out "$iconset/icon_32x32@2x.png" >/dev/null
  sips -z 128 128   "$src_png" --out "$iconset/icon_128x128.png" >/dev/null
  sips -z 256 256   "$src_png" --out "$iconset/icon_128x128@2x.png" >/dev/null
  sips -z 256 256   "$src_png" --out "$iconset/icon_256x256.png" >/dev/null
  sips -z 512 512   "$src_png" --out "$iconset/icon_256x256@2x.png" >/dev/null
  sips -z 512 512   "$src_png" --out "$iconset/icon_512x512.png" >/dev/null
  cp "$src_png" "$iconset/icon_512x512@2x.png"

  iconutil -c icns "$iconset" -o "$out_icns"
  rm -rf "$tmp_dir"
}

rm -rf "$APP_DIR"
mkdir -p "$APP_DIR/Contents/MacOS" "$APP_DIR/Contents/Resources"

LDFLAGS="-s -w -X github.com/6667084/HS-PRX/internal/app.Version=${VERSION} -X github.com/6667084/HS-PRX/internal/app.BuildMode=desktop"

if [ "$GOARCH" = "universal" ]; then
  echo "Building HS-PRX macOS universal desktop binary (arm64 + amd64, minOS ${MACOSX_DEPLOYMENT_TARGET})..."
  TMP_BIN="$WORK_TMP/bin"
  mkdir -p "$TMP_BIN"
  (
    cd "$ROOT_DIR"
    MACOSX_DEPLOYMENT_TARGET="$MACOSX_DEPLOYMENT_TARGET" \
      CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 \
      CGO_CFLAGS="-arch arm64 -mmacosx-version-min=${MACOSX_DEPLOYMENT_TARGET} -O2" \
      CGO_LDFLAGS="-arch arm64 -mmacosx-version-min=${MACOSX_DEPLOYMENT_TARGET}" \
      go build -trimpath -tags desktop -ldflags "$LDFLAGS" -o "$TMP_BIN/hs-prx-arm64" ./cmd/hs-prx
    MACOSX_DEPLOYMENT_TARGET="$MACOSX_DEPLOYMENT_TARGET" \
      CGO_ENABLED=1 GOOS=darwin GOARCH=amd64 \
      CGO_CFLAGS="-arch x86_64 -mmacosx-version-min=${MACOSX_DEPLOYMENT_TARGET} -O2" \
      CGO_LDFLAGS="-arch x86_64 -mmacosx-version-min=${MACOSX_DEPLOYMENT_TARGET}" \
      go build -trimpath -tags desktop -ldflags "$LDFLAGS" -o "$TMP_BIN/hs-prx-amd64" ./cmd/hs-prx
  )
  lipo -create -output "$APP_DIR/Contents/MacOS/hs-prx" "$TMP_BIN/hs-prx-arm64" "$TMP_BIN/hs-prx-amd64"
else
  echo "Building HS-PRX macOS desktop binary (${GOARCH}, minOS ${MACOSX_DEPLOYMENT_TARGET})..."
  C_ARCH="$GOARCH"
  if [ "$GOARCH" = "amd64" ]; then
    C_ARCH="x86_64"
  fi
  (
    cd "$ROOT_DIR"
    MACOSX_DEPLOYMENT_TARGET="$MACOSX_DEPLOYMENT_TARGET" \
      CGO_ENABLED=1 GOOS=darwin GOARCH="$GOARCH" \
      CGO_CFLAGS="-arch ${C_ARCH} -mmacosx-version-min=${MACOSX_DEPLOYMENT_TARGET} -O2" \
      CGO_LDFLAGS="-arch ${C_ARCH} -mmacosx-version-min=${MACOSX_DEPLOYMENT_TARGET}" \
      go build -trimpath -tags desktop -ldflags "$LDFLAGS" -o "$APP_DIR/Contents/MacOS/hs-prx" ./cmd/hs-prx
  )
fi

verify_macos_minos "$APP_DIR/Contents/MacOS/hs-prx" "$MACOSX_DEPLOYMENT_TARGET"

if [ "$BUNDLE_ASSETS" = "1" ]; then
  mkdir -p "$APP_DIR/Contents/Resources/rules"
  if [ "$GOARCH" = "universal" ]; then
    TARGET_OS=darwin TARGET_ARCH=arm64 SINGBOX_VERSION="$SINGBOX_VERSION" OUT_DIR="$WORK_TMP/bundled-arm64" \
      "$ROOT_DIR/scripts/fetch-bundled-assets.sh"
    TARGET_OS=darwin TARGET_ARCH=amd64 SINGBOX_VERSION="$SINGBOX_VERSION" OUT_DIR="$WORK_TMP/bundled-amd64" \
      "$ROOT_DIR/scripts/fetch-bundled-assets.sh"
    lipo -create -output "$APP_DIR/Contents/MacOS/hs-prx-core" \
      "$WORK_TMP/bundled-arm64/hs-prx-core" "$WORK_TMP/bundled-amd64/hs-prx-core"
    chmod 0755 "$APP_DIR/Contents/MacOS/hs-prx-core"
    cp "$WORK_TMP/bundled-arm64/rules/"*.srs "$APP_DIR/Contents/Resources/rules/"
    cp "$WORK_TMP/bundled-arm64/THIRD_PARTY_NOTICES.txt" "$APP_DIR/Contents/Resources/THIRD_PARTY_NOTICES.txt"
  else
    TARGET_OS=darwin TARGET_ARCH="$GOARCH" SINGBOX_VERSION="$SINGBOX_VERSION" OUT_DIR="$WORK_TMP/bundled-${GOARCH}" \
      "$ROOT_DIR/scripts/fetch-bundled-assets.sh"
    install -m 0755 "$WORK_TMP/bundled-${GOARCH}/hs-prx-core" "$APP_DIR/Contents/MacOS/hs-prx-core"
    cp "$WORK_TMP/bundled-${GOARCH}/rules/"*.srs "$APP_DIR/Contents/Resources/rules/"
    cp "$WORK_TMP/bundled-${GOARCH}/THIRD_PARTY_NOTICES.txt" "$APP_DIR/Contents/Resources/THIRD_PARTY_NOTICES.txt"
  fi
fi

build_icns "$APP_DIR/Contents/Resources/AppIcon.icns"

cat > "$APP_DIR/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key>
  <string>HS-PRX</string>
  <key>CFBundleDisplayName</key>
  <string>HS-PRX</string>
  <key>CFBundleIdentifier</key>
  <string>io.hsprx.desktop</string>
  <key>CFBundleVersion</key>
  <string>${VERSION}</string>
  <key>CFBundleShortVersionString</key>
  <string>${VERSION}</string>
  <key>CFBundleExecutable</key>
  <string>hs-prx</string>
  <key>CFBundleIconFile</key>
  <string>AppIcon</string>
  <key>CFBundleInfoDictionaryVersion</key>
  <string>6.0</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>NSPrincipalClass</key>
  <string>NSApplication</string>
  <key>LSApplicationCategoryType</key>
  <string>public.app-category.utilities</string>
  <key>LSMinimumSystemVersion</key>
  <string>${MACOSX_DEPLOYMENT_TARGET}</string>
  <key>LSUIElement</key>
  <true/>
  <key>NSUserNotificationAlertStyle</key>
  <string>alert</string>
  <key>NSHighResolutionCapable</key>
  <true/>
  <key>NSAppTransportSecurity</key>
  <dict>
    <key>NSAllowsLocalNetworking</key>
    <true/>
  </dict>
</dict>
</plist>
EOF

# Validate Info.plist and ad-hoc codesign so macOS Gatekeeper / local launch runs smoothly.
if command -v plutil >/dev/null 2>&1; then
  plutil -lint "$APP_DIR/Contents/Info.plist" >/dev/null
fi
if command -v codesign >/dev/null 2>&1; then
  if [ -f "$APP_DIR/Contents/MacOS/hs-prx-core" ]; then
    codesign --force --sign - "$APP_DIR/Contents/MacOS/hs-prx-core"
  fi
  codesign --force --deep --sign - "$APP_DIR"
  codesign --verify --deep --strict "$APP_DIR"
fi

if [ "$CREATE_TARBALL" = "1" ] && [ "$GOARCH" != "universal" ]; then
  mkdir -p "$DIST_DIR"
  tar -C "$(dirname "$APP_DIR")" -czf "$DIST_DIR/hs-prx-${VERSION}-darwin-${GOARCH}.tar.gz" "$(basename "$APP_DIR")"
  echo "Archive: $DIST_DIR/hs-prx-${VERSION}-darwin-${GOARCH}.tar.gz"
fi
echo "Built: $APP_DIR"
