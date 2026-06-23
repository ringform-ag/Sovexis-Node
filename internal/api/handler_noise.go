package api

import (
	"encoding/base64"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
)

// ── Noise 握手类型 ──

type HandshakeRequest struct {
	PeerPublicKey string `json:"peerPublicKey"`
}

type HandshakeResponse struct {
	SessionID       string `json:"sessionID"`
	ResponderPubKey string `json:"responderPubKey"`
}

// ── Noise IK 握手 ──

func (s *Server) handleNoiseHandshake(c *gin.Context) {
	var req HandshakeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}

	pubKey, err := base64.StdEncoding.DecodeString(req.PeerPublicKey)
	if err != nil || len(pubKey) != 32 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid public key"})
		return
	}

	session, err := s.deps.NoiseManager.AcceptHandshake(pubKey)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("handshake failed: %v", err)})
		return
	}

	c.JSON(http.StatusOK, HandshakeResponse{
		SessionID:       session.SessionID,
		ResponderPubKey: base64.StdEncoding.EncodeToString(s.deps.NoiseManager.GetStaticPublicKey()),
	})
}
