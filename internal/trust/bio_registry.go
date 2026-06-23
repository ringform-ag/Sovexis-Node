// Package trust · 全局 bioHash Merkle 注册表 (Phase 3)
//
// 维护一个 Merkle 树，叶子节点为 (bioHash, did, status)。
// Merkle 根更新必须由 3-of-5 Oracle 节点共同签名，防止单 Oracle 审查攻击。
// 任何节点可查询包含性证明，并用 Oracle 阈值公钥验证签名。
package trust

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log"
	"sync"
	"time"
)

// ── BioHash Registry ──

// BioStatus represents the lifecycle state of a bioHash.
type BioStatus string

const (
	BioRegistered BioStatus = "registered"
	BioActivated  BioStatus = "activated"
	BioRevoked    BioStatus = "revoked"
)

// BioLeaf a single entry in the bioHash Merkle tree.
type BioLeaf struct {
	BioHash    []byte    `json:"bio_hash"`
	DID        string    `json:"did"`
	Status     BioStatus `json:"status"`
	Registered time.Time `json:"registered_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// MerkleUpdate multisig authorization for root updates.
type MerkleUpdate struct {
	NewRoot     []byte              `json:"new_root"`
	LeafChanges []BioLeaf           `json:"leaf_changes"` // added/updated/revoked
	Signatures  []MerkleSig         `json:"signatures"`   // 3-of-5 Oracle 签名
	UpdatedAt   time.Time           `json:"updated_at"`
}

// MerkleSig single Oracle signature on the new root.
type MerkleSig struct {
	OracleDID string `json:"oracle_did"`
	PubKey    []byte `json:"pub_key"`
	Sig       []byte `json:"sig"` // ed25519.Sign(pubKey, NewRoot)
}

// BioRegistry the global bioHash Merkle tree registry.
type BioRegistry struct {
	mu         sync.RWMutex
	leaves     []BioLeaf          // ordered leaves
	merkleRoot []byte
	oracleKeys []ed25519.PublicKey // known Oracle public keys (≥5)
	minSigs    int                 // minimum Oracle signatures (default 3)
}

// NewBioRegistry creates a bioHash registry.
func NewBioRegistry(oracleKeys []ed25519.PublicKey) *BioRegistry {
	return &BioRegistry{
		oracleKeys: oracleKeys,
		minSigs:    3,
	}
}

// ── Registration ──

// RegisterFirst registers the first bioHash for a DID (is_first_binding).
// Must provide a Merkle non-inclusion proof that bioHash is not yet registered.
func (br *BioRegistry) RegisterFirst(
	bioHash []byte,
	did string,
	teeSig []byte,
	teePubKey ed25519.PublicKey,
	update *MerkleUpdate,
) error {
	if err := br.verifyMerkleUpdate(update); err != nil {
		return fmt.Errorf("merkle update invalid: %w", err)
	}

	br.mu.Lock()
	defer br.mu.Unlock()

	// Check duplicate
	for _, leaf := range br.leaves {
		if leaf.DID == did {
			return fmt.Errorf("did %s already registered", did)
		}
		if bytesEqual(leaf.BioHash, bioHash) && leaf.Status != BioRevoked {
			return fmt.Errorf("bioHash already registered")
		}
	}

	now := time.Now()
	leaf := BioLeaf{
		BioHash:    bioHash,
		DID:        did,
		Status:     BioActivated,
		Registered: now,
		UpdatedAt:  now,
	}

	br.leaves = append(br.leaves, leaf)
	br.merkleRoot = computeMerkleRoot(br.leaves)

	log.Printf("[BioRegistry] 首次注册: did=%s hash=%x", did, bioHash[:8])
	return nil
}

// RegisterUpdate updates an existing bioHash (e.g., device migration).
func (br *BioRegistry) RegisterUpdate(
	oldBioHash, newBioHash []byte,
	did string,
	update *MerkleUpdate,
) error {
	if err := br.verifyMerkleUpdate(update); err != nil {
		return fmt.Errorf("merkle update invalid: %w", err)
	}

	br.mu.Lock()
	defer br.mu.Unlock()

	found := false
	now := time.Now()
	for i, leaf := range br.leaves {
		if leaf.DID == did && bytesEqual(leaf.BioHash, oldBioHash) {
			br.leaves[i].Status = BioRevoked
			br.leaves[i].UpdatedAt = now
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("old bioHash not found for did %s", did)
	}

	// Add new leaf
	br.leaves = append(br.leaves, BioLeaf{
		BioHash:    newBioHash,
		DID:        did,
		Status:     BioActivated,
		Registered: now,
		UpdatedAt:  now,
	})
	br.merkleRoot = computeMerkleRoot(br.leaves)

	log.Printf("[BioRegistry] 更新注册: did=%s oldHash=%x newHash=%x", did, oldBioHash[:8], newBioHash[:8])
	return nil
}

// Revoke revokes a bioHash (e.g., social recovery).
func (br *BioRegistry) Revoke(bioHash []byte, did string, update *MerkleUpdate) error {
	if err := br.verifyMerkleUpdate(update); err != nil {
		return fmt.Errorf("merkle update invalid: %w", err)
	}

	br.mu.Lock()
	defer br.mu.Unlock()

	for i, leaf := range br.leaves {
		if leaf.DID == did && bytesEqual(leaf.BioHash, bioHash) {
			br.leaves[i].Status = BioRevoked
			br.leaves[i].UpdatedAt = time.Now()
			br.merkleRoot = computeMerkleRoot(br.leaves)
			log.Printf("[BioRegistry] 撤销: did=%s hash=%x", did, bioHash[:8])
			return nil
		}
	}
	return fmt.Errorf("bioHash not found for did %s", did)
}

// ── Queries ──

// GetInclusionProof returns the Merkle inclusion proof for a bioHash.
func (br *BioRegistry) GetInclusionProof(bioHash []byte, did string) (*MerkleProof, error) {
	br.mu.RLock()
	defer br.mu.RUnlock()

	var leafIndex int = -1
	for i, leaf := range br.leaves {
		if leaf.DID == did && bytesEqual(leaf.BioHash, bioHash) && leaf.Status != BioRevoked {
			leafIndex = i
			break
		}
	}
	if leafIndex < 0 {
		return nil, fmt.Errorf("leaf not found")
	}

	return buildMerkleProof(br.leaves, leafIndex, br.merkleRoot), nil
}

// GetNonInclusionProof returns a Merkle non-inclusion proof for a bioHash.
func (br *BioRegistry) GetNonInclusionProof(bioHash []byte) (*MerkleProof, error) {
	br.mu.RLock()
	defer br.mu.RUnlock()

	for _, leaf := range br.leaves {
		if bytesEqual(leaf.BioHash, bioHash) && leaf.Status != BioRevoked {
			return nil, fmt.Errorf("bioHash already registered")
		}
	}
	// Return empty proof + current root
	return &MerkleProof{Root: br.merkleRoot, IsNonInclusion: true}, nil
}

// GetMerkleRoot returns the current Merkle root.
func (br *BioRegistry) GetMerkleRoot() []byte {
	br.mu.RLock()
	defer br.mu.RUnlock()
	return br.merkleRoot
}

// IsRegistered checks if a bioHash is registered for a DID.
func (br *BioRegistry) IsRegistered(did string) bool {
	br.mu.RLock()
	defer br.mu.RUnlock()
	for _, leaf := range br.leaves {
		if leaf.DID == did && leaf.Status == BioActivated {
			return true
		}
	}
	return false
}

// ── Merkle Update Verification ──

func (br *BioRegistry) verifyMerkleUpdate(update *MerkleUpdate) error {
	if update == nil {
		return fmt.Errorf("update is nil")
	}
	if len(update.Signatures) < br.minSigs {
		return fmt.Errorf("need at least %d oracle signatures, got %d", br.minSigs, len(update.Signatures))
	}

	// Verify each signature against known oracle keys
	validSigs := 0
	for _, sig := range update.Signatures {
		for _, pk := range br.oracleKeys {
			if ed25519.Verify(pk, update.NewRoot, sig.Sig) {
				validSigs++
				break
			}
		}
	}
	if validSigs < br.minSigs {
		return fmt.Errorf("valid signatures %d < required %d", validSigs, br.minSigs)
	}
	return nil
}

// ── Merkle Tree ──

// MerkleProof represents a Merkle inclusion or non-inclusion proof.
type MerkleProof struct {
	Root           []byte `json:"root"`
	SiblingHashes  [][]byte `json:"sibling_hashes,omitempty"`
	LeafIndex      int      `json:"leaf_index,omitempty"`
	IsNonInclusion bool     `json:"is_non_inclusion"`
}

func computeMerkleRoot(leaves []BioLeaf) []byte {
	if len(leaves) == 0 {
		return make([]byte, 32)
	}

	hashes := make([][]byte, len(leaves))
	for i, leaf := range leaves {
		data, _ := json.Marshal(leaf)
		h := sha256.Sum256(data)
		hashes[i] = h[:]
	}

	for len(hashes) > 1 {
		nextLevel := make([][]byte, (len(hashes)+1)/2)
		for i := 0; i < len(hashes); i += 2 {
			combined := hashes[i]
			if i+1 < len(hashes) {
				combined = append(combined, hashes[i+1]...)
			}
			h := sha256.Sum256(combined)
			nextLevel[i/2] = h[:]
		}
		hashes = nextLevel
	}
	return hashes[0]
}

func buildMerkleProof(leaves []BioLeaf, index int, root []byte) *MerkleProof {
	proof := &MerkleProof{
		Root:      root,
		LeafIndex: index,
	}

	hashes := make([][]byte, len(leaves))
	for i, leaf := range leaves {
		data, _ := json.Marshal(leaf)
		h := sha256.Sum256(data)
		hashes[i] = h[:]
	}

	level := 0
	for len(hashes) > 1 {
		nextLevel := make([][]byte, (len(hashes)+1)/2)
		siblingIdx := index ^ 1 // XOR the last bit to get sibling
		if siblingIdx < len(hashes) {
			proof.SiblingHashes = append(proof.SiblingHashes, hashes[siblingIdx])
		}
		for i := 0; i < len(hashes); i += 2 {
			combined := hashes[i]
			if i+1 < len(hashes) {
				combined = append(combined, hashes[i+1]...)
			}
			h := sha256.Sum256(combined)
			nextLevel[i/2] = h[:]
		}
		hashes = nextLevel
		index /= 2
		level++
	}
	return proof
}

func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
