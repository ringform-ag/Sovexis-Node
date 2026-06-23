// Package storage · Reed-Solomon 纠删码分片 (Phase 3)
//
// K=5 数据块, N=10 总分片。任意 5 个分片存活即可恢复。
// 数据先 AES-256-GCM 加密再分片。冗余度 100%。
package storage

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"
	"log"

	"github.com/klauspost/reedsolomon"
)

// ── Erasure Coding Parameters ──

const (
	ErasureDataShards   = 5  // K
	ErasureTotalShards  = 10 // N
	ErasureMaxBlockSize = 1 << 20 // 1 MiB block for large files
)

// ── Shard ──

// Shard represents a single erasure-coded shard.
type Shard struct {
	DataID  string `json:"data_id"`
	Index   int    `json:"index"`   // 0-9
	Data    []byte `json:"data"`
	Hash    []byte `json:"hash"`    // SHA256
	IsData  bool   `json:"is_data"` // true if data shard (0-4), false if parity (5-9)
}

// ── Erasure Encoder ──

// ErasureEncoder handles Reed-Solomon encoding and decoding.
type ErasureEncoder struct {
	enc      reedsolomon.Encoder
	aesKey   []byte
}

// NewErasureEncoder creates an encoder with a random AES key.
func NewErasureEncoder() (*ErasureEncoder, error) {
	aesKey := make([]byte, 32) // AES-256
	if _, err := io.ReadFull(rand.Reader, aesKey); err != nil {
		return nil, fmt.Errorf("generate aes key: %w", err)
	}

	enc, err := reedsolomon.New(ErasureDataShards, ErasureTotalShards-ErasureDataShards)
	if err != nil {
		return nil, fmt.Errorf("create reed-solomon encoder: %w", err)
	}

	return &ErasureEncoder{
		enc:    enc,
		aesKey: aesKey,
	}, nil
}

// NewErasureEncoderWithKey creates an encoder with a specific AES key (for recovery).
func NewErasureEncoderWithKey(aesKey []byte) (*ErasureEncoder, error) {
	if len(aesKey) != 32 {
		return nil, fmt.Errorf("aes key must be 32 bytes")
	}
	enc, err := reedsolomon.New(ErasureDataShards, ErasureTotalShards-ErasureDataShards)
	if err != nil {
		return nil, fmt.Errorf("create reed-solomon encoder: %w", err)
	}
	return &ErasureEncoder{enc: enc, aesKey: makeCopy(aesKey)}, nil
}

// ── Encode ──

// Encode encrypts data with AES-256-GCM, then splits into K data shards
// and generates N total shards using Reed-Solomon.
func (ee *ErasureEncoder) Encode(dataID string, plaintext []byte) ([]Shard, error) {
	// Step 1: AES-256-GCM encrypt
	ciphertext, err := ee.aesEncrypt(plaintext)
	if err != nil {
		return nil, fmt.Errorf("encrypt: %w", err)
	}

	// Split ciphertext into K equal data blocks
	shardSize := (len(ciphertext) + ErasureDataShards - 1) / ErasureDataShards
	if shardSize < 1 {
		shardSize = 1
	}

	shards := make([][]byte, ErasureTotalShards)
	for i := 0; i < ErasureTotalShards; i++ {
		shards[i] = make([]byte, shardSize)
	}

	// Copy data into first K shards
	for i := 0; i < ErasureDataShards; i++ {
		start := i * shardSize
		if start >= len(ciphertext) {
			continue // shard stays as zeros (beyond ciphertext length)
		}
		end := start + shardSize
		if end > len(ciphertext) {
			end = len(ciphertext)
		}
		copy(shards[i], ciphertext[start:end])
	}

	// Step 3: Reed-Solomon encode → generate parity shards
	if err := ee.enc.Encode(shards); err != nil {
		return nil, fmt.Errorf("reed-solomon encode: %w", err)
	}

	// Step 4: Package shards with hashes
	result := make([]Shard, ErasureTotalShards)
	for i := 0; i < ErasureTotalShards; i++ {
		h := sha256.Sum256(shards[i])
		result[i] = Shard{
			DataID: dataID,
			Index:  i,
			Data:   shards[i],
			Hash:   h[:],
			IsData: i < ErasureDataShards,
		}
	}

	log.Printf("[Erasure] 编码完成: dataID=%s plaintext=%d cipher=%d shards=%d",
		dataID, len(plaintext), len(ciphertext), ErasureTotalShards)
	return result, nil
}

// ── Decode ──

// Decode reconstructs data from surviving shards (need at least K).
// Returns the AES-decrypted plaintext.
func (ee *ErasureEncoder) Decode(dataID string, shards []Shard) ([]byte, error) {
	if len(shards) < ErasureDataShards {
		return nil, fmt.Errorf("need at least %d shards, got %d", ErasureDataShards, len(shards))
	}

	// Build shard array with correct indices
	shardSize := len(shards[0].Data)
	reconstruct := make([][]byte, ErasureTotalShards)
	present := make([]bool, ErasureTotalShards)

	for _, s := range shards {
		if s.Index < 0 || s.Index >= ErasureTotalShards {
			continue
		}
		reconstruct[s.Index] = s.Data
		present[s.Index] = true
	}

	// Fill missing shards
	for i := 0; i < ErasureTotalShards; i++ {
		if !present[i] {
			reconstruct[i] = make([]byte, shardSize)
		}
	}

	// Reed-Solomon reconstruct
	if err := ee.enc.Reconstruct(reconstruct); err != nil {
		return nil, fmt.Errorf("reed-solomon reconstruct: %w", err)
	}

	// Verify K data shards are all present
	for i := 0; i < ErasureDataShards; i++ {
		if reconstruct[i] == nil {
			return nil, fmt.Errorf("data shard %d missing after reconstruction", i)
		}
	}

	// Concatenate data shards
	var ciphertext []byte
	for i := 0; i < ErasureDataShards; i++ {
		ciphertext = append(ciphertext, reconstruct[i]...)
	}

	// Trim padding (trailing zeros)
	for len(ciphertext) > 0 && ciphertext[len(ciphertext)-1] == 0 {
		ciphertext = ciphertext[:len(ciphertext)-1]
	}

	// AES decrypt
	plaintext, err := ee.aesDecrypt(ciphertext)
	if err != nil {
		return nil, fmt.Errorf("decrypt: %w", err)
	}

	log.Printf("[Erasure] 解码完成: dataID=%s recovered=%d bytes", dataID, len(plaintext))
	return plaintext, nil
}

// ── AES Helpers ──

func (ee *ErasureEncoder) aesEncrypt(plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(ee.aesKey)
	if err != nil {
		return nil, err
	}

	aesGCM, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	nonce := make([]byte, aesGCM.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}

	// Prepend nonce to ciphertext
	ciphertext := aesGCM.Seal(nonce, nonce, plaintext, nil)
	return ciphertext, nil
}

func (ee *ErasureEncoder) aesDecrypt(ciphertext []byte) ([]byte, error) {
	block, err := aes.NewCipher(ee.aesKey)
	if err != nil {
		return nil, err
	}

	aesGCM, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	nonceSize := aesGCM.NonceSize()
	if len(ciphertext) < nonceSize {
		return nil, fmt.Errorf("ciphertext too short")
	}

	nonce, ciphertext := ciphertext[:nonceSize], ciphertext[nonceSize:]
	return aesGCM.Open(nil, nonce, ciphertext, nil)
}

func makeCopy(src []byte) []byte {
	dst := make([]byte, len(src))
	copy(dst, src)
	return dst
}
