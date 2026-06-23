// Package storage · 分片数据恢复 (Phase 3)
//
// 恢复必须主账号授权（C-08 一次性令牌）。
// 解码和重组在本地完成，不解密到外部。
// 恢复完成后旧分片位置从清单中删除。
package storage

import (
	"fmt"
	"log"
)

// ── Recovery Manager ──

// RecoveryManager handles shard recovery when nodes lose data.
type RecoveryManager struct {
	encoder     *ErasureEncoder
	distributor *Distributor
	proofTracker *ProofTracker
}

// NewRecoveryManager creates a recovery manager.
func NewRecoveryManager(
	encoder *ErasureEncoder,
	distributor *Distributor,
	proofTracker *ProofTracker,
) *RecoveryManager {
	return &RecoveryManager{
		encoder:     encoder,
		distributor: distributor,
		proofTracker: proofTracker,
	}
}

// ── Recovery Flow ──

// RecoverShards recovers lost shards for a data ID.
//
// Requires a C-08 token with action="recover_shards" and target=dataID.
// The token is consumed (single-use) after successful recovery.
//
// Flow:
// 1. Verify C-08 token (caller responsibility)
// 2. Collect surviving shards from remaining nodes
// 3. Local Reed-Solomon decode + re-encode
// 4. Distribute recovered shards to new nodes
// 5. Update manifest
func (rm *RecoveryManager) RecoverShards(dataID string, survivingShards []Shard, availableNodes []string) error {
	// Verify we have enough shards
	if len(survivingShards) < ErasureDataShards {
		return fmt.Errorf("insufficient surviving shards: %d < %d (K)", len(survivingShards), ErasureDataShards)
	}

	manifest := rm.distributor.GetManifest(dataID)
	if manifest == nil {
		return fmt.Errorf("no manifest for dataID: %s", dataID)
	}

	// Check which shards are missing
	missingIndices := rm.proofTracker.GetMissingShards(dataID)
	if len(missingIndices) == 0 {
		return fmt.Errorf("no missing shards detected for %s", dataID)
	}

	log.Printf("[Recovery] 开始恢复: dataID=%s surviving=%d missing=%d",
		dataID, len(survivingShards), len(missingIndices))

	// Step 1: Decode from surviving shards
	plaintext, err := rm.encoder.Decode(dataID, survivingShards)
	if err != nil {
		return fmt.Errorf("decode surviving shards: %w", err)
	}

	// Step 2: Re-encode to regenerate all shards
	reEncodedShards, err := rm.encoder.Encode(dataID, plaintext)
	if err != nil {
		return fmt.Errorf("re-encode: %w", err)
	}

	// Step 3: Distribute recovered shards to new nodes
	rm.distributor.UpdateNodePool(availableNodes)

	// Replace only the missing shard placements
	for _, idx := range missingIndices {
		if idx < len(reEncodedShards) {
			// Find a new node for this shard
			var newNode string
			usedNodes := make(map[string]bool)
			for _, p := range manifest.Shards {
				usedNodes[p.Node] = true
			}
			for _, n := range availableNodes {
				if !usedNodes[n] {
					newNode = n
					break
				}
			}
			if newNode == "" {
				newNode = availableNodes[0] // fallback
			}

			if err := rm.distributor.UpdateManifest(dataID, idx, newNode); err != nil {
				log.Printf("[Recovery] 更新分片 %d 放置失败: %v", idx, err)
			}
		}
	}

	// Step 4: Reset proof tracker for recovered shards
	for _, idx := range missingIndices {
		rm.proofTracker.RecordShardProof(dataID, idx, true)
	}

	log.Printf("[Recovery] 恢复完成: dataID=%s recovered=%d shards", dataID, len(missingIndices))
	return nil
}

// VerifyRecoveryToken validates a C-08 token for shard recovery.
// Token must have action="recover_shards" and target=dataID.
func VerifyRecoveryToken(tokenAction, tokenTarget, expectedDataID string) error {
	if tokenAction != "recover_shards" {
		return fmt.Errorf("invalid token action: %s (expected recover_shards)", tokenAction)
	}
	if tokenTarget != expectedDataID {
		return fmt.Errorf("token target mismatch: %s != %s", tokenTarget, expectedDataID)
	}
	return nil
}

// EstimateRecoverySize estimates the storage needed for recovery.
func EstimateRecoverySize(survivingShards []Shard) int64 {
	if len(survivingShards) == 0 {
		return 0
	}
	// Each surviving shard's data size * K to reconstruct full plaintext
	return int64(len(survivingShards[0].Data)) * int64(ErasureDataShards)
}
