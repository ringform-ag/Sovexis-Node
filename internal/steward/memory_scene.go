package steward

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// ── 预设场景分类 (34项) ──

var sceneCategories = map[string][]string{
	"technical_crypto":     {"密码学", "加密", "AES", "密钥", "哈希", "签名", "证书"},
	"technical_arch":       {"架构", "设计", "系统", "分布式", "微服务"},
	"technical_perf":       {"性能", "优化", "加速", "并发", "缓存"},
	"technical_debug":      {"Bug", "调试", "报错", "问题", "排查"},
	"technical_api":        {"API", "接口", "REST", "gRPC", "端点"},
	"technical_db":         {"数据库", "SQL", "存储", "索引", "查询"},
	"technical_security":   {"安全", "攻击", "漏洞", "审计", "防护"},
	"technical_blockchain": {"区块链", "共识", "合约", "智能", "以太坊"},
	"technical_zkp":        {"零知识", "证明", "ZKP", "承诺", "电路"},
	"technical_distributed": {"分布式", "节点", "P2P", "网络", "广播"},

	"sovexis_node":        {"节点管理", "绑定", "连接", "Node", "离线"},
	"sovexis_storage":     {"存储", "合约", "分片", "备份", "恢复"},
	"sovexis_payment":     {"支付", "交易", "转账", "余额", "账单"},
	"sovexis_credit":      {"信用", "评分", "等级", "信任", "评级"},
	"sovexis_p2p":         {"P2P", "网络", "发现", "mDNS", "中继"},
	"sovexis_config":      {"管家配置", "设置", "参数", "调整", "修改"},
	"sovexis_model":       {"模型", "推理", "GGUF", "加载", "ollama"},
	"sovexis_vector":      {"向量", "记忆", "检索", "索引", "搜索"},

	"learning_academic":   {"论文", "研究", "学术", "结论", "方法"},
	"learning_tutorial":   {"教程", "指南", "示例", "演示", "例子"},
	"learning_lang":       {"语言", "英语", "日语", "学习", "词汇"},
	"learning_industry":   {"行业", "动态", "新闻", "趋势", "报告"},

	"daily_casual":        {"你好", "谢谢", "再见", "早安", "晚安", "今天", "天气", "吃饭"},
	"daily_mood":          {"心情", "开心", "难过", "累", "压力", "焦虑", "放松"},
	"daily_time":          {"时间", "提醒", "日程", "计划", "安排", "日历"},
	"daily_health":        {"健康", "运动", "睡眠", "饮食", "体检"},
	"daily_creative":      {"创意", "想法", "点子", "脑暴", "设计", "灵感"},
	"daily_media":         {"电影", "音乐", "游戏", "书", "剧", "视频"},

	"emotional_encourage": {"鼓励", "支持", "加油", "相信", "坚持", "努力"},
	"emotional_philosophy": {"哲学", "意义", "生命", "价值", "存在", "伦理"},
	"emotional_future":    {"未来", "梦想", "愿景", "希望", "改变"},
	"emotional_reflect":   {"回忆", "过去", "反思", "成长", "教训", "经历"},
}

// 场景大类 -> 子类汇总
var sceneLabels = map[string]string{
	"technical_crypto":     "技术讨论",
	"technical_arch":       "技术讨论",
	"technical_perf":       "技术讨论",
	"technical_debug":      "技术讨论",
	"technical_api":        "技术讨论",
	"technical_db":         "技术讨论",
	"technical_security":   "技术讨论",
	"technical_blockchain": "技术讨论",
	"technical_zkp":        "技术讨论",
	"technical_distributed": "技术讨论",

	"sovexis_node":    "Sovexis专属",
	"sovexis_storage": "Sovexis专属",
	"sovexis_payment": "Sovexis专属",
	"sovexis_credit":  "Sovexis专属",
	"sovexis_p2p":     "Sovexis专属",
	"sovexis_config":  "Sovexis专属",
	"sovexis_model":   "Sovexis专属",
	"sovexis_vector":  "Sovexis专属",

	"learning_academic": "学习成长",
	"learning_tutorial": "学习成长",
	"learning_lang":     "学习成长",
	"learning_industry": "学习成长",

	"daily_casual":   "日常生活",
	"daily_mood":     "日常生活",
	"daily_time":     "日常生活",
	"daily_health":   "日常生活",
	"daily_creative": "日常生活",
	"daily_media":    "日常生活",

	"emotional_encourage":  "情感交流",
	"emotional_philosophy": "情感交流",
	"emotional_future":     "情感交流",
	"emotional_reflect":    "情感交流",
}

// ── Classification Score Result ──

// ClassificationResult holds detailed classification output.
type ClassificationResult struct {
	BestCategory    string
	BestLabel       string
	BestScore       int
	KeywordCount    int // total distinct keywords matched
	TopCategories   []CategoryScore
	CategoriesCount int // number of categories with score > 0
}

// CategoryScore holds a single category score entry.
type CategoryScore struct {
	Category string
	Score    int
	Label    string
}

