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

	resp := gin.H{
		"status":    "alive",
		"version":   "0.1.0",
		"timestamp": time.Now().Unix(),
		"publicKey": pubKey,
		"did":       nodeDid,
	}

	// 添加信用等级/经验 (从 scorer + binding 提取)
	if s.deps.Scorer != nil {
		did := "self"
		if s.deps.BindingManager != nil {
			did = s.deps.BindingManager.GetBoundDid()
		}
		if did == "" {
			did = "self"
		}
		if profile, err := s.deps.Scorer.GetCreditProfile(did); err == nil && profile != nil {
			resp["creditLevel"] = profile.Level
			resp["creditExperience"] = profile.Experience
		} else {
			resp["creditLevel"] = 0
			resp["creditExperience"] = 0
		}
	}

	// 如果模型已加载，附上模型名
	if s.deps.ModelMgr != nil {
		info := s.deps.ModelMgr.GetModelInfo()
		if info.Loaded && info.Name != "" {
			resp["model"] = info.Name
		}
	}

	c.JSON(http.StatusOK, resp)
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
