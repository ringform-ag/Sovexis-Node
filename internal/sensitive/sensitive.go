// Package sensitive 提供通用敏感词过滤。
// Node 端使用中国通用敏感词库在节点命名时进行校验。
package sensitive

import "strings"

// blocked contains common blocked keywords.
// This is a minimal reference list; a full list should be loaded from config.
var blocked = []string{
	// 政治/分裂
	"台独", "藏独", "疆独", "港独", "法轮功", "屌",
	// 暴力
	"恐怖袭击", "炸弹制作",
	// 色情
	"色情", "裸体", "性交", "肛交", "口交", "卖淫", "嫖娼",
	// 毒品
	"海洛因", "冰毒", "摇头丸", "大麻", "可卡因",
	// 赌博
	"赌博", "赌场", "博彩",
}

// Check 检查 text 是否包含敏感词。
// 大小写不敏感，匹配子串。
// 返回 true 表示通过（无不敏感词），false 表示被拦截。
func Check(text string) bool {
	lower := strings.ToLower(text)
	for _, w := range blocked {
		if strings.Contains(lower, strings.ToLower(w)) {
			return false
		}
	}
	return true
}

// List 返回所有屏蔽词（用于调试和管理界面）。
func List() []string {
	result := make([]string, len(blocked))
	copy(result, blocked)
	return result
}
