package api

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/sovexis/node/internal/node"
)

// ── P1.2 Binding Lifecycle ──

type verifyBindingRequest struct {
	Challenge string `json:"challenge" binding:"required"`
	Response  string `json:"response" binding:"required"`
	DeviceDid string `json:"deviceDid,omitempty"`
}

type verifyBindingResponse struct {
	Verified bool   `json:"verified"`
	Status   string `json:"status"`
}

type resetBindingRequest struct {
	AdminPassword string `json:"adminPassword" binding:"required"`
}

// handleBindingVerify POST /binding/verify
func (s *Server) handleBindingVerify(c *gin.Context) {
	if s.deps.BindingManager == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "binding manager not initialized"})
		return
	}

	var req verifyBindingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request: " + err.Error()})
		return
	}

	challenge, err := base64.StdEncoding.DecodeString(req.Challenge)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid challenge encoding"})
		return
	}
	response, err := base64.StdEncoding.DecodeString(req.Response)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid response encoding"})
		return
	}

	verified, err := s.deps.BindingManager.VerifyBinding(challenge, response)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// Queue pending binding — requires GUI confirmation, no auto-bind
	if verified && s.deps.BindingManager.GetBoundDid() == "" {
		req := s.deps.BindingManager.QueueBinding(req.DeviceDid)
		log.Printf("[Binding] 绑定请求已入队: %s (device=%s)", req.RequestID, req.DeviceDid)
		if s.deps.SecureLogger != nil {
			s.deps.SecureLogger.Info("binding", fmt.Sprintf("pending request %s from device %s", req.RequestID, req.DeviceDid))
		}
		c.JSON(http.StatusOK, gin.H{
			"verified": true,
			"status":   string(s.deps.BindingManager.GetBindingStatus()),
			"pending":  true,
			"requestId": req.RequestID,
			"message":  "已验证，等待Node端管理员确认",
		})
		return
	}

	status := string(s.deps.BindingManager.GetBindingStatus())

	c.JSON(http.StatusOK, verifyBindingResponse{
		Verified: verified,
		Status:   status,
	})
}

// handleBindingStatus GET /binding/status
func (s *Server) handleBindingStatus(c *gin.Context) {
	if s.deps.BindingManager == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "binding manager not initialized"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status":      string(s.deps.BindingManager.GetBindingStatus()),
		"boundDid":    s.deps.BindingManager.GetBoundDid(),
		"bindingType": "self",
	})
}

// handleBindingReset POST /binding/reset
func (s *Server) handleBindingReset(c *gin.Context) {
	if s.deps.BindingManager == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "binding manager not initialized"})
		return
	}

	var req resetBindingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request: " + err.Error()})
		return
	}

	if err := s.deps.BindingManager.ResetBinding(req.AdminPassword); err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		return
	}

	if s.deps.SecureLogger != nil {
		s.deps.SecureLogger.Warn("binding", "binding reset by admin")
	}

	c.JSON(http.StatusOK, gin.H{"status": "reset"})
}

// handleBindingPublicKey GET /binding/public-key
func (s *Server) handleBindingPublicKey(c *gin.Context) {
	if s.deps.BindingManager == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "binding manager not initialized"})
		return
	}

	pub := s.deps.BindingManager.GetPairingPublicKey()
	c.JSON(http.StatusOK, gin.H{
		"publicKey": base64.StdEncoding.EncodeToString(pub),
	})
}

// handleBindingMigrate POST /binding/migrate
func (s *Server) handleBindingMigrate(c *gin.Context) {
	if s.deps.BindingManager == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "binding manager not initialized"})
		return
	}

	var req node.MigrateBindingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request: " + err.Error()})
		return
	}

	resp, err := s.deps.BindingManager.VerifyAndMigrateBinding(req)
	if err != nil {
		// 审计记录
		if s.deps.SecureLogger != nil {
			s.deps.SecureLogger.Warn("binding", fmt.Sprintf("migration verification failed from device %s: %v", req.DeviceDid, err))
		}
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error(), "status": string(node.BindingMigrated)})
		return
	}

	// 推送绑定状态变更
	PushBindingStatus(string(node.BindingMigrated), resp.NewDid)

	// 安全日志
	if s.deps.SecureLogger != nil {
		s.deps.SecureLogger.Info("binding", fmt.Sprintf("migration completed: %s -> %s", req.OldDid, resp.NewDid))
	}

	log.Printf("[Binding] 绑定迁移成功: %s -> %s", req.OldDid, resp.NewDid)
	c.JSON(http.StatusOK, gin.H{
		"status":     string(node.BindingMigrated),
		"newDid":     resp.NewDid,
		"migratedAt": resp.MigratedAt,
	})
}

// generateChallenge creates a random challenge for binding verification.
func generateChallenge() ([]byte, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}