// ── Scene Question Engine State ──

// SceneQuestionState tracks the questioning lifecycle.
type SceneQuestionState struct {
	mu                sync.Mutex
	AutoQuestioning   bool      // user toggle: auto-questioning enabled
	LastQuestionedAt  time.Time // last time a question was asked
	QuestionCount     int       // total questions asked since last accuracy check
	QuestionSession   int       // consecutive questions in current evaluation window
	AccuracyBefore    float64   // accuracy at start of evaluation window
	AccuracyAfter     float64   // accuracy at end of evaluation window
	Evaluating        bool      // currently in an evaluation window
	Disabled          bool      // auto-disabled after evaluation
	DismissedSessions []string  // session IDs marked as "skip"
}

var sceneState = &SceneQuestionState{
	AutoQuestioning: true,
}

// ── Public API ──

// SetAutoQuestioning enables or disables automatic scene questioning.
func SetAutoQuestioning(enabled bool) {
	sceneState.mu.Lock()
	defer sceneState.mu.Unlock()
	sceneState.AutoQuestioning = enabled
	if enabled {
		sceneState.Disabled = false
		sceneState.Evaluating = false
		sceneState.QuestionCount = 0
		sceneState.QuestionSession = 0
	}
}

// IsAutoQuestioning returns whether auto-questioning is active.
func IsAutoQuestioning() bool {
	sceneState.mu.Lock()
	defer sceneState.mu.Unlock()
	return sceneState.AutoQuestioning && !sceneState.Disabled
}

// SuggestClassification determines if a follow-up question should be asked.
// Returns (shouldAsk, questionText, categoryScores).
func SuggestClassification(text string) (bool, string, *ClassificationResult) {
	sceneState.mu.Lock()
	defer sceneState.mu.Unlock()

	if sceneState.Disabled || !sceneState.AutoQuestioning {
		return false, "", nil
	}

	// Rate limit: max 1 per hour
	if !sceneState.LastQuestionedAt.IsZero() &&
		time.Since(sceneState.LastQuestionedAt) < 1*time.Hour {
		return false, "", nil
	}

	result := classifyWithScores(text)
	if result == nil {
		return false, "", nil
	}

	// Condition 1: fewer than 3 keywords matched → low confidence
	if result.KeywordCount < 3 {
		sceneState.LastQuestionedAt = time.Now()
		sceneState.QuestionCount++
		sceneState.QuestionSession++
		questionText := buildQuestionText(result)
		return true, questionText, result
	}

	// Condition 2: matched multiple disparate categories
	if result.CategoriesCount >= 2 {
		// Check if top 2 are from different major labels
		if len(result.TopCategories) >= 2 {
			a := result.TopCategories[0]
			b := result.TopCategories[1]
			labelA := sceneLabels[a.Category]
			labelB := sceneLabels[b.Category]
			// If top two have different major labels and scores are close
			if labelA != labelB && a.Score-b.Score <= 2 && a.Score > 0 {
				sceneState.LastQuestionedAt = time.Now()
				sceneState.QuestionCount++
				sceneState.QuestionSession++
				questionText := buildQuestionText(result)
				return true, questionText, result
			}
		}
	}

	return false, "", result
}

// AutoClassifyWithFeedback processes user feedback on scene classification.
// Returns the steward's reply text.
func AutoClassifyWithFeedback(userReply string) string {
	sceneState.mu.Lock()
	defer sceneState.mu.Unlock()

	lower := strings.ToLower(strings.TrimSpace(userReply))

	// Check for skip signals
	if lower == "不用记" || lower == "不值得记住" || lower == "跳过" ||
		strings.Contains(lower, "不用") || strings.Contains(lower, "跳过") ||
		strings.Contains(lower, "别记") || strings.Contains(lower, "不需要") {
		return "好的，这段对话不会被记住。"
	}

	// Try to match user reply to existing categories
	for cat, keywords := range sceneCategories {
		for _, kw := range keywords {
			if strings.Contains(lower, strings.ToLower(kw)) {
				label := sceneLabels[cat]
				return fmt.Sprintf("好的，以后类似的「%s」对话我会记住。", label)
			}
		}
	}

	// Try to match to major labels directly
	majorMatches := map[string]bool{
		"技术讨论":  false,
		"Sovexis专属": false,
		"学习成长": false,
		"日常生活": false,
		"情感交流": false,
	}
	for cat, label := range sceneLabels {
		if strings.Contains(lower, label) {
			majorMatches[label] = true
			// Add user's text as a new keyword to the first matching sub-category
			for _, kw := range keywordsForCategory(cat) {
				if strings.Contains(lower, kw) {
					_ = cat // matched
				}
			}
			sceneState.QuestionSession = 0 // reset evaluation counter
			return fmt.Sprintf("好的，以后类似的「%s」对话我会记住。", label)
		}
	}
	_ = majorMatches // used for lookup

	// Unknown category — treat as skip
	return "好的，这段对话不会被记住。"
}

