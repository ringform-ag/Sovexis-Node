package api

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
)

// ── P3.3 Storage Admin ──

type spaceClaimRequest struct {
	ClaimedSize int64 `json:"claimedSize" binding:"required"`
}

// handleStorageAdminSpace GET /storage/admin/space
func (s *Server) handleStorageAdminSpace(c *gin.Context) {
	if s.deps.Storage == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "storage not initialized"})
		return
	}

	available, err := s.deps.Storage.CheckAvailableSpace()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	claimed := s.deps.SpaceClaimed
	used := claimed - available
	if used < 0 {
		used = 0
	}
	utilization := float64(0)
	if claimed > 0 {
		utilization = float64(used) / float64(claimed) * 100
	}

	c.JSON(http.StatusOK, gin.H{
		"claimed":     claimed,
		"used":        used,
		"available":   available,
		"utilization": utilization,
	})
}

// handleStorageAdminValidate POST /storage/admin/validate
func (s *Server) handleStorageAdminValidate(c *gin.Context) {
	if s.deps.Storage == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "storage not initialized"})
		return
	}

	result := s.deps.Storage.ValidateSpaceClaim(s.deps.SpaceClaimed)
	c.JSON(http.StatusOK, result)
}

// handleStorageAdminClaim POST /storage/admin/claim
func (s *Server) handleStorageAdminClaim(c *gin.Context) {
	var req spaceClaimRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	if req.ClaimedSize <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "claimed size must be positive"})
		return
	}

	s.deps.SpaceClaimed = req.ClaimedSize
	c.JSON(http.StatusOK, gin.H{
		"status":  "updated",
		"claimed": req.ClaimedSize,
	})
}

// ── Staking ──

// handleStakingInfo GET /staking/info/:did
func (s *Server) handleStakingInfo(c *gin.Context) {
	if s.deps.StakingMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "staking not initialized"})
		return
	}

	did := c.Param("did")
	total, locked, available, err := s.deps.StakingMgr.GetStake(did)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"did":       did,
		"total":     total,
		"locked":    locked,
		"available": available,
	})
}

type lockStakeRequest struct {
	Did    string  `json:"did" binding:"required"`
	Amount float64 `json:"amount" binding:"required"`
}

// handleStakingLock POST /staking/lock
func (s *Server) handleStakingLock(c *gin.Context) {
	if s.deps.StakingMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "staking not initialized"})
		return
	}

	var req lockStakeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}

	if err := s.deps.StakingMgr.LockStake(req.Did, req.Amount); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "locked"})
}

type releaseStakeRequest struct {
	Did    string  `json:"did" binding:"required"`
	Amount float64 `json:"amount" binding:"required"`
}

// handleStakingRelease POST /staking/release
func (s *Server) handleStakingRelease(c *gin.Context) {
	if s.deps.StakingMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "staking not initialized"})
		return
	}

	var req releaseStakeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}

	if err := s.deps.StakingMgr.ReleaseStake(req.Did, req.Amount); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "released"})
}

type slashStakeRequest struct {
	Did    string  `json:"did" binding:"required"`
	Amount float64 `json:"amount" binding:"required"`
	Reason string  `json:"reason" binding:"required"`
}

// handleStakingSlash POST /staking/slash
func (s *Server) handleStakingSlash(c *gin.Context) {
	if s.deps.StakingMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "staking not initialized"})
		return
	}

	var req slashStakeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}

	if err := s.deps.StakingMgr.SlashStake(req.Did, req.Amount, req.Reason); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if s.deps.SecureLogger != nil {
		s.deps.SecureLogger.Warn("staking", "罚没: "+req.Did+" amount="+formatAmount2(req.Amount)+" reason="+req.Reason)
	}

	c.JSON(http.StatusOK, gin.H{"status": "slashed"})
}

func formatAmount2(a float64) string {
	if a == float64(int64(a)) {
		return fmtInt(int64(a))
	}
	return fmt.Sprintf("%.2f", a)
}

func fmtInt(n int64) string {
	if n == 0 {
		return "0"
	}
	s := ""
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		s = string(rune('0'+n%10)) + s
		n /= 10
	}
	if neg {
		s = "-" + s
	}
	return s
}
