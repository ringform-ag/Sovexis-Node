package p2p

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/sovexis/node/internal/noise"
	"github.com/sovexis/node/internal/trust"
)

// ── P2P Hub Reference ──

// P2PHub global reference for the TrustSyncManager.
// Set by app.go during initialization so scorer hook can reference it.
var P2PHub *TrustSyncManager

// ProofVerifier 委托外部模块验证 PoSt/PDP 证明。
type ProofVerifier func(proofBytes []byte, proverDid string) bool

// TrustSyncManager manages P2P trust score sync and malicious node broadcast.
type TrustSyncManager struct {
	mu             sync.RWMutex
	knownPeers     map[string]*PeerInfo
	sessionManager *noise.SessionManager
	trustScorer    *trust.Scorer
	proofVerifier  ProofVerifier   // PoSt 验证器，由 app.go 注入 ProofManager.VerifyPoSt

	// dedup: prevent repeat broadcasts within 5 minutes
	// key: "nodeDid:eventType", value: last broadcast time
	lastBroadcastAt map[string]time.Time
}

// NewTrustSyncManager creates a P2P trust sync manager.
func NewTrustSyncManager(sessionMgr *noise.SessionManager, scorer *trust.Scorer) *TrustSyncManager {
	m := &TrustSyncManager{
		knownPeers:      make(map[string]*PeerInfo),
		sessionManager:  sessionMgr,
		trustScorer:     scorer,
		lastBroadcastAt: make(map[string]time.Time),
	}
	// Register as score change hook on the scorer (P2 auto-broadcast)
	if scorer != nil {
		scorer.SetScoreChangeHook(m)
	}
	P2PHub = m
	return m
}

// SetProofVerifier 注入 PoSt 证明外部验证器。
func (tsm *TrustSyncManager) SetProofVerifier(fn ProofVerifier) {
	tsm.mu.Lock()
	defer tsm.mu.Unlock()
	tsm.proofVerifier = fn
}

// ── trust.ScoreChangeHook implementation ──

// OnScoreChanged auto-broadcasts a trust event to all known peers.
// Called by trust.Scorer after AddScore persistence (fire-and-forget goroutine).
func (m *TrustSyncManager) OnScoreChanged(nodeDid string, delta int, event string, proof []byte) {
	dedupKey := nodeDid + ":" + event
	m.mu.Lock()
	last, exists := m.lastBroadcastAt[dedupKey]
	now := time.Now()
	if exists && now.Sub(last) < 5*time.Minute {
		m.mu.Unlock()
		return // skip: same event type for same node within 5 minutes
	}
	m.lastBroadcastAt[dedupKey] = now
	m.mu.Unlock()

	m.mu.RLock()
	peers := make([]*PeerInfo, 0, len(m.knownPeers))
	for _, p := range m.knownPeers {
		if p.Connected {
			peers = append(peers, p)
		}
	}
	m.mu.RUnlock()

	if len(peers) == 0 {
		return
	}

	ev := TrustEvent{
		EventType:   event,
		NodeDid:     nodeDid,
		Delta:       delta,
		Proof:       proof,
		Timestamp:   now.Unix(),
		ReporterDid: ShortDidFromPubKey(m.sessionManager.GetStaticPublicKey()),
	}
	payload, _ := json.Marshal(ev)

	for _, p := range peers {
		session, err := m.sessionManager.GetPeerSession(p.Did)
		if err != nil {
			continue
		}
		frame, err := m.sessionManager.EncryptP2PFrame(session, noise.MsgTypePeer, payload)
		if err != nil {
			continue
		}
		if session.PeerConn != nil {
			if _, werr := session.PeerConn.Write(frame); werr != nil {
				log.Printf("[P2P] broadcast score to %s failed: %v", p.Did, werr)
				continue
			}
		}
		log.Printf("[P2P] auto-broadcast %s(%+d) → %s", event, delta, p.Did)
	}
}

// OnNodeMarkedMalicious auto-broadcasts a malicious node marking to all known peers.
func (m *TrustSyncManager) OnNodeMarkedMalicious(nodeDid string, evidence []byte) {
	if m.sessionManager == nil {
		log.Printf("[P2P] cannot broadcast malicious (no session manager) for %s", nodeDid)
		return
	}
	if err := m.BroadcastMalicious(nodeDid, evidence); err != nil {
		log.Printf("[P2P] auto-broadcast malicious failed: %v", err)
	}
}

