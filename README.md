# Sovexis Node · 桌面端节点

**版本**: v0.1.0 MVP  
**平台**: Linux / macOS / Windows  
**架构**: x86_64, ARM64, ARMv7

## 核心定位

Sovexis Node 是一个**被动协同计算单元**，仅响应来自 Android 端（用户主设备）的合法请求。

- **设计原则**: Node 从不主动发起签名操作，所有计算请求必须由手机端发起并验证
- **安全边界**: 加密分片本地存储，密钥材料不离 Node
- **部署场景**: 家庭节点（Raspberry Pi / 旧 PC）/ 云服务器

## 技术栈

| 组件 | 技术选型 | 版本 |
|------|----------|------|
| 语言 | Go | 1.26+ |
| HTTP 框架 | Gin | v1.10 |
| 嵌入式数据库 | Pebble | v1.1 |
| 加密协议 | Noise IK | golang.org/x/crypto |
| 密钥管理 | TSS | 自实现 |
| GUI 框架 | Wails v2 | 最新 |

## 快速开始

### 构建

```bash
# CLI 模式
go build -ldflags="-s -w" -o build/sovexis-node ./cmd/sovexis-node

# GUI 模式（需先安装 Wails CLI）
wails build

# 交叉编译 (ARM64 / Raspberry Pi)
GOOS=linux GOARCH=arm64 go build -ldflags="-s -w" -o build/sovexis-node-arm64 ./cmd/sovexis-node
```

### 运行

```bash
# CLI 模式
./build/sovexis-node --port 8100 --data-dir ~/.sovexis-node/data

# GUI 模式：双击 Sovexis Node.exe
```

### Docker

```bash
docker build -t sovexis-node .
docker run -p 8100:8100 -v ~/.sovexis-node:/data sovexis-node
```

## 项目结构

```
sovexis-node/
├── main.go                          # Wails GUI 入口
├── app.go                           # Go 后端（Wails 生命周期 + 前端绑定）
├── wails.json                       # Wails 配置
├── frontend/dist/                   # GUI 前端（Vanilla JS）
│   ├── index.html / style.css / main.js
├── cmd/sovexis-node/main.go         # CLI 入口（保留）
├── internal/
│   ├── api/server.go                # Gin HTTP API
│   ├── noise/session.go             # Noise IK 握手 + 会话管理
│   ├── storage/provider.go          # Pebble 加密存储
│   ├── tss/signer.go                # TSS 阈值签名
│   ├── discovery/mdns.go            # mDNS 局域网发现
│   └── trust/scorer.go              # 信任评分
└── docs/                            # 规格文档
```

## HTTP API

| 端点 | 方法 | 说明 | 认证 |
|------|------|------|------|
| `/healthz` | GET | 存活检查 + 公钥 + DID + 版本 | 无 |
| `/readyz` | GET | 就绪检查 | 无 |
| `/metrics` | GET | Prometheus 指标 | 无 |
| `/noise/handshake` | POST | Noise IK 握手 | 无 |
| `/storage/store` | POST | 存储分片 | Noise |
| `/storage/retrieve/{shardID}` | GET | 检索分片 | Noise |
| `/storage/delete/{shardID}` | DELETE | 删除分片 | Noise |
| `/storage/proof` | POST | 存储证明 | Noise |
| `/tss/keygen` | POST | TSS 密钥生成 | Noise |
| `/tss/sign` | POST | TSS 签名请求 | Noise |
| `/trust/score/{nodeID}` | GET | 查询评分 | 无 |

## 文档体系

| 文档 | 内容 |
|------|------|
| [`NODE_OVERVIEW.md`](docs/NODE_OVERVIEW.md) | 项目起源与愿景 |
| [`BUILD.md`](docs/BUILD.md) | 构建指南与依赖清单 |
| [`MODULES.md`](docs/MODULES.md) | 模块索引与接口契约 |
| [`NOISE_SPEC.md`](docs/NOISE_SPEC.md) | Noise IK 握手协议规格 |
| [`STORAGE_SPEC.md`](docs/STORAGE_SPEC.md) | 加密分片存储规格 |
| [`TSS_SPEC.md`](docs/TSS_SPEC.md) | 阈值签名协同规格 |
| [`API_SPEC.md`](docs/API_SPEC.md) | HTTP API 规格 |
| [`GUI_SPEC.md`](docs/GUI_SPEC.md) | Wails GUI 界面规格 |
| [`ANDROID_INTEGRATION.md`](docs/ANDROID_INTEGRATION.md) | App ↔ Node 集成链路 |
| [`SECURITY_SPEC.md`](docs/SECURITY_SPEC.md) | 安全边界与约束 |

## 安全约束

- 所有外部输入拒绝 NUL 字节
- HTTP API 速率限制: 10 req/s/IP (认证端点), 60 req/s/IP (公开端点)
- Noise 会话每 1000 条消息或 1 小时自动轮换
- 不使用 PSK 模式 (CVE-2026-24785 防御)
- Pebble 数据目录权限 0700

## 联系方式

- **架构组**: wierbluce@outlook.com
- **Issue 追踪**: https://github.com/sovexis/node/issues

---

**"主权基础设施，从你家地下室开始。"**
