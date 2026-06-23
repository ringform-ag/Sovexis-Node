package steward

import (
	"strings"
	"sync"
)

// ── Phase 5: Scene Classifier ──

// SceneType represents a conversation scene category.
type SceneType = string

const (
	SceneTechnical  SceneType = "technical"
	SceneCasual     SceneType = "casual"
	SceneDecision   SceneType = "decision"
	SceneReport     SceneType = "report"
	SceneLearning   SceneType = "learning"
	SceneEmotional  SceneType = "emotional"
)

// SceneRule maps keywords to a scene type.
type SceneRule struct {
	Keywords []string  `json:"keywords"`
	Scene    SceneType `json:"scene"`
}

// SceneClassifier classifies conversation messages into scene types.
type SceneClassifier struct {
	mu      sync.RWMutex
	rules   []SceneRule
	history []sceneRecord
}

type sceneRecord struct {
	Message   string    `json:"message"`
	Predicted SceneType `json:"predicted"`
	Actual    SceneType `json:"actual"`
	Timestamp int64     `json:"timestamp"`
}

// NewSceneClassifier creates a classifier with default keyword rules.
func NewSceneClassifier() *SceneClassifier {
	sc := &SceneClassifier{
		rules: []SceneRule{
			{Keywords: []string{"合约", "交易", "支付", "签名", "质押", "公钥", "加密", "nonce", "api", "端点", "config", "配置"}, Scene: SceneTechnical},
			{Keywords: []string{"你好", "谢谢", "晚安", "早安", "再见", "哈哈", "嘻嘻"}, Scene: SceneCasual},
			{Keywords: []string{"选择", "要不要", "是否", "怎么选", "选哪个", "帮我决定", "你觉得"}, Scene: SceneDecision},
			{Keywords: []string{"汇报", "摘要", "概况", "状态", "运行", "报告", "总结"}, Scene: SceneReport},
			{Keywords: []string{"教我", "学习", "记住", "我希望你", "你应该", "以后"}, Scene: SceneLearning},
			{Keywords: []string{"难过", "开心", "生气", "累", "烦", "想哭", "担心", "害怕", "感动"}, Scene: SceneEmotional},
		},
	}
	return sc
}

// Classify predicts the scene for a given user message.
func (sc *SceneClassifier) Classify(message string) SceneType {
	sc.mu.RLock()
	defer sc.mu.RUnlock()
	lower := strings.ToLower(message)
	for _, rule := range sc.rules {
		for _, kw := range rule.Keywords {
			if strings.Contains(lower, kw) {
				return rule.Scene
			}
		}
	}
	return SceneCasual
}

// AdjustRule adds or updates a keyword rule based on user correction.
func (sc *SceneClassifier) AdjustRule(scene SceneType, keywords []string) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	// Remove existing rule for this scene
	for i, r := range sc.rules {
		if r.Scene == scene {
			sc.rules = append(sc.rules[:i], sc.rules[i+1:]...)
			break
		}
	}
	sc.rules = append(sc.rules, SceneRule{Keywords: keywords, Scene: scene})
}

// RecordPrediction logs a prediction for accuracy tracking.
func (sc *SceneClassifier) RecordPrediction(message string, predicted, actual SceneType, ts int64) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	sc.history = append(sc.history, sceneRecord{Message: message, Predicted: predicted, Actual: actual, Timestamp: ts})
	if len(sc.history) > 200 { sc.history = sc.history[len(sc.history)-200:] }
}

// GetAccuracy returns prediction accuracy from recorded history.
func (sc *SceneClassifier) GetAccuracy() float64 {
	sc.mu.RLock()
	defer sc.mu.RUnlock()
	if len(sc.history) == 0 { return 0 }
	correct := 0
	for _, r := range sc.history {
		if r.Predicted == r.Actual { correct++ }
	}
	return float64(correct) / float64(len(sc.history))
}