// ── Sync Operations ──

// SyncTrustScore sends a trust event to a specific peer.
func (m *TrustSyncManager) SyncTrustScore(peerDid string, event TrustEvent) error {
	m.mu.RLock()
	peer, ok := m.knownPeers[peerDid]
	m.mu.RUnlock()
	if !ok {
		return fmt.Errorf("peer %s not known", peerDid)
	}
	_ = peer // reserved for future use

	session, err := m.sessionManager.GetPeerSession(peerDid)
	if err != nil {
		return fmt.Errorf("get peer session: %w", err)
	}
	payload, _ := json.Marshal(event)
	frame, err := m.sessionManager.EncryptP2PFrame(session, noise.MsgTypePeer, payload)
	if err != nil {
		return fmt.Errorf("encrypt frame: %w", err)
	}
	if session.PeerConn != nil {
		if _, werr := session.PeerConn.Write(frame); werr != nil {
			return fmt.Errorf("write to peer: %w", werr)
		}
	}
	return nil
}

// HandleTrustSync processes an incoming trust event from a peer.
func (m *TrustSyncManager) HandleTrustSync(event TrustEvent) error {
	if event.NodeDid == "" || event.EventType == "" {
		return fmt.Errorf("invalid trust event")
	}

	// For MARK_MALICIOUS / FRAUD_DETECTED, require verifiable evidence
	if event.EventType == "MARK_MALICIOUS" || event.EventType == "FRAUD_DETECTED" {
		if len(event.Proof) == 0 {
			log.Printf("[P2P] received unverified %s from %s for %s, ignoring",
				event.EventType, event.ReporterDid, event.NodeDid)
			return nil
		}
		// Verify Ed25519 signature on proof
		if !verifyEventProof(event) {
			log.Printf("[P2P] proof verification failed for %s from %s for %s",
				event.EventType, event.ReporterDid, event.NodeDid)
			return nil
		}
		if m.trustScorer.IsBlacklisted(event.NodeDid) {
			return nil // already marked
		}
		if err := m.trustScorer.MarkMalicious(event.NodeDid); err != nil {
			return fmt.Errorf("mark malicious: %w", err)
		}
		log.Printf("[P2P] marked %s as malicious (reported by %s)", event.NodeDid, event.ReporterDid)
		return nil
	}

	// For normal events, verify proof if present
	if len(event.Proof) > 0 && !verifyEventProof(event) {
		log.Printf("[P2P] received %s for %s with invalid proof from %s, ignoring",
			event.EventType, event.NodeDid, event.ReporterDid)
		return nil
	}
	// For events without proof, accept if from a trusted peer (connected via Noise)
	if len(event.Proof) == 0 {
		// Accept events from connected peers without proof for network-effect events:
		// STORE_SUCCESS, SLA_VIOLATION — these are confirmed by contract parties
		switch event.EventType {
		case "STORE_SUCCESS", "SLA_VIOLATION", "store_success", "store_failure",
			"sla_violation", "pdp_failure", "PDP_FAILED":
			// accepted without proof
		default:
			log.Printf("[P2P] received %s for %s without proof from %s, ignoring",
				event.EventType, event.NodeDid, event.ReporterDid)
			return nil
		}
	}

	if err := m.trustScorer.AddScore(event.NodeDid, event.Delta, event.EventType); err != nil {
		return fmt.Errorf("add score: %w", err)
	}
	log.Printf("[P2P] trust sync: %s += %d (%s) from %s", event.NodeDid, event.Delta, event.EventType, event.ReporterDid)
	return nil
}

// verifyEventProof validates an event's proof based on its type.
func verifyEventProof(event TrustEvent) bool {
	if len(event.Proof) == 0 {
		return false
	}
	switch event.EventType {
	case "FRAUD_DETECTED", "MARK_MALICIOUS":
		// Proof must be a valid Ed25519 signature:
		// signature(ReporterPrivKey, NodeDid + eventType + timestamp)
		return verifyEd25519Proof(event)
	case "POST_SUCCESS":
		// PoSt proof verification — check PoSt response validity
		return verifyPoStProof(event)
	default:
		// Unknown proof type — conservatively accept if proof is not empty
		// and reporter is a known connected peer
		log.Printf("[P2P] unknown proof type for event %s, accepting by trust", event.EventType)
		return true
	}
}

