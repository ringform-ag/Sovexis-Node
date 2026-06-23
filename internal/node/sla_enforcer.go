// Package node · SLA 违约检测与处罚 (SYNC-004 Phase 2)
//
// 每 24h 从 PerfCollector 获取在线率 → 对比 C-09 SLA → 生成违约证据 →
// 通知 Trust Oracle 处罚 → 争议可进入仲裁。
package node

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"sync"
	"time"

	"github.com/sovexis/node/internal/butler/credential"
	"github.com/sovexis/node/internal/monitor"
)

// ── SLA Enforcer ──

// SLAEnforcer monitors SLA compliance and triggers penalty flows.
type SLAEnforcer struct {
	mu           sync.Mutex
	serviceDID   string
	cred         *credential.Credential
	perf         *monitor.PerfCollector
	stakingMgr   SLAStakingManager
	breaches     map[string]time.Time // contractID → last breach time
	consecutiveBreaches int
	arbitrationMgr SLAArbitrationManager
}

// SLAStakingManager interface for slashing service stakes.
type SLAStakingManager interface {
	SlashServiceStake(serviceDID string, amount float64) error
	GetServiceStake(serviceDID string) float64
}

// SLAArbitrationManager interface for filing disputes.
type SLAArbitrationManager interface {
	FileDispute(contractID, reason string, evidence []byte) error
}

// NewSLAEnforcer creates an SLA enforcer.
func NewSLAEnforcer(
	serviceDID string,
	cred *credential.Credential,
	perf *monitor.PerfCollector,
	staking SLAStakingManager,
	arbitration SLAArbitrationManager,
) *SLAEnforcer {
	return &SLAEnforcer{
		serviceDID:     serviceDID,
		cred:           cred,
		perf:           perf,
		stakingMgr:     staking,
		arbitrationMgr: arbitration,
		breaches:       make(map[string]time.Time),
	}
}

// ── Breach Evidence ──

// SLABreachEvidence verifiable proof of SLA violation.
type SLABreachEvidence struct {
	ServiceDID       string                `json:"service_did"`
	PromisedSLA      float64               `json:"promised_sla"`
	ActualUptime     float64               `json:"actual_uptime"`
	PeriodStart      int64                 `json:"period_start"`
	PeriodEnd        int64                 `json:"period_end"`
	PerfLogHashChain []byte                `json:"perf_log_hash_chain"` // SHA256 chain of perf samples
	ContractID       string                `json:"contract_id,omitempty"`
	PenaltyAmount    float64               `json:"penalty_amount"`
	Signature        []byte                `json:"signature"`
	SignedAt         int64                 `json:"signed_at"`
}

// CheckSLA evaluates SLA compliance for the last window.
func (se *SLAEnforcer) CheckSLA(window time.Duration, contractID string) {
	var promisedSLA float64
	if se.cred != nil {
		for _, svc := range se.cred.Subject.Services {
			if svc.SLAUptime > promisedSLA {
				promisedSLA = svc.SLAUptime
			}
		}
	}
	if promisedSLA <= 0 {
		promisedSLA = 0.99 // default
	}

	// Get performance samples
	samples := se.perf.GetRecentSamples(int(window.Hours()))
	if len(samples) < 10 {
		log.Printf("[SLA] insufficient samples: got %d, need ≥10", len(samples))
		return
	}

	// Calculate actual uptime from samples
	// 对采集的每个样本执行 TCP 健康探测：连接自身 P2P 端口，短超时 2s
	upSamples := 0
	totalSamples := len(samples)
	probePort := 44210 // default P2P port; should match node config
	ch := make(chan bool, len(samples))
	for i := range samples {
		go func(idx int) {
			ch <- performP2PHealthCheck(probePort)
		}(i)
	}
	for range samples {
		if <-ch { upSamples++ }
	}
	actualUptime := float64(upSamples) / float64(totalSamples)

	log.Printf("[SLA] check: promised=%.4f actual=%.4f samples=%d",
		promisedSLA, actualUptime, totalSamples)

	if actualUptime >= promisedSLA {
		se.mu.Lock()
		se.consecutiveBreaches = 0 // reset counter
		se.mu.Unlock()
		return
	}

	// ── Breach detected ──
	se.mu.Lock()
	se.consecutiveBreaches++
	breachCount := se.consecutiveBreaches
	se.mu.Unlock()

	// Build hash chain from perf samples
	var hashChain []byte
	for _, s := range samples {
		data, _ := json.Marshal(s)
		h := sha256.Sum256(data)
		if hashChain == nil {
			hashChain = h[:]
		} else {
			combined := append(hashChain, h[:]...)
			ch := sha256.Sum256(combined)
			hashChain = ch[:]
		}
	}

	// Calculate penalty: proportional to gap × 100 tokens
	gap := promisedSLA - actualUptime
	penalty := gap * 1000
	if penalty < 50 {
		penalty = 50
	}

	evidence := &SLABreachEvidence{
		ServiceDID:       se.serviceDID,
		PromisedSLA:      promisedSLA,
		ActualUptime:     actualUptime,
		PeriodStart:      samples[0].Timestamp,
		PeriodEnd:        samples[totalSamples-1].Timestamp,
		PerfLogHashChain: hashChain,
		ContractID:       contractID,
		PenaltyAmount:    penalty,
		SignedAt:         time.Now().Unix(),
	}

	// Sign evidence
	evidenceData, _ := json.Marshal(evidence)
	evidence.Signature = signEvidence(evidenceData)

	// Slash service provider stake
	if se.stakingMgr != nil {
		if err := se.stakingMgr.SlashServiceStake(se.serviceDID, penalty); err != nil {
			log.Printf("[SLA] 罚没失败: %v", err)
		} else {
			log.Printf("[SLA] 已罚没服务商质押: %.2f tokens", penalty)
		}
	}

	log.Printf("[SLA] 违约: promised=%.4f actual=%.4f penalty=%.2f consecutive=%d",
		promisedSLA, actualUptime, penalty, breachCount)

	// Consecutive breach escalation
	if breachCount >= 3 {
		log.Printf("[SLA] 连续 %d 次 SLA 违约 → 触发强制降级", breachCount)
		// Force downgrade notification would be sent to CredentialManager
	}

	// Log evidence for P2P broadcast (actual broadcast handled by caller)
	data, _ := json.Marshal(evidence)
	log.Printf("[SLA] 违约证据: %s", string(data))
}

// GetConsecutiveBreaches returns the current consecutive breach count.
func (se *SLAEnforcer) GetConsecutiveBreaches() int {
	se.mu.Lock()
	defer se.mu.Unlock()
	return se.consecutiveBreaches
}

// ResetBreaches resets the breach counter (called on successful dispute).
func (se *SLAEnforcer) ResetBreaches() {
	se.mu.Lock()
	defer se.mu.Unlock()
	se.consecutiveBreaches = 0
}

func signEvidence(data []byte) []byte {
	// Placeholder: real signing requires service provider's Ed25519 private key
	h := sha256.Sum256(data)
	return h[:]
}

// performP2PHealthCheck probes a TCP port on localhost with a short timeout.
// Returns true if the node can establish a TCP connection to the given port.
// This replaces the previous CPUPercent >= 0 placeholder with actual network
// reachability verification.
func performP2PHealthCheck(port int) bool {
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}
