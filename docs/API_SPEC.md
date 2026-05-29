# API_SPEC.md — Sovexis Node HTTP API 规格 v1.0

## 模块定位

HTTP API 层是 Node 对外服务的唯一入口。所有请求经过 Gin 路由 → 中间件链路 → 业务处理器。

## 端点一览

### 公开端点（无需认证）

| 端点 | 方法 | 说明 | 速率限制 |
|------|------|------|---------|
| `/healthz` | GET | 存活检查 + 公钥 + DID + 版本 | 无 |
| `/readyz` | GET | 就绪检查（存储 + Noise 均可用） | 无 |
| `/metrics` | GET | Prometheus 指标 | 无 |
| `/noise/handshake` | POST | Noise IK 握手 | 5 req/min/IP |
| `/trust/score/:nodeID` | GET | 查询节点信任评分 | 60 req/min/IP |
| `/discovery/nodes` | GET | mDNS 发现的局域网节点列表 | 60 req/min/IP |

### 认证端点（需 Noise Session）

| 端点 | 方法 | 认证头 | 说明 | 速率限制 |
|------|------|--------|------|---------|
| `/storage/store` | POST | `X-Session-ID` | 存储加密分片 | 10 req/s/IP |
| `/storage/retrieve/{shardID}` | GET | `X-Session-ID` | 检索分片 | 10 req/s/IP |
| `/storage/delete/{shardID}` | DELETE | `X-Session-ID` | 删除分片 | 10 req/s/IP |
| `/storage/proof` | POST | `X-Session-ID` | 存储证明 | 10 req/s/IP |
| `/tss/keygen` | POST | `X-Session-ID` | TSS 密钥生成 | 10 req/s/IP |
| `/tss/sign` | POST | `X-Session-ID` | TSS 签名 | 10 req/s/IP |

## 中间件链

```
请求 → requestLogger（日志）
     → nulByteFilter（NUL 字节拒绝）
     → rateLimiter（速率限制）
     → noiseAuth（Noise 认证，仅认证端点）
     → 业务 Handler
```

## `/healthz` 响应

```json
{
    "status": "alive",
    "version": "0.1.0",
    "timestamp": 1717000000,
    "publicKey": "pWxkG7q3...",
    "did": "node:a1b2c3d4e5f6..."
}
```

## `/noise/handshake` 请求/响应

请求：
```json
{
    "peerPublicKey": "base64_encoded_32byte_curve25519_key"
}
```

响应：
```json
{
    "sessionID": "uuid-v4",
    "responderPubKey": "base64_encoded_32byte_ed25519_public_key"
}
```

## `/storage/store` 请求/响应

请求（Headers: `X-Session-ID: uuid`）：
```json
{
    "shardID": "unique_shard_identifier",
    "data": "base64_encoded_encrypted_data"
}
```

响应：
```json
{
    "receipt": {
        "shardID": "...",
        "size": 1024,
        "storedAt": "2026-05-29T14:30:00Z",
        "hash": "sha256hex..."
    }
}
```

## 错误响应格式

所有错误统一格式：
```json
{
    "error": "人类可读的错误描述"
}
```

HTTP 状态码：

| 状态码 | 含义 |
|--------|------|
| 200 | 成功 |
| 400 | 请求参数无效 |
| 401 | 缺少或无效的 Noise Session |
| 404 | 分片不存在 |
| 413 | 请求体太大（>10MB） |
| 429 | 速率限制 |
| 500 | 内部错误 |
| 503 | 服务未就绪（存储/Noise 未初始化） |

## 服务器配置

```go
&http.Server{
    Addr:         ":8100",
    ReadTimeout:  30 * time.Second,
    WriteTimeout: 30 * time.Second,
    IdleTimeout:  60 * time.Second,
}
```

# 规格版本：1.0
- 最后更新：2026-05-29
- 维护者：Sovexis 架构组
