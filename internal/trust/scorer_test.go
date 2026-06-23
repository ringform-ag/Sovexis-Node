package trust

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestScorer_GetScore_Default(t *testing.T) {
	scorer := NewScorer()
	score, level := scorer.GetScore("unknown-node")
	if score != InitialScore {
		t.Errorf("期望默认评分 %d，实际 %d", InitialScore, score)
	}
	if level != string(LevelNormal) {
		t.Errorf("期望默认级别 %s，实际 %s", LevelNormal, level)
	}
}

func TestScorer_RecordStoreSuccess(t *testing.T) {
	scorer := NewScorer()
	scorer.RecordStoreSuccess("test-node")

	score, _ := scorer.GetScore("test-node")
	if score != InitialScore+ScoreStoreSuccess {
		t.Errorf("期望评分 %d，实际 %d", InitialScore+ScoreStoreSuccess, score)
	}
}

func TestScorer_RecordStoreFailure(t *testing.T) {
	scorer := NewScorer() // 每个测试使用新的实例
	scorer.RecordStoreFailure("test-node-failure")

	score, level := scorer.GetScore("test-node-failure")
	// 50 + (-15) = 35, 35 >= ScoreWarning(30) → LevelNormal
	if score != InitialScore+ScoreStoreFailure {
		t.Errorf("期望评分 %d，实际 %d", InitialScore+ScoreStoreFailure, score)
	}
	if level != string(LevelNormal) {
		t.Errorf("期望级别 %s，实际 %s", LevelNormal, level)
	}
}

func TestScorer_RecordFraud(t *testing.T) {
	scorer := NewScorer() // 每个测试使用新的实例
	scorer.RecordFraud("bad-node")

	score, level := scorer.GetScore("bad-node")
	// 欺诈检测: delta = -999 <= -100 → IsMalicious = true, score = 0
	if score != 0 {
		t.Errorf("恶意节点评分应为 0，实际 %d", score)
	}
	if level != string(LevelFrozen) {
		t.Errorf("期望冻结级别 %s，实际 %s", LevelFrozen, level)
	}
	// Verify IsBlacklisted
	if !scorer.IsBlacklisted("bad-node") {
		t.Error("恶意节点应被标记为黑名单")
	}
}

func TestScorer_ScoreClamping(t *testing.T) {
	scorer := NewScorer()

	// 多次成功应限制在 200（Phase 2: 服务商维度扩展后上限提高）
	for i := 0; i < 20; i++ {
		scorer.RecordStoreSuccess("high-node")
	}
	score, _ := scorer.GetScore("high-node")
	if score > 200 {
		t.Errorf("评分不应超过 200，实际 %d", score)
	}
}

func TestScorer_ComputeLevel(t *testing.T) {
	scorer := &Scorer{}

	tests := []struct {
		score    int
		expected ScoreLevel
	}{
		{100, LevelNormal},
		{50, LevelNormal},
		{31, LevelNormal},
		{30, LevelNormal}, // >= ScoreWarning (30) → Normal
		{29, LevelWarning}, // < ScoreWarning 但 >= ScoreFrozen (10)
		{20, LevelWarning},
		{11, LevelWarning},
		{10, LevelWarning}, // >= ScoreFrozen (10) → Warning
		{0, LevelFrozen},   // < ScoreFrozen (10) → Frozen
		{-100, LevelFrozen},
	}

	for _, tt := range tests {
		level := scorer.computeLevel(tt.score)
		if level != tt.expected {
			t.Errorf("评分 %d: 期望 %s，实际 %s", tt.score, tt.expected, level)
		}
	}
}

func TestNodeScore_Marshal_Unmarshal(t *testing.T) {
	original := &NodeScore{
		NodeID:     "test-node-id",
		Score:      75,
		Level:      LevelNormal,
		LastUpdate: time.Now(),
	}

	data, err := original.Marshal()
	if err != nil {
		t.Fatalf("Marshal 失败: %v", err)
	}

	restored := &NodeScore{}
	if err := restored.Unmarshal(data); err != nil {
		t.Fatalf("Unmarshal 失败: %v", err)
	}

	if restored.NodeID != original.NodeID {
		t.Errorf("NodeID 不匹配: %s vs %s", restored.NodeID, original.NodeID)
	}
	if restored.Score != original.Score {
		t.Errorf("Score 不匹配: %d vs %d", restored.Score, original.Score)
	}
	if restored.Level != original.Level {
		t.Errorf("Level 不匹配: %s vs %s", restored.Level, original.Level)
	}
}

func TestPebbleScoreStore(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "trust-test-*")
	if err != nil {
		t.Fatalf("创建临时目录失败: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	store, err := NewScoreStore(tmpDir)
	if err != nil {
		t.Fatalf("创建存储失败: %v", err)
	}
	defer store.Close()

	// 测试保存和加载 CreditProfile
	profile := &CreditProfile{
		NodeDID:     "peer-node-1",
		Score:       85,
		Level:       5,
		Experience:  5000,
		AuditStatus: AuditObserving,
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
	}

	if err := store.Save("peer-node-1", profile); err != nil {
		t.Fatalf("Save 失败: %v", err)
	}

	loaded, err := store.Load("peer-node-1")
	if err != nil {
		t.Fatalf("Load 失败: %v", err)
	}
	if loaded == nil {
		t.Fatal("加载结果为空")
	}
	if loaded.Score != 85 {
		t.Errorf("期望评分 85，实际 %d", loaded.Score)
	}

	// 测试加载不存在的记录
	nilProfile, err := store.Load("non-existent")
	if err != nil {
		t.Fatalf("Load 不存在的记录失败: %v", err)
	}
	if nilProfile != nil {
		t.Error("不存在的记录应返回 nil")
	}
}

func TestPebbleScoreStore_LoadAll(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "trust-test-*")
	if err != nil {
		t.Fatalf("创建临时目录失败: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	store, err := NewScoreStore(tmpDir)
	if err != nil {
		t.Fatalf("创建存储失败: %v", err)
	}
	defer store.Close()

	// 保存多个 CreditProfile
	for i := 1; i <= 5; i++ {
		nodeDid := "node-" + string(rune('0'+i))
		profile := &CreditProfile{
			NodeDID:     nodeDid,
			Score:       50 + i*10,
			Level:       i,
			AuditStatus: AuditObserving,
			CreatedAt:   time.Now(),
			UpdatedAt:   time.Now(),
		}
		if err := store.Save(nodeDid, profile); err != nil {
			t.Fatalf("Save 失败: %v", err)
		}
	}

	// 加载所有
	all, err := store.LoadAll()
	if err != nil {
		t.Fatalf("LoadAll 失败: %v", err)
	}
	if len(all) != 5 {
		t.Errorf("期望 5 条记录，实际 %d", len(all))
	}
}

func TestScorerWithStore(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "trust-test-*")
	if err != nil {
		t.Fatalf("创建临时目录失败: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	store, err := NewScoreStore(tmpDir)
	if err != nil {
		t.Fatalf("创建存储失败: %v", err)
	}
	defer store.Close()

	// 创建带存储的评分器
	scorer := NewScorerWithStore(store)

	// 记录事件
	scorer.RecordStoreSuccess("new-peer")

	// 验证评分
	score, level := scorer.GetScore("new-peer")
	if score != InitialScore+ScoreStoreSuccess {
		t.Errorf("期望评分 %d，实际 %d", InitialScore+ScoreStoreSuccess, score)
	}
	if level != string(LevelNormal) {
		t.Errorf("期望级别 normal，实际 %s", level)
	}
}

// 测试占位符，确保目录存在
var _ = filepath.Join
