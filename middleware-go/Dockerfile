# 多架构构建：buildx 会注入 TARGETOS/TARGETARCH，构建阶段固定在构建机原生平台
# （--platform=$BUILDPLATFORM）交叉编译，目标架构无需 QEMU 模拟；未用 buildx 时
# TARGETOS/TARGETARCH 为空，Go 默认取宿主机平台，普通 docker build 仍然可用
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG TARGETOS
ARG TARGETARCH
ARG TARGETVARIANT
ENV GO111MODULE=on \
    CGO_ENABLED=0 \
    GOOS=${TARGETOS} \
    GOARCH=${TARGETARCH}
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
# TARGETVARIANT 是 buildx 的 "v7"/"v6" 写法，Go 的 GOARM 只要数字；不映射时 GOARCH=arm 默认按 GOARM=6 编译
RUN set -eux; \
    case "$TARGETVARIANT" in \
      v7) export GOARM=7 ;; \
      v6) export GOARM=6 ;; \
    esac; \
    go build -o main .

# 运行阶段：这一层不执行任何目标架构的指令。
# arm/v7 镜像的用户态是 32 位 ARM，而构建机（arm64 实例）不保证能直接跑 AArch32——
# 在这里 RUN apk/adduser 会 exec format error（实测同一批任务里 arm/v7 有的实例能跑、
# 有的不能）。所以证书、用户与家目录都在构建机原生平台（$BUILDPLATFORM）上准备好再拷进来：
# 这些文件与架构无关，二进制本身已在 build 阶段交叉编译完成。
FROM --platform=$BUILDPLATFORM alpine:latest AS runtime-files
RUN apk --no-cache add ca-certificates && adduser -D appuser && chown appuser:appuser /home/appuser

FROM alpine:latest

# 证书包与预置用户（含 appuser 的 /etc/passwd、/etc/shadow、/etc/group 条目）
COPY --from=runtime-files /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=runtime-files /etc/passwd /etc/passwd
COPY --from=runtime-files /etc/shadow /etc/shadow
COPY --from=runtime-files /etc/group /etc/group
COPY --from=runtime-files --chown=appuser:appuser /home/appuser /home/appuser

USER appuser

WORKDIR /home/appuser

# 从构建阶段复制二进制文件
COPY --from=build /app/main .

EXPOSE 8080
CMD ["./main"]
