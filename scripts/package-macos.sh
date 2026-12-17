#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
VERSION="${VERSION:-1.16.1}"
DIST_DIR="${DIST_DIR:-$ROOT_DIR/dist}"
ARCH_ONLY="${ARCH_ONLY:-}" # Optional: arm64 | amd64 to build only a single-arch .dmg + .tar.gz
BUNDLE_ASSETS="${BUNDLE_ASSETS:-1}"
SINGBOX_VERSION="${SINGBOX_VERSION:-1.14.6}"
MACOSX_DEPLOYMENT_TARGET="${MACOSX_DEPLOYMENT_TARGET:-12.0}"
export MACOSX_DEPLOYMENT_TARGET BUNDLE_ASSETS SINGBOX_VERSION

mkdir -p "$DIST_DIR"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

create_dmg() {
  local app_path="$1"
  local dmg_path="$2"
  local vol_name="HS-PRX ${VERSION}"
  local stage
  stage="$WORK/dmg-$(basename "$dmg_path" .dmg)"
  rm -rf "$stage" "$dmg_path"
  mkdir -p "$stage"

  cp -R "$app_path" "$stage/HS-PRX.app"
  ln -s /Applications "$stage/Applications"

  # Explicitly size the DMG with headroom (+64 MiB) so macOS 15 hdiutil never hits
  # "No space left on device" when auto-sizing near an HFS+/APFS block boundary.
  local stage_mb size_mb
  stage_mb="$(du -sm "$stage" | awk '{print $1}')"
  size_mb=$(( stage_mb + 64 ))

  local attempt=1
  while true; do
    if hdiutil create \
      -volname "$vol_name" \
      -srcfolder "$stage" \
      -size "${size_mb}m" \
      -ov \
      -format UDZO \
      "$dmg_path" >/dev/null; then
      break
    fi
    if [ "$attempt" -ge 5 ]; then
      echo "Error: hdiutil create failed for $dmg_path after ${attempt} attempts" >&2
      exit 1
    fi
    echo "hdiutil busy for $dmg_path (attempt ${attempt}/5), retrying in 3s..." >&2
    rm -f "$dmg_path"
    attempt=$((attempt + 1))
    sleep 3
  done
  rm -rf "$stage"
  echo "DMG: $dmg_path"
}

create_pkg() {
  local app_path="$1"
  local pkg_path="$2"
  local pkg_work="$WORK/pkg"
  local pkg_root="$pkg_work/root"
  local pkg_scripts="$pkg_work/scripts"
  rm -rf "$pkg_work" "$pkg_path"
  mkdir -p "$pkg_root/Applications" "$pkg_scripts"

  cp -R "$app_path" "$pkg_root/Applications/HS-PRX.app"

  cat > "$pkg_scripts/postinstall" <<'EOF'
#!/bin/sh
set -e
mkdir -p /usr/local/bin
ln -sf /Applications/HS-PRX.app/Contents/MacOS/hs-prx /usr/local/bin/hs-prx
exit 0
EOF
  chmod 0755 "$pkg_scripts/postinstall"

  # Prevent macOS Installer from relocating HS-PRX.app to another path on disk.
  pkgbuild --analyze --root "$pkg_root" "$pkg_work/components.plist" >/dev/null
  /usr/libexec/PlistBuddy -c "Set :0:BundleIsRelocatable false" "$pkg_work/components.plist"

  pkgbuild \
    --root "$pkg_root" \
    --component-plist "$pkg_work/components.plist" \
    --scripts "$pkg_scripts" \
    --identifier "io.hsprx.desktop" \
    --version "$VERSION" \
    --install-location "/" \
    "$pkg_work/HS-PRX-component.pkg" >/dev/null

  cat > "$pkg_work/distribution.xml" <<EOF
<?xml version="1.0" encoding="utf-8"?>
<installer-gui-script minSpecVersion="2">
  <title>HS-PRX ${VERSION}</title>
  <options customize="never" require-scripts="false" hostArchitectures="arm64,x86_64"/>
  <volume-check>
    <allowed-os-versions>
      <os-version min="${MACOSX_DEPLOYMENT_TARGET}"/>
    </allowed-os-versions>
  </volume-check>
  <choices-outline>
    <line choice="io.hsprx.desktop"/>
  </choices-outline>
  <choice id="io.hsprx.desktop" title="HS-PRX">
    <pkg-ref id="io.hsprx.desktop"/>
  </choice>
  <pkg-ref id="io.hsprx.desktop" version="${VERSION}" onConclusion="none">HS-PRX-component.pkg</pkg-ref>
</installer-gui-script>
EOF

  productbuild \
    --distribution "$pkg_work/distribution.xml" \
    --package-path "$pkg_work" \
    "$pkg_path" >/dev/null
  echo "PKG: $pkg_path"
}

