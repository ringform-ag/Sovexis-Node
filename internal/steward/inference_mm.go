//go:build llama && cgo

// Package steward: multimodal inference via CGo binding to llama.cpp.
// Supports vision-language models (LLaVA, Qwen-VL, InternVL, etc.)
// through the llama.cpp multimodal API.
package steward

/*
#cgo windows LDFLAGS: -L${SRCDIR}/../../lib/lib -lllama -lbcrypt -lws2_32
#cgo windows CFLAGS: -I${SRCDIR}/../../lib/include

#include <stdint.h>
#include <stdlib.h>
#include "llama.h"

// Helper: create a llama_batch from a single token for multimodal input.
static inline struct llama_batch llama_batch_from_single_token(llama_token token) {
    struct llama_batch b = {0};
    b.n_tokens = 1;
    b.token   = &token;
    b.pos     = NULL;
    b.seq_id  = NULL;
    b.n_seq_id = NULL;
    return b;
}
*/
import "C"
import (
	"fmt"
	"unsafe"
)

// ClipContext wraps a llama.cpp multimodal context for image encoding.
type ClipContext struct {
	ptr *C.struct_clip_ctx
}

// ImgEmbedding holds image embedding vectors from CLIP encoding.
type ImgEmbedding struct {
	Vectors []float32
	Tokens  []int32
}

// NewClipContext creates a CLIP context from a loaded LlamaModel.
func NewClipContext(model *LLamaModel) (*ClipContext, error) {
	if model == nil || model.ptr == nil {
		return nil, fmt.Errorf("model not loaded")
	}

	cpath := C.CString(model.path)
	defer C.free(unsafe.Pointer(cpath))

	ptr := C.clip_model_load(cpath, 1)
	if ptr == nil {
		return nil, fmt.Errorf("clip_model_load returned NULL for %s", model.path)
	}
	return &ClipContext{ptr: ptr}, nil
}

// EncodeImage encodes an image file to embedding tokens for multimodal inference.
// imgPath must be a path to a JPEG or PNG file on disk.
func (cc *ClipContext) EncodeImage(imgPath string) (*ImgEmbedding, error) {
	cpath := C.CString(imgPath)
	defer C.free(unsafe.Pointer(cpath))

	nTokens := 2048
	tokens := make([]C.llama_token, nTokens)
	embeddings := make([]C.float, nTokens*1024) // up to 1024-d embedding

	n := C.clip_image_encode(cc.ptr, 0, cpath, &tokens[0], C.int(nTokens), &embeddings[0], C.int(nTokens*1024))
	if n < 0 {
		return nil, fmt.Errorf("clip_image_encode failed for %s (ret=%d)", imgPath, n)
	}

	result := &ImgEmbedding{
		Vectors: make([]float32, n*1024),
		Tokens:  make([]int32, n),
	}
	for i := C.int(0); i < n; i++ {
		result.Tokens[i] = int32(tokens[i])
	}
	for i := 0; i < int(n)*1024; i++ {
		result.Vectors[i] = float32(embeddings[i])
	}
	return result, nil
}

// Free releases the CLIP context.
func (cc *ClipContext) Free() {
	if cc.ptr != nil {
		C.clip_free(cc.ptr)
		cc.ptr = nil
	}
}

// MultimodalInfer runs inference with text + image tokens.
// This is used for vision-language models such as LLaVA and Qwen-VL.
func (ctx *LLamaContext) MultimodalInfer(
	systemPrompt, userText string,
	imageTokens []int32,
	temperature float64, maxTokens int,
) (string, error) {
	ctx.mu.Lock()
	defer ctx.mu.Unlock()

	fullPrompt := ctx.buildChatPrompt(userText, systemPrompt)
	textTokens, err := ctx.model.Tokenize(fullPrompt, true)
	if err != nil {
		return "", err
	}

	// Build token sequence: text tokens + image tokens + response tags
	allTokens := append(textTokens, imageTokens...)

	// Eval in batches
	nBatch := 512
	for i := 0; i < len(allTokens); i += nBatch {
		end := i + nBatch
		if end > len(allTokens) {
			end = len(allTokens)
		}
		if err := ctx.evalTokens(allTokens[i:end]); err != nil {
			return "", fmt.Errorf("multimodal eval batch [%d:%d]: %w", i, end, err)
		}
	}

	return ctx.generateAfterEval(temperature, maxTokens)
}

// generateAfterEval produces text after the prompt has been evaluated.
func (ctx *LLamaContext) generateAfterEval(temperature float64, maxTokens int) (string, error) {
	smpl := createSampler(temperature)
	defer C.llama_sampler_free(smpl)

	var sb string
	for i := 0; i < maxTokens; i++ {
		nextToken := C.llama_sampler_sample(smpl, ctx.ptr, C.int32_t(-1))
		if nextToken < 0 {
			break
		}

		piece := ctx.model.TokenToText(int32(nextToken))
		if len(piece) >= 10 && containsEOS(piece) {
			break
		}
		sb += piece

		single := []int32{int32(nextToken)}
		if err := ctx.evalTokens(single); err != nil {
			break
		}
	}
	return sb, nil
}

func containsEOS(piece string) bool {
	return len(piece) > 5 && (piece[:12] == "<|endoftext|>" || piece[:10] == "<|im_end|>" || piece[:9] == "</s>")
}
