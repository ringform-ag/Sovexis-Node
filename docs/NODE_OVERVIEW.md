# NODE_OVERVIEW.md — Sovexis Node 项目起源与愿景 v2.0

## 项目名称
Sovexis Node · 个人加密网络服务节点

## 创建者
ringform

## 项目定位

Sovexis Node 是 Sovexis 生态的**被动协同计算单元**。它不是一个独立应用，而是一个**静默运行的后台服务**，仅响应来自 Android 端（用户主设备）的合法请求。

> **Node 从不主动发起任何操作。它只是用户的数字主权在本地网络中的物理延伸。**

## 为什么需要 Node

| 场景 | 没有 Node | 有 Node |
|------|----------|---------|
| 异地备份 | 数据仅存手机，丢失即永久丧失 | 加密分片上传至 Node，手机丢失可恢复 |
| TSS 协同签名 | 单点私钥泄露风险 | 2-of-2 阈值签名，即使手机被盗也无法单独签名 |
| AI 推理 | 依赖云端 API，隐私无保障 | 私有模型部署在 Node，AI 请求不经第三方 |
| 数据主权 | 数据存在服务商服务器 | 数据存储在自己的硬件上 |

## 技术哲学

- **被动响应，不主动发起**：Node 永远等待手机端请求，不会主动推送、扫描或签名。
- **加密分片，零知识存储**：Node 存储的是加密后的分片，无法解密内容。
- **信任最小化**：Node 不做任何超出职责的计算。公钥交换通过二维码/手动粘贴完成，禁止网络查询公钥。
- **硬件无关**：可以是 Raspberry Pi、旧 PC、云服务器——只要跑得动 Go。
- **终身资历制**：信用评分从第一天开始线性累积，不衰减。主账号私钥丢失后信用不可恢复。

## 当前阶段：v2.0 联调就绪

| 阶段 | 内容 | 状态 |
|------|------|------|
| **Phase 0** | Noise P2P 通道、安全日志（AES-GCM 加密）、纠删码分片（Reed-Solomon K=5 N=10） | ✅ 已完成 |
| **Phase 1** | Payment Gateway（交易签名验证 + 账本）、Trust Oracle（LV 1-60 信用体系）、节点绑定（HMAC 挑战-响应） | ✅ 已完成 |
| **Phase 2** | P2P 信任同步（gossip 协议 TTL=5）、Storage Market（合约 PENDING→ACTIVE→DISPUTED 生命周期、PoSt/PDP/PoR 证明） | ✅ 已完成 |
| **Phase 3** | 管家AI 模型框架（GGUF 加载 + 叮嘱约束引擎）、仲裁委员会 Beta 占位（503 + pillarNodes:1/7）、质押/空间防护 | ✅ 已完成 |
| **联调** | Android ↔ Node 密码学绑定链路 + 二维码扫码绑定 | ✅ 已完成 |
| **下一步** | 双端联调测试 + P2P 网络实际运行 | 🔲 进行中 |

## 密码学绑定链路

```
┌──────────────────┐       HMAC 挑战-响应        ┌──────────────────┐
│  Sovexis App     │ ←── HTTP POST /binding/──→  │  Sovexis Node    │
│  (Android 15)    │       verify                │  (Win/Mac/Linux) │
└────────┬─────────┘                             └────────┬─────────┘
         │                                                │
         │  ① Node GUI 生成 QR 码                          │
         │  ② App 扫 码 / 手动粘贴配对密钥                 │
         │  ③ App 生成随机 challenge                      │
         │  ④ POST /binding/verify {challenge, response}  │
         │  ⑤ Node 计算 HMAC-SHA256(seed, challenge)      │
         │  ⑥ 比对一致 → 绑定成功，持久化                  │
         │                                                │
         │  Noise IK 握手（后续加密通信自动触发）           │
         │                                                │
```

**二维码格式**（双端对齐）：
```
sovexis-binding:{pairingKey_seed_base64}:{ip}:{port}
```

**关键设计**：
- `pairingKey` 是 Ed25519 密钥对的 **32 字节种子（Seed）**，不是公钥
- Android 端用 Seed 作为 `HmacSHA256` 的密钥进行挑战-响应
- Node 端 `BindingManager.VerifyBinding()` 用相同 Seed 计算期望值并比对
- 二维码为物理信道交换——防止 MITM，密钥不经过网络传输

