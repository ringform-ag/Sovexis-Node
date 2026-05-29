# SECURITY_SPEC.md — Sovexis Node 安全边界与约束 v1.0

## 模块定位

定义 Node 在运行时的安全边界、攻击面防御策略和开发者必须遵守的红线。本文档对 Node 的所有模块具有**强制执行效力**，任何违规必须阻塞发行。

## 一、安全原则

1. **Node 是哑终端，不是智能节点**：不接受未加密请求，不主动发起计算。
2. **公钥交换走带外通道**：禁止通过网络查询公钥（MITM 窗口防御）。
3. **加密分片零知识**：Node 可存储分片但无法解密内容。
4. **会话密钥不落盘**：仅存在于内存中，Node 重启后所有会话失效。

## 二、攻击面与防御

### 2.1 HTTP API 层

| 攻击面 | 防御措施 |
|--------|---------|
| NUL 字节注入 | `nulByteFilter()` 中间件：拒绝 URL Path / Body 含 `\x00` 的请求 |
| 请求体过大 | 限制 10MB |
| 恶意 JSON 反序列化 | Gin `ShouldBindJSON` 自动验证类型 |
| 速率滥用 | `/noise/handshake` 5 req/min/IP；认证端点 10 req/s/IP |
| 未认证访问存储 | `noiseAuth()` 中间件：验证 `X-Session-ID` 头 |

### 2.2 Noise 层

| 攻击面 | 防御措施 |
|--------|---------|
| PSK 攻击 (CVE-2026-24785) | 禁用 PSK 模式，仅使用 IK |
| 密钥猜测 | 32 字节密钥空间，暴力不可行 |
| 重放攻击 | 每次加密使用递增 nonce，解密时验证 |
| 会话劫持 | sessionID 为随机 UUID，不可预测 |
| 密钥泄露 | 轮换后旧密钥 `fill(0)` 清零 |

### 2.3 存储层

| 攻击面 | 防御措施 |
|--------|---------|
| 明文存储 | AES-GCM 加密，密钥从 HKDF 派生 |
| 数据篡改 | PoSt（Proof of Storage）挑战-响应验证 |
| 磁盘扫描 | Pebble 数据目录权限 0700 |
| 路径穿越 | shardID 拒绝 NUL 字节 + `/` |

### 2.4 系统层

| 攻击面 | 防御措施 |
|--------|---------|
| 静态密钥文件泄露 | 文件权限 0600，目录 0700 |
| 端口扫描 | 默认 8100，用户可自定义 |
| mDNS 投毒 | 仅发现，不信任未握手节点 |
| 内存转储 | 敏感密钥使用后清零 |

## 三、开发者红线

### 3.1 禁止事项

- ❌ 禁止接受未加密的存储/TSS 请求
- ❌ 禁止通过网络查询任何公钥
- ❌ 禁止将会话密钥写入磁盘
- ❌ 禁止在日志中输出密钥或会话 ID
- ❌ 禁止使用 PSK 模式（Noise）
- ❌ 禁止接受超过 10MB 的请求体
- ❌ 禁止 `shardID` 中包含 NUL 字节或路径分隔符

### 3.2 必须事项

- ✅ 所有公开端点必须有速率限制
- ✅ 数据目录必须 0700，密钥文件必须 0600
- ✅ 会话轮换后必须清零旧密钥
- ✅ HTTP 请求体必须完整读取（防止 Slowloris）
- ✅ 每个请求必须记录日志（方法 + 路径 + 状态码 + 耗时）

## 四、发行前安全检查清单

| 检查项 | 频次 |
|--------|------|
| 搜索代码中无 `fmt.Sprintf` 含密钥字段 | 每次发行 |
| 确认所有 `fill(0)` 调用未被编译器优化去除 | 每次发行 |
| 确认 `dataDir` 权限为 0700 | 每次发行 |
| 确认 `noise_static.key` 权限为 0600 | 每次发行 |
| 运行 `go vet` 零错误 | 每次构建 |
| 对公开端点做 fuzz 测试 | 每次大版本 |

## 五、合规参考

- [OWASP API Security Top 10 (2023)](https://owasp.org/API-Security/)
- [Noise Protocol Framework - Security Considerations](https://noiseprotocol.org/noise.html#security-considerations)
- [NIST SP 800-57 Part 1 - Key Management](https://csrc.nist.gov/publications/detail/sp/800-57-part-1/rev/5/final)

# 规格版本：1.0
- 最后更新：2026-05-29
- 维护者：Sovexis 架构组
