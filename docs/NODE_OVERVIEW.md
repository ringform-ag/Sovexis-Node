# NODE_OVERVIEW.md — Sovexis Node 项目起源与愿景 v1.0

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

## 当前阶段：GUI MVP (Phase 1)

| 阶段 | 内容 | 状态 |
|------|------|------|
| **Phase 0** | CLI 模式：Noise + Pebble + TSS + HTTP API | ✅ 已完成 |
| **Phase 1** | Wails GUI：仪表盘 + 服务开关 + 公钥展示 + 日志 + 设置 | ✅ 代码就绪，待编译 |
| **Phase 2** | Network 页：设备列表、断开管理 | 🔲 规划中 |
| **Phase 3** | 开机自启 + 系统托盘 + 多语言 | 🔲 规划中 |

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
