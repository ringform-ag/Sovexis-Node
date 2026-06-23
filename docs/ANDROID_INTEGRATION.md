# ANDROID_INTEGRATION.md — App ↔ Node 集成链路规格 v2.0

## 模块定位

定义 Sovexis Android App 与 Node 之间的完整连接、认证、绑定、通信链路。涵盖从 App 端扫码/手动输入到建立 HMAC 绑定的全流程。

## 链路总览

```
App「我的节点」页面                        Node Wails GUI
─────────────────                        ─────────────
1a. 扫 描 Node QR 码（自动填 IP/端口/密钥）  ◀── GUI「网络」页签显示 QR + 配对码文本
1b. 或手 动输入 IP + 端口 + 公钥 + 密钥      ◀── 公钥从 GUI「网络」页签复制
2. 点击「添加」→ 卡片开关自动连接
3. connectNode() 执行密码学连接
   ├── GET /healthz（健康检查，仅确认在线）
   ├── GET /binding/public-key（获取 Ed25519 公钥）
   ├── 公钥比对（不匹配 → 弹窗确认）
   ├── registerRemotePublicKey() + PreConfiguredKeys
   ├── 生成 32 字节随机 challenge
   ├── HMAC-SHA256(pairingKey_seed, challenge)
   ├── POST /binding/verify {challenge, response}
   └── verified=true → BOUND（持久化到 EncryptedSharedPreferences）
```

## 密码学绑定时序

```
Phase 1 — 健康检查
  App → GET http://{ip}:{port}/healthz
  Node → 200 OK（不解析 JSON，仅确认在线）

Phase 2 — 获取绑定公钥
  App → GET http://{ip}:{port}/binding/public-key
  Node → {"publicKey":"<Ed25519 base64>"}
  App: 比对本地存储公钥 vs 返回公钥
  匹配 → 继续
  不匹配 → showKeyMismatch=true → 用户确认弹窗

Phase 3 — 公钥注册（Noise 通信预备）
  App → cryptoCommLayer.registerRemotePublicKey(nodeDid, keyBytes)
  App → PreConfiguredKeys.registerPublicKey(nodeDid, keyBytes)

Phase 4 — HMAC 挑战-响应绑定
  App: challenge = SecureRandom.nextBytes(32)
  App: response = HMAC-SHA256(pairingKey_seed_base64 → bytes, challenge)
  App → POST /binding/verify {"challenge":"...","response":"..."}
  Node: expected = HMAC-SHA256(pairingKey.Seed(), challenge)
  Node: hmac.Equal(expected, response)
  verified=true → auto-bind deviceDid → persist
  Node → {"verified":true,"status":"bound"}

Phase 5 — 持久化
  App: persistBindingState(nodeId, BOUND)
  App: UI 显示 "已绑定"（绿色）
```

## 二维码格式（双端对齐）

```
sovexis-binding:{pairingKey_seed_base64}:{ip}:{port}
```

| 字段 | 来源 | 说明 |
|------|------|------|
| `pairingKey_seed_base64` | Node `BindingManager.GetPairingSeed()` | Ed25519 私钥种子（32 字节）→ Base64 |
| `ip` | Node GUI 显示的 IP（默认 127.0.0.1） | App 端自动填充 |
| `port` | Node 配置端口（默认 8100） | App 端自动填充 |

## Node 端关键 API

| 端点 | 方法 | 说明 | App 调用时机 |
|------|------|------|-------------|
| `/healthz` | GET | 健康检查 | `connectNode()` 第一步 |
| `/binding/public-key` | GET | 返回绑定配对公钥（Ed25519） | `connectNode()` 公钥比对 |
| `/binding/verify` | POST | HMAC 挑战-响应验证 | `connectNode()` 绑定验证 |
| `/binding/status` | GET | 查询绑定状态 | 可选：启动时检查 |
| `/noise/handshake` | POST | Noise IK 握手 | `CryptoCommLayer.send()` 自动触发 |
| `/storage/store` | POST | 存储加密分片 | 保险箱备份 |
| `/storage/retrieve/{shardID}` | GET | 检索分片 | 保险箱恢复 |
| `/tss/sign` | POST | TSS 协同签名 | 高安全支付 |
| `/payment/submit` | POST | 提交签名交易 | 支付操作 |
| `/trust/profile/:nodeDid` | GET | 信用评分查询 | 节点信誉显示 |

