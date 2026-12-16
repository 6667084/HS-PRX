#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
TARGET_OS="${TARGET_OS:-$(go env GOOS)}"
TARGET_ARCH="${TARGET_ARCH:-$(go env GOARCH)}"
SINGBOX_VERSION="${SINGBOX_VERSION:-1.14.6}"
WEBVIEW2_VERSION="${WEBVIEW2_VERSION:-1.0.4402.50}"
BUNDLE_WEBVIEW2="${BUNDLE_WEBVIEW2:-1}"
CACHE_DIR="${CACHE_DIR:-$ROOT_DIR/.cache/bundled-assets}"
OUT_DIR="${OUT_DIR:-$ROOT_DIR/dist/.bundled-${TARGET_OS}-${TARGET_ARCH}}"

sha256_file() {
  local f="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$f" | awk '{print $1}'
  else
    shasum -a 256 "$f" | awk '{print $1}'
  fi
}

expected_singbox_sha256() {
  local ver="$1"
  local os="$2"
  local arch="$3"
  if [ "$ver" != "1.14.6" ]; then
    return 0
  fi
  case "${os}-${arch}" in
    darwin-arm64) echo "86846438c4e4f1ae15dacf3567fe8cedbc33381162d0a474d921755683aa8174" ;;
    darwin-amd64) echo "7613bc6d825c402a56fcce8ea00ac3abd31aacfaf85980c071a990e26f6d9c79" ;;
    linux-amd64)   echo "273e16c1c7881bee94d71e2e38f5bbb5e14971995fd8dd4e145394bf6d23311b" ;;
    linux-arm64)   echo "7c38264607307de3d2d715f231833b329d84720da4cfd820400ff7ec7ca0d5ea" ;;
    windows-amd64) echo "c298c9c295d320ac838aa284a36121cd6f1450feb6768b56fa4ed59f0d24517b" ;;
    windows-arm64) echo "1c74feb669e3f1e8d75589739ab4a7f33d8035f48b16ad980ac91078d871a840" ;;
    *) echo "" ;;
  esac
}

expected_webview2_sha256() {
  local ver="$1"
  if [ "$ver" = "1.0.4402.50" ]; then
    echo "ce932a5fc2e49a050839434eec3d31f8ff0b7cb8e2ffcc79cb541b256f4b1f2b"
  else
    echo ""
  fi
}

verify_srs_file() {
  local f="$1"
  if [ ! -f "$f" ]; then
    return 1
  fi
  local sz
  sz="$(wc -c < "$f" | tr -d '[:space:]')"
  if [ "$sz" -lt 16 ]; then
    return 1
  fi
  local magic
  magic="$(dd if="$f" bs=1 count=3 2>/dev/null || true)"
  [ "$magic" = "SRS" ]
}

curl_fetch() {
  local url="$1"
  local dest="$2"
  local tmp="${dest}.tmp.$$"
  rm -f "$tmp"
  curl -fsSL --retry 3 --retry-delay 2 --connect-timeout 20 --max-time 180 "$url" -o "$tmp"
  mv "$tmp" "$dest"
}

if [ "$SINGBOX_VERSION" = "latest" ]; then
  auth_args=()
  if [ -n "${GITHUB_TOKEN:-${GH_TOKEN:-}}" ]; then
    auth_args=(-H "Authorization: Bearer ${GITHUB_TOKEN:-$GH_TOKEN}")
  fi
  SINGBOX_VERSION="$(curl -fsSL ${auth_args[@]+"${auth_args[@]}"} "https://api.github.com/repos/SagerNet/sing-box/releases/latest" \
    | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)"
  SINGBOX_VERSION="${SINGBOX_VERSION#v}"
  if [ -z "$SINGBOX_VERSION" ]; then
    echo "Error: failed to resolve latest sing-box release version" >&2
    exit 1
  fi
fi

mkdir -p "$CACHE_DIR/rules" "$OUT_DIR/rules"

ARCHIVE_EXT="tar.gz"
CORE_SRC_NAME="sing-box"
CORE_DST_NAME="hs-prx-core"
if [ "$TARGET_OS" = "windows" ]; then
  ARCHIVE_EXT="zip"
  CORE_SRC_NAME="sing-box.exe"
  CORE_DST_NAME="hs-prx-core.exe"
fi
ASSET="sing-box-${SINGBOX_VERSION}-${TARGET_OS}-${TARGET_ARCH}.${ARCHIVE_EXT}"
ARCHIVE_PATH="$CACHE_DIR/$ASSET"
WANT_SHA="$(expected_singbox_sha256 "$SINGBOX_VERSION" "$TARGET_OS" "$TARGET_ARCH")"

