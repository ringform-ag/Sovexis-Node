//go:build !llama

package steward

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// tryLLama stub — overridden by inference_cgo.go when built with -tags llama.
// Returns (result, ok). ok=false means llama is not available.
func (mm *ModelManager) tryLLama(prompt string, params InferenceParams) (string, bool) {
	return "", false
}

// LoadGGUFModel stub — tracks the model path without actual llama.cpp loading.
// When built with -tags llama, inference_cgo.go provides the real implementation.
func (mm *ModelManager) LoadGGUFModel(modelPath string, params InferenceParams) error {
	if _, err := os.Stat(modelPath); os.IsNotExist(err) {
		return fmt.Errorf("model file not found: %s", modelPath)
	}

	mm.mu.Lock()
	defer mm.mu.Unlock()

	mm.modelPath = modelPath
	mm.loaded = true
	mm.modelInfo = ModelInfo{
		Path:         modelPath,
		Name:         filepath.Base(modelPath),
		Parameters:   fmt.Sprintf("%d", params.CtxSize),
		Quantization: "gguf (轻量模式)",
		Loaded:       true,
		LoadedAt:     time.Now().Unix(),
	}
	return nil
}
