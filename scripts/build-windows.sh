#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT_DIR"

VERSION="${VERSION:-$(sed -n 's/^VERSION[[:space:]]*?=[[:space:]]*//p' Makefile | head -n 1)}"
VERSION="${VERSION:-1.16.0}"
ARCH="${GOARCH:-amd64}"
MODE="${MODE:-both}"
PACKAGE="${PACKAGE:-0}"
OUT_DIR="${OUT_DIR:-$ROOT_DIR/dist}"
SIGN_PUBKEYS="${RELEASE_SIGNING_PUBLIC_KEYS:-}"

case "$ARCH" in
  amd64)
    MINGW_TRIPLE="x86_64-w64-mingw32"
    ;;
  arm64)
    MINGW_TRIPLE="aarch64-w64-mingw32"
    ;;
  *)
    echo "Unsupported Windows GOARCH: $ARCH (expected amd64 or arm64)" >&2
    exit 1
    ;;
esac

IFS='.' read -r VER_MAJOR VER_MINOR VER_PATCH _ <<< "${VERSION}-0"
VER_MAJOR="${VER_MAJOR:-1}"
VER_MINOR="${VER_MINOR:-16}"
VER_PATCH="${VER_PATCH%%-*}"
VER_PATCH="${VER_PATCH:-0}"

STAGE_DIR="$OUT_DIR/win-stage-${ARCH}"
RES_DIR="$OUT_DIR/win-res-${ARCH}"
CLI_SYSO="$ROOT_DIR/cmd/hs-prx/rsrc_windows_${ARCH}.syso"
DESK_SYSO="$ROOT_DIR/cmd/hs-prx-desktop/rsrc_windows_${ARCH}.syso"

cleanup() {
  rm -f "$CLI_SYSO" "$DESK_SYSO"
}
trap cleanup EXIT

rm -rf "$STAGE_DIR" "$RES_DIR"
mkdir -p "$OUT_DIR" "$STAGE_DIR" "$RES_DIR"

echo "==> [1/5] Generating Windows multi-size icon and resource metadata (v${VERSION}, ${ARCH})..."
go run ./scripts/gen-win-ico.go "$ROOT_DIR/assets/icon-1024.png" "$RES_DIR/hs-prx.ico"
cp "$ROOT_DIR/packaging/windows/hs-prx.manifest" "$RES_DIR/hs-prx.manifest"
cp "$ROOT_DIR/packaging/windows/hs-prx-desktop.manifest" "$RES_DIR/hs-prx-desktop.manifest"
cp "$ROOT_DIR/packaging/windows/hs-prx.rc" "$RES_DIR/hs-prx.rc"
cp "$ROOT_DIR/packaging/windows/hs-prx-desktop.rc" "$RES_DIR/hs-prx-desktop.rc"
cat > "$RES_DIR/version.rh" <<EOF
#define HSPRX_VER_MAJOR ${VER_MAJOR}
#define HSPRX_VER_MINOR ${VER_MINOR}
#define HSPRX_VER_PATCH ${VER_PATCH}
#define HSPRX_VER_STR "${VERSION}"
EOF

WINDRES_BIN=""
if command -v "${MINGW_TRIPLE}-windres" >/dev/null 2>&1; then
  WINDRES_BIN="${MINGW_TRIPLE}-windres"
elif command -v llvm-windres >/dev/null 2>&1; then
  WINDRES_BIN="llvm-windres"
elif command -v windres >/dev/null 2>&1; then
  WINDRES_BIN="windres"
fi

if [ -n "$WINDRES_BIN" ]; then
  echo "    Using windres: $WINDRES_BIN ($MINGW_TRIPLE)"
  WINDRES_FLAGS=(
    "-I" "$RES_DIR"
  )
  if [ "$WINDRES_BIN" = "llvm-windres" ]; then
    WINDRES_FLAGS+=("--target=${MINGW_TRIPLE}")
  fi
  "$WINDRES_BIN" "${WINDRES_FLAGS[@]}" -i "$RES_DIR/hs-prx.rc" -o "$CLI_SYSO"
  if [ "$MODE" = "both" ] || [ "$MODE" = "desktop" ]; then
    "$WINDRES_BIN" "${WINDRES_FLAGS[@]}" -i "$RES_DIR/hs-prx-desktop.rc" -o "$DESK_SYSO"
  fi
else
  echo "    Warning: windres not found; skipping embedded .syso icon/manifest resources" >&2
fi

echo "==> [2/5] Fetching and verifying bundled Windows assets (sing-box + WebView2Loader.dll + .srs rules)..."
OUT_DIR="$STAGE_DIR" TARGET_OS=windows GOARCH="$ARCH" ./scripts/fetch-bundled-assets.sh

