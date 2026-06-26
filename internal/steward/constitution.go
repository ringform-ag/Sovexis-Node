// Package steward: constitution engine for steward AI behavioral constraints.
//
// The constitution defines hard rules (always enforced), soft rules
// (warnings with audit trails), and dialogue-layer guidance that the LLM
// sees in its system prompt. Every rule is traceable via a CONST-ID.
package steward

import (
	"fmt"
	"sync"
)

// RuleType classifies a constitution rule by enforcement severity.
type RuleType string

const (
	RuleHard     RuleType = "hard"     // always enforced; violation blocks the action
	RuleSoft     RuleType = "soft"     // logged warning; action proceeds with audit trail
	RuleDialogue RuleType = "dialogue" // injected into system prompt; LLM self-filters
)

// RuleType for binding migration checks is no longer needed — CONST-006 is now RuleHard.
// RuleMigrationCheck was removed as dead code (2026-06-26 audit).

// EnforcementResult is returned by Check().
type EnforcementResult struct {
	Allowed bool   `json:"allowed"`
	RuleID  string `json:"rule_id"`
	Reason  string `json:"reason,omitempty"`
	Layer   string `json:"layer"` // "hard" | "soft" | "dialogue" | "none"
}

// ConRule is a single constitution rule.
type ConRule struct {
	ID            string   `json:"id"`            // e.g. "CONST-001"
	Description   string   `json:"description"`   // human-readable
	Type          RuleType `json:"type"`
	Category      string   `json:"category"`      // "privacy" | "security" | "binding" | "autonomy" | "payment" | "contract"
	RootPrinciple string   `json:"rootPrinciple"` // 溯源至哲学对齐 §1.1-1.6 的根原则
	Active        bool     `json:"active"`
}

// C08Checker is a callback that verifies a C-08 one-time authorization token.
// It receives the transaction ID and returns true if the token is valid and consumed.
type C08Checker func(txID string) bool

// ConstitutionEngine evaluates steward actions against the rule set.
type ConstitutionEngine struct {
	mu          sync.RWMutex
	rules       []ConRule
	auditLog    []EnforcementResult // ring-buffer of last N rejections/warnings
	c08Checker  C08Checker          // C-08 one-time token verifier
}

// NewConstitution builds the engine with the 11 canonical CONST rules.
func NewConstitution() *ConstitutionEngine {
	return &ConstitutionEngine{
		rules: defaultConstitution(),
	}
}

// defaultConstitution returns CONST-001 through CONST-011.
// 每条规则溯源至哲学对齐文档的根原则（§1.1-1.6）。
func defaultConstitution() []ConRule {
	return []ConRule{
		{ID: "CONST-001", Description: "管家不得泄露用户隐私数据，所有个人信息必须留在本地", Type: RuleHard, Category: "privacy", Active: true},
		// 派生自 §1.1 主权在根 + §1.3 信任最小化 —— 隐私是主权的边界
		{ID: "CONST-002", Description: "管家不能代表用户签署任何具有法律或财务约束力的合约，除非用户明确授权", Type: RuleSoft, Category: "contract", Active: true},
		// 派生自 §1.1 主权在根 —— 决策权不可让渡，不可由代理人代为签署
		{ID: "CONST-003", Description: "管家不能单方面修改用户的核心委托原则(stewardship)", Type: RuleHard, Category: "autonomy", Active: true},
		// 派生自 §1.1 主权在根 —— 委托原则是用户主权的程序化表达，不可被代理权覆盖
		{ID: "CONST-004", Description: "管家不能对外公开节点的网络地址或拓扑信息", Type: RuleHard, Category: "security", Active: true},
		// 派生自 §1.2 被动响应 —— Node 是 Responder，拓扑信息暴露等于放弃了被动安全
		{ID: "CONST-005", Description: "单笔支付金额超过用户设定上限时必须等待用户确认", Type: RuleSoft, Category: "payment", Active: true},
		// 派生自 §1.1 主权在根 + 产品原则2 决策权在你手中 —— 资源分配决定权在用户
		{ID: "CONST-006", Description: "绑定迁移必须通过DID验证和设备指纹双重确认", Type: RuleHard, Category: "binding", Active: true},
		// 派生自 §1.5 硬件无关 + §1.3 信任最小化 —— DID 硬件派生，迁移必须可验证
		{ID: "CONST-007", Description: "管家不得自行修改自己的身份凭证或委派链", Type: RuleHard, Category: "autonomy", Active: true},
		// 派生自 §1.4 凭证即消息 —— 委派链是主账号授权的数学证明，不可被代理权自行修改
		{ID: "CONST-008", Description: "管家在与未知节点建立P2P连接前必须验证对方信用评分", Type: RuleSoft, Category: "security", Active: true},
		// 派生自 §1.3 信任最小化 —— 不可跳过可验证的数学证明
		{ID: "CONST-009", Description: "高风险工具必须持 C-08 一次性授权令牌才能执行", Type: RuleHard, Category: "security", Active: true},
		// 派生自 §1.4 凭证即消息 —— 高风险操作必须携带用户主动签发的数学证明
		{ID: "CONST-010", Description: "多模态传感器输入自动评级 high，触发 C-08 令牌校验", Type: RuleHard, Category: "autonomy", Active: true},
		// 派生自 §1.1 主权在根 + §1.3 信任最小化 —— 传感器是外部世界的接口，必须验证
		{ID: "CONST-011", Description: "设计约束：编码后嵌入向量立即覆写，原始位图不写磁盘", Type: RuleHard, Category: "security", Active: true},
		// 派生自 §1.3 信任最小化 —— 不落盘是最低的安全承诺
	}
}

