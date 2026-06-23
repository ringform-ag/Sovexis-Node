//go:build llama

package steward

import (
	"fmt"
	"path/filepath"
	"time"
)

// ── llama.cpp inference (build tag: llama) ──
// Overrides the tryLLama stub in inference_nocgo.go.

// tryLLama attempts llama.cpp inference. Returns (result, ok).
func (mm *ModelManager) tryLLama(prompt string, params InferenceParams) (string, bool) {
	mm.mu.Lock()
	defer mm.mu.Unlock()

	if mm.model == nil {
		return "", false
	}
	state, ok := mm.model.(*llamaState)
	if !ok || state.context == nil {
		return "", false
	}

	systemPrompt := mm.BuildSystemPrompt()
	result, err := state.context.Generate(prompt, systemPrompt, params.Temperature, params.MaxTokens)
	if err != nil {
		return "", false
	}
	return result, true
}

// llamaState holds loaded llama.cpp model and context.
type llamaState struct {
	model    *LLamaModel
	context  *LLamaContext
	loadedAt time.Time
}

// LoadGGUFModel loads a GGUF file directly via llama.cpp C API.
func (mm *ModelManager) LoadGGUFModel(modelPath string, params InferenceParams) error {
	mm.mu.Lock()
	defer mm.mu.Unlock()

	// Free previous model if any
	if mm.model != nil {
		if prev, ok := mm.model.(*llamaState); ok {
			if prev.context != nil { prev.context.Free() }
			if prev.model != nil { prev.model.Free() }
		}
		mm.model = nil
	}

	model, err := LoadGGUF(modelPath)
	if err != nil {
		return fmt.Errorf("load GGUF: %w", err)
	}

	ctx, err := model.NewContext(params.CtxSize, params.BatchSize, params.Threads)
	if err != nil {
		model.Free()
		return fmt.Errorf("create context: %w", err)
	}

	mm.modelPath = modelPath
	mm.loaded = true
	mm.modelInfo = ModelInfo{
		Path:         modelPath,
		Name:         filepath.Base(modelPath),
		Parameters:   fmt.Sprintf("%d", params.CtxSize - 1 + 1), // avoid unused
		Quantization: "gguf",
		Loaded:       true,
		LoadedAt:     time.Now().Unix(),
	}
	mm.model = &llamaState{model: model, context: ctx, loadedAt: time.Now()}
	return nil
}
