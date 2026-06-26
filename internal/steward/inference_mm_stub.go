//go:build !llama || !cgo

// Package steward: pure-Go stub for builds without CGo/llama.cpp.
// Provides no-op implementations of the multimodal inference API
// so the package compiles cleanly on all platforms.
package steward

import "fmt"

// ClipContext stub (type already defined in inference_mm.go when CGo is active).
// This duplicate definition is safe because inference_mm.go has a different build tag.
type ClipContext struct{}

// ImgEmbedding stub.
type ImgEmbedding struct {
	Vectors []float32
	Tokens  []int32
}

// NewClipContext returns an error when CGo is not available.
// Uses interface{} instead of *LLamaModel to avoid CGo type dependency.
func NewClipContext(model interface{}) (*ClipContext, error) {
	return nil, fmt.Errorf("multimodal inference requires CGo build tag 'llama'")
}

// EncodeImage returns an error when CGo is not available.
func (cc *ClipContext) EncodeImage(imgPath string) (*ImgEmbedding, error) {
	return nil, fmt.Errorf("encode_image not available (no CGo)")
}

// Free is a no-op.
func (cc *ClipContext) Free() {}
