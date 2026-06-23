package api

import (
	"encoding/base64"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/sovexis/node/internal/steward"
)

// ── Steward AI Migration & Recovery ──

type initiateMigrationRequest struct {
	TargetNodeDid string `json:"targetNodeDid" binding:"required"`
	TargetAddress string `json:"targetAddress" binding:"required"`
	MasterPrivKey string `json:"masterPrivKey" binding:"required"`
}

type initiateMigrationResponse struct {
	RecordID      string `json:"recordID"`
	Status        string `json:"status"`
	EncryptedData string `json:"encryptedData"`
	TotalSize     int64  `json:"totalSize"`
}

type finalizeMigrationRequest struct {
	RecordID    string `json:"recordID" binding:"required"`
	Confirmed   bool   `json:"confirmed"`
	ErrorReason string `json:"errorReason,omitempty"`
}

type receiveMigrationRequest struct {
	RemoteNodeDid string `json:"remoteNodeDid" binding:"required"`
	EncryptedData string `json:"encryptedData" binding:"required"`
	MasterPrivKey string `json:"masterPrivKey" binding:"required"`
}

type recoverFromFileRequest struct {
	SecretFilePath string `json:"secretFilePath" binding:"required"`
	MasterPrivKey  string `json:"masterPrivKey" binding:"required"`
}

type verificationResponse struct {
	Active     bool   `json:"active"`
	Until      int64  `json:"until"`
	StartedAt  int64  `json:"startedAt"`
	Remaining  string `json:"remaining"`
	Extended   bool   `json:"extended"`
	Extensions int    `json:"extensions"`
}

// ── Migration ──

// handleStewardMigrateOutbound POST /steward/migrate/outbound
func (s *Server) handleStewardMigrateOutbound(c *gin.Context) {
	if s.deps.StewardMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "steward manager not initialized"})
		return
	}

	var req initiateMigrationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request: " + err.Error()})
		return
	}

	masterPrivKey, err := base64.StdEncoding.DecodeString(req.MasterPrivKey)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid master private key"})
		return
	}

	rec, encrypted, err := s.deps.StewardMgr.InitiateMigration(
		req.TargetNodeDid, req.TargetAddress, masterPrivKey)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, initiateMigrationResponse{
		RecordID:      rec.RecordID,
		Status:        string(rec.Status),
		EncryptedData: base64.StdEncoding.EncodeToString(encrypted),
		TotalSize:     rec.TotalSize,
	})
}

// handleStewardMigrateFinalize POST /steward/migrate/finalize
func (s *Server) handleStewardMigrateFinalize(c *gin.Context) {
	if s.deps.StewardMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "steward manager not initialized"})
		return
	}

	var req finalizeMigrationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request: " + err.Error()})
		return
	}

	if req.Confirmed {
		if err := s.deps.StewardMgr.FinalizeOutboundMigration(req.RecordID); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "migrated", "recordID": req.RecordID})
	} else {
		reason := req.ErrorReason
		if reason == "" {
			reason = "target node rejected or failed"
		}
		if err := s.deps.StewardMgr.RollbackOutboundMigration(req.RecordID, reason); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "rolled_back", "recordID": req.RecordID})
	}
}

// handleStewardMigrateInbound POST /steward/migrate/inbound
func (s *Server) handleStewardMigrateInbound(c *gin.Context) {
	if s.deps.StewardMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "steward manager not initialized"})
		return
	}

	var req receiveMigrationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request: " + err.Error()})
		return
	}

	encrypted, err := base64.StdEncoding.DecodeString(req.EncryptedData)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid encrypted data"})
		return
	}
	masterPrivKey, err := base64.StdEncoding.DecodeString(req.MasterPrivKey)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid master private key"})
		return
	}

	rec, err := s.deps.StewardMgr.ReceiveMigration(req.RemoteNodeDid, encrypted, masterPrivKey)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status":    string(rec.Status),
		"recordID":  rec.RecordID,
		"totalSize": rec.TotalSize,
	})
}

// handleStewardMigrationStatus GET /steward/migrate/status
func (s *Server) handleStewardMigrationStatus(c *gin.Context) {
	if s.deps.StewardMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "steward manager not initialized"})
		return
	}

	rec := s.deps.StewardMgr.GetCurrentMigration()
	if rec == nil {
		c.JSON(http.StatusOK, gin.H{"status": "idle"})
		return
	}

	resp := gin.H{
		"recordID":  rec.RecordID,
		"direction": rec.Direction,
		"status":    string(rec.Status),
		"targetDid": rec.TargetNodeDid,
		"totalSize": rec.TotalSize,
	}
	if rec.CompletedAt != nil {
		resp["completedAt"] = rec.CompletedAt.Unix()
	}
	if rec.ErrorReason != "" {
		resp["error"] = rec.ErrorReason
	}
	c.JSON(http.StatusOK, resp)
}

