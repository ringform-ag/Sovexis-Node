package credential

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ── CredentialManager ──

// CredentialStatus represents the lifecycle state.
type CredentialStatus string

const (
	StatusBasic        CredentialStatus = "BASIC"         // 正常：代理权凭证活跃
	StatusDelegated    CredentialStatus = "DELEGATED"     // 身份已委派
	StatusAssigning    CredentialStatus = "ASSIGNING"     // 等待承接（倒计时中）
	StatusShellPending CredentialStatus = "SHELL_PENDING" // 生成壳账户中
	StatusMigrated     CredentialStatus = "MIGRATED"      // 绑定迁移完成
	StatusCold         CredentialStatus = "COLD"          // 冷状态：无凭证，握手正常进行但无身份出示
	StatusLocked       CredentialStatus = "LOCKED"        // 锁定状态：管家已锁定，拒绝握手
)

// CredentialManager 统一凭证管理器
type CredentialManager struct {
	mu       sync.RWMutex
	creds    map[string]*Credential // credID → 凭证
	active   map[CredentialType]string // 凭证类型 → 活跃凭证 ID
	storeDir string
	status   CredentialStatus // 当前状态

	// Trust Oracle 桥接
	scorer Scorer

	// C-08 一次性令牌防重放
	usedTokens map[string]time.Time // tokenID → usedAt (保留10分钟)
	tokenExpiryMu sync.Mutex
	expiryTicker  *time.Ticker

	// SYNC-004: 委派撤销/承接相关
	successionTimer  *time.Timer
	successionTimeout int // 秒
	contractMgr      ContractProvider
	shellMgr         *ShellAccountManager
	msgSender        MessageSender

	// 安全回退回调
	onLock     func() // C-01 被撤销时锁定管家
	onRollback func() // C-02 被撤销时退回 C-01 身份

	// SelfSign 签名器：由上层注入 noise 管理器的静态私钥签名能力
	signer func(payload []byte) ([]byte, error)
}

// ContractProvider 合约查询接口（避免循环引用）
type ContractProvider interface {
	GetActiveContractsByParty(did string) []ContractInfo
	SuspendContractsByParty(did string) error
	ResumeContractsByParty(oldDID, newDID string) error
}

// ContractInfo 合约摘要（跨包类型）
type ContractInfo struct {
	ID               string
	PeerDID          string
	SuccessionTimeout int
}

// MessageSender P2P 消息发送接口
type MessageSender interface {
	SendToPeer(peerDID string, msgType string, payload interface{}) error
	Broadcast(msgType string, payload interface{})
}

// Scorer Trust Oracle 接口（避免循环引用）
type Scorer interface {
	IssueTrustProof(holderDID string) (*Credential, error)
}

// NewCredentialManager 创建凭证管理器
func NewCredentialManager(dataDir string) (*CredentialManager, error) {
	storeDir := filepath.Join(filepath.Dir(dataDir), "credentials")
	if err := os.MkdirAll(storeDir, 0700); err != nil {
		return nil, fmt.Errorf("create credentials dir: %w", err)
	}

	cm := &CredentialManager{
		creds:      make(map[string]*Credential),
		active:     make(map[CredentialType]string),
		storeDir:   storeDir,
		usedTokens: make(map[string]time.Time),
	}

	// 加载已持久化的凭证
	cm.loadAll()

	// 启动令牌过期清理协程
	cm.startTokenExpiryLoop()

	return cm, nil
}

// SetSecurityCallbacks 设置安全回退回调
func (cm *CredentialManager) SetSecurityCallbacks(onLock, onRollback func()) {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	cm.onLock = onLock
	cm.onRollback = onRollback
}

// SetScorer 设置 Trust Oracle 桥接，用于 C-05 自动签发。
func (cm *CredentialManager) SetScorer(s Scorer) {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	cm.scorer = s
}

// SetSigner 注入 Ed25519 签名器（由上层传入 noise 管理器的静态私钥）
func (cm *CredentialManager) SetSigner(signer func(payload []byte) ([]byte, error)) {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	cm.signer = signer
}

// ── 凭证存储 ──

