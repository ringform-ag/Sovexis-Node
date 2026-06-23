package service

import "github.com/sovexis/node/internal/trust"

// TrustService 信任评分业务服务
type TrustService struct {
	scorer *trust.Scorer
}

// NewTrustService 创建信任评分服务实例
func NewTrustService(scorer *trust.Scorer) *TrustService {
	return &TrustService{scorer: scorer}
}

// GetScore 获取指定节点的信任评分和级别
func (s *TrustService) GetScore(nodeID string) (int, string) {
	return s.scorer.GetScore(nodeID)
}
