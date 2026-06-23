package credential

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"sync"
	"time"
)

// ShellAccount 壳体副账号——仅存在于内存，不持久化，所有关联合约完成后立即销毁。
type ShellAccount struct {
	DID         string
	PrivateKey  ed25519.PrivateKey
	PublicKey   ed25519.PublicKey
	ContractIDs []string
	ExpiresAt   time.Time
	GeneratedAt time.Time
	Credential  *Credential // C-02 壳身份委派凭证
}

// ShellAccountManager 管理壳体副账号的生成、使用和销毁。
type ShellAccountManager struct {
	mu              sync.RWMutex
	active          map[string]*ShellAccount // shellDID → 壳账户
	storeDir        string
	credMgr         *CredentialManager
	contractExpiry  ContractExpiryProvider   // 合约到期查询接口
	onDispose       func(shellDID string, contracts []string) // 销毁回调：通知 Trust Oracle
}

// ContractExpiryProvider 提供合约到期时间的查询接口。
type ContractExpiryProvider interface {
	GetContractExpiry(contractID string) (int64, error)
}

// NewShellAccountManager creates a shell account manager.
func NewShellAccountManager(storeDir string, credMgr *CredentialManager) *ShellAccountManager {
	return &ShellAccountManager{
		active:   make(map[string]*ShellAccount),
		storeDir: storeDir,
		credMgr:  credMgr,
	}
}

// SetDisposeCallback sets the callback invoked when a shell account is destroyed.
func (sam *ShellAccountManager) SetDisposeCallback(fn func(shellDID string, contracts []string)) {
	sam.mu.Lock()
	defer sam.mu.Unlock()
	sam.onDispose = fn
}

// SetContractExpiryProvider 注入合约到期查询接口。
func (sam *ShellAccountManager) SetContractExpiryProvider(provider ContractExpiryProvider) {
	sam.mu.Lock()
	defer sam.mu.Unlock()
	sam.contractExpiry = provider
}

// Generate creates a shell sub-account for contract takeover.
// The shell DID format is did:sovexis:shell:{uuid}.
func (sam *ShellAccountManager) Generate(contractIDs []string, primaryDID string, primaryCred *Credential) (*ShellAccount, error) {
	// Generate Ed25519 key pair
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate shell key: %w", err)
	}

	// Create shell DID
	didBytes := make([]byte, 12)
	rand.Read(didBytes)
	shellDID := fmt.Sprintf("did:sovexis:shell:%s", hex.EncodeToString(didBytes))

	// 动态查询合约到期时间，取所有关联合约的最大值
	expiresAt := time.Now().Add(30 * 24 * time.Hour) // 兜底：30天
	if sam.contractExpiry != nil {
		var maxExpiry int64
		for _, cid := range contractIDs {
			exp, err := sam.contractExpiry.GetContractExpiry(cid)
			if err != nil {
				log.Printf("[shell] 查询合约到期失败 %s: %v", cid, err)
				continue
			}
			if exp > maxExpiry { maxExpiry = exp }
		}
		if maxExpiry > 0 {
			expiresAt = time.Unix(maxExpiry, 0)
		} else {
			log.Printf("[shell] 无法获取合约到期时间，壳立即销毁: %s", shellDID)
			return nil, fmt.Errorf("all contracts expired or unreachable for shell %s", shellDID)
		}
	}

	shell := &ShellAccount{
		DID:         shellDID,
		PrivateKey:  priv,
		PublicKey:   pub,
		ContractIDs: contractIDs,
		ExpiresAt:   expiresAt,
		GeneratedAt: time.Now(),
	}

	// Build shell identity delegation credential (C-02, marked as shell)
	now := time.Now().UTC().Format(time.RFC3339)
	shellCred := &Credential{
		Context: "https://sovexis.io/credentials/v1",
		ID:      fmt.Sprintf("cred:shell:%s", shellDID),
		Type:    TypeIdentityDelegation,
		Version: "1.0",
		Issuer: IssuerInfo{
			DID: primaryDID,
			DelegationChain: []string{
				primaryCred.ID, // parent = primary agent delegation credential
			},
		},
		Holder: HolderInfo{
			DID:  shellDID,
			Role: "butler",
		},
		Subject: SubjectInfo{
			DelegatedIdentity: shellDID,
		},
		Permissions: PermissionSet{
			CanSign:      true,  // only for storage proof signing
			CanPay:       false,
			CanContract:  false, // cannot sign new contracts
			CanDelegate:  false,
			CanBroadcast: false,
		},
		Validity: ValidityPeriod{
			IssuedAt:  now,
			ExpiresAt: expiresAt.UTC().Format(time.RFC3339),
			Revocable: true,
		},
		Proof: CredentialProof{
			Type:               "Ed25519Signature2020",
			Created:            now,
			VerificationMethod: fmt.Sprintf("%s#keys-1", primaryDID),
		},
	}
	shell.Credential = shellCred

	// Register in credential manager
	if sam.credMgr != nil {
		sam.credMgr.Load(shellCred)
	}

	sam.mu.Lock()
	sam.active[shellDID] = shell
	sam.mu.Unlock()

	log.Printf("[Shell] 壳体副账号已生成: %s (contracts=%d expires=%s)",
		shellDID, len(contractIDs), expiresAt.UTC().Format(time.RFC3339))
	return shell, nil
}