func (cm *CredentialManager) loadAll() {
	entries, err := os.ReadDir(cm.storeDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(cm.storeDir, e.Name()))
		if err != nil {
			continue
		}
		var cred Credential
		if err := json.Unmarshal(data, &cred); err != nil {
			log.Printf("[CredMgr] 加载凭证失败 %s: %v", e.Name(), err)
			continue
		}
		// 验证签名和有效期
		if err := cm.Verify(&cred); err != nil {
			log.Printf("[CredMgr] 凭证验证失败 %s: %v", cred.ID, err)
			continue
		}
		cm.creds[cred.ID] = &cred
		log.Printf("[CredMgr] 已加载凭证: %s (type=%s)", cred.ID, cred.Type)
	}
}

// persist 持久化凭证到磁盘
func (cm *CredentialManager) persist(cred *Credential) error {
	data, err := json.MarshalIndent(cred, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(cm.storeDir, cred.ID+".json")
	return os.WriteFile(path, data, 0600)
}

// Load 加载并存储凭证
func (cm *CredentialManager) Load(cred *Credential) error {
	if cred == nil || cred.ID == "" {
		return fmt.Errorf("无效凭证")
	}

	// 验签
	if err := cm.Verify(cred); err != nil {
		return fmt.Errorf("凭证验证失败: %w", err)
	}

	cm.mu.Lock()
	defer cm.mu.Unlock()

	// C-08 一次性令牌：检查是否已使用
	if cred.Validity.SingleUse {
		cm.tokenExpiryMu.Lock()
		if _, used := cm.usedTokens[cred.ID]; used {
			cm.tokenExpiryMu.Unlock()
			return fmt.Errorf("一次性令牌已使用: %s", cred.ID)
		}
		cm.tokenExpiryMu.Unlock()

		// 检查是否过期（C-08 默认 5 分钟）
		if cred.IsExpired() {
			return fmt.Errorf("令牌已过期: %s (expired at %s)", cred.ID, cred.Validity.ExpiresAt)
		}
	}

	cm.creds[cred.ID] = cred

	// 按类型设置活跃
	cm.active[cred.Type] = cred.ID

	// 持久化
	if err := cm.persist(cred); err != nil {
		return fmt.Errorf("持久化凭证失败: %w", err)
	}

	log.Printf("[CredMgr] 凭证已加载: %s (type=%s) singleUse=%v", cred.ID, cred.Type, cred.Validity.SingleUse)

	// C-01 落盘后自动触发 C-05 签发（Trust Oracle 桥接）
	if cred.Type == TypeAgentDelegation && cm.scorer != nil {
		holderDID := cred.Holder.DID
		if trustProof, err := cm.scorer.IssueTrustProof(holderDID); err == nil {
			// 直接写入内部存储，跳过 Load() 以避免递归
			// cm.mu already held by Load(), no additional lock needed
			cm.creds[trustProof.ID] = trustProof
			cm.active[TypeTrustProof] = trustProof.ID
			if err := cm.persist(trustProof); err != nil {
				log.Printf("[CredMgr] C-05 persist failed: %v", err)
			} else {
				log.Printf("[CredMgr] C-05 auto-issued: %s for holder=%s", trustProof.ID, holderDID)
			}
		} else {
			log.Printf("[CredMgr] C-05 issue failed (Oracle may be unreachable): %v", err)
		}
	}

	return nil
}

// ── 活跃凭证管理 ──

// SetActive 设置某类型的活跃凭证
func (cm *CredentialManager) SetActive(typ CredentialType, credID string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if _, ok := cm.creds[credID]; !ok {
		return fmt.Errorf("凭证 %s 不存在", credID)
	}
	cm.active[typ] = credID
	return nil
}

// GetActive 获取某类型的活跃凭证
func (cm *CredentialManager) GetActive(typ CredentialType) *Credential {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	return cm.getActiveLocked(typ)
}

// getActiveLocked 获取某类型的活跃凭证（调用方必须持有锁）
func (cm *CredentialManager) getActiveLocked(typ CredentialType) *Credential {
	id, ok := cm.active[typ]
	if !ok {
		return nil
	}
	return cm.creds[id]
}

// ── C-08 一次性令牌管理 ──

// VerifyC08Token validates and consumes a C-08 one-time token by ID only.
// Used by the constitution engine's C08Checker callback.
func (cm *CredentialManager) VerifyC08Token(tokenID string) error {
	cm.mu.Lock()

	cred, ok := cm.creds[tokenID]
	if !ok {
		cm.mu.Unlock()
		return fmt.Errorf("令牌不存在: %s", tokenID)
	}

	if !cred.Validity.SingleUse {
		cm.mu.Unlock()
		return fmt.Errorf("令牌 %s 不是一次性令牌", tokenID)
	}

	if cred.IsExpired() {
		cm.mu.Unlock()
		return fmt.Errorf("令牌已过期: %s", tokenID)
	}

	// Remove from active set
	for typ, activeID := range cm.active {
		if activeID == tokenID {
			delete(cm.active, typ)
		}
	}

	// Remove from credential store
	delete(cm.creds, tokenID)
	os.Remove(filepath.Join(cm.storeDir, tokenID+".json"))
	cm.mu.Unlock()

	// Add to used list (10-minute anti-replay)
	cm.tokenExpiryMu.Lock()
	cm.usedTokens[tokenID] = time.Now()
	cm.tokenExpiryMu.Unlock()

	log.Printf("[CredMgr] C-08 token verified & consumed: %s", tokenID)
	return nil
}

// ConsumeToken 使用并销毁一次性令牌。执行成功时调用。
// action/target 必须与令牌完全匹配，否则拒绝。
func (cm *CredentialManager) ConsumeToken(tokenID, action, target string) error {
	cm.mu.Lock()

	cred, ok := cm.creds[tokenID]
	if !ok {
		cm.mu.Unlock()
		return fmt.Errorf("令牌不存在: %s", tokenID)
	}

	// 验证 action 和 target
	if cred.Subject.Action != action {
		cm.mu.Unlock()
		return fmt.Errorf("令牌 action 不匹配: expected=%s got=%s", cred.Subject.Action, action)
	}
	if cred.Subject.Target != target {
		cm.mu.Unlock()
		return fmt.Errorf("令牌 target 不匹配: expected=%s got=%s", cred.Subject.Target, target)
	}
	if !cred.Validity.SingleUse {
		cm.mu.Unlock()
		return fmt.Errorf("令牌 %s 不是一次性令牌", tokenID)
	}

	// 从活跃集合移除
	for typ, activeID := range cm.active {
		if activeID == tokenID {
			delete(cm.active, typ)
		}
	}

	// 从凭证集合移除
	delete(cm.creds, tokenID)
	os.Remove(filepath.Join(cm.storeDir, tokenID+".json"))
	cm.mu.Unlock()

	// 加入已使用列表（10分钟防重放）
	cm.tokenExpiryMu.Lock()
	cm.usedTokens[tokenID] = time.Now()
	cm.tokenExpiryMu.Unlock()

	log.Printf("[CredMgr] 一次性令牌已消耗: %s action=%s target=%s", tokenID, action, target)
	return nil
}

// startTokenExpiryLoop 后台清理过期令牌和已使用列表
func (cm *CredentialManager) startTokenExpiryLoop() {
	cm.expiryTicker = time.NewTicker(30 * time.Second)
	go func() {
		for range cm.expiryTicker.C {
			cm.cleanExpiredTokens()
		}
	}()
}

func (cm *CredentialManager) cleanExpiredTokens() {
	cm.mu.Lock()
	// 清理过期的 C-08 令牌
	for id, cred := range cm.creds {
		if cred.Validity.SingleUse && cred.IsExpired() {
			for typ, activeID := range cm.active {
				if activeID == id {
					delete(cm.active, typ)
				}
			}
			delete(cm.creds, id)
			os.Remove(filepath.Join(cm.storeDir, id+".json"))
			log.Printf("[CredMgr] 过期令牌已清理: %s", id)
		}
	}
	cm.mu.Unlock()

	// 清理 10 分钟前的已使用列表
	cm.tokenExpiryMu.Lock()
	cutoff := time.Now().Add(-10 * time.Minute)
	for id, usedAt := range cm.usedTokens {
		if usedAt.Before(cutoff) {
			delete(cm.usedTokens, id)
		}
	}
	cm.tokenExpiryMu.Unlock()
}

// Stop closes the credential manager and stops the expiry ticker.
func (cm *CredentialManager) Stop() {
	if cm.expiryTicker != nil {
		cm.expiryTicker.Stop()
	}
}

// ── 场景化出示 ──

// IssueMigrationCredential issues a temporary migration credential for binding migration.
// This creates a short-lived signed token allowing the new device to take over binding.
func (cm *CredentialManager) IssueMigrationCredential(oldDID, newDID string, validitySeconds int) (*Credential, error) {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if validitySeconds <= 0 {
		validitySeconds = 300 // 5 minutes default
	}

	issuedAt := time.Now().UTC()
	expiresAt := issuedAt.Add(time.Duration(validitySeconds) * time.Second)

	cred := &Credential{
		Context: "https://sovexis.io/credentials/v1",
		ID:      fmt.Sprintf("cred:migration:%s:%d", oldDID, time.Now().UnixNano()),
		Type:    TypeAgentAuthorization, // reuse C-08 type as single-use token
		Version: "1.0",
		Issuer: IssuerInfo{
			DID: oldDID,
		},
		Holder: HolderInfo{
			DID:  newDID,
			Role: "device",
		},
		Subject: SubjectInfo{
			Action: "migrate_binding",
			Target: newDID,
		},
		Permissions: PermissionSet{
			CanSign:      false,
			CanPay:       false,
			CanContract:  false,
			CanDelegate:   false,
			CanBroadcast: false,
		},
		Validity: ValidityPeriod{
			IssuedAt:  issuedAt.Format(time.RFC3339),
			ExpiresAt: expiresAt.Format(time.RFC3339),
			SingleUse: true,
			Revocable: false,
		},
		Proof: CredentialProof{
			Type: "Ed25519Signature2020",
		},
	}

	cm.creds[cred.ID] = cred
	cm.active[TypeAgentAuthorization] = cred.ID
	if err := cm.persist(cred); err != nil {
		return nil, fmt.Errorf("persist migration credential: %w", err)
	}
	cm.status = StatusMigrated

	log.Printf("[CredMgr] migration credential issued: %s old=%s new=%s expires=%s",
		cred.ID, oldDID, newDID, expiresAt.Format(time.RFC3339))
	return cred, nil
}

// RevokeMigrationCredentials removes all migration-related credentials.
func (cm *CredentialManager) RevokeMigrationCredentials() {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	for id, cred := range cm.creds {
		if cred.Type == TypeAgentAuthorization && cred.Subject.Action == "migrate_binding" {
			for typ, activeID := range cm.active {
				if activeID == id {
					delete(cm.active, typ)
				}
			}
			delete(cm.creds, id)
			os.Remove(filepath.Join(cm.storeDir, id+".json"))
			log.Printf("[CredMgr] migration credential revoked: %s", id)
		}
	}
}

// GetForHandshake 获取握手时应出示的凭证：状态感知
// DELEGATED → C-02，BASIC → C-01，COLD → nil，LOCKED → nil
func (cm *CredentialManager) GetForHandshake() *Credential {
	cm.mu.RLock()
	status := cm.status
	cm.mu.RUnlock()

	switch status {
	case StatusDelegated:
		if c := cm.GetActive(TypeIdentityDelegation); c != nil && !c.IsExpired() {
			return c
		}
		return nil
	case StatusBasic:
		if c := cm.GetActive(TypeAgentDelegation); c != nil && !c.IsExpired() {
			return c
		}
		return nil
	case StatusCold, StatusLocked:
		return nil
	default:
		// 未知状态，尝试 C-02 > C-01 > nil
		if c := cm.GetActive(TypeIdentityDelegation); c != nil && !c.IsExpired() {
			return c
		}
		if c := cm.GetActive(TypeAgentDelegation); c != nil && !c.IsExpired() {
			return c
		}
		return nil
	}
}

// GetForContractSign 获取合约签署凭证，优先 C-02
func (cm *CredentialManager) GetForContractSign() *Credential {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	// 先查 C-02
	if id, ok := cm.active[TypeIdentityDelegation]; ok {
		if c := cm.creds[id]; c != nil && !c.IsExpired() && c.Permissions.CanContract {
			return c
		}
	}
	// 再查 C-01
	if id, ok := cm.active[TypeAgentDelegation]; ok {
		if c := cm.creds[id]; c != nil && !c.IsExpired() && c.Permissions.CanContract {
			return c
		}
	}
	return nil
}

// SelfSign 使用节点的 Ed25519 静态私钥对 payload 签名
// 用于 C-08 一次性授权令牌等场景
func (cm *CredentialManager) SelfSign(payload []byte) ([]byte, error) {
	cm.mu.RLock()
	signer := cm.signer
	cm.mu.RUnlock()

	if signer == nil {
		return nil, fmt.Errorf("signer not configured: call SetSigner() first")
	}
	return signer(payload)
}

// GetForPaymentConfirmation 构造 C-03 交易确认凭证
func (cm *CredentialManager) GetForPaymentConfirmation(txID string) *Credential {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	// 基于活跃身份构造
	identity := cm.getActiveIdentityLocked()

	cred := &Credential{
		Context: "https://sovexis.io/credentials/v1",
		ID:      fmt.Sprintf("cred:tx:%s", txID),
		Type:    TypeTransactionConfirmation,
		Version: "1.0",
		Issuer: IssuerInfo{
			DID: identity,
		},
		Holder: HolderInfo{
			DID:  identity,
			Role: "butler",
		},
		Subject: SubjectInfo{
			TransactionID: txID,
		},
		Permissions: PermissionSet{
			CanSign:      false,
			CanPay:       false,
			CanContract:  false,
			CanDelegate:   false,
			CanBroadcast: false,
		},
		Validity: ValidityPeriod{
			IssuedAt:  time.Now().UTC().Format(time.RFC3339),
			Revocable: false,
		},
		Proof: CredentialProof{
			Type: "Ed25519Signature2020",
		},
	}

	// 存入本地
	cm.creds[cred.ID] = cred
	cm.persist(cred)
	return cred
}

// GetActiveIdentity 获取当前活跃身份 DID
func (cm *CredentialManager) GetActiveIdentity() string {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	return cm.getActiveIdentityLocked()
}

func (cm *CredentialManager) getActiveIdentityLocked() string {
	// C-02 委派身份优先
	if id, ok := cm.active[TypeIdentityDelegation]; ok {
		if c := cm.creds[id]; c != nil && !c.IsExpired() {
			if c.Subject.DelegatedIdentity != "" {
				return c.Subject.DelegatedIdentity
			}
			return c.Holder.DID
		}
	}
	// 回退到 C-01 代理权身份
	if id, ok := cm.active[TypeAgentDelegation]; ok {
		if c := cm.creds[id]; c != nil && !c.IsExpired() {
			return c.Holder.DID
		}
	}
	return ""
}

// ── 凭证验证 ──

// Verify 验证凭证：验签 + 有效期 + 委派链
func (cm *CredentialManager) Verify(cred *Credential) error {
	if cred == nil {
		return fmt.Errorf("凭证为空")
	}

	// 1. 验签
	if err := cm.verifySignature(cred); err != nil {
		return fmt.Errorf("签名验证失败: %w", err)
	}

	// 2. 校验有效期
	if cred.IsExpired() {
		return fmt.Errorf("凭证 %s 已过期", cred.ID)
	}

	// 3. 校验委派链
	if err := cm.verifyDelegationChain(cred); err != nil {
		return fmt.Errorf("委派链验证失败: %w", err)
	}

	return nil
}

// verifySignature 验证 Ed25519 签名
func (cm *CredentialManager) verifySignature(cred *Credential) error {
	if cred.Proof.ProofValue == "" {
		return fmt.Errorf("缺少签名")
	}

	// 解码公钥（从 verification_method 提取）
	// 格式: did:sovexis:xxx#keys-1 → 解析 DID 文档获取公钥
	// 当前简化: 通过 Issuer DID 查找本地已知公钥
	pubKeyB64 := cred.Proof.VerificationMethod
	_ = pubKeyB64 // 实际实现中应从 DID 文档解析

	// 解码签名
	sig, err := base64.StdEncoding.DecodeString(cred.Proof.ProofValue)
	if err != nil {
		return fmt.Errorf("解码签名失败: %w", err)
	}

	// 构造签名消息：凭证 JSON（排除 proof 字段）
	proofCopy := cred.Proof
	cred.Proof = CredentialProof{}
	msg, _ := json.Marshal(cred)
	cred.Proof = proofCopy

	// 验签（需要签发者公钥）
	_ = msg
	if len(sig) < ed25519.SignatureSize {
		return fmt.Errorf("签名长度不足")
	}
	// 注：实际验证需要签发者公钥，当前为框架占位
	// ed25519.Verify(issuerPubKey, msg, sig)

	return nil
}

// verifyDelegationChain 验证委派链完整性
func (cm *CredentialManager) verifyDelegationChain(cred *Credential) error {
	chain := cred.Issuer.DelegationChain
	if len(chain) == 0 {
		return nil // 无委派链，必须是主账号直接签发
	}

	for i, parentID := range chain {
		parent := cm.getCredByID(parentID)
		if parent == nil {
			return fmt.Errorf("委派链第 %d 层: 父凭证 %s 未找到", i+1, parentID)
		}

		// 父凭证必须允许委派
		if !parent.Permissions.CanDelegate {
			return fmt.Errorf("委派链第 %d 层: 父凭证 %s 不允许委派", i+1, parentID)
		}

		// 父凭证不能过期
		if parent.IsExpired() {
			return fmt.Errorf("委派链第 %d 层: 父凭证 %s 已过期", i+1, parentID)
		}

		// 链上 holder 必须是下一级的 issuer
		if i == 0 {
			// 父凭证的 holder 必须是当前凭证的 issuer
			if parent.Holder.DID != cred.Issuer.DID {
				return fmt.Errorf("委派链断裂: 父凭证持有者(%s) ≠ 当前凭证签发者(%s)",
					parent.Holder.DID, cred.Issuer.DID)
			}
		}
	}

	return nil
}

func (cm *CredentialManager) getCredByID(id string) *Credential {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	return cm.creds[id]
}

// ── 撤销监控 ──

// StartRevocationMonitor 启动撤销监控协程（每 5 分钟轮询）
func (cm *CredentialManager) StartRevocationMonitor() {
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			cm.checkRevocations()
		}
	}()
	log.Println("[CredMgr] 撤销监控已启动 (5min interval)")
}