## 数字凭证系统（Digital Credential System）

### 核心设计原则：凭证即消息

Sovexis 网络中所有有意义的信息传递，背后都有一份可验证的主权凭证。安卓端是人机交互边界，Node 端是网络代理。两端之间传递的不是"状态快照"，而是主权授权凭证。凭证是 Sovexis 区别于其他 P2P 网络的根本设计哲学。

### 凭证类型清单

Sovexis 定义了八类凭证，覆盖终端与节点之间、节点与节点之间的所有主权授权场景：

| 编号 | 类型 | 签发者 | 持有者 | 用途 | 传递通道 | 生命周期 |
|------|------|--------|--------|------|----------|----------|
| C-01 | 代理权凭证 | 主账号 | Node 端管家 | 授权管家代表主账号执行节点操作 | 绑定通道 | 绑定→解绑 |
| C-02 | 身份委派凭证 | 主账号（或持代理权的管家） | Node 端管家 | 以指定副账号身份在 P2P 网络中活动 | WebSocket 绑定通道 | 切换副账号→切换回或锁定 |
| C-03 | 交易确认凭证 | Node 端管家 | 安卓端（主账号） | 确认或拒绝支付交易 | WebSocket 推送 | 单次交易 |
| C-04 | 存储合约凭证 | 合约双方 | 合约双方 | 存储容量、期限、质押等合约条款 | P2P 加密通道 | 合约创建→完成/争议 |
| C-05 | 信用证明凭证 | Trust Oracle | 被评分节点 | 向其他节点出示可信评分 | P2P 加密通道 | 评分更新周期 |
| C-06 | TSS 签名份额凭证 | 主账号 | Node 端管家 | 持有并参与协同签名 | 绑定通道+P2P | 绑定期间 |
| C-07 | Agent 任务授权凭证 | 主账号 | Node 端管家 | 授权 Agent 执行指定任务范围 | WebSocket 绑定通道 | 任务发起→完成/取消 |
| C-08 | 代理人授权凭证（预留） | 主账号 | 外部独立 DID | 指定非子身份的外部代理人管理资产 | 待定 | 后续迭代定义 |

### 统一凭证格式

所有凭证使用统一的 JSON-LD 兼容格式，与现有 Ed25519 签名体系、DID 文档绑定完全嵌合，不引入新的密码学原语。

```json
{
  "@context": "https://sovexis.io/credentials/v1",
  "id": "cred:uuid",
  "type": "AgentDelegation | IdentityDelegation | TransactionConfirmation | StorageContract | TrustProof | TSSShare | TaskAuthorization | AgentAuthorization",
  "version": "1.0",

  "issuer": {
    "did": "did:sovexis:xxx",
    "delegation_chain": ["cred:parent_cred_id"]
  },

  "holder": {
    "did": "did:sovexis:xxx",
    "role": "butler | user | node"
  },

  "subject": {
  },

  "permissions": {
    "can_sign": true,
    "can_pay": false,
    "can_contract": true,
    "can_delegate": false,
    "can_broadcast": true
  },

  "validity": {
    "issued_at": "2026-06-18T10:00:00Z",
    "expires_at": "2026-06-25T10:00:00Z",
    "revocable": true
  },

  "proof": {
    "type": "Ed25519Signature2020",
    "created": "2026-06-18T10:00:00Z",
    "verification_method": "did:sovexis:issuer_did#keys-1",
    "proof_value": "base58..."
  }
}
```

**与现有加密体系嵌合要点**：
- 签名算法使用 Ed25519，与 Noise IK 握手、TSS 签名模块保持一致
- 验证方法字段指向签发者 DID 文档中的公钥 ID，复用现有 DID 解析器
- 委派链以凭证 ID 列表编码，验证时递归解析每个凭证，确认完整授权链路
- 有效期采用可选 `expires_at`，不设即为永久有效，直到签发者主动撤销
- 撤销通过签发者 DID 文档中的 `revokedCredentials` 列表记录，节点定期同步

### 委派链验证规则

凭证的 `delegation_chain` 字段记录了完整授权链路。验证时按以下规则递归检查：

