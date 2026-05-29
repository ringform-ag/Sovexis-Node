#!/bin/sh
# Sovexis Node Docker Entrypoint

set -e

# 默认配置
PORT=${PORT:-8100}
DATA_DIR=${DATA_DIR:-/data}
LOG_LEVEL=${LOG_LEVEL:-info}

echo "=========================================="
echo "  Sovexis Node v0.1.0"
echo "=========================================="
echo "  Port:      ${PORT}"
echo "  Data Dir:  ${DATA_DIR}"
echo "  Log Level: ${LOG_LEVEL}"
echo "=========================================="

# 创建数据目录（如果不存在）
mkdir -p "${DATA_DIR}"

# 启动应用
exec sovexis-node \
    --port "${PORT}" \
    --data-dir "${DATA_DIR}" \
    --log-level "${LOG_LEVEL}"
