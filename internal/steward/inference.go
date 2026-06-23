package steward

// InferenceParams defines all parameters passed to the LLM inference engine.
// Mirrors the frontend Model Config panel and the llama.cpp context params.
type InferenceParams struct {
	CtxSize          int     `json:"ctxSize"`          // llama.cpp n_ctx: 上下文窗口大小 (512-32768, default: 4096)
	BatchSize        int     `json:"batchSize"`         // llama.cpp n_batch: 批处理大小 (64-2048, default: 512)
	Temperature      float64 `json:"temperature"`       // 0.0-2.0, default: 0.7
	MaxTokens        int     `json:"maxTokens"`         // 单次回复最大token数, default: 2048
	TopP             float64 `json:"topP"`              // 核采样, default: 0.9
	FrequencyPenalty float64 `json:"frequencyPenalty"`  // 频率惩罚, default: 0
	RepeatPenalty    float64 `json:"repeatPenalty"`     // 重复惩罚, default: 1.1
	GPULayers        int     `json:"gpuLayers"`         // GPU层数 (0=纯CPU), default: 0
	Threads          int     `json:"threads"`           // CPU线程数, default: 4
	Stream           bool    `json:"stream"`            // 流式输出, default: true
	SystemPrompt     string  `json:"systemPrompt"`      // 系统提示词
}

// DefaultInferenceParams returns safe defaults.
func DefaultInferenceParams() InferenceParams {
	return InferenceParams{
		CtxSize:   4096,
		BatchSize: 512,
		Temperature: 0.7,
		MaxTokens: 2048,
		TopP:      0.9,
		FrequencyPenalty: 0,
		RepeatPenalty: 1.1,
		GPULayers: 0,
		Threads:   4,
		Stream:    true,
	}
}
