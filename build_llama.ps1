# Sovexis Node · llama.cpp 一键构建脚本
# ========================================
# 将 llama.cpp 编译为 Windows DLL，供 Go CGo 链接。
#
# 用法: 在项目根目录 PowerShell 中运行 .\build_llama.ps1
#
# 前置条件:
#   - MSYS2 UCRT64 环境 (C:\msys64\ucrt64\bin)
#   - CMake 3.20+ (C:\Program Files\CMake\bin)
#   - Git

param(
    [switch]$Clean,          # 重新克隆 + 构建
    [string]$LlamaVersion = "master",
    [int]$Jobs = $env:NUMBER_OF_PROCESSORS
)

$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent $MyInvocation.MyCommand.Path
$LlamaDir = Join-Path $Root "llama.cpp"
$LibDir = Join-Path $Root "lib"
$BuildDir = Join-Path $LlamaDir "build"

# 工具链路径
$MSYS2Bin = "C:\msys64\ucrt64\bin"
$CMakeBin = "C:\Program Files\CMake\bin"
$TRAE_MAKE = "C:\Users\09624.QFYY\AppData\Roaming\TRAE SOLO CN\ModularData\ai-agent\vm\tools\app\make\make.exe"

$env:PATH = "$MSYS2Bin;$CMakeBin;$env:PATH"

Write-Host "========================================" -ForegroundColor Cyan
Write-Host "  Sovexis Node · llama.cpp DLL 构建" -ForegroundColor Cyan
Write-Host "========================================" -ForegroundColor Cyan

# ==== 步骤 1: 克隆 llama.cpp ====
$llamaExists = Test-Path $LlamaDir
if ($llamaExists) {
    if ($Clean) {
        Write-Host "[1/4] 清理现有 llama.cpp..." -ForegroundColor Yellow
        Remove-Item -Recurse -Force $LlamaDir
        Write-Host "      已删除" -ForegroundColor Green
    } else {
        Write-Host "[1/4] llama.cpp 已存在，跳过克隆" -ForegroundColor Green
    }
}

$llamaExists = Test-Path $LlamaDir
if (-not $llamaExists) {
    Write-Host "[1/4] 克隆 llama.cpp (branch: $LlamaVersion)..." -ForegroundColor Yellow
    git clone --depth 1 --branch $LlamaVersion https://github.com/ggerganov/llama.cpp.git $LlamaDir
    Write-Host "      克隆完成" -ForegroundColor Green
}

# ==== 步骤 2: CMake 配置 ====
Write-Host "[2/4] CMake 配置..." -ForegroundColor Yellow
$buildExists = Test-Path $BuildDir
if ($buildExists) { Remove-Item -Recurse -Force $BuildDir }
New-Item -ItemType Directory -Force $BuildDir | Out-Null

Push-Location $BuildDir
try {
    & cmake .. -G "Unix Makefiles" `
        -DCMAKE_BUILD_TYPE=Release `
        -DBUILD_SHARED_LIBS=ON `
        -DLLAMA_CURL=OFF `
        -DLLAMA_BUILD_TESTS=OFF `
        -DLLAMA_BUILD_EXAMPLES=OFF `
        -DLLAMA_BUILD_SERVER=OFF `
        -DCMAKE_INSTALL_PREFIX="$LibDir" `
        -DCMAKE_MAKE_PROGRAM="$TRAE_MAKE" `
        -DCMAKE_C_COMPILER="$MSYS2Bin\gcc.exe" `
        -DCMAKE_CXX_COMPILER="$MSYS2Bin\g++.exe"

    if ($LASTEXITCODE -ne 0) { throw "CMake 配置失败" }
    Write-Host "      配置完成" -ForegroundColor Green
} finally { Pop-Location }

# ==== 步骤 3: 编译 (允许 llm app 链接失败) ====
Write-Host "[3/4] 编译 llama.cpp (jobs: $Jobs)..." -ForegroundColor Yellow
Push-Location $BuildDir
try {
    # 先编译核心库目标（保证 libllama.dll 生成）
    & "$TRAE_MAKE" -j $Jobs llama 2>&1
    if ($LASTEXITCODE -ne 0) { throw "核心库编译失败" }
    Write-Host "      编译完成" -ForegroundColor Green
} finally { Pop-Location }

# ==== 步骤 4: 安装到 lib/ ====
Write-Host "[4/4] 安装到 lib/ 目录..." -ForegroundColor Yellow

# 创建 lib 目录结构
New-Item -ItemType Directory -Force "$LibDir\bin" | Out-Null
New-Item -ItemType Directory -Force "$LibDir\lib" | Out-Null
New-Item -ItemType Directory -Force "$LibDir\include" | Out-Null

# 复制 DLL
Copy-Item "$BuildDir\bin\libllama.dll" "$LibDir\bin\llama.dll" -Force
Copy-Item "$BuildDir\bin\ggml.dll" "$LibDir\bin\ggml.dll" -Force -ErrorAction SilentlyContinue
Copy-Item "$BuildDir\bin\ggml-base.dll" "$LibDir\bin\ggml-base.dll" -Force -ErrorAction SilentlyContinue
Copy-Item "$BuildDir\bin\ggml-cpu.dll" "$LibDir\bin\ggml-cpu.dll" -Force -ErrorAction SilentlyContinue

# 复制导入库
Copy-Item "$BuildDir\src\libllama.dll.a" "$LibDir\lib\libllama.dll.a" -Force

# 复制头文件
Copy-Item "$LlamaDir\ggml\include\*" "$LibDir\include\" -Force
Copy-Item "$LlamaDir\include\llama.h" "$LibDir\include\llama.h" -Force

Write-Host "      安装完成" -ForegroundColor Green

# 验证
$dll = Join-Path $LibDir "bin" "llama.dll"
$lib = Join-Path $LibDir "lib" "libllama.dll.a"

if (Test-Path $dll) {
    $size = (Get-Item $dll).Length / 1MB
    Write-Host ""
    Write-Host "========================================" -ForegroundColor Green
    Write-Host "  构建成功！" -ForegroundColor Green
    Write-Host "  llama.dll: $dll ($([math]::Round($size, 1)) MB)" -ForegroundColor White
    Write-Host "  链接库:    $lib" -ForegroundColor White
    Write-Host ""
    Write-Host "  下一步: go build -tags llama -o sovexis-node.exe" -ForegroundColor Cyan
    Write-Host "========================================" -ForegroundColor Green
} else {
    Write-Host "错误: llama.dll 未生成" -ForegroundColor Red
    exit 1
}
