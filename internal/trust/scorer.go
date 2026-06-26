// Package trust implements the Sovexis credit scoring system (LV 1-60).
// Core principles: time is unforgeable, malicious nodes are permanently marked,
// trust is earned through sustained service.
package trust

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"sync"
	"time"

	"github.com/sovexis/node/internal/butler/credential"
)

// ── Scoring Constants ──

const (
	InitialScore = 50

	// Event deltas
	ScoreStoreSuccess  = +5
	ScoreStoreFailure  = -15
	ScorePDPFailure    = -20
	ScoreSLAViolation  = -10
	ScoreFraudDetected = -999

	// Thresholds
	ScoreWarning = 30
	ScoreFrozen  = 10

	// Weekly cap
	MaxWeeklyExperience = 1000

	// Phase 2: Service Provider Dimensions
	ScoreSLAFulfilled    = +15 // SLA 履行达标（周）
	ScoreContractSuccess = +10 // 合约成功完成（月）
	ScoreFastResponse    = +5  // 快速响应报价（周）
	ScoreSLABreach       = -20 // SLA 违约（每次）
	ScoreContractFailed  = -30 // 合约失败

	// Service Provider Credit Threshold
	// LV 36 ≈ 5200 experience ≈ ~6 months stable operation
	ServiceProviderRequiredMinScore = 36
)

// ScoreLevel string level (kept for backwards compatibility)
type ScoreLevel string

const (
	LevelNormal  ScoreLevel = "normal"
	LevelWarning ScoreLevel = "warning"
	LevelFrozen  ScoreLevel = "frozen"
)

// ── LV 1-60 Credit Profile ──

