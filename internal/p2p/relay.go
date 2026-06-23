// Package p2p · 中继兜底 (Phase 3)
//
// 通信双方从 DHT 查询可用中继，自主选择，中继仅转发加密包。
// 不存在"默认中继"——必须用户自主选择。
// 流量保护：中继包大小固定填充，单用户速率限制。
package p2p

import (
	"crypto/rand"
	"fmt"
	"log"
	"net"
	"sync"
	"time"
)

// ── Relay Constants ──

const (
	maxRelayPerNode    = 3               // 每节点最多同时使用 3 个中继
	relayPacketSize    = 1400            // 固定填充大小（MTU-safe）
	relayRateLimit     = 100             // 每秒最多消息数
	relayRateWindow    = 1 * time.Second
	relayBufferTimeout = 30 * time.Second // 中继缓冲超时
)

// ── Relay Entry ──

// RelayEntry a relay node discovered via DHT.
type RelayEntry struct {
	RelayDID    string  `json:"relay_did"`
	Address     string  `json:"address"`     // host:port
	Region      string  `json:"region"`
	LoadFactor  float64 `json:"load_factor"`  // 0.0-1.0, lower is better
	LastSeen    int64   `json:"last_seen"`
}

// ── Relay Manager ──

// RelayManager handles relay selection and encrypted forwarding.
type RelayManager struct {
	mu          sync.RWMutex
	activeRelays []*activeRelay
	maxRelays   int
	rateBucket  map[string]*rateLimiter // peerDID → limiter
}

type activeRelay struct {
	entry    RelayEntry
	conn     net.Conn
	usedAt   time.Time
}

type rateLimiter struct {
	count     int
	window    time.Duration
	lastReset time.Time
}

// NewRelayManager creates a relay manager.
func NewRelayManager() *RelayManager {
	return &RelayManager{
		maxRelays:  maxRelayPerNode,
		rateBucket: make(map[string]*rateLimiter),
	}
}

// ── Relay Selection ──

// SelectRelays picks up to maxRelayPerNode relays from DHT results.
// User must confirm the selection via the Android UI.
func (rm *RelayManager) SelectRelays(candidates []RelayEntry) []RelayEntry {
	rm.mu.Lock()
	defer rm.mu.Unlock()

	// Sort by load factor ascending (least loaded first)
	sorted := make([]RelayEntry, len(candidates))
	copy(sorted, candidates)
	for i := 0; i < len(sorted); i++ {
		for j := i + 1; j < len(sorted); j++ {
			if sorted[j].LoadFactor < sorted[i].LoadFactor {
				sorted[i], sorted[j] = sorted[j], sorted[i]
			}
		}
	}

	count := len(sorted)
	if count > rm.maxRelays {
		count = rm.maxRelays
	}

	selection := sorted[:count]
	log.Printf("[Relay] 选中 %d 个中继节点", count)
	for i, r := range selection {
		log.Printf("[Relay]   [%d] %s @ %s (load=%.2f)", i, r.RelayDID, r.Address, r.LoadFactor)
	}
	return selection
}

// ConnectRelay establishes a TCP connection to the relay.
func (rm *RelayManager) ConnectRelay(entry RelayEntry) error {
	rm.mu.Lock()
	defer rm.mu.Unlock()

	if len(rm.activeRelays) >= rm.maxRelays {
		return fmt.Errorf("max relays (%d) reached", rm.maxRelays)
	}

	conn, err := net.DialTimeout("tcp", entry.Address, 10*time.Second)
	if err != nil {
		return fmt.Errorf("connect relay %s: %w", entry.RelayDID, err)
	}

	rm.activeRelays = append(rm.activeRelays, &activeRelay{
		entry:  entry,
		conn:   conn,
		usedAt: time.Now(),
	})

	log.Printf("[Relay] 已连接中继: %s @ %s", entry.RelayDID, entry.Address)
	return nil
}

// ── Encrypted Forwarding ──

// RelayPacket represents an encrypted packet forwarded through a relay.
type RelayPacket struct {
	FromPeer    string `json:"from_peer"`
	ToPeer      string `json:"to_peer"`
	EncryptedPayload []byte `json:"encrypted_payload"` // ChaCha20-Poly1305 encrypted
	Nonce       []byte `json:"nonce"`
	SequenceNum uint64 `json:"sequence_num"`            // anti-replay
}

