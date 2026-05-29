# BUILD.md — Sovexis Node 构建指南 v1.0

## 环境要求

| 工具 | 版本 | 说明 |
|------|------|------|
| Go | 1.26+ | 编译后端 |
| Wails CLI | v2.x | `go install github.com/wailsapp/wails/v2/cmd/wails@latest` |
| WebView2 | 系统内置 | Windows 10/11 已预装，无需额外安装 |
| GCC/MinGW | 最新 | CGO 依赖（Windows 需安装 MinGW-w64） |

## 项目结构

```
Sovexis node/
├── main.go                          # Wails GUI 入口
├── app.go                           # Go 后端（Wails 生命周期 + 13 个前端绑定方法）
├── wails.json                       # Wails 配置
├── frontend/dist/                   # GUI 前端（Vanilla JS，无框架）
│   ├── index.html                   # 6 页签 SPA
│   ├── style.css                    # 深色主题 + 全部 CSS 图标
│   └── main.js                      # 仪表盘/服务/网络/日志/设置逻辑
├── cmd/sovexis-node/main.go         # CLI 入口（保留）
├── internal/
│   ├── api/server.go                # Gin HTTP API（healthz / noise / storage / tss / trust）
│   ├── noise/                       # Noise IK 握手（静态公钥 + 会话管理）
│   ├── storage/                     # Pebble 存储（加密分片 + PoSt 证明）
│   ├── tss/                         # TSS 阈值签名（keygen + sign）
│   ├── discovery/                   # mDNS 局域网发现
│   └── trust/                       # 信任评分
└── docs/                            # 项目文档
```

## 构建步骤

### CLI 模式（纯后端）

```bash
cd "Sovexis node"
go build -ldflags="-s -w" -o build/sovexis-node.exe ./cmd/sovexis-node
```

### GUI 模式（Wails）

```bash
cd "Sovexis node"
go mod tidy                    # 拉取 Wails 依赖
wails build                    # 产出 Sovexis Node.exe（单文件）
```

构建产物：`build/bin/Sovexis Node.exe`（~8MB，双击即可运行）

### 交叉编译（ARM64 / Raspberry Pi）

```bash
GOOS=linux GOARCH=arm64 go build -ldflags="-s -w" -o build/sovexis-node-arm64 ./cmd/sovexis-node
```

## 运行

```bash
# CLI 默认配置（端口 8100）
./build/sovexis-node

# 自定义端口和数据目录
./build/sovexis-node --port 8100 --data-dir ~/.sovexis-node/data
```

首次启动自动创建 `~/.sovexis-node/data/` 目录结构：
```
~/.sovexis-node/data/
├── noise/                    # Noise 静态密钥 + 会话数据
├── storage/                  # Pebble 数据库
└── trust/                    # 信任评分存储
```

## 关键依赖

```go
require (
    github.com/cockroachdb/pebble v1.1.1       // 嵌入式 KV 存储
    github.com/gin-gonic/gin v1.10.0           // HTTP 框架
    github.com/hashicorp/mdns v1.0.4           // 局域网发现
    github.com/prometheus/client_golang v1.20  // Prometheus 指标
    golang.org/x/crypto v0.36.0               // Curve25519 + ChaCha20
    github.com/wailsapp/wails/v2              // GUI 框架
)
```

## Docker

```bash
docker build -t sovexis-node .
docker run -p 8100:8100 -v ~/.sovexis-node:/data sovexis-node
```

## 已知限制

- Wails GUI 仅 Windows（Mac/Linux 需交叉编译对应平台的 Wails 版本）
- CLI 模式下无 GUI，公钥从控制台复制
- AI 推理服务尚未实现，GUI 中灰显

# 构建版本：1.0
- 最后更新：2026-05-29
- 维护者：Sovexis 架构组
