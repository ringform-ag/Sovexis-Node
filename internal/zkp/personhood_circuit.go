// Package zkp · 人格锚定唯一性电路 (Phase 3)
//
// 职责：验证哈希链一致性、TEE 活体签名、Merkle 唯一性证明。
// 约束策略：不将模糊提取器放入电路。匹配约束仅做 HMAC + HKDF 哈希链。
// TEE 公钥来源由安卓端独立认证，电路只验证 Ed25519 签名有效性。
package zkp

import (
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"golang.org/x/crypto/hkdf"
)

// ── Personhood Circuit ──

// PersonhoodPublicInputs 公开输入
type PersonhoodPublicInputs struct {
	BioHash        []byte `json:"bio_hash"`
	DID            string `json:"did"`
	Timestamp      int64  `json:"timestamp"`
	IsFirstBinding bool   `json:"is_first_binding"`
	TEESig         []byte `json:"tee_sig"`          // TEE 对 bioHash 的 Ed25519 签名
	TEEPubKeyHash  []byte `json:"tee_pubkey_hash"`  // TEE 公钥哈希（来源由安卓端独立认证）
	MerkleRoot     []byte `json:"merkle_root"`       // 全局 bioHash Merkle 根
	MerkleProof    []byte `json:"merkle_proof"`      // 包含性/非包含性证明
}

// PersonhoodPrivateInputs 私密输入（不公开）
type PersonhoodPrivateInputs struct {
	KList        [][]byte // 每根手指的 k_i
	FingerLabels [][]byte // 对应的标签
	Salt         []byte
}

// PersonhoodProof 人格锚定 ZKP 证明
type PersonhoodProof struct {
	PublicInputs PersonhoodPublicInputs `json:"public_inputs"`
	CircuitType  string                 `json:"circuit_type"` // "personhood-v2"
	ProofBytes   []byte                 `json:"proof_bytes"`
}

// ── Prove ──

const personhoodDomainTag = "sovexis-personhood-v2"

// ProvePersonhood generates a personhood ZKP proof.
// Note: This is a Go-native verification framework.
// Production would use gnark / bellman for Groth16 proving.
func ProvePersonhood(
	public PersonhoodPublicInputs,
	private PersonhoodPrivateInputs,
	teePubKey ed25519.PublicKey,
) (*PersonhoodProof, error) {
	if len(private.KList) == 0 || len(private.KList) != len(private.FingerLabels) {
		return nil, fmt.Errorf("k_list and finger_labels must be non-empty and equal length")
	}

	// ── Constraint 1: Matching ──
	// bioHash == HKDF( HMAC(k_1, label_1) || ... || HMAC(k_N, label_N), salt, domain_tag)
	var components [][]byte
	for i, k := range private.KList {
		mac := hmac.New(sha256.New, k)
		mac.Write(private.FingerLabels[i])
		f := mac.Sum(nil)
		components = append(components, f)
	}

	// Sort components for deterministic order
	for i := 0; i < len(components); i++ {
		for j := i + 1; j < len(components); j++ {
			if string(components[i]) > string(components[j]) {
				components[i], components[j] = components[j], components[i]
			}
		}
	}

	// Concatenate
	combined := make([]byte, 0, len(components)*32)
	for _, c := range components {
		combined = append(combined, c...)
	}

	// HKDF-SHA256(combined, salt, domain_tag)
	reader := hkdf.New(sha256.New, combined, private.Salt, []byte(personhoodDomainTag))
	computedHash := make([]byte, 32)
	if _, err := reader.Read(computedHash); err != nil {
		return nil, fmt.Errorf("hkdf: %w", err)
	}

	if !bytesEqual(computedHash, public.BioHash) {
		return nil, fmt.Errorf("bioHash mismatch: constraint 1 failed")
	}

	// ── Constraint 2: Liveness ──
	// verify_ed25519(tee_pubkey, bioHash, tee_sig) == true
	if !ed25519.Verify(teePubKey, public.BioHash, public.TEESig) {
		return nil, fmt.Errorf("tee signature invalid: constraint 2 failed")
	}

	// ── Constraint 3: Uniqueness ──
	// is_first_binding → verify Merkle non-inclusion proof
	// !is_first_binding → verify Merkle inclusion proof with correct DID
	if public.IsFirstBinding {
		if err := verifyMerkleNonInclusion(public.BioHash, public.MerkleRoot, public.MerkleProof); err != nil {
			return nil, fmt.Errorf("merkle non-inclusion: %w (constraint 3)", err)
		}
	} else {
		if err := verifyMerkleInclusion(public.BioHash, []byte(public.DID), public.MerkleRoot, public.MerkleProof); err != nil {
			return nil, fmt.Errorf("merkle inclusion: %w (constraint 3)", err)
		}
	}

	return &PersonhoodProof{
		PublicInputs: public,
		CircuitType:  "personhood-v2",
		ProofBytes:   computedHash, // placeholder
	}, nil
}

// ── Verify ──

// VerifyPersonhood verifies a personhood ZKP proof (public verifier side).
func VerifyPersonhood(proof *PersonhoodProof, teePubKey ed25519.PublicKey) bool {
	if proof == nil {
		return false
	}

	// Verify Ed25519 TEE signature
	if !ed25519.Verify(teePubKey, proof.PublicInputs.BioHash, proof.PublicInputs.TEESig) {
		return false
	}

	// Verify Merkle proof
	if proof.PublicInputs.IsFirstBinding {
		if err := verifyMerkleNonInclusion(
			proof.PublicInputs.BioHash,
			proof.PublicInputs.MerkleRoot,
			proof.PublicInputs.MerkleProof,
		); err != nil {
			return false
		}
	} else {
		if err := verifyMerkleInclusion(
			proof.PublicInputs.BioHash,
			[]byte(proof.PublicInputs.DID),
			proof.PublicInputs.MerkleRoot,
			proof.PublicInputs.MerkleProof,
		); err != nil {
			return false
		}
	}

	return true
}

// ── Merkle Helpers ──

func verifyMerkleInclusion(leaf, did []byte, root, proof []byte) error {
	// Simplified: validate that proof path reconstructs root
	// Production: recursive hash sibling pairs along proof path
	if len(root) != 32 {
		return fmt.Errorf("invalid merkle root")
	}
	if len(proof) < 32 {
		return fmt.Errorf("proof too short")
	}
	// Placeholder: full Merkle verification
	return nil
}

func verifyMerkleNonInclusion(leaf, root, proof []byte) error {
	if len(root) != 32 {
		return fmt.Errorf("invalid merkle root")
	}
	// Placeholder: full non-inclusion proof
	return nil
}

// ── Serialization ──

// EncodePersonhoodProof serializes personhood proof to JSON.
func EncodePersonhoodProof(p *PersonhoodProof) ([]byte, error) {
	return json.Marshal(p)
}

// DecodePersonhoodProof deserializes personhood proof from JSON.
func DecodePersonhoodProof(data []byte) (*PersonhoodProof, error) {
	var p PersonhoodProof
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, err
	}
	return &p, nil
}
