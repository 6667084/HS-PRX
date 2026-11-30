#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
VERSION="${VERSION:-0.1.0}"
GOARCH="${GOARCH:-$(go env GOARCH)}"
DIST_DIR="${DIST_DIR:-$ROOT_DIR/dist}"
APP_DIR="$DIST_DIR/HS-PRX.app"

mkdir -p "$APP_DIR/Contents/MacOS" "$APP_DIR/Contents/Resources"

LDFLAGS="-s -w -X github.com/6667084/HS-PRX/internal/app.Version=${VERSION} -X github.com/6667084/HS-PRX/internal/app.BuildMode=desktop"

echo "Building HS-PRX macOS desktop binary (${GOARCH})..."
(
  cd "$ROOT_DIR"
  CGO_ENABLED=1 GOOS=darwin GOARCH="$GOARCH" \
    go build -tags desktop -ldflags "$LDFLAGS" -o "$APP_DIR/Contents/MacOS/hs-prx" ./cmd/hs-prx
)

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
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>LSMinimumSystemVersion</key>
  <string>12.0</string>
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

# Ad-hoc codesign so macOS Gatekeeper / local launch runs smoothly.
if command -v codesign >/dev/null 2>&1; then
  codesign --force --deep --sign - "$APP_DIR" >/dev/null 2>&1 || true
fi

cp "$APP_DIR/Contents/MacOS/hs-prx" "$DIST_DIR/hs-prx-darwin-${GOARCH}"
tar -C "$DIST_DIR" -czf "$DIST_DIR/hs-prx-${VERSION}-darwin-${GOARCH}.tar.gz" HS-PRX.app
echo "Built: $APP_DIR"
echo "Archive: $DIST_DIR/hs-prx-${VERSION}-darwin-${GOARCH}.tar.gz"