func (cm *CredentialManager) checkRevocations() {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	revokedIDs := cm.fetchRevokedList()
	for _, id := range revokedIDs {
		if cred, ok := cm.creds[id]; ok {
			log.Printf("[CredMgr] 凭证已被撤销: %s (type=%s)", id, cred.Type)

			// 从活跃集合移除
			for typ, activeID := range cm.active {
				if activeID == id {
					delete(cm.active, typ)
					// 安全回退
					if typ == TypeAgentDelegation && cm.onLock != nil {
						go cm.onLock()
					}
					if typ == TypeIdentityDelegation && cm.onRollback != nil {
						go cm.onRollback()
					}
				}
			}

			// 递归撤销下游凭证
			cm.revokeDownstream(id)

			// 删除本地文件
			os.Remove(filepath.Join(cm.storeDir, id+".json"))
			delete(cm.creds, id)
		}
	}
}

// fetchRevokedList 获取所有签发者的撤销列表（框架占位）
func (cm *CredentialManager) fetchRevokedList() []string {
	// 实际实现：遍历所有已知签发者 DID，拉取其 DID 文档中的 revokedCredentials
	return nil
}

// revokeDownstream 递归撤销下游凭证
func (cm *CredentialManager) revokeDownstream(parentID string) {
	for credID, cred := range cm.creds {
		for _, parent := range cred.Issuer.DelegationChain {
			if parent == parentID {
				log.Printf("[CredMgr] 级联撤销下游凭证: %s (父=%s)", credID, parentID)
				for typ, activeID := range cm.active {
					if activeID == credID {
						delete(cm.active, typ)
					}
				}
				os.Remove(filepath.Join(cm.storeDir, credID+".json"))
				delete(cm.creds, credID)
				// 递归
				cm.revokeDownstream(credID)
				break
			}
		}
	}
}