1. 解析当前凭证的 `delegation_chain`，获取父凭证 ID
2. 向父凭证的签发者请求或本地查证父凭证
3. 验证父凭证的 `permissions.can_delegate` 必须为 `true`
4. 父凭证必须在有效期内且未被撤销
5. 父凭证的 `holder` 必须是当前凭证的 `issuer`
6. 递归直至父凭证为空（此时签发者必须是主账号 DID）

示例链：Agent 任务授权凭证 → 身份委派凭证 → 代理权凭证 → 主账号（根）。链上任意一环失效，下游全部凭证自动失效。

### 撤销机制

- 签发者可随时主动撤销凭证，撤销记录写入其 DID 文档的 `revokedCredentials` 字段
- 当代理权凭证被撤销时，基于它签发的所有下游凭证自动失效
- Node 端 CredentialManager 定期轮询凭证签发者的撤销列表，发现撤销后立即回退安全状态
- 安全回退规则：代理权凭证撤销 → 管家全部功能锁定；身份委派凭证撤销 → 退回到主账号身份

### 扩展预留

- `type` 字段为枚举，后续社区可通过提案新增凭证类型（如服务商授权转移等）
- `permissions` 字段的布尔值可随新凭证类型扩展新权限项
- 凭证格式版本号 `version` 用于后续格式演进，保证向后兼容

### 实现模块索引

| 端 | 模块 | 说明 |
|------|------|------|
| Node 端 | `internal/butler/credential/manager.go` | 凭证管理器（存储/验证/出示/撤销） |
| Node 端 | `internal/butler/credential/types.go` | 凭证数据结构和类型枚举 |
| 安卓端 | `io.sovexis.credential.CredentialIssuer` | 凭证签发器（签发/验证/撤销） |
| P2P 增强 | `internal/p2p/types.go` → `PeerInfo.ActiveDID` | 握手时提取活跃身份 DID |
| P2P 增强 | `internal/api/handler_p2p.go` | 握手消息携带凭证并验证 |
| WebSocket | `internal/api/websocket.go` | `credential_issued` / `revoke_credential` / `credential_ack` / `credential_revoked` 消息处理 |

## 节点唯一标识

| 场景 | 标识符 | 说明 |
|------|--------|------|
| P2P 广播 | DID | `did:sovexis:node:0x{64位}` |
| 信用评分查询 | DID | Trust Oracle 以 DID 为键 |
| 存储合约 | DID | 合约双方以 DID 标识 |
| Noise 握手 | 公钥（握手阶段） | 握手完成后通过 DID 确认身份 |
| 节点绑定 | DID + 配对密钥 | 绑定关系以 DID 为键 |
| 硬重置绑定 | DID 不变，密钥重新生成 | 信用/合约/P2P 关系全部保留 |

> DID 从设备身份派生（非密钥派生），硬重置绑定不改变 DID。

## 与 Android App 的关系

```
┌──────────────────┐       Noise IK 握手        ┌──────────────────┐
│  Sovexis App     │ ←─── HTTP/WebSocket ────→  │  Sovexis Node    │
│  (Android 15)    │       mDNS 发现             │  (Win/Mac/Linux) │
└──────────────────┘                             └──────────────────┘
  用户主设备                                       家庭节点/云服务器
  - 身份 + 签名                                    - 存储备份
  - 支付 + 凭证                                    - TSS 协同
  - AI Agent                                      - AI 推理
```

## 文档体系

| 文档 | 内容 |
|------|------|
| `NODE_OVERVIEW.md` | 本文件 |
| `BUILD.md` | 构建指南与依赖 |
| `MODULES.md` | 模块索引与接口契约 |
| `NOISE_SPEC.md` | Noise IK 握手协议规格 |
| `STORAGE_SPEC.md` | 加密分片存储规格 |
| `TSS_SPEC.md` | 阈值签名协同规格 |
| `API_SPEC.md` | HTTP API 规格 |
| `GUI_SPEC.md` | Wails GUI 界面规格 |
| `ANDROID_INTEGRATION.md` | App ↔ Node 集成链路 |
| `SECURITY_SPEC.md` | 安全边界与约束 |

---

**"主权基础设施，从你家地下室开始。"**

*— ringform，2026*

# 规格版本：2.0
- 最后更新：2026-06-18
- 维护者：Sovexis 架构组
