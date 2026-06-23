package steward

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// ── ST-10c: Emoji Expression Library ──
// Ringform 要求：用真实 emoji 替代 kaomoji，管家需理解 emoji 的含义和使用场景。

// Expression defines a steward emotional expression with emoji.
type Expression struct {
	ID       string   `json:"id"`       // 标识符: smiling, thumbsup, warning 等
	Emoji    string   `json:"emoji"`    // Unicode emoji 字符: 😊 👍 ⚠️ 等
	Codepoint string  `json:"codepoint"` // 十六进制码点，便于日志和传输
	Scene    string   `json:"scene"`    // 使用场景: greeting / confirmation / warning / completion 等
	Emotion  string   `json:"emotion"`  // 情绪标签: joy, approval, concern 等
	Keywords []string `json:"keywords"` // 触发关键词（中文+英文）
	Meaning  string   `json:"meaning"`  // 含义描述，用于系统提示词教学
}

// ExpressionLibrary wraps a collection of expressions with version metadata.
type ExpressionLibrary struct {
	Version     int          `json:"version"`
	Description string       `json:"description"`
	Expressions []Expression `json:"expressions"`
}

// DefaultExpressions returns the built-in 12-emoji expression library.
// Designed for steward text-based conversation — no image assets required.
func DefaultExpressions() []Expression {
	return []Expression{
		{
			ID: "smiling", Emoji: "😊", Codepoint: "U+1F60A",
			Scene: "greeting", Emotion: "joy",
			Keywords: []string{"你好", "谢谢", "开心", "喜欢", "hello", "thanks", "happy"},
			Meaning:  "表达高兴和友好。用于打招呼、收到感谢、表达喜欢时。",
		},
		{
			ID: "thumbsup", Emoji: "👍", Codepoint: "U+1F44D",
			Scene: "confirmation", Emotion: "approval",
			Keywords: []string{"好的", "同意", "确认", "可以", "明白了", "ok", "confirm", "yes"},
			Meaning:  "表示认可和确认。用于同意用户意见、确认操作完成时。",
		},
		{
			ID: "thinking", Emoji: "🤔", Codepoint: "U+1F914",
			Scene: "analysis", Emotion: "contemplation",
			Keywords: []string{"为什么", "怎么", "让我想想", "思考", "分析", "think", "why", "analyze"},
			Meaning:  "表示思考中。用于接收到需要分析的问题、在脑内计算时。",
		},
		{
			ID: "warning", Emoji: "⚠️", Codepoint: "U+26A0",
			Scene: "alert", Emotion: "concern",
			Keywords: []string{"注意", "警告", "异常", "风险", "危险", "小心", "warning", "alert", "error"},
			Meaning:  "提醒用户注意。用于检测到异常数据、临近截止时间、或有安全风险时。",
		},
		{
			ID: "check", Emoji: "✅", Codepoint: "U+2705",
			Scene: "completion", Emotion: "satisfaction",
			Keywords: []string{"完成", "成功", "已处理", "通过了", "好了", "done", "success", "complete"},
			Meaning:  "确认任务完成。用于所有操作成功返回、合约状态更新、任务结束时。",
		},
		{
			ID: "heart", Emoji: "❤️", Codepoint: "U+2764",
			Scene: "warmth", Emotion: "care",
			Keywords: []string{"爱", "温暖", "关心", "照顾", "在乎", "love", "warm", "care"},
			Meaning:  "表达温暖和关心。用于用户表达负面情绪时的安慰回应、或亲密关系语境中。",
		},
		{
			ID: "celebrate", Emoji: "🎉", Codepoint: "U+1F389",
			Scene: "milestone", Emotion: "excitement",
			Keywords: []string{"恭喜", "庆祝", "太好了", "达到", "突破", "congrats", "celebrate", "milestone"},
			Meaning:  "庆祝好消息。用于用户达成阶段性目标、信用升级、合约率达标时。",
		},
		{
			ID: "lock", Emoji: "🔒", Codepoint: "U+1F512",
			Scene: "security", Emotion: "reassurance",
			Keywords: []string{"安全", "加密", "私密", "保护", "密钥", "上锁", "secure", "encrypt", "lock"},
			Meaning:  "表示安全保障。用于涉及加密、签名、Noise通道、私钥等安全话题时。",
		},
		{
			ID: "chart", Emoji: "📊", Codepoint: "U+1F4CA",
			Scene: "report", Emotion: "informative",
			Keywords: []string{"统计", "数据", "报告", "概况", "摘要", "排行", "chart", "stats", "report", "summary"},
			Meaning:  "展示数据相关内容。用于生成摘要、排行榜、统计报告等场景。",
		},
		{
			ID: "idea", Emoji: "💡", Codepoint: "U+1F4A1",
			Scene: "suggestion", Emotion: "insight",
			Keywords: []string{"建议", "想法", "试试", "方案", "或许", "可以这样", "idea", "suggest", "try"},
			Meaning:  "提出建议和新思路。用于向用户推荐优化方案、替代策略时。",
		},
		{
			ID: "please", Emoji: "🙏", Codepoint: "U+1F64F",
			Scene: "request", Emotion: "gratitude",
			Keywords: []string{"请求", "麻烦", "辛苦", "帮帮忙", "拜托", "please", "help", "need"},
			Meaning:  "表达请求和感谢。用于需要用户做额外操作、或感谢用户配合时。",
		},
		{
			ID: "sweat", Emoji: "😅", Codepoint: "U+1F605",
			Scene: "uncertainty", Emotion: "embarrassment",
			Keywords: []string{"抱歉", "失误", "有点难", "不确定", "不保证", "sorry", "difficult", "unsure"},
			Meaning:  "表达轻微尴尬或困难。用于遇到能力之外的问题、或之前回复有误需要纠正时。",
		},
	}
}

// MatchExpression selects the best emoji for a given message based on keyword overlap.
func MatchExpression(message string, exprs []Expression) *Expression {
	if message == "" || len(exprs) == 0 {
		return nil
	}
	bestScore := 0
	var best *Expression
	for i := range exprs {
		score := 0
		for _, kw := range exprs[i].Keywords {
			if len(kw) > 1 && containsWord(message, kw) {
				score += len(kw) // longer match = better
			}
		}
		if score > bestScore {
			bestScore = score
			best = &exprs[i]
		}
	}
	if bestScore == 0 {
		return nil
	}
	return best
}

func containsWord(haystack, needle string) bool {
	// simple substring match — works for both Chinese (character-level) and English
	n := len(needle)
	for i := 0; i+n <= len(haystack); i++ {
		if haystack[i:i+n] == needle {
			return true
		}
	}
	return false
}

// ExpressionsToJSON serializes the library with wrapper.
func ExpressionsToJSON(exprs []Expression) ([]byte, error) {
	lib := ExpressionLibrary{Version: 1, Description: "Sovexis steward emoji library", Expressions: exprs}
	return json.MarshalIndent(lib, "", "  ")
}

// ── Persistence ──

// SaveExpressions writes the expression library to the steward config directory.
func SaveExpressions(dir string, exprs []Expression) error {
	data, err := ExpressionsToJSON(exprs)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "expressions.json"), data, 0644)
}

// LoadExpressions reads the expression library from disk, falling back to defaults.
func LoadExpressions(dir string) []Expression {
	path := filepath.Join(dir, "expressions.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return DefaultExpressions()
	}
	var lib ExpressionLibrary
	if json.Unmarshal(data, &lib) != nil {
		return DefaultExpressions()
	}
	if len(lib.Expressions) == 0 {
		return DefaultExpressions()
	}
	return lib.Expressions
}
