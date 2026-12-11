#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
TARGET_OS="${TARGET_OS:-$(go env GOOS)}"
TARGET_ARCH="${TARGET_ARCH:-$(go env GOARCH)}"
SINGBOX_VERSION="${SINGBOX_VERSION:-1.14.6}"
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
    linux-amd64)  echo "273e16c1c7881bee94d71e2e38f5bbb5e14971995fd8dd4e145394bf6d23311b" ;;
    linux-arm64)  echo "7c38264607307de3d2d715f231833b329d84720da4cfd820400ff7ec7ca0d5ea" ;;
    *) echo "" ;;
  esac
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

ASSET="sing-box-${SINGBOX_VERSION}-${TARGET_OS}-${TARGET_ARCH}.tar.gz"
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

TMP_EXTRACT="$(mktemp -d)"
trap 'rm -rf "$TMP_EXTRACT"' EXIT
tar -xzf "$ARCHIVE_PATH" -C "$TMP_EXTRACT"
SB_BIN="$(find "$TMP_EXTRACT" -type f -name sing-box | head -n 1)"
if [ -z "$SB_BIN" ] || [ ! -f "$SB_BIN" ]; then
  echo "Error: sing-box binary not found inside $ASSET" >&2
  exit 1
fi
# Installed under a neutral file name so process lists show hs-prx-core; the binary itself is the
# unmodified upstream release (see THIRD_PARTY_NOTICES.txt).
install -m 0755 "$SB_BIN" "$OUT_DIR/hs-prx-core"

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

echo "Bundled assets ready in $OUT_DIR (hs-prx-core = sing-box v${SINGBOX_VERSION}, ${#RULE_ENTRIES[@]} .srs rule-sets)"