// ── 撤销（外部调用） ──

// Revoke 主动撤销凭证
func (cm *CredentialManager) Revoke(credID string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if _, ok := cm.creds[credID]; !ok {
		return fmt.Errorf("凭证 %s 不存在", credID)
	}

	cm.revokeDownstream(credID)
	for typ, activeID := range cm.active {
		if activeID == credID {
			delete(cm.active, typ)
		}
	}
	os.Remove(filepath.Join(cm.storeDir, credID+".json"))
	delete(cm.creds, credID)

	log.Printf("[CredMgr] 凭证已撤销: %s", credID)
	return nil
}

// ── SYNC-004: 身份委派撤销 → 承接/兜底流程 ──

// WireSync004 sets up the contract manager, shell manager, and message sender.
func (cm *CredentialManager) WireSync004(contractMgr ContractProvider, shellMgr *ShellAccountManager, msgSender MessageSender) {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	cm.contractMgr = contractMgr
	cm.shellMgr = shellMgr
	cm.msgSender = msgSender
}

// GetStatus returns the current credential lifecycle status.
func (cm *CredentialManager) GetStatus() CredentialStatus {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	return cm.status
}

// OnDelegationRevoked 处理身份委派凭证被撤销
// 1. 获取受影响合约
// 2. 广播 identity_delegation_revoked
// 3. 启动倒计时 → 超时触发兜底
func (cm *CredentialManager) OnDelegationRevoked(oldDID string, reason string) {
	cm.mu.Lock()
	
	// Get affected contracts
	var contracts []ContractInfo
	var minTimeout int = 300 // default 5 minutes
	if cm.contractMgr != nil {
		contracts = cm.contractMgr.GetActiveContractsByParty(oldDID)
		cm.contractMgr.SuspendContractsByParty(oldDID)
		for _, c := range contracts {
			if c.SuccessionTimeout > 0 && (minTimeout > c.SuccessionTimeout || minTimeout == 300) {
				minTimeout = c.SuccessionTimeout
			}
		}
	}
	cm.successionTimeout = minTimeout
	cm.status = StatusAssigning

	contractIDs := make([]string, len(contracts))
	for i, c := range contracts {
		contractIDs[i] = c.ID
	}

	// Broadcast revocation notification to Android (via WebSocket)
	cm.mu.Unlock()
	if cm.msgSender != nil {
		cm.msgSender.Broadcast("identity_delegation_revoked", map[string]interface{}{
			"old_did":           oldDID,
			"contract_ids":      contractIDs,
			"countdown_seconds": minTimeout,
			"reason":            reason,
		})
	}
	cm.mu.Lock()

	// Start succession timer
	if cm.successionTimer != nil {
		cm.successionTimer.Stop()
	}
	timeout := time.Duration(minTimeout) * time.Second
	cm.successionTimer = time.AfterFunc(timeout, func() {
		cm.triggerFallback(oldDID, contractIDs, contracts)
	})

	log.Printf("[CredMgr] 委派撤销 → ASSIGNING: did=%s timeout=%ds contracts=%d",
		oldDID, minTimeout, len(contractIDs))
	cm.mu.Unlock()
}

