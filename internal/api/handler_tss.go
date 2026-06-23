package api

import (
	"encoding/base64"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
)

// ── TSS 请求/响应类型 ──

type KeygenRequest struct {
	SessionID  string `json:"sessionID"`
	PartyCount int    `json:"partyCount"`
}

type KeygenResponse struct {
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
}

type SignRequest struct {
	SessionID string `json:"sessionID"`
	Message   string `json:"message"`
}

type SignResponse struct {
	Status    string `json:"status"`
	Signature string `json:"signature,omitempty"`
}

// ── TSS 处理器 ──

func (s *Server) handleTSSKeygen(c *gin.Context) {
	var req KeygenRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}

	msg, err := s.deps.Signer.InitiateKeygen(req.SessionID, req.PartyCount)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("keygen failed: %v", err)})
		return
	}

	c.JSON(http.StatusOK, KeygenResponse{Status: "initiated", Message: msg})
}

func (s *Server) handleTSSSign(c *gin.Context) {
	var req SignRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}

	msg, err := base64.StdEncoding.DecodeString(req.Message)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid message encoding"})
		return
	}

	sig, err := s.deps.Signer.Sign(req.SessionID, msg)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("sign failed: %v", err)})
		return
	}

	c.JSON(http.StatusOK, SignResponse{
		Status:    "completed",
		Signature: base64.StdEncoding.EncodeToString(sig),
	})
}
