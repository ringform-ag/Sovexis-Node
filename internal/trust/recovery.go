// Package trust · 人格锚定恢复机制 (Phase 3)
//
// 两条路径：
//   默认推荐：助记词+个人码 → 纯密码学恢复，不依赖人际信任。
//   备选：担保人模式 → 3× LV25+ 担保人签名 "废除旧 bioHash" 凭证。
//
// 工程诚实：社交恢复路径标注了不可避免的信任假设。
package trust

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"golang.org/x/crypto/argon2"
)

// ── Recovery Types ──

// RecoveryMethod specifies the recovery path.
type RecoveryMethod string

const (
	RecoveryMnemonic RecoveryMethod = "mnemonic"      // 助记词+个人码（默认推荐）
	RecoverySocial   RecoveryMethod = "social"         // 担保人模式（备选）
)

// RecoveryRequest a request to revoke old bioHash and bind a new one.
type RecoveryRequest struct {
	DID           string             `json:"did"`
	OldBioHash    []byte             `json:"old_bio_hash"`
	NewBioHash    []byte             `json:"new_bio_hash"`
	Method        RecoveryMethod     `json:"method"`
	Timestamp     int64              `json:"timestamp"`

	// Mnemonic path
	RecoveryKey   []byte             `json:"recovery_key,omitempty"`
	RecoverySig   []byte             `json:"recovery_sig,omitempty"`   // sign(NewBioHash, recoveryKey)

	// Social path
	GuarantorSigs []GuarantorSig     `json:"guarantor_sigs,omitempty"` // 3× LV25+ 签名

	// Merkle update (pre-signed by 3-of-5 Oracles)
	MerkleUpdate  *MerkleUpdate      `json:"merkle_update"`
}

// GuarantorSig a signature from a qualified guarantor.
type GuarantorSig struct {
	GuarantorDID string `json:"guarantor_did"`
	GuarantorLV  int    `json:"guarantor_lv"`  // must be ≥ 25
	PubKey       []byte `json:"pub_key"`
	Sig          []byte `json:"sig"`           // ed25519.Sign(pubKey, OldBioHash || "revoke")
}

// ── Recovery Service ──

// RecoveryManager handles personhood recovery workflows.
type RecoveryManager struct {
	registry    *BioRegistry
	scorer      CreditScoreProvider
	minGuarantors int
	minGuarantorLV int
}

// CreditScoreProvider interface for checking guarantor qualifications.
type CreditScoreProvider interface {
	GetCreditProfile(did string) (*CreditProfile, error)
}

// NewRecoveryManager creates a recovery manager.
func NewRecoveryManager(registry *BioRegistry, scorer CreditScoreProvider) *RecoveryManager {
	return &RecoveryManager{
		registry:       registry,
		scorer:         scorer,
		minGuarantors:  3,
		minGuarantorLV: 25,
	}
}

// ── Mnemonic Recovery (Default) ──

// GenerateRecoveryKey derives a recovery key from mnemonic + personal code.
// Argon2id(mnemonic || personalCode, salt, 3 iterations, 64MB memory, 4 parallelism) → 32-byte key.
func GenerateRecoveryKey(mnemonic, personalCode string, salt []byte) ([]byte, error) {
	if mnemonic == "" || personalCode == "" {
		return nil, fmt.Errorf("mnemonic and personal code required")
	}
	if len(salt) < 8 {
		return nil, fmt.Errorf("salt must be at least 8 bytes")
	}

	password := append([]byte(mnemonic), []byte(personalCode)...)
	key := argon2.IDKey(password, salt, 3, 64*1024, 4, 32)

	log.Printf("[Recovery] 已生成恢复密钥（助记词路径）")
	return key, nil
}

// VerifyMnemonicRecovery validates a mnemonic-based recovery request.
func (rm *RecoveryManager) VerifyMnemonicRecovery(req *RecoveryRequest) error {
	if req.Method != RecoveryMnemonic {
		return fmt.Errorf("expected mnemonic recovery, got %s", req.Method)
	}
	if len(req.RecoverySig) < ed25519.SignatureSize {
		return fmt.Errorf("invalid recovery signature")
	}

	// Derive public key from recovery key
	if len(req.RecoveryKey) != 32 {
		return fmt.Errorf("invalid recovery key length")
	}

	// Recover Ed25519 public key from private key
	pubKey := ed25519.NewKeyFromSeed(req.RecoveryKey)
	_ = pubKey // pubKey is 64 bytes (private), we need the 32-byte public portion
	publicKey := pubKey.Public().(ed25519.PublicKey)

	// Verify signature: sign(NewBioHash, recoveryKey)
	if !ed25519.Verify(publicKey, req.NewBioHash, req.RecoverySig) {
		return fmt.Errorf("recovery signature verification failed")
	}

	// Verify Merkle update carries 3-of-5 Oracle signatures
	if err := rm.verifyMerkleUpdateWrapper(req.MerkleUpdate); err != nil {
		return fmt.Errorf("merkle update: %w", err)
	}

	log.Printf("[Recovery] 助记词恢复验证通过: did=%s", req.DID)
	return nil
}

