package api

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// ── 健康检查 ──

func (s *Server) handleLiveness(c *gin.Context) {
	pubKey := base64.StdEncoding.EncodeToString(s.deps.NoiseManager.GetStaticPublicKey())
	nodeDid := "node:" + hexSha256(pubKey)[:16]
	c.JSON(http.StatusOK, gin.H{
		"status":    "alive",
		"version":   "0.1.0",
		"timestamp": time.Now().Unix(),
		"publicKey": pubKey,
		"did":       nodeDid,
	})
}

func (s *Server) handleReadiness(c *gin.Context) {
	if s.deps.Storage == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"status": "not_ready", "reason": "storage not initialized"})
		return
	}
	if s.deps.NoiseManager == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"status": "not_ready", "reason": "noise not initialized"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"status":    "ready",
		"version":   "0.1.0",
		"timestamp": time.Now().Unix(),
	})
}

func hexSha256(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}
