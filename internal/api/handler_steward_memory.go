package api

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// ── 记忆管理 API ──

// handleMemoryRetrieve POST /steward/memory/retrieve
func (s *Server) handleMemoryRetrieve(c *gin.Context) {
	if s.deps.MemoryStore == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "memory store not initialized"})
		return
	}

	var req struct {
		Query       string `json:"query"`
		SceneType   string `json:"scene_type"`
		Limit       int    `json:"limit"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		req.Query = c.Query("query")
		req.SceneType = c.Query("scene_type")
		req.Limit = 5
	}
	if req.Limit <= 0 {
		req.Limit = 5
	}

	memories := s.deps.MemoryStore.RetrieveMemories(req.Query, req.SceneType, req.Limit)
	c.JSON(http.StatusOK, gin.H{"memories": memories, "count": len(memories)})
}

// handleMemoryStore POST /steward/memory/store
func (s *Server) handleMemoryStore(c *gin.Context) {
	if s.deps.MemoryStore == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "memory store not initialized"})
		return
	}

	var req struct {
		Text         string `json:"text"`
		SceneType    string `json:"scene_type"`
		UserFeedback string `json:"user_feedback"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}

	memID, err := s.deps.MemoryStore.StoreMemory(req.Text, req.SceneType, req.UserFeedback, "")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"memory_id": memID, "status": "stored"})
}

// handleMemoryList GET /steward/memory/list
func (s *Server) handleMemoryList(c *gin.Context) {
	if s.deps.MemoryStore == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "memory store not initialized"})
		return
	}

	sceneType := c.Query("scene_type")
	qualityLabel := c.Query("quality_label")
	timeRange := c.Query("time_range")
	limit := 100

	memories := s.deps.MemoryStore.ListMemories(sceneType, qualityLabel, timeRange, limit)
	c.JSON(http.StatusOK, gin.H{"memories": memories, "count": len(memories)})
}

// handleMemoryDelete DELETE /steward/memory/:id
func (s *Server) handleMemoryDelete(c *gin.Context) {
	if s.deps.MemoryStore == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "memory store not initialized"})
		return
	}

	id := c.Param("id")
	if err := s.deps.MemoryStore.DeleteMemory(id); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "deleted"})
}

// handleMemoryDeleteBefore POST /steward/memory/cleanup
func (s *Server) handleMemoryCleanup(c *gin.Context) {
	if s.deps.MemoryStore == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "memory store not initialized"})
		return
	}

	var req struct {
		DaysBefore int `json:"days_before"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		req.DaysBefore = 90
	}
	if req.DaysBefore <= 0 {
		req.DaysBefore = 90
	}

	cutoff := time.Now().AddDate(0, 0, -req.DaysBefore).Unix()
	count, err := s.deps.MemoryStore.DeleteMemoriesBefore(cutoff)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": count, "status": "cleaned"})
}

// handleMemoryMark POST /steward/memory/mark
func (s *Server) handleMemoryMark(c *gin.Context) {
	if s.deps.MemoryStore == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "memory store not initialized"})
		return
	}

	var req struct {
		MemoryID  string `json:"memory_id"`
		Important bool   `json:"important"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}

	if err := s.deps.MemoryStore.MarkImportant(req.MemoryID, req.Important); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "marked"})
}

// handleMemoryStats GET /steward/memory/stats
func (s *Server) handleMemoryStats(c *gin.Context) {
	if s.deps.MemoryStore == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "memory store not initialized"})
		return
	}
	stats := s.deps.MemoryStore.GetStats()
	c.JSON(http.StatusOK, stats)
}

// handleMemoryCompress POST /steward/memory/compress
func (s *Server) handleMemoryCompress(c *gin.Context) {
	if s.deps.MemoryStore == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "memory store not initialized"})
		return
	}

	count, err := s.deps.MemoryStore.CompressOldMemories()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"compressed": count, "status": "ok"})
}

// handleMemoryRebuild POST /steward/memory/rebuild
func (s *Server) handleMemoryRebuild(c *gin.Context) {
	if s.deps.MemoryStore == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "memory store not initialized"})
		return
	}

	// 启动后台重建
	go func() {
		s.deps.MemoryStore.RebuildAllIndices()
	}()

	c.JSON(http.StatusOK, gin.H{"status": "started", "message": "重建索引已开始, 管家进入自我调整状态"})
}

// handleMemoryConfig GET /steward/memory/config
func (s *Server) handleMemoryConfigGET(c *gin.Context) {
	if s.deps.MemoryStore == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "memory store not initialized"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"config": s.deps.MemoryStore.GetConfig()})
}

// handleMemoryConfigPOST POST /steward/memory/config
func (s *Server) handleMemoryConfigPOST(c *gin.Context) {
	if s.deps.MemoryStore == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "memory store not initialized"})
		return
	}

	var cfg MemoryConfigDTO
	if err := c.ShouldBindJSON(&cfg); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid config"})
		return
	}

	if err := s.deps.MemoryStore.UpdateConfig(
		cfg.StorageQuotaGB, cfg.RetrievalRange, cfg.RetrievalDepth,
		cfg.WeightShortTerm, cfg.WeightImportant, cfg.WeightHistory,
		cfg.EnabledCategories, cfg.InferenceBackend,
	); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "saved"})
}