// ForwardViaRelay sends an encrypted packet through all active relays.
// The relay never sees the plaintext — only the encrypted payload.
func (rm *RelayManager) ForwardViaRelay(fromPeer, toPeer string, encryptedPayload, nonce []byte, seqNum uint64) error {
	rm.mu.RLock()
	defer rm.mu.RUnlock()

	if len(rm.activeRelays) == 0 {
		return fmt.Errorf("no active relays")
	}

	// Rate limit check
	if !rm.checkRateLimit(fromPeer) {
		return fmt.Errorf("rate limit exceeded for %s", fromPeer)
	}

	// Pad to fixed size
	padded := padToSize(encryptedPayload, relayPacketSize)

	pkt := RelayPacket{
		FromPeer:    fromPeer,
		ToPeer:      toPeer,
		EncryptedPayload: padded,
		Nonce:       nonce,
		SequenceNum: seqNum,
	}

	// Send through first available relay
	for _, ar := range rm.activeRelays {
		sendErr := rm.sendPacket(ar, &pkt)
		if sendErr == nil {
			ar.usedAt = time.Now()
			return nil
		}
		log.Printf("[Relay] send via %s failed: %v", ar.entry.RelayDID, sendErr)
	}

	return fmt.Errorf("all %d relays failed", len(rm.activeRelays))
}

func (rm *RelayManager) sendPacket(ar *activeRelay, pkt *RelayPacket) error {
	ar.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	// In production: serialized as JSON or protobuf
	data := []byte(fmt.Sprintf("%s|%s|%d", pkt.FromPeer, pkt.ToPeer, pkt.SequenceNum))
	_, err := ar.conn.Write(append(data, pkt.EncryptedPayload...))
	return err
}

// ReceiveFromRelay reads a relayed packet from a relay connection.
func (rm *RelayManager) ReceiveFromRelay(relayDID string, bufSize int) (*RelayPacket, error) {
	rm.mu.RLock()
	defer rm.mu.RUnlock()

	for _, ar := range rm.activeRelays {
		if ar.entry.RelayDID == relayDID {
			ar.conn.SetReadDeadline(time.Now().Add(relayBufferTimeout))
			buf := make([]byte, bufSize)
			n, err := ar.conn.Read(buf)
			if err != nil {
				return nil, err
			}
			_ = n
			// Parse and return; simplified here
			return &RelayPacket{}, nil
		}
	}
	return nil, fmt.Errorf("relay %s not connected", relayDID)
}

// ── Rate Limiting ──

func (rm *RelayManager) checkRateLimit(peerDID string) bool {
	now := time.Now()
	rl, ok := rm.rateBucket[peerDID]
	if !ok || now.Sub(rl.lastReset) > relayRateWindow {
		rm.rateBucket[peerDID] = &rateLimiter{
			count:     1,
			window:    relayRateWindow,
			lastReset: now,
		}
		return true
	}
	if rl.count >= relayRateLimit {
		return false
	}
	rl.count++
	return true
}

// ── Cleanup ──

// CloseRelay disconnects a specific relay.
func (rm *RelayManager) CloseRelay(relayDID string) {
	rm.mu.Lock()
	defer rm.mu.Unlock()

	for i, ar := range rm.activeRelays {
		if ar.entry.RelayDID == relayDID {
			ar.conn.Close()
			rm.activeRelays = append(rm.activeRelays[:i], rm.activeRelays[i+1:]...)
			log.Printf("[Relay] 已断开中继: %s", relayDID)
			return
		}
	}
}

// CloseAll disconnects all relays.
func (rm *RelayManager) CloseAll() {
	rm.mu.Lock()
	defer rm.mu.Unlock()

	for _, ar := range rm.activeRelays {
		ar.conn.Close()
	}
	rm.activeRelays = nil
	log.Printf("[Relay] 所有中继已断开")
}

// ── Helpers ──

func padToSize(data []byte, size int) []byte {
	if len(data) >= size {
		return data[:size]
	}
	padded := make([]byte, size)
	copy(padded, data)
	rand.Read(padded[len(data):]) // random padding
	return padded
}
