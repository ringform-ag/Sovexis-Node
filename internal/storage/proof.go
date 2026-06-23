package storage

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"
)

// ProofType identifies the kind of storage proof.
type ProofType string

const (
	ProofPoSt ProofType = "POST"
	ProofPDP  ProofType = "PDP"
	ProofPoR  ProofType = "POR"
)

// Proof represents a generic storage proof.
type Proof struct {
	Type       ProofType `json:"type"`
	ShardID    string    `json:"shardID"`
	Challenge  []byte    `json:"challenge"`
	Response   []byte    `json:"response"`
	Timestamp  int64     `json:"timestamp"`
	ProviderDid string   `json:"providerDid"`
}

// PDPProof is a proof of data possession.
type PDPProof struct {
	Proof
	MerkleRoot  []byte   `json:"merkleRoot"`
	MerklePath  [][]byte `json:"merklePath"`
	BlockIndex  int      `json:"blockIndex"`
}

// PoRProof is a proof of retrievability.
type PoRProof struct {
	Proof
	RecoveredHash []byte `json:"recoveredHash"`
}

// Challenge a storage challenge from a verifier.
type Challenge struct {
	ChallengeID string    `json:"challengeID"`
	ShardID     string    `json:"shardID"`
	RandomSeed  []byte    `json:"randomSeed"`
	BlockIndex  int       `json:"blockIndex"`
	Timestamp   int64     `json:"timestamp"`
}

// ProofManager manages storage proof generation and verification.
type ProofManager struct {
	provider *PebbleProvider
}

// NewProofManager creates a proof manager backed by the storage provider.
func NewProofManager(provider *PebbleProvider) *ProofManager {
	return &ProofManager{provider: provider}
}

// GeneratePoSt generates a proof of spacetime.
func (pm *ProofManager) GeneratePoSt(shardID string, challenge []byte) (*Proof, error) {
	poStProof, err := pm.provider.GeneratePoSt(shardID, challenge)
	if err != nil {
		return nil, fmt.Errorf("generate PoSt: %w", err)
	}

	return &Proof{
		Type:      ProofPoSt,
		ShardID:   shardID,
		Challenge: challenge,
		Response:  poStProof.Response,
		Timestamp: time.Now().Unix(),
	}, nil
}

// VerifyPoSt verifies a PoSt proof.
func (pm *ProofManager) VerifyPoSt(proof *Proof) (bool, error) {
	if proof.Type != ProofPoSt {
		return false, fmt.Errorf("expected PoSt proof, got %s", proof.Type)
	}

	poStProof := &PoStProof{
		ShardID:   proof.ShardID,
		Challenge: proof.Challenge,
		Response:  proof.Response,
		Timestamp: proof.Timestamp,
	}

	return pm.provider.VerifyPoSt(poStProof), nil
}

// GeneratePDP generates a proof of data possession for a random block.
func (pm *ProofManager) GeneratePDP(shardID string, challenge []byte) (*Proof, error) {
	// Retrieve the full data
	data, err := pm.provider.Retrieve(shardID)
	if err != nil {
		return nil, fmt.Errorf("retrieve data: %w", err)
	}

	// Pick a random block (simplified: use challenge bytes to determine block index)
	blockIndex := 0
	if len(challenge) >= 4 {
		blockIndex = int(challenge[0])<<24 | int(challenge[1])<<16 | int(challenge[2])<<8 | int(challenge[3])
	}
	if len(data) > 0 {
		blockIndex = blockIndex % len(data)
	}

	// Compute Merkle-like proof: HMAC(challenge, data[block])
	mac := hmac.New(sha256.New, challenge)
	if blockIndex < len(data) {
		mac.Write([]byte{data[blockIndex]})
	}
	response := mac.Sum(nil)

	return &Proof{
		Type:      ProofPDP,
		ShardID:   shardID,
		Challenge: challenge,
		Response:  response,
		Timestamp: time.Now().Unix(),
	}, nil
}

