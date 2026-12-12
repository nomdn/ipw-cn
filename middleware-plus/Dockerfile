# syntax=docker/dockerfile:1
# middleware-plus 全家桶镜像：一个容器同时跑 控制台前端 + 中间件 + 内置反代。
#
#   - 前端 dist 由镜像自带，nginx 直接伺服（不依赖外部静态托管）
#   - nginx 是源码编译的最小裁剪版（去掉 rewrite/gzip/ssl/mail 等），无需 pcre/zlib/openssl
#     依赖，buildx 下随目标架构原生编译，天然支持 amd64 / arm64 / armv7
#   - 对外只暴露一个端口（默认 8080）：静态资源、/admin/*、/setup、业务转发、节点上报、
#     托管配置全走它；容器内部 API 固定 8091、WS 固定 8092，改容器内端口没必要
#   - 数据落 /app/data（SQLite），挂卷即持久化
ARG NGINX_VERSION=1.28.0

# ---------- 阶段 1：前端 ----------
# 构建产物与架构无关，固定在构建机原生平台跑，不吃 QEMU
FROM --platform=$BUILDPLATFORM node:22-alpine AS frontend
WORKDIR /src/frontend
COPY frontend/package.json frontend/pnpm-lock.yaml ./
# 不用 corepack：frontend/package.json 没有 packageManager 字段，corepack 会解析到不确定版本
RUN npm install -g pnpm@10 && pnpm install --frozen-lockfile
COPY frontend/ ./
RUN pnpm build

# ---------- 阶段 2：中间件二进制 ----------
# buildx 注入 TARGETOS/TARGETARCH，交叉编译无 QEMU；普通 docker build 时两者为空，
# Go 回退宿主机平台，行为与旧 Dockerfile 一致
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG TARGETOS
ARG TARGETARCH
ARG TARGETVARIANT
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_TIME=unknown
ENV CGO_ENABLED=0
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
# TARGETVARIANT 是 buildx 的 "v7"/"v6" 写法，Go 的 GOARM 只要数字
RUN set -eux; \
    case "$TARGETVARIANT" in \
      v7) export GOARM=7 ;; \
      v6) export GOARM=6 ;; \
    esac; \
    GOOS=${TARGETOS:-$(go env GOHOSTOS)} GOARCH=${TARGETARCH:-$(go env GOHOSTARCH)} \
    go build -ldflags "-s -w -X main.VERSION=${VERSION} -X main.COMMIT=${COMMIT} -X main.BUILD_TIME=${BUILD_TIME}" \
    -o /out/middleware-plus .

# ---------- 阶段 3：源码编译最小 nginx ----------
# 只保留本镜像需要的模块：静态文件 + 反向代理 + WebSocket 升级头。
# 去掉 rewrite/gzip/ssl/mail 后不依赖 pcre/zlib/openssl，配置也走不到那些指令。
# buildx 下本阶段在目标架构上原生编译，产物即目标架构。
FROM alpine:3.21 AS nginx-build
ARG NGINX_VERSION
RUN apk add --no-cache make gcc musl-dev linux-headers
ADD https://nginx.org/download/nginx-${NGINX_VERSION}.tar.gz /tmp/nginx.tar.gz
RUN set -eux; \
    tar -C /tmp -xzf /tmp/nginx.tar.gz; \
    cd /tmp/nginx-${NGINX_VERSION}; \
    ./configure \
      --prefix=/etc/nginx \
      --sbin-path=/usr/local/bin/nginx \
      --conf-path=/etc/nginx/nginx.conf \
      --pid-path=/tmp/nginx.pid \
      --error-log-path=/dev/stderr \
      --http-log-path=/dev/stdout \
      --without-http_rewrite_module \
      --without-http_gzip_module \
      --without-http_ssi_module \
      --without-http_userid_module \
      --without-http_auth_basic_module \
      --without-http_autoindex_module \
      --without-http_geo_module \
      --without-http_map_module \
      --without-http_split_clients_module \
      --without-http_referer_module \
      --without-http_uwsgi_module \
      --without-http_scgi_module \
      --without-http_memcached_module \
      --without-http_empty_gif_module \
      --without-http_browser_module \
      --without-mail_pop3_module \
      --without-mail_imap_module \
      --without-mail_smtp_module; \
    make -j"$(nproc)"; \
    strip objs/nginx; \
    mkdir -p /out/etc; \
    cp objs/nginx /out/; \
    # mime.types 一起带走：静态资源按扩展名回 Content-Type 要用它
    cp conf/mime.types /out/etc/

# ---------- 阶段 4：辅助——证书/时区/用户/目录（构建机原生平台） ----------
# arm/v7 目标架构的用户态是 32 位 ARM，arm64 构建机不保证能直接执行——运行阶段一旦有
# RUN（apk/adduser/chmod/chown），缓存失效那次就会 exec format error（同 middleware-go
# 的 c287e74 修复）。把需要执行指令的准备工作都放到 $BUILDPLATFORM 阶段，运行阶段零 RUN。
FROM --platform=$BUILDPLATFORM alpine:3.21 AS runtime-files
RUN apk add --no-cache ca-certificates tzdata \
    && adduser -D -H -s /sbin/nologin appuser \
    && mkdir -p /app/data /etc/nginx

# ---------- 阶段 5：运行时（零 RUN） ----------
FROM alpine:3.21

# 证书、时区与用户条目（架构无关，从构建机原生平台拷入）
COPY --from=runtime-files /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=runtime-files /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=runtime-files /etc/passwd /etc/passwd
COPY --from=runtime-files /etc/shadow /etc/shadow
COPY --from=runtime-files /etc/group /etc/group

# 可写目录：entrypoint 要写 /app 下的 setting.json 与 /etc/nginx 下的 nginx.conf。
# --chown 由构建器设置元数据，不在目标架构执行指令。/tmp 保留 alpine 默认 1777，nginx.pid 照常可写。
COPY --from=runtime-files --chown=appuser:appuser /app /app
COPY --from=runtime-files --chown=appuser:appuser /etc/nginx /etc/nginx

# 各阶段产物；--chmod 替代原 chmod +x RUN，同样不执行目标架构指令
COPY --from=nginx-build --chmod=0755 /out/nginx /usr/local/bin/nginx
COPY --from=nginx-build /out/etc/mime.types /etc/nginx/mime.types
COPY docker/nginx.conf /etc/nginx/nginx.conf.template
COPY --chmod=0755 docker/entrypoint.sh /entrypoint.sh
COPY --from=frontend /src/frontend/dist /app/console
COPY --from=build --chmod=0755 /out/middleware-plus /app/middleware-plus
COPY setting.json.example /app/setting.json.example
# 容器内固定端口：API 8091 / WS 8092（nginx.conf 按 127.0.0.1:8091|8092 写死）；
# CONSOLE_PORT 只改 nginx 对外监听。TRUSTED_PROXIES 默认信任本机反代，限流才按真实客户端 IP 分桶
ENV PORT=8091 \
    WS_PORT=8092 \
    DATA_DIR=/app/data \
    TRUSTED_PROXIES=127.0.0.1 \
    CONSOLE_PORT=8080
USER appuser
WORKDIR /app
VOLUME /app/data
EXPOSE 8080
ENTRYPOINT ["/entrypoint.sh"]
