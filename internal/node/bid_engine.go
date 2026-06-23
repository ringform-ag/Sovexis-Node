// Package node · 报价引擎 (SYNC-004 Phase 2)
//
// 服务商匹配 P2P 服务需求广播，生成报价。用户可在安卓端确认/拒绝，
// 或配置自动模式。支持底价保护、黑白名单过滤、负载折扣。
package node

import (
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/sovexis/node/internal/butler/credential"
)

// ── Bid Types ──

// BidConfig 报价引擎配置（用户可通过安卓端修改）
type BidConfig struct {
	MinPrice          map[string]float64 `json:"min_price"`           // serviceType → 底价
	Whitelist         []string           `json:"whitelist"`           // 优先接单 DID
	Blacklist         []string           `json:"blacklist"`           // 拒接 DID
	AutoBid           bool               `json:"auto_bid"`            // 自动报价（false 需用户确认）
	MaxActiveContracts int               `json:"max_active_contracts"`
}

// DefaultBidConfig returns sensible defaults.
func DefaultBidConfig() BidConfig {
	return BidConfig{
		MinPrice: map[string]float64{
			"storage": 10,
			"relay":   5,
			"compute": 20,
		},
		MaxActiveContracts: 10,
	}
}

// ServiceRequest P2P 服务需求广播
type ServiceRequest struct {
	RequestID   string  `json:"request_id"`
	RequesterDid string `json:"requester_did"`
	ServiceType string  `json:"service_type"`
	MinCapacity float64 `json:"min_capacity"`
	MaxPrice    float64 `json:"max_price"`
	RequiredSLA float64 `json:"required_sla"`  // 0.99
	ExpiresAt   int64   `json:"expires_at"`
}

// Bid 报价
type Bid struct {
	ID            string    `json:"id"`
	RequestID     string    `json:"request_id"`
	ServiceDID    string    `json:"service_did"`
	ServiceType   string    `json:"service_type"`
	Price         float64   `json:"price"`
	PriceUnit     string    `json:"price_unit"`
	Capacity      float64   `json:"available_capacity"`
	SLAUptime     float64   `json:"sla_uptime"`
	CredentialHash string   `json:"credential_hash"`
	ExpiresAt     time.Time `json:"expires_at"`
	Sent          bool      `json:"-"`
}

// ── BidEngine ──

// BidEngine manages service bidding lifecycle.
type BidEngine struct {
	mu         sync.RWMutex
	serviceDID string
	config     BidConfig
	activeBids map[string]*Bid // requestID → Bid
	cred      *credential.Credential
	msgSender BidMessageSender

	// Pricing factors
	basePrice  map[string]float64
	loadFactor float64
}

// BidMessageSender interface for sending bids via P2P/WS.
type BidMessageSender interface {
	SendBidToPeer(peerDID string, bid *Bid) error
	SendBidProposalToAndroid(bid *Bid) error
}

// NewBidEngine creates a bid engine for a service provider.
func NewBidEngine(serviceDID string, cred *credential.Credential, config BidConfig) *BidEngine {
	return &BidEngine{
		serviceDID: serviceDID,
		config:     config,
		cred:       cred,
		activeBids: make(map[string]*Bid),
		basePrice:  config.MinPrice,
	}
}

// SetMessageSender wires the message transport.
func (be *BidEngine) SetMessageSender(sender BidMessageSender) {
	be.mu.Lock()
	defer be.mu.Unlock()
	be.msgSender = sender
}

// UpdateConfig updates bid config from Android.
func (be *BidEngine) UpdateConfig(cfg BidConfig) {
	be.mu.Lock()
	defer be.mu.Unlock()
	be.config = cfg
	be.basePrice = cfg.MinPrice
	log.Printf("[BidEngine] config updated: autoBid=%v maxContracts=%d", cfg.AutoBid, cfg.MaxActiveContracts)
}

// SetLoadFactor updates load factor from PerfCollector.
func (be *BidEngine) SetLoadFactor(factor float64) {
	be.mu.Lock()
	defer be.mu.Unlock()
	be.loadFactor = factor
}

// ── Core: HandleServiceRequest ──