COMMON_LDFLAGS="-s -w -X github.com/6667084/HS-PRX/internal/app.Version=${VERSION}"
if [ -n "$SIGN_PUBKEYS" ]; then
  COMMON_LDFLAGS="${COMMON_LDFLAGS} -X github.com/6667084/HS-PRX/internal/updater.ReleaseSigningPublicKeysCSV=${SIGN_PUBKEYS}"
fi

echo "==> [3/5] Building hs-prx.exe (CGO_ENABLED=0, windows/${ARCH})..."
GOOS=windows GOARCH="$ARCH" CGO_ENABLED=0 \
  go build -trimpath -ldflags "${COMMON_LDFLAGS} -X github.com/6667084/HS-PRX/internal/app.BuildMode=headless" \
  -o "$STAGE_DIR/hs-prx.exe" ./cmd/hs-prx

if [ "$MODE" = "both" ] || [ "$MODE" = "desktop" ]; then
  CC_BIN="${CC:-}"
  if [ -z "$CC_BIN" ]; then
    if command -v "${MINGW_TRIPLE}-gcc" >/dev/null 2>&1; then
      CC_BIN="${MINGW_TRIPLE}-gcc"
    elif command -v "${MINGW_TRIPLE}-clang" >/dev/null 2>&1; then
      CC_BIN="${MINGW_TRIPLE}-clang"
    else
      echo "Error: cannot find ${MINGW_TRIPLE}-gcc (install LLVM-MinGW UCRT toolchain)" >&2
      exit 1
    fi
  fi
  echo "==> [4/5] Building HS-PRX-Desktop.exe (CGO_ENABLED=1, CC=${CC_BIN}, windows/${ARCH})..."
  GOOS=windows GOARCH="$ARCH" CGO_ENABLED=1 CC="$CC_BIN" \
    go build -trimpath -tags desktop \
    -ldflags "-H=windowsgui ${COMMON_LDFLAGS} -X github.com/6667084/HS-PRX/internal/app.BuildMode=desktop" \
    -o "$STAGE_DIR/HS-PRX-Desktop.exe" ./cmd/hs-prx-desktop
fi

cat > "$STAGE_DIR/install-meta-user.json" <<EOF
{"install_kind":"user_installer","scope":"user","arch":"${ARCH}","app_id":"{7D8E2A41-6B9F-4C32-A19E-5F2B8D4C901A}"}
EOF
cat > "$STAGE_DIR/install-meta-machine.json" <<EOF
{"install_kind":"machine_installer","scope":"system","arch":"${ARCH}","app_id":"{9A4C1F82-3E7D-4B55-8C21-6E0A7D3F512B}"}
EOF

make_zip() {
  local src_dir="$1"
  local dst_zip="$2"
  rm -f "$dst_zip"
  if command -v zip >/dev/null 2>&1; then
    (cd "$src_dir" && zip -q -r "$dst_zip" .)
  elif command -v python3 >/dev/null 2>&1; then
    python3 -c "import os, sys, zipfile
src, dst = sys.argv[1], sys.argv[2]
with zipfile.ZipFile(dst, 'w', zipfile.ZIP_DEFLATED) as z:
    for root, _, files in os.walk(src):
        for f in sorted(files):
            p = os.path.join(root, f)
            z.write(p, os.path.relpath(p, src).replace(os.sep, '/'))
" "$src_dir" "$dst_zip"
  elif command -v powershell.exe >/dev/null 2>&1; then
    local win_src win_dst
    win_src="$(cygpath -w "$src_dir")"
    win_dst="$(cygpath -w "$dst_zip")"
    powershell.exe -NoProfile -Command "Compress-Archive -Path '${win_src}\\*' -DestinationPath '${win_dst}' -Force"
  else
    echo "Error: neither zip, python3, nor powershell.exe available to create $dst_zip" >&2
    exit 1
  fi
}

echo "==> [5/5] Packaging Windows archives..."
# Headless ZIP (hs-prx.exe + hs-prx-core.exe + rules + notices + install-meta.json)
HEADLESS_TMP="$OUT_DIR/win-headless-${ARCH}"
rm -rf "$HEADLESS_TMP"
mkdir -p "$HEADLESS_TMP/rules"
cp "$STAGE_DIR/hs-prx.exe" "$HEADLESS_TMP/"
cp "$STAGE_DIR/hs-prx-core.exe" "$HEADLESS_TMP/"
cp "$STAGE_DIR/THIRD_PARTY_NOTICES.txt" "$HEADLESS_TMP/"
cp "$STAGE_DIR/rules/"*.srs "$HEADLESS_TMP/rules/"
cat > "$HEADLESS_TMP/install-meta.json" <<EOF
{"install_kind":"headless","scope":"user","arch":"${ARCH}"}
EOF
HEADLESS_ZIP="$OUT_DIR/hs-prx-${VERSION}-windows-${ARCH}-headless.zip"
make_zip "$HEADLESS_TMP" "$HEADLESS_ZIP"
rm -rf "$HEADLESS_TMP"
echo "    Built: $HEADLESS_ZIP"

