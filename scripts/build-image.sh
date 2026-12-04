#!/usr/bin/env bash
# 构建 HS-PRX 容器镜像（scratch）。
#
#   ./scripts/build-image.sh                    # 本机 Docker 架构：构建并加载到本地 Docker
#   ARCHS=amd64 ./scripts/build-image.sh        # 指定单个架构加载到本地
#   SAVE=1 ./scripts/build-image.sh             # amd64 + arm64：各自另存为离线镜像包（可 docker load）
#   PUSH=1 ./scripts/build-image.sh             # 推送 amd64 + arm64 多架构镜像到 GHCR（需先 docker login ghcr.io）
#   PUSH=1 SAVE=1 ./scripts/build-image.sh      # 先推送，再从仓库逐架构拉回另存（镜像包与 GHCR 完全一致）
#
# 环境变量：
#   VERSION          镜像版本（默认读取 Makefile 的 VERSION）
#   ARCHS            架构列表，空格或逗号分隔（默认本机 Docker 架构；SAVE=1 / PUSH=1 时为 "amd64 arm64"）
#   IMAGE            镜像名（默认 ghcr.io/6667084/hs-prx，必须全小写）
#   LATEST=0         PUSH=1 时不更新 latest 标签（默认同时推送 <version> 与 latest）
#   REBUILD=1        忽略已有的 dist/linux-headless-<arch>/，强制重新编译
#   SMOKE_TEST=1     仅本地加载模式：加载后以加固参数启动容器做冒烟测试（CI 使用）
#   SINGBOX_VERSION  内置内核版本（默认取 dist/linux-headless-<arch>/THIRD_PARTY_NOTICES.txt 中记录的版本）
#   CERTS_IMAGE      提供 CA 证书包的基础镜像（默认 alpine:3.22，拉不到 Docker Hub 时换成镜像站地址）
#
# 输入：scripts/build-linux.sh 产出的 dist/linux-headless-<arch>/（hs-prx、rules/、THIRD_PARTY_NOTICES.txt），
# 不存在或版本不符时自动以 MODE=headless 构建。
# 内核：官方默认 Linux 包是 glibc 动态链接，scratch 里无法执行；镜像改用同版本官方 musl 静态包
# （sing-box-<ver>-linux-<arch>-musl.tar.gz，按 SHA-256 校验），以 hs-prx-core 之名放进镜像。
# 输出：SAVE=1 时为 dist/hs-prx-image_<version>_linux_<arch>.tar.gz。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
DIST_DIR="$ROOT_DIR/dist" # 固定为仓库内 dist/：Dockerfile 与 .dockerignore 按此路径取文件
CACHE_DIR="${CACHE_DIR:-$ROOT_DIR/.cache/bundled-assets}"
VERSION="${VERSION:-$(sed -n 's/^VERSION[[:space:]]*?=[[:space:]]*//p' "$ROOT_DIR/Makefile" | head -n 1)}"
IMAGE="${IMAGE:-ghcr.io/6667084/hs-prx}"
SAVE="${SAVE:-0}"
PUSH="${PUSH:-0}"
LATEST="${LATEST:-1}"
REBUILD="${REBUILD:-0}"
SMOKE_TEST="${SMOKE_TEST:-0}"
SMOKE_STRICT="${SMOKE_STRICT:-1}"
SMOKE_FAILED=0
CERTS_IMAGE="${CERTS_IMAGE:-alpine:3.22}"

die() {
  echo "错误：$*" >&2
  exit 1
}

[ -n "$VERSION" ] || die "无法确定版本号，请设置 VERSION"
# 版本号同时用作 Docker 标签：只允许字母、数字、_ . -，首字符为字母、数字或 _，最长 128。
case "$VERSION" in
  [!0-9A-Za-z_]*|*[!0-9A-Za-z_.-]*) die "版本号不是合法的镜像标签：${VERSION}（不允许 + 等字符）" ;;
esac
[ "${#VERSION}" -le 128 ] || die "版本号过长（镜像标签最多 128 个字符）"
case "$IMAGE" in
  *[A-Z]*) die "镜像名必须全小写：$IMAGE" ;;
esac
docker buildx version >/dev/null 2>&1 || die "需要 Docker 与 buildx 插件"

if [ -z "${ARCHS:-}" ]; then
  if [ "$SAVE" = "1" ] || [ "$PUSH" = "1" ]; then
    ARCHS="amd64 arm64"
  else
    ARCHS="$(docker version --format '{{.Server.Arch}}')"
  fi
