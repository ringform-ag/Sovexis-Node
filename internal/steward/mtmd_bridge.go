// Package steward: Multi-modal bridge (mtmd) for image-to-text encoding.
//
// Provides a pure-Go abstraction over the CLIP image encoding pipeline.
// When CGo is available (build tag 'llama'), it delegates to the CGo CLIP
// binding in inference_mm.go. When CGo is unavailable, the stubs in
// inference_mm_stub.go report that the feature is unsupported.
//
// This bridge is the single entry-point that the ModelManager uses for
// image encoding, keeping the rest of the steward package build-tag-free.
package steward

import (
	"fmt"
	"sync"
)

// MtmdBridge manages multimodal encoding sessions.
// Uses interface{} for model reference to remain build-tag-agnostic.
type MtmdBridge struct {
	mu          sync.Mutex
	clipCtx     *ClipContext
	modelRef    interface{} // *LLamaModel in CGo builds, nil otherwise
	initialized bool
}

// NewMtmdBridge creates a multimodal bridge.
func NewMtmdBridge() *MtmdBridge {
	return &MtmdBridge{}
}

// Init connects the bridge to a loaded model for CLIP encoding.
func (mb *MtmdBridge) Init(model interface{}) error {
	mb.mu.Lock()
	defer mb.mu.Unlock()

	if model == nil {
		return fmt.Errorf("mtmd bridge: model is nil")
	}

	clipCtx, err := NewClipContext(model)
	if err != nil {
		return fmt.Errorf("mtmd bridge: create clip context: %w", err)
	}

	mb.clipCtx = clipCtx
	mb.modelRef = model
	mb.initialized = true
	return nil
}

// EncodeImage encodes an image file path to embedding tokens.
func (mb *MtmdBridge) EncodeImage(imgPath string) (*ImgEmbedding, error) {
	mb.mu.Lock()
	defer mb.mu.Unlock()

	if !mb.initialized || mb.clipCtx == nil {
		return nil, fmt.Errorf("mtmd bridge not initialized")
	}

	return mb.clipCtx.EncodeImage(imgPath)
}

// IsInitialized returns whether the bridge has been initialized.
func (mb *MtmdBridge) IsInitialized() bool {
	mb.mu.Lock()
	defer mb.mu.Unlock()
	return mb.initialized
}

// Close releases CLIP resources.
func (mb *MtmdBridge) Close() {
	mb.mu.Lock()
	defer mb.mu.Unlock()

	if mb.clipCtx != nil {
		mb.clipCtx.Free()
		mb.clipCtx = nil
	}
	mb.modelRef = nil
	mb.initialized = false
}
