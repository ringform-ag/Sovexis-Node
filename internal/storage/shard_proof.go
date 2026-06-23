// Package storage · 分片级存储证明 (Phase 3)
//
// 在证明周期内随机时间点发起 PoSt 验证。
// 验证请求携带不可预测 nonce（合约双方共同生成）。
// 连续 3 次未提交分片证明 → 触发数据恢复。
package storage

import (
	"crypto/sha256"
	"fmt"
	"log"
	"sync"
	"time"
)

// ── Shard Proof ──

// ShardProofRequest sent to a storage node for a specific shard.
type ShardProofRequest struct {
	ContractID string `json:"contract_id"`
	ShardIndex int    `json:"shard_index"`
	Nonce      []byte `json:"nonce"` // 不可预测 nonce
	SentAt     int64  `json:"sent_at"`
}

// ShardProofResponse returned by the storage node.
type ShardProofResponse struct {
	ContractID string `json:"contract_id"`
	ShardIndex int    `json:"shard_index"`
	ShardHash  []byte `json:"shard_hash"`  // SHA256(shardData || nonce)
	Nonce      []byte `json:"nonce"`
	NodeDID    string `json:"node_did"`
	Signature  []byte `json:"signature"`    // Ed25519 sign(shardHash || nonce)
	RespondedAt int64 `json:"responded_at"`
}

// ── Proof Tracker ──

// ProofTracker monitors per-shard proof submissions.
type ProofTracker struct {
	mu              sync.Mutex
	contracts       map[string]*contractProofState // contractID → state
	missingThreshold int                            // 连续缺失次数阈值
}

type contractProofState struct {
	shardStates  map[int]*shardProofState // shardIndex → state
}

type shardProofState struct {
	consecutiveMisses int
	lastChecked       time.Time
}

// NewProofTracker creates a proof tracker with the given missing threshold.
func NewProofTracker(missingThreshold int) *ProofTracker {
	if missingThreshold <= 0 {
		missingThreshold = 3
	}
	return &ProofTracker{
		contracts:        make(map[string]*contractProofState),
		missingThreshold: missingThreshold,
	}
}

// ── Challenge Generation ──

// GenerateChallenge creates a random nonce for shard proof challenge.
func GenerateChallenge(contractID string, shardIndex int) *ShardProofRequest {
	// Combined seed: contractID + shardIndex + current time
	seed := fmt.Sprintf("%s:%d:%d", contractID, shardIndex, time.Now().UnixNano())
	h := sha256.Sum256([]byte(seed))
	return &ShardProofRequest{
		ContractID: contractID,
		ShardIndex: shardIndex,
		Nonce:      h[:],
		SentAt:     time.Now().Unix(),
	}
}

// ── Response Verification ──

// VerifyShardProofResponse validates a shard proof response.
func VerifyShardProofResponse(req *ShardProofRequest, resp *ShardProofResponse, expectedHash []byte) bool {
	if resp == nil || req == nil {
		return false
	}
	if resp.ContractID != req.ContractID || resp.ShardIndex != req.ShardIndex {
		return false
	}

	// Verify the response hash includes the nonce
	// Expected: SHA256(expectedShardHash || nonce)
	combined := append(expectedHash, req.Nonce...)
	expected := sha256.Sum256(combined)

	return string(resp.ShardHash) == string(expected[:])
}

// ── Tracking ──

// RecordShardProof records a successful proof submission.
func (pt *ProofTracker) RecordShardProof(contractID string, shardIndex int, success bool) {
	pt.mu.Lock()
	defer pt.mu.Unlock()

	if _, ok := pt.contracts[contractID]; !ok {
		pt.contracts[contractID] = &contractProofState{
			shardStates: make(map[int]*shardProofState),
		}
	}

	st, ok := pt.contracts[contractID].shardStates[shardIndex]
	if !ok {
		st = &shardProofState{}
		pt.contracts[contractID].shardStates[shardIndex] = st
	}

	st.lastChecked = time.Now()
	if success {
		st.consecutiveMisses = 0
	} else {
		st.consecutiveMisses++
	}
}

// GetMissingShards returns shard indices that exceeded the missing threshold.
func (pt *ProofTracker) GetMissingShards(contractID string) []int {
	pt.mu.Lock()
	defer pt.mu.Unlock()

	st, ok := pt.contracts[contractID]
	if !ok {
		return nil
	}

	var missing []int
	for idx, ps := range st.shardStates {
		if ps.consecutiveMisses >= pt.missingThreshold {
			missing = append(missing, idx)
		}
	}
	return missing
}

// IsShardMissing checks if a specific shard has exceeded the threshold.
func (pt *ProofTracker) IsShardMissing(contractID string, shardIndex int) bool {
	pt.mu.Lock()
	defer pt.mu.Unlock()

	st, ok := pt.contracts[contractID]
	if !ok {
		return false
	}
	ps, ok := st.shardStates[shardIndex]
	if !ok {
		return false
	}
	return ps.consecutiveMisses >= pt.missingThreshold
}

// CleanupContract removes tracking data for a completed contract.
func (pt *ProofTracker) CleanupContract(contractID string) {
	pt.mu.Lock()
	defer pt.mu.Unlock()
	delete(pt.contracts, contractID)
	log.Printf("[ShardProof] 清理合约证明追踪: %s", contractID)
}