// CreditProfile full credit profile for a node.
type CreditProfile struct {
	NodeDID        string    `json:"nodeDid"`
	Level          int       `json:"level"`
	Experience     int64     `json:"experience"`
	ServiceDensity float64   `json:"serviceDensity"`
	Score          int       `json:"score"`
	SocialScore    int       `json:"socialScore"`
	IsMalicious    bool      `json:"isMalicious"`
	AuditStatus    string    `json:"auditStatus"`
	WeeklyCap      int64     `json:"weeklyCap"`
	WeeklyCapWeek  int       `json:"weeklyCapWeek"` // P0-2: ISO week number for weekly cap reset
	TotalServices  int64     `json:"totalServices"`
	LastAudit      time.Time `json:"lastAudit"`
	CreatedAt      time.Time `json:"createdAt"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

// ScoreHistoryRecord records a single score change event (CR-08).
type ScoreHistoryRecord struct {
	NodeDid   string `json:"nodeDid"`
	Delta     int    `json:"delta"`
	Reason    string `json:"reason"`
	NewScore  int    `json:"newScore"`
	NewLevel  int    `json:"newLevel"`
	Timestamp int64  `json:"timestamp"`
}

// AuditStatus values
const (
	AuditObserving   = "observing"
	AuditActive      = "active"
	AuditUnderReview = "under_review"
	AuditDowngraded  = "downgraded"
)

// levelForExperience maps experience to LV 1-60
func levelForExperience(exp int64) int {
	switch {
	case exp < 1000:
		return 1
	case exp < 2000:
		return 2
	case exp < 4000:
		return 3
	case exp < 7000:
		return 4
	case exp < 10000:
		return 5
	case exp < 15000:
		return 6
	case exp < 22000:
		return 7
	case exp < 32000:
		return 8
	case exp < 45000:
		return 9
	case exp < 65000:
		return 10 + int((exp-10000)/35000) // LV 10-19: ~35k per level
	case exp < 100000:
		return 10 + int((exp-10000)/35000)
	case exp < 10000000:
		lv := 20 + int((exp-100000)/250000)
		if lv > 59 {
			lv = 59
		}
		return lv
	default:
		return 60
	}
}

func (p *CreditProfile) computeLevel() {
	p.Level = levelForExperience(p.Experience)
	if p.IsMalicious {
		p.Level = 0
	}
}

// Marshal serializes CreditProfile to JSON.
func (p *CreditProfile) Marshal() ([]byte, error) {
	return json.Marshal(p)
}

// Unmarshal deserializes CreditProfile from JSON.
func (p *CreditProfile) Unmarshal(data []byte) error {
	return json.Unmarshal(data, p)
}

// ── Scorer (LV 1-60 Credit System) ──

// ScoreChangeHook callback invoked after score changes (for P2P auto-broadcast).
// Implementations must not block — the call is non-blocking and fire-and-forget.
type ScoreChangeHook interface {
	OnScoreChanged(nodeDid string, delta int, event string, proof []byte)
	OnNodeMarkedMalicious(nodeDid string, evidence []byte)
}

type Scorer struct {
	mu       sync.RWMutex
	store    CreditStore
	profiles map[string]*CreditProfile // memory cache
	hook     ScoreChangeHook            // P2P broadcast hook

	// Trust Oracle 签名密钥（Ed25519）
	oraclePubKey  ed25519.PublicKey
	oraclePrivKey ed25519.PrivateKey
	oracleDID     string
}

// CreditStore persistence interface for credit profiles.
type CreditStore interface {
	Save(nodeDid string, profile *CreditProfile) error
	Load(nodeDid string) (*CreditProfile, error)
	LoadAll() (map[string]*CreditProfile, error)
	Delete(nodeDid string) error
	AppendHistory(record ScoreHistoryRecord) error                         // CR-08
	QueryHistory(nodeDid string, start, end int64, limit int) ([]ScoreHistoryRecord, error) // CR-08
	Close() error
}

// NewScorer creates an in-memory scorer with Trust Oracle key pair.
func NewScorer() *Scorer {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		log.Printf("[Scorer] failed to generate Oracle key: %v — using empty scorer", err)
		return &Scorer{
			profiles: make(map[string]*CreditProfile),
		}
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)
	return &Scorer{
		profiles:       make(map[string]*CreditProfile),
		oraclePubKey:   pub,
		oraclePrivKey:  priv,
		oracleDID:      "did:sovexis:oracle:" + pubB64[:16],
	}
}

// NewScorerWithStore creates a scorer with persistence + Trust Oracle key pair.
func NewScorerWithStore(store CreditStore) *Scorer {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		log.Printf("[Scorer] failed to generate Oracle key: %v — using empty scorer", err)
		return &Scorer{store: store, profiles: make(map[string]*CreditProfile)}
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)
	s := &Scorer{
		store:          store,
		profiles:       make(map[string]*CreditProfile),
		oraclePubKey:   pub,
		oraclePrivKey:  priv,
		oracleDID:      "did:sovexis:oracle:" + pubB64[:16],
	}
	if store != nil {
		if profiles, err := store.LoadAll(); err == nil {
			s.profiles = profiles
			log.Printf("[Trust] loaded %d credit profiles from store", len(profiles))
		}
	}
	return s
}

// SetStore sets the credit store.
func (s *Scorer) SetStore(store CreditStore) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.store = store
}

// SetScoreChangeHook sets the P2P broadcast hook for auto-sync.
func (s *Scorer) SetScoreChangeHook(hook ScoreChangeHook) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hook = hook
}

// ── Core API ──

// GetCreditProfile returns the full credit profile for a node.
func (s *Scorer) GetCreditProfile(nodeDid string) (*CreditProfile, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if p, ok := s.profiles[nodeDid]; ok {
		return p, nil
	}
	// New node: LV 1
	now := time.Now()
	profile := &CreditProfile{
		NodeDID:     nodeDid,
		Level:       1,
		Experience:  0,
		Score:       InitialScore,
		AuditStatus: AuditObserving,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	return profile, nil
}

// GetScore returns (score, level string) — backwards compatible.
func (s *Scorer) GetScore(nodeID string) (int, string) {
	p, _ := s.GetCreditProfile(nodeID)
	level := LevelNormal
	if p.Score < ScoreWarning {
		level = LevelWarning
	}
	if p.Score < ScoreFrozen {
		level = LevelFrozen
	}
	return p.Score, string(level)
}

// GetNodeScore returns *NodeScore — backwards compatible.
func (s *Scorer) GetNodeScore(nodeID string) *NodeScore {
	p, _ := s.GetCreditProfile(nodeID)
	return &NodeScore{
		NodeID:     nodeID,
		Score:      p.Score,
		Level:      ScoreLevel(func() string { _, l := s.GetScore(nodeID); return l }()),
		LastUpdate: p.UpdatedAt,
	}
}

// GetAllScores returns all scores — backwards compatible.
func (s *Scorer) GetAllScores() map[string]*NodeScore {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make(map[string]*NodeScore)
	for did, p := range s.profiles {
		result[did] = &NodeScore{
			NodeID:     did,
			Score:      p.Score,
			Level:      ScoreLevel(func() string { _, l := s.GetScore(did); return l }()),
			LastUpdate: p.UpdatedAt,
		}
	}
	return result
}

// ── LV 1-60 Methods ──

// AddExperience adds experience based on hours online and service count.
func (s *Scorer) AddExperience(nodeDid string, hoursOnline float64, serviceCount int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	p := s.getOrCreateProfile(nodeDid)
	if p.IsMalicious {
		return errors.New("malicious node cannot earn experience")
	}

	// Service density coefficient
	maxServiceCapacity := math.Max(hoursOnline*10, 1)
	density := math.Min(float64(serviceCount)/maxServiceCapacity, 1.0)
	p.ServiceDensity = density

	// P0-2: check week boundary and reset WeeklyCap
	_, week := time.Now().ISOWeek()
	if week != p.WeeklyCapWeek {
		p.WeeklyCap = 0
		p.WeeklyCapWeek = week
	}

	// Experience gain
	gain := int64(hoursOnline * density)
	if p.WeeklyCap+gain > MaxWeeklyExperience {
		gain = MaxWeeklyExperience - p.WeeklyCap
	}
	if gain <= 0 {
		return nil
	}

	p.Experience += gain
	p.WeeklyCap += gain
	p.TotalServices += int64(serviceCount)
	p.computeLevel()
	p.UpdatedAt = time.Now()

	// CR-08: record history
	if s.store != nil {
		_ = s.store.AppendHistory(ScoreHistoryRecord{
			NodeDid: nodeDid, Delta: int(gain), Reason: "experience",
			NewScore: p.Score, NewLevel: p.Level, Timestamp: time.Now().Unix(),
		})
	}

	return s.saveProfile(nodeDid, p)
}

// AddScore adds a score delta and records the event.
func (s *Scorer) AddScore(nodeDid string, delta int, event string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	p := s.getOrCreateProfile(nodeDid)
	if p.IsMalicious {
		return errors.New("malicious node score cannot be changed")
	}

	// Malicious detection: score <= -100
	if delta <= -100 {
		p.IsMalicious = true
		p.Score = 0
		p.Level = 0
		p.Experience = 0
		p.UpdatedAt = time.Now()
		log.Printf("[Trust] node %s marked MALICIOUS: %s", nodeDid, event)
		return s.saveProfile(nodeDid, p)
	}

	p.Score += delta
	p.UpdatedAt = time.Now()

	// Clamp
	if p.Score < -100 { p.Score = -100 }
	if p.Score > 200 { p.Score = 200 }

	// CR-08: record history
	if s.store != nil {
		_ = s.store.AppendHistory(ScoreHistoryRecord{
			NodeDid: nodeDid, Delta: delta, Reason: event,
			NewScore: p.Score, NewLevel: p.Level, Timestamp: time.Now().Unix(),
		})
	}

	// Fire P2P broadcast hook (fire-and-forget)
	hook := s.hook
	if hook != nil {
		go hook.OnScoreChanged(nodeDid, delta, event, nil)
	}

	return s.saveProfile(nodeDid, p)
}

// GetScoreHistory returns score change history for a node (CR-08).
func (s *Scorer) GetScoreHistory(nodeDid string, start, end int64, limit int) []ScoreHistoryRecord {
	if s.store == nil { return nil }
	records, _ := s.store.QueryHistory(nodeDid, start, end, limit)
	return records
}

// MarkMalicious marks a node as permanently malicious.
func (s *Scorer) MarkMalicious(nodeDid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	p := s.getOrCreateProfile(nodeDid)
	p.IsMalicious = true
	p.Score = 0
	p.Level = 0
	p.Experience = 0
	p.UpdatedAt = time.Now()

	log.Printf("[Trust] node %s permanently marked MALICIOUS", nodeDid)

	// Fire P2P broadcast hook (fire-and-forget)
	hook := s.hook
	if hook != nil {
		go hook.OnNodeMarkedMalicious(nodeDid, nil)
	}

	return s.saveProfile(nodeDid, p)
}

// IsBlacklisted checks if a node is malicious.
func (s *Scorer) IsBlacklisted(nodeDid string) bool {
	p, err := s.GetCreditProfile(nodeDid)
	if err != nil {
		return false
	}
	return p.IsMalicious
}

// TriggerAudit runs audit for LV >= 10 nodes.
func (s *Scorer) TriggerAudit(nodeDid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	p := s.getOrCreateProfile(nodeDid)
	if p.IsMalicious {
		return errors.New("malicious node cannot be audited")
	}
	if p.Level < 10 {
		return errors.New("node level too low for audit")
	}

	p.AuditStatus = AuditUnderReview
	p.LastAudit = time.Now()

	// Audit pass criteria: score >= 30, service density >= 0.3
	if p.Score >= ScoreWarning && p.ServiceDensity >= 0.3 {
		p.AuditStatus = AuditActive
	} else {
		p.AuditStatus = AuditDowngraded
		p.Level -= 2
		if p.Level < 10 { p.Level = 10 }
		p.Experience = int64(float64(p.Experience) * 0.8) // 20% penalty
	}
	p.UpdatedAt = time.Now()

	log.Printf("[Trust] audit for node %s: result=%s level=%d", nodeDid, p.AuditStatus, p.Level)
	return s.saveProfile(nodeDid, p)
}

// RunAutoAudit checks all LV >= 10 nodes and triggers audit if overdue (P1: CR-04a).
// Should be called periodically (e.g., every 10 minutes by a timer).
func (s *Scorer) RunAutoAudit() int {
	s.mu.RLock()
	nodes := make([]string, 0, len(s.profiles))
	for did := range s.profiles { nodes = append(nodes, did) }
	s.mu.RUnlock()

	audited := 0
	for _, did := range nodes {
		p, err := s.GetCreditProfile(did)
		if err != nil || p.IsMalicious || p.Level < 10 { continue }
		// Audit if never audited or last audit > 24h ago
		if p.LastAudit.IsZero() || time.Since(p.LastAudit) > 24*time.Hour {
			if s.TriggerAudit(did) == nil { audited++ }
		}
	}
	if audited > 0 { log.Printf("[Trust] auto-audit: %d nodes audited", audited) }
	return audited
}

// GetLeaderboard returns top N profiles by level descending.
func (s *Scorer) GetLeaderboard(limit int) []*CreditProfile {
	s.mu.RLock()
	defer s.mu.RUnlock()

	list := make([]*CreditProfile, 0, len(s.profiles))
	for _, p := range s.profiles {
		list = append(list, p)
	}
	// Sort by level desc
	for i := 0; i < len(list); i++ {
		for j := i + 1; j < len(list); j++ {
			if list[j].Level > list[i].Level ||
				(list[j].Level == list[i].Level && list[j].Experience > list[i].Experience) {
				list[i], list[j] = list[j], list[i]
			}
		}
	}
	if limit > 0 && limit < len(list) {
		list = list[:limit]
	}
	return list
}

// ── Phase 2: Service Provider Dimensions ──

// RecordSLAFulfilled records a weekly SLA fulfillment bonus.
func (s *Scorer) RecordSLAFulfilled(nodeID string) error {
	return s.AddScore(nodeID, ScoreSLAFulfilled, "sla_fulfilled")
}

// RecordContractSuccess records a monthly contract completion.
func (s *Scorer) RecordContractSuccess(nodeID string) error {
	return s.AddScore(nodeID, ScoreContractSuccess, "contract_success")
}

// RecordFastResponse records a fast bid response.
func (s *Scorer) RecordFastResponse(nodeID string) error {
	return s.AddScore(nodeID, ScoreFastResponse, "fast_response")
}

// RecordSLABreach records an SLA breach penalty.
func (s *Scorer) RecordSLABreach(nodeID string) error {
	return s.AddScore(nodeID, ScoreSLABreach, "sla_breach")
}

// RecordContractFailed records a contract failure.
func (s *Scorer) RecordContractFailed(nodeID string) error {
	return s.AddScore(nodeID, ScoreContractFailed, "contract_failed")
}

// GetServiceProviderRequiredMinScore returns the minimum LV required for service provider.
func GetServiceProviderRequiredMinScore() int {
	return ServiceProviderRequiredMinScore
}

// CalculateServiceProviderScore computes the weighted combined score for a service provider.
// Service provider score = personalScore × 0.7 + serviceDensityScore × 0.3
func (s *Scorer) CalculateServiceProviderScore(nodeID string) (int, error) {
	p, err := s.GetCreditProfile(nodeID)
	if err != nil {
		return 0, err
	}
	personalScore := p.Score
	serviceScore := int(p.ServiceDensity * 100) // normalize to score range
	return int(float64(personalScore)*0.7 + float64(serviceScore)*0.3), nil
}

// ── Backwards-Compatible Event Methods ──

func (s *Scorer) RecordStoreSuccess(nodeID string)           { _ = s.AddScore(nodeID, ScoreStoreSuccess, "store_success") }
func (s *Scorer) RecordStoreFailure(nodeID string)            { _ = s.AddScore(nodeID, ScoreStoreFailure, "store_failure") }
func (s *Scorer) RecordPDPFailure(nodeID string)              { _ = s.AddScore(nodeID, ScorePDPFailure, "pdp_failure") }
func (s *Scorer) RecordSLAViolation(nodeID string)            { _ = s.AddScore(nodeID, ScoreSLAViolation, "sla_violation") }
func (s *Scorer) RecordFraud(nodeID string)                   { _ = s.AddScore(nodeID, ScoreFraudDetected, "fraud") }

// computeLevel backwards-compatible: returns ScoreLevel based on score value.
func (s *Scorer) computeLevel(score int) ScoreLevel {
	if score >= ScoreWarning {
		return LevelNormal
	} else if score >= ScoreFrozen {
		return LevelWarning
	}
	return LevelFrozen
}

// ── Internal Helpers ──

func (s *Scorer) getOrCreateProfile(nodeDid string) *CreditProfile {
	if p, ok := s.profiles[nodeDid]; ok {
		return p
	}
	now := time.Now()
	p := &CreditProfile{
		NodeDID:     nodeDid,
		Level:       1,
		Experience:  0,
		Score:       InitialScore,
		AuditStatus: AuditObserving,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	s.profiles[nodeDid] = p
	return p
}

func (s *Scorer) saveProfile(nodeDid string, p *CreditProfile) error {
	s.profiles[nodeDid] = p
	if s.store != nil {
		if err := s.store.Save(nodeDid, p); err != nil {
			log.Printf("[Trust] save profile failed: %v", err)
			return err
		}
	}
	return nil
}

// ══════════════════════════════════════════════
// Trust Oracle — C-05 信用证明凭证签发
// ══════════════════════════════════════════════

// TrustProofSigner 签名接口，后续可替换为外部 Oracle 实现。
type TrustProofSigner interface {
	SignProof(payload []byte) (signature []byte, err error)
	OracleDID() string
	PublicKey() ed25519.PublicKey
}

// IssueTrustProof 为指定主账号 DID 签发 C-05 初始信用凭证。
//
// 凭证内容：trust_score=0, trust_level=1, experience_points=0，有效期 7 天。
// 当前使用本地 Oracle 密钥签名。后续若切换为外部 Oracle，只需替换 TrustProofSigner 实现。
func (s *Scorer) IssueTrustProof(holderDID string) (*credential.Credential, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	now := time.Now()
	credID := fmt.Sprintf("cred:trust:%s:%d", holderDID, now.Unix())

	c := &credential.Credential{
		Context: "https://sovexis.io/credentials/v1",
		ID:      credID,
		Type:    credential.TypeTrustProof,
		Version: "1.0",
		Issuer: credential.IssuerInfo{
			DID: s.oracleDID,
		},
		Holder: credential.HolderInfo{
			DID:  holderDID,
			Role: "user",
		},
		Subject: credential.SubjectInfo{
			TrustScore: 0, // 初始信用分
		},
		Permissions: credential.PermissionSet{}, // C-05 不含权限，纯信用证明
		Validity: credential.ValidityPeriod{
			IssuedAt:  now.Format(time.RFC3339),
			ExpiresAt: now.Add(7 * 24 * time.Hour).Format(time.RFC3339),
			Revocable: true,
		},
		Proof: credential.CredentialProof{
			Type:               "Ed25519Signature2020",
			Created:            now.Format(time.RFC3339),
			VerificationMethod: fmt.Sprintf("%s#keys-1", s.oracleDID),
		},
	}

	// 签名
	payload := c.ID + c.Issuer.DID + c.Holder.DID
	sig := ed25519.Sign(s.oraclePrivKey, []byte(payload))
	c.Proof.ProofValue = base64.StdEncoding.EncodeToString(sig)

	log.Printf("[Trust] C-05 issued for %s: id=%s expires=%s",
		holderDID, credID, c.Validity.ExpiresAt)
	return c, nil
}
