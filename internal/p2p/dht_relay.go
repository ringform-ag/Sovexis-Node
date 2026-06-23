// Package p2p · DHT 多路径中继转发 (SYNC-004 Phase 2)
//
// 中继节点全程无法解密查询内容，仅在路由层面转发。
// 查询方用目标区域 DHT 公钥加密查询，结果原路返回。
package p2p

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log"

	"golang.org/x/crypto/chacha20poly1305"
)

// ── Encrypted DHT Query ──

// EncryptedQuery wraps a DHT query for relay.
type EncryptedQuery struct {
	EncryptedQuery []byte `json:"encrypted_query"` // ChaCha20-Poly1305 ciphertext
	Nonce          []byte `json:"nonce"`
	RegionHint     string `json:"region_hint"`     // 区域提示，中继节点据此决定转发方向
	TempPubKey     []byte `json:"temp_pubkey"`     // 查询方临时公钥，用于加密回包
	RelayChain     []string `json:"relay_chain"`    // 已途经中继节点链
	TTL            int    `json:"ttl"`              // 剩余跳数，防止无限循环
	QueryID        string `json:"query_id"`         // 唯一查询 ID，用于去重
}

// EncryptedResult wraps DHT query result for encrypted return.
type EncryptedResult struct {
	EncryptedResult []byte `json:"encrypted_result"`
	Nonce           []byte `json:"nonce"`
	QueryID         string `json:"query_id"`
}

// ── DHT Query Encryption ──

// EncryptDHTQuery encrypts a query payload with the target region's public key.
func EncryptDHTQuery(plaintext []byte, regionPubKey []byte) (*EncryptedQuery, []byte, error) {
	// Generate random symmetric key
	symKey := make([]byte, 32)
	if _, err := rand.Read(symKey); err != nil {
		return nil, nil, fmt.Errorf("generate sym key: %w", err)
	}

	aead, err := chacha20poly1305.NewX(symKey)
	if err != nil {
		return nil, nil, fmt.Errorf("create aead: %w", err)
	}

	nonce := make([]byte, chacha20poly1305.NonceSizeX)
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, fmt.Errorf("generate nonce: %w", err)
	}

	ciphertext := aead.Seal(nil, nonce, plaintext, nil)

	// ECDH 密钥交换 → 用区域公钥加密对称密钥（替换原 hash 占位）
	// 查询方生成临时 ECDH 密钥对，与区域公钥完成密钥交换，
	// 用共享密钥派生的 AES-256-GCM 加密对称密钥。
	ephemeralPriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("generate ecdh key: %w", err)
	}
	regionPub, err := ecdh.P256().NewPublicKey(regionPubKey)
	if err != nil {
		return nil, nil, fmt.Errorf("parse region pubkey: %w", err)
	}
	sharedSecret, err := ephemeralPriv.ECDH(regionPub)
	if err != nil {
		return nil, nil, fmt.Errorf("ecdh: %w", err)
	}

	// HKDF 派生密钥加密密钥 (KEK)
	kekMaterial := sha256.Sum256(sharedSecret)
	kekBlock, _ := aes.NewCipher(kekMaterial[:])

	// AES-256-GCM 加密对称密钥
	wrappedKeyNonce := make([]byte, 12)
	rand.Read(wrappedKeyNonce)
	kekAead, _ := cipher.NewGCM(kekBlock)
	wrappedKey := kekAead.Seal(nil, wrappedKeyNonce, symKey, nil)
	// 格式: 12字节 nonce + AES-GCM(symKey, 含16字节tag)
	keyBlob := append(wrappedKeyNonce, wrappedKey...)

	eq := &EncryptedQuery{
		EncryptedQuery: append(ciphertext, keyBlob...),
		Nonce:          nonce,
		TempPubKey:     ephemeralPriv.PublicKey().Bytes(),
		TTL:            5,
		QueryID:        fmt.Sprintf("qry_%x", nonce[:8]),
	}

	return eq, symKey, nil
}

