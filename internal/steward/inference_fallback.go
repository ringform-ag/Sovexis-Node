package steward

import (
	"fmt"
	"strings"
)

// inferLocal uses Go-native keyword matching.
// This is the last-resort fallback when no LLM (llama.cpp or Ollama) is available.
func (mm *ModelManager) inferLocal(prompt string, params InferenceParams) (string, error) {
	prompt = strings.TrimSpace(prompt)

	lower := strings.ToLower(prompt)
	switch {
	case strings.Contains(lower, "hello") || strings.Contains(lower, "hi"):
		return "Hello! I am Sovexis Steward, running in lightweight mode.\n\nInstall llama.cpp DLL and rebuild with -tags llama for full AI conversation.", nil
	case strings.Contains(lower, "你好"):
		return "你好！我是 Sovexis 管家，当前运行在轻量模式。\n\n编译 llama.cpp DLL 并以 -tags llama 重新构建后可使用完整 AI 对话能力。", nil
	case strings.Contains(lower, "status") || strings.Contains(lower, "summary") || strings.Contains(lower, "状态") || strings.Contains(lower, "概况"):
		return "节点正在运行（轻量模式）。完整 AI 摘要需要加载 GGUF 模型（-tags llama 构建）。", nil
	case strings.Contains(lower, "balance") || strings.Contains(lower, "余额"):
		return "支付账本已就绪。轻量模式下无法查询实时余额，请前往「服务」→「交易历史」查看。", nil
	case strings.Contains(lower, "contract") || strings.Contains(lower, "合约"):
		return "存储合约模块已就绪。轻量模式下管家无法主动操作合约。", nil
	default:
		return fmt.Sprintf("收到「%s」。\n\n当前运行在轻量模式（无 llama.cpp）。使用 -tags llama 构建以启用完整 AI 推理。", prompt), nil
	}
}