// Dispose destroys the shell account if all associated contracts are terminated.
func (sam *ShellAccountManager) Dispose(shellDID string) error {
	sam.mu.Lock()
	shell, ok := sam.active[shellDID]
	if !ok {
		sam.mu.Unlock()
		return fmt.Errorf("shell %s not found", shellDID)
	}

	// Securely zero keys
	for i := range shell.PrivateKey {
		shell.PrivateKey[i] = 0
	}
	shell.PrivateKey = nil
	shell.PublicKey = nil

	delete(sam.active, shellDID)
	contractIDs := make([]string, len(shell.ContractIDs))
	copy(contractIDs, shell.ContractIDs)
	sam.mu.Unlock()

	// Remove credential from manager
	if sam.credMgr != nil {
		sam.credMgr.Revoke(shell.Credential.ID)
	}

	// Notify Trust Oracle callback
	if sam.onDispose != nil {
		go sam.onDispose(shellDID, contractIDs)
	}

	log.Printf("[Shell] 壳体副账号已销毁: %s", shellDID)
	return nil
}

// GetActiveContracts returns the contracts associated with a shell account.
func (sam *ShellAccountManager) GetActiveContracts(shellDID string) []string {
	sam.mu.RLock()
	defer sam.mu.RUnlock()
	if shell, ok := sam.active[shellDID]; ok {
		result := make([]string, len(shell.ContractIDs))
		copy(result, shell.ContractIDs)
		return result
	}
	return nil
}

// GetShellAccount returns the shell account by DID.
func (sam *ShellAccountManager) GetShellAccount(shellDID string) *ShellAccount {
	sam.mu.RLock()
	defer sam.mu.RUnlock()
	return sam.active[shellDID]
}

// CheckAndDisposeExpired checks all shells and disposes expired ones.
func (sam *ShellAccountManager) CheckAndDisposeExpired() int {
	sam.mu.RLock()
	expired := make([]string, 0)
	now := time.Now()
	for did, shell := range sam.active {
		if now.After(shell.ExpiresAt) {
			expired = append(expired, did)
		}
	}
	sam.mu.RUnlock()

	count := 0
	for _, did := range expired {
		if err := sam.Dispose(did); err == nil {
			count++
		}
	}
	if count > 0 {
		log.Printf("[Shell] 过期清理: %d 个壳体已销毁", count)
	}
	return count
}

// ComputeContractListHash returns the SHA-256 hash of a contract ID list.
func ComputeContractListHash(contractIDs []string) []byte {
	h := sha256.New()
	for _, id := range contractIDs {
		h.Write([]byte(id))
	}
	return h.Sum(nil)
}
