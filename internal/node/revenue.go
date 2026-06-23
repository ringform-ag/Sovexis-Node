// Package node · 收益结算凭证化 (SYNC-004 Phase 2)
//
// C-10 凭证：收益结算 → 合约双方共同签名 → P2P Gossip 广播。
// RevenueLedger 提供按周/月/服务类型汇总查询。
package node

import (
	"encoding/json"
	"fmt"
	"log"
	"sync"
	"time"
)

// ── C-10 Revenue Settlement Credential ──

const (
	TypeRevenueSettlement = "RevenueSettlement" // C-10
)

// RevenueSettlement 收益结算凭证
type RevenueSettlement struct {
	Context    string                `json:"@context"`
	ID         string                `json:"id"`
	Type       string                `json:"type"` // RevenueSettlement
	Version    string                `json:"version"`

	ContractID string                `json:"contract_id"`
	ServiceType string               `json:"service_type"`
	Amount     float64               `json:"amount"`
	Currency   string                `json:"currency"`  // token
	PeriodStart int64                `json:"period_start"`
	PeriodEnd   int64                `json:"period_end"`

	PayerDID   string                `json:"payer_did"`   // 支付方
	PayeeDID   string                `json:"payee_did"`   // 接收方

	PayerSig   []byte                `json:"payer_sig"`
	PayeeSig   []byte                `json:"payee_sig"`

	SettledAt  int64                 `json:"settled_at"`
}

// ── Revenue Record ──

// RevenueRecord 单笔收益记录
type RevenueRecord struct {
	ID          string  `json:"id"`
	ContractID  string  `json:"contract_id"`
	ServiceType string  `json:"service_type"`
	Amount      float64 `json:"amount"`
	PeriodStart int64   `json:"period_start"`
	PeriodEnd   int64   `json:"period_end"`
	PeerDID     string  `json:"peer_did"`
	SettledAt   int64   `json:"settled_at"`
}

// ── Revenue Ledger ──

// RevenueLedger 服务商收益账本
type RevenueLedger struct {
	mu           sync.RWMutex
	records      []RevenueRecord
	totalByType  map[string]float64 // serviceType → total
	totalByWeek  map[string]float64 // ISO week → total
	totalByMonth map[string]float64 // YYYY-MM → total
	grandTotal   float64
}

// NewRevenueLedger creates a revenue ledger.
func NewRevenueLedger() *RevenueLedger {
	return &RevenueLedger{
		totalByType:  make(map[string]float64),
		totalByWeek:  make(map[string]float64),
		totalByMonth: make(map[string]float64),
	}
}

// Settle records a settlement and builds C-10 credential.
func (rl *RevenueLedger) Settle(contractID, serviceType string, amount float64,
	payerDID, payeeDID string, periodStart, periodEnd int64) *RevenueSettlement {

	now := time.Now().Unix()
	record := RevenueRecord{
		ID:          fmt.Sprintf("rev_%s_%d", contractID, now),
		ContractID:  contractID,
		ServiceType: serviceType,
		Amount:      amount,
		PeriodStart: periodStart,
		PeriodEnd:   periodEnd,
		PeerDID:     payerDID,
		SettledAt:   now,
	}

	rl.mu.Lock()
	rl.records = append(rl.records, record)
	rl.totalByType[serviceType] += amount

	// Week aggregation (ISO week)
	t := time.Unix(periodEnd, 0).UTC()
	_, week := t.ISOWeek()
	weekKey := fmt.Sprintf("%d-W%02d", t.Year(), week)
	rl.totalByWeek[weekKey] += amount

	// Month aggregation
	monthKey := t.Format("2006-01")
	rl.totalByMonth[monthKey] += amount

	rl.grandTotal += amount
	rl.mu.Unlock()

	cred := &RevenueSettlement{
		Context:     "https://sovexis.io/credentials/v1",
		ID:          fmt.Sprintf("cred:revenue:%s", record.ID),
		Type:        TypeRevenueSettlement,
		Version:     "1.0",
		ContractID:  contractID,
		ServiceType: serviceType,
		Amount:      amount,
		Currency:    "token",
		PeriodStart: periodStart,
		PeriodEnd:   periodEnd,
		PayerDID:    payerDID,
		PayeeDID:    payeeDID,
		SettledAt:   now,
	}

	log.Printf("[Revenue] 结算: contract=%s amount=%.2f type=%s", contractID, amount, serviceType)
	return cred
}

// ── Reporting ──

// RevenueReport 收益报表
type RevenueReport struct {
	Granularity string                `json:"granularity"` // "week" / "month" / "all"
	Total       float64               `json:"total"`
	Breakdown   []RevenueBreakdown    `json:"breakdown"`
	Periods     []string              `json:"periods,omitempty"`
}

// RevenueBreakdown per-category summary.
type RevenueBreakdown struct {
	ServiceType   string  `json:"service_type"`
	Amount        float64 `json:"amount"`
	ContractCount int     `json:"contract_count"`
}

// GetReport generates a revenue report by granularity.
func (rl *RevenueLedger) GetReport(granularity string) *RevenueReport {
	rl.mu.RLock()
	defer rl.mu.RUnlock()

	report := &RevenueReport{
		Granularity: granularity,
		Total:       rl.grandTotal,
	}

	// Type breakdown
	byType := make(map[string]*RevenueBreakdown)
	for _, rec := range rl.records {
		br, ok := byType[rec.ServiceType]
		if !ok {
			br = &RevenueBreakdown{ServiceType: rec.ServiceType}
			byType[rec.ServiceType] = br
		}
		br.Amount += rec.Amount
		br.ContractCount++
	}
	for _, br := range byType {
		report.Breakdown = append(report.Breakdown, *br)
	}

	// Period breakdown
	switch granularity {
	case "week":
		for k := range rl.totalByWeek {
			report.Periods = append(report.Periods, k)
		}
		if granularity == "week" {
			report.Total = rl.grandTotal
			for _, v := range rl.totalByWeek {
				report.Total += v
			}
			report.Total = rl.grandTotal
		}
	case "month":
		for k := range rl.totalByMonth {
			report.Periods = append(report.Periods, k)
		}
	}

	return report
}

// ExportJSON exports the full ledger as JSON.
func (rl *RevenueLedger) ExportJSON() ([]byte, error) {
	rl.mu.RLock()
	defer rl.mu.RUnlock()
	return json.Marshal(map[string]interface{}{
		"records":     rl.records,
		"totalByType": rl.totalByType,
		"totalByWeek": rl.totalByWeek,
		"grandTotal":  rl.grandTotal,
	})
}
