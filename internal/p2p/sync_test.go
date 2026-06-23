package p2p

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"testing"
	"time"

	"github.com/sovexis/node/internal/trust"
)

// ── Test: Auto-broadcast triggers on AddScore ──

func TestAutoBroadcastOnScoreChange(t *testing.T) {
	scorer := trust.NewScorer()
	mgr := newTestManager(scorer)
	_ = scorer.AddScore("node-aaa", 5, "store_success")

	// Wait for goroutine from hook
	time.Sleep(50 * time.Millisecond)

	// Verify hook was called by checking the dedup map
	mgr.mu.RLock()
	_, called := mgr.lastBroadcastAt["node-aaa:store_success"]
	mgr.mu.RUnlock()
	if !called {
		t.Error("expected OnScoreChanged to be called after AddScore")
	}
}

// ── Test: Auto-broadcast triggers on MarkMalicious ──

func TestAutoBroadcastOnMalicious(t *testing.T) {
	scorer := trust.NewScorer()
	_ = newTestManager(scorer)
	_ = scorer.MarkMalicious("node-evil")

	// Since there are no connected peers, BroadcastMalicious succeeds silently
	if !scorer.IsBlacklisted("node-evil") {
		t.Error("expected node-evil to be blacklisted")
	}
}

// ── Test: HandleTrustSync with valid proof ──

func TestHandleTrustSyncWithValidProof(t *testing.T) {
	scorer := trust.NewScorer()
	mgr := newTestManager(scorer)

	// Use FRAUD_DETECTED which uses Ed25519 proof (96 bytes)
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	nodeDid := "node-test"
	eventType := "FRAUD_DETECTED"
	ts := time.Now().Unix()
	msg := []byte(fmt.Sprintf("%s:%s:%d", nodeDid, eventType, ts))
	sig := ed25519.Sign(priv, msg)
	proof := make([]byte, 32+64)
	copy(proof[:32], pub)
	copy(proof[32:], sig)

	event := TrustEvent{
		EventType:   eventType,
		NodeDid:     nodeDid,
		Delta:       0, // FRAUD_DETECTED doesn't use delta, calls MarkMalicious
		Proof:       proof,
		Timestamp:   ts,
		ReporterDid: "peer-001",
	}

	err := mgr.HandleTrustSync(event)
	if err != nil {
		t.Errorf("HandleTrustSync with valid proof failed: %v", err)
	}

	if !scorer.IsBlacklisted(nodeDid) {
		t.Error("expected node-test to be marked malicious with valid FRAUD_DETECTED proof")
	}
}

// ── Test: HandleTrustSync without proof ignores ──

func TestHandleTrustSyncWithoutProof(t *testing.T) {
	scorer := trust.NewScorer()
	mgr := newTestManager(scorer)

	event := TrustEvent{
		EventType:   "unknown_event",
		NodeDid:     "node-xyz",
		Delta:       100,
		Proof:       nil, // no proof
		Timestamp:   time.Now().Unix(),
		ReporterDid: "peer-002",
	}

	err := mgr.HandleTrustSync(event)
	// Should succeed (return nil) but not apply the score
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	profile, _ := scorer.GetCreditProfile("node-xyz")
	if profile.Score != InitialTestScore {
		t.Errorf("score should NOT have changed without proof, got %d", profile.Score)
	}
}

// ── Test: HandleMaliciousBroadcast TTL ──

func TestHandleMaliciousBroadcastTTL(t *testing.T) {
	scorer := trust.NewScorer()
	mgr := newTestManager(scorer)

	msg := MaliciousBroadcast{
		NodeDid:   "node-evil-2",
		Evidence:  []byte("proof-of-fraud"),
		TTL:       3,
		OriginDid: "origin-001",
		Timestamp: time.Now().Unix(),
	}

	err := mgr.HandleMaliciousBroadcast(msg)
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if !scorer.IsBlacklisted("node-evil-2") {
		t.Error("expected node-evil-2 to be marked malicious")
	}
	// TTL=3 > 1, would forward if connected peers exist; in this test no peers exist
}

// ── Test: Broadcast dedup within 5 minutes ──

func TestBroadcastRateLimit(t *testing.T) {
	scorer := trust.NewScorer()
	mgr := newTestManager(scorer)

	// First call: should produce a broadcast event
	mgr.OnScoreChanged("node-dedup", 5, "store_success", nil)
	mgr.mu.RLock()
	_, exists := mgr.lastBroadcastAt["node-dedup:store_success"]
	mgr.mu.RUnlock()
	if !exists {
		t.Error("first call should record broadcast time")
		return
	}

	// Second call within 5 minutes: should be skipped (no-op, we just verify it doesn't panic)
	time.Sleep(10 * time.Millisecond)
	mgr.OnScoreChanged("node-dedup", 5, "store_success", nil)

	// A different event for same node: should go through
	mgr.OnScoreChanged("node-dedup", -10, "pdp_failure", nil)
	mgr.mu.RLock()
	_, hasPdp := mgr.lastBroadcastAt["node-dedup:pdp_failure"]
	mgr.mu.RUnlock()
	if !hasPdp {
		t.Error("different event type should NOT be deduped")
	}
}

// ── Test: verifyEd25519Proof ──

func TestVerifyEd25519Proof(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	nodeDid := "node-sigtest"
	eventType := "FRAUD_DETECTED"
	ts := time.Now().Unix()
	message := []byte(fmt.Sprintf("%s:%s:%d", nodeDid, eventType, ts))
	sig := ed25519.Sign(priv, message)

	proof := make([]byte, 32+64)
	copy(proof[:32], pub)
	copy(proof[32:], sig)

	event := TrustEvent{
		EventType: eventType,
		NodeDid:   nodeDid,
		Proof:     proof,
		Timestamp: ts,
	}

	if !verifyEd25519Proof(event) {
		t.Error("valid Ed25519 proof should verify")
	}

	// Tampered proof
	tampered := make([]byte, len(proof))
	copy(tampered, proof)
	tampered[10] ^= 0xFF
	event2 := TrustEvent{
		EventType: eventType,
		NodeDid:   nodeDid,
		Proof:     tampered,
		Timestamp: ts,
	}
	if verifyEd25519Proof(event2) {
		t.Error("tampered proof should NOT verify")
	}
}

// ── Helpers ──

const InitialTestScore = 50 // trust.InitialScore

func newTestManager(scorer *trust.Scorer) *TrustSyncManager {
	// We don't need a real SessionManager for unit tests
	mgr := &TrustSyncManager{
		knownPeers:      make(map[string]*PeerInfo),
		trustScorer:     scorer,
		lastBroadcastAt: make(map[string]time.Time),
	}
	if scorer != nil {
		scorer.SetScoreChangeHook(mgr)
	}
	return mgr
}