// ── Recovery ──

// handleStewardRecoverFile POST /steward/recover/file
func (s *Server) handleStewardRecoverFile(c *gin.Context) {
	if s.deps.StewardMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "steward manager not initialized"})
		return
	}

	var req recoverFromFileRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request: " + err.Error()})
		return
	}

	masterPrivKey, err := base64.StdEncoding.DecodeString(req.MasterPrivKey)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid master private key"})
		return
	}

	rec, err := s.deps.StewardMgr.RecoverFromFile(req.SecretFilePath, masterPrivKey)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	resp := gin.H{
		"status":   rec.Status,
		"recordID": rec.RecordID,
		"source":   string(rec.Source),
	}
	if rec.VerificationUntil != nil {
		resp["verificationUntil"] = rec.VerificationUntil.Unix()
	}
	c.JSON(http.StatusOK, resp)
}

// handleStewardFreshStart POST /steward/recover/fresh
func (s *Server) handleStewardFreshStart(c *gin.Context) {
	if s.deps.StewardMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "steward manager not initialized"})
		return
	}

	rec, err := s.deps.StewardMgr.FreshStart()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status":   rec.Status,
		"recordID": rec.RecordID,
		"source":   "fresh_start",
	})
}

// ── Verification ──

// handleStewardVerification GET /steward/verification
func (s *Server) handleStewardVerification(c *gin.Context) {
	if s.deps.StewardMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "steward manager not initialized"})
		return
	}

	v := s.deps.StewardMgr.GetVerificationState()
	if v == nil || !v.Active {
		c.JSON(http.StatusOK, gin.H{"active": false})
		return
	}

	remaining := v.Until.Sub(time.Now())
	remainingStr := "已过期"
	if remaining > 0 {
		days := int(remaining.Hours() / 24)
		hours := int(remaining.Hours()) % 24
		if days > 0 {
			remainingStr = formatRemainingDays(days, hours)
		} else {
			remainingStr = formatRemainingDays(0, hours)
		}
	}

	c.JSON(http.StatusOK, verificationResponse{
		Active:     true,
		Until:      v.Until.Unix(),
		StartedAt:  v.StartedAt.Unix(),
		Remaining:  remainingStr,
		Extended:   v.Extended,
		Extensions: v.Extensions,
	})
}

// handleStewardEndVerification POST /steward/verification/end
func (s *Server) handleStewardEndVerification(c *gin.Context) {
	if s.deps.StewardMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "steward manager not initialized"})
		return
	}

	if err := s.deps.StewardMgr.EndVerificationEarly(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "activated"})
}

// handleStewardExtendVerification POST /steward/verification/extend
func (s *Server) handleStewardExtendVerification(c *gin.Context) {
	if s.deps.StewardMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "steward manager not initialized"})
		return
	}

	if err := s.deps.StewardMgr.ExtendVerification(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	v := s.deps.StewardMgr.GetVerificationState()
	c.JSON(http.StatusOK, gin.H{
		"status":            "extended",
		"verificationUntil": v.Until.Unix(),
	})
}

// ── Persona ──

// handleStewardPersona GET /steward/persona
func (s *Server) handleStewardPersona(c *gin.Context) {
	if s.deps.StewardMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "steward manager not initialized"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"hasPersona":     s.deps.StewardMgr.HasPersona(),
		"inVerification": s.deps.StewardMgr.IsInVerification(),
	})
}

func formatRemainingDays(days, hours int) string {
	if days > 0 && hours > 0 {
		return formatInt(days) + "天" + formatInt(hours) + "小时"
	}
	if days > 0 {
		return formatInt(days) + "天"
	}
	return formatInt(hours) + "小时"
}

func formatInt(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	digits := ""
	for n > 0 {
		digits = string(rune('0'+n%10)) + digits
		n /= 10
	}
	if neg {
		digits = "-" + digits
	}
	return digits
}

// ── P3.1 Steward Core Endpoints ──

