# NOISE_SPEC.md — Sovexis Node Noise IK 握手协议规格 v1.0

## 模块定位

Noise 模块是 Node 与 Android App 之间安全通信的基础层。它基于 Noise IK 协议，Node 作为 Responder（响应方）被动接受握手请求。

> **设计原则：Node 从不主动发起握手，始终等待 App 端连接。**

## 技术选型

| 组件 | 选型 | 说明 |
|------|------|------|
| 握手模式 | Noise IK | 发起方明文发静态密钥，响应方加密发 |
| 密钥交换 | Curve25519 (ECDH) | `golang.org/x/crypto/curve25519` |
| 对称加密 | ChaCha20-Poly1305 | `golang.org/x/crypto/chacha20poly1305` |
| 签名算法 | Ed25519 | 静态密钥对 |
| 静态密钥存储 | 文件系统 | `noise_static.key`（权限 0600） |

## 数据模型

### NoiseSession

```go
type NoiseSession struct {
    SessionID   string
    PeerPubKey  [32]byte
    SharedKey   [32]byte
    SendKey     [32]byte
    ReceiveKey  [32]byte
    MessageCount uint64
    CreatedAt   time.Time
    LastUsedAt  time.Time
}
```

### SessionManager

```go
type SessionManager struct {
    staticKey [32]byte           // Ed25519 私钥
    sessions  map[string]*NoiseSession
}
```

## 核心 API

### 初始化

```go
// 加载已有静态密钥，或生成新密钥对
func NewSessionManager(dataDir string) (*SessionManager, error)
```

### 静态公钥

```go
// 返回 Ed25519 公钥的 32 字节原始形式
// App 端通过 Base64 编码显示给用户
func (sm *SessionManager) GetStaticPublicKey() []byte
```

### 握手

```go
// AcceptHandshake 作为 Responder 接受握手
// initiatorPubKey: 32 字节 Curve25519 公钥（来自 App 端）
// 返回 NoiseSession（包含共享密钥）
func (sm *SessionManager) AcceptHandshake(initiatorPubKey []byte) (*NoiseSession, error)
```

### 加解密

```go
// Decrypt 使用会话密钥解密
func (sm *SessionManager) Decrypt(sessionID string, ciphertext []byte) ([]byte, error)

// Encrypt 使用会话密钥加密
func (sm *SessionManager) Encrypt(sessionID string, plaintext []byte) ([]byte, error)
```

### 会话轮换

```go
// 满足以下任一条件时触发：
// - 消息数 >= 1000
// - 会话时长 >= 1 小时
func (sm *SessionManager) RotateSession(sessionID string) (*NoiseSession, error)
```

## 握手流程

```
App (Initiator)                    Node (Responder)
     │                                    │
     │  POST /noise/handshake              │
     │  {"peerPublicKey": "base64..."}     │
     ├───────────────────────────────────►│
     │                                    │ AcceptHandshake(pubKey)
     │                                    │ → ECDH 计算共享密钥
     │                                    │ → 派生 sendKey / receiveKey
     │  {"sessionID":"...",               │
     │   "responderPubKey":"..."}          │
     │◄───────────────────────────────────┤
     │                                    │
     │  后续请求带 X-Session-ID 头          │
     ├───────────────────────────────────►│
     │                                    │ Decrypt / Encrypt
```

## 安全约束

| 规则 | 说明 |
|------|------|
| 禁止 PSK 模式 | 防止 CVE-2026-24785 |
| 静态密钥文件权限 | 必须 0600 |
| 会话轮换 | 1000 条消息或 1 小时，取先触发的条件 |
| 轮换后清理旧密钥 | 重置为 0 后丢弃 |
| 禁止降级协商 | 固定 IK 模式，不协商 |
| 解密失败不回滚 | 不修改任何状态 |

## 公钥分发

App 端获取 Node 公钥的方式（按优先级）：

1. **手动输入**：用户在 App「我的节点」页面粘贴 Node 控制台输出的 Base64 公钥
2. **HTTP `/healthz`**：`GET /healthz` 返回 `{"publicKey":"..."}`
3. **二维码**（规划中）：Node GUI 生成二维码，App 扫描

> **禁止通过网络查询公钥**：防止中间人攻击窗口。

## 测试要求

- 握手成功：App 提供正确公钥，返回有效 sessionID
- 握手失败：App 提供无效公钥（非 32 字节或随机数据），返回错误
- 解密成功：发送加密消息，解密得原文一致
- 轮换触发：模拟 1001 条消息，自动轮换

# 规格版本：1.0
- 最后更新：2026-05-29
- 维护者：Sovexis 架构组
