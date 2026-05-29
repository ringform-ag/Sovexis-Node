// Package trust 实现了信任评分系统
package trust

import (
	"log"
	"sync"
	"time"
)

const (
	// 初始信誉分
	InitialScore = 50

	// 事件增量
	ScoreStoreSuccess   = +5   // 成功存储 + 有效 PoSt
	ScoreStoreFailure  = -15 // 存储失败 / 无法提供有效证明
	ScorePDPFailure    = -20 // PDP 抽查失败
	ScoreSLAViolation   = -10 // SLA 违约（带宽/延迟不达标）
	ScoreFraudDetected = -999 // 伪造证明 → 直接黑名单

	// 阈值
	ScoreWarning = 30 // 低于此值 → 降权，减少任务分配
	ScoreFrozen  = 10 // 低于此值 → 熔断，停止分配任务
)

// ScoreLevel 评分级别
type ScoreLevel string

const (
	LevelNormal  ScoreLevel = "normal"
	LevelWarning ScoreLevel = "warning"
	LevelFrozen  ScoreLevel = "frozen"
)

// NodeScore 节点评分
type NodeScore struct {
	NodeID     string
	Score      int
	Level      ScoreLevel
	LastUpdate time.Time
}

// Scorer 信任评分器
type Scorer struct {
	mu    sync.RWMutex
	store ScoreStore
	// 内存缓存（当无持久化存储时使用）
	memScores map[string]*NodeScore
}

// NewScorer 创建评分器
func NewScorer() *Scorer {
	return &Scorer{
		store:      nil,
		memScores: make(map[string]*NodeScore),
	}
}

// NewScorerWithStore 创建带持久化的评分器
func NewScorerWithStore(store ScoreStore) *Scorer {
	s := &Scorer{
		store:      store,
		memScores: make(map[string]*NodeScore),
	}

	// 从存储加载已有评分
	if store != nil {
		if scores, err := store.LoadAll(); err == nil {
			log.Printf("[Trust] 从存储加载了 %d 条信任评分记录", len(scores))
		}
	}

	return s
}

// SetStore 设置评分存储
func (s *Scorer) SetStore(store ScoreStore) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.store = store
}

// GetScore 获取节点评分
func (s *Scorer) GetScore(nodeID string) (int, string) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	// 优先从存储加载
	if s.store != nil {
		if score, err := s.store.Load(nodeID); err == nil && score != nil {
			level := s.computeLevel(score.Score)
			return score.Score, string(level)
		}
	}

	// 从内存缓存加载
	if score, ok := s.memScores[nodeID]; ok {
		return score.Score, string(score.Level)
	}

	return InitialScore, string(LevelNormal)
}

// GetNodeScore 获取完整节点评分信息
func (s *Scorer) GetNodeScore(nodeID string) *NodeScore {
	s.mu.RLock()
	defer s.mu.RUnlock()

	// 尝试从存储加载
	if s.store != nil {
		if score, err := s.store.Load(nodeID); err == nil && score != nil {
			return score
		}
	}

	// 返回默认评分
	return &NodeScore{
		NodeID:     nodeID,
		Score:      InitialScore,
		Level:      LevelNormal,
		LastUpdate: time.Now(),
	}
}

// GetAllScores 获取所有节点评分
func (s *Scorer) GetAllScores() map[string]*NodeScore {
	s.mu.RLock()
	defer s.mu.RUnlock()

	scores := make(map[string]*NodeScore)

	if s.store != nil {
		if loaded, err := s.store.LoadAll(); err == nil {
			for id, score := range loaded {
				scores[id] = score
			}
		}
	}

	return scores
}

// computeLevel 计算评分级别
func (s *Scorer) computeLevel(score int) ScoreLevel {
	if score >= ScoreWarning {
		return LevelNormal
	} else if score >= ScoreFrozen {
		return LevelWarning
	}
	return LevelFrozen
}

// RecordStoreSuccess 记录成功存储
func (s *Scorer) RecordStoreSuccess(nodeID string) {
	s.recordEvent(nodeID, ScoreStoreSuccess)
}

// RecordStoreFailure 记录存储失败
func (s *Scorer) RecordStoreFailure(nodeID string) {
	s.recordEvent(nodeID, ScoreStoreFailure)
}

// RecordPDPFailure 记录 PDP 失败
func (s *Scorer) RecordPDPFailure(nodeID string) {
	s.recordEvent(nodeID, ScorePDPFailure)
}

// RecordSLAViolation 记录 SLA 违约
func (s *Scorer) RecordSLAViolation(nodeID string) {
	s.recordEvent(nodeID, ScoreSLAViolation)
}

// RecordFraud 记录欺诈行为 (黑名单)
func (s *Scorer) RecordFraud(nodeID string) {
	s.recordEvent(nodeID, ScoreFraudDetected)
}

// recordEvent 记录事件
func (s *Scorer) recordEvent(nodeID string, delta int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	score := &NodeScore{
		NodeID:     nodeID,
		Score:      InitialScore,
		Level:      LevelNormal,
		LastUpdate: now,
	}

	// 优先从存储加载
	if s.store != nil {
		if existing, err := s.store.Load(nodeID); err == nil && existing != nil {
			score = existing
		}
	} else if existing, ok := s.memScores[nodeID]; ok {
		// 从内存缓存加载
		score = existing
	}

	score.Score += delta
	score.Level = s.computeLevel(score.Score)
	score.LastUpdate = now

	// 限制范围
	if score.Score > 100 {
		score.Score = 100
	}
	if score.Score < -1000 {
		score.Score = -1000
	}

	// 持久化保存
	if s.store != nil {
		if err := s.store.Save(nodeID, score); err != nil {
			log.Printf("[Trust] 保存评分失败: %v", err)
		}
	} else {
		// 保存到内存缓存
		s.memScores[nodeID] = score
	}
}
