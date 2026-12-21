# XDownload H-09：Linux/Docker headless 服务镜像（linux/amd64）
# 口径：引擎 --headless（纯 RPC + WebUI，无托盘/窗口），WebUI dist 由
# internal/webui/webui.go:17 的 go:embed dist/* 内嵌，无需运行期静态文件。
# 构建链脱敏口径与主链一致：CGO_ENABLED=0 + -trimpath。

# ---------- 构建阶段 ----------
FROM golang:1.26-alpine AS build

ENV CGO_ENABLED=0 \
    GOOS=linux \
    GOARCH=amd64

WORKDIR /src

# 先拷模块清单，利用层缓存
COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ cmd/
COPY internal/ internal/

RUN go build -trimpath -ldflags "-s -w" -o /out/xdownload ./cmd/XDownload

# ---------- 运行阶段 ----------
FROM alpine:3.21

# CA 证书（HTTPS 下载必需）+ tzdata（时区，默认 UTC）
RUN apk add --no-cache ca-certificates tzdata wget \
    && adduser -D -H -u 10001 xdownload

COPY --from=build /out/xdownload /usr/bin/xdownload

# 容器默认配置：RPC 绑 0.0.0.0（桌面默认 127.0.0.1 在容器内无法对外）。
# 持久化数据统一落 /data（下载、rpc.token、日志、BT 元数据）。
COPY docker/config.json /etc/xdownload/config.json

ENV APPDATA=/data/app \
    LANG=C.UTF-8 \
    TZ=UTC

USER xdownload

EXPOSE 16800 21301
VOLUME ["/data"]

# WebUI HTTP 探测（exec 形式；/ui/ 走 go:embed 内嵌页，200 即健康；
# 该端点只读静态页，不需要 token）
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD ["wget", "-qO-", "http://127.0.0.1:16800/ui/"]

ENTRYPOINT ["/usr/bin/xdownload"]
CMD ["--headless", "--config", "/etc/xdownload/config.json", "--dir", "/data/downloads"]
