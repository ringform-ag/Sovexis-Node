package steward

// InferenceParams defines all parameters passed to the LLM inference engine.
// Mirrors the frontend Performance Tuning panel and the llama.cpp context params.
type InferenceParams struct {
	CtxSize          int     `json:"ctxSize"`          // 上下文窗口大小 (4096-262144, default: 32768)
	BatchSize        int     `json:"batchSize"`        // 批处理大小 (64-65536, default: 1024)
	Temperature      float64 `json:"temperature"`      // 0.0-2.0, default: 0.7
	MaxTokens        int     `json:"maxTokens"`        // 单次回复最大token数, default: 2048
	TopP             float64 `json:"topP"`             // 核采样, default: 0.9
	FrequencyPenalty float64 `json:"frequencyPenalty"` // 频率惩罚, default: 0
	RepeatPenalty    float64 `json:"repeatPenalty"`    // 重复惩罚, default: 1.1
	GPULayers        int     `json:"gpuLayers"`        // GPU 卸载层数 (0=纯CPU), default: 自动检测
	Threads          int     `json:"threads"`          // CPU 线程池大小, default: 物理核心数
	Stream           bool    `json:"stream"`           // 流式输出, default: true
	FlashAttention   bool    `json:"flashAttention"`   // Flash Attention 优化, default: true
	KVCacheQuant     string  `json:"kvCacheQuant"`     // KV 缓存量化: "off"|"Q8_0"|"Q4_0", default: "Q8_0"
	KeepInMemory     bool    `json:"keepInMemory"`     // 保持模型在内存中, default: false
	MoECPUOffload    int     `json:"moeCpuOffload"`    // MoE 卸载到 CPU 的专家层数, default: 20
	SystemPrompt     string  `json:"systemPrompt"`     // 系统提示词
}

// DefaultInferenceParams returns sensible defaults for the performance-tuning era.
func DefaultInferenceParams() InferenceParams {
	return InferenceParams{
		CtxSize:        32768,
		BatchSize:      1024,
		Temperature:    0.7,
		MaxTokens:      2048,
		TopP:           0.9,
		FrequencyPenalty: 0,
		RepeatPenalty:  1.1,
		GPULayers:      0, // will be auto-detected in LoadModelFile
		Threads:        4, // will be auto-detected in LoadModelFile
		Stream:         true,
		FlashAttention: true,
		KVCacheQuant:   "Q8_0",
		KeepInMemory:   false,
		MoECPUOffload:  20,
	}
}
