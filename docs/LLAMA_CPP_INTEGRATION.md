# Sovexis Node · llama.cpp 主权推理部署指南

**方案**：llama.cpp 编译为 Windows DLL → Go CGo 链接 → Node 进程内直接加载 GGUF 模型
**优势**：无外部 HTTP 服务依赖、数据不出进程、无需安装 Ollama

---

## 第一步：编译 llama.dll

以**管理员**身份打开 PowerShell，进入项目根目录：

```powershell
cd 'Sovexis_node'
powershell .\build_llama.ps1
```

脚本自动完成：
1. `git clone https://github.com/ggerganov/llama.cpp`（depth=1，约 50MB）
2. `cmake -DBUILD_SHARED_LIBS=ON` 配置
3. `make -j` 编译 `libllama.dll`
4. 安装到 `Sovexis_node\lib\` 目录

**耗时**：约 5-15 分钟（取决于 CPU）

**前置条件**：
- MSYS2 UCRT64 环境（`C:\msys64\ucrt64\bin`）：提供 gcc/g++ 编译器
- CMake 3.20+（`C:\Program Files\CMake\bin`）：构建系统
- Git

**产物**：
```
lib/
├── bin/llama.dll           ← 运行时 DLL（~4 MB）
├── bin/ggml.dll            ← ggml 运行时
├── bin/ggml-base.dll       ← ggml 基础库
├── bin/ggml-cpu.dll        ← ggml CPU 后端
├── lib/libllama.dll.a      ← CGo 导入库（~3 MB）
└── include/                ← C API 头文件
    ├── llama.h
    ├── ggml.h
    ├── ggml-cpu.h
    └── ...
```

## 第二步：下载 GGUF 模型

推荐中文模型（按需选择一个）：

| 模型 | 大小 | 说明 |
|------|------|------|
| `qwen2.5-7b-instruct-q4_k_m.gguf` | 4.7 GB | 中文最佳，推荐 |
| `qwen2.5-3b-instruct-q4_k_m.gguf` | 2.0 GB | 轻量版 |
| `qwen2.5-1.5b-instruct-q4_k_m.gguf` | 1.0 GB | 极速版 |

下载方式：

```powershell
# 方式1：huggingface 直链
New-Item -ItemType Directory -Force models | Out-Null
Invoke-WebRequest -Uri "https://huggingface.co/Qwen/Qwen2.5-7B-Instruct-GGUF/resolve/main/qwen2.5-7b-instruct-q4_k_m.gguf" -OutFile "models\qwen2.5-7b.gguf"

# 方式2：huggingface-cli
pip install huggingface_hub
huggingface-cli download Qwen/Qwen2.5-7B-Instruct-GGUF qwen2.5-7b-instruct-q4_k_m.gguf --local-dir models
```

## 第三步：主权构建

```powershell
# 确保 MSYS2 gcc 在 PATH 中
$env:PATH = "$pwd\lib\bin;C:\msys64\ucrt64\bin;$env:PATH"

# 主权构建（带 llama.cpp 推理能力）
go build -tags llama -o sovexis-node.exe
```

构建产物：`sovexis-node.exe`（~54 MB，含 CGo 链接的 llama.cpp）

## 第四步：加载模型

在 Sovexis Node GUI 中：
1. 进入「管家」→「模型配置」标签
2. 点击「📁 选择模型文件」，选择 `.gguf` 文件
3. 调整推理参数（上下文窗口 = 4096，批处理 = 512，线程数 = 4）
4. 点击「加载模型」

或通过 API：
```bash
curl -X POST http://localhost:8100/steward/model/load \
  -H "Content-Type: application/json" \
  -H "X-Session-ID: <session>" \
  -d '{"path": "models/qwen2.5-7b.gguf"}'
```

---

## 方案架构

| 组件 | 文件 | 作用 |
|------|------|------|
| CGo 桥接 | `llama_bridge.go` (`//go:build llama`) | LoadGGUF() → LLamaContext.Generate() 全流程 |
| 编译脚本 | `build_llama.ps1` | 一键编译 llama.cpp → `lib/bin/llama.dll` |
| 推理实现 | `inference_cgo.go` (`//go:build llama`) | tryLLama() + LoadGGUFModel() |
| 非 llama 存根 | `inference_nocgo.go` (`//go:build !llama`) | tryLLama() 返回 ( "", false ) |
| 关键词回退 | `inference_fallback.go` | inferLocal() 始终可用 |
| 回退链 | `core.go` Infer() | llama → Ollama → 关键词匹配 |

## 三级回退链（自动）

```
tryLLama() ──成功→ 返回 llama.cpp 推理结果
     │
     └──失败→ TryOllama() ──成功→ 返回 Ollama 推理结果
                    │
                    └──失败→ inferLocal() → 关键词匹配
```

## 故障排除

| 问题 | 解决 |
|------|------|
| `llama.dll 未找到` | 确认 `build_llama.ps1` 执行成功，`lib/bin/llama.dll` 存在 |
| `模型加载失败` | GGUF 文件格式正确？用 `llama.cpp` 的 CLI 测试 |
| `内存不足` | 减小 `ctxSize`（如 2048）或换 1.5B 模型 |
| `CMake 找不到` | `winget install Kitware.CMake` |
| `gcc not found` | 确认 `C:\msys64\ucrt64\bin` 在 PATH 中 |
| `cmake: MinGW Makefiles not found` | 脚本已自动使用 Unix Makefiles + TRAE make |
| `llama-app 链接失败` | 不影响核心 DLL，脚本已跳过 app 目标 |

## 技术要点

- **API 适配**：已适配 llama.cpp 最新 sampler API（`llama_sampler_chain_init` / `llama_sampler_sample`）
- **过时 API 替换**：`llama_free_model` → `llama_model_free`，`llama_new_context_with_model` → `llama_init_from_model`
- **Tokenizer 签名**：`llama_tokenize` 和 `llama_token_to_piece` 现在使用 `bool` 参数（非 `int`）
- **Sampler 链**：greedy（temperature ≤ 0.01）或 temperature-based 采样
