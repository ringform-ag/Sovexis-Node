//go:build llama

// Package steward: CGo bridge to llama.cpp shared library.
//
// 主权方案: llama.cpp 编译为共享库, Node 通过 CGo 直接加载 GGUF 模型.
// 不依赖外部 HTTP 服务 (如 Ollama), 所有推理在进程内完成.
//
// 构建:
//   1. powershell .\build_llama.ps1
//   2. go build -tags llama -o sovexis-node.exe

package steward

/*
#cgo windows LDFLAGS: -L${SRCDIR}/../../lib/lib -lllama -lbcrypt -lws2_32
#cgo windows CFLAGS: -I${SRCDIR}/../../lib/include

#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include "llama.h"
*/
import "C"
import (
	"fmt"
	"strings"
	"sync"
	"unsafe"
)

// ── Go types ──

type LLamaModel struct {
	mu    sync.Mutex
	ptr   *C.struct_llama_model
	vocab *C.struct_llama_vocab
	path  string
}

type LLamaContext struct {
	mu    sync.Mutex
	ptr   *C.struct_llama_context
	model *LLamaModel
}

// llamaState holds the raw llama.cpp state for the ModelManager.
// This is the sovereign inference state — kept in CGo memory.
type llamaState struct {
	model    *LLamaModel
	context  *LLamaContext
	mmprojLoaded bool
	mmprojPath   string
}

// LoadGGUF loads a GGUF model file from disk via llama.cpp.
func LoadGGUF(modelPath string) (*LLamaModel, error) {
	cPath := C.CString(modelPath)
	defer C.free(unsafe.Pointer(cPath))

	params := C.llama_model_default_params()
	params.use_mmap = C.bool(true)
	params.use_mlock = C.bool(false)

	ptr := C.llama_model_load_from_file(cPath, params)
	if ptr == nil {
		return nil, fmt.Errorf("llama_model_load_from_file returned NULL: %s", modelPath)
	}

	vocab := C.llama_model_get_vocab(ptr)

	m := &LLamaModel{
		ptr:   ptr,
		vocab: vocab,
		path:  modelPath,
	}
	return m, nil
}

// llamaInitFromFileWithParams loads a GGUF model with custom llama_model_params.
func llamaInitFromFileWithParams(modelPath string, params C.struct_llama_model_params) (*LLamaModel, error) {
	cPath := C.CString(modelPath)
	defer C.free(unsafe.Pointer(cPath))

	ptr := C.llama_model_load_from_file(cPath, params)
	if ptr == nil {
		return nil, fmt.Errorf("llama_model_load_from_file returned NULL: %s", modelPath)
	}

	vocab := C.llama_model_get_vocab(ptr)

	return &LLamaModel{
		ptr:   ptr,
		vocab: vocab,
		path:  modelPath,
	}, nil
}

// NewContext creates a llama decoding context.
func (m *LLamaModel) NewContext(nCtx, nBatch, nThreads int) (*LLamaContext, error) {
	params := C.llama_context_default_params()
	params.n_ctx = C.uint32_t(nCtx)
	params.n_batch = C.uint32_t(nBatch)
	params.n_threads = C.int32_t(nThreads)
	params.n_threads_batch = C.int32_t(nThreads)

	ptr := C.llama_init_from_model(m.ptr, params)
	if ptr == nil {
		return nil, fmt.Errorf("llama_init_from_model returned NULL")
	}

	return &LLamaContext{
		ptr:   ptr,
		model: m,
	}, nil
}

func (m *LLamaModel) Free() {
	if m.ptr != nil {
		C.llama_model_free(m.ptr)
		m.ptr = nil
	}
}

func (ctx *LLamaContext) Free() {
	if ctx.ptr != nil {
		C.llama_free(ctx.ptr)
		ctx.ptr = nil
	}
}

// ── Tokenization ──

func (m *LLamaModel) Tokenize(text string, addBOS bool) ([]int32, error) {
	cText := C.CString(text)
	defer C.free(unsafe.Pointer(cText))

	maxTokens := C.int32_t(len(text) + 128)
	tokens := make([]C.llama_token, maxTokens)

	var addSpecial C.bool = C.bool(addBOS)

	n := C.llama_tokenize(
		m.vocab,
		cText, C.int32_t(len(text)),
		&tokens[0], maxTokens,
		addSpecial, false,
	)
	if n < 0 {
		return nil, fmt.Errorf("tokenization returned %d", n)
	}

	result := make([]int32, n)
	for i := C.int32_t(0); i < n; i++ {
		result[i] = int32(tokens[i])
	}
	return result, nil
}

