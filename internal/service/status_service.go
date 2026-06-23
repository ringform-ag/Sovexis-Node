package service

import (
	"time"

	"github.com/sovexis/node/internal/noise"
)

// StatusService 节点状态业务服务
type StatusService struct {
	noiseManager *noise.SessionManager
	startTime    time.Time
}

// NewStatusService 创建状态服务实例
func NewStatusService(noiseManager *noise.SessionManager) *StatusService {
	return &StatusService{noiseManager: noiseManager, startTime: time.Now()}
}

// GetStatus 获取当前节点运行状态
// publicKey 和 did 字段由 API 层调用后填充
func (s *StatusService) GetStatus() map[string]interface{} {
	uptime := time.Since(s.startTime).String()
	return map[string]interface{}{
		"status":    "alive",
		"version":   "0.1.0",
		"uptime":    uptime,
		"timestamp": time.Now().Unix(),
		"publicKey": "", // 由 API 层填充
		"did":       "", // 由 API 层填充
	}
}
