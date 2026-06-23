# GUI_SPEC.md — Sovexis Node 图形化管理界面规格 v2.0

## 模块定位

基于 Wails v2 的桌面 GUI，为普通用户提供**零命令行**的 Node 管理体验。双击 exe 即可启动，关闭窗口后 Node 继续在后台运行。

> **目标用户：不懂命令行，想要直观管理自己节点的普通人。**

## 技术选型

| 组件 | 选型 | 说明 |
|------|------|------|
| 框架 | Wails v2 | Go 后端 + 系统 WebView 渲染 |
| 渲染引擎 | Edge WebView2（Windows） | Windows 10/11 已预装 |
| 前端 | Vanilla JS（无框架） | 纯 HTML/CSS/JS，体积最小化 |
| 图标 | CSS 绘制 | 不使用图片资源 |
| 主题 | 深色主题 | 主色 `#006D77`（与 App 端一致） |
| QR 码 | `github.com/skip2/go-qrcode` | Go 端生成 PNG → base64 → 前端 img 渲染 |
| 打包 | 单文件 exe | 双击运行，~32MB |

## 界面结构

```
┌──────────────────────────────────────────────┐
│  Sovexis Node · 个人加密网络服务节点           │
├──────────┬───────────────────────────────────┤
│  导航栏   │         内容区                     │
│ ● 仪表盘  │  三卡片状态 + 服务开关 + 快速操作    │
│ ○ 服务    │  存储/TSS/AI 独立管理              │
│ ○ 存储    │  数据目录 + 分片数量               │
│ ○ 网络    │  QR 码 + 公钥展示 + 已连接设备     │
│ ○ 日志    │  级别过滤 + 搜索                   │
│ ○ 设置    │  端口/目录/托盘/语言               │
├──────────┴───────────────────────────────────┤
│ ● 运行中  │  端口: 8100  │  运行时间: 2h 31m   │
└──────────────────────────────────────────────┘
```

## 网络页面（关键新增）

网络页面新增「添加节点 · 扫码绑定」卡片：

```
┌─────────────────────────────────────┐
│  添加节点 · 扫码绑定                  │
│  在 Sovexis App 中打开「我的节点」     │
│  →「扫描二维码添加」。               │
│                                     │
│  ┌─────────────────────────────┐    │
│  │                             │    │
│  │      [QR Code 512×512]      │    │
│  │                             │    │
│  └─────────────────────────────┘    │
│                                     │
│  或手动复制以下配对码粘贴到 App：      │
│  sovexis-binding:aB3xK...zY9:       │
│  127.0.0.1:8100            [复制]    │
└─────────────────────────────────────┘
```

QR 码内容格式（与 Android 端完全对齐）：
```
sovexis-binding:{pairingKey_seed_base64}:{ip}:{port}
```

## Go ↔ JS 绑定

`app.go` 暴露的方法通过 Wails 自动绑定到 `window.go.main.App`：

| Go 方法 | JS 调用 | 说明 |
|---------|---------|------|
| `GetNodeStatus()` | `callBackend('GetNodeStatus')` | 仪表盘数据 |
| `GetPublicKey()` | `callBackend('GetPublicKey')` | Noise 静态公钥（加密通信用） |
| `GetBindingQRCode()` | `callBackend('GetBindingQRCode')` | 绑定二维码（base64 PNG） |
| `GetBindingPairingCode()` | `callBackend('GetBindingPairingCode')` | 配对码文本（可手动复制） |
| `GetBindingSeed()` | `callBackend('GetBindingSeed')` | 配对密钥种子（调试用） |
| `GetServices()` | `callBackend('GetServices')` | 服务开关状态 |
| `RestartNode()` | `callBackend('RestartNode')` | 重启按钮 |
| `StopNode()` | `callBackend('StopNode')` | 停止按钮 |
| `GetSettings()` | `callBackend('GetSettings')` | 设置页加载 |
| `SaveSettings(s)` | `callBackend('SaveSettings', s)` | 设置页保存 |

## 事件系统

Go 端通过 `runtime.EventsEmit` 推送实时事件，前端通过 `runtime.EventsOn` 监听：

| 事件名 | 触发时机 | 数据 |
|--------|---------|------|
| `status` | HTTP 服务启动/停止 | `GetNodeStatus()` 结果 |
| `settings-saved` | 设置保存成功 | `GetSettings()` 结果 |
| `arbitration-ready` | 基石节点 >= 7 | `{pillarNodes, required}` |

## 前端文件

| 文件 | 内容 |
|------|------|
| `frontend/dist/index.html` | 6 页签 SPA 结构 |
| `frontend/dist/style.css` | 深色主题 + CSS 变量 + QR 码容器样式 |
| `frontend/dist/main.js` | 仪表盘/服务/网络（含 QR 码加载）/日志/设置逻辑 |

## 绑定密钥体系

Node 端有三类密钥，用途不同：

| 密钥 | 方法 | 用途 | 暴露方式 |
|------|------|------|---------|
| Noise 静态公钥 | `GetPublicKey()` | P2P 加密通信 | GUI 文本展示 + 复制按钮 |
| 绑定配对密钥（Seed） | `GetBindingSeed()` | App 端 HMAC 挑战-响应 | **QR 码 + 配对码文本** |
| 绑定配对公钥 | `/binding/public-key` | App 端公钥比对 | HTTP API |

> **关键区别**：`GetPublicKey()` 返回的是 Noise 静态公钥（加密通信用，Base64 文本展示）。
> `GetBindingSeed()` / QR 码中的 `pairingKey` 是 Ed25519 密钥对的 **32 字节种子（私钥材料）**，
> App 端用它作为 `HmacSHA256` 密钥进行绑定挑战-响应验证。
> **种子（Seed）不是公钥——两者是完全不同的密钥材料。**

## 约束

| 约束 | 值 |
|------|-----|
| 窗口默认尺寸 | 1024 × 720 |
| 最小窗口尺寸 | 800 × 600 |
| 字体 | 系统默认（system-ui, sans-serif） |
| QR 码尺寸 | 512 × 512 px |
| 无外部图片 | 所有图标 CSS 绘制 |
| 无 React/Vue | 纯 Vanilla JS |

# 规格版本：2.0
- 最后更新：2026-06-08
- 维护者：Sovexis 架构组