func (m *LLamaModel) TokenToText(token int32) string {
	buf := make([]byte, 512)
	n := C.llama_token_to_piece(
		m.vocab,
		C.llama_token(token),
		(*C.char)(unsafe.Pointer(&buf[0])),
		C.int32_t(len(buf)),
		0,
		false,
	)
	if n < 0 {
		return fmt.Sprintf("<?%d>", token)
	}
	return string(buf[:n])
}

// ── Sampler ──

// createSampler creates a sampler chain for token generation.
func createSampler(temperature float64) *C.struct_llama_sampler {
	sparams := C.llama_sampler_chain_default_params()
	smpl := C.llama_sampler_chain_init(sparams)

	if temperature <= 0.01 {
		C.llama_sampler_chain_add(smpl, C.llama_sampler_init_greedy())
	} else {
		C.llama_sampler_chain_add(smpl, C.llama_sampler_init_temp(C.float(temperature)))
	}

	return smpl
}

// ── Generate ──

// Generate runs full greedy/temperature inference.
// This is the sovereign path: no external HTTP, pure CGo→llama.cpp.
func (ctx *LLamaContext) Generate(prompt string, systemPrompt string, temperature float64, maxTokens int) (string, error) {
	ctx.mu.Lock()
	defer ctx.mu.Unlock()

	fullPrompt := ctx.buildChatPrompt(prompt, systemPrompt)
	tokens, err := ctx.model.Tokenize(fullPrompt, true)
	if err != nil {
		return "", err
	}
	if len(tokens) == 0 {
		return "", fmt.Errorf("empty tokenization")
	}

	// Eval prompt tokens in batches
	nBatch := 512
	for i := 0; i < len(tokens); i += nBatch {
		end := i + nBatch
		if end > len(tokens) {
			end = len(tokens)
		}
		chunk := tokens[i:end]
		if err := ctx.evalTokens(chunk); err != nil {
			return "", fmt.Errorf("eval batch [%d:%d]: %w", i, end, err)
		}
	}

	// Create sampler
	smpl := createSampler(temperature)
	defer C.llama_sampler_free(smpl)

	// Generate response tokens
	var sb strings.Builder
	prevWasEOS := false
	for i := 0; i < maxTokens; i++ {
		nextToken := C.llama_sampler_sample(smpl, ctx.ptr, C.int32_t(-1))

		// Check for EOS
		if nextToken < 0 || prevWasEOS {
			break
		}

		piece := ctx.model.TokenToText(int32(nextToken))
		if strings.Contains(piece, "<|endoftext|>") || strings.Contains(piece, "<|im_end|>") {
			prevWasEOS = true
		}
		if !prevWasEOS {
			sb.WriteString(piece)
		}

		// Feed this token back for next iteration
		singleTk := []int32{int32(nextToken)}
		if err := ctx.evalTokens(singleTk); err != nil {
			break
		}
	}

	return strings.TrimSpace(sb.String()), nil
}

func (ctx *LLamaContext) evalTokens(tokens []int32) error {
	ctokens := make([]C.llama_token, len(tokens))
	for i, t := range tokens {
		ctokens[i] = C.llama_token(t)
	}
	batch := C.llama_batch_get_one(&ctokens[0], C.int32_t(len(ctokens)))
	ret := C.llama_decode(ctx.ptr, batch)
	if ret != 0 {
		return fmt.Errorf("llama_decode returned %d", ret)
	}
	return nil
}

func (ctx *LLamaContext) buildChatPrompt(userMsg, systemMsg string) string {
	if systemMsg != "" {
		return fmt.Sprintf("<|system|>\n%s\n<|endoftext|>\n<|user|>\n%s\n<|endoftext|>\n<|assistant|>\n", systemMsg, userMsg)
	}
	return fmt.Sprintf("<|user|>\n%s\n<|endoftext|>\n<|assistant|>\n", userMsg)
}