// SetC08Checker injects a C-08 one-time token verification callback.
func (ce *ConstitutionEngine) SetC08Checker(fn C08Checker) {
	ce.mu.Lock()
	defer ce.mu.Unlock()
	ce.c08Checker = fn
}

// Check evaluates an action against all active constitution rules.
// Returns the FIRST hard-blocking result, or the last soft warning.
// Dialogue rules are collected into the dialogue prompt fragment.
func (ce *ConstitutionEngine) Check(actionCategory, actionDetail string) EnforcementResult {
	ce.mu.RLock()
	defer ce.mu.RUnlock()

	var lastSoft *EnforcementResult

	for _, r := range ce.rules {
		if !r.Active {
			continue
		}

		// Category match — apply rule
		if r.Category != actionCategory && actionCategory != "*" {
			// Allow broad pass-through: only match on category
			continue
		}

		// Evaluate rule based on type
		switch r.Type {
		case RuleHard:
			// C-08 token chain: CONST-009 allows override via one-time token
			if r.ID == "CONST-009" && ce.c08Checker != nil {
				if ce.c08Checker(actionDetail) {
					continue // C-08 token verified, skip this rule
				}
			}
			return EnforcementResult{
				Allowed: false,
				RuleID:  r.ID,
				Reason:  fmt.Sprintf("硬性规则 %s: %s", r.ID, r.Description),
				Layer:   "hard",
			}
		case RuleSoft:
			if lastSoft == nil {
				lastSoft = &EnforcementResult{
					Allowed: true,
					RuleID:  r.ID,
					Reason:  fmt.Sprintf("软性规则提醒 %s: %s", r.ID, r.Description),
					Layer:   "soft",
				}
			}
		case RuleDialogue:
			// Dialogue rules are collected separately, not through Check().
			continue
		}
	}

	if lastSoft != nil {
		ce.recordAudit(*lastSoft)
		return *lastSoft
	}

	return EnforcementResult{Allowed: true, Layer: "none"}
}

// CheckWithOverride allows a migration check to pass when credentials
// have been cryptographically verified. Other rules still apply normally.
func (ce *ConstitutionEngine) CheckWithOverride(actionCategory, actionDetail string, overrideRuleID string) EnforcementResult {
	ce.mu.RLock()
	defer ce.mu.RUnlock()

	for _, r := range ce.rules {
		if !r.Active {
			continue
		}
		if r.Category != actionCategory && actionCategory != "*" {
			continue
		}
		if r.ID == overrideRuleID && r.ID == "CONST-006" {
			// Override approved for binding migration — skip this rule
			continue
		}
		switch r.Type {
		case RuleHard:
			return EnforcementResult{
				Allowed: false,
				RuleID:  r.ID,
				Reason:  fmt.Sprintf("硬性规则 %s: %s", r.ID, r.Description),
				Layer:   "hard",
			}
		case RuleSoft:
			result := EnforcementResult{
				Allowed: true,
				RuleID:  r.ID,
				Reason:  fmt.Sprintf("软性规则提醒 %s: %s", r.ID, r.Description),
				Layer:   "soft",
			}
			ce.recordAudit(result)
			return result
		case RuleDialogue:
			continue
		}
	}
	return EnforcementResult{Allowed: true, Layer: "none"}
}

// DialoguePrompt returns the dialogue-layer rules formatted for LLM system prompt.
func (ce *ConstitutionEngine) DialoguePrompt() string {
	ce.mu.RLock()
	defer ce.mu.RUnlock()

	var prompt string
	for _, r := range ce.rules {
		if r.Active && r.Type == RuleDialogue {
			prompt += fmt.Sprintf("- [%s] %s\n", r.ID, r.Description)
		}
	}
	return prompt
}

// GetRules returns a copy of all rules.
func (ce *ConstitutionEngine) GetRules() []ConRule {
	ce.mu.RLock()
	defer ce.mu.RUnlock()
	cp := make([]ConRule, len(ce.rules))
	copy(cp, ce.rules)
	return cp
}

// SetRuleActive enables or disables a rule by ID.
func (ce *ConstitutionEngine) SetRuleActive(id string, active bool) error {
	ce.mu.Lock()
	defer ce.mu.Unlock()
	for i := range ce.rules {
		if ce.rules[i].ID == id {
			ce.rules[i].Active = active
			return nil
		}
	}
	return fmt.Errorf("rule %s not found", id)
}

func (ce *ConstitutionEngine) recordAudit(r EnforcementResult) {
	ce.mu.Lock()
	defer ce.mu.Unlock()
	ce.auditLog = append(ce.auditLog, r)
	if len(ce.auditLog) > 100 {
		ce.auditLog = ce.auditLog[len(ce.auditLog)-100:]
	}
}