fi
read -r -a ARCH_LIST <<< "${ARCHS//,/ }"
[ "${#ARCH_LIST[@]}" -gt 0 ] || die "ARCHS 为空"
for arch in "${ARCH_LIST[@]}"; do
  case "$arch" in
    amd64|arm64) ;;
    *) die "不支持的架构：${arch}（仅 amd64 / arm64）" ;;
  esac
done
if [ "$SAVE" != "1" ] && [ "$PUSH" != "1" ] && [ "${#ARCH_LIST[@]}" -ne 1 ]; then
  die "加载到本地 Docker 一次只能是一个架构；多架构请配合 SAVE=1 或 PUSH=1"
fi

sha256_of() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    shasum -a 256 "$1" | awk '{print $1}'
  fi
}

# 官方 musl 静态包的 SHA-256（与 GitHub Release 资产的 digest 一致）。
expected_musl_sha256() {
  case "$1-$2" in
    1.14.6-amd64) echo "002ddb6a750f9de0b4d3b6bfc57e4df1e94a14462754e9f3475ed3d2df95f0ab" ;;
    1.14.6-arm64) echo "60c04cc75eabc33a5fa4ca48ec2a73b6276be7e2d295615cc16f516efaec0f8a" ;;
    *) echo "" ;;
  esac
}

# 未内置校验值的版本：从 GitHub Release API 读取官方 digest（需要 jq）。
github_asset_sha256() {
  local ver="$1" asset="$2"
  command -v jq >/dev/null 2>&1 || return 1
  local auth=()
  if [ -n "${GITHUB_TOKEN:-${GH_TOKEN:-}}" ]; then
    auth=(-H "Authorization: Bearer ${GITHUB_TOKEN:-$GH_TOKEN}")
  fi
  curl -fsSL ${auth[@]+"${auth[@]}"} "https://api.github.com/repos/SagerNet/sing-box/releases/tags/v${ver}" \
    | jq -r --arg n "$asset" '.assets[] | select(.name == $n) | .digest // empty' \
    | sed -n 's/^sha256://p'
}

# 下载并校验官方 musl 静态内核，输出解包后的可执行文件路径。
fetch_static_core() {
  local ver="$1" arch="$2"
  local asset="sing-box-${ver}-linux-${arch}-musl.tar.gz"
  local archive="$CACHE_DIR/$asset"
  local want
  want="$(expected_musl_sha256 "$ver" "$arch")"
  if [ -z "$want" ]; then
    want="$(github_asset_sha256 "$ver" "$asset" || true)"
  fi
  [ -n "$want" ] || die "无法确定 $asset 的 SHA-256（脚本未内置该版本校验值，且无法通过 jq 读取官方 digest）"

  mkdir -p "$CACHE_DIR"
  if [ ! -f "$archive" ] || [ "$(sha256_of "$archive")" != "$want" ]; then
    echo "下载官方静态内核 $asset ..." >&2
    rm -f "$archive.tmp"
    curl -fsSL --retry 3 --retry-delay 2 --connect-timeout 20 --max-time 300 \
      "https://github.com/SagerNet/sing-box/releases/download/v${ver}/${asset}" -o "$archive.tmp"
    local got
    got="$(sha256_of "$archive.tmp")"
    if [ "$got" != "$want" ]; then
      rm -f "$archive.tmp"
      die "${asset} SHA-256 校验失败（实得 ${got}，期望 ${want}）"
    fi
    mv "$archive.tmp" "$archive"
  fi

  local out="$CACHE_DIR/static-core-${ver}-${arch}"
  rm -rf "$out"
  mkdir -p "$out"
  tar -xzf "$archive" -C "$out"
  local bin
  bin="$(find "$out" -type f -name sing-box | head -n 1)"
  [ -n "$bin" ] || die "$asset 中没有 sing-box 可执行文件"
  if command -v file >/dev/null 2>&1 && ! file -b "$bin" | grep -q 'statically linked'; then
    die "$asset 中的内核不是静态链接，无法在 scratch 镜像中运行"
  fi
  echo "$bin"
}

# check_elf_arch <文件> <amd64|arm64>：用 file(1) 核对 Linux ELF 的 CPU 架构（没有 file 时跳过）。
check_elf_arch() {
  local f="$1" arch="$2" desc want
  command -v file >/dev/null 2>&1 || return 0
  desc="$(file -b "$f")"
  case "$arch" in
    amd64) want="x86-64" ;;
    arm64) want="aarch64" ;;
  esac
  case "$desc" in
    ELF*"$want"*) ;;
    *) die "$f 不是 linux/${arch} 可执行文件（file：${desc}）" ;;
  esac
}

