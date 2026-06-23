package api

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// ── P1.1 Trust Oracle ──

type creditProfileResponse struct {
	NodeDid       string  `json:"nodeDid"`
	Level         int     `json:"level"`
	Experience    int64   `json:"experience"`
	ServiceDensity float64 `json:"serviceDensity"`
	Score         int     `json:"score"`
	IsMalicious   bool    `json:"isMalicious"`
	AuditStatus   string  `json:"auditStatus"`
}

type leaderboardResponse struct {
	Profiles []creditProfileResponse `json:"profiles"`
}

type trustReportRequest struct {
	NodeDid string `json:"nodeDid" binding:"required"`
	Delta   int    `json:"delta" binding:"required"`
	Event   string `json:"event" binding:"required"`
}

type markMaliciousRequest struct {
	NodeDid string `json:"nodeDid" binding:"required"`
}

// handleTrustProfile GET /trust/profile/:nodeDid
func (s *Server) handleTrustProfile(c *gin.Context) {
	nodeDid := c.Param("nodeDid")
	p, err := s.deps.Scorer.GetCreditProfile(nodeDid)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, creditProfileResponse{
		NodeDid:        p.NodeDID,
		Level:          p.Level,
		Experience:     p.Experience,
		ServiceDensity: p.ServiceDensity,
		Score:          p.Score,
		IsMalicious:    p.IsMalicious,
		AuditStatus:    p.AuditStatus,
	})
}

// handleTrustLeaderboard GET /trust/leaderboard
func (s *Server) handleTrustLeaderboard(c *gin.Context) {
	profiles := s.deps.Scorer.GetLeaderboard(20)
	list := make([]creditProfileResponse, 0, len(profiles))
	for _, p := range profiles {
		list = append(list, creditProfileResponse{
			NodeDid:        p.NodeDID,
			Level:          p.Level,
			Experience:     p.Experience,
			ServiceDensity: p.ServiceDensity,
			Score:          p.Score,
			IsMalicious:    p.IsMalicious,
			AuditStatus:    p.AuditStatus,
		})
	}
	c.JSON(http.StatusOK, leaderboardResponse{Profiles: list})
}

// handleTrustReport POST /trust/report
func (s *Server) handleTrustReport(c *gin.Context) {
	var req trustReportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request: " + err.Error()})
		return
	}
	if err := s.deps.Scorer.AddScore(req.NodeDid, req.Delta, req.Event); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "recorded"})
}

// handleTrustMarkMalicious POST /trust/mark-malicious
func (s *Server) handleTrustMarkMalicious(c *gin.Context) {
	var req markMaliciousRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request: " + err.Error()})
		return
	}
	if err := s.deps.Scorer.MarkMalicious(req.NodeDid); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "marked_malicious", "nodeDid": req.NodeDid})
}

// handleTrustScore GET /trust/score/:nodeID (backwards compatible)
func (s *Server) handleTrustScore(c *gin.Context) {
	nodeID := c.Param("nodeID")
	score, level := s.deps.Scorer.GetScore(nodeID)
	c.JSON(http.StatusOK, gin.H{
		"nodeID": nodeID,
		"score":  score,
		"level":  level,
	})
}
