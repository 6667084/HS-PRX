# HS-PRX 容器镜像（scratch：只含静态二进制、内置内核、规则集与 CA 证书）。
#
# 不要直接 `docker build .`：二进制由 scripts/build-linux.sh 预先交叉编译，内核取官方
# 静态链接（musl）版，再由 scripts/build-image.sh 整理到 dist/image-context/ 后构建：
#
#   ./scripts/build-image.sh            # 构建本机架构镜像并加载到本地 Docker
#   SAVE=1 ./scripts/build-image.sh     # amd64 + arm64 各自另存为可离线 docker load 的镜像包
#
# 本文件只有 FROM / COPY / ENV 等不需要在目标平台执行的指令，用 buildx 同时出
# amd64 与 arm64 时不需要 QEMU。

# CA 证书包直接取自基础镜像自带的文件（不执行 RUN）。拉不到 Docker Hub 时可传
# --build-arg CERTS_IMAGE=<镜像站>/library/alpine:3.22 替换。
ARG CERTS_IMAGE=alpine:3.22
FROM --platform=$BUILDPLATFORM ${CERTS_IMAGE} AS certs

FROM scratch
ARG TARGETARCH
ARG VERSION=dev

LABEL org.opencontainers.image.source="https://github.com/6667084/HS-PRX" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.licenses="MIT AND GPL-3.0-or-later"

COPY --from=certs /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt

# 根文件系统布局（由 scripts/build-image.sh 生成，全部属主 root、只读）：
#   /usr/bin/hs-prx                         静态链接（CGO_ENABLED=0）
#   /usr/lib/hs-prx/hs-prx-core             内置内核：未修改的 sing-box 官方静态版（GPL-3.0-or-later）
#   /usr/share/hs-prx/rules/*.srs           内置路由规则集
#   /usr/share/doc/hs-prx/                  LICENSE、内核 LICENSE、THIRD_PARTY_NOTICES.txt（含源码地址）
COPY dist/image-context/linux-${TARGETARCH}/ /
COPY LICENSE /usr/share/doc/hs-prx/LICENSE

# 属主为非 root、权限 0700 的空数据目录：命名卷首次挂载到 /data 时会继承这个属主与权限，
# 非 root 进程才能写入，其他用户读不到配置里的凭据。
COPY --chown=65532:65532 dist/image-context/data-root/ /

# 配置与数据都放在 /data 下（备份这一个卷即可）。HS_PRX_CONTAINER=1：应用自身不做
# 在线自升级（升级请换镜像），内核与规则更新写入数据卷。
# 镜像不内置 tzdata，日志时间为 UTC；需要本地时区时自行挂载 /usr/share/zoneinfo 并设 TZ。
ENV HS_PRX_CONFIG_DIR=/data/config \
    HS_PRX_DATA_DIR=/data/state \
    HS_PRX_CONTAINER=1

USER 65532:65532
VOLUME /data

# scratch 里没有 curl / wget，健康检查用程序自带的子命令（请求运行时监听地址的 /healthz）。
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
  CMD ["/usr/bin/hs-prx", "healthcheck"]

# serve --daemon：前台运行守护服务（日志输出到 docker logs）。
# 不自动生成登录凭据：json-file 日志会长期保存，密码不能写进启动日志。首次使用时执行
#   docker exec -it hs-prx hs-prx web passwd
# 生成账号密码（只在执行者的终端显示一次）。
ENTRYPOINT ["/usr/bin/hs-prx"]
CMD ["serve", "--daemon"]
