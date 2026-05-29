# 构建阶段
FROM --platform=$BUILDPLATFORM docker.io/library/golang:1.26-alpine AS builder

# 安装构建依赖
RUN apk add --no-cache git ca-certificates tzdata

# 设置工作目录
WORKDIR /build

# 预加载依赖（利用 Docker 缓存）
COPY go.mod go.sum ./
RUN go mod download

# 复制源代码
COPY . .

# 设置交叉编译参数
ARG TARGETOS
ARG TARGETARCH
ARG CGO_ENABLED=0

# 构建应用
RUN CGO_ENABLED=${CGO_ENABLED} GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -ldflags="-s -w" -o /app/sovexis-node \
    ./cmd/sovexis-node

# 运行阶段
FROM docker.io/library/alpine:3.20

# 安装运行时依赖
RUN apk add --no-cache ca-certificates tzdata \
    && adduser -D -g '' appuser

# 创建数据目录
RUN mkdir -p /data && chown -R appuser:appuser /data

# 复制二进制文件
COPY --from=builder /app/sovexis-node /usr/local/bin/

# 复制入口脚本
COPY docker/entrypoint.sh /entrypoint.sh
RUN chmod +x /entrypoint.sh

# 切换到非 root 用户
USER appuser

# 暴露端口
EXPOSE 8100

# 健康检查
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
    CMD wget --no-verbose --tries=1 --spider http://localhost:8100/healthz || exit 1

# 入口点
ENTRYPOINT ["/entrypoint.sh"]