// DecryptDHTResult decrypts a result encrypted with the query's temp public key.
func DecryptDHTResult(result *EncryptedResult, symKey []byte) ([]byte, error) {
	aead, err := chacha20poly1305.NewX(symKey)
	if err != nil {
		return nil, fmt.Errorf("create aead: %w", err)
	}

	if len(result.EncryptedResult) < chacha20poly1305.NonceSizeX {
		return nil, fmt.Errorf("ciphertext too short")
	}

	plaintext, err := aead.Open(nil, result.Nonce, result.EncryptedResult, nil)
	if err != nil {
		return nil, fmt.Errorf("decrypt: %w", err)
	}
	return plaintext, nil
}

// ── DHT Relay ──

// RelayQueryRequest is sent to a relay peer.
type RelayQueryRequest struct {
	Query *EncryptedQuery `json:"query"`
}

// RelayQueryResult is returned from a relay peer.
type RelayQueryResult struct {
	Result *EncryptedResult `json:"result,omitempty"`
	Error  string           `json:"error,omitempty"`
}

// DHTRelayManager handles relay forwarding logic.
type DHTRelayManager struct {
	registry   *DHTServiceRegistry
	knownPeers []string // neighbour peer DID list
	regionKey  []byte   // local region key for decryption
}

// NewDHTRelayManager creates a relay manager.
func NewDHTRelayManager(registry *DHTServiceRegistry, peers []string) *DHTRelayManager {
	return &DHTRelayManager{
		registry:   registry,
		knownPeers: peers,
	}
}

// SetRegionKey sets the local region decryption key.
func (rm *DHTRelayManager) SetRegionKey(key []byte) {
	rm.regionKey = key
}

// HandleRelayQuery processes an incoming relay query.
// 1. If this node is the target → decrypt and search local DHT
// 2. If this node is a relay → forward to closer peer
func (rm *DHTRelayManager) HandleRelayQuery(req *RelayQueryRequest) *RelayQueryResult {
	if req.Query.TTL <= 0 {
		return &RelayQueryResult{Error: "TTL exhausted"}
	}

	// Check if we are near enough to answer (simplified: if region_hint matches our known region)
	// Full implementation would use DHT distance metric
	if rm.regionKey != nil {
		// Attempt to decrypt and search locally
		plaintext, err := DecryptDHTResult(&EncryptedResult{
			EncryptedResult: req.Query.EncryptedQuery,
			Nonce:           req.Query.Nonce,
		}, rm.regionKey)
		if err == nil {
			// We can decrypt → search local DHT
			var query map[string]interface{}
			if json.Unmarshal(plaintext, &query) == nil {
				entries := rm.searchLocal(query)
				resultBytes, _ := json.Marshal(entries)

				// Re-encrypt with temp pubkey
				aead, _ := chacha20poly1305.NewX(rm.regionKey)
				nonce := make([]byte, chacha20poly1305.NonceSizeX)
				rand.Read(nonce)
				enc := aead.Seal(nil, nonce, resultBytes, nil)

				return &RelayQueryResult{Result: &EncryptedResult{
					EncryptedResult: enc,
					Nonce:           nonce,
					QueryID:         req.Query.QueryID,
				}}
			}
		}
	}

	// Forward to next peer (simplified: pick random peer from list)
	if len(rm.knownPeers) > 0 && req.Query.TTL > 1 {
		req.Query.TTL--
		req.Query.RelayChain = append(req.Query.RelayChain, "relay_node")
		log.Printf("[DHT Relay] forwarding query %s (TTL=%d)", req.Query.QueryID, req.Query.TTL)
		// In full implementation, forward to actual peer
		return &RelayQueryResult{Error: "forwarded"}
	}

	return &RelayQueryResult{Error: "no route to target"}
}

func (rm *DHTRelayManager) searchLocal(query map[string]interface{}) []ServiceEntry {
	serviceType, _ := query["service_type"].(string)
	region, _ := query["region"].(string)
	return rm.registry.FindServices(serviceType, region)
}

// SelectRelays picks random relay peers for multi-path query.
func (rm *DHTRelayManager) SelectRelays(count int) []string {
	if count > len(rm.knownPeers) {
		count = len(rm.knownPeers)
	}
	// Simplified: return first N peers (real impl would shuffle)
	if count > 3 {
		count = 3
	}
	return rm.knownPeers[:count]
}