# 读取 Go 二进制里 -X ...app.Version= 注入的版本（无法读取时输出空）。
binary_version() {
  command -v go >/dev/null 2>&1 || return 0
  go version -m "$1" 2>/dev/null | sed -n 's/.*internal\/app\.Version=\([^ "]*\).*/\1/p' | head -n 1
}

# ---- 准备构建上下文 dist/image-context/ ----
CONTEXT_DIR="$DIST_DIR/image-context"
rm -rf "$CONTEXT_DIR"
mkdir -p "$CONTEXT_DIR/data-root/data"
chmod 0700 "$CONTEXT_DIR/data-root/data"

for arch in "${ARCH_LIST[@]}"; do
  src="$DIST_DIR/linux-headless-${arch}"
  need_build=0
  if [ "$REBUILD" = "1" ] || [ ! -x "$src/hs-prx" ] || [ ! -f "$src/THIRD_PARTY_NOTICES.txt" ]; then
    need_build=1
  else
    have_ver="$(binary_version "$src/hs-prx")"
    if [ -n "$have_ver" ] && [ "$have_ver" != "$VERSION" ]; then
      echo "$src/hs-prx 的版本是 ${have_ver}，与 ${VERSION} 不符，重新构建..."
      need_build=1
    fi
  fi
  if [ "$need_build" = "1" ]; then
    echo "构建 linux/${arch} 无头版（dist/linux-headless-${arch}/）..."
    VERSION="$VERSION" MODE=headless GOARCH="$arch" DIST_DIR="$DIST_DIR" "$ROOT_DIR/scripts/build-linux.sh"
  fi
  if command -v file >/dev/null 2>&1 && ! file -b "$src/hs-prx" | grep -q 'statically linked'; then
    die "$src/hs-prx 不是静态链接（需要 CGO_ENABLED=0 的无头版）"
  fi
  check_elf_arch "$src/hs-prx" "$arch"
  if ! ls "$src/rules/"*.srs >/dev/null 2>&1 || [ ! -f "$src/THIRD_PARTY_NOTICES.txt" ]; then
    die "$src 缺少内置规则集或 THIRD_PARTY_NOTICES.txt，请不要用 BUNDLE_ASSETS=0 构建"
  fi

  sb_ver="${SINGBOX_VERSION:-$(sed -n 's/^[[:space:]]*1\. sing-box v\([0-9][0-9.]*\).*/\1/p' "$src/THIRD_PARTY_NOTICES.txt" | head -n 1)}"
  [ -n "$sb_ver" ] || die "无法从 $src/THIRD_PARTY_NOTICES.txt 读出内核版本，请设置 SINGBOX_VERSION"
  core="$(fetch_static_core "$sb_ver" "$arch")"
  check_elf_arch "$core" "$arch"

  root="$CONTEXT_DIR/linux-${arch}"
  mkdir -p "$root/usr/bin" "$root/usr/lib/hs-prx" "$root/usr/share/hs-prx/rules" "$root/usr/share/doc/hs-prx"
  install -m 0755 "$src/hs-prx" "$root/usr/bin/hs-prx"
  install -m 0755 "$core" "$root/usr/lib/hs-prx/hs-prx-core"
  install -m 0644 "$src/rules/"*.srs "$root/usr/share/hs-prx/rules/"
  install -m 0644 "$src/THIRD_PARTY_NOTICES.txt" "$root/usr/share/doc/hs-prx/THIRD_PARTY_NOTICES.txt"
  core_license="$(dirname "$core")/LICENSE"
  if [ -f "$core_license" ]; then
    install -m 0644 "$core_license" "$root/usr/share/doc/hs-prx/LICENSE.hs-prx-core"
  fi
  echo "已准备 linux/${arch} 镜像内容（内核：sing-box v${sb_ver} 官方静态版）"
done

build() {
  # 关闭 provenance / SBOM 附加清单：每个平台就是普通镜像，docker save / load 与旧版 Docker 都能直接用。
  docker buildx build \
    --file "$ROOT_DIR/Dockerfile" \
    --build-arg "VERSION=$VERSION" \
    --build-arg "CERTS_IMAGE=$CERTS_IMAGE" \
    --provenance=false --sbom=false \
    "$@" "$ROOT_DIR"
}

