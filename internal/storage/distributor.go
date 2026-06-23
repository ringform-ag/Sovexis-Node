// Package storage · 分片分发策略 (Phase 3)
//
// 10 个分片分发到至少 6 个不同节点。同一数据的 K 个数据块不落在同一节点。
// 分片清单使用主账号公钥加密存储。
package storage

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log"
	"math/big"
	"sync"
)

// ── Shard Manifest ──

// ShardManifest tracks where each shard is stored.
type ShardManifest struct {
	DataID      string             `json:"data_id"`
	TotalShards int                `json:"total_shards"` // 10
	DataShards  int                `json:"data_shards"`  // 5
	Shards      []ShardPlacement   `json:"shards"`
	EncryptedWith string           `json:"encrypted_with"` // "master_public_key"
	CreatedAt   int64              `json:"created_at"`
}

// ShardPlacement records where a single shard is stored.
type ShardPlacement struct {
	Index  int    `json:"index"`
	Node   string `json:"node"`   // node DID
	Hash   []byte `json:"hash"`   // shard SHA256
}

// ── Distributor ──

// Distributor handles shard placement across nodes.
type Distributor struct {
	mu          sync.RWMutex
	manifests   map[string]*ShardManifest // dataID → manifest
	nodePool    []string                   // known storage node DIDs
}

// NewDistributor creates a shard distributor.
func NewDistributor(knownNodes []string) *Distributor {
	return &Distributor{
		manifests: make(map[string]*ShardManifest),
		nodePool:  knownNodes,
	}
}

// UpdateNodePool refreshes the known node list.
func (d *Distributor) UpdateNodePool(nodes []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.nodePool = nodes
}

// ── Distribute ──

// Distribute assigns shards to nodes ensuring:
// - At least 6 different nodes
// - No single node holds all K data shards
// - Shards 0-4 (data) are spread across at least 3 different nodes
func (d *Distributor) Distribute(shards []Shard) (*ShardManifest, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if len(shards) != ErasureTotalShards {
		return nil, fmt.Errorf("expected %d shards, got %d", ErasureTotalShards, len(shards))
	}
	if len(d.nodePool) < 6 {
		return nil, fmt.Errorf("need at least 6 storage nodes, have %d", len(d.nodePool))
	}

	nodes := make([]string, len(d.nodePool))
	copy(nodes, d.nodePool)
	shuffleNodes(nodes)

	manifest := &ShardManifest{
		DataID:      shards[0].DataID,
		TotalShards: ErasureTotalShards,
		DataShards:  ErasureDataShards,
		Shards:      make([]ShardPlacement, ErasureTotalShards),
	}

	// Track which nodes hold data shards (0-4)
	dataNodeCount := make(map[string]int)

	nodeIdx := 0
	for i := 0; i < ErasureTotalShards; i++ {
		targetNode := nodes[nodeIdx%len(nodes)]

		// Constraint: ensure data shards are spread across ≥ 3 nodes
		if i < ErasureDataShards {
			// If this node already has 2 data shards, skip to next
			for dataNodeCount[targetNode] >= 2 && nodeIdx < len(nodes)*3 {
				nodeIdx++
				targetNode = nodes[nodeIdx%len(nodes)]
			}
			dataNodeCount[targetNode]++
		}

		manifest.Shards[i] = ShardPlacement{
			Index: shards[i].Index,
			Node:  targetNode,
			Hash:  shards[i].Hash,
		}
		nodeIdx++
	}

	// Verify constraints
	uniqueNodes := make(map[string]bool)
	for _, p := range manifest.Shards {
		uniqueNodes[p.Node] = true
	}
	if len(uniqueNodes) < 6 {
		return nil, fmt.Errorf("distribution failed: only %d unique nodes, need ≥ 6", len(uniqueNodes))
	}

	dataNodes := make(map[string]bool)
	for _, p := range manifest.Shards[:ErasureDataShards] {
		dataNodes[p.Node] = true
	}
	if len(dataNodes) < 3 {
		return nil, fmt.Errorf("data shards concentrated on %d nodes, need ≥ 3", len(dataNodes))
	}

	d.manifests[manifest.DataID] = manifest

	log.Printf("[Distributor] 分片分发完成: dataID=%s nodes=%d dataNodes=%d",
		manifest.DataID, len(uniqueNodes), len(dataNodes))
	return manifest, nil
}

// GetManifest returns the shard manifest for a data ID.
func (d *Distributor) GetManifest(dataID string) *ShardManifest {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.manifests[dataID]
}

// UpdateManifest updates a shard placement (e.g., after recovery).
func (d *Distributor) UpdateManifest(dataID string, index int, newNode string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	m, ok := d.manifests[dataID]
	if !ok {
		return fmt.Errorf("manifest not found: %s", dataID)
	}
	for i, p := range m.Shards {
		if p.Index == index {
			m.Shards[i].Node = newNode
			log.Printf("[Distributor] 分片 %d 迁移: dataID=%s → %s", index, dataID, newNode)
			return nil
		}
	}
	return fmt.Errorf("shard index %d not found in manifest", index)
}

// RemoveManifest deletes a manifest (all contracts completed).
func (d *Distributor) RemoveManifest(dataID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.manifests, dataID)
}

// ── Helpers ──

func shuffleNodes(nodes []string) {
	for i := len(nodes) - 1; i > 0; i-- {
		j, _ := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		nodes[i], nodes[j.Int64()] = nodes[j.Int64()], nodes[i]
	}
}

// SerializeManifest marshals a manifest to JSON.
func SerializeManifest(m *ShardManifest) ([]byte, error) {
	return json.Marshal(m)
}

// DeserializeManifest unmarshals JSON to a manifest.
func DeserializeManifest(data []byte) (*ShardManifest, error) {
	var m ShardManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// VerifyShardHash checks a shard's hash against the manifest.
func VerifyShardHash(shard Shard, placement ShardPlacement) bool {
	h := sha256.Sum256(shard.Data)
	return string(h[:]) == string(placement.Hash)
}

var _ = fmt.Sprintf // keep import