need_download=1
if [ -f "$ARCHIVE_PATH" ]; then
  if [ -n "$WANT_SHA" ]; then
    if [ "$(sha256_file "$ARCHIVE_PATH")" = "$WANT_SHA" ]; then
      need_download=0
    else
      echo "Cached $ASSET checksum mismatch; re-downloading..." >&2
      rm -f "$ARCHIVE_PATH"
    fi
  elif [ -s "$ARCHIVE_PATH" ]; then
    need_download=0
  fi
fi

if [ "$need_download" = "1" ]; then
  URL="https://github.com/SagerNet/sing-box/releases/download/v${SINGBOX_VERSION}/${ASSET}"
  echo "Downloading bundled sing-box v${SINGBOX_VERSION} (${TARGET_OS}/${TARGET_ARCH})..."
  curl_fetch "$URL" "$ARCHIVE_PATH"
  if [ -n "$WANT_SHA" ]; then
    GOT_SHA="$(sha256_file "$ARCHIVE_PATH")"
    if [ "$GOT_SHA" != "$WANT_SHA" ]; then
      echo "Error: SHA-256 mismatch for $ASSET (got $GOT_SHA, want $WANT_SHA)" >&2
      rm -f "$ARCHIVE_PATH"
      exit 1
    fi
    echo "Verified SHA-256 for $ASSET"
  fi
fi

extract_zip() {
  local src="$1"
  local dst="$2"
  local member="${3:-}"
  if command -v unzip >/dev/null 2>&1; then
    if [ -n "$member" ]; then
      unzip -q -o "$src" "$member" -d "$dst"
    else
      unzip -q -o "$src" -d "$dst"
    fi
  elif command -v python3 >/dev/null 2>&1; then
    python3 -c '
import os, sys, zipfile
src, dst, member = sys.argv[1], sys.argv[2], sys.argv[3]
with zipfile.ZipFile(src, "r") as z:
    if member:
        z.extract(member, dst)
    else:
        z.extractall(dst)
' "$src" "$dst" "$member"
  elif command -v powershell.exe >/dev/null 2>&1; then
    local win_src win_dst
    win_src="$(cygpath -w "$src")"
    win_dst="$(cygpath -w "$dst")"
    powershell.exe -NoProfile -Command "Add-Type -AssemblyName System.IO.Compression.FileSystem; [System.IO.Compression.ZipFile]::ExtractToDirectory('${win_src}', '${win_dst}')"
  else
    echo "Error: neither unzip, python3, nor powershell.exe available to extract $src" >&2
    exit 1
  fi
}

TMP_EXTRACT="$(mktemp -d)"
trap 'rm -rf "$TMP_EXTRACT"' EXIT
if [ "$ARCHIVE_EXT" = "zip" ]; then
  extract_zip "$ARCHIVE_PATH" "$TMP_EXTRACT"
else
  tar -xzf "$ARCHIVE_PATH" -C "$TMP_EXTRACT"
fi
SB_BIN="$(find "$TMP_EXTRACT" -type f -name "$CORE_SRC_NAME" | head -n 1)"
if [ -z "$SB_BIN" ] || [ ! -f "$SB_BIN" ]; then
  echo "Error: $CORE_SRC_NAME binary not found inside $ASSET" >&2
  exit 1
fi
# Installed under a neutral file name so process lists show hs-prx-core; the binary itself is the
# unmodified upstream release (see THIRD_PARTY_NOTICES.txt).
install -m 0755 "$SB_BIN" "$OUT_DIR/$CORE_DST_NAME"

# For Windows desktop builds, fetch and verify the official Microsoft.Web.WebView2 NuGet package
# and extract the architecture-matched WebView2Loader.dll (BSD 3-Clause).
WV2_BUNDLED=0
if [ "$TARGET_OS" = "windows" ] && [ "$BUNDLE_WEBVIEW2" = "1" ]; then
  WV2_NUPKG="microsoft.web.webview2.${WEBVIEW2_VERSION}.nupkg"
  WV2_PATH="$CACHE_DIR/$WV2_NUPKG"
  WV2_WANT_SHA="$(expected_webview2_sha256 "$WEBVIEW2_VERSION")"
  wv2_need=1
  if [ -f "$WV2_PATH" ]; then
    if [ -n "$WV2_WANT_SHA" ]; then
      if [ "$(sha256_file "$WV2_PATH")" = "$WV2_WANT_SHA" ]; then
        wv2_need=0
      else
        echo "Cached $WV2_NUPKG checksum mismatch; re-downloading..." >&2
        rm -f "$WV2_PATH"
      fi
    elif [ -s "$WV2_PATH" ]; then
      wv2_need=0
    fi
  fi
  if [ "$wv2_need" = "1" ]; then
    WV2_URL="https://api.nuget.org/v3-flatcontainer/microsoft.web.webview2/${WEBVIEW2_VERSION}/${WV2_NUPKG}"
    echo "Downloading Microsoft.Web.WebView2 v${WEBVIEW2_VERSION}..."
    curl_fetch "$WV2_URL" "$WV2_PATH"
    if [ -n "$WV2_WANT_SHA" ]; then
      WV2_GOT_SHA="$(sha256_file "$WV2_PATH")"
      if [ "$WV2_GOT_SHA" != "$WV2_WANT_SHA" ]; then
        echo "Error: SHA-256 mismatch for $WV2_NUPKG (got $WV2_GOT_SHA, want $WV2_WANT_SHA)" >&2
        rm -f "$WV2_PATH"
        exit 1
      fi
      echo "Verified SHA-256 for $WV2_NUPKG"
    fi
  fi
  WV2_ARCH="$TARGET_ARCH"
  if [ "$WV2_ARCH" = "amd64" ]; then
    WV2_ARCH="x64"
  fi
  WV2_TMP="$TMP_EXTRACT/webview2"
  mkdir -p "$WV2_TMP"
  extract_zip "$WV2_PATH" "$WV2_TMP" "build/native/${WV2_ARCH}/WebView2Loader.dll"
  install -m 0755 "$WV2_TMP/build/native/${WV2_ARCH}/WebView2Loader.dll" "$OUT_DIR/WebView2Loader.dll"
  WV2_BUNDLED=1