## App 端关键文件

| 文件 | 职责 |
|------|------|
| `MyNodeScreen.kt` | UI：节点卡片 + 添加弹窗（QR 扫码入口 + IP/端口/公钥/配对密钥输入）+ 状态显示（已绑定/已连接/未连接）+ 公钥变更确认弹窗 |
| `MyNodeViewModel.kt` | 核心逻辑：`connectNode()` 密码学连接流程、`verifyBinding()` HMAC 验证、`BindingStatus` 状态机、persistBindingState 持久化 |
| `CryptoCommLayer.kt` | 加密层：`registerRemotePublicKey()` + Noise IK 握手 + 加密通信 |
| `PreConfiguredKeys` | 白名单：存储 Node 公钥供重启后复用 |
| `LanTcpTransportAdapter.kt` | 传输层：WebSocket 连接 |

## 绑定状态机

```
UNBOUND ──→ connectNode() 成功 + verifyBinding=true ──→ BOUND
UNBOUND ──→ connectNode() 成功 + pairingKey 为空   ──→ 保持 UNBOUND（仅 HTTP 连接）
BOUND   ──→ 节点公钥变更                              ──→ KEY_CHANGED
BOUND   ──→ 用户关闭开关                              ──→ UNBOUND（状态重置）
```

## UI 状态映射

| 状态 | 显示文字 | 颜色 |
|------|---------|------|
| 未连接 | "未连接" | 灰色 (#9AA0A6) |
| 连接中 | "连接中" | 黄色 (#FBBC04) |
| 已连接、未绑定（无配对密钥） | "已连接，点击绑定" | 黄色 |
| 已绑定 | "已绑定" | 绿色 (#34A853) |
| 身份已变更 | "身份已变更" | 红色 (#E53935) |

## 网络配置（App 端）

`network_security_config.xml` 需允许局域网明文 HTTP：

```xml
<domain-config cleartextTrafficPermitted="true">
    <domain includeSubdomains="false">192.168.1.100</domain>
    <domain includeSubdomains="false">192.168.137.1</domain>
    <domain includeSubdomains="false">localhost</domain>
    <domain includeSubdomains="false">127.0.0.1</domain>
</domain-config>
```

**注意**：Android `<domain>` 标签仅支持精确 IP 匹配，不支持 CIDR。

## QR 扫码依赖

| 依赖 | 版本 | 用途 |
|------|------|------|
| `com.google.zxing:core` | 3.5.3 | QR 码解码核心 |
| `com.journeyapps:zxing-android-embedded` | 4.3.0 | Android 扫码 UI 封装 |
| `ScanContract` | (bundled) | Compose 集成扫码 |

## 错误处理

| 场景 | App 表现 |
|------|---------|
| Node 不可达 | 显示"节点不可达" |
| 无法获取公钥 | 显示"无法获取节点公钥" |
| 公钥不匹配 | showKeyMismatch=true → 弹出确认弹窗（"节点公钥已变更"） |
| HMAC 验证失败 | 显示"节点身份验证未通过" |
| 网络超时 | 显示"连接失败，请检查网络配置" |

## 已知问题与限制

| 问题 | 状态 |
|------|------|
| P1 Bug 修复（签名验证 + 日志轮转 + 分片 Delete + 零填充 + stewardMgr nil） | ✅ 已修复 |
| WebSocket 传输层（LanTcpTransportAdapter）尚未接入 connectNode() | 🔲 Phase 2 |
| Node 端 WebSocket `/ws` 端点尚未实现 | 🔲 Phase 2 |
| Android `connectNode()` 拆分为 `Dispatchers.IO`（修复 NetworkOnMainThreadException） | ✅ 已修复 |
| QR 扫码已接入 AddNodeSheet | ✅ 已实现 |

# 规格版本：2.0
- 最后更新：2026-06-08
- 维护者：Sovexis 架构组
