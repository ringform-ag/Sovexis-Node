package p2p

import "github.com/sovexis/node/internal/butler/credential"

// ── P2P 消息类型扩展 (SYNC-004) ──

// ContractIdentityUpdate 合约身份变更通知（Node ↔ Peer）
type ContractIdentityUpdate struct {
	OldDID             string                      `json:"old_did"`
	NewDID             string                      `json:"new_did"`
	ContractIDs        []string                    `json:"contract_ids"`
	TransferCredential *credential.Credential      `json:"transfer_credential"`
	ZKPProof           []byte                      `json:"zkp_proof,omitempty"`
}

// IdentityDelegationRevoked 身份委派失效通知（Node → Android）
type IdentityDelegationRevoked struct {
	OldDID           string   `json:"old_did"`
	ContractIDs      []string `json:"contract_ids"`
	SuccessionTimeout int     `json:"succession_timeout"` // 秒
	Reason           string   `json:"reason"`
}

// ── Phase 2: Service Provider Economy ──

// ServiceBid 报价消息（Node ↔ Peer）
type ServiceBid struct {
	RequestID        string  `json:"request_id"`
	ServiceDID       string  `json:"service_did"`
	ServiceType      string  `json:"service_type"`
	Price            float64 `json:"price"`
	PriceUnit        string  `json:"price_unit"`
	AvailableCapacity float64 `json:"available_capacity"`
	SLAUptime        float64 `json:"sla_uptime"`
	CredentialHash   string  `json:"credential_hash"`
	ExpiresAt        string  `json:"expires_at"`
}

// SLABreachEvidenceMsg SLA 违约证据（Node → Oracle/Peer）
type SLABreachEvidenceMsg struct {
	ServiceDID       string  `json:"service_did"`
	PromisedSLA      float64 `json:"promised_sla"`
	ActualUptime     float64 `json:"actual_uptime"`
	PeriodStart      int64   `json:"period_start"`
	PeriodEnd        int64   `json:"period_end"`
	PerfLogHashChain []byte  `json:"perf_log_hash_chain"`
	ContractID       string  `json:"contract_id,omitempty"`
	PenaltyAmount    float64 `json:"penalty_amount"`
	Signature        []byte  `json:"signature"`
	SignedAt         int64   `json:"signed_at"`
}

// RevenueSettledMsg 收益结算广播（Node → Network）
type RevenueSettledMsg struct {
	Credential  *credential.Credential `json:"credential"`   // C-10
	ContractID  string                 `json:"contract_id"`
	ServiceType string                 `json:"service_type"`
	Amount      float64                `json:"amount"`
	PayerDID    string                 `json:"payer_did"`
	PayeeDID    string                 `json:"payee_did"`
	PeriodStart int64                  `json:"period_start"`
	PeriodEnd   int64                  `json:"period_end"`
	TTL         int                    `json:"ttl"`
}

// ForceDowngradeMsg 强制降级指令（Oracle → Node）
type ForceDowngradeMsg struct {
	ServiceDID string `json:"service_did"`
	Reason     string `json:"reason"`
	BreachCount int   `json:"breach_count"`
}