fi

# Fetch and verify default binary .srs rule-sets so enhanced bypass_cn routing works offline on first launch.
RULE_ENTRIES=(
  "geosite-private.srs|https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-private.srs"
  "geosite-google.srs|https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-google.srs"
  "geosite-cn.srs|https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-cn.srs"
  "geosite-tld-cn.srs|https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-tld-cn.srs"
  "geosite-apple@cn.srs|https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-apple@cn.srs"
  "geosite-geolocation-!cn.srs|https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-geolocation-!cn.srs"
  "geosite-category-ads-all.srs|https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-category-ads-all.srs"
  "geoip-cn.srs|https://raw.githubusercontent.com/SagerNet/sing-geoip/rule-set/geoip-cn.srs"
)
for entry in "${RULE_ENTRIES[@]}"; do
  fname="${entry%%|*}"
  rurl="${entry#*|}"
  cached="$CACHE_DIR/rules/$fname"
  if ! verify_srs_file "$cached"; then
    echo "Downloading bundled rule-set $fname..."
    curl_fetch "$rurl" "$cached"
    if ! verify_srs_file "$cached"; then
      echo "Error: downloaded $fname failed SRS magic validation" >&2
      rm -f "$cached"
      exit 1
    fi
  fi
  install -m 0644 "$cached" "$OUT_DIR/rules/$fname"
done

cat > "$OUT_DIR/THIRD_PARTY_NOTICES.txt" <<EOF
HS-PRX Third-Party Bundled Components
=====================================

HS-PRX itself is licensed under the MIT License (https://github.com/6667084/HS-PRX).
To provide out-of-the-box proxy operation on first install without requiring prior proxy
connectivity, official HS-PRX installers aggregate the following unmodified third-party
components alongside HS-PRX:

1. sing-box v${SINGBOX_VERSION} (external runtime executable)
   - Project: https://github.com/SagerNet/sing-box
   - License: GNU General Public License v3.0 or later (with sing-box name use exception)
   - Source:  https://github.com/SagerNet/sing-box/releases/tag/v${SINGBOX_VERSION}
   - Notes:   Distributed as an unmodified standalone binary invoked by HS-PRX as an
              external subprocess over standard IPC (JSON config / local loopback HTTP API).
              Installed under the file name "hs-prx-core" (renamed only; the executable is the
              official upstream release build, byte-for-byte unmodified).

2. SagerNet sing-geosite & sing-geoip binary rule-sets (.srs)
   - geosite-private / google / cn / tld-cn / apple@cn / geolocation-!cn / category-ads-all: https://github.com/SagerNet/sing-geosite
   - geoip-cn.srs: https://github.com/SagerNet/sing-geoip
EOF

if [ "$WV2_BUNDLED" = "1" ]; then
  cat >> "$OUT_DIR/THIRD_PARTY_NOTICES.txt" <<EOF

3. Microsoft WebView2 Loader v${WEBVIEW2_VERSION} (WebView2Loader.dll)
   - Project: https://www.nuget.org/packages/Microsoft.Web.WebView2/${WEBVIEW2_VERSION}
   - License: BSD 3-Clause License (Copyright (C) Microsoft Corporation)
   - Notes:   Unmodified official loader DLL paired with the system Evergreen WebView2 Runtime.
EOF
fi

echo "Bundled assets ready in $OUT_DIR ($CORE_DST_NAME = sing-box v${SINGBOX_VERSION}, ${#RULE_ENTRIES[@]} .srs rule-sets)"