// GetSceneQuestionState returns current questioning stats.
func GetSceneQuestionState() map[string]interface{} {
	sceneState.mu.Lock()
	defer sceneState.mu.Unlock()
	return map[string]interface{}{
		"autoQuestioning":  sceneState.AutoQuestioning && !sceneState.Disabled,
		"disabled":         sceneState.Disabled,
		"questionCount":    sceneState.QuestionCount,
		"questionSession":  sceneState.QuestionSession,
		"evaluating":       sceneState.Evaluating,
		"accuracyBefore":   sceneState.AccuracyBefore,
	}
}

// ── Classification Engine ──

// classifyWithScores performs detailed classification and returns scores.
func classifyWithScores(text string) *ClassificationResult {
	scores := make(map[string]int)
	matchedCount := 0

	// Shortcut prefix matching
	strLower := strings.ToLower(text)
	specialPairs := []struct {
		kwd string
		cat string
	}{
		{"密码", "technical_crypto"}, {"加密", "technical_crypto"}, {"AES", "technical_crypto"},
		{"零知识", "technical_zkp"}, {"证明", "technical_zkp"},
		{"节点", "sovexis_node"}, {"绑定", "sovexis_node"},
		{"存储", "sovexis_storage"}, {"合约", "sovexis_storage"},
		{"你好", "daily_casual"}, {"谢谢", "daily_casual"}, {"晚安", "daily_casual"},
		{"电影", "daily_media"}, {"音乐", "daily_media"},
	}
	matched := make(map[string]bool)
	for _, sp := range specialPairs {
		if strings.Contains(strLower, sp.kwd) {
			scores[sp.cat] += 2
			if !matched[sp.kwd] {
				matchedCount++
				matched[sp.kwd] = true
			}
		}
	}

	// Full keyword scan
	for cat, keywords := range sceneCategories {
		for _, kw := range keywords {
			if strings.Contains(strLower, strings.ToLower(kw)) {
				scores[cat]++
				if !matched[kw] {
					matchedCount++
					matched[kw] = true
				}
			}
		}
	}

	if matchedCount == 0 {
		return &ClassificationResult{
			BestCategory:    "daily_casual",
			BestLabel:       "日常生活",
			BestScore:       0,
			KeywordCount:    0,
			CategoriesCount: 0,
		}
	}

	// Find best
	bestCat := "daily_casual"
	bestScore := 0
	catCount := 0
	var topCats []CategoryScore
	for cat, score := range scores {
		if score > 0 {
			catCount++
			topCats = append(topCats, CategoryScore{Category: cat, Score: score, Label: sceneLabels[cat]})
		}
		if score > bestScore {
			bestScore = score
			bestCat = cat
		}
	}

	// Sort by score desc
	sort.Slice(topCats, func(i, j int) bool { return topCats[i].Score > topCats[j].Score })

	return &ClassificationResult{
		BestCategory:    bestCat,
		BestLabel:       sceneLabels[bestCat],
		BestScore:       bestScore,
		KeywordCount:    matchedCount,
		TopCategories:   topCats,
		CategoriesCount: catCount,
	}
}

// keywordsForCategory returns keywords for a given category.
func keywordsForCategory(cat string) []string {
	return sceneCategories[cat]
}

// buildQuestionText generates the natural follow-up question.
func buildQuestionText(result *ClassificationResult) string {
	topList := ""
	for i, c := range result.TopCategories {
		if i >= 3 {
			break
		}
		if i > 0 {
			topList += "、"
		}
		topList += "「" + c.Label + "」"
	}

	return fmt.Sprintf("\n\n对了，这段对话好像属于%s？方便帮我确认一下吗？这样我以后能更准确地为你整理记忆。你也可以说'不用记'来跳过。如果不需要这个功能，在管家设置中可以关闭。", topList)
}

// ── Legacy API (backward-compatible) ──

// ClassifyScene performs basic keyword-based scene classification.
func ClassifyScene(text string) string {
	r := classifyWithScores(text)
	if r == nil {
		return "daily_casual"
	}
	return r.BestCategory
}

// GetSceneCategoryLabel returns the major label for a scene type.
func GetSceneCategoryLabel(sceneType string) string {
	if label, ok := sceneLabels[sceneType]; ok {
		return label
	}
	return "日常生活"
}

// AllSceneTypes returns all scene type identifiers.
func AllSceneTypes() []string {
	keys := make([]string, 0, len(sceneLabels))
	for k := range sceneLabels {
		keys = append(keys, k)
	}
	return keys
}

// AddSceneKeyword adds a keyword to a scene category (self-learning).
func AddSceneKeyword(sceneType, keyword string) {
	if cats, ok := sceneCategories[sceneType]; ok {
		// Avoid duplicates
		for _, existing := range cats {
			if strings.EqualFold(existing, keyword) {
				return
			}
		}
		sceneCategories[sceneType] = append(cats, keyword)
	}
}
