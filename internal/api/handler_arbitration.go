package api

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// ── P3.2 Arbitration Beta ──

// handleArbitrationStatus GET /arbitration/status
func (s *Server) handleArbitrationStatus(c *gin.Context) {
	c.JSON(http.StatusServiceUnavailable, gin.H{
		"status":              "beta",
		"message":             "仲裁委员会将在 Sovexis 加密网络拥有足够多的基石节点后激活",
		"currentPillarNodes":  1,
		"requiredPillarNodes": 7,
	})
}

type arbitrationDisputeRequest struct {
	ContractID string `json:"contractID" binding:"required"`
	Reason     string `json:"reason" binding:"required"`
	Evidence   string `json:"evidence,omitempty"`
}

// handleArbitrationDispute POST /arbitration/dispute
func (s *Server) handleArbitrationDispute(c *gin.Context) {
	var req arbitrationDisputeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}

	// Beta: only founder node can rule
	if s.deps.Contracts != nil {
		contract, err := s.deps.Contracts.GetContract(req.ContractID)
		if err == nil {
			_ = contract.DisputeReason
			// Founder ruling: mark as disputed, log to secure logger
			if err := s.deps.Contracts.DisputeContract(req.ContractID, req.Reason); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
			if s.deps.SecureLogger != nil {
				s.deps.SecureLogger.Info("arbitration", "创始节点裁决: "+req.ContractID+" reason="+req.Reason)
			}
			c.JSON(http.StatusOK, gin.H{
				"status":  "ruled",
				"message": "Beta · 创始节点已裁决",
				"caseId":  req.ContractID,
			})
			return
		}
	}

	// Contract manager not available — return beta notice
	c.JSON(http.StatusServiceUnavailable, gin.H{
		"status":              "beta",
		"message":             "仲裁委员会 Beta · 争议已记录",
		"currentPillarNodes":  1,
		"requiredPillarNodes": 7,
		"caseId":              req.ContractID,
	})
}

// handleArbitrationRuling GET /arbitration/ruling/:caseId
func (s *Server) handleArbitrationRuling(c *gin.Context) {
	caseId := c.Param("caseId")

	if s.deps.Contracts != nil {
		contract, err := s.deps.Contracts.GetContract(caseId)
		if err == nil && contract != nil {
			c.JSON(http.StatusOK, gin.H{
				"caseId":  caseId,
				"status":  string(contract.Status),
				"verdict": "创始节点裁决",
				"reason":  contract.DisputeReason,
			})
			return
		}
	}

	c.JSON(http.StatusServiceUnavailable, gin.H{
		"status":              "beta",
		"message":             "仲裁委员会 Beta · 争议记录不可用",
		"currentPillarNodes":  1,
		"requiredPillarNodes": 7,
		"caseId":              caseId,
	})
}