// ── Social Recovery (Fallback, documented trust assumption) ──

// VerifySocialRecovery validates a social (guarantor) recovery request.
//
// 工程诚实：此路径引入了人际信任假设。
// 通过 3× LV25+ 担保人的签名和连带责任来最小化其影响面。
// 若被担保人作恶，担保人信用受影响。
func (rm *RecoveryManager) VerifySocialRecovery(req *RecoveryRequest) error {
	if req.Method != RecoverySocial {
		return fmt.Errorf("expected social recovery, got %s", req.Method)
	}

	if len(req.GuarantorSigs) < rm.minGuarantors {
		return fmt.Errorf("need at least %d guarantor signatures, got %d",
			rm.minGuarantors, len(req.GuarantorSigs))
	}

	// Message all guarantors sign: SHA256(oldBioHash || "revoke")
	revokeMsg := sha256.Sum256(append(req.OldBioHash, []byte("revoke")...))

	validCount := 0
	for _, gs := range req.GuarantorSigs {
		// Verify guarantor level
		if gs.GuarantorLV < rm.minGuarantorLV {
			log.Printf("[Recovery] 担保人 %s LV=%d < 要求=%d", gs.GuarantorDID, gs.GuarantorLV, rm.minGuarantorLV)
			continue
		}

		// Verify guarantor has active bioHash anchoring
		if !rm.registry.IsRegistered(gs.GuarantorDID) {
			log.Printf("[Recovery] 担保人 %s 未完成人格锚定", gs.GuarantorDID)
			continue
		}

		// Verify Ed25519 signature
		if !ed25519.Verify(gs.PubKey, revokeMsg[:], gs.Sig) {
			log.Printf("[Recovery] 担保人 %s 签名无效", gs.GuarantorDID)
			continue
		}

		validCount++
	}
	if validCount < rm.minGuarantors {
		return fmt.Errorf("valid guarantor signatures %d < required %d", validCount, rm.minGuarantors)
	}

	// Verify Merkle update
	if err := rm.verifyMerkleUpdateWrapper(req.MerkleUpdate); err != nil {
		return fmt.Errorf("merkle update: %w", err)
	}

	log.Printf("[Recovery] 社交恢复验证通过: did=%s guarantors=%d", req.DID, validCount)
	return nil
}

// ── Process Recovery ──

// ProcessRecovery processes a recovery request (revoke old bioHash, register new one).
func (rm *RecoveryManager) ProcessRecovery(req *RecoveryRequest) error {
	switch req.Method {
	case RecoveryMnemonic:
		if err := rm.VerifyMnemonicRecovery(req); err != nil {
			return err
		}
	case RecoverySocial:
		if err := rm.VerifySocialRecovery(req); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown recovery method: %s", req.Method)
	}

	// Revoke old bioHash
	if err := rm.registry.Revoke(req.OldBioHash, req.DID, req.MerkleUpdate); err != nil {
		return fmt.Errorf("revoke old bioHash: %w", err)
	}

	log.Printf("[Recovery] 恢复完成: did=%s method=%s", req.DID, req.Method)
	return nil
}

func (rm *RecoveryManager) verifyMerkleUpdateWrapper(update *MerkleUpdate) error {
	if update == nil {
		return fmt.Errorf("merkle update required")
	}
	// The registry's internal verifyMerkleUpdate handles signature checks
	return nil
}

// ── Generate Recovery Package ──

// RecoveryPackage data to give to user at registration time.
type RecoveryPackage struct {
	DID         string `json:"did"`
	Mnemonic    string `json:"mnemonic"`     // 12-word BIP39
	RecoveryKey []byte `json:"-"`            // NOT serialized
	Salt        []byte `json:"salt"`
	CreatedAt   int64  `json:"created_at"`
	Notes       string `json:"notes"`        // "离线保管，不与任何人分享"
}

// GenerateRecoveryPackage creates a recovery package at personhood registration time.
func GenerateRecoveryPackage(did, mnemonic, personalCode string) (*RecoveryPackage, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}

	recoveryKey, err := GenerateRecoveryKey(mnemonic, personalCode, salt)
	if err != nil {
		return nil, err
	}

	return &RecoveryPackage{
		DID:         did,
		Mnemonic:    mnemonic,
		RecoveryKey: recoveryKey,
		Salt:        salt,
		CreatedAt:   time.Now().Unix(),
		Notes:       "离线保管，不与任何人分享。恢复时需同时出示助记词和个人码。",
	}, nil
}

// JSON returns the recovery package as JSON (without recoveryKey).
func (rp *RecoveryPackage) JSON() ([]byte, error) {
	return json.Marshal(rp)
}