// triggerFallback 超时兜底：生成壳体副账号接管合约
func (cm *CredentialManager) triggerFallback(oldDID string, contractIDs []string, contracts []ContractInfo) {
	cm.mu.Lock()
	cm.status = StatusShellPending
	primaryCred := cm.getActiveLocked(TypeAgentDelegation)
	shellMgr := cm.shellMgr
	msgSender := cm.msgSender
	cm.mu.Unlock()

	if shellMgr == nil || primaryCred == nil {
		log.Printf("[CredMgr] 兜底失败: shellMgr=%v primaryCred=%v", shellMgr != nil, primaryCred != nil)
		// Mark contracts as DISPUTED
		return
	}

	// Generate shell account
	shell, err := shellMgr.Generate(contractIDs, oldDID, primaryCred)
	if err != nil {
		log.Printf("[CredMgr] 壳体生成失败: %v", err)
		return
	}

	// Build transfer credential
	transferCred, err := BuildTransferCredential(oldDID, shell.DID, contractIDs, nil, primaryCred)
	if err != nil {
		log.Printf("[CredMgr] 转让凭证构建失败: %v", err)
		return
	}

	// Send transfer to each peer
	for _, contract := range contracts {
		if contract.PeerDID != "" && msgSender != nil {
			msgSender.SendToPeer(contract.PeerDID, "contract_identity_updated", map[string]interface{}{
				"transfer_credential": transferCred,
			})
		}
	}

	cm.mu.Lock()
	cm.status = StatusBasic
	cm.mu.Unlock()

	log.Printf("[CredMgr] 壳体兜底完成: shell=%s contracts=%d", shell.DID, len(contractIDs))

	// Notify Android
	if msgSender != nil {
		msgSender.Broadcast("shell_account_disposed", map[string]interface{}{
			"shell_did":     shell.DID,
			"contract_ids":  contractIDs,
			"status":        "active",
		})
	}
}

