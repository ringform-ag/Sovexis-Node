package api

import (
	"encoding/base64"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/sovexis/node/internal/p2p"
)

// ── P2.0 Node Gateway P2P Sync ──

type syncTrustRequest struct {
	EventType   string `json:"eventType" binding:"required"`
	NodeDid     string `json:"nodeDid" binding:"required"`
	Delta       int    `json:"delta" binding:"required"`
	Proof       string `json:"proof,omitempty"`
	ReporterDid string `json:"reporterDid" binding:"required"`
}

type broadcastMaliciousRequest struct {
	NodeDid  string `json:"nodeDid" binding:"required"`
	Evidence string `json:"evidence" binding:"required"`
	TTL      int    `json:"ttl"`
	OriginDid string `json:"originDid"`
}

// handleP2PSyncTrust POST /p2p/sync/trust
func (s *Server) handleP2PSyncTrust(c *gin.Context) {
	if s.deps.TrustSyncMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "P2P sync not initialized"})
		return
	}

	var req syncTrustRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request: " + err.Error()})
		return
	}

	var proof []byte
	if req.Proof != "" {
		var err error
		proof, err = base64.StdEncoding.DecodeString(req.Proof)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid proof encoding"})
			return
		}
	}

	event := p2p.TrustEvent{
		EventType:   req.EventType,
		NodeDid:     req.NodeDid,
		Delta:       req.Delta,
		Proof:       proof,
		ReporterDid: req.ReporterDid,
	}

	if err := s.deps.TrustSyncMgr.HandleTrustSync(event); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "synced"})
}

// handleP2PBroadcastMalicious POST /p2p/broadcast/malicious
func (s *Server) handleP2PBroadcastMalicious(c *gin.Context) {
	if s.deps.TrustSyncMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "P2P sync not initialized"})
		return
	}

	var req broadcastMaliciousRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request: " + err.Error()})
		return
	}

	evidence, err := base64.StdEncoding.DecodeString(req.Evidence)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid evidence encoding"})
		return
	}

	ttl := req.TTL
	if ttl <= 0 {
		ttl = 5
	}

	msg := p2p.MaliciousBroadcast{
		NodeDid:   req.NodeDid,
		Evidence:  evidence,
		TTL:       ttl,
		OriginDid: req.OriginDid,
	}

	if err := s.deps.TrustSyncMgr.HandleMaliciousBroadcast(msg); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "broadcast_received"})
}

type registerPeerRequest struct {
	PeerDid   string `json:"peerDid" binding:"required"`
	Address   string `json:"address" binding:"required"`
	PublicKey string `json:"publicKey" binding:"required"`
}

// handleP2PPeers GET /p2p/peers
func (s *Server) handleP2PPeers(c *gin.Context) {
	if s.deps.TrustSyncMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "P2P sync not initialized"})
		return
	}

	peers := s.deps.TrustSyncMgr.GetKnownPeers()
	list := make([]gin.H, 0, len(peers))
	for _, p := range peers {
		list = append(list, gin.H{
			"did":       p.Did,
			"address":   p.Address,
			"connected": p.Connected,
			"lastSeen":  p.LastSeen.Unix(),
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"peers": list,
		"count": len(list),
	})
}

// handleP2PPeersRegister POST /p2p/peers/register
func (s *Server) handleP2PPeersRegister(c *gin.Context) {
	if s.deps.TrustSyncMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "P2P sync not initialized"})
		return
	}

	var req registerPeerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request: " + err.Error()})
		return
	}

	pubKey, err := base64.StdEncoding.DecodeString(req.PublicKey)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid public key"})
		return
	}

	if err := s.deps.TrustSyncMgr.RegisterPeer(req.PeerDid, req.Address, pubKey); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "registered", "peerDid": req.PeerDid})
}

type removePeerRequest struct {
	PeerDid string `json:"peerDid" binding:"required"`
}

// handleP2PPeersRemove POST /p2p/peers/remove
func (s *Server) handleP2PPeersRemove(c *gin.Context) {
	if s.deps.TrustSyncMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "P2P sync not initialized"})
		return
	}

	var req removePeerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request: " + err.Error()})
		return
	}

	if err := s.deps.TrustSyncMgr.RemovePeer(req.PeerDid); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "removed", "peerDid": req.PeerDid})
}