// handleStewardStatus GET /steward/status
func (s *Server) handleStewardStatus(c *gin.Context) {
	active := false
	did := ""
	if s.deps.StewardMgr != nil {
		active = s.deps.StewardMgr.HasPersona()
	}

	modelName := ""
	modelLoaded := false
	if s.deps.ModelMgr != nil {
		info := s.deps.ModelMgr.GetModelInfo()
		modelName = info.Name
		modelLoaded = info.Loaded
	}

	inVerification := false
	lastUpdate := int64(0)
	if s.deps.StewardMgr != nil {
		inVerification = s.deps.StewardMgr.IsInVerification()
	}

	c.JSON(http.StatusOK, gin.H{
		"active":                active,
		"stewardDid":            did,
		"modelName":             modelName,
		"modelLoaded":           modelLoaded,
		"hasPersona":            active,
		"inVerification":        inVerification,
		"stewardshipLastUpdate": lastUpdate,
	})
}

// handleStewardStewardshipGET GET /steward/stewardship
func (s *Server) handleStewardStewardshipGET(c *gin.Context) {
	if s.deps.StewardshipSt == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "stewardship store not initialized"})
		return
	}

	data, err := s.deps.StewardshipSt.LoadStewardship()
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "叮嘱未设置"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"core_principles":  data.CorePrinciples,
		"privacy_boundary": data.PrivacyBoundary,
		"autonomy_scope":   data.AutonomyScope,
		"integrity_rules":  data.IntegrityRules,
		"home_feel":        data.HomeFeel,
		"updated_at":       data.UpdatedAt,
	})
}

type stewardshipUpdateRequest struct {
	CorePrinciples  string `json:"core_principles"`
	PrivacyBoundary string `json:"privacy_boundary"`
	AutonomyScope   string `json:"autonomy_scope"`
	IntegrityRules  string `json:"integrity_rules"`
	HomeFeel        string `json:"home_feel"`
}

// handleStewardStewardshipPOST POST /steward/stewardship
func (s *Server) handleStewardStewardshipPOST(c *gin.Context) {
	if s.deps.StewardshipSt == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "stewardship store not initialized"})
		return
	}

	var req stewardshipUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request: " + err.Error()})
		return
	}

	data := steward.StewardshipData{
		CorePrinciples:  req.CorePrinciples,
		PrivacyBoundary: req.PrivacyBoundary,
		AutonomyScope:   req.AutonomyScope,
		IntegrityRules:  req.IntegrityRules,
		HomeFeel:        req.HomeFeel,
	}

	if err := s.deps.StewardshipSt.SaveStewardship(data); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if s.deps.DirectivesChk != nil {
		s.deps.DirectivesChk.ReloadRules()
	}

	c.JSON(http.StatusOK, gin.H{"status": "saved"})
}

// handleStewardModelInfo GET /steward/model/info
func (s *Server) handleStewardModelInfo(c *gin.Context) {
	if s.deps.ModelMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "model manager not initialized"})
		return
	}
	info := s.deps.ModelMgr.GetModelInfo()
	c.JSON(http.StatusOK, info)
}

type loadModelRequest struct {
	ModelPath string `json:"modelPath" binding:"required"`
}

// handleStewardModelLoad POST /steward/model/load
func (s *Server) handleStewardModelLoad(c *gin.Context) {
	if s.deps.ModelMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "model manager not initialized"})
		return
	}
	var req loadModelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	if err := s.deps.ModelMgr.LoadModel(req.ModelPath); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "loaded", "path": req.ModelPath})
}

// handleStewardModelUnload POST /steward/model/unload
func (s *Server) handleStewardModelUnload(c *gin.Context) {
	if s.deps.ModelMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "model manager not initialized"})
		return
	}
	if err := s.deps.ModelMgr.UnloadModel(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "unloaded"})
}

// handleStewardActivate POST /steward/activate
func (s *Server) handleStewardActivate(c *gin.Context) {
	if s.deps.StewardMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "steward manager not initialized"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "activated"})
}

// handleStewardDeactivate POST /steward/deactivate
func (s *Server) handleStewardDeactivate(c *gin.Context) {
	if s.deps.StewardMgr == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "steward manager not initialized"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "deactivated"})
}

// handleStewardDirectives GET /steward/directives
func (s *Server) handleStewardDirectives(c *gin.Context) {
	if s.deps.DirectivesChk == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "directives checker not initialized"})
		return
	}
	rules := s.deps.DirectivesChk.ListRules()
	c.JSON(http.StatusOK, gin.H{"rules": rules, "count": len(rules)})
}