check_local_arch() {
  local want="$1" got
  got="$(docker image inspect --format '{{.Architecture}}' "${IMAGE}:${VERSION}")"
  [ "$got" = "$want" ] || die "本地镜像 ${IMAGE}:${VERSION} 的架构为 ${got}，期望 ${want}"
}

# check_archive <镜像包> <amd64|arm64>：镜像包里必须恰好一个镜像、架构正确、带有 ${IMAGE}:${VERSION} 标签。
# 直接检查导出的文件，不依赖本地镜像存储（containerd 存储下 docker image inspect 显示的是本机平台）。
check_archive() {
  local out="$1" arch="$2" manifest config_path config_json
  manifest="$(gzip -dc "$out" | tar -xOf - manifest.json)" || die "$out 中没有 manifest.json"
  [ "$(printf '%s' "$manifest" | grep -o '"Config"' | wc -l | tr -d ' ')" = "1" ] \
    || die "$out 中应恰好包含一个镜像（实际：$(printf '%s' "$manifest" | grep -o '"Config"' | wc -l | tr -d ' ') 个）"
  printf '%s' "$manifest" | grep -q "\"${IMAGE}:${VERSION}\"" || die "$out 缺少标签 ${IMAGE}:${VERSION}"
  config_path="$(printf '%s' "$manifest" | sed -n 's/.*"Config":"\([^"]*\)".*/\1/p')"
  config_json="$(gzip -dc "$out" | tar -xOf - "$config_path")" || die "$out 中缺少镜像配置 $config_path"
  printf '%s' "$config_json" | grep -q "\"architecture\":\"${arch}\"" \
    || die "$out 的镜像架构不是 ${arch}"
  printf '%s' "$config_json" | grep -q '"os":"linux"' || die "$out 的镜像系统不是 linux"
}

save_archive() {
  local arch="$1"
  local out="$DIST_DIR/hs-prx-image_${VERSION}_linux_${arch}.tar.gz"
  local platform_args=()
  # containerd 镜像存储下同一标签可能关联多个平台，新版 docker save 支持只导出指定平台。
  if docker save --help 2>/dev/null | grep -q -- '--platform'; then
    platform_args=(--platform "linux/${arch}")
  fi
  if ! docker save ${platform_args[@]+"${platform_args[@]}"} "${IMAGE}:${VERSION}" | gzip -9 > "$out.tmp"; then
    # 旧版存储驱动可能不支持 --platform；此时本地标签本来就只对应一个平台，整体导出即可。
    [ "${#platform_args[@]}" -gt 0 ] || die "docker save 失败"
    echo "docker save --platform 不可用，改为整体导出" >&2
    docker save "${IMAGE}:${VERSION}" | gzip -9 > "$out.tmp"
  fi
  check_archive "$out.tmp" "$arch"
  mv "$out.tmp" "$out"
  echo "已导出并校验：${out}（$(du -h "$out" | awk '{print $1}')，linux/${arch}）"
}

# 冒烟测试：以 compose 同等的加固参数（非 root、只读根文件系统、cap_drop ALL）在无网络容器里启动服务，
# 确认二进制与内核都能在 scratch 中执行、服务能写数据卷并就绪。
SMOKE_NAME="hs-prx-smoke-$$"
smoke_cleanup() {
  docker rm -f "$SMOKE_NAME" >/dev/null 2>&1 || true
  docker volume rm "$SMOKE_NAME" >/dev/null 2>&1 || true
}

smoke_test() {
  local ref="$1" name="$SMOKE_NAME" status="" i=0
  echo "冒烟测试 ${ref} ..."
  docker run --rm --network none "$ref" version
  docker run --rm --network none --entrypoint /usr/lib/hs-prx/hs-prx-core "$ref" version >/dev/null \
    || die "镜像内的内核 /usr/lib/hs-prx/hs-prx-core 无法执行（是否为静态链接？）"

  trap smoke_cleanup EXIT
  docker volume create "$name" >/dev/null
  docker run -d --name "$name" --network none --init --user 65532:65532 --read-only --cap-drop ALL \
    --security-opt no-new-privileges:true -v "$name:/data" "$ref" >/dev/null

  # 等服务就绪且内核进程跑起来（最多 30 秒）。
  while [ "$i" -lt 30 ]; do
    if status="$(docker exec "$name" hs-prx status --json 2>/dev/null)" \
      && printf '%s\n' "$status" | sed -n '/"core"/,/}/p' | grep -q '"running": true'; then
      break
    fi
    status=""
    sleep 1
    i=$((i + 1))
  done
  if [ -z "$status" ]; then
    docker logs "$name" >&2 || true
    docker exec "$name" hs-prx status >&2 || true
    smoke_fail "30 秒内服务未就绪或内核未运行"
  fi
  if ! docker exec "$name" hs-prx healthcheck >/dev/null; then
    smoke_fail "hs-prx healthcheck 未通过（镜像 HEALTHCHECK 依赖它）"
  fi
  if [ "$SMOKE_FAILED" = "0" ]; then
    echo "冒烟测试通过：服务已就绪、内核在运行、healthcheck 正常"
  fi
  smoke_cleanup
  trap - EXIT
}

# SMOKE_STRICT=0 时只告警不退出（仅用于在旧代码上调试本脚本）。
smoke_fail() {
  if [ "$SMOKE_STRICT" = "1" ]; then
    die "冒烟测试失败：$*"
  fi
  echo "警告：冒烟测试项未通过：$*" >&2
  SMOKE_FAILED=1
}

# 本机架构排在最后：多架构导出结束后，本地标签指向能直接运行的镜像。
host_arch="$(docker version --format '{{.Server.Arch}}' 2>/dev/null || true)"
ORDERED=()
for arch in "${ARCH_LIST[@]}"; do
  [ "$arch" = "$host_arch" ] || ORDERED+=("$arch")
done
for arch in "${ARCH_LIST[@]}"; do
  [ "$arch" != "$host_arch" ] || ORDERED+=("$arch")
done

if [ "$PUSH" = "1" ]; then
  platforms=""
  for arch in "${ARCH_LIST[@]}"; do
    platforms="${platforms:+$platforms,}linux/${arch}"
  done
  tags=(--tag "${IMAGE}:${VERSION}")
  tag_note=""
  if [ "$LATEST" = "1" ]; then
    tags+=(--tag "${IMAGE}:latest")
    tag_note=" 与 latest"
  fi
  echo "推送 ${IMAGE}:${VERSION}${tag_note}（${platforms}）..."
  meta_file="$DIST_DIR/image-push-metadata.json"
  rm -f "$meta_file"
  build --platform "$platforms" --push --metadata-file "$meta_file" "${tags[@]}"
  PUSHED_DIGEST="$(sed -n 's/.*"containerimage\.digest"[[:space:]]*:[[:space:]]*"\(sha256:[0-9a-f]\{64\}\)".*/\1/p' "$meta_file" | head -n 1)"
  [ -n "$PUSHED_DIGEST" ] || die "无法从 $meta_file 读取本次推送的镜像摘要"
  echo "已推送：${IMAGE}@${PUSHED_DIGEST}"
fi

if [ "$SAVE" = "1" ]; then
  for arch in "${ORDERED[@]}"; do
    if [ "$PUSH" = "1" ]; then
      # 按本次推送的摘要拉取，避免同一版本标签被并发运行覆盖后导出到别的构建。
      echo "从仓库拉取 linux/${arch} 镜像（${PUSHED_DIGEST}）并导出..."
      # 上一个架构已导出完毕：先删掉本地同一清单摘要的引用与版本标签，否则经典镜像存储会报
      # "cannot overwrite digest"，无法在同一摘要下拉取另一个架构。
      docker image rm -f "${IMAGE}@${PUSHED_DIGEST}" "${IMAGE}:${VERSION}" >/dev/null 2>&1 || true
      docker pull --platform "linux/${arch}" "${IMAGE}@${PUSHED_DIGEST}"
      docker tag "${IMAGE}@${PUSHED_DIGEST}" "${IMAGE}:${VERSION}"
    else
      echo "构建 linux/${arch} 镜像并导出..."
      build --platform "linux/${arch}" --load --tag "${IMAGE}:${VERSION}"
    fi
    save_archive "$arch"
  done
fi

if [ "$SAVE" != "1" ] && [ "$PUSH" != "1" ]; then
  arch="${ARCH_LIST[0]}"
  build --platform "linux/${arch}" --load --tag "${IMAGE}:${VERSION}"
  check_local_arch "$arch"
  echo "已加载到本地 Docker：${IMAGE}:${VERSION}（linux/${arch}）"
  if [ "$SMOKE_TEST" = "1" ]; then
    smoke_test "${IMAGE}:${VERSION}"
  fi
fi
