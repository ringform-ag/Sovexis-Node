# STORAGE_SPEC.md — Sovexis Node 加密分片存储规格 v1.0

## 模块定位

Storage 模块负责接收、存储和检索来自 Android App 的**加密数据分片**。Node 端无法解密分片内容——加密/解密完全在 App 端完成。

> **Node 是哑存储单元：存储分片，验证完整性，不解密内容。**

## 技术选型

| 组件 | 选型 | 说明 |
|------|------|------|
| 存储引擎 | Pebble (CockroachDB) | 嵌入式 LSM-tree KV 存储 |
| 分片加密 | AES-256-GCM（App 端） | Node 端存储已加密的分片 |
| 完整性验证 | PoSt（Proof of Storage） | 挑战-响应证明分片未损坏 |

## 数据模型

### StoreReceipt

```go
type StoreReceipt struct {
    ShardID    string    `json:"shardID"`
    Size       int64     `json:"size"`
    StoredAt   time.Time `json:"storedAt"`
    Hash       string    `json:"hash"`      // SHA-256({shardID}+{data})
}
```

### PoStProof

```go
type PoStProof struct {
    ShardID    string    `json:"shardID"`
    Challenge  string    `json:"challenge"`
    Response   string    `json:"response"`   // HMAC-SHA256(challenge, data)
    GeneratedAt time.Time `json:"generatedAt"`
}
```

## 核心 API

```go
// PebbleProvider 存储提供者
type PebbleProvider struct { ... }

// 存储分片（10MB 上限）
func (p *PebbleProvider) Store(shardID string, data []byte) (*StoreReceipt, error)

// 检索分片
func (p *PebbleProvider) Retrieve(shardID string) ([]byte, error)

// 删除分片
func (p *PebbleProvider) Delete(shardID string) error

// 生成存储证明（完整性验证）
func (p *PebbleProvider) GeneratePoSt(shardID string, challenge []byte) (*PoStProof, error)
```

## HTTP API

| 端点 | 方法 | 认证 | 说明 |
|------|------|------|------|
| `/storage/store` | POST | Noise | `{"shardID":"...", "data":"base64..."}` → 存储 |
| `/storage/retrieve/{shardID}` | GET | Noise | 返回 `{"shardID":"...", "data":"base64..."}` |
| `/storage/delete/{shardID}` | DELETE | Noise | 删除分片 |
| `/storage/proof` | POST | Noise | `{"shardID":"...", "challenge":"base64..."}` → PoStProof |

## 约束

| 约束 | 值 |
|------|-----|
| 最大分片大小 | 10 MB |
| 数据库路径 | `{dataDir}/storage/` |
| 数据库权限 | 0700 |
| 并发安全 | 读写锁保护 |

## 安全说明

| 规则 | 说明 |
|------|------|
| shardID 校验 | 拒绝 NUL 字节 (`\x00`) |
| 分片太大 | 返回 413 (Content Too Large) |
| 分片不存在 | 返回 404 |
| 未认证访问 | 返回 401（`noiseAuth` 中间件拦截） |

# 规格版本：1.0
- 最后更新：2026-05-29
- 维护者：Sovexis 架构组
