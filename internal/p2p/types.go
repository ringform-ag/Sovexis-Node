// Package p2p provides peer-to-peer trust sync and malicious node broadcast
// on top of Phase 0 Noise P2P channels.
package p2p

import "time"

// TrustEvent a trust score change event shared between peers.
type TrustEvent struct {
	EventType   string `json:"eventType"`   // PDP_FAILED, POST_SUCCESS, STORE_SUCCESS, SLA_VIOLATION, FRAUD_DETECTED, MARK_MALICIOUS
	NodeDid     string `json:"nodeDid"`     // the node being scored
	Delta       int    `json:"delta"`       // score change amount
	Proof       []byte `json:"proof"`       // verifiable proof (HMAC chain, PoSt response, etc.)
	Timestamp   int64  `json:"timestamp"`   // unix epoch
	ReporterDid string `json:"reporterDid"` // DID of the reporting peer
}

// MaliciousBroadcast sent to all known peers when a node is marked malicious.
type MaliciousBroadcast struct {
	NodeDid   string `json:"nodeDid"`   // the malicious node DID
	Evidence  []byte `json:"evidence"`  // verifiable evidence (failed proof records, complaints)
	TTL       int    `json:"ttl"`       // remaining hop count (max 5)
	OriginDid string `json:"originDid"` // DID of the peer that first reported
	Timestamp int64  `json:"timestamp"` // unix epoch
}

// PeerInfo describes a known P2P peer.
type PeerInfo struct {
	Did               string    `json:"did"`
	Address           string    `json:"address"`
	PublicKey         []byte    `json:"publicKey"`
	Connected         bool      `json:"connected"`
	LastSeen          time.Time `json:"lastSeen"`
	ActiveDID         string    `json:"activeDid,omitempty"`         // SYNC-003: 活跃身份 DID
	IsServiceProvider bool      `json:"isServiceProvider,omitempty"` // SYNC-004: 服务商标记
	ServiceTypes      []string  `json:"serviceTypes,omitempty"`      // SYNC-004: 服务类型
	CreditLevel       int       `json:"creditLevel,omitempty"`       // 从 C-05 凭证提取的 trust_level；C-05 不存在则为 0
	CreditStatus      string    `json:"creditStatus,omitempty"`      // "active" | "pending" | "suspended" | "malicious"
}