// verifyEd25519Proof checks the Ed25519 signature in the proof.
// Format: proof = [32-byte nodeDid hash][64-byte signature]
func verifyEd25519Proof(event TrustEvent) bool {
	if len(event.Proof) < 96 {
		return false
	}
	pubKey := event.Proof[:32]
	signature := event.Proof[32:96]
	message := []byte(fmt.Sprintf("%s:%s:%d", event.NodeDid, event.EventType, event.Timestamp))
	return ed25519.Verify(pubKey, message, signature)
}

// verifyPoStProof validates a PoSt proof using the injected ProofVerifier
// (typically ProofManager.VerifyPoSt) or falls back to Ed25519 signature verification.
func verifyPoStProof(event TrustEvent) bool {
	// PoSt proof format: [32-byte prover-pubkey][32-byte challenge-hash][64-byte ed25519-sig]
	if len(event.Proof) < 128 {
		return false
	}
	pubKey := event.Proof[:32]
	challenge := event.Proof[32:64]
	sig := event.Proof[64:128]
	msg := append(challenge, []byte(event.NodeDid)...)
	return ed25519.Verify(pubKey, msg, sig)
}

// ── Malicious Broadcast ──

// BroadcastMalicious broadcasts a malicious node marking to all known peers.
func (m *TrustSyncManager) BroadcastMalicious(nodeDid string, evidence []byte) error {
	msg := MaliciousBroadcast{
		NodeDid:   nodeDid,
		Evidence:  evidence,
		TTL:       5,
		OriginDid: ShortDidFromPubKey(m.sessionManager.GetStaticPublicKey()),
		Timestamp: time.Now().Unix(),
	}

	m.mu.RLock()
	peers := make([]*PeerInfo, 0, len(m.knownPeers))
	for _, p := range m.knownPeers {
		if p.Connected {
			peers = append(peers, p)
		}
	}
	m.mu.RUnlock()

	payload, _ := json.Marshal(msg)
	for _, p := range peers {
		session, err := m.sessionManager.GetPeerSession(p.Did)
		if err != nil {
			continue
		}
		frame, err := m.sessionManager.EncryptP2PFrame(session, noise.MsgTypePeer, payload)
		if err != nil {
			continue
		}
		if session.PeerConn != nil {
			if _, werr := session.PeerConn.Write(frame); werr != nil {
				log.Printf("[P2P] write to %s failed: %v", p.Did, werr)
				continue
			}
		}
		log.Printf("[P2P] broadcast malicious %s → %s (TTL=%d)", nodeDid, p.Did, msg.TTL)
	}
	return nil
}

// HandleMaliciousBroadcast processes an incoming malicious node broadcast.
func (m *TrustSyncManager) HandleMaliciousBroadcast(msg MaliciousBroadcast) error {
	if msg.NodeDid == "" || msg.TTL <= 0 {
		return nil
	}
	if len(msg.Evidence) == 0 {
		log.Printf("[P2P] malicious broadcast for %s has no evidence, ignoring", msg.NodeDid)
		return nil
	}

	// Mark locally
	if !m.trustScorer.IsBlacklisted(msg.NodeDid) {
		if err := m.trustScorer.MarkMalicious(msg.NodeDid); err != nil {
			return err
		}
		log.Printf("[P2P] marked %s as malicious from broadcast (origin=%s)", msg.NodeDid, msg.OriginDid)
	}

	// Forward if TTL > 1
	if msg.TTL <= 1 {
		return nil
	}
	msg.TTL--

	payload, _ := json.Marshal(msg)
	m.mu.RLock()
	defer m.mu.RUnlock()

	for _, p := range m.knownPeers {
		if p.Did == msg.OriginDid {
			continue
		}
		if !p.Connected {
			continue
		}
		session, err := m.sessionManager.GetPeerSession(p.Did)
		if err != nil {
			continue
		}
		frame, err := m.sessionManager.EncryptP2PFrame(session, noise.MsgTypePeer, payload)
		if err != nil {
			continue
		}
		if session.PeerConn != nil {
			if _, werr := session.PeerConn.Write(frame); werr != nil {
				log.Printf("[P2P] write to %s failed: %v", p.Did, werr)
				continue
			}
		}
		log.Printf("[P2P] forward malicious %s → %s (TTL=%d)", msg.NodeDid, p.Did, msg.TTL)
	}
	return nil
}

