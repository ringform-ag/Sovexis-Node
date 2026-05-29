# TSS_SPEC.md — Sovexis Node 阈值签名协同规格 v1.0

## 模块定位

TSS 模块实现 2-of-2 阈值签名（2P-ECDSA），Node 作为**被动签名方**，仅响应来自 Android App 的合法签名请求。

> **Node 从不主动发起签名。手机端发起 → Node 协同计算 → 返回份额。**

## 技术选型

| 组件 | 选型 | 说明 |
|------|------|------|
| 签名算法 | 2P-ECDSA | 两方阈值签名 |
| 密钥生成 | 分布式密钥生成（DKG） | 多方协同生成共享密钥 |
| 会话管理 | 内存存储 | 会话 5 分钟超时自动清理 |
| 传输 | Noise 加密通道 | 签名消息在加密通道内传递 |

## 数据模型

### Signer

```go
type Signer struct {
    mu       sync.Mutex
    sessions map[string]*TSSSession
}

type TSSSession struct {
    SessionID   string
    PartyCount  int            // 参与方数量（默认 2）
    Threshold   int            // 阈值（默认 2）
    CreatedAt   time.Time
    ExpiresAt   time.Time
    State       SessionState
    KeyShares   [][]byte
}
```

## 核心 API

```go
// 初始化密钥生成会话
func (s *Signer) InitiateKeygen(sessionID string, partyCount int) (string, error)

// 协同签名
func (s *Signer) Sign(sessionID string, message []byte) ([]byte, error)
```

## HTTP API

| 端点 | 方法 | 认证 | 说明 |
|------|------|------|------|
| `/tss/keygen` | POST | Noise | `{"sessionID":"...", "partyCount":2}` → 初始化密钥生成 |
| `/tss/sign` | POST | Noise | `{"sessionID":"...", "message":"base64..."}` → 签名 |

## 签名流程

```
App (Initiator)                    Node (Responder)
     │                                    │
     │  1. POST /tss/keygen                │
     │     {"sessionID","partyCount":2}     │
     ├───────────────────────────────────►│ InitiateKeygen()
     │                                    │ → 生成密钥份额
     │  {"status":"initiated"}             │
     │◄───────────────────────────────────┤
     │                                    │
     │  2. POST /tss/sign                  │
     │     {"sessionID","message":"..."}   │
     ├───────────────────────────────────►│ Sign(msg)
     │                                    │ → 计算签名份额
     │  {"status":"completed",             │
     │   "signature":"base64..."}          │
     │◄───────────────────────────────────┤
     │                                    │
     │  3. App 端合并两个份额 → 完整签名      │
```

## 约束

| 约束 | 值 |
|------|-----|
| 会话超时 | 5 分钟 |
| 默认阈值 | 2（2-of-2） |
| 签名消息编码 | Base64 |
| 未认证访问 | 返回 401 |

## 安全说明

| 规则 | 说明 |
|------|------|
| Node 不持有完整私钥 | 仅计算自己的份额 |
| 签名消息经 Noise 加密 | 传输过程不可窃听 |
| 会话超时自动清理 | 防止残留状态 |
| 不持久化密钥份额 | 仅存内存，Node 重启丢失 |

# 规格版本：1.0
- 最后更新：2026-05-29
- 维护者：Sovexis 架构组
