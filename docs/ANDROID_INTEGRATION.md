# ANDROID_INTEGRATION.md — App ↔ Node 集成链路规格 v1.0

## 模块定位

定义 Sovexis Android App 与 Node 之间的完整连接、认证、通信链路。涵盖从 App 端用户输入 Node 信息到建立 Noise 加密通道的全流程。

## 链路总览

```
App「我的节点」页面                        Node 控制台 / GUI
─────────────────                        ─────────────────
1. 用户输入 IP + 端口                      ▶ Node 启动
                                          ├── 控制台输出 Base64 公钥
2. 用户粘贴公钥                            ◀（从控制台复制）
3. 点击「连接」                            ▶
   ├── GET /healthz (HTTP 明文)           ├── 返回 {"status","publicKey","did","version"}
   ├── 公钥比对                              │
   ├── registerRemotePublicKey()            │
   ├── PreConfiguredKeys.register()         │
   └── UI: 🔒 "Noise IK 已就绪"              │
4. 后续操作                                 │
   └── CryptoCommLayer.send()              ├── Noise IK 握手 → encrypt → Node 解密
```

## 连接时序

```
Phase 1 — 健康检查（HTTP 明文）
  App → GET http://{ip}:{port}/healthz
  Node → {"status":"alive","version":"0.1.0","publicKey":"...","did":"node:..."}

Phase 2 — 公钥验证
  App 比对：手动输入公钥 vs 服务器返回公钥
  匹配 → 存储公钥 + DID
  不匹配 → 弹出警告弹窗，用户决定信任或断开

Phase 3 — 公钥注册
  App → cryptoCommLayer.registerRemotePublicKey(nodeDid, keyBytes)
  App → PreConfiguredKeys.registerPublicKey(nodeDid, keyBytes)
  App → 持久化到 EncryptedSharedPreferences

Phase 4 — Noise IK 握手（延迟触发）
  App CryptoCommLayer.send() 触发
  App → POST /noise/handshake {"peerPublicKey":"..."}
  Node → {"sessionID":"...","responderPubKey":"..."}
```

## App 端关键文件

| 文件 | 职责 |
|------|------|
| `MyNodeScreen.kt` | UI：IP/端口/公钥输入 + 连接按钮 + 服务开关 |
| `MyNodeViewModel.kt` | 逻辑：`connect()` → HTTP 健康检查 → 公钥注册 |
| `CryptoCommLayer.kt` | 加密层：`registerRemotePublicKey()` + `send()` |
| `PreConfiguredKeys` | 白名单：存储 Node 公钥供重启后复用 |
| `LanTcpTransportAdapter.kt` | 传输层：WebSocket 连接（Phase 2 联调用） |

## Node 端关键 API

| 端点 | 方法 | 说明 | App 调用时机 |
|------|------|------|-------------|
| `/healthz` | GET | 返回 status + publicKey + did + version | `connect()` 健康检查 |
| `/noise/handshake` | POST | Noise IK 握手 | `CryptoCommLayer.send()` 自动触发 |
| `/storage/store` | POST | 存储加密分片 | 保险箱备份开关开启后 |
| `/storage/retrieve/{shardID}` | GET | 检索分片 | 保险箱恢复 |
| `/tss/sign` | POST | TSS 协同签名 | 高安全支付模式 |

## 网络配置（App 端）

`network_security_config.xml` 需允许局域网明文 HTTP：

```xml
<domain-config cleartextTrafficPermitted="true">
    <domain includeSubdomains="false">192.168.1.100</domain>
    <domain includeSubdomains="false">192.168.137.1</domain>
    <domain includeSubdomains="false">localhost</domain>
</domain-config>
```

**注意**：Android `<domain>` 标签仅支持精确 IP 匹配，不支持 CIDR。

## 错误处理

| 场景 | App 表现 |
|------|---------|
| HTTP 连接超时 | 显示"连接失败，请检查网络配置和节点公钥" |
| Node 返回非 200 | 显示"节点响应异常: {code}" |
| 公钥不匹配 | 弹出"节点公钥已变更"弹窗，用户选择信任/断开 |
| 公钥 Base64 解码失败 | 跳过注册，允许仅 HTTP 连接（`noiseKeyRegistered=false`） |

## 已知问题与限制

| 问题 | 状态 |
|------|------|
| `connect()` 运行在 `Dispatchers.IO`（修复前为 Main 线程导致 NetworkOnMainThreadException） | ✅ 已修复 |
| `network_security_config` 缺少默认 IP `192.168.1.100` | ✅ 已修复 |
| WebSocket 传输层（LanTcpTransportAdapter）尚未接入 connect() | 🔲 Phase 2 |
| Node 端 WebSocket `/ws` 端点尚未实现 | 🔲 Phase 2 |

# 规格版本：1.0
- 最后更新：2026-05-29
- 维护者：Sovexis 架构组