// HandleServiceRequest processes an incoming P2P service_request.
// Returns: (bid, shouldAutoSend, error)
func (be *BidEngine) HandleServiceRequest(req *ServiceRequest) (*Bid, bool, error) {
	be.mu.RLock()
	cfg := be.config
	be.mu.RUnlock()

	// Blacklist check
	for _, bl := range cfg.Blacklist {
		if bl == req.RequesterDid {
			log.Printf("[BidEngine] requester %s in blacklist, ignoring", req.RequesterDid)
			return nil, false, fmt.Errorf("requester blacklisted")
		}
	}

	// Match service type with credential declaration
	if be.cred == nil || len(be.cred.Subject.Services) == 0 {
		return nil, false, fmt.Errorf("no C-09 service declaration")
	}

	var svcDecl *credential.ServiceDeclaration
	for i := range be.cred.Subject.Services {
		if be.cred.Subject.Services[i].ServiceType == req.ServiceType {
			svcDecl = &be.cred.Subject.Services[i]
			break
		}
	}
	if svcDecl == nil {
		return nil, false, fmt.Errorf("service type %s not declared", req.ServiceType)
	}

	// Capacity check
	if svcDecl.Capacity < req.MinCapacity {
		log.Printf("[BidEngine] insufficient capacity: have=%.1f need=%.1f", svcDecl.Capacity, req.MinCapacity)
		return nil, false, fmt.Errorf("insufficient capacity")
	}

	// SLA check
	if svcDecl.SLAUptime < req.RequiredSLA {
		return nil, false, fmt.Errorf("SLA %.4f below required %.4f", svcDecl.SLAUptime, req.RequiredSLA)
	}

	// Price calculation: base × capacity_coeff + SLA_premium + load_discount
	be.mu.RLock()
	load := be.loadFactor
	be.mu.RUnlock()

	base := cfg.MinPrice[req.ServiceType]
	if base <= 0 {
		base = 10
	}
	capacityCoeff := 1.0
	if req.MinCapacity > 0 {
		capacityCoeff = req.MinCapacity / 10 // 10 TB baseline
		if capacityCoeff < 1.0 {
			capacityCoeff = 1.0
		}
	}
	slaPremium := (svcDecl.SLAUptime - 0.99) * 100 * 5 // 5 tokens per 0.01 above 0.99
	if slaPremium < 0 {
		slaPremium = 0
	}
	loadSurcharge := 1.0
	if load > 0.8 {
		loadSurcharge = 1.2
	}

	price := base*capacityCoeff + slaPremium*loadSurcharge

	// Floor check
	whitelisted := false
	for _, wl := range cfg.Whitelist {
		if wl == req.RequesterDid {
			whitelisted = true
			break
		}
	}
	if whitelisted && price > base {
		price = base // whitelist discount to floor
	}
	if price < base {
		price = base
	}

	// Max price check from requester
	if price > req.MaxPrice && req.MaxPrice > 0 {
		log.Printf("[BidEngine] price %.2f exceeds requester max %.2f", price, req.MaxPrice)
		return nil, false, fmt.Errorf("price exceeds requester max")
	}

	bid := &Bid{
		ID:           fmt.Sprintf("bid_%s_%d", req.RequestID, time.Now().UnixNano()),
		RequestID:    req.RequestID,
		ServiceDID:   be.serviceDID,
		ServiceType:  req.ServiceType,
		Price:        price,
		PriceUnit:    "token_per_tb_per_month",
		Capacity:     svcDecl.Capacity,
		SLAUptime:    svcDecl.SLAUptime,
		ExpiresAt:    time.Now().Add(1 * time.Hour),
	}

	be.mu.Lock()
	be.activeBids[req.RequestID] = bid
	be.mu.Unlock()

	autoSend := cfg.AutoBid
	log.Printf("[BidEngine] 报价已生成: req=%s price=%.2f autoSend=%v whitelist=%v",
		req.RequestID, price, autoSend, whitelisted)

	return bid, autoSend, nil
}

// ConfirmBid is called by Android after user confirmation.
func (be *BidEngine) ConfirmBid(requestID string) error {
	be.mu.Lock()
	bid, ok := be.activeBids[requestID]
	if !ok {
		be.mu.Unlock()
		return fmt.Errorf("bid not found for request %s", requestID)
	}
	be.mu.Unlock()

	return be.sendBid(bid)
}

// sendBid dispatches the bid via P2P.
func (be *BidEngine) sendBid(bid *Bid) error {
	be.mu.RLock()
	sender := be.msgSender
	be.mu.RUnlock()

	if sender == nil {
		return fmt.Errorf("message sender not wired")
	}
	if err := sender.SendBidToPeer("", bid); err != nil {
		return err
	}
	bid.Sent = true
	log.Printf("[BidEngine] 报价已发送: bid=%s price=%.2f", bid.ID, bid.Price)
	return nil
}

// GetActiveBids returns all pending bids.
func (be *BidEngine) GetActiveBids() []*Bid {
	be.mu.RLock()
	defer be.mu.RUnlock()
	result := make([]*Bid, 0, len(be.activeBids))
	for _, b := range be.activeBids {
		if time.Now().Before(b.ExpiresAt) {
			result = append(result, b)
		}
	}
	return result
}