// VerifyPDP verifies a PDP proof.
func (pm *ProofManager) VerifyPDP(proof *Proof) (bool, error) {
	if proof.Type != ProofPDP {
		return false, fmt.Errorf("expected PDP proof, got %s", proof.Type)
	}

	// Recompute: same HMAC(challenge, data[block]) logic
	// For verification, we need the original data. This is a simplified check.
	data, err := pm.provider.Retrieve(proof.ShardID)
	if err != nil {
		return false, nil // can't retrieve → proof fails
	}

	blockIndex := 0
	if len(proof.Challenge) >= 4 {
		blockIndex = int(proof.Challenge[0])<<24 | int(proof.Challenge[1])<<16 |
			int(proof.Challenge[2])<<8 | int(proof.Challenge[3])
	}
	if len(data) > 0 {
		blockIndex = blockIndex % len(data)
	}

	mac := hmac.New(sha256.New, proof.Challenge)
	if blockIndex < len(data) {
		mac.Write([]byte{data[blockIndex]})
	}
	expected := mac.Sum(nil)

	return hmac.Equal(expected, proof.Response), nil
}

// GeneratePoR generates a proof of retrievability.
func (pm *ProofManager) GeneratePoR(shardID string) (*Proof, error) {
	data, err := pm.provider.Retrieve(shardID)
	if err != nil {
		return nil, fmt.Errorf("retrieve data: %w", err)
	}

	h := sha256.Sum256(data)
	return &Proof{
		Type:      ProofPoR,
		ShardID:   shardID,
		Challenge: []byte("por-challenge"),
		Response:  h[:],
		Timestamp: time.Now().Unix(),
	}, nil
}

// VerifyPoR verifies a PoR proof.
func (pm *ProofManager) VerifyPoR(proof *Proof) (bool, error) {
	if proof.Type != ProofPoR {
		return false, fmt.Errorf("expected PoR proof, got %s", proof.Type)
	}

	data, err := pm.provider.Retrieve(proof.ShardID)
	if err != nil {
		return false, nil
	}

	h := sha256.Sum256(data)
	return hmac.Equal(h[:], proof.Response), nil
}

// ChallengeProvider initiates a storage challenge to a provider.
func (pm *ProofManager) ChallengeProvider(providerDid string, contractID string, shardID string) (*Challenge, error) {
	seed := make([]byte, 32)
	// Use time as seed source
	ts := time.Now().UnixNano()
	for i := 0; i < 8; i++ {
		seed[i] = byte(ts >> (i * 8))
	}

	challenge := &Challenge{
		ChallengeID: fmt.Sprintf("ch-%d", ts),
		ShardID:     shardID,
		RandomSeed:  seed,
		BlockIndex:  int(ts % 100),
		Timestamp:   time.Now().Unix(),
	}

	return challenge, nil
}

// HandleChallenge responds to a storage challenge by generating a proof.
func (pm *ProofManager) HandleChallenge(challenge Challenge) (*Proof, error) {
	return pm.GeneratePDP(challenge.ShardID, challenge.RandomSeed)
}

// VerifyProof dispatches to the appropriate verification function.
func (pm *ProofManager) VerifyProof(proof Proof) (bool, error) {
	switch proof.Type {
	case ProofPoSt:
		return pm.VerifyPoSt(&proof)
	case ProofPDP:
		return pm.VerifyPDP(&proof)
	case ProofPoR:
		return pm.VerifyPoR(&proof)
	default:
		return false, fmt.Errorf("unknown proof type: %s", proof.Type)
	}
}

// ── Market statistics ──

// MarketStats aggregated storage market statistics.
type MarketStats struct {
	TotalContracts   int     `json:"totalContracts"`
	ActiveContracts  int     `json:"activeContracts"`
	PendingContracts int     `json:"pendingContracts"`
	TotalStorage     int64   `json:"totalStorage"`
	AveragePrice     float64 `json:"averagePrice"`
}

// GetMarketStats returns aggregated market statistics.
func (pm *ProofManager) GetMarketStats(cm *ContractManager) MarketStats {
	contracts := cm.GetActiveContracts("")
	stats := MarketStats{TotalContracts: len(contracts)}
	var totalPrice float64
	for _, c := range contracts {
		stats.TotalStorage += c.Size
		totalPrice += c.Price
		switch c.Status {
		case ContractActive:
			stats.ActiveContracts++
		case ContractPending:
			stats.PendingContracts++
		}
	}
	if stats.TotalContracts > 0 {
		stats.AveragePrice = totalPrice / float64(stats.TotalContracts)
	}
	return stats
}

var _ = json.Marshal
