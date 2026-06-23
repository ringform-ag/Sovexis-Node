package api

import (
	"encoding/json"
	"log"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	seclog "github.com/sovexis/node/internal/log"
)

type logQueryRequest struct {
	StartTime int64  `json:"startTime"`
	EndTime   int64  `json:"endTime"`
	Level     string `json:"level"`
	Module    string `json:"module"`
	Limit     int    `json:"limit"`
}

type logExportRequest struct {
	StartTime  int64  `json:"startTime"`
	EndTime    int64  `json:"endTime"`
	Level      string `json:"level"`
	Module     string `json:"module"`
	OutputPath string `json:"outputPath" binding:"required"`
}

// handleLogQuery POST /log/query
// 查询加密日志
func (s *Server) handleLogQuery(c *gin.Context) {
	if s.deps.SecureLogger == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "安全日志未初始化"})
		return
	}

	var req logQueryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效请求: " + err.Error()})
		return
	}

	opts := seclog.LogQueryOptions{
		Limit: req.Limit,
	}
	if req.StartTime > 0 {
		opts.StartTime = time.Unix(req.StartTime, 0)
	}
	if req.EndTime > 0 {
		opts.EndTime = time.Unix(req.EndTime, 0)
	}
	if req.Module != "" {
		opts.Module = req.Module
	}

	entries, err := s.deps.SecureLogger.Query(opts)
	if err != nil {
		log.Printf("[Log] 查询日志失败: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询日志失败"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"entries": entries,
		"count":   len(entries),
	})
}

// handleLogExport POST /log/export
// 导出解密日志到文件
func (s *Server) handleLogExport(c *gin.Context) {
	if s.deps.SecureLogger == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "安全日志未初始化"})
		return
	}

	var req logExportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效请求: " + err.Error()})
		return
	}

	opts := seclog.LogQueryOptions{}
	if req.StartTime > 0 {
		opts.StartTime = time.Unix(req.StartTime, 0)
	}
	if req.EndTime > 0 {
		opts.EndTime = time.Unix(req.EndTime, 0)
	}
	if req.Module != "" {
		opts.Module = req.Module
	}

	if err := s.deps.SecureLogger.Export(opts, req.OutputPath); err != nil {
		log.Printf("[Log] 导出日志失败: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "导出日志失败: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "exported", "path": req.OutputPath})
}

var _ = json.Marshal // avoid unused import warning
