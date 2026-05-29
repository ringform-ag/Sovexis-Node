# MODULES.md — Sovexis Node 模块索引与接口契约 v1.0

## 模块一览

| 模块 | 规格文档 | 核心类 | 版本 | 状态 |
|------|----------|--------|------|------|
| Noise 握手 | `NOISE_SPEC.md` | `SessionManager` | 1.0 | ✅ 已实现 |
| 加密存储 | `STORAGE_SPEC.md` | `PebbleProvider` | 1.0 | ✅ 已实现 |
| TSS 签名 | `TSS_SPEC.md` | `Signer` | 1.0 | ✅ 已实现 |
| HTTP API | `API_SPEC.md` | `Server` | 1.0 | ✅ 已实现 |
| mDNS 发现 | — | `MdnsService` | 1.0 | ✅ 已实现 |
| 信任评分 | — | `Scorer` | 1.0 | ✅ 已实现 |
| Wails GUI | `GUI_SPEC.md` | `App` | 1.0 | ✅ 代码就绪 |
| App 集成 | `ANDROID_INTEGRATION.md` | `MyNodeViewModel` | 1.0 | ✅ 已实现 |

## 接口契约摘要

| 模块 | 对外接口 | 调用方 |
|------|----------|--------|
| Noise | `AcceptHandshake(pubKey) → session` | App 端握手 |
| Noise | `Decrypt(sessionID, ciphertext) → plaintext` | Storage / TSS 中间件 |
| Noise | `Encrypt(sessionID, plaintext) → ciphertext` | Storage / TSS 中间件 |
| Noise | `GetStaticPublicKey() → pubKey` | GUI 公钥展示 + API `/healthz` |
| Storage | `Store(shardID, data) → receipt` | App 端备份 |
| Storage | `Retrieve(shardID) → data` | App 端恢复 |
| Storage | `Delete(shardID)` | App 端管理 |
| Storage | `GeneratePoSt(shardID, challenge) → proof` | App 端完整性验证 |
| TSS | `InitiateKeygen(sessionID, parties) → msg` | 协同密钥生成 |
| TSS | `Sign(sessionID, message) → signature` | 协同签名 |
| API | `GET /healthz` (公开) | App 端连接测试 |
| API | `POST /noise/handshake` (公开) | App 端握手 |
| API | `GET /trust/score/:nodeID` (公开) | 信任评分查询 |
| API | `POST /storage/*` (Noise认证) | 存储操作 |
| API | `POST /tss/*` (Noise认证) | TSS 操作 |

## 依赖关系

```
App.go (GUI 入口)
  └── api.Server (HTTP API)
        ├── noise.SessionManager (Noise IK)
        │     └── Ed25519 + Curve25519 (密钥交换)
        ├── storage.PebbleProvider (存储)
        │     └── Pebble DB + AES-GCM 加密
        ├── tss.Signer (签名)
        ├── discovery.MdnsService (发现)
        └── trust.Scorer (评分)
```

## 外部依赖（Android App 端）

| App 模块 | Node 接口 | 用途 |
|----------|----------|------|
| `MyNodeViewModel` | `GET /healthz` | 连接验证 |
| `CryptoCommLayer` | Noise handshake | 加密通道 |
| `VaultViewModel` (存储备份) | `POST /storage/store` | 分片上传 |
| `PaymentViewModel` (TSS) | `POST /tss/sign` | 高安全支付 |
| 管家副账号 (AI) | 未实现 | AI 推理 |

---
**维护者**：Sovexis 架构组
