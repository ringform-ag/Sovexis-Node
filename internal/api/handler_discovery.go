package api

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// ── mDNS 发现处理器 ──

func (s *Server) handleDiscoveryNodes(c *gin.Context) {
	if s.deps.Discovery == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "discovery not initialized"})
		return
	}

	peers := s.deps.Discovery.GetPeers()

	type PeerResponse struct {
		Hostname string `json:"hostname"`
		IP       string `json:"ip"`
		Port     int    `json:"port"`
		DID      string `json:"did"`
		Version  string `json:"version"`
		SeenAt   int64  `json:"seenAt"`
	}

	response := make([]PeerResponse, 0, len(peers))
	for _, peer := range peers {
		response = append(response, PeerResponse{
			Hostname: peer.Hostname,
			IP:       peer.IP.String(),
			Port:     peer.Port,
			DID:      peer.DID,
			Version:  peer.Version,
			SeenAt:   peer.SeenAt.Unix(),
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"nodes": response,
		"count": len(response),
	})
}