if [ "$MODE" = "both" ] || [ "$MODE" = "desktop" ]; then
  PORTABLE_TMP="$OUT_DIR/win-portable-${ARCH}"
  rm -rf "$PORTABLE_TMP"
  mkdir -p "$PORTABLE_TMP/rules"
  cp "$STAGE_DIR/HS-PRX-Desktop.exe" "$PORTABLE_TMP/"
  cp "$STAGE_DIR/hs-prx.exe" "$PORTABLE_TMP/"
  cp "$STAGE_DIR/hs-prx-core.exe" "$PORTABLE_TMP/"
  cp "$STAGE_DIR/WebView2Loader.dll" "$PORTABLE_TMP/"
  cp "$STAGE_DIR/THIRD_PARTY_NOTICES.txt" "$PORTABLE_TMP/"
  cp "$STAGE_DIR/rules/"*.srs "$PORTABLE_TMP/rules/"
  cat > "$PORTABLE_TMP/install-meta.json" <<EOF
{"install_kind":"portable","scope":"user","arch":"${ARCH}"}
EOF
  PORTABLE_ZIP="$OUT_DIR/hs-prx-${VERSION}-windows-${ARCH}.zip"
  make_zip "$PORTABLE_TMP" "$PORTABLE_ZIP"
  rm -rf "$PORTABLE_TMP"
  echo "    Built: $PORTABLE_ZIP"
fi

if [ "$PACKAGE" = "1" ] && { [ "$MODE" = "both" ] || [ "$MODE" = "desktop" ]; }; then
  ISCC_BIN="${ISCC:-}"
  if [ -z "$ISCC_BIN" ]; then
    for cand in \
      "$(command -v ISCC.exe 2>/dev/null || true)" \
      "$(command -v iscc 2>/dev/null || true)" \
      "/c/Program Files (x86)/Inno Setup 6/ISCC.exe" \
      "/c/Program Files/Inno Setup 6/ISCC.exe"; do
      if [ -n "$cand" ] && [ -x "$cand" ]; then
        ISCC_BIN="$cand"
        break
      fi
    done
  fi
  if [ -n "$ISCC_BIN" ]; then
    WIN_STAGE="$STAGE_DIR"
    WIN_OUT="$OUT_DIR"
    WIN_ICON="$RES_DIR/hs-prx.ico"
    WIN_USER_ISS="$ROOT_DIR/packaging/windows/HS-PRX-user.iss"
    WIN_MACH_ISS="$ROOT_DIR/packaging/windows/HS-PRX-machine.iss"
    if command -v cygpath >/dev/null 2>&1; then
      WIN_STAGE="$(cygpath -w "$STAGE_DIR")"
      WIN_OUT="$(cygpath -w "$OUT_DIR")"
      WIN_ICON="$(cygpath -w "$RES_DIR/hs-prx.ico")"
      WIN_USER_ISS="$(cygpath -w "$WIN_USER_ISS")"
      WIN_MACH_ISS="$(cygpath -w "$WIN_MACH_ISS")"
    fi
    echo "    Running Inno Setup ($ISCC_BIN) for Per-User and Machine installers..."
    MSYS_NO_PATHCONV=1 MSYS2_ARG_CONV_EXCL='*' "$ISCC_BIN" \
      "/DMyAppVersion=${VERSION}" \
      "/DMyArch=${ARCH}" \
      "/DMyStageDir=${WIN_STAGE}" \
      "/DMyOutputDir=${WIN_OUT}" \
      "/DMyIconFile=${WIN_ICON}" \
      "$WIN_USER_ISS"
    MSYS_NO_PATHCONV=1 MSYS2_ARG_CONV_EXCL='*' "$ISCC_BIN" \
      "/DMyAppVersion=${VERSION}" \
      "/DMyArch=${ARCH}" \
      "/DMyStageDir=${WIN_STAGE}" \
      "/DMyOutputDir=${WIN_OUT}" \
      "/DMyIconFile=${WIN_ICON}" \
      "$WIN_MACH_ISS"
  else
    echo "    Warning: PACKAGE=1 requested but Inno Setup (ISCC.exe) was not found; skipping .exe installers" >&2
  fi
fi

echo "==> Done (windows/${ARCH})."
