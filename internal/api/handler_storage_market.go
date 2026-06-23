package api

import (
	"encoding/base64"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/sovexis/node/internal/storage"
)

// ── P2.1 Storage Market ──

type createContractRequest struct {
	Size          int64  `json:"size" binding:"required"`
	Duration      int64  `json:"duration" binding:"required"`
	ProofSchedule string `json:"proofSchedule,omitempty"`
	ConsumerDid   string `json:"consumerDid" binding:"required"`
}

type contractResponse struct {
	ContractID    string `json:"contractID"`
	ConsumerDid   string `json:"consumerDid"`
	ProviderDid   string `json:"providerDid,omitempty"`
	ShardID       string `json:"shardID,omitempty"`
	Size          int64  `json:"size"`
	Duration      int64  `json:"duration"`
	Price         float64 `json:"price"`
	Status        string `json:"status"`
	ProofSchedule string `json:"proofSchedule"`
	CreatedAt     int64  `json:"createdAt"`
}

type acceptRequest struct {
	ProviderDid string `json:"providerDid" binding:"required"`
}

type disputeRequest struct {
	Reason string `json:"reason" binding:"required"`
}

type proofSubmitRequest struct {
	ShardID   string `json:"shardID" binding:"required"`
	Type      string `json:"type" binding:"required"`
	Challenge string `json:"challenge,omitempty"`
}

type proofVerifyRequest struct {
	ShardID   string `json:"shardID" binding:"required"`
	Type      string `json:"type" binding:"required"`
	Challenge string `json:"challenge" binding:"required"`
	Response  string `json:"response" binding:"required"`
}

type challengeRequest struct {
	ShardID    string `json:"shardID" binding:"required"`
	ContractID string `json:"contractID" binding:"required"`
	ProviderDid string `json:"providerDid" binding:"required"`
}

func toContractResponse(c storage.StorageContract) contractResponse {
	return contractResponse{
		ContractID:    c.ContractID,
		ConsumerDid:   c.ConsumerDid,
		ProviderDid:   c.ProviderDid,
		ShardID:       c.ShardID,
		Size:          c.Size,
		Duration:      c.Duration,
		Price:         c.Price,
		Status:        string(c.Status),
		ProofSchedule: c.ProofSchedule,
		CreatedAt:     c.CreatedAt,
	}
}

// handleStorageContracts GET /storage/contracts
func (s *Server) handleStorageContracts(c *gin.Context) {
	if s.deps.Contracts == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "contract manager not initialized"})
		return
	}

	list := s.deps.Contracts.ListAvailableContracts()
	contracts := make([]contractResponse, 0, len(list))
	for _, c := range list {
		contracts = append(contracts, toContractResponse(c))
	}
	c.JSON(http.StatusOK, gin.H{"contracts": contracts, "count": len(contracts)})
}

// handleStorageContractsCreate POST /storage/contracts/create
func (s *Server) handleStorageContractsCreate(c *gin.Context) {
	if s.deps.Contracts == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "contract manager not initialized"})
		return
	}

	var req createContractRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request: " + err.Error()})
		return
	}

	contract, err := s.deps.Contracts.CreateContract(storage.StorageRequirements{
		ConsumerDid:   req.ConsumerDid,
		Size:          req.Size,
		Duration:      req.Duration,
		ProofSchedule: req.ProofSchedule,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusCreated, toContractResponse(*contract))
}

// handleStorageContractAccept POST /storage/contracts/:id/accept
func (s *Server) handleStorageContractAccept(c *gin.Context) {
	if s.deps.Contracts == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "contract manager not initialized"})
		return
	}

	contractID := c.Param("id")
	var req acceptRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request: " + err.Error()})
		return
	}

	if err := s.deps.Contracts.AcceptContract(contractID, req.ProviderDid); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "accepted", "contractID": contractID})
}

// handleStorageContractStatus GET /storage/contracts/:id/status
func (s *Server) handleStorageContractStatus(c *gin.Context) {
	if s.deps.Contracts == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "contract manager not initialized"})
		return
	}

	contractID := c.Param("id")
	contract, err := s.deps.Contracts.GetContract(contractID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, toContractResponse(*contract))
}

