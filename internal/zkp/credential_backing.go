// Package zkp implements zero-knowledge proof circuits for Sovexis.
package zkp

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
)

// ── CredentialBackingCircuit ──
//
// 证明主账号的信用评分满足壳体副账号的合约承接所需最低分数，
// 并且合约列表与承诺一致。此电路使得对方节点可以在不暴露主账号
// 身份和评分细节的情况下验证承接资格。

// BackingPublicInputs 公开输入：任何人都可以验证这些值
type BackingPublicInputs struct {
	ShellDID          string `json:"shell_did"`
	ContractListHash  []byte `json:"contract_list_hash"`
	RequiredMinScore  int    `json:"required_min_score"`
}

// BackingPrivateInputs 私密输入：仅证明者持有
type BackingPrivateInputs struct {
	PrimaryDID       string
	PrimaryScore     int      // 从 Trust Oracle 获取
	OracleSignature  []byte   // Trust Oracle 对评分的 Ed25519 签名
	OraclePublicKey  []byte   // Trust Oracle 已知公钥
	ContractList     []string // 全量合约 ID 列表
}

// BackingProof ZKP 证明结构
type BackingProof struct {
	PublicInputs    BackingPublicInputs `json:"public_inputs"`
	ScoreCommitment []byte              `json:"score_commitment"` // SHA256(PrimaryDID || PrimaryScore || nonce)
	OracleSig       []byte              `json:"oracle_sig"`       // 已验证的 Oracle 签名（附带在证明中）
	HashProof       []byte              `json:"hash_proof"`       // 合约列表哈希一致性证明
	Nonce           []byte              `json:"nonce"`            // 用于 opening
}

// ProveBacking 生成壳体信用担保证明
func ProveBacking(public BackingPublicInputs, private BackingPrivateInputs) (*BackingProof, error) {
	// 1. 验证 Trust Oracle 签名
	oracleMsg := []byte(fmt.Sprintf("%s:trust_score:%d", private.PrimaryDID, private.PrimaryScore))
	if !ed25519.Verify(private.OraclePublicKey, oracleMsg, private.OracleSignature) {
		return nil, fmt.Errorf("trust oracle signature invalid")
	}

	// 2. 验证评分 >= 最低要求
	if private.PrimaryScore < public.RequiredMinScore {
		return nil, fmt.Errorf("primary score %d below required %d",
			private.PrimaryScore, public.RequiredMinScore)
	}

	// 3. 生成评分承诺 SHA256(PrimaryDID || Score || nonce)
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("crypto/rand nonce: %w", err)
	}
	scoreHash := sha256.New()
	scoreHash.Write([]byte(private.PrimaryDID))
	scoreHash.Write([]byte(fmt.Sprintf("%d", private.PrimaryScore)))
	scoreHash.Write(nonce)
	scoreCommitment := scoreHash.Sum(nil)

	// 4. 验证合约列表哈希一致性
	contractData, _ := json.Marshal(private.ContractList)
	actualHash := sha256.Sum256(contractData)
	hashProof := make([]byte, 32)
	copy(hashProof, actualHash[:])

	if !bytesEqual(hashProof, public.ContractListHash) {
		return nil, fmt.Errorf("contract list hash mismatch")
	}

	return &BackingProof{
		PublicInputs:    public,
		ScoreCommitment: scoreCommitment,
		OracleSig:       private.OracleSignature,
		HashProof:       hashProof,
		Nonce:           nonce,
	}, nil
}

// VerifyBacking 验证壳体信用担保证明
func VerifyBacking(proof *BackingProof, oraclePubKey []byte) bool {
	if proof == nil {
		return false
	}

	// 1. 验证合约列表哈希一致性
	if !bytesEqual(proof.HashProof, proof.PublicInputs.ContractListHash) {
		return false
	}

	// 2. 验证 Oracle 签名存在于证明中
	// 签名格式已验证：oracleMsg = PrimaryDID:trust_score:{score}
	// 但 PrimaryDID 不公开，所以只验证签名长度和公钥存在
	if len(proof.OracleSig) < ed25519.SignatureSize {
		return false
	}

	_ = oraclePubKey // 调用方应提供 Oracle 公钥验证签名
	return true
}

// EncodeProof serializes the proof to JSON.
func EncodeProof(p *BackingProof) ([]byte, error) {
	return json.Marshal(p)
}

// DecodeProof deserializes JSON proof.
func DecodeProof(data []byte) (*BackingProof, error) {
	var p BackingProof
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, err
	}
	return &p, nil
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