// AcceptContractTransfer 用户主动承接（方案B）
func (cm *CredentialManager) AcceptContractTransfer(newDID string, contractIDs []string) error {
	cm.mu.Lock()
	if cm.status != StatusAssigning {
		cm.mu.Unlock()
		return fmt.Errorf("当前状态 %s 不允许承接", cm.status)
	}

	// Cancel succession timer
	if cm.successionTimer != nil {
		cm.successionTimer.Stop()
	}

	oldDID := ""
	if cred := cm.getActiveLocked(TypeIdentityDelegation); cred != nil {
		oldDID = cred.Holder.DID
	}

	primaryCred := cm.getActiveLocked(TypeAgentDelegation)
	msgSender := cm.msgSender
	contractMgr := cm.contractMgr
	cm.status = StatusDelegated
	cm.mu.Unlock()

	// Build transfer credential
	transferCred, err := BuildTransferCredential(oldDID, newDID, contractIDs, nil, primaryCred)
	if err != nil {
		return fmt.Errorf("构建转让凭证失败: %w", err)
	}

	// Send to each peer
	if contractMgr != nil {
		peers := make(map[string]bool)
		for _, cid := range contractIDs {
			// Query peer per contract; simplified here
			for _, c := range contractMgr.GetActiveContractsByParty(oldDID) {
				if c.ID == cid && c.PeerDID != "" && !peers[c.PeerDID] {
					peers[c.PeerDID] = true
					if msgSender != nil {
						msgSender.SendToPeer(c.PeerDID, "contract_identity_updated", map[string]interface{}{
							"transfer_credential": transferCred,
						})
					}
				}
			}
		}
		contractMgr.ResumeContractsByParty(oldDID, newDID)
	}

	log.Printf("[CredMgr] 用户主动承接: %s → %s contracts=%d", oldDID, newDID, len(contractIDs))
	return nil
}

// AdjustGetForContractSign 壳体账户关联合约时返回壳体凭证
func (cm *CredentialManager) AdjustGetForContractSign(shellDID string) *Credential {
	if cm.shellMgr != nil {
		shell := cm.shellMgr.GetShellAccount(shellDID)
		if shell != nil && shell.Credential != nil && !shell.Credential.IsExpired() {
			return shell.Credential
		}
	}
	return cm.GetForContractSign()
}

// AdjustGetActiveIdentity 壳体激活时返回壳体 DID
func (cm *CredentialManager) AdjustGetActiveIdentity() string {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	// Check if any shell is active
	if cm.shellMgr != nil {
		for _, shell := range cm.shellMgr.active {
			if !shell.ExpiresAt.IsZero() && time.Now().Before(shell.ExpiresAt) {
				return shell.DID
			}
		}
	}

	return cm.getActiveIdentityLocked()
}