// handleStorageContractDispute POST /storage/contracts/:id/dispute
func (s *Server) handleStorageContractDispute(c *gin.Context) {
	if s.deps.Contracts == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "contract manager not initialized"})
		return
	}

	contractID := c.Param("id")
	var req disputeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request: " + err.Error()})
		return
	}

	if err := s.deps.Contracts.DisputeContract(contractID, req.Reason); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "disputed", "contractID": contractID})
}

// handleStorageContractCancel POST /storage/contracts/:id/cancel
func (s *Server) handleStorageContractCancel(c *gin.Context) {
	if s.deps.Contracts == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "contract manager not initialized"})
		return
	}

	contractID := c.Param("id")
	if err := s.deps.Contracts.CancelContract(contractID); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "cancelled", "contractID": contractID})
}

// handleStorageProofSubmit POST /storage/proof/submit
func (s *Server) handleStorageProofSubmit(c *gin.Context) {
	if s.deps.ProofMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "proof manager not initialized"})
		return
	}

	var req proofSubmitRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request: " + err.Error()})
		return
	}

	var challenge []byte
	if req.Challenge != "" {
		var err error
		challenge, err = base64.StdEncoding.DecodeString(req.Challenge)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid challenge"})
			return
		}
	}

	var proof *storage.Proof
	var err error

	switch req.Type {
	case "POST":
		proof, err = s.deps.ProofMgr.GeneratePoSt(req.ShardID, challenge)
	case "PDP":
		proof, err = s.deps.ProofMgr.GeneratePDP(req.ShardID, challenge)
	case "POR":
		proof, err = s.deps.ProofMgr.GeneratePoR(req.ShardID)
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "unknown proof type: " + req.Type})
		return
	}

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"type":      string(proof.Type),
		"shardID":   proof.ShardID,
		"response":  base64.StdEncoding.EncodeToString(proof.Response),
		"timestamp": proof.Timestamp,
	})
}

// handleStorageProofVerify POST /storage/proof/verify
func (s *Server) handleStorageProofVerify(c *gin.Context) {
	if s.deps.ProofMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "proof manager not initialized"})
		return
	}

	var req proofVerifyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request: " + err.Error()})
		return
	}

	challenge, err := base64.StdEncoding.DecodeString(req.Challenge)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid challenge"})
		return
	}
	response, err := base64.StdEncoding.DecodeString(req.Response)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid response"})
		return
	}

	proof := storage.Proof{
		ShardID:   req.ShardID,
		Challenge: challenge,
		Response:  response,
	}
	switch req.Type {
	case "POST":
		proof.Type = storage.ProofPoSt
	case "PDP":
		proof.Type = storage.ProofPDP
	case "POR":
		proof.Type = storage.ProofPoR
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "unknown proof type"})
		return
	}

	valid, err := s.deps.ProofMgr.VerifyProof(proof)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"valid": valid})
}

// handleStorageChallenge POST /storage/challenge
func (s *Server) handleStorageChallenge(c *gin.Context) {
	if s.deps.ProofMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "proof manager not initialized"})
		return
	}

	var req challengeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request: " + err.Error()})
		return
	}

	challenge, err := s.deps.ProofMgr.ChallengeProvider(req.ProviderDid, req.ContractID, req.ShardID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"challengeID": challenge.ChallengeID,
		"shardID":     challenge.ShardID,
		"seed":        base64.StdEncoding.EncodeToString(challenge.RandomSeed),
		"blockIndex":  challenge.BlockIndex,
	})
}

// handleStorageMarketStats GET /storage/market/stats
func (s *Server) handleStorageMarketStats(c *gin.Context) {
	if s.deps.ProofMgr == nil || s.deps.Contracts == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "market not initialized"})
		return
	}

	stats := s.deps.ProofMgr.GetMarketStats(s.deps.Contracts)
	c.JSON(http.StatusOK, stats)
}