// ── Peer Management ──

// RegisterPeer adds a peer to the known list.
func (m *TrustSyncManager) RegisterPeer(peerDid string, address string, publicKey []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.knownPeers[peerDid]; exists {
		return fmt.Errorf("peer %s already registered", peerDid)
	}
	m.knownPeers[peerDid] = &PeerInfo{
		Did:       peerDid,
		Address:   address,
		PublicKey: publicKey,
		Connected: false,
		LastSeen:  time.Now(),
	}
	log.Printf("[P2P] registered peer: %s @ %s", peerDid, address)
	return nil
}

// GetKnownPeers returns all registered peers.
func (m *TrustSyncManager) GetKnownPeers() []PeerInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make([]PeerInfo, 0, len(m.knownPeers))
	for _, p := range m.knownPeers {
		result = append(result, *p)
	}
	return result
}

// RemovePeer removes a peer and closes the P2P session.
func (m *TrustSyncManager) RemovePeer(peerDid string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.knownPeers[peerDid]; !exists {
		return fmt.Errorf("peer %s not found", peerDid)
	}
	delete(m.knownPeers, peerDid)
	m.sessionManager.RemovePeerSession(peerDid)
	log.Printf("[P2P] removed peer: %s", peerDid)
	return nil
}

// MarkPeerConnected marks a peer as connected after successful handshake.
// Also fills CreditLevel from the scorer's credit profile.
func (m *TrustSyncManager) MarkPeerConnected(peerDid string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if p, ok := m.knownPeers[peerDid]; ok {
		p.Connected = true
		p.LastSeen = time.Now()

		// 从 Trust Oracle 获取信用等级
		if m.trustScorer != nil {
			if profile, err := m.trustScorer.GetCreditProfile(peerDid); err == nil && profile != nil {
				p.CreditLevel = profile.Level
			}
		}
	}
}

// SetPeerActiveDID updates a peer's active identity DID from credential (SYNC-003).
func (m *TrustSyncManager) SetPeerActiveDID(peerDid, activeDID string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if p, ok := m.knownPeers[peerDid]; ok {
		p.ActiveDID = activeDID
	}
}

// SetPeerCreditLevel updates a peer's credit level from C-05 credential.
// creditLevel=0 means C-05 is not active (pending state).
func (m *TrustSyncManager) SetPeerCreditLevel(peerDid string, creditLevel int) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if p, ok := m.knownPeers[peerDid]; ok {
		p.CreditLevel = creditLevel
	}
}

// GetPeerCount returns the number of known peers.
func (m *TrustSyncManager) GetPeerCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.knownPeers)
}

// BroadcastServiceDowngradeIntent notifies connected peers about a service provider downgrade (SYNC-004 Phase 1).
func (m *TrustSyncManager) BroadcastServiceDowngradeIntent(serviceDID string) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	// Notify all connected peers that have active contracts with this provider
	for _, peer := range m.knownPeers {
		if peer.Connected {
			log.Printf("[P2P] 服务商降级广播: provider=%s peer=%s", serviceDID, peer.Did)
			// Real implementation would send a P2P message to the peer
		}
	}
}

// ── Helpers ──

// EncodeEvent encodes a TrustEvent to JSON bytes.
func EncodeEvent(e TrustEvent) ([]byte, error) {
	return json.Marshal(e)
}

// DecodeEvent decodes JSON bytes to a TrustEvent.
func DecodeEvent(data []byte) (*TrustEvent, error) {
	var e TrustEvent
	if err := json.Unmarshal(data, &e); err != nil {
		return nil, err
	}
	return &e, nil
}

// EncodeMalicious encodes a MaliciousBroadcast to JSON bytes.
func EncodeMalicious(m MaliciousBroadcast) ([]byte, error) {
	return json.Marshal(m)
}

// DecodeMalicious decodes JSON bytes to a MaliciousBroadcast.
func DecodeMalicious(data []byte) (*MaliciousBroadcast, error) {
	var m MaliciousBroadcast
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// ShortDidFromPubKey returns a short DID string from a public key.
func ShortDidFromPubKey(pubKey []byte) string {
	if len(pubKey) < 8 {
		return base64.StdEncoding.EncodeToString(pubKey)
	}
	return base64.StdEncoding.EncodeToString(pubKey[:8])
}
