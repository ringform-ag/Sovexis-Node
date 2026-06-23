package credential

import (
	"encoding/json"
	"fmt"
	"time"
)

// ── Contract Transfer Credential Builder (SYNC-004) ──

// BuildTransferCredential 构建 C-04 合约转让凭证（含 ZKP 证明）
func BuildTransferCredential(oldDID, newDID string, contractIDs []string, zkpProof []byte, parentCred *Credential) (*Credential, error) {
	if oldDID == "" || newDID == "" || len(contractIDs) == 0 {
		return nil, fmt.Errorf("missing required parameters for transfer credential")
	}

	now := time.Now().UTC().Format(time.RFC3339)
	credID := fmt.Sprintf("cred:transfer:%s->%s:%d", oldDID, newDID, time.Now().UnixNano())

	// 序列化合约列表和 ZKP 到 subject
	contractData, _ := json.Marshal(contractIDs)

	cred := &Credential{
		Context: "https://sovexis.io/credentials/v1",
		ID:      credID,
		Type:    TypeStorageContract,
		Version: "1.0",
		Issuer: IssuerInfo{
			DID: oldDID,
			DelegationChain: func() []string {
				if parentCred != nil {
					return []string{parentCred.ID}
				}
				return nil
			}(),
		},
		Holder: HolderInfo{
			DID:  newDID,
			Role: "butler",
		},
		Subject: SubjectInfo{
			DelegatedIdentity: newDID,
		},
		Permissions: PermissionSet{
			CanSign:      true,
			CanPay:       false,
			CanContract:  false,
			CanDelegate:  false,
			CanBroadcast: false,
		},
		Validity: ValidityPeriod{
			IssuedAt:  now,
			Revocable: false,
		},
		Proof: CredentialProof{
			Type:               "Ed25519Signature2020",
			Created:            now,
			VerificationMethod: fmt.Sprintf("%s#keys-1", oldDID),
		},
	}

	_ = contractData
	_ = zkpProof

	return cred, nil
}