// handleMemoryEmbeddingModels GET /steward/memory/models
func (s *Server) handleMemoryEmbeddingModels(c *gin.Context) {
	if s.deps.MemoryStore == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "memory store not initialized"})
		return
	}
	models := s.deps.MemoryStore.ListEmbeddingModels()
	c.JSON(http.StatusOK, gin.H{"models": models, "count": len(models)})
}

// handleMemorySwitchModel POST /steward/memory/model/switch
func (s *Server) handleMemorySwitchModel(c *gin.Context) {
	if s.deps.MemoryStore == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "memory store not initialized"})
		return
	}

	var req struct {
		ModelName string `json:"model_name"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}

	if err := s.deps.MemoryStore.SwitchEmbeddingModel(req.ModelName); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// 启动后台重建
	go func() {
		s.deps.MemoryStore.RebuildAllIndices()
	}()

	c.JSON(http.StatusOK, gin.H{"status": "switching", "message": "模型切换中, 管家进入自我调整状态"})
}

// handleMemoryExport POST /steward/memory/export
func (s *Server) handleMemoryExport(c *gin.Context) {
	if s.deps.MemoryStore == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "memory store not initialized"})
		return
	}

	var req struct {
		OutputPath     string `json:"output_path"`
		StewardDid     string `json:"steward_did"`
		NodeDid        string `json:"node_did"`
		MasterPrivKeyB64 string `json:"master_priv_key_b64"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "output_path required"})
		return
	}

	if req.MasterPrivKeyB64 == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "master_priv_key_b64 required"})
		return
	}

	masterPrivKey, err := decodeBase64(req.MasterPrivKeyB64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid master_priv_key_b64"})
		return
	}

	path, err := s.deps.MemoryStore.ExportPackage(req.OutputPath, req.StewardDid, req.NodeDid, masterPrivKey)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"path": path, "status": "exported"})
}

// handleMemoryImport POST /steward/memory/import
func (s *Server) handleMemoryImport(c *gin.Context) {
	if s.deps.MemoryStore == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "memory store not initialized"})
		return
	}

	var req struct {
		FilePath          string `json:"file_path"`
		MasterPrivKeyB64  string `json:"master_priv_key_b64"`
		ExpectedStewardDid string `json:"expected_steward_did"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "file_path and master_priv_key_b64 required"})
		return
	}

	if req.MasterPrivKeyB64 == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "master_priv_key_b64 required"})
		return
	}

	masterPrivKey, err := decodeBase64(req.MasterPrivKeyB64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid master_priv_key_b64"})
		return
	}

	if err := s.deps.MemoryStore.ImportPackage(req.FilePath, masterPrivKey, req.ExpectedStewardDid); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "imported", "message": "伙伴数据包导入完成, 管家已恢复全部记忆"})
}

// MemoryConfigDTO 记忆配置 DTO
type MemoryConfigDTO struct {
	StorageQuotaGB    int               `json:"storage_quota_gb"`
	RetrievalRange    string            `json:"retrieval_range"`
	RetrievalDepth    int               `json:"retrieval_depth"`
	WeightShortTerm   int               `json:"weight_short_term"`
	WeightImportant   int               `json:"weight_important"`
	WeightHistory     int               `json:"weight_history"`
	EnabledCategories map[string]bool   `json:"enabled_categories"`
	AutoAskEnabled    *bool             `json:"auto_ask_enabled,omitempty"`
	InferenceBackend  string            `json:"inference_backend,omitempty"`
}

// RegisterMemoryRoutes 注册记忆管理路由
func (s *Server) RegisterMemoryRoutes(r *gin.RouterGroup) {
	r.GET("/memory/stats", s.handleMemoryStats)
	r.POST("/memory/retrieve", s.handleMemoryRetrieve)
	r.POST("/memory/store", s.handleMemoryStore)
	r.GET("/memory/list", s.handleMemoryList)
	r.DELETE("/memory/:id", s.handleMemoryDelete)
	r.POST("/memory/cleanup", s.handleMemoryCleanup)
	r.POST("/memory/mark", s.handleMemoryMark)
	r.POST("/memory/compress", s.handleMemoryCompress)
	r.POST("/memory/rebuild", s.handleMemoryRebuild)
	r.GET("/memory/config", s.handleMemoryConfigGET)
	r.POST("/memory/config", s.handleMemoryConfigPOST)
	r.GET("/memory/models", s.handleMemoryEmbeddingModels)
	r.POST("/memory/model/switch", s.handleMemorySwitchModel)
	r.POST("/memory/export", s.handleMemoryExport)
	r.POST("/memory/import", s.handleMemoryImport)
}
