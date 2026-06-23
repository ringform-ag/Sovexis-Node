// Package credential 实现 Sovexis 统一数字凭证系统。
//
// 凭证是 Sovexis 网络中所有主权授权的基础——安卓端签发、
// Node 端持有并出示，P2P 通信中携带。
package credential

import "time"

// CredentialType 凭证类型枚举
type CredentialType string

const (
	TypeAgentDelegation           CredentialType = "C-01" // 代理权凭证
	TypeIdentityDelegation        CredentialType = "C-02" // 身份委派凭证
	TypeTransactionConfirmation   CredentialType = "C-03" // 交易确认凭证
	TypeStorageContract           CredentialType = "C-04" // 存储合约凭证
	TypeTrustProof                CredentialType = "C-05" // 信用证明凭证
	TypeTSSShare                  CredentialType = "C-06" // TSS 签名份额凭证
	TypeTaskAuthorization         CredentialType = "C-07" // Agent 任务授权凭证
	TypeAgentAuthorization        CredentialType = "C-08" // 一次性行为令牌（Phase 3 重构）
	TypeServiceProviderCredential CredentialType = "C-09" // 服务商资质凭证
	TypeRevenueSettlement          CredentialType = "C-10" // 收益结算凭证
	TypeGuarantorAuthorization     CredentialType = "C-11" // 担保人授权凭证 (Phase 3)
)

// Credential 统一凭证结构（JSON-LD 兼容）
type Credential struct {
	Context     string         `json:"@context"`
	ID          string         `json:"id"`
	Type        CredentialType `json:"type"`
	Version     string         `json:"version"`

	Issuer      IssuerInfo     `json:"issuer"`
	Holder      HolderInfo     `json:"holder"`
	Subject     SubjectInfo    `json:"subject"`
	Permissions PermissionSet  `json:"permissions"`
	Validity    ValidityPeriod `json:"validity"`
	Proof       CredentialProof `json:"proof"`

	// 内存辅助字段（不序列化）
	parentCreds []*Credential `json:"-"` // 委派链中已解析的父凭证
}

// IssuerInfo 签发者信息
type IssuerInfo struct {
	DID             string   `json:"did"`
	DelegationChain []string `json:"delegation_chain"` // 父凭证 ID 列表
}

// HolderInfo 持有者信息
type HolderInfo struct {
	DID  string `json:"did"`
	Role string `json:"role"` // butler / user / node
}

// SubjectInfo 凭证主体（按凭证类型不同包含不同字段）
type SubjectInfo struct {
	DelegatedIdentity string   `json:"delegated_identity,omitempty"` // C-02 身份委派
	TransactionID     string   `json:"transaction_id,omitempty"`      // C-03 交易确认
	TaskID            string   `json:"task_id,omitempty"`             // C-07 任务授权
	AllowedTools      []string `json:"allowed_tools,omitempty"`       // C-07 允许的工具列表
	MaxSteps          int      `json:"max_steps,omitempty"`           // C-07 最大步数
	ContractID        string   `json:"contract_id,omitempty"`         // C-04 合约 ID
	TrustScore        int      `json:"trust_score,omitempty"`         // C-05 信用评分
	Services          []ServiceDeclaration `json:"services,omitempty"` // C-09 服务声明
	Regions           []string            `json:"regions,omitempty"`   // C-09 地理区域
	TotalStake        float64             `json:"total_stake,omitempty"` // C-09 总质押
	OracleEndorsement []byte              `json:"oracle_endorsement,omitempty"` // C-09 Trust Oracle 背书
	// C-08 一次性行为令牌字段
	Action     string                 `json:"action,omitempty"`     // sign_contract | confirm_payment | transfer_contract | submit_proof | recover_shards
	Target     string                 `json:"target,omitempty"`     // 合约ID / 交易ID / 对方DID / 数据ID
	Parameters map[string]interface{} `json:"parameters,omitempty"` // amount_limit, contract_id, etc.
}

// ServiceDeclaration C-09 单条服务声明
type ServiceDeclaration struct {
	ServiceType    string  `json:"service_type"`    // storage / relay / compute
	Capacity       float64 `json:"capacity"`         // TB / Mbps / TFLOPS
	SLAUptime      float64 `json:"sla_uptime"`       // 0.999
	SLAResponseMs  int     `json:"sla_response_ms"`  // 毫秒
	UnitPrice      string  `json:"unit_price"`       // "议价" 或价格区间
	StakeLocked    float64 `json:"stake_locked"`     // 该项服务单独质押
}

// PermissionSet 权限集合
type PermissionSet struct {
	CanSign       bool `json:"can_sign"`
	CanPay        bool `json:"can_pay"`
	CanContract   bool `json:"can_contract"`
	CanDelegate    bool `json:"can_delegate"`
	CanBroadcast  bool `json:"can_broadcast"`
	CanBid        bool `json:"can_bid"`        // C-09: 主动出价
	CanAdvertise  bool `json:"can_advertise"`  // C-09: DHT 发布
}

// ValidityPeriod 凭证有效期
type ValidityPeriod struct {
	IssuedAt  string `json:"issued_at"`
	ExpiresAt string `json:"expires_at,omitempty"` // 空 = 永久有效
	Revocable bool   `json:"revocable"`
	SingleUse bool   `json:"single_use,omitempty"` // C-08: 一次性使用
}

// CredentialProof Ed25519 签名证明
type CredentialProof struct {
	Type               string `json:"type"`
	Created            string `json:"created"`
	VerificationMethod string `json:"verification_method"`
	ProofValue         string `json:"proof_value"` // base58
}

// IsExpired 检查凭证是否过期
func (c *Credential) IsExpired() bool {
	if c.Validity.ExpiresAt == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339, c.Validity.ExpiresAt)
	if err != nil {
		return false
	}
	return time.Now().After(t)
}