# 1. Build arm64 and/or amd64 .app bundles + .tar.gz archives (used by install.sh).
ARM_APP="$WORK/arm64/HS-PRX.app"
AMD_APP="$WORK/amd64/HS-PRX.app"
UNI_APP="$DIST_DIR/HS-PRX.app"

if [ "$ARCH_ONLY" = "arm64" ]; then
  VERSION="$VERSION" GOARCH=arm64 DIST_DIR="$DIST_DIR" APP_DIR="$ARM_APP" CREATE_TARBALL=1 \
    "$ROOT_DIR/scripts/build-macos-app.sh"
  create_dmg "$ARM_APP" "$DIST_DIR/HS-PRX-${VERSION}-macos-arm64.dmg"
  exit 0
elif [ "$ARCH_ONLY" = "amd64" ]; then
  VERSION="$VERSION" GOARCH=amd64 DIST_DIR="$DIST_DIR" APP_DIR="$AMD_APP" CREATE_TARBALL=1 \
    "$ROOT_DIR/scripts/build-macos-app.sh"
  create_dmg "$AMD_APP" "$DIST_DIR/HS-PRX-${VERSION}-macos-amd64.dmg"
  exit 0
fi

VERSION="$VERSION" GOARCH=arm64 DIST_DIR="$DIST_DIR" APP_DIR="$ARM_APP" CREATE_TARBALL=1 \
  "$ROOT_DIR/scripts/build-macos-app.sh"
VERSION="$VERSION" GOARCH=amd64 DIST_DIR="$DIST_DIR" APP_DIR="$AMD_APP" CREATE_TARBALL=1 \
  "$ROOT_DIR/scripts/build-macos-app.sh"

# 2. Assemble Universal .app (Apple Silicon + Intel) by combining arm64 + amd64 via lipo.
rm -rf "$UNI_APP"
cp -R "$ARM_APP" "$UNI_APP"
lipo -create -output "$UNI_APP/Contents/MacOS/hs-prx" \
  "$ARM_APP/Contents/MacOS/hs-prx" \
  "$AMD_APP/Contents/MacOS/hs-prx"
if [ -f "$ARM_APP/Contents/MacOS/hs-prx-core" ] && [ -f "$AMD_APP/Contents/MacOS/hs-prx-core" ]; then
  lipo -create -output "$UNI_APP/Contents/MacOS/hs-prx-core" \
    "$ARM_APP/Contents/MacOS/hs-prx-core" \
    "$AMD_APP/Contents/MacOS/hs-prx-core"
  chmod 0755 "$UNI_APP/Contents/MacOS/hs-prx-core"
fi
if command -v codesign >/dev/null 2>&1; then
  if [ -f "$UNI_APP/Contents/MacOS/hs-prx-core" ]; then
    codesign --force --sign - "$UNI_APP/Contents/MacOS/hs-prx-core"
  fi
  codesign --force --deep --sign - "$UNI_APP"
  codesign --verify --deep --strict "$UNI_APP"
fi
echo "Built Universal App: $UNI_APP"

# 3. Create native macOS .dmg disk images (arm64 first for Apple Silicon efficiency, amd64, universal) and .pkg installer.
create_dmg "$ARM_APP" "$DIST_DIR/HS-PRX-${VERSION}-macos-arm64.dmg"
create_dmg "$AMD_APP" "$DIST_DIR/HS-PRX-${VERSION}-macos-amd64.dmg"
create_dmg "$UNI_APP" "$DIST_DIR/HS-PRX-${VERSION}-macos-universal.dmg"
create_pkg "$UNI_APP" "$DIST_DIR/HS-PRX-${VERSION}-macos-universal.pkg"
